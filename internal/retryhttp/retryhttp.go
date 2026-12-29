// Package retryhttp provides an http.RoundTripper that retries transient HTTP
// and network failures using exponential backoff and Retry-After.
package retryhttp

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kmesiab/weird-earth/internal/retry"
)

// Transport wraps an http.RoundTripper and retries transient requests.
type Transport struct {
	// Base is the underlying RoundTripper. Defaults to http.DefaultTransport when nil.
	Base http.RoundTripper
	// Config controls retry behavior. An empty config uses retry.DefaultConfig.
	Config retry.Config
	// HostIntervals enforces minimum spacing between requests to named hosts.
	HostIntervals map[string]time.Duration

	mu   sync.Mutex
	next map[string]time.Time
}

// RoundTrip executes an HTTP transaction, retrying transient failures. Request
// bodies are replayed with GetBody; requests without a replayable body get one
// attempt, unless their body is empty.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}
	cfg := t.Config
	if cfg == (retry.Config{}) {
		cfg = retry.DefaultConfig()
	}
	bodyCanReplay := req.Body == nil || req.Body == http.NoBody || req.GetBody != nil
	attempts := 0
	var nextBody io.ReadCloser
	var originalBodyClosed bool
	defer func() {
		if nextBody != nil {
			_ = nextBody.Close()
		}
		// Close original body if it never reached Base.RoundTrip
		if req.Body != nil && req.Body != http.NoBody && !originalBodyClosed {
			_ = req.Body.Close()
		}
	}()
	var lastResp *http.Response
	err := retry.Do(req.Context(), cfg, func() error {
		if err := t.waitForHost(req.Context(), req.URL.Hostname()); err != nil {
			return err
		}
		attemptReq := req
		if attempts > 0 && req.Body != nil && req.Body != http.NoBody {
			attemptReq = req.Clone(req.Context())
			attemptReq.Body = nextBody
			nextBody = nil
		}
		attempts++
		// Mark that original body reached Base.RoundTrip
		if attempts == 1 && req.Body != nil && req.Body != http.NoBody {
			originalBodyClosed = true
		}
		resp, err := base.RoundTrip(attemptReq)
		lastResp = resp
		if err != nil {
			if resp != nil && resp.Body != nil {
				_ = resp.Body.Close()
				lastResp = nil
			}
			if retry.Retryable(err) {
				if !bodyCanReplay {
					// Stop here and prevent outer retry layers from replaying the body.
					return &retry.ExhaustedError{Err: err}
				}
				// For POST requests, need additional idempotency guarantees
				if req.Method == http.MethodPost {
					// Check for idempotency key or other guarantees
					hasIdempotencyKey := req.Header.Get("Idempotency-Key") != "" || req.Header.Get("X-Idempotency-Key") != ""
					if !hasIdempotencyKey {
						// No idempotency guarantee - mark as exhausted to prevent resend
						return &retry.ExhaustedError{Err: err}
					}
				}
				if attempts <= cfg.MaxRetries && req.Body != nil && req.Body != http.NoBody {
					var bodyErr error
					nextBody, bodyErr = req.GetBody()
					if bodyErr != nil {
						return &retry.ExhaustedError{Err: bodyErr}
					}
				}
			}
			return err
		}
		if !isRetriableStatus(resp.StatusCode) {
			return nil
		}
		if attempts > cfg.MaxRetries || !bodyCanReplay {
			markExhausted(resp, req)
			return nil
		}
		if req.Body != nil && req.Body != http.NoBody {
			var err error
			nextBody, err = req.GetBody()
			if err != nil {
				markExhausted(resp, req)
				return nil
			}
		}
		if resp.Body != nil {
			_ = resp.Body.Close()
		}
		return &retryableStatus{status: resp.StatusCode, retryAfter: resp.Header.Get("Retry-After")}
	})
	if err != nil {
		return nil, err
	}
	return lastResp, nil
}

type exhaustedKey struct{}

func markExhausted(resp *http.Response, req *http.Request) {
	if resp.Request == nil {
		resp.Request = req
	}
	resp.Request = resp.Request.WithContext(context.WithValue(resp.Request.Context(), exhaustedKey{}, true))
}

// Exhausted reports whether resp is a transient final response after this
// transport used its retry budget or could not replay the request body.
func Exhausted(resp *http.Response) bool {
	return resp != nil && resp.Request != nil && resp.Request.Context().Value(exhaustedKey{}) == true
}

func (t *Transport) waitForHost(ctx context.Context, host string) error {
	host = strings.ToLower(host)
	interval := t.HostIntervals[host]
	if interval <= 0 {
		return nil
	}
	t.mu.Lock()
	if t.next == nil {
		t.next = make(map[string]time.Time)
	}
	now := time.Now()
	start := t.next[host]
	if start.Before(now) {
		start = now
	}
	t.next[host] = start.Add(interval)
	t.mu.Unlock()
	if wait := time.Until(start); wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	return nil
}

type retryableStatus struct {
	status     int
	retryAfter string
}

func (e *retryableStatus) Error() string      { return http.StatusText(e.status) }
func (e *retryableStatus) Retryable() bool    { return true }
func (e *retryableStatus) RetryAfter() string { return e.retryAfter }

func isRetriableStatus(status int) bool {
	return status == http.StatusRequestTimeout ||
		status == http.StatusTooManyRequests ||
		(status >= 500 && status <= 599)
}

// Client returns an *http.Client using t as its Transport. Set Timeout on the
// returned client when needed.
func (t *Transport) Client() *http.Client {
	return &http.Client{Transport: t}
}

var _ http.RoundTripper = (*Transport)(nil)

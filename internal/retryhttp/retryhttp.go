// Package retryhttp provides an http.RoundTripper that retries transient errors
// (502, 429, 5xx, network timeouts, connection resets) using the retry package.
// It honors Retry-After on 429 responses. Wrap an existing http.Client's
// Transport to give every caller automatic backoff-and-retry.
package retryhttp

import (
	"net/http"

	"github.com/kmesiab/weird-earth/internal/retry"
)

// Transport wraps an http.RoundTripper and retries transient requests.
type Transport struct {
	// Base is the underlying RoundTripper. Defaults to http.DefaultTransport when nil.
	Base http.RoundTripper
	// Config controls retry behavior. Defaults to retry.DefaultConfig when zero.
	Config retry.Config
}

// RoundTrip executes a single HTTP transaction, retrying on transient errors.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}
	cfg := t.Config
	if cfg.MaxRetries <= 0 && cfg.BaseDelay == 0 && cfg.MaxDelay == 0 {
		cfg = retry.DefaultConfig()
	}
	var lastResp *http.Response
	err := retry.Do(req.Context(), cfg, func() error {
		resp, err := base.RoundTrip(req)
		lastResp = resp
		if err != nil {
			return err
		}
		if isRetriableStatus(resp.StatusCode) {
			resp.Body.Close()
			return &retryableStatus{status: resp.StatusCode, retryAfter: resp.Header.Get("Retry-After")}
		}
		return nil
	})
	if err != nil {
		return lastResp, err
	}
	return lastResp, nil
}

// retryableStatus is a retriable error carrying a status code and Retry-After.
type retryableStatus struct {
	status      int
	retryAfter  string
}

func (e *retryableStatus) Error() string {
	return http.StatusText(e.status)
}

func (e *retryableStatus) Retryable() bool { return true }

func (e *retryableStatus) RetryAfter() string { return e.retryAfter }

func isRetriableStatus(status int) bool {
	return status == http.StatusTooManyRequests ||
		status == http.StatusBadGateway ||
		status == http.StatusServiceUnavailable ||
		status == http.StatusGatewayTimeout ||
		(status >= 500 && status <= 599)
}

// Client returns an *http.Client using t as its Transport. The client's Timeout
// is left to the caller to set.
func (t *Transport) Client() *http.Client {
	return &http.Client{Transport: t}
}

// Compile-time interface check.
var _ http.RoundTripper = (*Transport)(nil)

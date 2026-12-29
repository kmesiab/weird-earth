package retryhttp

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kmesiab/weird-earth/internal/retry"
)

// recordingHandler returns canned statuses and counts hits.
type recordingHandler struct {
	calls       atomic.Int32
	statuses    []int
	retryAfters []string
	index       atomic.Int32
}

func (h *recordingHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.calls.Add(1)
	i := h.index.Add(1) - 1
	status := http.StatusOK
	if i < int32(len(h.statuses)) {
		status = h.statuses[i]
	}
	if i < int32(len(h.retryAfters)) && h.retryAfters[i] != "" {
		w.Header().Set("Retry-After", h.retryAfters[i])
	}
	w.WriteHeader(status)
	io.WriteString(w, http.StatusText(status))
}

func TestTransportRetriesOn502(t *testing.T) {
	h := &recordingHandler{statuses: []int{http.StatusBadGateway, http.StatusOK}}
	srv := httptest.NewServer(h)
	defer srv.Close()

	tp := &Transport{Base: http.DefaultTransport, Config: retry.Config{MaxRetries: 4, BaseDelay: 0, MaxDelay: 0}}
	client := &http.Client{Transport: tp}

	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d; want 200", resp.StatusCode)
	}
	if got := h.calls.Load(); got != 2 {
		t.Fatalf("calls = %d; want 2 (initial + 1 retry)", got)
	}
}

func TestTransportRetriesOn408(t *testing.T) {
	h := &recordingHandler{statuses: []int{http.StatusRequestTimeout, http.StatusOK}}
	srv := httptest.NewServer(h)
	defer srv.Close()
	transport := &Transport{Base: http.DefaultTransport, Config: retry.Config{MaxRetries: 1, BaseDelay: time.Millisecond, MaxDelay: time.Second}}
	resp, err := (&http.Client{Transport: transport}).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || h.calls.Load() != 2 {
		t.Fatalf("status=%d calls=%d; want status 200 after retry", resp.StatusCode, h.calls.Load())
	}
}

func TestTransportReplaysPostBody(t *testing.T) {
	var calls atomic.Int32
	var secondBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		body, _ := io.ReadAll(r.Body)
		if n == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		secondBody = string(body)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	tp := &Transport{Base: http.DefaultTransport, Config: retry.Config{MaxRetries: 1, BaseDelay: time.Millisecond, MaxDelay: time.Second}}
	client := &http.Client{Transport: tp}
	req, _ := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(`{"payload":"intact"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "test-key")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	resp.Body.Close()
	if got := calls.Load(); got != 2 {
		t.Fatalf("calls = %d; want 2", got)
	}
	if secondBody != `{"payload":"intact"}` {
		t.Fatalf("retried body = %q; want original payload", secondBody)
	}
}

func TestTransportRetriesOn429AndHonorsRetryAfter(t *testing.T) {
	h := &recordingHandler{
		statuses:    []int{http.StatusTooManyRequests, http.StatusOK},
		retryAfters: []string{"1", ""},
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	tp := &Transport{Base: http.DefaultTransport, Config: retry.Config{MaxRetries: 4, BaseDelay: 0, MaxDelay: 0}}
	client := &http.Client{Transport: tp}

	start := time.Now()
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d; want 200", resp.StatusCode)
	}
	if elapsed := time.Since(start); elapsed < 1*time.Second {
		t.Fatalf("did not honor Retry-After: waited %v", elapsed)
	}
	if got := h.calls.Load(); got != 2 {
		t.Fatalf("calls = %d; want 2", got)
	}
}

func TestTransportDoesNotRetryOn401(t *testing.T) {
	h := &recordingHandler{statuses: []int{http.StatusUnauthorized}}
	srv := httptest.NewServer(h)
	defer srv.Close()

	tp := &Transport{Base: http.DefaultTransport, Config: retry.Config{MaxRetries: 4, BaseDelay: 0, MaxDelay: 0}}
	client := &http.Client{Transport: tp}

	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d; want 401 (no retry)", resp.StatusCode)
	}
	if got := h.calls.Load(); got != 1 {
		t.Fatalf("calls = %d; want 1 (no retry on non-retriable)", got)
	}
}

func TestTransportExhaustsRetries(t *testing.T) {
	h := &recordingHandler{statuses: []int{http.StatusBadGateway, http.StatusBadGateway, http.StatusBadGateway}}
	srv := httptest.NewServer(h)
	defer srv.Close()

	tp := &Transport{Base: http.DefaultTransport, Config: retry.Config{MaxRetries: 2, BaseDelay: 0, MaxDelay: 0}}
	client := &http.Client{Transport: tp}

	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatalf("final HTTP response should be returned without a RoundTrip error: %v", err)
	}
	defer resp.Body.Close()
	if got := h.calls.Load(); got != 3 {
		t.Fatalf("calls = %d; want 3", got)
	}
	if resp.StatusCode != http.StatusBadGateway || !Exhausted(resp) {
		t.Fatalf("final response = %d exhausted=%t; want 502 exhausted", resp.StatusCode, Exhausted(resp))
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil || string(body) != "Bad Gateway" {
		t.Fatalf("final response body = %q, err=%v", body, err)
	}
}

func TestTransportRetriesNetworkTimeout(t *testing.T) {
	var calls atomic.Int32
	transport := &Transport{Base: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			return nil, timeoutError{}
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("ok")), Request: req}, nil
	}), Config: retry.Config{MaxRetries: 1, BaseDelay: time.Millisecond, MaxDelay: time.Second}}
	req, err := http.NewRequest(http.MethodGet, "http://example.com", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	resp.Body.Close()
	if got := calls.Load(); got != 2 {
		t.Fatalf("calls = %d; want 2", got)
	}
}

func TestTransportReplaysPostBodyAfterNetworkError(t *testing.T) {
	const payload = `{"payload":"intact"}`
	var bodies []string
	transport := &Transport{
		Base: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			body, err := io.ReadAll(req.Body)
			req.Body.Close()
			if err != nil {
				return nil, err
			}
			bodies = append(bodies, string(body))
			if len(bodies) == 1 {
				return nil, io.ErrUnexpectedEOF
			}
			return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
		}),
		Config: retry.Config{MaxRetries: 1, BaseDelay: time.Millisecond},
	}
	client := transport.Client()
	req, _ := http.NewRequest(http.MethodPost, "http://example.com", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "test-key")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST failed after a retryable network error: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(bodies) != 2 || bodies[0] != payload || bodies[1] != payload {
		t.Fatalf("status = %d, bodies = %q; want 200 and the full payload on both attempts", resp.StatusCode, bodies)
	}
}

func TestTransportDoesNotRetryNonReplayableBodyOnNetworkError(t *testing.T) {
	calls := 0
	transport := &Transport{
		Base: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			if req.Body != nil {
				req.Body.Close()
			}
			return nil, io.ErrUnexpectedEOF
		}),
		Config: retry.Config{MaxRetries: 1},
	}
	body := io.NopCloser(strings.NewReader("one-shot"))
	resp, err := transport.Client().Post("http://example.com", "application/json", body)
	if resp != nil {
		resp.Body.Close()
	}
	if calls != 1 || resp != nil || !errors.Is(err, io.ErrUnexpectedEOF) || retry.Retryable(err) {
		t.Fatalf("calls = %d, response = %v, error = %v; want one call and the original error marked non-retryable", calls, resp, err)
	}
}

func TestTransportHonorsHostIntervalOnRetries(t *testing.T) {
	h := &recordingHandler{statuses: []int{http.StatusBadGateway, http.StatusOK}}
	srv := httptest.NewServer(h)
	defer srv.Close()
	tp := &Transport{
		Base:          http.DefaultTransport,
		Config:        retry.Config{MaxRetries: 1, BaseDelay: time.Millisecond, MaxDelay: time.Second},
		HostIntervals: map[string]time.Duration{"127.0.0.1": 75 * time.Millisecond},
	}
	start := time.Now()
	resp, err := (&http.Client{Transport: tp}).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if elapsed := time.Since(start); elapsed < 70*time.Millisecond {
		t.Fatalf("retry bypassed host interval: %v", elapsed)
	}
}

func TestTransportDoesNotRetryNonReplayableBody(t *testing.T) {
	var calls atomic.Int32
	tp := &Transport{Base: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: http.StatusBadGateway, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("upstream error")), Request: req}, nil
	}), Config: retry.DefaultConfig()}
	req, err := http.NewRequest(http.MethodPost, "http://example.com", io.NopCloser(strings.NewReader("one-shot")))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := tp.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if calls.Load() != 1 || !Exhausted(resp) {
		t.Fatalf("calls = %d exhausted = %t; want one call marked exhausted", calls.Load(), Exhausted(resp))
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

type timeoutError struct{}

func (timeoutError) Error() string   { return "temporary network timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }

var _ interface{ Timeout() bool } = timeoutError{}

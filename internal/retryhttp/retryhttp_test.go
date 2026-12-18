package retryhttp

import (
	"io"
	"net/http"
	"net/http/httptest"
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
	if err == nil {
		resp.Body.Close()
		t.Fatal("expected error after exhaustion")
	}
	if got := h.calls.Load(); got != 3 {
		t.Fatalf("calls = %d; want 3", got)
	}
}

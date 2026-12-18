package retry

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"syscall"
	"testing"
	"time"
)

type errStatus struct {
	status     int
	retryAfter string
}

func (e *errStatus) Error() string      { return http.StatusText(e.status) }
func (e *errStatus) Retryable() bool    { return true }
func (e *errStatus) RetryAfter() string { return e.retryAfter }

func TestBackoffIsExponentialAndCapped(t *testing.T) {
	cfg := Config{BaseDelay: 100 * time.Millisecond, MaxDelay: 1000 * time.Millisecond}
	if got := Backoff(1, cfg); got != 100*time.Millisecond {
		t.Fatalf("attempt 1 = %v; want 100ms", got)
	}
	if got := Backoff(2, cfg); got != 200*time.Millisecond {
		t.Fatalf("attempt 2 = %v; want 200ms", got)
	}
	if got := Backoff(3, cfg); got != 400*time.Millisecond {
		t.Fatalf("attempt 3 = %v; want 400ms", got)
	}
	if got := Backoff(4, cfg); got != 800*time.Millisecond {
		t.Fatalf("attempt 4 = %v; want 800ms", got)
	}
	if got := Backoff(5, cfg); got != 1000*time.Millisecond {
		t.Fatalf("attempt 5 = %v; want 1000ms (capped)", got)
	}
	if got := Backoff(1, Config{BaseDelay: time.Second, MaxDelay: 100 * time.Millisecond}); got != 100*time.Millisecond {
		t.Fatalf("initial delay = %v; want 100ms cap", got)
	}
}

func TestDoSucceedsOnFirstTry(t *testing.T) {
	calls := 0
	err := Do(context.Background(), DefaultConfig(), func() error {
		calls++
		return nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if calls != 1 {
		t.Fatalf("calls = %d; want 1", calls)
	}
}

func TestDoRetriesRetriableThenSucceeds(t *testing.T) {
	calls := 0
	err := Do(context.Background(), Config{MaxRetries: 4, BaseDelay: 0, MaxDelay: 0}, func() error {
		calls++
		if calls < 3 {
			return &errStatus{status: http.StatusServiceUnavailable}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if calls != 3 {
		t.Fatalf("calls = %d; want 3", calls)
	}
}

func TestDoDoesNotRetryNonRetriable(t *testing.T) {
	calls := 0
	err := Do(context.Background(), Config{MaxRetries: 4, BaseDelay: 0, MaxDelay: 0}, func() error {
		calls++
		return errors.New("permanent failure")
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if calls != 1 {
		t.Fatalf("calls = %d; want 1 (no retry on non-retriable)", calls)
	}
}

func TestDoExhaustsRetries(t *testing.T) {
	calls := 0
	err := Do(context.Background(), Config{MaxRetries: 2, BaseDelay: 0, MaxDelay: 0}, func() error {
		calls++
		return &errStatus{status: http.StatusBadGateway}
	})
	if err == nil {
		t.Fatal("expected error after exhaustion")
	}
	if calls != 3 { // initial + 2 retries
		t.Fatalf("calls = %d; want 3", calls)
	}
	var exhausted *ExhaustedError
	if !errors.As(err, &exhausted) || !errors.Is(err, exhausted.Err) {
		t.Fatalf("error = %T; want ExhaustedError wrapping final error", err)
	}
}

func TestDefaultDoMakesFourAttempts(t *testing.T) {
	calls := 0
	err := Do(context.Background(), Config{}, func() error {
		calls++
		return &errStatus{status: http.StatusServiceUnavailable}
	})
	var exhausted *ExhaustedError
	if !errors.As(err, &exhausted) || calls != 4 {
		t.Fatalf("calls = %d, error = %v; want 4 calls and exhausted error", calls, err)
	}
}

func TestRetryableClassifiesTransientNetworkErrors(t *testing.T) {
	for _, err := range []error{
		&net.DNSError{IsTimeout: true}, io.EOF, io.ErrUnexpectedEOF, syscall.ECONNRESET,
	} {
		if !Retryable(err) {
			t.Errorf("Retryable(%T) = false", err)
		}
	}
	if Retryable(context.Canceled) {
		t.Fatal("context cancellation must not be retryable")
	}
}

func TestDoHonorsRetryAfter(t *testing.T) {
	calls := 0
	start := time.Now()
	err := Do(context.Background(), Config{MaxRetries: 2, BaseDelay: 0, MaxDelay: 0}, func() error {
		calls++
		if calls == 1 {
			return &errStatus{status: http.StatusTooManyRequests, retryAfter: "1"}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d; want 2", calls)
	}
	if elapsed := time.Since(start); elapsed < 1*time.Second {
		t.Fatalf("did not honor Retry-After: waited %v", elapsed)
	}
}

func TestDoRespectsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls := 0
	err := Do(ctx, Config{MaxRetries: 4, BaseDelay: 0, MaxDelay: 0}, func() error {
		calls++
		return &errStatus{status: http.StatusServiceUnavailable}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if calls != 0 {
		t.Fatalf("calls = %d; want 0 (context already done)", calls)
	}
}

func TestDefaultConfigValues(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.MaxRetries != 3 {
		t.Fatalf("MaxRetries = %d; want 3 retries (4 total attempts)", cfg.MaxRetries)
	}
	if cfg.BaseDelay != 500*time.Millisecond {
		t.Fatalf("BaseDelay = %v; want 500ms", cfg.BaseDelay)
	}
	if cfg.MaxDelay != 30*time.Second {
		t.Fatalf("MaxDelay = %v; want 30s", cfg.MaxDelay)
	}
}

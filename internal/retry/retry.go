// Package retry provides a DRY backoff-and-retry primitive for transient errors.
// The goal is to keep running as long as possible: retry only on retriable
// (non-fatal) errors, cap attempts at MaxRetries, back off exponentially, and
// honor Retry-After headers (e.g. HTTP 429).
package retry

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// DefaultConfig returns a sensible default: up to 4 attempts total, starting at
// 500ms and capping at 30s.
func DefaultConfig() Config {
	return Config{
		MaxRetries: 3,
		BaseDelay:  500 * time.Millisecond,
		MaxDelay:   30 * time.Second,
	}
}

// Config controls retry behavior. An entirely zero config uses DefaultConfig;
// MaxRetries can be set to zero to disable retries.
type Config struct {
	// MaxRetries is the maximum number of retry attempts after the first try.
	// Total attempts = MaxRetries + 1. Default 4 total attempts.
	MaxRetries int
	// BaseDelay is the initial backoff, doubled on each subsequent retry.
	// Default 500ms.
	BaseDelay time.Duration
	// MaxDelay caps the backoff. Default 30s.
	MaxDelay time.Duration
}

// Backoff returns the delay to wait before retry number `attempt` (1-based).
// It grows exponentially: BaseDelay, 2*BaseDelay, 4*BaseDelay, ... capped at
// MaxDelay.
func Backoff(attempt int, cfg Config) time.Duration {
	if cfg.BaseDelay <= 0 {
		cfg.BaseDelay = 500 * time.Millisecond
	}
	if cfg.MaxDelay <= 0 {
		cfg.MaxDelay = 30 * time.Second
	}
	delay := min(cfg.BaseDelay, cfg.MaxDelay)
	for i := 1; i < attempt; i++ {
		if delay > cfg.MaxDelay/2 {
			delay = cfg.MaxDelay
			break
		}
		delay *= 2
	}
	return delay
}

// Retryable reports whether err is a transient error that may succeed on retry.
func Retryable(err error) bool {
	if err == nil {
		return false
	}
	var status interface{ Retryable() bool }
	if errors.As(err, &status) {
		return status.Retryable()
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout() ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.EPIPE)
}

// ExhaustedError wraps a transient error after the configured retry budget is
// used. It is deliberately non-retriable so an outer retry layer won't multiply
// the number of HTTP attempts.
type ExhaustedError struct{ Err error }

func (e *ExhaustedError) Error() string   { return e.Err.Error() }
func (e *ExhaustedError) Unwrap() error   { return e.Err }
func (e *ExhaustedError) Retryable() bool { return false }

// retryAfter extracts a wait duration from an error exposing RetryAfter() string.
// Returns 0 if none is parseable.
func retryAfter(err error) time.Duration {
	var ra interface{ RetryAfter() string }
	if !errors.As(err, &ra) {
		return 0
	}
	value := strings.TrimSpace(ra.RetryAfter())
	if value == "" {
		return 0
	}
	if seconds, err := strconv.Atoi(value); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil {
		if wait := time.Until(at); wait > 0 {
			return wait
		}
	}
	return 0
}

// Do calls call repeatedly until it succeeds, the context is done, the error is
// not retriable, or MaxRetries attempts are exhausted. It returns the last error.
// Retry-After is honored when the error carries one.
func Do(ctx context.Context, cfg Config, call func() error) error {
	if cfg == (Config{}) {
		cfg = DefaultConfig()
	}
	if cfg.MaxRetries < 0 {
		cfg.MaxRetries = 0
	}
	var lastErr error
	for attempt := 0; attempt <= cfg.MaxRetries; attempt++ {
		if attempt > 0 {
			delay := Backoff(attempt, cfg)
			if ra := retryAfter(lastErr); ra > 0 && ra > delay {
				delay = ra
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		lastErr = call()
		if lastErr == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !Retryable(lastErr) {
			return lastErr
		}
		if attempt == cfg.MaxRetries {
			return &ExhaustedError{Err: lastErr}
		}
	}
	return lastErr
}

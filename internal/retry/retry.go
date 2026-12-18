// Package retry provides a DRY backoff-and-retry primitive for transient errors.
// The goal is to keep running as long as possible: retry only on retriable
// (non-fatal) errors, cap attempts at MaxRetries, back off exponentially, and
// honor Retry-After headers (e.g. HTTP 429).
package retry

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// DefaultConfig returns a sensible default: up to 4 attempts total, starting at
// 500ms and capping at 30s.
func DefaultConfig() Config {
	return Config{
		MaxRetries: 4,
		BaseDelay:  500 * time.Millisecond,
		MaxDelay:   30 * time.Second,
	}
}

// Config controls retry behavior. Zero values are filled in by Do via DefaultConfig.
type Config struct {
	// MaxRetries is the maximum number of retry attempts after the first try.
	// Total attempts = MaxRetries + 1. Default 4.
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
	delay := cfg.BaseDelay
	for i := 1; i < attempt; i++ {
		delay *= 2
		if delay > cfg.MaxDelay {
			delay = cfg.MaxDelay
			break
		}
	}
	return delay
}

// retriable reports whether err is a transient error that may succeed on retry.
func retriable(err error) bool {
	if err == nil {
		return false
	}
	var status interface{ Retryable() bool }
	if errors.As(err, &status) {
		return status.Retryable()
	}
	return false
}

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
	if cfg.MaxRetries <= 0 {
		cfg.MaxRetries = 4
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
		lastErr = call()
		if lastErr == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !retriable(lastErr) || attempt == cfg.MaxRetries {
			return lastErr
		}
	}
	return lastErr
}

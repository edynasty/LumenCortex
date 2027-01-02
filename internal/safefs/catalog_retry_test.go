package safefs

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestRetryCatalogContentionDeadlineNeverReturnsContention(t *testing.T) {
	// Exercise backoff boundaries (5ms, 15ms, 35ms, 45ms) and sub-step deadlines
	// where a naive timer racing ctx.Done() can fire before context's timer
	// goroutine sets ctx.Err() under CPU contention.
	for _, timeout := range []time.Duration{
		time.Millisecond,
		5 * time.Millisecond,
		10 * time.Millisecond,
		15 * time.Millisecond,
		35 * time.Millisecond,
		45 * time.Millisecond,
	} {
		for iter := range 10 {
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			err := RetryCatalogContention(ctx, func() error {
				return ErrCatalogContention
			})
			cancel()
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("timeout=%s iter=%d: got %v, want context.DeadlineExceeded", timeout, iter, err)
			}
			if errors.Is(err, ErrCatalogContention) {
				t.Fatalf("timeout=%s iter=%d: deadline returned ErrCatalogContention: %v", timeout, iter, err)
			}
		}
	}
}

func TestRetryCatalogContentionTransientRecovery(t *testing.T) {
	var attempts atomic.Int32
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := RetryCatalogContention(ctx, func() error {
		if attempts.Add(1) < 3 {
			return ErrCatalogContention
		}
		return nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := attempts.Load(); got != 3 {
		t.Fatalf("attempts = %d, want 3", got)
	}
}

func TestRetryCatalogContentionSustainedBudgetExpiresBeforeLongerDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	err := RetryCatalogContention(ctx, func() error {
		return ErrCatalogContention
	})
	elapsed := time.Since(start)
	if !errors.Is(err, ErrCatalogContention) {
		t.Fatalf("got %v, want ErrCatalogContention (elapsed=%s)", err, elapsed)
	}
	if elapsed < 900*time.Millisecond || elapsed > 2*time.Second {
		t.Fatalf("elapsed = %s, want ~1s contention budget", elapsed)
	}
}

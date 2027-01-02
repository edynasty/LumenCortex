package safefs

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Only contended stable participant descriptors carry this classification.
// Staging/bank leases, invalid identities, writes and unknown outcomes never do.
var ErrCatalogContention = errors.New("catalog authority lease is busy")

// Retry only a typed before-target refusal. It may be retried only after the
// whole invocation returns and releases its cooperative/participant locks.
func RetryUnpublishedCatalogSave(ctx context.Context, once func() (string, error)) (string, error) {
	var digest string
	var original error
	e := RetryCatalogContention(ctx, func() error {
		digest, original = once()
		if errors.Is(original, ErrSaveUnpublished) && errors.Is(original, ErrCatalogContention) {
			return original
		}
		return nil
	})
	if e != nil {
		return "", e
	}
	return digest, original
}

type retryKey struct{}
type retryBudget struct {
	mu    sync.Mutex
	until time.Time
}

func WithCatalogRetry(ctx context.Context) context.Context {
	if _, ok := ctx.Value(retryKey{}).(*retryBudget); ok {
		return ctx
	}
	return context.WithValue(ctx, retryKey{}, &retryBudget{})
}
func InheritCatalogRetry(worker, caller context.Context) context.Context {
	return context.WithValue(worker, retryKey{}, WithCatalogRetry(caller).Value(retryKey{}))
}

// Attempt must unwind every acquired authority lock on contention and must
// not have begun a target effect. Its read-set is rebuilt on every attempt.
func RetryCatalogContention(ctx context.Context, attempt func() error) error {
	ctx = WithCatalogRetry(ctx)
	b := ctx.Value(retryKey{}).(*retryBudget)
	delay := 5 * time.Millisecond
	for {
		if e := ctx.Err(); e != nil {
			return e
		}
		e := attempt()
		if !errors.Is(e, ErrCatalogContention) {
			return e
		}
		b.mu.Lock()
		if b.until.IsZero() {
			b.until = time.Now().Add(time.Second)
		}
		until := b.until
		b.mu.Unlock()
		ctxBounded := false
		if d, ok := ctx.Deadline(); ok && !d.After(until) {
			until = d
			ctxBounded = true
		}
		left := time.Until(until)
		if left <= 0 {
			if ctxBounded {
				if done := ctx.Done(); done != nil {
					<-done
					return ctx.Err()
				}
				return context.DeadlineExceeded
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return e
		}
		// When ctx's deadline is the active bound and no shorter backoff fits
		// before it, wait directly on ctx.Done rather than racing a separate
		// timer against context's internal deadline goroutine.
		if ctxBounded && delay >= left {
			if done := ctx.Done(); done != nil {
				<-done
				return ctx.Err()
			}
			return context.DeadlineExceeded
		}
		pause := min(left, delay)
		tm := time.NewTimer(pause)
		select {
		case <-ctx.Done():
			tm.Stop()
			return ctx.Err()
		case <-tm.C:
		}
		if !time.Now().Before(until) {
			if ctxBounded {
				if done := ctx.Done(); done != nil {
					<-done
					return ctx.Err()
				}
				return context.DeadlineExceeded
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return e
		}
		delay = min(40*time.Millisecond, delay*2)
	}
}

// CatalogProcessFences remembers a positively observed but not positively
// durable failure for the lifetime of this process. The fixed bound never evicts
// an uncertain incarnation: saturation denies this whole role until restart.
// This is NOT a persistent grant, repair or cross-restart continuity claim.
type CatalogProcessFences struct {
	mu   sync.Mutex
	ids  map[string]bool
	full bool
}

func (f *CatalogProcessFences) Remember(key, inc string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.full {
		return
	}
	if f.ids == nil {
		f.ids = make(map[string]bool)
	}
	s := key + ":" + inc
	if f.ids[s] {
		return
	}
	if len(f.ids) >= 256 {
		f.full = true
		return
	}
	f.ids[s] = true
}
func (f *CatalogProcessFences) Denied(key, inc string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.full || f.ids[key+":"+inc]
}

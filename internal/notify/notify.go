// Package notify sends body-free, one-way reminders. The outbox owns retries;
// a channel performs one attempt and never interprets a response as an action.
package notify

import (
	"context"
	"math/rand/v2"
	"regexp"
	"time"
)

const (
	Timeout     = 10 * time.Second
	MaxAttempts = 6
)

// Request deliberately cannot carry a prompt, business body or model-authored text.
type Request struct {
	Kind, Endpoint, SecretEnv      string
	EventID, DeliveryID, EventType string
	OccurredMS, ExpiresMS          int64
}

// Only these closed results, never transport errors or response text, reach storage.
type Result struct {
	State, Reason string
	RetryAfter    time.Duration
	BlockChannel  bool
}

var (
	envName    = regexp.MustCompile(`^LCX_NOTIFY_[A-Z][A-Z0-9_]{0,63}$`)
	eventID    = regexp.MustCompile(`^event_[a-f0-9]{32}$`)
	deliveryID = regexp.MustCompile(`^delivery_[a-f0-9]{32}$`)
)

func ValidChannel(kind, endpoint, secretEnv string) bool {
	switch kind {
	case "system":
		return endpoint == "" && secretEnv == ""
	case "webhook":
		return envName.MatchString(secretEnv) && validEndpoint(endpoint)
	}
	return false
}

func reminder(event string) string {
	switch event {
	case "card.pending":
		return "A decision is waiting for review."
	case "card.expired":
		return "A decision expired."
	case "routine.proposed":
		return "A routine is waiting for review."
	case "routine.enabled":
		return "A routine was enabled."
	case "routine.blocked":
		return "A routine is blocked."
	case "routine.revoked":
		return "A routine was revoked."
	case "goal.completed":
		return "A goal was completed."
	case "goal.blocked", "goal.stalled", "goal.budget_exhausted", "goal.reconciliation_required":
		return "A goal needs attention."
	case "channel.test":
		return "This is a test notification."
	}
	return ""
}

func Deliver(ctx context.Context, r Request) Result {
	text := reminder(r.EventType)
	if text == "" || !eventID.MatchString(r.EventID) || !deliveryID.MatchString(r.DeliveryID) || !ValidChannel(r.Kind, r.Endpoint, r.SecretEnv) {
		return Result{State: "suppressed", Reason: "invalid_notification"}
	}
	now := time.Now()
	expires := time.UnixMilli(r.ExpiresMS)
	if !expires.After(now) {
		return Result{State: "expired", Reason: "ttl"}
	}
	ctx, cancel := context.WithTimeout(ctx, min(Timeout, expires.Sub(now)))
	defer cancel()
	if r.Kind == "system" {
		return system(ctx, text)
	}
	return webhook(ctx, r, now, transport())
}

// NextRetry adds up to 10% jitter, never shortening a server's Retry-After.
// Returning zero stops automatic retry, including when the TTL would be crossed.
func NextRetry(now time.Time, attempt int64, retryAfter time.Duration, expiresMS int64) time.Time {
	if attempt < 1 || attempt >= MaxAttempts {
		return time.Time{}
	}
	base := [...]time.Duration{10 * time.Second, time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour}[attempt-1]
	next := now.Add(max(base+rand.N(base/10), retryAfter))
	if next.UnixMilli() >= expiresMS {
		return time.Time{}
	}
	return next
}

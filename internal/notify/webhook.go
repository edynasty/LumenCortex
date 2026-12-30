package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptrace"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Event metadata is immutable across attempts. Even the Bot and channel
// names are omitted; only random outbox references leave the Home.
type payload struct {
	SchemaVersion int       `json:"schemaVersion"`
	EventID       string    `json:"eventId"`
	DeliveryID    string    `json:"deliveryId"`
	Type          string    `json:"type"`
	OccurredAt    time.Time `json:"occurredAt"`
	ExpiresAt     time.Time `json:"expiresAt"`
}

func webhook(ctx context.Context, r Request, now time.Time, transport http.RoundTripper) Result {
	secret := os.Getenv(r.SecretEnv)
	if len(secret) < 32 {
		return Result{State: "unavailable", Reason: "credential_unavailable"}
	}
	body, err := json.Marshal(payload{1, r.EventID, r.DeliveryID, r.EventType, time.UnixMilli(r.OccurredMS).UTC(), time.UnixMilli(r.ExpiresMS).UTC()})
	if err != nil || len(body) > 8192 {
		return Result{State: "suppressed", Reason: "invalid_notification"}
	}
	var connected atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.Endpoint, bytes.NewReader(body))
	if err != nil {
		return Result{State: "permanent_failure", Reason: "invalid_endpoint"}
	}
	stamp := strconv.FormatInt(now.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("v1\n" + stamp + "\n" + r.DeliveryID + "\n"))
	mac.Write(body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", r.DeliveryID)
	req.Header.Set("LumenCortex-Event-Id", r.EventID)
	req.Header.Set("LumenCortex-Delivery-Id", r.DeliveryID)
	req.Header.Set("LumenCortex-Timestamp", stamp)
	req.Header.Set("LumenCortex-Signature", "v1="+hex.EncodeToString(mac.Sum(nil)))
	// One round trip only. No redirect handling, cookie jar, retries or body reads.
	resp, err := transport.RoundTrip(req)
	if err != nil {
		var cert *tls.CertificateVerificationError
		switch {
		case errors.Is(err, errDestination):
			return Result{State: "permanent_failure", Reason: "destination_refused", BlockChannel: true}
		case errors.As(err, &cert):
			return Result{State: "permanent_failure", Reason: "certificate_invalid", BlockChannel: true}
		case connected.Load():
			return Result{State: "delivery_unknown", Reason: "possibly_sent"}
		default:
			return Result{State: "retry_wait", Reason: "connect_failed"}
		}
	}
	resp.Body.Close()
	switch code := resp.StatusCode; {
	case code >= 200 && code < 300:
		return Result{State: "accepted", Reason: "accepted_by_webhook"}
	case code >= 300 && code < 400:
		return Result{State: "permanent_failure", Reason: "redirect_refused"}
	case code == 401 || code == 403:
		return Result{State: "permanent_failure", Reason: "credential_refused", BlockChannel: true}
	case code == 429:
		return Result{State: "retry_wait", Reason: "rate_limited", RetryAfter: retryAfter(resp.Header.Get("Retry-After"), now)}
	case code == 408 || code >= 500 && code < 600:
		return Result{State: "retry_wait", Reason: "remote_unavailable"}
	default:
		return Result{State: "permanent_failure", Reason: "request_refused"}
	}
}

func retryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if value != "" && strings.Trim(value, "0123456789") == "" {
		// Saturate beyond the maximum event TTL, including overflowing integers.
		seconds, _ := strconv.ParseUint(value, 10, 64)
		return time.Duration(min(seconds, 86400)) * time.Second
	}
	if t, err := http.ParseTime(value); err == nil && t.After(now) {
		return t.Sub(now)
	}
	return 0
}

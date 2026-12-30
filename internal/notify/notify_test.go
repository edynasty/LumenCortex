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
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func testRequest(t *testing.T) (Request, time.Time) {
	t.Helper()
	t.Setenv("LCX_NOTIFY_ALERTS", strings.Repeat("SECRET", 8))
	now := time.Unix(2100000000, 0).UTC()
	return Request{Kind: "webhook", Endpoint: "https://alerts.example/notify", SecretEnv: "LCX_NOTIFY_ALERTS", EventType: "card.pending", EventID: "event_" + strings.Repeat("e", 32), DeliveryID: "delivery_" + strings.Repeat("d", 32), OccurredMS: now.UnixMilli(), ExpiresMS: now.Add(time.Hour).UnixMilli()}, now
}

func TestNotificationWebhookSignedMinimalAndStable(t *testing.T) {
	r, now := testRequest(t)
	var first []byte
	var firstStamp string
	for i := range 2 {
		result := webhook(t.Context(), r, now.Add(time.Duration(i)*time.Minute), roundTrip(func(req *http.Request) (*http.Response, error) {
			body, err := io.ReadAll(req.Body)
			if err != nil {
				t.Fatal(err)
			}
			stamp := req.Header.Get("LumenCortex-Timestamp")
			mac := hmac.New(sha256.New, []byte(os.Getenv(r.SecretEnv)))
			mac.Write([]byte("v1\n" + stamp + "\n" + r.DeliveryID + "\n" + string(body)))
			if req.Method != "POST" || req.URL.String() != r.Endpoint || req.Header.Get("Idempotency-Key") != r.DeliveryID || req.Header.Get("LumenCortex-Delivery-Id") != r.DeliveryID || req.Header.Get("LumenCortex-Event-Id") != r.EventID || req.Header.Get("LumenCortex-Signature") != "v1="+hex.EncodeToString(mac.Sum(nil)) {
				t.Fatal("unsigned or non-idempotent request")
			}
			var fields map[string]any
			if json.Unmarshal(body, &fields) != nil || len(fields) != 6 || fields["deliveryId"] != r.DeliveryID || fields["eventId"] != r.EventID || fields["type"] != "card.pending" || fields["schemaVersion"] != float64(1) || fields["occurredAt"] != now.Format(time.RFC3339) || fields["expiresAt"] != now.Add(time.Hour).Format(time.RFC3339) {
				t.Fatal("unsafe payload")
			}
			if i == 0 {
				first, firstStamp = body, stamp
			} else if stamp == firstStamp || !bytes.Equal(first, body) {
				t.Fatal("retry changed event or reused old signature time")
			}
			return &http.Response{StatusCode: 202, Body: io.NopCloser(strings.NewReader(`{"approve":true,"command":"raw-secret"}`))}, nil
		}))
		if result != (Result{State: "accepted", Reason: "accepted_by_webhook"}) {
			t.Fatal(result)
		}
	}
	r.EventType = "SECRET transcript thought"
	if result := Deliver(t.Context(), r); result.State != "suppressed" {
		t.Fatal(result)
	}
}

func TestNotificationWebhookClassifiesNoRedirectOrRawErrors(t *testing.T) {
	r, now := testRequest(t)
	for _, tc := range []struct {
		code          int
		state, reason string
		blocked       bool
	}{
		{204, "accepted", "accepted_by_webhook", false}, {307, "permanent_failure", "redirect_refused", false},
		{401, "permanent_failure", "credential_refused", true}, {403, "permanent_failure", "credential_refused", true},
		{404, "permanent_failure", "request_refused", false}, {408, "retry_wait", "remote_unavailable", false},
		{429, "retry_wait", "rate_limited", false}, {503, "retry_wait", "remote_unavailable", false},
	} {
		calls := 0
		result := webhook(t.Context(), r, now, roundTrip(func(req *http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: tc.code, Header: http.Header{"Retry-After": {"120"}, "Location": {"https://127.0.0.1"}}, Body: http.NoBody}, nil
		}))
		if calls != 1 || result.State != tc.state || result.Reason != tc.reason || result.BlockChannel != tc.blocked || tc.code == 429 && result.RetryAfter != 2*time.Minute {
			t.Fatalf("%d: %+v", tc.code, result)
		}
	}
	for _, tc := range []struct {
		err       error
		connected bool
		reason    string
	}{
		{errors.New("PRIVATE host"), false, "connect_failed"}, {errors.New("PRIVATE body"), true, "possibly_sent"},
		{errDestination, false, "destination_refused"}, {&tls.CertificateVerificationError{Err: errors.New("PRIVATE")}, false, "certificate_invalid"},
	} {
		result := webhook(t.Context(), r, now, roundTrip(func(req *http.Request) (*http.Response, error) {
			if tc.connected {
				httptrace.ContextClientTrace(req.Context()).GotConn(httptrace.GotConnInfo{})
			}
			return nil, tc.err
		}))
		if result.Reason != tc.reason || tc.connected && result.State != "delivery_unknown" {
			t.Fatal(result)
		}
	}
	t.Setenv(r.SecretEnv, "")
	if got := webhook(t.Context(), r, now, nil); got.State != "unavailable" {
		t.Fatal(got)
	}
}

func TestNotificationNetworkPolicyChecksActualDestination(t *testing.T) {
	for _, endpoint := range []string{"http://example.com", "https://user:pass@example.com", "https://example.com?token=secret", "https://example.com#x", "https://example.com/%2f", "https://example.com/hooks/Abcd1234SECRET", "https://localhost", "https://127.0.0.1:443", "https://[::ffff:127.0.0.1]", "https://alerts.local/notify", "https://example.com:65536"} {
		if validEndpoint(endpoint) {
			t.Error(endpoint)
		}
	}
	if !ValidChannel("webhook", "https://alerts.example.com/hooks/lumencortex", "LCX_NOTIFY_ALERTS") || ValidChannel("webhook", "https://alerts.example.com/", "OTHER_API_KEY") {
		t.Fatal("credential namespace")
	}
	if tr := transport(); tr.Proxy != nil || tr.TLSClientConfig.InsecureSkipVerify || !tr.DisableKeepAlives {
		t.Fatal("environment or unverified transport")
	}
	good := netip.MustParseAddr("8.8.8.8")
	answers := []netip.Addr{good}
	dials := 0
	dial := dialPublic(func(context.Context, string, string) ([]netip.Addr, error) { return answers, nil }, func(_ context.Context, _, address string) (net.Conn, error) {
		dials++
		if address != "8.8.8.8:443" {
			t.Fatalf("not pinned: %s", address)
		}
		return nil, io.EOF
	})
	if _, err := dial(t.Context(), "tcp", "alerts.example.com:443"); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	for _, bad := range []string{"127.0.0.1", "169.254.169.254", "10.0.0.1", "172.31.1.1", "192.168.0.1", "100.100.100.200", "0.0.0.0", "224.0.0.1", "::1", "::ffff:192.168.0.1", "fc00::1", "fe80::1", "64:ff9b::a00:1", "2002:7f00:1::1", "2001:db8::1"} {
		answers = []netip.Addr{good, netip.MustParseAddr(bad)}
		if _, err := dial(t.Context(), "tcp", "alerts.example.com:443"); !errors.Is(err, errDestination) || dials != 1 {
			t.Errorf("dialed mixed answer %s", bad)
		}
	}
}

func TestNotificationRetryAfterTTLAndBounds(t *testing.T) {
	now := time.Unix(2100000000, 0).UTC()
	if retryAfter(now.Add(90*time.Second).Format(http.TimeFormat), now) != 90*time.Second || retryAfter("99999999999999999999999999999999", now) != 24*time.Hour || retryAfter("-3", now) != 0 {
		t.Fatal("incorrect retry-after")
	}
	expires := now.Add(24 * time.Hour).UnixMilli()
	for i, base := range []time.Duration{10 * time.Second, time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour} {
		delay := NextRetry(now, int64(i+1), 0, expires).Sub(now)
		if delay < base || delay >= base+base/10 {
			t.Fatalf("%d: %v", i, delay)
		}
	}
	if NextRetry(now, 1, time.Minute, expires).Sub(now) != time.Minute || !NextRetry(now, 1, time.Minute, now.Add(time.Minute).UnixMilli()).IsZero() || !NextRetry(now, 6, 0, expires).IsZero() {
		t.Fatal("unbounded retries")
	}
}

func TestNotificationSystemFixedArgumentsAndAvailability(t *testing.T) {
	const inert = `$(touch unsafe); " & do shell script "not a command"`
	for _, platform := range []string{"darwin", "linux"} {
		calls := 0
		getenv := func(key string) string {
			return map[string]string{"DISPLAY": ":0", "DBUS_SESSION_BUS_ADDRESS": "unix:path=/run/user/501/bus", "LCX_NOTIFY_KEY": "SECRET"}[key]
		}
		result := submit(t.Context(), platform, inert, getenv, func(_ context.Context, path string, args, env []string) error {
			if path == "/bin/launchctl" {
				return nil
			}
			calls++
			if platform == "darwin" && path != "/usr/bin/osascript" || platform == "linux" && path != "/usr/bin/notify-send" || args[len(args)-1] != inert || strings.Contains(strings.Join(args[:len(args)-1], ""), "unsafe") || !slices.Contains(args, "--") || strings.Contains(strings.Join(env, ""), "SECRET") {
				t.Fatal("unsafe system invocation")
			}
			return nil
		})
		if calls != 1 || result.Reason != "accepted_by_os" {
			t.Fatal(result)
		}
	}
	empty := func(string) string { return "" }
	if got := submit(t.Context(), "linux", inert, empty, nil); got.Reason != "no_user_session" {
		t.Fatal(got)
	}
	if got := submit(t.Context(), "windows", inert, empty, nil); got.Reason != "unsupported" {
		t.Fatal(got)
	}
	if got := submit(t.Context(), "darwin", inert, empty, func(context.Context, string, []string, []string) error { return os.ErrPermission }); got.State != "unavailable" {
		t.Fatal(got)
	}
}

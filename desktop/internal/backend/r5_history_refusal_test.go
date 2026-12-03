package backend

import (
	"errors"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

// Round 5 Workpack B4: a history page this Desktop refuses keeps the Host contract's shape. The stable
// sentinel still matches (errors.Is), and the refusal is also a Host error with a code and a retry class,
// so the page classifies it structurally instead of matching prose. The frontend reads that code
// (useAgentHub.isTerminalHistoryError) to choose fail-closed over a bounded retry.
func TestR5HistoryRefusalsCarryStableHostCodes(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		sentinel error
		code     hostapi.Code
	}{
		{
			name:     "newer envelope schema",
			err:      knownEventSchemas([]hostapi.EventEnvelope{{ID: "e1", SchemaVersion: hostapi.SupportedEventSchema + 1}}),
			sentinel: ErrEventSchemaUnsupported,
			code:     hostapi.CodeSchemaTooNew,
		},
		{
			name:     "newer cursor schema",
			err:      validateHistoryPage(hostapi.EventsHistoryPage{CursorSchema: hostapi.CursorSchemaV11 + 1}, desktopKnowsEvent),
			sentinel: ErrEventCursorSchemaUnsupported,
			code:     hostapi.CodeSchemaTooNew,
		},
		{
			name: "unknown required type",
			err: validateHistoryPage(hostapi.EventsHistoryPage{Events: []hostapi.EventEnvelope{{
				ID: "e2", Type: "session.frobnicated", SchemaVersion: 1, Reliability: hostapi.ReliabilityDurable,
			}}}, desktopKnowsEvent),
			sentinel: ErrEventTypeUnsupported,
			code:     hostapi.CodeNotSupported,
		},
	}
	for _, tc := range cases {
		if tc.err == nil {
			t.Fatalf("%s: the page was not refused", tc.name)
		}
		if !errors.Is(tc.err, tc.sentinel) {
			t.Errorf("%s: errors.Is(%v, %v) = false", tc.name, tc.err, tc.sentinel)
		}
		e, ok := hostapi.AsError(tc.err)
		if !ok {
			t.Fatalf("%s: %v is not a Host error, so the page cannot read its code", tc.name, tc.err)
		}
		if e.Code != tc.code {
			t.Errorf("%s: code = %q, want %q", tc.name, e.Code, tc.code)
		}
		if e.Retry != hostapi.RetryNever {
			t.Errorf("%s: retry = %q, want %q (a refusal is not retried)", tc.name, e.Retry, hostapi.RetryNever)
		}
		// The page shows the Host's shape: the code leads the message, never a bare prose sentence.
		if got := e.Error(); len(got) < len(e.Code)+2 || got[:len(e.Code)] != string(e.Code) {
			t.Errorf("%s: message %q does not lead with its code", tc.name, got)
		}
	}
}

// A transient Host refusal keeps its own code and retry class: the page retries it from the preserved
// cursor instead of failing closed, which is why the classification cannot be a phrase match.
func TestR5TransientHistoryRefusalKeepsItsCode(t *testing.T) {
	e := hostapi.NewError(hostapi.CodeUnavailable, "recovering after a permission denied response from storage")
	if e.Code != hostapi.CodeUnavailable || e.Retry != hostapi.RetryAfterReconcile {
		t.Fatalf("unavailable refusal = %+v", e)
	}
	if e.Error() != "UNAVAILABLE: recovering after a permission denied response from storage" {
		t.Fatalf("refusal message = %q", e.Error())
	}
}

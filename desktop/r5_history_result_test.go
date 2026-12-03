package main

// Round 5 Workpack B3: a refused history read crosses the Wails bridge as structure, not prose.
// GetEventsHistory answers a HostEventsHistoryResult whose Refusal carries the Host contract's Code,
// Retry, Message and Details (hostapi.Error), so the page decides from Code/Retry and never from a
// message. A refusal is an answer, not a failed call: the error channel (which Wails reduces to
// error.Error()) stays empty.

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/edynasty/LumenCortex-Desktop/internal/backend"
	"github.com/edynasty/LumenCortex/hostapi"
)

func TestR5HistoryRefusalCarriesTheContractsCodeAndRetry(t *testing.T) {
	cases := []struct {
		name  string
		err   error
		code  string
		retry string
	}{
		{
			name:  "unknown required event type",
			err:   hostapi.NewError(hostapi.CodeNotSupported, `event e2 has required/unpublished type "session.frobnicated"`),
			code:  "NOT_SUPPORTED",
			retry: "never",
		},
		{
			name:  "newer envelope schema",
			err:   hostapi.NewError(hostapi.CodeSchemaTooNew, "event e1 has schema 2, this Desktop reads up to 1"),
			code:  "SCHEMA_TOO_NEW",
			retry: "never",
		},
		{
			// The transient refusal whose prose happens to name a permission denial: the page must
			// retry it from the preserved cursor, which only the code/retry class can say.
			name:  "transient service refusal",
			err:   hostapi.NewError(hostapi.CodeUnavailable, "recovering after a permission denied response from storage"),
			code:  "UNAVAILABLE",
			retry: "after_reconcile",
		},
		{
			// Not a Host error: the contract's rule for an unknown failure is INTERNAL, which is
			// retried after a reconcile — the same class the page gave it before this change.
			name:  "an error that is not a Host error",
			err:   errors.New("no workspace is open"),
			code:  "INTERNAL",
			retry: "after_reconcile",
		},
		{
			// The read's own deadline: retried from the preserved cursor, never failed closed.
			name:  "the read's deadline",
			err:   context.DeadlineExceeded,
			code:  "DEADLINE_EXCEEDED",
			retry: "after_reconcile",
		},
	}
	for _, tc := range cases {
		refusal := hostEventsHistoryRefusal(tc.err)
		if refusal.Code != tc.code {
			t.Errorf("%s: code = %q, want %q", tc.name, refusal.Code, tc.code)
		}
		if refusal.Retry != tc.retry {
			t.Errorf("%s: retry = %q, want %q", tc.name, refusal.Retry, tc.retry)
		}
		if refusal.Message == "" {
			t.Errorf("%s: the refusal carries no readable message", tc.name)
		}
		// The message is the text the page shows, never a second classification: it does not repeat
		// the code the DTO already carries.
		if len(refusal.Message) > len(refusal.Code)+2 && refusal.Message[:len(refusal.Code)+2] == refusal.Code+": " {
			t.Errorf("%s: message %q repeats the code", tc.name, refusal.Message)
		}
	}
}

func TestR5HistoryRefusalKeepsTheHostsDetails(t *testing.T) {
	refusal := hostEventsHistoryRefusal(hostapi.NewError(hostapi.CodeCursorScopeMismatch, "").
		WithDetails(hostapi.CursorResetDetails{Reason: hostapi.CursorResetRetention}))
	if len(refusal.Details) == 0 {
		t.Fatalf("refusal %+v dropped the Host's details", refusal)
	}
	var details hostapi.CursorResetDetails
	if err := json.Unmarshal(refusal.Details, &details); err != nil {
		t.Fatalf("details %s: %v", refusal.Details, err)
	}
	if details.Reason != hostapi.CursorResetRetention {
		t.Fatalf("details reason = %q, want %q", details.Reason, hostapi.CursorResetRetention)
	}
}

// The page's own fields are embedded, so a successful read is the JSON it always was; a refusal adds
// one member and still answers `events` as an array, which is what the TypeScript wire type declares.
func TestR5HistoryResultWireShape(t *testing.T) {
	fields := func(t *testing.T, result HostEventsHistoryResult) map[string]json.RawMessage {
		t.Helper()
		raw, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]json.RawMessage{}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	page := fields(t, HostEventsHistoryResult{HostEventsPage: backend.HostEventsPage{
		Events: []backend.HostEvent{{ID: "e1", Type: "session.complete"}}, NextCursor: "c2", HasMore: true,
	}})
	for _, key := range []string{"events", "nextCursor", "hasMore"} {
		if _, ok := page[key]; !ok {
			t.Errorf("a successful read has no %q: %v", key, page)
		}
	}
	for _, absent := range []string{"refusal", "page", "HostEventsPage"} {
		if _, ok := page[absent]; ok {
			t.Errorf("a successful read nests %q instead of embedding the page: %v", absent, page)
		}
	}

	refused := fields(t, HostEventsHistoryResult{
		HostEventsPage: backend.HostEventsPage{Events: []backend.HostEvent{}},
		Refusal:        &HostEventsHistoryRefusal{Code: "NOT_SUPPORTED", Retry: "never", Message: "event type unsupported by this Desktop"},
	})
	var events []backend.HostEvent
	if err := json.Unmarshal(refused["events"], &events); err != nil {
		t.Fatalf("a refusal's events is not an array: %s", refused["events"])
	}
	var refusal HostEventsHistoryRefusal
	if err := json.Unmarshal(refused["refusal"], &refusal); err != nil {
		t.Fatalf("a refusal has no readable refusal member: %v (%s)", err, refused["refusal"])
	}
	if refusal.Code != "NOT_SUPPORTED" || refusal.Retry != "never" {
		t.Fatalf("refusal = %+v, want NOT_SUPPORTED/never", refusal)
	}
}

// End to end through the real App and Host: a refused read answers, with the Host's code and retry
// class, instead of rejecting with a message the page would have to parse.
func TestR5GetEventsHistoryAnswersARefusalInsteadOfAnError(t *testing.T) {
	provider := newScriptedProvider(t, "done")
	baselineHome(t, provider.catalog())
	app, _ := baselineApp(t, canonicalTempDir(t))

	result, err := app.GetEventsHistory("session-under-test", "not-a-cursor-of-this-server", 10)
	if err != nil {
		t.Fatalf("the refusal came back as a Wails error, which carries only its text: %v", err)
	}
	if result.Refusal == nil {
		t.Fatalf("result %+v carries neither a page nor a refusal", result)
	}
	if result.Refusal.Code != string(hostapi.CodeInvalidArgument) {
		t.Errorf("code = %q, want %q", result.Refusal.Code, hostapi.CodeInvalidArgument)
	}
	if result.Refusal.Retry != string(hostapi.RetryNever) {
		t.Errorf("retry = %q, want %q", result.Refusal.Retry, hostapi.RetryNever)
	}
	if result.Refusal.Message == "" {
		t.Error("the refusal carries no readable message")
	}
	if result.Events == nil || len(result.Events) != 0 {
		t.Errorf("a refusal answered events %v, want an empty page", result.Events)
	}
	if result.HasMore || result.NextCursor != "" || result.Reset != "" {
		t.Errorf("a refusal answered a page: %+v", result.HostEventsPage)
	}
}

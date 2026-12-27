package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func measuredAdmission(id string) RequestAdmission {
	a := mainAdmission("s", id)
	a.Effort = &RequestEffort{Source: "default"}
	a.Prefix = &PrefixShape{Route: sha("a"), System: sha("b"), State: sha("c"), Tools: a.ToolSpecsDigest, Mode: "full"}
	return a
}

func TestPrefixPredecessorIsOrderedDurableAndSessionScoped(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	gapSession(t, s, "s", "running", "")
	gapSession(t, s, "other", "running", "")
	admit(t, s, mainAdmission("s", "legacy"))
	first := admit(t, s, measuredAdmission("z-first"))
	if first.Prefix == nil || first.Prefix.PreviousRequestID != "legacy" || !slices.Equal(first.Prefix.Reasons, []string{PrefixReasonUnmeasured}) {
		t.Fatalf("invented a comparison with an unmeasured request: %+v", first.Prefix)
	}
	if err := s.SettleRequest(ctx, first.RequestID, Settlement{To: RequestUnknown, Reason: "lost_reply"}); err != nil {
		t.Fatal(err)
	}
	admit(t, s, autoAdmission("s", "judge"))
	admit(t, s, measuredAdmission("never-sent"))
	if err := s.SettleRequest(ctx, "never-sent", Settlement{To: RequestFailed, Reason: "recovery_not_dispatched"}); err != nil {
		t.Fatal(err)
	}
	other := measuredAdmission("other-first")
	other.SessionID = "other"
	if p := admit(t, s, other).Prefix; p == nil || p.PreviousRequestID != "" || !slices.Equal(p.Reasons, []string{PrefixReasonFirst}) {
		t.Fatalf("cross-session predecessor: %+v", p)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	got, err := s2.Request(ctx, first.RequestID)
	if err != nil || got.State != RequestUnknown || !reflect.DeepEqual(got.Prefix, first.Prefix) {
		t.Fatalf("reopened unknown request: %+v, %v", got, err)
	}
	next := measuredAdmission("a-next")
	next.LastSeq = i64(99) // Appending history alone does not say anything about cache usage.
	if p := admit(t, s2, next).Prefix; p == nil || p.PreviousRequestID != first.RequestID || !slices.Equal(p.Reasons, []string{PrefixReasonSameObserved}) {
		t.Fatalf("compared to a skipped request, or classified suffix growth as drift: %+v", p)
	}
	next.RequestID = "changed"
	next.Prefix.Tools, next.ToolSpecsDigest = sha("e"), sha("e")
	next.FirstSeq, next.Prefix.FirstSeq = i64(2), 2
	next.Prefix.System, next.Prefix.State, next.Prefix.Route = sha("1"), sha("2"), sha("3")
	next.Prefix.Mode, next.Prefix.ReceiptNotes, next.Prefix.CacheTTL = "compact", true, "5m"
	next.Effort = &RequestEffort{Source: "override", Requested: "low", Effective: "low", Encoding: "named:low"}
	next.Prefix.Effort = "low"
	want := []string{PrefixReasonRoute, PrefixReasonSystem, PrefixReasonState, PrefixReasonTools, PrefixReasonProjection, PrefixReasonWindowStart, PrefixReasonEffort, PrefixReasonCachePolicy}
	if p := admit(t, s2, next).Prefix; p == nil || p.PreviousRequestID != "a-next" || !slices.Equal(p.Reasons, want) {
		t.Fatalf("changed prefix %+v, want %v", p, want)
	}
	addFence(t, s2, SourceSession, "s")
	next.RequestID = "fenced"
	if got, err := s2.AdmitRequest(ctx, next); !errors.Is(err, ErrFenced) || got.State != RequestFailed || got.Prefix != nil {
		t.Fatalf("fenced send acquired a measurement: %+v %v", got, err)
	}
}

func TestPrefixObservationSequenceFormat26(t *testing.T) {
	store := provStore(t)
	gapSession(t, store, "s", "running", "")
	admit(t, store, measuredAdmission("legacy"))
	// Literal pre-view shape: decode checks byte-for-byte re-encoding. Do not
	// construct the fixture by marshaling the current Go type.
	old := `{"version":1,"shape":{"route":"` + sha("a") + `","system":"` + sha("b") + `","state":"` + sha("c") + `","tools":"` + sha("b") + `","mode":"full","receiptNotes":false,"disableCache":false,"cacheTtl":"","firstSeq":0,"effort":""},"reasons":["first_request"]}`
	if _, err := store.db.Exec(`UPDATE request_envelopes SET prefix_evidence_json=? WHERE request_id='legacy'`, old); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Request(t.Context(), "legacy"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id, view, want string
		first          int64
	}{
		{"first", "abcdef", "same_observed_shape", 0},
		{"append", "abcdefuvwxyz", "same_observed_shape", 0},
		{"unchanged", "abcdefuvwxyz", "same_observed_shape", 0},
		{"replace", "ghijkluvwxyz", "view_reset", 0},
		{"drop", "ghijkl", "view_reset", 0},
		{"reset", "", "view_reset", 0},
		{"another", "uvwxyz", "same_observed_shape", 0},
		{"move", "abcdef", "window_start_changed", 1},
	} {
		a := measuredAdmission(tc.id)
		a.FirstSeq, a.Prefix.FirstSeq = i64(tc.first), tc.first
		encoded, _ := json.Marshal(map[string][]byte{"view": []byte(tc.view)})
		if err := json.Unmarshal(encoded, a.Prefix); err != nil {
			t.Fatal(err)
		}
		admit(t, store, a)
		got, err := store.Request(t.Context(), tc.id)
		if err != nil || got.Prefix == nil || !slices.Equal(got.Prefix.Reasons, []string{tc.want}) {
			t.Fatalf("%s: %+v, %v; want %s", tc.id, got.Prefix, err, tc.want)
		}
	}
	for _, n := range []int{1, MaxEnvelopeRefs * 6, MaxEnvelopeRefs*6 + 6} {
		a := measuredAdmission(strings.Repeat("z", MaxIDBytes))
		encoded, _ := json.Marshal(map[string][]byte{"view": bytes.Repeat([]byte{255}, n)})
		if err := json.Unmarshal(encoded, a.Prefix); err != nil {
			t.Fatal(err)
		}
		if n != MaxEnvelopeRefs*6 {
			if err := a.validate(); !errors.Is(err, ErrInvalid) {
				t.Fatalf("invalid view length %d allowed: %v", n, err)
			}
			continue
		}
		p := &PrefixEvidence{Version: 1, Shape: *a.Prefix, PreviousRequestID: a.RequestID,
			Reasons: []string{PrefixReasonRoute, PrefixReasonSystem, PrefixReasonState, PrefixReasonTools, PrefixReasonProjection, "view_reset", PrefixReasonEffort, PrefixReasonCachePolicy}}
		p.Shape.Mode, p.Shape.Effort, p.Shape.CacheTTL, p.Shape.FirstSeq = "compact", "minimal", "1h", 1<<63-1
		p.Shape.Folds = sha("c")
		raw, _ := json.Marshal(p)
		if _, err := decodePrefixEvidence(string(raw)); err != nil || len(raw) > 2048 || !bytes.Contains(raw, []byte(`"view":`)) {
			t.Fatalf("maximum shape: %d bytes, err=%v", len(raw), err)
		}
	}
}

func TestPrefixFoldChangeAtSameStart(t *testing.T) {
	old := *measuredAdmission("shape").Prefix
	old.View = []byte("abcdef")
	for _, tc := range []struct{ before, after, reason string }{
		{"", sha("a"), PrefixReasonProjection},
		{sha("a"), sha("b"), PrefixReasonProjection},
		{sha("b"), sha("b"), PrefixReasonSameObserved},
		{sha("b"), "", PrefixReasonProjection},
	} {
		prev, next := old, old
		prev.Folds, next.Folds = tc.before, tc.after
		if got := comparePrefix(prev, next); !slices.Equal(got, []string{tc.reason}) {
			t.Errorf("fold comparison %q -> %q: got %v", tc.before, tc.after, got)
		}
	}
	old.Folds = "untrusted anchor text"
	raw, err := json.Marshal(PrefixEvidence{Version: 1, Shape: old, Reasons: []string{PrefixReasonFirst}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decodePrefixEvidence(string(raw)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("accepted a body instead of a fold fingerprint: %v", err)
	}
}

func TestPrefixConcurrentAdmissionsFormOneChain(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	var stores [2]*Store
	for i := range stores {
		var err error
		stores[i], err = Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer stores[i].Close()
	}
	gapSession(t, stores[0], "s", "running", "")
	start := make(chan struct{})
	type result struct {
		env RequestEnvelope
		err error
	}
	done := make(chan result, 2)
	for i, id := range []string{"first-writer", "second-writer"} {
		go func() {
			<-start
			env, err := stores[i].AdmitRequest(ctx, measuredAdmission(id))
			done <- result{env, err}
		}()
	}
	close(start)
	a, b := <-done, <-done
	if a.err != nil || b.err != nil || a.env.Prefix == nil || b.env.Prefix == nil {
		t.Fatalf("admission errors or missing receipt: %+v %+v", a, b)
	}
	if b.env.Prefix.PreviousRequestID == "" {
		a, b = b, a
	}
	if a.env.Prefix.PreviousRequestID != "" || b.env.Prefix.PreviousRequestID != a.env.RequestID || !slices.Equal(b.env.Prefix.Reasons, []string{PrefixReasonSameObserved}) {
		t.Fatalf("forked predecessor chain: %+v %+v", a.env.Prefix, b.env.Prefix)
	}
}

func TestPrefixCorruptPredecessorRefusesNewAdmission(t *testing.T) {
	s := provStore(t)
	ctx := context.Background()
	gapSession(t, s, "s", "running", "")
	admit(t, s, measuredAdmission("old"))
	var raw string
	if err := s.db.QueryRow(`SELECT prefix_evidence_json FROM request_envelopes WHERE request_id='old'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	for _, broken := range []string{`{}`, strings.Replace(raw, `"receiptNotes":false,`, "", 1), strings.Replace(raw, `"mode":"full"`, `"mode":"private-text"`, 1), strings.Replace(raw, `"first_request"`, `"same_observed_shape"`, 1)} {
		if _, err := s.db.Exec(`UPDATE request_envelopes SET prefix_evidence_json=? WHERE request_id='old'`, broken); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Request(ctx, "old"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("read corrupt prefix: %v", err)
		}
		if _, err := s.AdmitRequest(ctx, measuredAdmission("new")); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted corrupt predecessor: %v", err)
		}
		if _, err := s.Request(ctx, "new"); !errors.Is(err, ErrRequestNotFound) {
			t.Fatalf("failed comparison left partial admission: %v", err)
		}
	}
}

package session

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const effectPreRefSentinel = "private-pre-ref-must-not-be-shown"

var effectKeys = []string{"executionId", "runId", "tool", "argsDigest", "hasPreState"}

// unknownEffectFixture is a native child with two unresolved effects of its own, a completed tool, and a bystander's unknown
// effect that must never be listed for this child.
func unknownEffectFixture(t *testing.T) (*Store, string) {
	t.Helper()
	ctx := context.Background()
	store, child := reconcileFixture(t)
	settledFixture(t, store, child)
	later := execAdmission(child, "later-effect", "from-model")
	later.RunID, later.ToolName, later.ArgsDigest, later.PreRef = "prior-run", "bash", sha("b"), effectPreRefSentinel
	if err := store.AdmitExecution(ctx, later); err != nil {
		t.Fatal(err)
	}
	done := execAdmission(child, "done-tool", "from-model")
	if err := store.AdmitExecution(ctx, done); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `UPDATE derived_origins SET outcome = 'completed' WHERE execution_id = 'done-tool'`); err != nil {
		t.Fatal(err)
	}
	gapSession(t, store, "bystander", "idle", "")
	admit(t, store, mainAdmission("bystander", "b-req"))
	if err := store.AdmitExecution(ctx, execAdmission("bystander", "foreign-effect", "b-req")); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `UPDATE derived_origins SET outcome = 'outcome_unknown' WHERE execution_id = 'foreign-effect'`); err != nil {
		t.Fatal(err)
	}
	return store, child
}

// checkEffectKeys requires every effect of a page to carry exactly the public keys, with an allowlisted shape.
func checkEffectKeys(t *testing.T, page ChildEffectPage) {
	t.Helper()
	raw, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Effects []map[string]json.RawMessage `json:"effects"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, e := range doc.Effects {
		if len(e) != len(effectKeys) {
			t.Fatalf("an effect carries %d keys, want %d", len(e), len(effectKeys))
		}
		for _, k := range effectKeys {
			if _, ok := e[k]; !ok {
				t.Fatalf("an effect misses key %s", k)
			}
		}
	}
}

// checkBodyFree refuses a page that carries a pre-state reference, a body, a path, a command or another session's identifiers.
func checkBodyFree(t *testing.T, page ChildEffectPage) {
	t.Helper()
	raw, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	for _, sentinel := range []string{effectPreRefSentinel, "done-tool", "foreign-effect", "note.txt", "fixture", "command", "objective", "pre_ref"} {
		if strings.Contains(string(raw), sentinel) {
			t.Fatalf("a page exposes %q", sentinel)
		}
	}
}

func TestChildUnknownEffectsListIsScopedAndBodyFree(t *testing.T) {
	ctx := context.Background()
	store, child := unknownEffectFixture(t)
	query := ChildEffectQuery{RunID: "run1", RunEpoch: 1, Limit: 1}
	if page, err := store.ListNativeChildUnknownEffects(ctx, "p", child, query); err == nil || len(page.Effects) != 0 {
		t.Fatal("listing before reconciliation was not refused with an empty page")
	}
	report, err := store.ReconcileNativeChild(ctx, "p", child)
	if err != nil || report.Decision != ChildNeedsInspection || report.UnknownExecutions != 2 {
		t.Fatalf("reconciliation decision %q with %d unknown effects (%v), want needs_inspection with 2", report.Decision, report.UnknownExecutions, err)
	}
	baseline := transcriptRows(t, store, child)
	want1 := UnknownChildEffect{ExecutionID: "pending-write", RunID: "run1", Tool: "write_file", ArgsDigest: sha("d"), HasPreState: true}
	want2 := UnknownChildEffect{ExecutionID: "later-effect", RunID: "prior-run", Tool: "bash", ArgsDigest: sha("b"), HasPreState: true}
	first, err := store.ListNativeChildUnknownEffects(ctx, "p", child, query)
	if err != nil || len(first.Effects) != 1 || first.Next == 0 || first.Effects[0] != want1 {
		t.Fatalf("first page does not carry the expected effect (%v)", err)
	}
	second, err := store.ListNativeChildUnknownEffects(ctx, "p", child, ChildEffectQuery{RunID: "run1", RunEpoch: 1, After: first.Next, Limit: 1})
	if err != nil || len(second.Effects) != 1 || second.Effects[0] != want2 || second.Next != 0 {
		t.Fatalf("second page does not carry the expected effect (%v)", err)
	}
	past, err := store.ListNativeChildUnknownEffects(ctx, "p", child, ChildEffectQuery{RunID: "run1", RunEpoch: 1, After: second.Next + 1000})
	if err != nil || len(past.Effects) != 0 || past.Next != 0 {
		t.Fatalf("past-end page is not empty (%v)", err)
	}
	checkEffectKeys(t, first)
	checkEffectKeys(t, second)
	checkBodyFree(t, first)
	checkBodyFree(t, second)
	if transcriptRows(t, store, child) != baseline {
		t.Fatal("reading the pages appended transcript rows")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(filepath.Dir(store.Path()))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	again, err := reopened.ListNativeChildUnknownEffects(ctx, "p", child, ChildEffectQuery{RunID: "run1", RunEpoch: 1, After: first.Next, Limit: 1})
	if err != nil || len(again.Effects) != 1 || again.Effects[0] != want2 || again.Next != 0 {
		t.Fatalf("second page after reopen does not carry the same effect (%v)", err)
	}
	checkReconcileState(t, reopened, child, "interrupted", RequestUnknown, OutcomeUnknown, "files:1:"+sha("a"), baseline)
}

// A legacy effect admitted without a run identity or a pre-state lists with neither.
func TestChildUnknownEffectsListLegacyRunIsBodyFree(t *testing.T) {
	ctx := context.Background()
	store, child := reconcileFixture(t)
	settledFixture(t, store, child)
	legacy := execAdmission(child, "legacy-exec", "from-model")
	legacy.RunID, legacy.PreRef, legacy.PreUnavailable = "", "", true
	if err := store.AdmitExecution(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReconcileNativeChild(ctx, "p", child); err != nil {
		t.Fatal(err)
	}
	page, err := store.ListNativeChildUnknownEffects(ctx, "p", child, ChildEffectQuery{RunID: "run1", RunEpoch: 1})
	if err != nil || len(page.Effects) != 2 {
		t.Fatalf("page carries %d effects (%v), want the pending write and the legacy effect", len(page.Effects), err)
	}
	var got UnknownChildEffect
	found := false
	for _, e := range page.Effects {
		if e.ExecutionID == "legacy-exec" {
			got, found = e, true
		}
	}
	if !found || got.RunID != "" || got.HasPreState {
		t.Fatal("the legacy effect carries a run or pre-state it never recorded")
	}
	checkBodyFree(t, page)
}

func TestChildUnknownEffectsListRefusesUnsafeReads(t *testing.T) {
	ctx := context.Background()
	query := ChildEffectQuery{RunID: "run1", RunEpoch: 1}
	type refusal struct {
		want  error
		setup func(t *testing.T, s *Store, c string) (string, string, ChildEffectQuery)
	}
	cases := map[string]refusal{
		"wrong parent": {ErrChildLaunchContract, func(t *testing.T, s *Store, c string) (string, string, ChildEffectQuery) {
			return "other", c, query
		}},
		"epoch mismatch": {ErrRunSuperseded, func(t *testing.T, s *Store, c string) (string, string, ChildEffectQuery) {
			q := query
			q.RunEpoch = 2
			return "p", c, q
		}},
		"run mismatch": {ErrRunSuperseded, func(t *testing.T, s *Store, c string) (string, string, ChildEffectQuery) {
			q := query
			q.RunID = "other"
			return "p", c, q
		}},
		"empty run": {ErrInvalid, func(t *testing.T, s *Store, c string) (string, string, ChildEffectQuery) {
			q := query
			q.RunID = ""
			return "p", c, q
		}},
		"negative after": {ErrInvalid, func(t *testing.T, s *Store, c string) (string, string, ChildEffectQuery) {
			q := query
			q.After = -1
			return "p", c, q
		}},
		"over limit": {ErrInvalid, func(t *testing.T, s *Store, c string) (string, string, ChildEffectQuery) {
			q := query
			q.Limit = 101
			return "p", c, q
		}},
		"negative limit": {ErrInvalid, func(t *testing.T, s *Store, c string) (string, string, ChildEffectQuery) {
			q := query
			q.Limit = -1
			return "p", c, q
		}},
		"malformed tool identity": {ErrInvalid, func(t *testing.T, s *Store, c string) (string, string, ChildEffectQuery) {
			if _, err := s.db.ExecContext(ctx, `UPDATE derived_origins SET tool_name = 'private body must not be emitted' WHERE execution_id = 'later-effect'`); err != nil {
				t.Fatal(err)
			}
			return "p", c, query
		}},
		"fenced child": {ErrFenced, func(t *testing.T, s *Store, c string) (string, string, ChildEffectQuery) {
			if _, err := s.RevokeSession(ctx, c, "fixture"); err != nil {
				t.Fatal(err)
			}
			return "p", c, query
		}},
		"completed child": {ErrInvalidTransition, func(t *testing.T, s *Store, c string) (string, string, ChildEffectQuery) {
			if _, err := s.db.ExecContext(ctx, `UPDATE sessions SET status = 'completed' WHERE id = ?`, c); err != nil {
				t.Fatal(err)
			}
			return "p", c, query
		}},
		"unresolved job": {ErrInvalidTransition, func(t *testing.T, s *Store, c string) (string, string, ChildEffectQuery) {
			if err := s.InsertJob(ctx, Job{ID: "job-open", SessionID: c, RunID: "run1", Source: JobSourceAgent, State: JobQueued,
				Command: "offline fixture", Workspace: t.TempDir(), RunnerID: "fixture-owner", RunnerPID: os.Getpid(), CreatedAt: time.Now().UTC()}, 0, 0); err != nil {
				t.Fatal(err)
			}
			return "p", c, query
		}},
		"outstanding admission": {ErrInvalidTransition, func(t *testing.T, s *Store, c string) (string, string, ChildEffectQuery) {
			admit(t, s, mainAdmission(c, "still-admitted"))
			return "p", c, query
		}},
		"outstanding execution": {ErrInvalidTransition, func(t *testing.T, s *Store, c string) (string, string, ChildEffectQuery) {
			if err := s.AdmitExecution(ctx, execAdmission(c, "open-exec", "from-model")); err != nil {
				t.Fatal(err)
			}
			return "p", c, query
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			store, child := unknownEffectFixture(t)
			if _, err := store.ReconcileNativeChild(ctx, "p", child); err != nil {
				t.Fatal(err)
			}
			parent, id, q := c.setup(t, store, child)
			page, err := store.ListNativeChildUnknownEffects(ctx, parent, id, q)
			if err == nil || len(page.Effects) != 0 || page.Next != 0 {
				t.Fatalf("%s was not refused", name)
			}
			if !errors.Is(err, c.want) {
				t.Fatalf("%s: refusal is not the expected category", name)
			}
		})
	}
	t.Run("interrupted without unknown effects", func(t *testing.T) {
		store, child := reconcileFixture(t)
		if _, err := store.ReconcileNativeChild(ctx, "p", child); err != nil {
			t.Fatal(err)
		}
		page, err := store.ListNativeChildUnknownEffects(ctx, "p", child, query)
		if err != nil || len(page.Effects) != 0 || page.Next != 0 {
			t.Fatalf("empty page is not a stable positive (%v)", err)
		}
	})
}

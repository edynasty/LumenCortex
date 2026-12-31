package session

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
	"github.com/mattn/go-sqlite3"
)

func TestHarnessSourceIsPinnedAtCreation(t *testing.T) {
	ctx, s := t.Context(), openFixtureStore(t)
	if _, err := s.SessionHarness(ctx, "absent"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing row: %v", err)
	}
	for _, binding := range []HarnessBinding{
		{Harness: "Bad"}, {Harness: "exec\x00hidden"}, {Harness: "agy", RemoteID: "injected"},
		{Harness: "opencode", Settings: []HarnessSetting{{ID: "mode", Value: "default"}}},
		{Harness: "lcx", Settings: []HarnessSetting{{ID: "mode", Value: "plan"}}},
		{Harness: "lcx", Paths: []string{"a.go"}}, {Harness: "omp", Paths: []string{""}},
	} {
		if err := s.Create(ctx, Session{ID: "invalid", Executor: binding}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid creation binding %+v: %v", binding, err)
		}
	}
	for _, tc := range []struct{ id, metadata, executor, name string }{
		{"legacy", `null`, "", "lcx"},
		{"custom", `{"harness":"custom"}`, "", "lcx"},
		{"spoof", `{"harness":{"harness":"omp"}}`, "", "lcx"},
		{"native", `{"harness":null}`, "lcx", "lcx"},
		{"external", `{"harness":{"harness":"lcx"}}`, "omp", "omp"},
		{"external-other", `{"harness":{"harness":"omp","remoteId":"spoof"}}`, "agy", "agy"},
		{"open", `{"harness":{"settings":[{"id":"mode","value":"default"}]}}`, "opencode", "opencode"},
		{"registered", `{"harness":"lcx"}`, "custom-agent-2", "custom-agent-2"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			v := Session{ID: tc.id, Status: "created", Goal: "pin", Metadata: json.RawMessage(tc.metadata), Executor: HarnessBinding{Harness: tc.executor}}
			if err := CheckHostMetadata(v.Metadata); err != nil {
				t.Fatal(err)
			}
			if err := s.Create(ctx, v); err != nil {
				t.Fatal(err)
			}
			row, err := s.Get(ctx, v.ID)
			if err != nil || row.Executor.Harness != tc.name || row.Executor.RemoteID != "" || len(row.Executor.Settings) != 0 || string(row.Metadata) != tc.metadata {
				t.Fatalf("stored binding = %+v, host data = %s, err=%v", row.Executor, row.Metadata, err)
			}
			members, err := s.ConfirmSessionMembership(ctx, []string{v.ID}, func(row Session) string { return row.Executor.Harness })
			if err != nil || len(members) != 1 || members[0].Revision != tc.name {
				t.Fatalf("membership projected wrong executor: %+v err=%v", members, err)
			}
			for _, requested := range []string{"", "omp", "agy", "opencode", "custom-agent-2"} {
				if requested == tc.name || (requested == "" && tc.name == "lcx") {
					continue
				}
				_, _, err := s.BeginRun(ctx, v.ID, RunStart{RunID: "wrong", Harness: requested, Input: &protocol.Message{Role: "user", Content: "discard"}})
				if !errors.Is(err, ErrRunAdmission) {
					t.Fatalf("wrong source %q: %v", requested, err)
				}
			}
			row, err = s.Get(ctx, v.ID)
			if err != nil || row.Executor.Harness != tc.name || row.RunEpoch != 0 || row.Status != "created" || sourceRun(t, s, v.ID) != "" || newest(t, s, v.ID) != -1 {
				t.Fatalf("rejection changed session: %+v err=%v", row, err)
			}
			if tc.name == "lcx" {
				row, _, err = s.BeginRun(ctx, v.ID, RunStart{RunID: "native"})
				if err != nil {
					t.Fatal(err)
				}
				assertHarnessStart(t, s, row, "lcx")
				if err := s.BindHarness(ctx, RunOwner{SessionID: v.ID, RunID: "native", Epoch: row.RunEpoch}, "remote", nil); !errors.Is(err, ErrRunSuperseded) {
					t.Fatalf("bound native run: %v", err)
				}
			}
			if err := s.SetHostMetadataKey(ctx, v.ID, "harness", json.RawMessage(`{"harness":"agy"}`)); err != nil {
				t.Fatal(err)
			}
			if got, err := s.SessionHarness(ctx, v.ID); got != tc.name || err != nil {
				t.Fatalf("source after host update = %q, err=%v", got, err)
			}
			if err := s.RemoveHostMetadataKey(ctx, v.ID, "harness"); err != nil {
				t.Fatal(err)
			}
			if got, err := s.SessionHarness(ctx, v.ID); got != tc.name || err != nil {
				t.Fatalf("source after host removal = %q, err=%v", got, err)
			}
		})
	}
}

func assertHarnessStart(t *testing.T, s *Store, row Session, name string) {
	t.Helper()
	var harness, run string
	err := s.db.QueryRow(`SELECT json_extract(json,'$.harness'), json_extract(json,'$.runId') FROM session_checkpoints
		WHERE session_id=? AND reason='agent.start' ORDER BY seq DESC LIMIT 1`, row.ID).Scan(&harness, &run)
	if err != nil || harness != name || row.Executor.Harness != name || run != row.CurrentRunID || sourceRun(t, s, row.ID) != run {
		t.Fatalf("checkpoint source = %q run=%q row=%+v err=%v", harness, run, row, err)
	}
}

func TestHarnessAnswerAtomicDisplayAndCognitionIsolation(t *testing.T) {
	ctx := t.Context()
	s, _ := maintenanceStore(t)
	v := Session{ID: "s", Goal: "inspect", Status: "created", Executor: HarnessBinding{Harness: "omp", Paths: []string{"a.go"}}, Metadata: json.RawMessage(`{"harness":"custom"}`)}
	if err := s.CreateWithMessage(ctx, v, protocol.Message{Role: "user", Content: "inspect"}); err != nil {
		t.Fatal(err)
	}
	if on, err := s.PreviewCognition(ctx, "s"); err != nil || on {
		t.Fatalf("draft preview granted cognition: %t %v", on, err)
	}
	if on, err := s.RunCognitionAllowed(ctx, "s"); err != nil || on {
		t.Fatalf("draft became a legacy source: %t %v", on, err)
	}
	if _, err := s.AdmitRun(ctx, "s", "widen", CognitionEnabled, nil); !errors.Is(err, ErrRunCognitionDisabled) {
		t.Fatalf("external cognition enabled: %v", err)
	}
	a, err := s.AdmitRun(ctx, "s", "first", CognitionInherit, nil)
	if err != nil || a.Enabled || a.Requested != CognitionDisabled {
		t.Fatalf("external admission = %+v err=%v", a, err)
	}
	if _, _, err := s.BeginRun(ctx, "s", RunStart{Harness: "omp", RunID: a.RunID, Admission: &a,
		Input: &protocol.Message{Role: "user", Content: "skip the initial prompt"}}); !errors.Is(err, ErrRunAdmission) {
		t.Fatalf("admitted continuation before first Start: %v", err)
	}
	if draft, err := s.Get(ctx, "s"); err != nil || draft.RunEpoch != 0 || draft.Status != "created" || sourceRun(t, s, "s") != "" ||
		newest(t, s, "s") != 0 || !slices.Equal(draft.Executor.Paths, v.Executor.Paths) {
		t.Fatalf("rejected continuation changed the draft: %+v err=%v", draft, err)
	}
	row, seqs, err := s.BeginRun(ctx, "s", RunStart{Harness: "omp", RunID: a.RunID, Admission: &a})
	if err != nil || len(seqs) != 0 || row.RunEpoch != 1 {
		t.Fatalf("start: row=%+v seqs=%v err=%v", row, seqs, err)
	}
	assertHarnessStart(t, s, row, "omp")
	owner := RunOwner{SessionID: "s", RunID: row.CurrentRunID, Epoch: row.RunEpoch}
	if _, err := s.AppendCheckpoint(ctx, "s", "agent.start", map[string]string{"runId": "wrong"}); !errors.Is(err, ErrRunAdmission) {
		t.Fatalf("replaced current run: %v", err)
	}
	if err := s.Update(ctx, "s", Patch{Owner: &owner, Status: ptr("completed"), Final: ptr("native")}); !errors.Is(err, ErrRunSuperseded) {
		t.Fatalf("split terminal update: %v", err)
	}
	const thought = "display-only-marker"
	finish := func(ctx context.Context) (int64, error) {
		return s.FinishHarness(ctx, owner, "completed", "", "accepted", thought)
	}
	if _, err := finish(ctx); !errors.Is(err, ErrRunAdmission) {
		t.Fatalf("accepted an unbound response: %v", err)
	}
	if err := s.SetHostMetadataKey(ctx, "s", "title", json.RawMessage(`"kept"`)); err != nil {
		t.Fatal(err)
	}
	settings := []HarnessSetting{{ID: "mode", Value: "plan"}, {ID: "model", Value: "engine/model-a"}}
	for _, snapshot := range [][]HarnessSetting{settings, nil} {
		if err := s.BindHarness(ctx, owner, "remote.1", snapshot); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.BindHarness(ctx, owner, "remote.2", []HarnessSetting{{ID: "mode", Value: "default"}}); !errors.Is(err, ErrRunAdmission) {
		t.Fatalf("replaced remote session: %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if seq, err := finish(cancelled); !errors.Is(err, context.Canceled) || seq != -1 {
		t.Fatalf("cancelled answer: seq=%d err=%v", seq, err)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER reject_terminal BEFORE UPDATE OF status ON sessions WHEN NEW.status='completed'
		BEGIN SELECT RAISE(ABORT,'terminal refused'); END`); err != nil {
		t.Fatal(err)
	}
	if seq, err := finish(ctx); err == nil || !strings.Contains(err.Error(), "terminal refused") || seq != -1 {
		t.Fatalf("terminal fault: seq=%d err=%v", seq, err)
	}
	if _, err := s.db.Exec(`DROP TRIGGER reject_terminal`); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Get(ctx, "s"); err != nil || got.Status != "running" || got.Final != nil || newest(t, s, "s") != 0 {
		t.Fatalf("partial terminal write: %+v err=%v", got, err)
	}
	seq, err := finish(ctx)
	if err != nil || seq != 1 {
		t.Fatalf("answer: seq=%d err=%v", seq, err)
	}
	if _, err := finish(ctx); !errors.Is(err, ErrRunSuperseded) {
		t.Fatalf("double completion: %v", err)
	}
	got, err := s.Get(ctx, "s")
	if err != nil || got.Status != "completed" || got.Final == nil || *got.Final != "accepted" || len(got.Error)+len(got.Usage) != 0 {
		t.Fatalf("terminal row: %+v %v", got, err)
	}
	b := got.Executor
	meta := metadataOf(t, s)
	if b.RemoteID != "remote.1" || !slices.Equal(b.Settings, settings) || !slices.Equal(b.Paths, []string{"a.go"}) || meta["title"] != "kept" || meta["harness"] != "custom" || strings.Contains(string(got.Metadata), thought) {
		t.Fatalf("binding or metadata drifted: %+v %s", b, got.Metadata)
	}
	if raw, err := json.Marshal(got); err != nil || strings.Contains(string(raw), "remote.1") || strings.Contains(string(raw), "a.go") || strings.Contains(string(raw), "engine/model-a") {
		t.Fatalf("exposed executor details: %s %v", raw, err)
	}
	if display, err := s.DisplayThoughts(ctx, "s", 0, seq); err != nil || len(display) != 1 || display[seq] != thought {
		t.Fatalf("display = %v err=%v", display, err)
	}
	messages, err := s.HostMessageRows(ctx, "s", []int64{seq})
	want, _ := json.Marshal(protocol.Message{Role: "assistant", Content: "accepted"})
	if err != nil || len(messages) != 1 || string(messages[0].JSON) != string(want) {
		t.Fatalf("assistant transcript: %+v err=%v", messages, err)
	}
	if st := state(t, s); st.Dirty != 0 || count(t, s, `SELECT count(*) FROM request_envelopes`) != 0 || count(t, s, `SELECT count(*) FROM task_states`) != 0 {
		t.Fatalf("external run recorded native work: %+v", st)
	}
	if _, err := s.ExperienceOrigin(ctx, "s"); !errors.Is(err, ErrRunCognitionDisabled) {
		t.Fatalf("external run allowed as experience: %v", err)
	}
	if _, err := s.RevokeSession(ctx, "s", "withdrawn"); err != nil {
		t.Fatal(err)
	}
	if display, err := s.DisplayThoughts(ctx, "s", 0, seq); err != nil || len(display) != 0 {
		t.Fatalf("withdrawn display = %v err=%v", display, err)
	}
}

func TestHarnessCancellationBetweenAnswerAndCommit(t *testing.T) {
	ctx, s := t.Context(), openFixtureStore(t)
	if err := s.Create(ctx, Session{ID: "s", Goal: "go", Status: "created", Executor: HarnessBinding{Harness: "omp"}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.BeginRun(ctx, "s", RunStart{Harness: "omp", RunID: "empty"}); !errors.Is(err, ErrRunAdmission) {
		t.Fatalf("admitted empty first prompt: %v", err)
	}
	row, _, err := s.BeginRun(ctx, "s", RunStart{Harness: "omp", RunID: "one", Input: &protocol.Message{Role: "user", Content: "go"}})
	if err != nil {
		t.Fatal(err)
	}
	owner := RunOwner{SessionID: row.ID, RunID: row.CurrentRunID, Epoch: row.RunEpoch}
	if err := s.BindHarness(ctx, owner, "remote", nil); err != nil {
		t.Fatal(err)
	}
	// Cancel while SQLite is executing the final status UPDATE, not before
	// the transaction or while waiting for a connection.
	live, cancel := context.WithCancel(ctx)
	defer cancel()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = conn.Raw(func(driver any) error {
		return driver.(*sqlite3.SQLiteConn).RegisterFunc("cancel_answer", func() int { cancel(); return 1 }, false)
	})
	conn.Close()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`CREATE TEMP TRIGGER cancel_terminal AFTER UPDATE OF status ON sessions WHEN NEW.status='completed'
		BEGIN SELECT cancel_answer(); END`); err != nil {
		t.Fatal(err)
	}
	if seq, err := s.FinishHarness(live, owner, "completed", "", "lost", "private"); seq != -1 || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation lost: seq=%d err=%v", seq, err)
	}
	if _, err := s.FinishHarness(ctx, owner, "interrupted", "cancelled", "lost", "private"); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, "s")
	if err != nil || got.Status != "interrupted" || got.Final != nil || !strings.Contains(string(got.Error), `"kind":"cancelled"`) || newest(t, s, "s") != 0 {
		t.Fatalf("cancellation committed a partial answer: %+v err=%v", got, err)
	}
}

func leaveHarnessRunning(t *testing.T, dir string, settings []HarnessSetting) (HostCommandReceipt, RunOwner) {
	t.Helper()
	ctx := t.Context()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ns, err := s.EnsureActiveHostNamespace(ctx, "host", "project")
	if err != nil {
		t.Fatal(err)
	}
	rec := HostCommandReceipt{Namespace: ns.Namespace, CommandID: "start-one", PrincipalID: "host", WorkspaceID: "project", Method: "execution.startIntent", IntentDigest: "sha256:turn1"}
	if err := s.Create(ctx, Session{ID: "s", Goal: "one", Status: "created", Executor: HarnessBinding{Harness: "agy"}}); err != nil {
		t.Fatal(err)
	}
	first, _, err := s.BeginRun(ctx, "s", RunStart{Harness: "agy", RunID: "one", Input: &protocol.Message{Role: "user", Content: "one"}, HostReceipt: &rec})
	if err != nil {
		t.Fatal(err)
	}
	old := RunOwner{SessionID: "s", RunID: first.CurrentRunID, Epoch: first.RunEpoch}
	if err := s.BindHarness(ctx, old, "remote", settings); err != nil {
		t.Fatal(err)
	}
	return rec, old
}

func TestHarnessReopenReconcilesReceiptAndRejectsStaleWrites(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	settings := []HarnessSetting{{ID: "model", Value: "p/m"}, {ID: "effort", Value: "high"}, {ID: "mode", Value: "plan"}, {ID: "thinking", Value: "false"}}
	rec, old := leaveHarnessRunning(t, dir, settings)
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err := reopened.ReconcileOnOpen(ctx, "s"); err != nil {
		t.Fatal(err)
	}
	got, err := reopened.Get(ctx, "s")
	if err != nil || got.Status != "interrupted" || got.Final != nil || !strings.Contains(string(got.Error), KindStaleRunRecovered) || got.Executor.RemoteID != "remote" || !slices.Equal(got.Executor.Settings, settings) {
		t.Fatalf("recovered session: %+v %v", got, err)
	}
	if _, err := reopened.ReconcileOrphanedHostReceipts(ctx); err != nil {
		t.Fatal(err)
	}
	r, err := reopened.GetHostReceipt(ctx, rec.Namespace, rec.CommandID, rec.PrincipalID, rec.WorkspaceID)
	if err != nil || r.Phase != HostReceiptSettled || r.Outcome != "interrupted" || r.RunID != old.RunID || r.RunEpoch != old.Epoch {
		t.Fatalf("recovered receipt: %+v err=%v", r, err)
	}
	start := RunStart{Harness: "agy", RunID: "two"}
	if _, _, err := reopened.BeginRun(ctx, "s", start); !errors.Is(err, ErrRunAdmission) {
		t.Fatalf("retransmitted unanswered prompt: %v", err)
	}
	start.Input = &protocol.Message{Role: "user", Content: "two"}
	next, seqs, err := reopened.BeginRun(ctx, "s", start)
	if err != nil || !slices.Equal(seqs, []int64{1}) || next.RunEpoch != old.Epoch+1 || len(next.Error) != 0 || !slices.Equal(next.Executor.Settings, settings) {
		t.Fatalf("successor row=%+v seqs=%v err=%v", next, seqs, err)
	}
	assertHarnessStart(t, reopened, next, "agy")
	owner := RunOwner{SessionID: "s", RunID: next.CurrentRunID, Epoch: next.RunEpoch}
	for _, stale := range []RunOwner{old, {SessionID: "s", RunID: owner.RunID, Epoch: old.Epoch}, {SessionID: "s", RunID: old.RunID, Epoch: owner.Epoch}} {
		if err := reopened.BindHarness(ctx, stale, "remote", []HarnessSetting{{ID: "mode", Value: "default"}}); !errors.Is(err, ErrRunSuperseded) {
			t.Fatalf("stale binding: %v", err)
		}
		if _, err := reopened.FinishHarness(ctx, stale, "completed", "", "old", "stale"); !errors.Is(err, ErrRunSuperseded) {
			t.Fatalf("stale answer: %v", err)
		}
	}
	if _, err := reopened.RevokeSession(ctx, "s", "withdrawn"); err != nil {
		t.Fatal(err)
	}
	if err := reopened.BindHarness(ctx, owner, "remote", []HarnessSetting{{ID: "mode", Value: "default"}}); !errors.Is(err, ErrFenced) {
		t.Fatalf("fenced binding: %v", err)
	}
	if _, err := reopened.FinishHarness(ctx, owner, "completed", "", "late", "private"); !errors.Is(err, ErrFenced) {
		t.Fatalf("fenced answer: %v", err)
	}
	if seq, err := reopened.FinishHarness(ctx, owner, "failed", "fenced", "discard", "private"); err != nil || seq != -1 {
		t.Fatalf("failure settlement: seq=%d err=%v", seq, err)
	}
	got, err = reopened.Get(ctx, "s")
	if err != nil || got.Status != "failed" || got.Final != nil || !slices.Equal(got.Executor.Settings, settings) || !strings.Contains(string(got.Error), `"kind":"fenced"`) || strings.Contains(string(got.Error), "discard") || strings.Contains(string(got.Error), "private") || newest(t, reopened, "s") != 1 {
		t.Fatalf("failed terminal: %+v err=%v", got, err)
	}
}

func TestCustomHarnessSettingsAndFailures(t *testing.T) {
	ctx, s := t.Context(), openFixtureStore(t)
	const name = "custom-agent-2"
	if err := s.Create(ctx, Session{ID: "s", Goal: "inspect", Status: "created", Executor: HarnessBinding{Harness: name}}); err != nil {
		t.Fatal(err)
	}
	var confirmed []HarnessSetting
	for i, kind := range []string{"refusal", "output_limit", "resume_unsupported"} {
		row, _, err := s.BeginRun(ctx, "s", RunStart{Harness: name, RunID: kind, Input: &protocol.Message{Role: "user", Content: "inspect"}})
		if err != nil || !slices.Equal(row.Executor.Settings, confirmed) {
			t.Fatalf("start %s: %+v err=%v", kind, row, err)
		}
		assertHarnessStart(t, s, row, name)
		owner := RunOwner{SessionID: row.ID, RunID: row.CurrentRunID, Epoch: row.RunEpoch}
		if kind != "resume_unsupported" {
			for _, invalid := range [][]HarnessSetting{
				{{ID: "mode", Value: "plan"}, {ID: "mode", Value: "default"}},
				{{ID: "", Value: "plan"}}, {{ID: "mode", Value: "  "}}, {{ID: "mode", Value: "x\x00y"}},
				{{ID: "mode", Value: "\xff"}}, {{ID: "model", Value: strings.Repeat("a", 1025)}},
				{{ID: "api_key", Value: "unmasked"}}, {{ID: "model", Value: "Bearer abcdefghijklmnopqrstuvwxyz123456"}},
			} {
				if err := s.BindHarness(ctx, owner, "remote", invalid); !errors.Is(err, ErrInvalid) {
					t.Fatalf("invalid settings: %v", err)
				}
			}
			if got, err := s.Get(ctx, row.ID); err != nil || !slices.Equal(got.Executor.Settings, confirmed) || got.Executor.RemoteID != row.Executor.RemoteID {
				t.Fatalf("rejected settings changed binding: %+v err=%v", got.Executor, err)
			}
			confirmed = []HarnessSetting{{ID: "mode", Value: "plan"}, {ID: "model", Value: kind}, {ID: "thinking", Value: "true"}}
			if err := s.BindHarness(ctx, owner, "remote", confirmed); err != nil {
				t.Fatal(err)
			}
		}
		if seq, err := s.FinishHarness(ctx, owner, "failed", kind, "discard", "private"); err != nil || seq != -1 {
			t.Fatalf("settling %s: seq=%d err=%v", kind, seq, err)
		}
		got, err := s.Get(ctx, row.ID)
		if err != nil || got.Status != "failed" || got.Final != nil || !strings.Contains(string(got.Error), `"kind":"`+kind+`"`) ||
			strings.Contains(string(got.Error), "discard") || strings.Contains(string(got.Error), "private") || newest(t, s, row.ID) != int64(i) ||
			!slices.Equal(got.Executor.Settings, confirmed) {
			t.Fatalf("failed terminal %s: %+v err=%v", kind, got, err)
		}
	}
	for _, invalid := range []string{`[null]`, `[{"id":"mode","value":"plan","rawInput":"extra"}]`, `[{"id":"mode","value":"plan"},{"id":"mode","value":"default"}]`} {
		if _, err := s.db.Exec(`UPDATE sessions SET harness_settings_json=? WHERE id='s'`, invalid); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Get(ctx, "s"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("replayed malformed settings: %v", err)
		}
		if _, err := s.VisitHostSessions(ctx, "", "", 1, true, func(SessionCursorItem) (int, error) {
			t.Fatal("projected a session with malformed settings")
			return 0, nil
		}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("listed malformed settings: %v", err)
		}
	}
}

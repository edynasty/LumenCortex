package host

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/instructions"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/runlock"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/runtime"
)

func v17CTaskScope(t *testing.T, f *p4Fixture) hostapi.Scope {
	t.Helper()
	s, err := f.engine.NewSession(context.Background(), runtime.SessionOptions{Goal: "review validation"})
	if err != nil {
		t.Fatal(err)
	}
	scope := f.scope()
	scope.SessionID = s.ID
	return scope
}

func v17CTaskStore(t *testing.T, f *p4Fixture) *session.Store {
	t.Helper()
	db, err := session.Open(f.engine.StateInfo().Path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func v17CRead[T any](t *testing.T, f *p4Fixture, method, cmd string, req any) T {
	t.Helper()
	raw, err := v17Call(t, f, method, cmd, req)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	if bytes.Contains(raw, []byte(f.ws)) || len(raw) > hostapi.MaxProjectionPageBytes {
		t.Fatalf("%s: exposed workspace root or exceeded unary bound (%d)", method, len(raw))
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestV17CTaskEditResolutionAndReset(t *testing.T) {
	ctx := context.Background()
	f := newP4Fixture(t, true)
	s := v17CTaskScope(t, f)
	edit := func(cmd string, r hostapi.TaskStateEditRequest) hostapi.TaskStateEditView {
		t.Helper()
		r.Scope = s
		r.AttachmentID = f.attachment
		return v17CRead[hostapi.TaskStateEditView](t, f, hostapi.MethodTaskStateEdit, cmd, r)
	}
	brief := "private-brief-sentinel"
	r := hostapi.TaskStateEditRequest{Brief: &brief}
	v := edit("brief", r)
	if v.State == nil || v.State.Brief != brief || v.PendingEdits != 1 {
		t.Fatalf("brief was not applied in preview: %+v", v)
	}
	replay := edit("brief", r)
	if replay.State != nil || replay.SessionID != s.SessionID || replay.PendingEdits != 1 || replay.Version != v.Version {
		t.Fatalf("content-bearing or incorrect replay: %+v", replay)
	}
	rec, err := f.engine.GetHostReceipt(ctx, f.ns, "brief", f.cc("").ClientID, s.WorkspaceID)
	if err != nil || strings.Contains(rec.ResultJSON, brief) {
		t.Fatalf("unavailable or content-bearing receipt: %v", err)
	}
	blank := ""
	v = edit("clear", hostapi.TaskStateEditRequest{Brief: &blank})
	if v.State == nil || v.State.Brief != "" || v.PendingEdits != 2 {
		t.Fatal("empty brief did not restore the goal, or replay duplicated an edit")
	}
	v = edit("include", hostapi.TaskStateEditRequest{Reference: &hostapi.TaskReferenceEdit{Kind: "path", Target: "main.go", State: "included"}})
	if v.State == nil || len(v.State.References) != 1 || v.State.References[0].Target != "main.go" {
		t.Fatalf("reference missing: %+v", v.State)
	}
	v = edit("note", hostapi.TaskStateEditRequest{Note: &hostapi.TaskNoteEdit{Text: "check package"}})
	if v.State == nil || len(v.State.Notes) != 1 || v.State.Notes[0].Text != "check package" || v.State.Notes[0].ID == "" {
		t.Fatal("queued note missing its permanent id")
	}
	v = edit("remove", hostapi.TaskStateEditRequest{Note: &hostapi.TaskNoteEdit{ID: v.State.Notes[0].ID, Remove: true}})
	if v.State == nil || len(v.State.Notes) != 0 {
		t.Fatal("note removal ignored")
	}
	resolve := hostapi.TaskThreadResolveRequest{Scope: s, AttachmentID: f.attachment, State: "done"}
	v = v17CRead[hostapi.TaskStateEditView](t, f, hostapi.MethodTaskThreadResolve, "resolve", resolve)
	if v.State == nil || v.State.Resolution.State != "done" || v.State.Resolution.Actor != f.cc("").Principal.Name || v.State.Resolution.By != "user" {
		t.Fatal("wrong resolution attribution")
	}
	state, err := f.engine.TaskState(ctx, s.SessionID)
	if err != nil || state.State.Resolution.Actor != f.cc("").Principal.Name || state.PendingEdits != 6 {
		t.Fatalf("wrong stored attribution or duplicate edit: %v", err)
	}
	held, err := runlock.TryAcquire(filepath.Join(f.engine.StateInfo().Path, "runs"), s.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	reset := hostapi.TaskContextResetRequest{Scope: s, AttachmentID: f.attachment}
	if _, err := v17Call(t, f, hostapi.MethodTaskContextReset, "held", reset); hostapi.CodeOf(err) != hostapi.CodeRunHeld {
		t.Fatalf("held reset: %v", err)
	}
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
	v = v17CRead[hostapi.TaskStateEditView](t, f, hostapi.MethodTaskContextReset, "reset", reset)
	if v.State == nil || v.State.WindowStartSeq != 1 || v.Version <= state.Version || v.PendingEdits != 6 || v.State.Resolution.State != "done" {
		t.Fatalf("reset lost queued state or did not advance the window: %+v", v.State)
	}
}

func TestV17CRejectsMalformedTaskAndReadRequests(t *testing.T) {
	f := newP4Fixture(t, true)
	s := v17CTaskScope(t, f)
	for i, row := range []struct{ method, fields string }{
		{hostapi.MethodTaskStateEdit, ``},
		{hostapi.MethodTaskStateEdit, `,"brief":"","note":{"text":"ambiguous"}`},
		{hostapi.MethodTaskStateEdit, `,"brief":null,"reference":{"kind":"path","target":"main.go","state":"included"}`},
		{hostapi.MethodTaskStateEdit, `,"note":{"remove":true}`},
		{hostapi.MethodTaskStateEdit, `,"note":{"text":"new","create":true}`},
		{hostapi.MethodTaskStateEdit, `,"note":{"id":"n1","text":"both","remove":true}`},
		{hostapi.MethodTaskStateEdit, `,"reference":{"kind":"path","target":"../escape","state":"included"}`},
		{hostapi.MethodTaskStateEdit, `,"brief":"` + strings.Repeat("b", 4097) + `"`},
		{hostapi.MethodTaskThreadResolve, `,"state":"done","actor":"spoof"`},
		{hostapi.MethodTaskThreadResolve, `,"state":"closed"`},
		{hostapi.MethodChecksResultsList, `,"beforeSeq":-2,"limit":1`},
		{hostapi.MethodChecksResultsList, `,"beforeSeq":-1,"limit":201`},
		{hostapi.MethodChecksArtifactGet, `,"hash":"../some-log"`},
		{hostapi.MethodSessionCheckpointsList, `,"limit":0`},
		{hostapi.MethodAgentEffectivePrompt, `,"policy":"superuser"`},
		{hostapi.MethodAgentEffectivePrompt, `,"delegation":"arbitrary"`},
		{hostapi.MethodAgentEffectivePrompt, `,"systemPrompt":"override"`},
	} {
		cmd := ""
		if row.method == hostapi.MethodTaskStateEdit || row.method == hostapi.MethodTaskThreadResolve {
			cmd = fmt.Sprintf("bad-%d", i)
		}
		req := json.RawMessage(fmt.Sprintf(`{"scope":%s,"attachmentId":%q%s}`, p4MustJSON(t, s), f.attachment, row.fields))
		if _, err := v17Call(t, f, row.method, cmd, req); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
			t.Errorf("case %d %s: %v", i, row.method, err)
		}
	}
	info, err := f.engine.TaskState(context.Background(), s.SessionID)
	if err != nil || info.PendingEdits != 0 {
		t.Fatalf("refused edit reached inbox: %v", err)
	}
}

func TestV17CThreadNotesCiteFreshness(t *testing.T) {
	ctx := context.Background()
	f := newP4Fixture(t, true)
	s := v17CTaskScope(t, f)
	db := v17CTaskStore(t, f)
	req := hostapi.TaskThreadNotesRequest{Scope: s, AttachmentID: f.attachment}
	read := func() []hostapi.TaskThreadNote {
		return v17CRead[hostapi.TaskThreadNotesView](t, f, hostapi.MethodTaskThreadNotes, "", req).Notes
	}
	if notes := read(); notes == nil || len(notes) != 0 {
		t.Fatal("empty notes must be []")
	}
	repo, err := repository.New(f.ws)
	if err != nil {
		t.Fatal(err)
	}
	blobs, err := repo.FileBlobs(ctx, []string{"main.go"})
	if err != nil || blobs["main.go"] == "" {
		t.Fatalf("hash cite: %v", err)
	}
	var state taskstate.State
	if _, err := state.WriteNote("", "current fact", []taskstate.Cite{{Path: "main.go", Blob: blobs["main.go"]}}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	raw, err := state.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.PutTaskState(ctx, s.SessionID, session.TaskStateWrite{Reason: taskstate.ReasonStep, JSON: raw}); err != nil {
		t.Fatal(err)
	}
	notes := read()
	if len(notes) != 1 || notes[0].Text != "current fact" || len(notes[0].Cites) != 1 || notes[0].Cites[0].Path != "main.go" || notes[0].Cites[0].Stale || notes[0].Stale {
		t.Fatalf("fresh cite: %+v", notes)
	}
	if err := os.WriteFile(filepath.Join(f.ws, "main.go"), []byte("package changed\n"), 0600); err != nil {
		t.Fatal(err)
	}
	notes = read()
	if len(notes) != 1 || notes[0].Text != "current fact" || len(notes[0].Cites) != 1 || !notes[0].Cites[0].Stale || !notes[0].Stale {
		t.Fatalf("stale cite was hidden or marked fresh: %+v", notes)
	}
}

func TestV17CChecksPagingAndArtifactBudget(t *testing.T) {
	ctx := context.Background()
	f := newP4Fixture(t, true)
	s := v17CTaskScope(t, f)
	db := v17CTaskStore(t, f)
	data := append([]byte("start\xff\n"), bytes.Repeat([]byte("<&界\u2028\n"), 40000)...)
	hash := fmt.Sprintf("sha256:%x", sha256.Sum256(data))
	if err := db.PutArtifact(ctx, s.SessionID, session.Artifact{Kind: "log", Hash: hash, Data: data, Size: int64(len(data))}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"first", "second"} {
		if _, err := db.AppendEvalResult(ctx, s.SessionID, session.EvalRow{CheckID: id, Kind: "test", Status: "passed", Provenance: "runtime", Fingerprint: f.ws, Artifacts: []string{hash}}); err != nil {
			t.Fatal(err)
		}
	}
	list := hostapi.ChecksResultsListRequest{Scope: s, AttachmentID: f.attachment, BeforeSeq: -1, Limit: 1}
	newest := v17CRead[hostapi.ChecksResultsListView](t, f, hostapi.MethodChecksResultsList, "", list)
	if len(newest.Results) != 1 || newest.Results[0].CheckID != "second" || newest.Results[0].Fingerprint != runtime.OpaqueCheckFingerprint(f.ws) || len(newest.Results[0].ArtifactHashes) != 1 || newest.Results[0].ArtifactHashes[0] != hash {
		t.Fatal("check detail lost order, fingerprint privacy or artifact identity")
	}
	list.BeforeSeq = newest.Results[0].Seq
	older := v17CRead[hostapi.ChecksResultsListView](t, f, hostapi.MethodChecksResultsList, "", list)
	if len(older.Results) != 1 || older.Results[0].CheckID != "first" {
		t.Fatal("check pagination repeated newest result")
	}
	get := hostapi.ChecksArtifactGetRequest{Scope: s, AttachmentID: f.attachment, Hash: hash}
	a := v17CRead[hostapi.ChecksArtifactGetView](t, f, hostapi.MethodChecksArtifactGet, "", get)
	if !a.Truncated || a.Size != int64(len(data)) || a.Kind != "log" || a.Hash != hash || !strings.HasPrefix(a.Text, "start\uFFFD\n") || !utf8.ValidString(a.Text) || !strings.HasPrefix(strings.ToValidUTF8(string(data), "\uFFFD"), a.Text) || encodedSize(a) < hostapi.MaxProjectionPageBytes-8 {
		t.Fatalf("incorrect escaped UTF-8 budget: size=%d encoded=%d truncated=%v", a.Size, encodedSize(a), a.Truncated)
	}
	get.Scope = v17CTaskScope(t, f)
	if _, err := v17Call(t, f, hostapi.MethodChecksArtifactGet, "", get); hostapi.CodeOf(err) != hostapi.CodeNotFound {
		t.Fatalf("foreign artifact: %v", err)
	}
}

func TestV17CCheckpointProjection(t *testing.T) {
	f := newP4Fixture(t, true)
	s := v17CTaskScope(t, f)
	db := v17CTaskStore(t, f)
	for i := range 2 {
		if _, err := db.AppendCheckpoint(context.Background(), s.SessionID, "agent.safe", map[string]any{"step": i, "phase": "step_complete", "nextStep": i + 1, "journal": "private-journal-sentinel", "thinking": "private-reasoning-sentinel", "path": f.ws}); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := v17Call(t, f, hostapi.MethodSessionCheckpointsList, "", hostapi.SessionCheckpointsListRequest{Scope: s, AttachmentID: f.attachment, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("sentinel")) || bytes.Contains(raw, []byte(f.ws)) {
		t.Fatal("raw checkpoint payload exported")
	}
	var out hostapi.SessionCheckpointsListView
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Checkpoints) != 1 || out.Checkpoints[0].Seq != 1 || out.Checkpoints[0].Reason != "agent.safe" || out.Checkpoints[0].Detail.NextStep == nil || *out.Checkpoints[0].Detail.NextStep != 2 {
		t.Fatal("wrong checkpoint order or progress projection")
	}
}

func TestV17CEffectivePromptReadOnly(t *testing.T) {
	ctx := context.Background()
	f := newP4Fixture(t, true)
	s := v17CTaskScope(t, f)
	secret := "sk-" + strings.Repeat("z", 20)
	if err := os.WriteFile(filepath.Join(f.ws, instructions.FileName), []byte("project-rule "+secret+" "+f.ws), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := f.engine.RunIdentity(ctx, s.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(f.engine.StateInfo().Path, "runs")
	path := filepath.Join(dir, s.SessionID+".lock")
	req := hostapi.AgentEffectivePromptRequest{Scope: s, AttachmentID: f.attachment, Policy: hostapi.PolicyFull, Delegation: "isolated", Interactive: true}
	p := v17CRead[hostapi.AgentEffectivePromptView](t, f, hostapi.MethodAgentEffectivePrompt, "", req)
	for _, name := range []string{"worker_inbox", "worker_send_message", "task_inspect"} {
		found := false
		for _, tool := range p.Tools {
			if tool.Name == name && tool.Included {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("host preview lost supervised tool %s", name)
		}
	}
	raw := string(p4MustJSON(t, p))
	if !p.Trusted || p.Policy != "workspace" || p.Delegation == "isolated" || len(p.Tools) == 0 || !strings.Contains(raw, "project-rule") || strings.Contains(raw, secret) || !strings.Contains(raw, "review validation") {
		t.Fatal("prompt did not honor session, grant, project trust or sanitization")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preview created a run lock: %v", err)
	}
	held, err := runlock.TryAcquire(dir, s.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	v17CRead[hostapi.AgentEffectivePromptView](t, f, hostapi.MethodAgentEffectivePrompt, "", req)
	after, err := f.engine.RunIdentity(ctx, s.SessionID)
	if err != nil || before.RunID != after.RunID || before.Status != after.Status || before.Epoch != after.Epoch {
		t.Fatalf("preview started a run: %v", err)
	}
	req.Scope = f.scope()
	p = v17CRead[hostapi.AgentEffectivePromptView](t, f, hostapi.MethodAgentEffectivePrompt, "", req)
	for _, layer := range p.Layers {
		if layer.Kind == runtime.LayerTaskState {
			t.Fatal("workspace preview included a session")
		}
	}
	req.Agent = "missing-agent"
	if _, err := v17Call(t, f, hostapi.MethodAgentEffectivePrompt, "", req); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("unknown agent: %v", err)
	}
}

func TestV17CResetReconcileBeforeProjectionFailure(t *testing.T) {
	ctx := context.Background()
	f := newP4Fixture(t, true)
	s := v17CTaskScope(t, f)
	db := v17CTaskStore(t, f)
	if _, err := db.PutTaskState(ctx, s.SessionID, session.TaskStateWrite{Reason: taskstate.ReasonStep, JSON: json.RawMessage(`{"brief":false}`)}); err != nil {
		t.Fatal(err)
	}
	running := "running"
	if err := db.Update(ctx, s.SessionID, session.Patch{Status: &running}); err != nil {
		t.Fatal(err)
	}
	req := hostapi.TaskContextResetRequest{Scope: s, AttachmentID: f.attachment}
	if _, err := v17Call(t, f, hostapi.MethodTaskContextReset, "failed-reset", req); hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
		t.Fatalf("post-reconcile failure: %v", err)
	}
	if status, err := db.RunStatus(ctx, s.SessionID); err != nil || status != "interrupted" {
		t.Fatalf("reconcile must commit before failed decode: %q %v", status, err)
	}
}

func TestV17CQueueCommitBeforeProjectionFailure(t *testing.T) {
	ctx := context.Background()
	f := newP4Fixture(t, true)
	s := v17CTaskScope(t, f)
	db := v17CTaskStore(t, f)
	// A valid JSON object with an incompatible field fails the engine's post-queue decode.
	if _, err := db.PutTaskState(ctx, s.SessionID, session.TaskStateWrite{Reason: taskstate.ReasonStep, JSON: json.RawMessage(`{"brief":false}`)}); err != nil {
		t.Fatal(err)
	}
	brief := "do not enqueue twice"
	req := hostapi.TaskStateEditRequest{Scope: s, AttachmentID: f.attachment, Brief: &brief}
	for range 2 {
		if _, err := v17Call(t, f, hostapi.MethodTaskStateEdit, "failed-preview", req); hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
			t.Fatalf("post-commit failure: %v", err)
		}
	}
	rows, err := db.InboxEdits(ctx, s.SessionID)
	if err != nil || len(rows) != 1 {
		t.Fatalf("post-effect retry: %d inbox rows, %v", len(rows), err)
	}
}

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/validity"
	"github.com/edynasty/LumenCortex/protocol"
)

func indexOf(t *testing.T, e *Engine, id string) ValidityIndex {
	t.Helper()
	x, err := e.ValidityIndex(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func indexNode(t *testing.T, x ValidityIndex, id string) validity.Node {
	t.Helper()
	for _, n := range x.Nodes {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("no node %s in %+v", id, x.Nodes)
	return validity.Node{}
}

func invalidation(x ValidityIndex, id string) *validity.Invalidation {
	for i := range x.Invalidated {
		if x.Invalidated[i].Node == id {
			return &x.Invalidated[i]
		}
	}
	return nil
}

func isOwed(x ValidityIndex, id string) bool {
	return slices.ContainsFunc(x.Owed, func(o validity.Owed) bool { return o.Node == id })
}

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// putUnits stores units as the session's work, in any state a run could have left them in.
func putUnits(t *testing.T, e *Engine, id string, units ...taskstate.WorkUnit) {
	t.Helper()
	state, err := e.loadTaskState(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	s := taskstate.WorkUnitState{Version: 1, Items: map[string]taskstate.WorkUnit{}}
	for _, u := range units {
		s.Order, s.Items[u.ID] = append(s.Order, u.ID), u
	}
	state.WorkUnits = &s
	raw, err := state.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.PutTaskState(context.Background(), id, session.TaskStateWrite{Base: state.Version, Reason: "fixture", JSON: raw}); err != nil {
		t.Fatal(err)
	}
}

// A unit completes on a real check at one workspace version; a later edit makes that proof stale, and
// the index names the proof, the version that replaced its input and every obligation downstream. The
// stored history does not change, and going back to the same version is not a new decision.
func TestValidityIndexTracesAnEditToTheProofAndItsDependents(t *testing.T) {
	useChecks(t, `{"api": {"kind": "test", "command": "test -f api.go", "required": false}}`)
	engine, root := gitEngine(t)
	put(t, filepath.Join(root, "api.go"), "package v1\n")
	approveChecks(t, engine)
	ctx := context.Background()
	p := &threadProvider{responses: []protocol.ProviderResponse{
		toolCalls(
			tc("early", "work_unit_update", `{"id":"b","status":"completed"}`),
			tc("a", "work_unit_update", `{"id":"a","status":"completed","evidence":[{"requirement":"r","ref":"check:api@eval:99"}]}`),
			tc("b", "work_unit_update", `{"id":"b","status":"active"}`),
			tc("b2", "work_unit_update", `{"id":"b","status":"completed","summary":"all tests pass"}`)),
		{Message: protocol.Message{Role: "assistant", Content: "stop"}, FinishReason: "stop"},
	}}
	h := newTestSession(t, engine, "validity")
	_, _ = engine.runAgentWith(ctx, h.ID, p, AgentOptions{MaxSteps: 2, WorkUnits: json.RawMessage(`[
		{"id":"a","goal":"A","checks":["api"]},{"id":"b","goal":"B","dependsOn":["a"]},{"id":"c","goal":"C","dependsOn":["b"]}]`)})

	fresh := indexOf(t, engine, h.ID)
	if n := indexNode(t, fresh, "unit:a"); n.Execution != "completed" || n.Validity != validity.Valid || n.Basis != validity.BasisRuntime {
		t.Fatalf("a at v1: %+v", n)
	}
	// b was refused before a completed, then completed on its own word: that is no proof.
	if early := lastToolResult(p.requests[1], "early"); !strings.Contains(early, "a (active)") {
		t.Fatalf("b completed before a: %s", early)
	}
	if n := indexNode(t, fresh, "unit:b"); n.Execution != "completed" || n.Validity != validity.Unverified || n.Basis != validity.BasisSelfReport {
		t.Fatalf("b at v1: %+v", n)
	}
	if len(fresh.Invalidated) != 0 || isOwed(fresh, "unit:a") || !isOwed(fresh, "unit:c") {
		t.Fatalf("at v1: %+v", fresh)
	}
	stored, err := engine.CheckResults(ctx, h.ID, -1, 0)
	if err != nil || len(stored) != 1 {
		t.Fatalf("results=%+v err=%v", stored, err)
	}

	put(t, filepath.Join(root, "api.go"), "package v2\n")
	moved := indexOf(t, engine, h.ID)
	proof := invalidation(moved, "eval:1")
	if proof == nil || proof.Validity != validity.Stale || proof.Reason != "workspace_changed" ||
		!slices.Equal(proof.Affects, []string{"check:api", "unit:a", "unit:b", "unit:c"}) {
		t.Fatalf("proof=%+v in %+v", proof, moved.Invalidated)
	}
	if n := indexNode(t, moved, "unit:a"); n.Execution != "completed" || n.Validity != validity.Stale || !isOwed(moved, "unit:a") {
		t.Fatalf("a at v2: %+v", n)
	}
	if n := indexNode(t, moved, "unit:b"); n.Validity != validity.Unknown || n.Reason != "dependency_stale" {
		t.Fatalf("b at v2: %+v", n)
	}
	now, was := "workspace:"+moved.Cut.Workspace, "workspace:"+fresh.Cut.Workspace
	for _, e := range []validity.Edge{{From: "eval:1", Relation: validity.Reads, To: was}, {From: now, Relation: validity.Supersedes, To: was}} {
		if !slices.Contains(moved.Edges, e) {
			t.Fatalf("no edge %+v in %+v", e, moved.Edges)
		}
	}
	if again := indexOf(t, engine, h.ID); !reflect.DeepEqual(moved, again) {
		t.Fatalf("the same cut gave another index:\n%+v\n%+v", moved, again)
	}
	after, err := engine.CheckResults(ctx, h.ID, -1, 0)
	if err != nil || !reflect.DeepEqual(stored, after) || indexOf(t, engine, h.ID).Cut.StateVersion != fresh.Cut.StateVersion {
		t.Fatalf("reading the index wrote: %+v err=%v", after, err)
	}

	put(t, filepath.Join(root, "api.go"), "package v1\n")
	if n := indexNode(t, indexOf(t, engine, h.ID), "unit:a"); n.Validity != validity.Valid {
		t.Fatalf("a back at v1: %+v", n)
	}
	// A shell command left every file as it was. What else it changed, here a mode no fingerprint of an
	// untracked file covers, nobody recorded: the pass is no longer known to hold.
	_, _ = engine.runAgentWith(ctx, h.ID, &threadProvider{responses: []protocol.ProviderResponse{
		toolCalls(tc("sh", "bash", `{"command":"chmod +x api.go"}`)),
	}}, AgentOptions{Policy: "full", Input: "go on", MaxSteps: 1})
	unknown := indexOf(t, engine, h.ID)
	if unknown.Cut.Workspace != fresh.Cut.Workspace {
		t.Fatal("the command changed a file; it proves nothing here")
	}
	if n := indexNode(t, unknown, "eval:1"); n.Validity != validity.Unknown || n.Reason != "effects_unknown" || !isOwed(unknown, "unit:a") {
		t.Fatalf("after an unknown effect: %+v", n)
	}
}

func TestValidityIndexLocalLookupsKeepProofWithExperienceRecording(t *testing.T) {
	for _, mode := range []string{"off", "on"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			useChecks(t, `{"ran":{"kind":"test","command":"true"}}`)
			e, root := gitEngine(t)
			put(t, filepath.Join(root, "sample.go"), "package example\n")
			approveChecks(t, e)
			if mode == "on" {
				if err := e.EnableCognition(ctx); err != nil {
					t.Fatal(err)
				}
			}
			h := newTestSession(t, e, "inspect files")
			if _, err := e.runAgentWith(ctx, h.ID, &answering{final: "done"}, AgentOptions{Input: "check"}); err != nil {
				t.Fatal(err)
			}
			before := indexOf(t, e, h.ID)
			if n := indexNode(t, before, "eval:1"); n.Validity != validity.Valid || n.Basis != validity.BasisRuntime {
				t.Fatalf("before: %+v", n)
			}
			// Observe before the completion gate can replace eval:1 with a new pass.
			var after, afterShell ValidityIndex
			p := &scriptedTools{steps: []func(protocol.ProviderRequest) protocol.ProviderResponse{
				func(protocol.ProviderRequest) protocol.ProviderResponse {
					return toolCalls(tc("paths", "find_files", `{"pattern":"*.go"}`), tc("content", "search_text", `{"query":"package"}`))
				},
				func(protocol.ProviderRequest) protocol.ProviderResponse {
					after = indexOf(t, e, h.ID)
					return toolCalls(tc("cmd", "bash", `{"command":"grep package sample.go"}`))
				},
				func(protocol.ProviderRequest) protocol.ProviderResponse {
					afterShell = indexOf(t, e, h.ID)
					return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "done"}, FinishReason: "stop"}
				},
			}}
			runTools(t, e, h.ID, p, AgentOptions{})
			for _, id := range []string{"paths", "content"} {
				if got := lastToolResult(p.requests[1], id); !strings.Contains(got, "sample.go") {
					t.Fatalf("%s: %s", id, got)
				}
			}
			rows, err := e.store.ListAnsweredExecutions(ctx, h.ID, 0)
			if err != nil || mode == "on" && len(rows) != 3 || mode == "off" && len(rows) != 1 {
				t.Fatalf("experience admissions: %+v, %v", rows, err)
			}
			if n := indexNode(t, after, "eval:1"); n.Validity != validity.Valid || after.Cut.UnknownEffectAt != before.Cut.UnknownEffectAt {
				t.Fatalf("read invalidated the original runtime proof: %+v, cut %+v", n, after.Cut)
			}
			if n := indexNode(t, afterShell, "eval:1"); n.Validity != validity.Unknown || n.Reason != "effects_unknown" {
				t.Fatalf("must not infer shell purity from command text: %+v", n)
			}
		})
	}
}

func TestValidityIndexHostShellInvalidatesOnlyRuntimeProof(t *testing.T) {
	useChecks(t, `{"accepted":{"kind":"test","command":"true"},"ran":{"kind":"test","command":"true"}}`)
	e, _ := gitEngine(t)
	approveChecks(t, e)
	ctx := t.Context()
	h := newTestSession(t, e, "host commands")
	if _, err := e.AcceptCheck(ctx, h.ID, "accepted", "reviewer"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.runAgentWith(ctx, h.ID, &answering{final: "done"}, AgentOptions{Input: "check"}); err != nil {
		t.Fatal(err)
	}
	before := indexOf(t, e, h.ID)
	if n := indexNode(t, before, "check:ran"); n.Validity != validity.Valid || n.Basis != validity.BasisRuntime {
		t.Fatalf("before shell: %+v", n)
	}
	if result, err := h.RunShell(ctx, "true"); err != nil || result.ExitCode != 0 {
		t.Fatalf("shell: %v %v", result.ExitCode, err)
	}
	after := indexOf(t, e, h.ID)
	if n := indexNode(t, after, "check:ran"); n.Validity != validity.Unknown || n.Reason != "effects_unknown" ||
		after.Cut.Workspace != before.Cut.Workspace || !isOwed(after, "check:ran") || indexNode(t, after, "check:accepted").Validity != validity.Valid {
		t.Fatalf("runtime proof after host shell: %+v, cut=%+v", n, after.Cut)
	}
}

// JSON escapes can put just the end, or both events, over the live event limit. The durable
// observation must distinguish a finished command from both a missing and a pending one.
func TestHostShellEffectsSurviveOversizedEvents(t *testing.T) {
	skipWithoutSh(t)
	e, _ := gitEngine(t)
	for _, n := range []int{2720, 4000} {
		h := newTestSession(t, e, "escaped command")
		if result, err := h.RunShell(t.Context(), "true # "+strings.Repeat("<", n)); err != nil || result.ExitCode != 0 {
			t.Fatalf("shell: %d %v", result.ExitCode, err)
		}
		if at := indexOf(t, e, h.ID).Cut.UnknownEffectAt; at == 0 || at == session.EffectsPending {
			t.Errorf("settled command with %d escapes: unknownEffectAt=%d", n, at)
		}
	}
}

func TestDeniedRenamedToolIsNotAHostShell(t *testing.T) {
	e, _ := gitEngine(t)
	h := newTestSession(t, e, "old name")
	p := (&scriptedTools{}).call("old", "shell", fixed(bashArgs("true")))
	runTools(t, e, h.ID, p, AgentOptions{})
	if got := lastToolResult(p.requests[1], "old"); !strings.Contains(got, "renamed") {
		t.Fatalf("old tool: %q", got)
	}
	if got := indexOf(t, e, h.ID).Cut.UnknownEffectAt; got != 0 {
		t.Fatalf("denied call counted as a shell: %d", got)
	}
}

func TestValidityIndexHostEvalCell(t *testing.T) {
	e, owner := executionTestEngine(t)
	kernel, err := e.CreateEvalSession(t.Context(), owner, executionRuntimeID(t, e, "python"))
	if err != nil {
		t.Fatal(err)
	}
	if got := indexOf(t, e, owner).Cut.UnknownEffectAt; got != 0 {
		t.Fatalf("creating a kernel ran a cell: %d", got)
	}
	executeHostCell(t, e, owner, kernel.ID, "first", "x = 42")
	if got := indexOf(t, e, owner).Cut.UnknownEffectAt; got == 0 || got == session.EffectsPending {
		t.Fatalf("settled host cell: unknownEffectAt=%d", got)
	}
}

// A passing decision can replace another decision, not supply an episode that never closed.
func TestValidityIndexDoesNotPromoteUndecidedEvidence(t *testing.T) {
	useChecks(t, `{"ok":{"kind":"test","command":"true"}}`)
	e, _ := gitEngine(t)
	approveChecks(t, e)
	ctx := t.Context()
	h := newTestSession(t, e, "unfinished episode")
	if _, err := e.store.AppendEvalResult(ctx, h.ID, session.EvalRow{CheckID: "ok", Kind: "test", Status: "passed", Provenance: "runtime", EpisodeID: "unfinished", EpisodeStatus: session.EpisodeOpen}); err != nil {
		t.Fatal(err)
	}
	c, err := e.AddSessionClaim(ctx, h.ID, ClaimView{Kind: "contract", Statement: "an explicit proof", Required: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.SettleSessionClaim(ctx, h.ID, c.ID, "confirmed", []string{"check:ok@eval:1"}, "reviewer"); err != nil {
		t.Fatal(err)
	}
	if n := indexNode(t, indexOf(t, e, h.ID), "claim:"+c.ID); n.Validity != validity.Unknown {
		t.Fatalf("undecided proof: %+v", n)
	}
	if _, err := e.AcceptCheck(ctx, h.ID, "ok", "reviewer"); err != nil {
		t.Fatal(err)
	}
	x := indexOf(t, e, h.ID)
	if n := indexNode(t, x, "claim:"+c.ID); n.Validity != validity.Unknown || n.Reason != "evidence_unverified" ||
		!isOwed(x, n.ID) || indexNode(t, x, "check:ok").Validity != validity.Valid {
		t.Fatalf("a different episode promoted an unclosed one: %+v", n)
	}
}

// The gate's outcome covers what it was asked then: a requirement added or undone later is not in it.
func TestValidityIndexVerificationFollowsItsRequirements(t *testing.T) {
	useChecks(t, `{"ok": {"kind": "semantic", "command": "true", "files": []}}`)
	engine, _ := gitEngine(t)
	approveChecks(t, engine)
	ctx := context.Background()
	h := newTestSession(t, engine, "verified")
	if r, err := engine.runAgentWith(ctx, h.ID, &answering{final: "done"}, AgentOptions{Input: "finish",
		Verification: &VerificationOptions{RequireSemantic: true}}); err != nil || r.Status != "completed" {
		t.Fatalf("run=%+v err=%v", r, err)
	}
	if x := indexOf(t, engine, h.ID); indexNode(t, x, "verification").Validity != validity.Valid || len(x.Owed) != 0 {
		t.Fatalf("after the gate passed: %+v", x)
	}
	if _, err := engine.AddSessionClaim(ctx, h.ID, ClaimView{Kind: "contract", Statement: "one more thing", Required: true}); err != nil {
		t.Fatal(err)
	}
	x := indexOf(t, engine, h.ID)
	if n := indexNode(t, x, "verification"); n.Execution != "passed" || n.Validity != validity.Unknown || n.Reason != "requirement_unverified" || invalidation(x, "verification") == nil {
		t.Fatalf("after a requirement was added: %+v", n)
	}
	if _, err := engine.RevokeApproval(ctx, RevokeApprovalRequest{Kind: RevokeChecks}); err != nil {
		t.Fatal(err)
	}
	x = indexOf(t, engine, h.ID)
	if got := invalidation(x, "eval:1"); got == nil || !slices.Equal(got.Affects, []string{"check:ok", "verification"}) {
		t.Fatalf("after the approval was revoked: %+v", x.Invalidated)
	}
}

// Updating a unit changes its version, not the source of its name.
func TestValidityIndexWithholdsRevisedUnitName(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	e, _ := gitEngine(t)
	h := newTestSession(t, e, "revised")
	bindRef(e, "a", &threadProvider{responses: []protocol.ProviderResponse{
		toolCalls(tc("u", "work_unit_create", `{"id":"private-name","goal":"G"}`), tc("w", "write_file", `{"path":"tag","content":"tag"}`)),
		toolCalls(tc("a", "work_unit_update", `{"id":"private-name","status":"active","summary":"started"}`)),
	}})
	_ = run(t, e, h.ID, AgentOptions{Policy: "workspace", MaxSteps: 2})
	if n := indexNode(t, indexOf(t, e, h.ID), "unit:private-name"); n.Execution != "active" {
		t.Fatalf("unit not revised: %+v", n)
	}
	blobs, err := e.repo.FileBlobs(t.Context(), []string{"tag"})
	if err != nil {
		t.Fatal(err)
	}
	src, err := e.SourceStatus(t.Context(), h.ID, "tag@"+blobs["tag"])
	if err != nil || src.RootKind != session.SourceRequest {
		t.Fatalf("source: %+v %v", src, err)
	}
	engineSQL(t, e, `INSERT INTO source_fences(scope_kind, scope_ref, epoch, reason, state, created_at, updated_at)
		VALUES('source', ?, 1, 'revoked', 'active', 't', 't')`, session.SourceScopeRef(src.RootKind, src.RootRef))
	x := indexOf(t, e, h.ID)
	if raw, _ := json.Marshal(x); strings.Contains(string(raw), "private-name") || !isOwed(x, "withheld-unit:1") {
		t.Fatalf("a later update exposed the withdrawn creator's name: %s", raw)
	}
	o, err := e.observeValidity(t.Context(), h.ID, x.Cut.StateVersion)
	if err != nil || strings.Contains(o.Text+strings.Join(o.Refs, " "), "private-name") {
		t.Fatalf("request exposed a withdrawn name: %+v %v", o, err)
	}
}

// A unit named after, and a note citing, what a withdrawn call wrote show neither.
func TestValidityIndexWithholdsWhatAWithdrawnCallWrote(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine, _ := gitEngine(t)
	ctx := context.Background()
	put(t, filepath.Join(engine.workspace, "plain.go"), "package plain\n")
	h := newTestSession(t, engine, "withdrawn call")
	bindRef(engine, "a", &threadProvider{responses: []protocol.ProviderResponse{
		toolCalls(tc("w", "write_file", `{"path":"secret-name.go","content":"package a\n"}`), tc("u", "work_unit_create", `{"id":"fix-secret-name","goal":"G"}`)),
		toolCalls(tc("n", "note_write", `{"text":"keep it","cites":["secret-name.go"]}`), tc("v", "work_unit_create", `{"id":"next","goal":"N","dependsOn":["fix-secret-name"]}`),
			tc("p", "note_write", `{"text":"plain","cites":["plain.go"]}`)),
		toolCalls(tc("r", "read_file", `{"path":"plain.go"}`)),
		toolCalls(tc("q", "write_file", `{"path":"plain.go","content":"package later\n"}`)),
	}})
	_ = run(t, engine, h.ID, AgentOptions{Policy: "workspace", MaxSteps: 4})
	x := indexOf(t, engine, h.ID)
	if raw, _ := json.Marshal(x); !strings.Contains(string(raw), "unit:fix-secret-name") || !strings.Contains(string(raw), "file:secret-name.go@") {
		t.Fatalf("before the call was withdrawn: %s", raw)
	}
	notes := taskStateOf(t, engine, h.ID).Notes
	repo, err := repository.New(engine.workspace)
	if err != nil {
		t.Fatal(err)
	}
	blobs, err := repo.FileBlobs(ctx, []string{"plain.go"})
	if err != nil || blobs["plain.go"] == notes[1].Cites[0].Blob {
		t.Fatalf("blobs=%v err=%v", blobs, err)
	}
	later := "plain.go@" + blobs["plain.go"]
	indexNode(t, x, "file:"+later)
	for epoch, ref := range []string{notes[0].Cites[0].Path + "@" + notes[0].Cites[0].Blob, later} {
		st, err := engine.SourceStatus(ctx, h.ID, ref)
		if err != nil || st.RootKind != session.SourceRequest {
			t.Fatalf("source of %s: %+v %v", ref, st, err)
		}
		engineSQL(t, engine, `INSERT INTO source_fences(scope_kind, scope_ref, epoch, reason, state, created_at, updated_at)
			VALUES('source', ?, ?, 'revoked', 'active', 't', 't')`, session.SourceScopeRef(st.RootKind, st.RootRef), epoch+1)
	}
	x = indexOf(t, engine, h.ID)
	if raw, _ := json.Marshal(x); strings.Contains(string(raw), later) {
		t.Fatalf("the version a withdrawn call left shows: %s", raw)
	}
	if n := indexNode(t, x, "note:"+notes[1].ID); n.Validity != validity.Stale || n.Visibility != validity.Visible {
		t.Fatalf("note on the version before it: %+v", n)
	}
	if raw, _ := json.Marshal(x); strings.Contains(string(raw), "secret-name") {
		t.Fatalf("a withdrawn call shows in the index: %s", raw)
	}
	if n := indexNode(t, x, "withheld-unit:1"); n.Visibility != validity.Withheld || !isOwed(x, "withheld-unit:1") {
		t.Fatalf("the obligation is gone with its name: %+v", x)
	}
	next := x.Owed[slices.IndexFunc(x.Owed, func(o validity.Owed) bool { return o.Node == "unit:next" })]
	if !slices.Equal(next.BlockedBy, []string{"withheld-unit:1"}) {
		t.Fatalf("next=%+v", next)
	}
	o, err := engine.observeValidity(ctx, h.ID, x.Cut.StateVersion)
	if err != nil || !strings.Contains(o.Text, "note:"+notes[1].ID+" self_report stale") {
		t.Fatalf("lost visible stale note: %+v %v", o, err)
	}
	for _, hidden := range []string{"secret-name", "withheld-unit", "note:" + notes[0].ID, later} {
		if strings.Contains(o.Text+strings.Join(o.Refs, " "), hidden) {
			t.Fatalf("withdrawn source in request: %+v", o)
		}
	}
}

// A new approval, a changed definition and a later decision each end what an earlier result proved, and
// a person's acceptance holds for its version only.
func TestValidityIndexFollowsApprovalAndLaterDecisions(t *testing.T) {
	useChecks(t, `{"ok": {"kind": "test", "command": "test -f ok.txt"}}`)
	engine, root := gitEngine(t)
	ctx := context.Background()
	h := newTestSession(t, engine, "approvals")
	if x := indexOf(t, engine, h.ID); !isOwed(x, "check:ok") || indexNode(t, x, "check:ok").Reason != "check_not_approved" {
		t.Fatalf("before approval: %+v", x)
	}
	approveChecks(t, engine)
	first, err := engine.AcceptCheck(ctx, h.ID, "ok", "reviewer")
	if err != nil {
		t.Fatal(err)
	}
	x := indexOf(t, engine, h.ID)
	if n := indexNode(t, x, "check:ok"); n.Validity != validity.Valid || n.Basis != validity.BasisAttested || len(x.Owed) != 0 {
		t.Fatalf("accepted: %+v", x)
	}
	claim, err := engine.AddSessionClaim(ctx, h.ID, ClaimView{Kind: "contract", Statement: "it works", Required: true})
	if err != nil {
		t.Fatal(err)
	}
	if x := indexOf(t, engine, h.ID); !isOwed(x, "claim:"+claim.ID) {
		t.Fatalf("an undecided required claim is not owed: %+v", x)
	}
	if _, err := engine.SettleSessionClaim(ctx, h.ID, claim.ID, "confirmed", []string{"check:ok@eval:1", "check:ok@eval:7"}, "reviewer"); err != nil {
		t.Fatal(err)
	}
	if x := indexOf(t, engine, h.ID); indexNode(t, x, "claim:"+claim.ID).Validity != validity.Valid || len(x.Owed) != 0 {
		t.Fatalf("confirmed: %+v", x)
	}

	if _, err := engine.RevokeApproval(ctx, RevokeApprovalRequest{Kind: RevokeChecks}); err != nil {
		t.Fatal(err)
	}
	x = indexOf(t, engine, h.ID)
	if got := invalidation(x, "eval:1"); got == nil || got.Reason != "check_approval_changed" || !slices.Equal(got.Affects, []string{"check:ok", "claim:" + claim.ID}) {
		t.Fatalf("after the approval was revoked: %+v", x.Invalidated)
	}
	// The workspace the claim was confirmed at is unchanged, but the proof it names is not proof now.
	if n := indexNode(t, x, "claim:"+claim.ID); n.Validity != validity.Unknown || n.Reason != "evidence_stale" {
		t.Fatalf("claim=%+v", n)
	}
	approveChecks(t, engine)
	if n := indexNode(t, indexOf(t, engine, h.ID), "eval:1"); n.Validity != validity.Stale {
		t.Fatalf("an older approval's result counts under a new one: %+v", n)
	}
	if _, err := engine.AcceptCheck(ctx, h.ID, "ok", "reviewer"); err != nil {
		t.Fatal(err)
	}
	x = indexOf(t, engine, h.ID)
	if len(x.Invalidated) != 0 || indexNode(t, x, "claim:"+claim.ID).Validity != validity.Valid {
		t.Fatalf("a result a later one replaced is still reported: %+v", x)
	}

	// The gate now runs the check for real at another version, and it fails: the check is refuted there.
	put(t, filepath.Join(root, "README.md"), "changed\n")
	_, _ = engine.runAgentWith(ctx, h.ID, &answering{final: "done"}, AgentOptions{Input: "finish", MaxSteps: 1})
	x = indexOf(t, engine, h.ID)
	if n := indexNode(t, x, "check:ok"); n.Execution != "failed" || n.Validity != validity.Refuted {
		t.Fatalf("after a failing run: %+v", n)
	}
	if got := invalidation(x, "eval:2"); got == nil || got.Validity != validity.Stale {
		t.Fatalf("the acceptance the failure replaced: %+v", x.Invalidated)
	}
	if got := invalidation(x, "claim:"+claim.ID); got == nil || got.Validity != validity.Stale {
		t.Fatalf("the claim at the old version: %+v", x.Invalidated)
	}
	if first.Seq != 1 {
		t.Fatalf("seq=%d", first.Seq)
	}
}

// Outside git no check result has a version, so none is ever valid there; a claim is tied to the
// content of the files and follows them.
func TestValidityIndexOutsideGit(t *testing.T) {
	useChecks(t, `{"ok": {"kind": "test", "command": "true"}}`)
	root := t.TempDir()
	engine, err := Open(Options{Workspace: root})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	put(t, filepath.Join(root, "a.txt"), "1\n")
	approveChecks(t, engine)
	ctx := context.Background()
	h := newTestSession(t, engine, "no git")
	claim, err := engine.AddSessionClaim(ctx, h.ID, ClaimView{Kind: "fact", Statement: "a is 1"})
	if err != nil {
		t.Fatal(err)
	}
	if r, err := engine.runAgentWith(ctx, h.ID, &answering{final: "done"}, AgentOptions{Input: "go"}); err != nil || r.Status != "completed" {
		t.Fatalf("run=%+v err=%v", r, err)
	}
	if _, err := engine.SettleSessionClaim(ctx, h.ID, claim.ID, "confirmed", []string{"seen"}, "me"); err != nil {
		t.Fatal(err)
	}
	x := indexOf(t, engine, h.ID)
	if n := indexNode(t, x, "check:ok"); n.Execution != "passed" || n.Validity != validity.Unknown || !isOwed(x, "check:ok") {
		t.Fatalf("check=%+v", n)
	}
	if n := indexNode(t, x, "claim:"+claim.ID); n.Validity != validity.Valid {
		t.Fatalf("claim=%+v", n)
	}
	put(t, filepath.Join(root, "a.txt"), "2\n")
	if n := indexNode(t, indexOf(t, engine, h.ID), "claim:"+claim.ID); n.Validity != validity.Stale {
		t.Fatalf("claim after the edit=%+v", n)
	}
}

// A note is stale when a file it cites changed, never valid when none did, and loses its path with the
// source it derives from.
func TestValidityIndexNotes(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine, root := gitEngine(t)
	put(t, filepath.Join(root, "secret-name.go"), "package a\n")
	ctx := context.Background()
	bindRef(engine, "a", &threadProvider{responses: []protocol.ProviderResponse{
		toolCalls(tc("n", "note_write", `{"text":"keep it","cites":["secret-name.go"]}`)),
		{Message: protocol.Message{Role: "assistant", Content: "ok"}, FinishReason: "stop"},
	}})
	h := newTestSession(t, engine, "note")
	if r := run(t, engine, h.ID, AgentOptions{}); r.Status != "completed" {
		t.Fatalf("run=%+v", r)
	}
	note := taskStateOf(t, engine, h.ID).Notes[0]
	id := "note:" + note.ID
	if n := indexNode(t, indexOf(t, engine, h.ID), id); n.Validity != validity.Unverified || n.Reason != "sources_unchanged" || n.Basis != validity.BasisSelfReport {
		t.Fatalf("note=%+v", n)
	}
	put(t, filepath.Join(root, "secret-name.go"), "package b\n")
	x := indexOf(t, engine, h.ID)
	if got := invalidation(x, id); got == nil || got.Reason != "source_changed" {
		t.Fatalf("invalidated=%+v", x.Invalidated)
	}
	if !slices.Contains(x.Edges, validity.Edge{From: id, Relation: validity.Reads, To: "file:secret-name.go@" + note.Cites[0].Blob}) {
		t.Fatalf("edges=%+v", x.Edges)
	}
	st, err := engine.SourceStatus(ctx, h.ID, taskstate.EntryRef(taskstate.EntryNote, note.ID, note))
	if err != nil {
		t.Fatal(err)
	}
	engineSQL(t, engine, `INSERT INTO source_fences(scope_kind, scope_ref, epoch, reason, state, created_at, updated_at)
		VALUES('source', ?, 1, 'revoked', 'active', 't', 't')`, session.SourceScopeRef(st.RootKind, st.RootRef))
	x = indexOf(t, engine, h.ID)
	if n := indexNode(t, x, id); n != (validity.Node{ID: id, Kind: validity.Claim, Validity: validity.Unknown, Visibility: validity.Withheld}) {
		t.Fatalf("withdrawn note=%+v", n)
	}
	if raw, _ := json.Marshal(x); strings.Contains(string(raw), "secret-name") || len(x.Invalidated) != 0 || len(x.Edges) != 0 {
		t.Fatalf("a withdrawn note leaks its source: %s", raw)
	}
	fenceSession(t, engine, h.ID)
	if _, err := engine.ValidityIndex(ctx, h.ID); !errors.Is(err, session.ErrFenced) {
		t.Fatalf("a fenced session was projected: %v", err)
	}
}

func TestValidityIndexDeliveryContract(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine, root := gitEngine(t)
	h := newTestSession(t, engine, "deliver")
	bindRef(engine, "a", &threadProvider{responses: []protocol.ProviderResponse{
		toolCalls(tc("w", "write_file", `{"path":"out.txt","content":"x\n"}`)),
		{Message: protocol.Message{Role: "assistant", Content: "ok"}, FinishReason: "stop"},
	}})
	if r := run(t, engine, h.ID, AgentOptions{Policy: "workspace", Delivery: &DeliveryContract{Files: []DeliveryFile{{Path: "out.txt", Changed: true}}}}); r.Status != "completed" {
		t.Fatalf("run=%+v", r)
	}
	if x := indexOf(t, engine, h.ID); indexNode(t, x, "delivery").Validity != validity.Valid || isOwed(x, "delivery") {
		t.Fatalf("delivered: %+v", x)
	}
	if err := os.Remove(filepath.Join(root, "out.txt")); err != nil {
		t.Fatal(err)
	}
	x := indexOf(t, engine, h.ID)
	if n := indexNode(t, x, "delivery"); n.Execution != DeliveryVerified || n.Validity != validity.Refuted || !isOwed(x, "delivery") || invalidation(x, "delivery") == nil {
		t.Fatalf("after the deliverable was removed: %+v", x)
	}
}

// A child's own success proves its worktree. In the parent it is unapplied, then applied but not
// verified, then verified by the parent's check, and open again as soon as the parent moves on.
func TestValidityIndexJoinsAChildOnTheParentsProof(t *testing.T) {
	useChecks(t, `{"ok": {"kind": "test", "command": "test -f README.md"}}`)
	root, escape := taskRepo(t)
	engine, supervisor := openTaskEngine(t, root)
	defer engine.Close()
	defer supervisor.Close()
	approveChecks(t, engine)
	ctx := context.Background()
	parent := newParentSession(t, engine, &taskFake{escape: escape})
	started, err := supervisor.startExecutionTask(ctx, parent, childMarker+" write out.txt", "", "", AgentOptions{MaxSteps: 4})
	if err != nil {
		t.Fatal(err)
	}
	child := started.SessionID
	waitInactive(t, supervisor, child)
	join := func(want validity.JoinState, reason string) ValidityIndex {
		t.Helper()
		x := indexOf(t, engine, parent)
		if len(x.Joins) != 1 || x.Joins[0].Node != "session:"+child || x.Joins[0].Execution != "completed" ||
			x.Joins[0].State != want || x.Joins[0].Reason != reason || x.Joins[0].Open != (want != validity.JoinVerified && want != validity.JoinReplaced) {
			t.Fatalf("joins=%+v, want %s %s", x.Joins, want, reason)
		}
		return x
	}
	if n := indexNode(t, indexOf(t, engine, child), "check:ok"); n.Validity != validity.Valid {
		t.Fatalf("the child's own check: %+v", n)
	}
	join(validity.JoinUnapplied, "uncommitted_changes")
	runGitIn(t, started.Runtime.Path, "add", "out.txt")
	runGitIn(t, started.Runtime.Path, "commit", "-m", "child")
	join(validity.JoinUnapplied, "commits_not_applied")
	if _, err := engine.ApplySessionWorktree(ctx, child); err != nil {
		t.Fatal(err)
	}
	join(validity.JoinUnverified, "parent_check_unverified")
	if _, err := engine.AcceptCheck(ctx, parent, "ok", "reviewer"); err != nil {
		t.Fatal(err)
	}
	if x := join(validity.JoinVerified, ""); x.Totals.OpenJoins != 0 || x.Joins[0].Basis != validity.BasisAttested {
		t.Fatalf("index=%+v", x)
	}
	// Another file of the parent changes, then the child's own.
	put(t, filepath.Join(root, "README.md"), "upstream v2\n")
	join(validity.JoinUnverified, "parent_check_stale")
	put(t, filepath.Join(root, "out.txt"), "rewritten\n")
	join(validity.JoinDiverged, "product_changed")
	// The parent's check passes on what replaced the product. That is not proof of the product.
	if _, err := engine.AcceptCheck(ctx, parent, "ok", "reviewer"); err != nil {
		t.Fatal(err)
	}
	if n := indexNode(t, join(validity.JoinReplaced, "product_changed"), "session:"+child); n.Validity != validity.Stale {
		t.Fatalf("child=%+v", n)
	}

	// Revoked, the child is absent: no node, no edge, no count, no path.
	put(t, filepath.Join(root, "out.txt"), "rewritten again\n")
	if _, err := engine.store.RevokeSession(ctx, child, "test"); err != nil {
		t.Fatal(err)
	}
	x := indexOf(t, engine, parent)
	raw, _ := json.Marshal(x)
	if len(x.Joins) != 0 || x.Totals.OpenJoins != 0 || x.Truncated || strings.Contains(string(raw), child) || strings.Contains(string(raw), started.Runtime.Path) {
		t.Fatalf("a withdrawn child shows in the parent's index: %s", raw)
	}
}

// Content decides whether a product is applied, not commits: files copied by hand are applied, and a
// merged product that lost one of its files is not, whatever the parent's checks say.
func TestValidityIndexJoinsOnContent(t *testing.T) {
	useChecks(t, `{"ok": {"kind": "test", "command": "true"}}`)
	root, escape := taskRepo(t)
	engine, supervisor := openTaskEngine(t, root)
	defer engine.Close()
	defer supervisor.Close()
	approveChecks(t, engine)
	parent := newParentSession(t, engine, &taskFake{escape: escape})
	started, err := supervisor.startExecutionTask(context.Background(), parent, childMarker+" write out.txt", "", "", AgentOptions{MaxSteps: 4})
	if err != nil {
		t.Fatal(err)
	}
	waitInactive(t, supervisor, started.SessionID)
	const second = "第二 file.txt"
	put(t, filepath.Join(started.Runtime.Path, second), "2\n")
	runGitIn(t, started.Runtime.Path, "rm", "README.md")
	runGitIn(t, started.Runtime.Path, "add", "-A")
	runGitIn(t, started.Runtime.Path, "commit", "-m", "child")
	join := func(want validity.JoinState, reason string) {
		t.Helper()
		if x := indexOf(t, engine, parent); len(x.Joins) != 1 || x.Joins[0].State != want || x.Joins[0].Reason != reason {
			t.Fatalf("joins=%+v, want %s %s", x.Joins, want, reason)
		}
	}
	for _, name := range []string{"out.txt", second} {
		body, err := os.ReadFile(filepath.Join(started.Runtime.Path, name))
		if err != nil {
			t.Fatal(err)
		}
		put(t, filepath.Join(root, name), string(body))
	}
	join(validity.JoinUnapplied, "commits_not_applied") // the file the child removed is still here
	if err := os.Remove(filepath.Join(root, "README.md")); err != nil {
		t.Fatal(err)
	}
	join(validity.JoinUnverified, "parent_check_unverified")
	if err := os.Chmod(filepath.Join(root, "out.txt"), 0o755); err != nil {
		t.Fatal(err)
	}
	join(validity.JoinUnapplied, "commits_not_applied")

	runGitIn(t, root, "clean", "-fdq")
	runGitIn(t, root, "checkout", "--", ".")
	runGitIn(t, root, "merge", "-q", started.Runtime.Branch)
	runGitIn(t, root, "rm", "-q", second)
	runGitIn(t, root, "commit", "-m", "drop one")
	if _, err := engine.AcceptCheck(context.Background(), parent, "ok", "reviewer"); err != nil {
		t.Fatal(err)
	}
	join(validity.JoinUnapplied, "changes_reverted")

	engineSQL(t, engine, `INSERT INTO source_fences(scope_kind, scope_ref, epoch, reason, state, created_at, updated_at)
		VALUES('source', ?, 1, 'revoked', 'active', 't', 't')`, session.SourceScopeRef(session.SourceSession, started.SessionID))
	if x := indexOf(t, engine, parent); len(x.Joins) != 0 {
		t.Fatalf("a child fenced as a source is joined: %+v", x.Joins)
	}
}

// Removing a file the child modified is losing part of the product even if the parent passed a
// check at the new version. It is not a replacement file.
func TestValidityIndexMissingModifiedProduct(t *testing.T) {
	useChecks(t, `{"ok":{"kind":"test","command":"true"}}`)
	root, escape := taskRepo(t)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	approveChecks(t, e)
	parent := newParentSession(t, e, &taskFake{escape: escape})
	child, err := s.startExecutionTask(t.Context(), parent, childMarker+" write out.txt", "", "", AgentOptions{MaxSteps: 4})
	if err != nil {
		t.Fatal(err)
	}
	waitInactive(t, s, child.SessionID)
	put(t, filepath.Join(child.Runtime.Path, "README.md"), "changed by child\n")
	runGitIn(t, child.Runtime.Path, "add", "-A")
	runGitIn(t, child.Runtime.Path, "commit", "-m", "change existing file")
	runGitIn(t, root, "merge", "-q", child.Runtime.Branch)
	runGitIn(t, root, "rm", "README.md")
	if _, err := e.AcceptCheck(t.Context(), parent, "ok", "reviewer"); err != nil {
		t.Fatal(err)
	}
	if x := indexOf(t, e, parent); len(x.Joins) != 1 || x.Joins[0].State != validity.JoinUnapplied || !x.Joins[0].Open {
		t.Fatalf("missing modified file closed the join: %+v", x.Joins)
	}
}

// Change only the child's worktree after its clean status was read. Neither its session epoch nor
// the parent's fingerprint moves.
func TestValidityIndexRejectsChildWorktreeDrift(t *testing.T) {
	root, escape := taskRepo(t)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	parent := newParentSession(t, e, &taskFake{escape: escape})
	child, err := s.startExecutionTask(t.Context(), parent, childMarker+" write out.txt", "", "", AgentOptions{MaxSteps: 4})
	if err != nil {
		t.Fatal(err)
	}
	waitInactive(t, s, child.SessionID)
	runGitIn(t, child.Runtime.Path, "add", "out.txt")
	runGitIn(t, child.Runtime.Path, "commit", "-m", "child")
	runGitIn(t, root, "merge", "-q", child.Runtime.Branch)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	changed := filepath.Join(child.Runtime.Path, "late.txt")
	script := "#!/bin/sh\ncase \" $* \" in *' --raw '*) echo changed > " + quoteCheckPath(changed) + ";; esac\nexec " + quoteCheckPath(git) + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	x, err := e.ValidityIndex(t.Context(), parent)
	if _, statErr := os.Stat(changed); statErr != nil {
		t.Fatal(statErr)
	}
	if !errors.Is(err, ErrContextObservationDrift) || len(x.Joins) != 0 {
		t.Fatalf("mixed child cut: %+v, err=%v", x.Joins, err)
	}
}

// A file git ignores never travels with a commit: a child that wrote nothing else did not do nothing.
func TestValidityIndexDoesNotCloseAChildWithIgnoredFiles(t *testing.T) {
	root, escape := taskRepo(t)
	put(t, filepath.Join(root, ".git", "info", "exclude"), "out.txt\n")
	engine, supervisor := openTaskEngine(t, root)
	defer engine.Close()
	defer supervisor.Close()
	parent := newParentSession(t, engine, &taskFake{escape: escape})
	started, err := supervisor.startExecutionTask(context.Background(), parent, childMarker+" write out.txt", "", "", AgentOptions{MaxSteps: 4})
	if err != nil {
		t.Fatal(err)
	}
	waitInactive(t, supervisor, started.SessionID)
	if x := indexOf(t, engine, parent); len(x.Joins) != 1 || x.Joins[0].State != validity.JoinUnknown || x.Joins[0].Reason != "ignored_files" || !x.Joins[0].Open {
		t.Fatalf("joins=%+v", x.Joins)
	}
}

func TestHubPropagatesBlockedDependenciesInEitherOrder(t *testing.T) {
	e, s := openTaskEngine(t, t.TempDir())
	defer e.Close()
	defer s.Close()
	parent := newParentSession(t, e, &answering{final: "x"})
	units := []taskstate.WorkUnit{
		{ID: "a", Goal: "A", Status: taskstate.WorkCancelled},
		{ID: "b", Goal: "B", Status: taskstate.WorkPending, DependsOn: []string{"a"}},
		{ID: "c", Goal: "C", Status: taskstate.WorkPending, DependsOn: []string{"b"}},
		{ID: "d", Goal: "D", Status: taskstate.WorkCompleted, DependsOn: []string{"c"}},
		{ID: "e", Goal: "E", Status: taskstate.WorkPending, DependsOn: []string{"d"}},
	}
	for range 2 {
		putUnits(t, e, parent, units...)
		view, err := s.Hub(t.Context(), parent)
		if err != nil {
			t.Fatal(err)
		}
		for _, u := range view.Tasks {
			if (u.ID == "b" || u.ID == "c" || u.ID == "e") && u.State != "blocked" {
				t.Errorf("%s is %s despite its blocked prerequisite", u.ID, u.State)
			}
		}
		if _, err := e.ClaimHubTask(t.Context(), HubLeaseRequest{Root: parent, Unit: "e", Holder: parent}); err == nil || !strings.Contains(err.Error(), "dependency") {
			t.Fatalf("lease did not use the same dependency gate: %v", err)
		}
		slices.Reverse(units)
	}
}

// The Hub reads a dependency by the rule work units complete by: any failed or cancelled branch
// blocks the join, whichever dependency comes first.
func TestHubBlocksOnAnyUnsatisfiableDependency(t *testing.T) {
	root, _ := taskRepo(t)
	engine, supervisor := openTaskEngine(t, root)
	defer engine.Close()
	defer supervisor.Close()
	parent := newParentSession(t, engine, &answering{final: "x"})
	for _, tcase := range []struct {
		second taskstate.WorkUnitStatus
		want   string
	}{{taskstate.WorkCancelled, "blocked"}, {taskstate.WorkFailed, "blocked"}, {taskstate.WorkActive, "pending"}} {
		putUnits(t, engine, parent, taskstate.WorkUnit{ID: "a", Goal: "A", Status: taskstate.WorkActive},
			taskstate.WorkUnit{ID: "b", Goal: "B", Status: tcase.second},
			taskstate.WorkUnit{ID: "join", Goal: "J", Status: taskstate.WorkPending, DependsOn: []string{"a", "b"}})
		hub, err := supervisor.Hub(context.Background(), parent)
		if err != nil {
			t.Fatal(err)
		}
		if hub.Tasks[2].State != tcase.want {
			t.Fatalf("b %s: join is %s, want %s", tcase.second, hub.Tasks[2].State, tcase.want)
		}
	}
}

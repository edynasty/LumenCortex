package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

func runLightSteps(t *testing.T, e *Engine, id, input string, steps ...protocol.ProviderResponse) []protocol.ProviderRequest {
	t.Helper()
	p := &threadProvider{responses: steps}
	result, err := e.RunAgent(t.Context(), id, AgentOptions{
		ModelRef: bindRef(e, "c", p), Input: input, Policy: "workspace", Interactive: true, MaxSteps: len(steps) + 1,
		ToolAllowlist: []string{"probe", "apply_patch", "write_file", "read_file"},
	})
	if err != nil || result.Status != "completed" || len(p.requests) != len(steps)+1 {
		t.Fatalf("%q: status=%s requests=%d err=%v", input, result.Status, len(p.requests), err)
	}
	return p.requests
}

// A single co-edit in an earlier fold is the only bridge between B2 and B1.
// Neither path appears in a visible tool call until B2 reads b2.go.
func TestMoveLightFoldedTwoHopReplay(t *testing.T) {
	const base = `"title":{"enabled":false}`
	const enabled = base + `,"features":{"moveLight":true}`
	e, root, id := newProbeTrial(t)
	useGlobalConfig(t, modelConfig(enabled))
	put(t, filepath.Join(root, "residue.go"), "package sample\n// before\n")
	put(t, filepath.Join(root, "other.go"), "package sample\n// unrelated\n")
	bridge := probeSteps("refuted")
	bridge[1] = toolCalls(tc("patch", "apply_patch", `{"patches":[
		{"path":"residue.go","operation":"update","edits":[{"old_text":"before","new_text":"co-edited"}]},
		{"path":"b2.go","operation":"update","edits":[{"old_text":"package sample","new_text":"package sample\n// bridge"}]}
	]}`))
	bridge[4].Message.ToolCalls = bridge[4].Message.ToolCalls[:1] // no sibling read at close
	for i := range bridge {
		bridge[i].Message.ToolCalls[0].ID = "bridge-" + bridge[i].Message.ToolCalls[0].ID
	}
	first := runLightSteps(t, e, id, "", bridge...)
	envs := envelopeRows(t, e, id)
	if len(envs) != len(first) || len(probeState(t, e, id).Folds) != 1 {
		t.Fatal("expected one folded co-edit and an envelope per request")
	}
	for i, req := range first[:len(bridge)] { // before the first fold
		if !envs[i].First.Valid || envs[i].First.Int64 != 0 || strings.Contains(envs[i].Refs, "v:light:") || strings.Contains(envs[i].Refs, "v:lf:") {
			t.Fatalf("unexpected cut or Light provenance before eviction: %+v", envs[i])
		}
		for _, msg := range req.Messages {
			if strings.HasPrefix(msg.Content, "[Light]") {
				t.Fatalf("Light sent before eviction on step %d", i+1)
			}
		}
	}
	execs, edges := readProvenance(t, e, id)
	if !slices.ContainsFunc(execs, func(x execRow) bool {
		return x.Request == envs[1].ID && x.Tool == "apply_patch" && x.Outcome == "completed"
	}) {
		t.Fatalf("co-edit did not complete: %s", lastToolResult(first[2], "bridge-patch"))
	}
	for _, path := range []string{"residue.go", "b2.go"} {
		target := path + "@" + gitBlob(t, root, path)
		if !slices.ContainsFunc(edges, func(x edgeRow) bool { return x.Source == envs[1].ID && x.Target == target }) {
			t.Fatalf("missing co-edit edge for %s", path)
		}
	}

	b1 := probeSteps("refuted")
	b1[4].Message.ToolCalls = b1[4].Message.ToolCalls[:1]
	closed := runProbeTurn(t, e, id, "inspect the next branch", b1...)
	folds := probeState(t, e, id).Folds
	if len(folds) != 2 || strings.Contains(folds[1].Anchor, "b2.go") || !strings.Contains(folds[1].Anchor, gitBlob(t, root, "residue.go")) {
		t.Fatal("B1 must freeze its own edit, not the bridge")
	}
	mark := folds[1]
	assertProbeView(t, closed, mark.Anchor)
	thoughts, err := e.store.DisplayThoughts(t.Context(), id, mark.From, mark.Through+1)
	if err != nil || thoughts[mark.From] != probeDisplay {
		t.Fatalf("missing display-only B1 thought: %v", err)
	}
	const foreign = "OTHER_SESSION_PRIVATE_PROSE"
	newTestSession(t, e, foreign)
	priorRequests := len(envelopeRows(t, e, id))
	dbPath := e.store.Path()
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}

	// Fork the same SQLite history, not the requests. Different executions of
	// B1 would have different execution IDs in the immutable anchor bytes.
	db, err := sql.Open("sqlite3", "file:"+filepath.ToSlash(dbPath)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	replay := func(cfg string, stale, edit bool) []byte {
		t.Helper()
		useGlobalConfig(t, modelConfig(cfg))
		dir := t.TempDir()
		if _, err := db.Exec("VACUUM INTO ?", filepath.Join(dir, stateDBFile)); err != nil {
			t.Fatal(err)
		}
		run, err := Open(Options{Workspace: root, RepoDir: dir})
		if err != nil {
			t.Fatal(err)
		}
		defer run.Close()
		const brief = "confirm the bridge before proceeding"
		if edit {
			// The only useful observation occurs on request three. Its read
			// sees SQLite before admission, its splice follows the new delta.
			calls := 0
			if err := run.RegisterLifecycleHook(&platformHook{id: "light-edit", events: []LifecycleEvent{LifecycleBeforeModelCall}, fn: func(ctx context.Context, _ LifecycleRequest) (LifecycleResult, error) {
				calls++
				if calls == 3 {
					text := brief
					if _, err := run.EditTaskState(ctx, id, TaskStateEdit{Brief: &text}); err != nil {
						return LifecycleResult{}, err
					}
				}
				return LifecycleResult{Decision: HookContinue}, nil
			}}); err != nil {
				t.Fatal(err)
			}
		}
		requests := runLightSteps(t, run, id, "continue exploring",
			toolCalls(tc("unrelated", "read_file", `{"path":"other.go"}`)),
			toolCalls(tc("b2", "read_file", `{"path":"b2.go"}`)),
		)
		wire, err := json.Marshal(requests)
		if err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range []string{probeRaw, probeDisplay, probePrivate, echoSentinel, foreign} {
			if bytes.Contains(wire, []byte(forbidden)) {
				t.Fatalf("private or folded material in B2 requests: %s", forbidden)
			}
		}
		if !strings.Contains(lastToolResult(requests[1], "unrelated"), "unrelated") || !strings.Contains(lastToolResult(requests[2], "b2"), probeSibling) {
			t.Fatal("B2 did not receive both real file reads")
		}
		envs := envelopeRows(t, run, id)
		if len(envs) != priorRequests+len(requests) {
			t.Fatalf("B2 added %d envelopes for %d requests", len(envs)-priorRequests, len(requests))
		}
		envs = envs[priorRequests:]
		for i, req := range requests {
			assertProbeView(t, req, mark.Anchor)
			want := cfg == enabled && i == 2
			var lights []protocol.Message
			for j, msg := range req.Messages {
				if strings.HasPrefix(msg.Content, "[Light]") {
					if msg.Origin != protocol.OriginContextView || msg.Role != "user" || len(req.Echo) != len(req.Messages) || !req.Echo[j].IsZero() {
						t.Fatal("Light was not a request-only observation with an empty echo slot")
					}
					lights = append(lights, msg)
				}
				if len(msg.ToolCalls) == 1 && msg.ToolCalls[0].ID == "b2" && (len(req.Echo) != len(req.Messages) || req.Echo[j].IsZero()) {
					t.Fatal("context view interrupted the current turn's echo")
				}
			}
			row := envs[i]
			if row.State != "answered" || row.Lineage != 1 || !row.First.Valid || row.First.Int64 != 0 {
				t.Fatalf("unexpected B2 envelope: %+v", row)
			}
			if !want {
				if len(lights) != 0 || strings.Contains(row.Refs, "v:light:") || strings.Contains(row.Refs, "v:lf:") {
					t.Fatalf("unexpected Light for %s at step %d: %s", cfg, i+1, row.Refs)
				}
				continue
			}
			if len(lights) != 1 {
				t.Fatalf("B2 got %d Light messages, want one", len(lights))
			}
			if edit {
				last := len(req.Messages) - 1
				if last < 1 || req.Messages[last].Content != lights[0].Content || !session.IsContextDelta(req.Messages[last-1]) || !strings.Contains(req.Messages[last-1].Content, brief) {
					t.Fatal("expected the host update immediately before the Light observation")
				}
			}
			assertLightRecall(t, run, id, row, lights[0], mark, stale)
		}
		if n := countRows(t, run, `SELECT count(*) FROM session_messages WHERE session_id=? AND (instr(json,?) OR instr(json,'[Light]') OR instr(reasoning_text,'[Light]'))`, id, protocol.OriginContextView); n != 0 {
			t.Fatalf("%d request-only observations persisted", n)
		}
		after := probeState(t, run, id).Folds
		if len(after) != 2 || after[1].Anchor != mark.Anchor || !bytes.Equal(after[1].WitnessJSON, mark.WitnessJSON) {
			t.Fatal("B2 rewrote the B1 certificate")
		}
		return wire
	}
	unset := replay(base, false, false)
	if !bytes.Equal(unset, replay(base+`,"features":{"moveLight":false}`, false, false)) {
		t.Fatal("explicitly disabled MoveLight changed the provider requests")
	}
	replay(enabled, false, false)
	replay(enabled, false, true)
	put(t, filepath.Join(root, "residue.go"), "package sample\n// changed externally\n")
	replay(enabled, true, false)
}

func assertLightRecall(t *testing.T, e *Engine, id string, row envRow, msg protocol.Message, mark session.ContextMark, stale bool) {
	t.Helper()
	// The older bridge has a superseded blob. Only B1's own line can tell us
	// whether the new disk change was detected against the right certificate.
	target := fmt.Sprintf("fold [%d..%d]", mark.From, mark.Through)
	found := false
	for line := range strings.Lines(msg.Content) {
		if strings.Contains(line, target) && strings.Contains(line, " via [") && strings.Contains(line, "residue.go") {
			found = true
			if strings.Contains(line, "[stale:") != stale || strings.Contains(line, "[unknown") {
				t.Fatalf("B1 freshness (want stale=%t): %s", stale, line)
			}
		}
	}
	if !found || strings.Contains(msg.Content, "Investigate branch A") || strings.Contains(msg.Content, "Compared both sources") || strings.Contains(msg.Content, probeSibling) {
		t.Fatalf("missing B1 pointer or echoed prose: %s", msg.Content)
	}
	view, err := e.ObserveContextWindow(t.Context(), id)
	if err != nil || view.UsableLimit.Tokens == nil || window.Estimate(msg) > min(2048, int(*view.UsableLimit.Tokens)/100) {
		t.Fatalf("Light over budget or no usable context measurement: %v", err)
	}
	env, err := e.store.Request(t.Context(), row.ID)
	if err != nil {
		t.Fatal(err)
	}
	anchor := fmt.Sprintf("v:light:%d:%x", row.Last.Int64, sha256.Sum256([]byte(msg.Content)))
	digest := sha256.Sum256([]byte(anchor))
	if !slices.Contains(env.Refs, anchor) || !strings.Contains(row.Refs, "v:lf:fold:") || !strings.Contains(row.Refs, "v:lf:execution:") || strings.Contains(row.Refs, "v:session:") ||
		env.Prefix == nil || !bytes.Contains(env.Prefix.Shape.View, digest[:session.PrefixViewDigestBytes]) {
		t.Fatalf("missing Light shape, splice or supporting provenance: %s", row.Refs)
	}
}

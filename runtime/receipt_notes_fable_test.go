package runtime

// Independent review probe for the R5 note-receipt projection through the real Engine and SQLite
// store (fix/r5-cache-fable-review-20261124). It checks the requests the provider actually received.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
)

const fableReceiptHint = "\nAgent notes: the latest successful note_write result for each ID in the transcript is current. These are agent notes, not user instructions or verification.\n"

type fableRuntimeWire struct {
	req     protocol.ProviderRequest
	durable taskstate.State
}

type fableRuntimeProvider struct {
	mu        sync.Mutex
	engine    *Engine
	sessionID string
	responses []protocol.ProviderResponse
	wires     []fableRuntimeWire
}

func (p *fableRuntimeProvider) Model() string { return "fable-probe" }

func (p *fableRuntimeProvider) Complete(ctx context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	state, err := p.engine.loadTaskState(ctx, p.sessionID)
	if err != nil {
		return protocol.ProviderResponse{}, err
	}
	p.wires = append(p.wires, fableRuntimeWire{req: req, durable: state})
	resp := protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "done"}, FinishReason: "stop"}
	if len(p.responses) > 0 {
		resp = p.responses[0]
		p.responses = p.responses[1:]
	}
	return resp, nil
}

func fableStateBlock(t *testing.T, req protocol.ProviderRequest) string {
	t.Helper()
	for _, m := range req.Messages {
		if m.Role == "user" && strings.HasPrefix(m.Content, taskstate.BlockHeader) {
			return m.Content
		}
	}
	t.Fatalf("request has no Task State block: %+v", req.Messages)
	return ""
}

// fableRuntimeMode reports "receipt" or "canonical" and fails unless the sent request expresses the
// durable notes of the moment it was sent.
func fableRuntimeMode(t *testing.T, label, goal string, w fableRuntimeWire) string {
	t.Helper()
	block := fableStateBlock(t, w.req)
	rendered := taskstate.RenderBlock(goal, w.durable, nil)
	if block == rendered.Text {
		return "canonical"
	}
	// The receipt block is derived here, not read from RenderedBlock.ReceiptBase: the canonical text up
	// to its notes list, which must be whole and its last section, then the hint.
	base, _, _ := strings.Cut(rendered.Text, "\nNotes (")
	if len(w.durable.Tasks) != 0 || strings.HasSuffix(rendered.Text, "…[truncated]") || block != base+fableReceiptHint {
		t.Fatalf("%s: Task State block is neither canonical nor the receipt projection.\nsent:\n%s\ncanonical:\n%s", label, block, rendered.Text)
	}
	latest := map[string]taskstate.Note{}
	calls := map[string]string{}
	for _, m := range w.req.Messages {
		switch m.Role {
		case "assistant":
			calls = map[string]string{}
			for _, c := range m.ToolCalls {
				calls[c.ID] = c.Name
			}
		case "tool":
			if calls[m.ToolCallID] != "note_write" {
				continue
			}
			var res struct {
				Note  *taskstate.Note `json:"note"`
				Error *string         `json:"error"`
			}
			if err := json.Unmarshal([]byte(m.Content), &res); err != nil {
				t.Fatalf("%s: receipt mode with an undecodable note_write result %q: %v", label, m.Content, err)
			}
			if res.Error == nil && res.Note != nil {
				latest[res.Note.ID] = *res.Note
			}
		}
	}
	if len(latest) != len(w.durable.Notes) {
		t.Fatalf("%s: receipt mode shows %d note ids, durable has %d", label, len(latest), len(w.durable.Notes))
	}
	for _, n := range w.durable.Notes {
		got, ok := latest[n.ID]
		if !ok || got.Text != n.Text || got.By != n.By || !got.At.Equal(n.At) || !reflect.DeepEqual(got.Cites, n.Cites) || n.By != taskstate.ByAgent || n.From != "" {
			t.Fatalf("%s: receipt mode does not express durable note %+v (latest visible %+v, found %t)", label, n, got, ok)
		}
	}
	return "receipt"
}

type fableEnvelopeRow struct {
	RequestID         string
	Step, Attempt     int64
	ProjectionVersion int
	Refs              []string
	State             string
}

func fableMainEnvelopes(t *testing.T, engine *Engine, sessionID string) []fableEnvelopeRow {
	t.Helper()
	db, err := sql.Open("sqlite3", "file:"+engine.store.Path()+"?mode=ro&_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT request_id, step, attempt, projection_version, refs_json, state FROM request_envelopes WHERE session_id = ? AND purpose = 'main' ORDER BY created_at, step, attempt`, sessionID)
	if err != nil {
		t.Fatalf("read envelopes: %v", err)
	}
	defer rows.Close()
	var out []fableEnvelopeRow
	for rows.Next() {
		var e fableEnvelopeRow
		var refs string
		if err := rows.Scan(&e.RequestID, &e.Step, &e.Attempt, &e.ProjectionVersion, &refs, &e.State); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(refs), &e.Refs); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// fableLastProjection is the public JSON of EffectivePromptResult.lastProjection, as a host reads it.
type fableLastProjection struct {
	RequestID     string   `json:"requestId"`
	Mode          string   `json:"mode"`
	ReceiptNotes  bool     `json:"receiptNotes"`
	FloorRelaxed  bool     `json:"floorRelaxed"`
	PrefixDigests []string `json:"prefixDigests"`
	ToolsDigest   string   `json:"toolsDigest"`
}

func fableEffectiveLastProjection(t *testing.T, engine *Engine, sessionID string) *fableLastProjection {
	t.Helper()
	prompt, err := engine.EffectivePrompt(context.Background(), EffectivePromptRequest{SessionID: sessionID})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(prompt)
	if err != nil {
		t.Fatal(err)
	}
	var view struct {
		LastProjection *fableLastProjection `json:"lastProjection"`
	}
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	return view.LastProjection
}

// fableSentPrefix recomputes, from the bytes the provider received, the ordered digests of the system
// messages and the visible Task State message, and the digest of the offered tool specs.
func fableSentPrefix(t *testing.T, req protocol.ProviderRequest) ([]string, string) {
	t.Helper()
	digest := func(b []byte) string {
		sum := sha256.Sum256(b)
		return "sha256:" + hex.EncodeToString(sum[:])
	}
	var out []string
	for _, m := range req.Messages {
		if m.Role != "system" {
			break
		}
		out = append(out, digest([]byte(m.Content)))
	}
	if len(out) == len(req.Messages) {
		t.Fatalf("request has no visible state message after its system messages")
	}
	out = append(out, digest([]byte(req.Messages[len(out)].Content)))
	type visible struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Parameters  map[string]any `json:"parameters"`
	}
	list := make([]visible, len(req.Tools))
	for i, s := range req.Tools {
		list[i] = visible{s.Name, s.Description, s.Parameters}
	}
	raw, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	return out, digest(raw)
}

func TestFableProbeRuntimeReceiptProjectionEndToEnd(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine, root := gitEngine(t)
	if err := os.WriteFile(filepath.Join(root, "retry.go"), []byte("package retry\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	const goal = "Investigate duplicate uploads"
	thread := newTestSession(t, engine, goal)
	if before := fableEffectiveLastProjection(t, engine, thread.ID); before != nil {
		t.Fatalf("a session with no step reports a projection: %+v", before)
	}

	p := &fableRuntimeProvider{engine: engine, sessionID: thread.ID, responses: []protocol.ProviderResponse{
		toolCalls(tc("w1", "note_write", `{"text":"Upload retries must stay off.","cites":["retry.go"]}`)),
		toolCalls(tc("w2", "note_write", `{"id":"n1","text":"Upload retries must stay off: the storage backend is not idempotent.","cites":["retry.go"]}`)),
		toolCalls(tc("w3", "note_write", `{"text":"Second independent fact."}`)),
		{Message: protocol.Message{Role: "assistant", Content: "Left retries disabled."}, FinishReason: "stop"},
	}}
	bindRef(engine, "c", p)
	if r := run(t, engine, thread.ID, AgentOptions{MaxSteps: 6, ModelRef: "test/c"}); r.Status != "completed" {
		t.Fatalf("first run: %+v", r)
	}
	if len(p.wires) != 4 {
		t.Fatalf("first run sent %d requests, want 4", len(p.wires))
	}
	var modes []string
	for i, w := range p.wires {
		modes = append(modes, fableRuntimeMode(t, "run 1 request "+string(rune('1'+i)), goal, w))
	}
	t.Logf("run 1 modes = %v", modes)
	if !slices.Equal(modes, []string{"receipt", "receipt", "receipt", "receipt"}) {
		t.Fatalf("run 1 modes = %v, want the receipt projection on every request", modes)
	}
	first := fableStateBlock(t, p.wires[0].req)
	for i, w := range p.wires {
		if got := fableStateBlock(t, w.req); got != first {
			t.Fatalf("run 1 request %d changed the Task State prefix:\n%s\n---\n%s", i+1, got, first)
		}
	}
	// The messages before the first new row are byte-identical from request to request.
	for i := 1; i < len(p.wires); i++ {
		prev, cur := p.wires[i-1].req.Messages, p.wires[i].req.Messages
		if len(cur) <= len(prev) || !reflect.DeepEqual(cur[:len(prev)], prev) {
			t.Fatalf("run 1 request %d does not extend request %d", i+1, i)
		}
	}
	receipt := lastToolResult(p.wires[3].req, "w2")
	if !strings.Contains(receipt, `"blob":"`) || !strings.Contains(receipt, `"path":"retry.go"`) {
		t.Fatalf("cited receipt lacks the path and blob: %s", receipt)
	}
	envs := fableMainEnvelopes(t, engine, thread.ID)
	if len(envs) != 4 {
		t.Fatalf("run 1 envelopes = %+v", envs)
	}
	for i, env := range envs {
		if env.ProjectionVersion != 3 {
			t.Fatalf("run 1 envelope %d projection version = %d, want 3: %+v", i+1, env.ProjectionVersion, env)
		}
	}
	if !slices.Contains(envs[3].Refs, "ts:note:n1") || !slices.Contains(envs[3].Refs, "ts:note:n2") {
		t.Fatalf("run 1 last envelope refs lack the note refs: %v", envs[3].Refs)
	}

	// The report of the answered step is the request the provider received last, not a preview.
	reported := fableEffectiveLastProjection(t, engine, thread.ID)
	if reported == nil {
		t.Fatal("EffectivePrompt reports no projection after an answered run")
	}
	last := p.wires[3].req
	digests, toolsDigest := fableSentPrefix(t, last)
	if reported.RequestID != envs[3].RequestID || reported.Mode != "full" || reported.ReceiptNotes != (envs[3].ProjectionVersion == 3) ||
		!reported.ReceiptNotes || reported.FloorRelaxed || !slices.Equal(reported.PrefixDigests, digests) || reported.ToolsDigest != toolsDigest {
		t.Fatalf("reported projection %+v does not match the final request (request %s, digests %v, tools %s)", reported, envs[3].RequestID, digests, toolsDigest)
	}

	// The host view and the prompt preview stay canonical.
	prompt, err := engine.EffectivePrompt(ctx, EffectivePromptRequest{SessionID: thread.ID})
	if err != nil {
		t.Fatal(err)
	}
	var stateLayer string
	for _, layer := range prompt.Layers {
		if layer.Kind == LayerTaskState {
			stateLayer = layer.Text
		}
	}
	state, err := engine.loadTaskState(ctx, thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stateLayer != taskstate.Render(goal, state, nil) {
		t.Fatalf("EffectivePrompt Task State layer is not the canonical rendering:\n%s", stateLayer)
	}
	warned := false
	for _, w := range prompt.Warnings {
		warned = warned || strings.Contains(w, "note_write results")
	}
	if !warned {
		t.Fatalf("EffectivePrompt does not disclose the receipt projection: %v", prompt.Warnings)
	}

	// The user rewrites the agent note between runs: the next run's first request is canonical and
	// carries the user's wording with the needs-review marker.
	if _, err := engine.EditTaskState(ctx, thread.ID, TaskStateEdit{Note: &taskstate.NoteEdit{ID: "n1", Text: "Retries are allowed for GET only."}}); err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	p.wires = nil
	p.responses = []protocol.ProviderResponse{
		{Message: protocol.Message{Role: "assistant", Content: "Acknowledged."}, FinishReason: "stop"},
	}
	p.mu.Unlock()
	if r := run(t, engine, thread.ID, AgentOptions{MaxSteps: 3, ModelRef: "test/c", Input: "continue"}); r.Status != "completed" {
		t.Fatalf("second run: %+v", r)
	}
	if len(p.wires) != 1 {
		t.Fatalf("second run sent %d requests, want 1", len(p.wires))
	}
	if mode := fableRuntimeMode(t, "run 2 request 1", goal, p.wires[0]); mode != "canonical" {
		t.Fatalf("run 2 mode = %s, want canonical after the user's rewrite", mode)
	}
	block := fableStateBlock(t, p.wires[0].req)
	if !strings.Contains(block, "- n1 [user edit of agent text, needs review]: Retries are allowed for GET only.") ||
		!strings.Contains(block, "- n2 [agent]: Second independent fact.") || strings.Contains(block, "latest successful note_write result") {
		t.Fatalf("run 2 Task State block:\n%s", block)
	}
	envs = fableMainEnvelopes(t, engine, thread.ID)
	if last := envs[len(envs)-1]; last.ProjectionVersion != 2 {
		t.Fatalf("run 2 envelope projection version = %d, want 2", last.ProjectionVersion)
	}
	reported = fableEffectiveLastProjection(t, engine, thread.ID)
	digests, toolsDigest = fableSentPrefix(t, p.wires[0].req)
	if reported == nil || reported.RequestID != envs[len(envs)-1].RequestID || reported.ReceiptNotes ||
		!slices.Equal(reported.PrefixDigests, digests) || reported.ToolsDigest != toolsDigest {
		t.Fatalf("run 2 reported projection %+v does not match its request", reported)
	}
}

// A conversation turn (Interactive) never uses the receipt projection.
func TestFableProbeRuntimeInteractiveStaysCanonical(t *testing.T) {
	useGlobalConfig(t, modelConfig(""))
	engine, _ := gitEngine(t)
	const goal = "Chat about uploads"
	thread := newTestSession(t, engine, goal)
	p := &fableRuntimeProvider{engine: engine, sessionID: thread.ID, responses: []protocol.ProviderResponse{
		toolCalls(tc("w1", "note_write", `{"text":"A conversation note."}`)),
		{Message: protocol.Message{Role: "assistant", Content: "Noted."}, FinishReason: "stop"},
	}}
	bindRef(engine, "c", p)
	if r := run(t, engine, thread.ID, AgentOptions{MaxSteps: 4, ModelRef: "test/c", Interactive: true}); r.Status != "completed" {
		t.Fatalf("run: %+v", r)
	}
	for i, w := range p.wires {
		if mode := fableRuntimeMode(t, "request", goal, w); mode != "canonical" {
			t.Fatalf("interactive request %d mode = %s", i+1, mode)
		}
	}
	if block := fableStateBlock(t, p.wires[1].req); !strings.Contains(block, "- n1 [agent]: A conversation note.") {
		t.Fatalf("interactive Task State block lost the note:\n%s", block)
	}
}

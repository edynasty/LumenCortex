package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

const (
	probeDisplay = "display-only-probe-thought"
	probePrivate = "live-only-probe-thought"
	probeRaw     = "RAW_PROBE_EVIDENCE"
	probeSibling = "B2_SIBLING_EVIDENCE"
)

func newProbeTrial(t *testing.T) (*Engine, string, string) {
	t.Helper()
	useGlobalConfig(t, modelConfig(`"title":{"enabled":false}`))
	e, root := gitEngine(t)
	if v := countRows(t, e, `PRAGMA user_version`); v < 35 {
		t.Fatalf("probe marks require state format 35, got %d", v)
	}
	for _, name := range []string{"a1.go", "a2.go", "b2.go"} {
		body := "package sample\n// " + probeSibling + "\n"
		if name != "b2.go" {
			body = "package sample\n// " + probeRaw + name + "\n" + strings.Repeat("// 0123456789012345\n", 800)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return e, root, newTestSession(t, e, "Inspect the sample files").ID
}

// One result per step until close. Its sibling belongs to the next exploration.
func probeSteps(outcome string) []protocol.ProviderResponse {
	steps := []protocol.ProviderResponse{
		toolCalls(tc("open", "probe", `{"action":"open","goal":"Investigate branch A"}`)),
		toolCalls(tc("edit", "write_file", `{"path":"residue.go","content":"package sample\n// at close\n"}`)),
		toolCalls(tc("read1", "read_file", `{"path":"a1.go"}`)),
		toolCalls(tc("read2", "read_file", `{"path":"a2.go"}`)),
	}
	if outcome == "abandoned" {
		return steps // completion, not the model, must retire the probe
	}
	return append(steps, toolCalls(
		tc("close", "probe", fmt.Sprintf(`{"action":"close","outcome":%q,"finding":"Compared both sources"}`, outcome)),
		tc("sibling", "read_file", `{"path":"b2.go"}`),
	))
}

func runProbeTurn(t *testing.T, e *Engine, id, input string, steps ...protocol.ProviderResponse) protocol.ProviderRequest {
	t.Helper()
	var last protocol.ProviderRequest
	p := &exitProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		last = req
		data, err := json.Marshal(req.Messages)
		if err != nil || bytes.Contains(data, []byte(probeDisplay)) || bytes.Contains(data, []byte(probePrivate)) {
			t.Errorf("request %d: invalid messages or replayed thought: %v", n, err)
		}
		if n > len(steps) {
			return finalResponse("inspected"), nil
		}
		if n == 1 {
			if !hasTool(req, "probe") || req.OnDelta == nil {
				return protocol.ProviderResponse{}, fmt.Errorf("missing probe or reasoning stream")
			}
			req.OnDelta(protocol.StreamDelta{Thought: probeDisplay})
			req.OnDelta(protocol.StreamDelta{Thought: probePrivate, LiveOnly: true})
		}
		return steps[n-1], nil
	}}
	result, err := e.RunAgent(t.Context(), id, AgentOptions{
		ModelRef: bindRef(e, "c", p), Input: input, Policy: "workspace", Interactive: true, MaxSteps: len(steps) + 1,
		ToolAllowlist: []string{"probe", "write_file", "read_file"},
	})
	if err != nil || result.Status != "completed" || result.Final != "inspected" || p.n != len(steps)+1 {
		t.Fatalf("probe run: status=%s requests=%d err=%v", result.Status, p.n, err)
	}
	return last
}

func probeState(t *testing.T, e *Engine, id string) session.ContextState {
	t.Helper()
	s, err := e.store.ContextMarks(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func assertProbeView(t *testing.T, req protocol.ProviderRequest, anchor string) {
	t.Helper()
	assertPaired(t, req.Messages)
	seen := 0
	for _, m := range req.Messages {
		if m.Content == anchor {
			if m.Origin != protocol.OriginContextView || m.Role != "user" {
				t.Fatal("fold did not use a request-only user observation")
			}
			seen++
		}
		if strings.Contains(m.Content, probeRaw) || m.ToolCallID == "open" || m.ToolCallID == "edit" || m.ToolCallID == "read1" || m.ToolCallID == "read2" {
			t.Fatal("folded exchange still present beside anchor")
		}
		if m.ToolCallID == "close" && seen != 1 {
			t.Fatal("close group must follow the anchor")
		}
	}
	if seen != 1 {
		t.Fatalf("got %d copies of frozen anchor, want one", seen)
	}
}

func TestProbeOnePerStepMaskedLabelsAndNestedAbandonment(t *testing.T) {
	e, _, id := newProbeTrial(t)
	const secret = "sk-abcdefghijklmnopqrstuv"
	open := func(callID, goal string) protocol.ToolCall {
		return tc(callID, "probe", fmt.Sprintf(`{"action":"open","goal":%q}`, goal))
	}
	req := runProbeTurn(t, e, id, "",
		toolCalls(open("first", "line one\n"+secret), tc("second", "probe", `{"action":"close","outcome":"refuted"}`)),
		toolCalls(open("invalid", strings.Repeat("界", 86))),
		toolCalls(open("level2", "two")), toolCalls(open("level3", "three")), toolCalls(open("level4", "four")),
		toolCalls(open("deep", "fifth")),
		toolCalls(tc("close4", "probe", `{"action":"close","outcome":"confirmed"}`)),
	)
	for _, callID := range []string{"second", "invalid", "deep"} {
		if !strings.Contains(lastToolResult(req, callID), `"error"`) {
			t.Fatalf("%s was not refused", callID)
		}
	}
	if n := countRows(t, e, `SELECT count(*) FROM session_context_marks WHERE session_id=? AND kind='open'`, id); n != 4 {
		t.Fatalf("got %d opens, want 4", n)
	}
	if n := countRows(t, e, `SELECT count(*) FROM session_context_marks WHERE session_id=? AND kind='close' AND outcome='abandoned'`, id); n != 3 {
		t.Fatalf("got %d automatic closes, want 3", n)
	}
	if n := countRows(t, e, `SELECT count(*) FROM session_context_marks WHERE session_id=? AND kind='close' AND outcome='confirmed' AND open_seq=(SELECT max(open_seq) FROM session_context_marks WHERE session_id=? AND kind='open')`, id, id); n != 1 {
		t.Fatal("explicit close was not LIFO")
	}
	if n := countRows(t, e, `SELECT count(*) FROM session_context_marks WHERE session_id=? AND goal='line one sk-[redacted]'`, id); n != 1 {
		t.Fatal("open label was not frozen as a masked single line")
	}
	if n := countRows(t, e, `SELECT count(*) FROM session_messages WHERE session_id=? AND instr(json,?)`, id, secret); n != 0 {
		t.Fatal("secret persisted in raw probe arguments")
	}
	if marks := probeState(t, e, id); len(marks.Open) != 0 || len(marks.Folds) != 0 || len(marks.Pending) != 0 {
		t.Fatal("unfinished obligations or undersized folds")
	}
}

func TestProbeFoldLiveReopenAndReset(t *testing.T) {
	for _, outcome := range []string{"refuted", "confirmed", "abandoned"} {
		t.Run(outcome, func(t *testing.T) {
			e, root, id := newProbeTrial(t)
			steps := probeSteps(outcome)
			last := runProbeTurn(t, e, id, "", steps...)
			state := probeState(t, e, id)
			if len(state.Open) != 0 || len(state.Folds)+len(state.Pending) != 1 || (len(state.Pending) == 1) != (outcome == "confirmed") {
				t.Fatalf("%s: open=%d folded=%d pending=%d", outcome, len(state.Open), len(state.Folds), len(state.Pending))
			}
			marks := state.Folds
			if outcome == "confirmed" {
				marks = state.Pending
			}
			m := marks[0]
			envs := envelopeRows(t, e, id)
			if len(envs) != len(steps)+1 || m.Outcome != outcome || m.From != envs[0].Answered.Int64 || m.OpenSeq != m.From || m.Through != envs[4].Answered.Int64-1 {
				t.Fatalf("wrong %s interval %d..%d; envelopes=%+v", outcome, m.From, m.Through, envs)
			}
			if n := countRows(t, e, `SELECT count(*) FROM session_context_marks WHERE session_id=? AND kind='close' AND outcome=? AND open_seq=? AND through_seq=?`, id, outcome, m.From, m.Through); n != 1 {
				t.Fatalf("recorded %d matching closes, want one", n)
			}
			blob := gitBlob(t, root, "residue.go")
			execs, _ := readProvenance(t, e, id)
			if len(execs) < 2 || execs[1].Tool != "write_file" || execs[1].Outcome != "completed" || !strings.Contains(m.Anchor, blob) || !strings.Contains(m.Anchor, execs[1].ID) || !bytes.Contains(m.WitnessJSON, []byte(blob)) || !bytes.Contains(m.WitnessJSON, []byte(execs[1].ID)) {
				t.Fatal("frozen evidence does not match the committed edit and its execution")
			}
			if n := countRows(t, e, `SELECT count(*) FROM session_context_marks WHERE session_id=? AND (instr(anchor||witness_json, ?) OR instr(anchor||witness_json, ?) OR instr(anchor||witness_json, ?))`, id, probeDisplay, probePrivate, probeRaw); n != 0 {
				t.Fatal("thoughts or raw reads leaked into a certificate")
			}
			original := transcriptRows(t, e, id)
			assertPaired(t, original)
			reads := 0
			for _, row := range original {
				if row.Origin == protocol.OriginContextView || row.Content == m.Anchor {
					t.Fatal("request-only anchor entered stored history")
				}
				if row.Role == "tool" && strings.Contains(row.Content, probeRaw) {
					reads += window.Estimate(row)
				}
			}
			if reads <= 8192 {
				t.Fatalf("real read results only cost %d local units", reads)
			}
			if outcome != "abandoned" && (!strings.Contains(lastToolResult(last, "sibling"), probeSibling) || !strings.Contains(lastToolResult(last, "close"), outcome)) {
				t.Fatal("close group or sibling read lost from next request")
			}
			if outcome == "refuted" {
				assertProbeView(t, last, m.Anchor)
			} else if !strings.Contains(lastToolResult(last, "read1"), probeRaw) || !strings.Contains(lastToolResult(last, "read2"), probeRaw) {
				t.Fatal("read results disappeared before pressure or successful completion")
			}
			if err := e.Close(); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "residue.go"), []byte("package sample\n// changed after close\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if outcome == "confirmed" {
				// Lower only the maintenance watermark; the raw history still fits physically.
				useGlobalConfig(t, modelConfig(`"title":{"enabled":false},"compaction":{"thresholdPercent":15}`))
			}
			e = openEngineAt(t, root)
			resumed := runProbeTurn(t, e, id, "continue")
			assertProbeView(t, resumed, m.Anchor)
			if outcome != "abandoned" && !strings.Contains(lastToolResult(resumed, "sibling"), probeSibling) {
				t.Fatal("resume lost the sibling read")
			}
			after := probeState(t, e, id)
			if len(after.Pending) != 0 || len(after.Folds) != 1 || after.Folds[0].AnchorDigest != m.AnchorDigest || !bytes.Equal(after.Folds[0].WitnessJSON, m.WitnessJSON) {
				t.Fatal("resume or activation changed the frozen certificate")
			}
			space, err := e.ContextSpace(t.Context(), id)
			if err != nil || space.WindowStartSeq != 0 || space.ShakeBeforeSeq != 0 {
				t.Fatalf("fold moved durable history boundaries: %+v %v", space, err)
			}
			thoughts, err := e.store.DisplayThoughts(t.Context(), id, 0, m.Through+1)
			if err != nil || thoughts[m.From] != probeDisplay {
				t.Fatalf("display-only thought lost or mixed with private reasoning: %v", err)
			}
			if _, err := e.ResetContext(t.Context(), id); err != nil {
				t.Fatal(err)
			}
			reset := probeState(t, e, id)
			if reset.Revision <= after.Revision || len(reset.Folds)+len(reset.Pending)+len(reset.Open) != 0 {
				t.Fatal("reset did not invalidate prior marks")
			}
			for _, row := range runProbeTurn(t, e, id, "after reset").Messages {
				if row.Content == m.Anchor || strings.Contains(row.Content, probeRaw) || strings.Contains(row.Content, probeSibling) {
					t.Fatal("pre-reset probe reached a fresh request")
				}
			}
			history := transcriptRows(t, e, id)
			if len(history) < len(original) || !reflect.DeepEqual(history[:len(original)], original) {
				t.Fatal("resume or reset rewrote the original transcript")
			}
		})
	}
}

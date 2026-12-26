package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

// T1-S2 against the real Engine and SQLite: the envelope rows describe the requests the provider
// received, an answer lands in the same transaction as its answered state, and no hidden reasoning
// reaches the database.

type envRow struct {
	ID, State, Purpose, RunID, Digest, Refs string
	Reason                                  sql.NullString
	Step, Attempt, Lineage                  int
	First, Last, Answered                   sql.NullInt64
}

func envelopeRows(t *testing.T, engine *Engine, sessionID string) []envRow {
	t.Helper()
	db, err := sql.Open("sqlite3", "file:"+engine.store.Path()+"?mode=ro&_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT request_id, state, purpose, COALESCE(run_id, ''), COALESCE(tool_specs_digest, ''), refs_json, reason,
		step, attempt, lineage_complete, first_seq, last_seq, answered_seq
		FROM request_envelopes WHERE session_id = ? ORDER BY created_at, rowid`, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []envRow
	for rows.Next() {
		var r envRow
		if err := rows.Scan(&r.ID, &r.State, &r.Purpose, &r.RunID, &r.Digest, &r.Refs, &r.Reason, &r.Step, &r.Attempt, &r.Lineage, &r.First, &r.Last, &r.Answered); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// specsDigest recomputes the tool digest from the tools the provider received, independently of the
// loop's code: name, description and schema in the order sent.
func specsDigest(t *testing.T, tools []protocol.ToolSpec) string {
	t.Helper()
	type visible struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Parameters  map[string]any `json:"parameters"`
	}
	list := make([]visible, len(tools))
	for i, s := range tools {
		list[i] = visible{s.Name, s.Description, s.Parameters}
	}
	raw, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func TestRealEngineEnvelopesMatchTheRequestsSent(t *testing.T) {
	engine := openTestEngine(t)
	handle := newTestSession(t, engine, "write a file")
	var requests []protocol.ProviderRequest
	provider := &exitProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		requests = append(requests, req)
		if n == 1 {
			return protocol.ProviderResponse{Message: protocol.Message{ToolCalls: []protocol.ToolCall{
				{ID: "w1", Name: "write_file", Arguments: json.RawMessage(`{"path":"a.txt","content":"x"}`)},
			}}, FinishReason: "tool_calls"}, nil
		}
		return protocol.ProviderResponse{Message: protocol.Message{Content: "done"}}, nil
	}}
	if _, err := engine.runAgentWith(context.Background(), handle.ID, provider, AgentOptions{Policy: "workspace", MaxSteps: 4}); err != nil {
		t.Fatal(err)
	}
	envs := envelopeRows(t, engine, handle.ID)
	if len(envs) != len(requests) || len(requests) != 2 {
		t.Fatalf("envelopes=%d requests=%d, want 2 each", len(envs), len(requests))
	}
	stored := transcript(t, handle)
	for i, env := range envs {
		req := requests[i]
		if env.State != "answered" || env.Purpose != "main" || !env.Answered.Valid || env.Lineage != 1 {
			t.Fatalf("envelope %d = %+v", i, env)
		}
		if env.RunID == "" || env.RunID != envs[0].RunID || env.Step != i+1 || env.Attempt != 0 {
			t.Errorf("envelope %d identity = %+v", i, env)
		}
		if env.Digest != specsDigest(t, req.Tools) {
			t.Errorf("envelope %d: digest %s, tools sent hash to %s", i, env.Digest, specsDigest(t, req.Tools))
		}
		// The transcript rows of the request are exactly the stored rows [first, last].
		n := int(env.Last.Int64 - env.First.Int64 + 1)
		sent := req.Messages[len(req.Messages)-n:]
		for k, m := range sent {
			want := stored[int(env.First.Int64)+k]
			if m.Role != want.Role || m.Content != want.Content || m.ToolCallID != want.ToolCallID {
				t.Fatalf("envelope %d row %d: request carried %+v, database holds %+v", i, k, m, want)
			}
		}
		if before := req.Messages[len(req.Messages)-n-1]; before.Role != "user" || !strings.Contains(before.Content, "Objective") {
			t.Errorf("envelope %d: the message before the window is %q, want the Task State block", i, before.Role)
		}
		if stored[env.Answered.Int64].Role != "assistant" {
			t.Errorf("envelope %d answered_seq %d is a %s row", i, env.Answered.Int64, stored[env.Answered.Int64].Role)
		}
		if !strings.Contains(env.Refs, "ts:v") || !strings.Contains(env.Refs, "sys:prompt:") {
			t.Errorf("envelope %d refs = %s", i, env.Refs)
		}
	}
	if envs[1].Last.Int64 <= envs[0].Last.Int64 {
		t.Errorf("windows %d and %d: the second request must see the rows between", envs[0].Last.Int64, envs[1].Last.Int64)
	}
}

// A delivered but unusable reply is metered. Only the response passed back to
// the loop can own an assistant row, including a terminal empty/length reply.
func TestEmptyReplySQLite(t *testing.T) {
	const sentinel = "PRIVATE-EMPTY-REPLY-ECHO"
	for _, tc := range []struct {
		name, firstFinish, secondFinish, content, kind string
	}{
		{"recovered", "stop", "stop", "done", ""},
		{"empty_twice", "stop", "stop", " \t", "empty_response"},
		{"length_first", protocol.FinishLength, "", "", "output_limit"},
		{"length_second", "stop", protocol.FinishLength, "", "output_limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := openTestEngine(t)
			handle := newTestSession(t, engine, "finish the task")
			var sent []protocol.ProviderRequest
			p := &exitProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				sent = append(sent, req)
				resp := protocol.ProviderResponse{FinishReason: tc.firstFinish, Usage: completeRuntimeUsage(100, 536)}
				if n > 1 {
					resp.Message.Content, resp.FinishReason = tc.content, tc.secondFinish
					resp.Usage = completeRuntimeUsage(100, 13)
				}
				if strings.TrimSpace(resp.Message.Content) == "" {
					resp.Echo = protocol.NewEcho("reasoning_content", []byte(sentinel), 8)
					resp.Usage.OutputUsage = &protocol.OutputUsage{Reasoning: protocol.TokenBucket{Tokens: resp.Usage.CompletionTokens, Known: 1}}
				}
				return resp, nil
			}}
			res, err := engine.runAgentWith(t.Context(), handle.ID, p, AgentOptions{Policy: "workspace", MaxSteps: 1})
			info, cause := sessionState(t, engine, handle.ID)
			if tc.kind == "" {
				if err != nil || cause != nil || info.Status != "completed" || res.Final != tc.content {
					t.Fatalf("recovery: status=%s cause=%+v final=%q err=%v", info.Status, cause, res.Final, err)
				}
			} else if err == nil || cause == nil || cause.Kind != tc.kind || info.Status != "interrupted" || res.Status != "interrupted" {
				t.Fatalf("terminal response: status=%s cause=%+v err=%v", info.Status, cause, err)
			}
			calls, output, reasoning := 2, int64(549), int64(536)
			if tc.firstFinish == protocol.FinishLength {
				calls, output = 1, 536
			} else if tc.kind != "" {
				reasoning = output
			}
			envs := envelopeRows(t, engine, handle.ID)
			if len(sent) != calls || len(envs) != calls {
				t.Fatalf("sends=%d envelopes=%d, want %d", len(sent), len(envs), calls)
			}
			last := envs[calls-1]
			if calls == 2 {
				first := envs[0]
				// Compare the complete replayable request, not the attempt-local callback.
				if sent[0].OnDelta == nil || sent[1].OnDelta == nil {
					t.Fatal("retry omitted the private-tag filter")
				}
				sent[0].OnDelta, sent[1].OnDelta = nil, nil
				if first.State != "unknown" || first.Reason.String != "empty_response" || first.Answered.Valid ||
					first.Step != 1 || first.Attempt != 0 || first.ID == last.ID || first.RunID != last.RunID ||
					first.Lineage != 1 || first.First != last.First || first.Last != last.Last || !reflect.DeepEqual(sent[0], sent[1]) {
					t.Fatalf("retry changed the request or left a bad settlement: %+v", envs)
				}
			}
			rows := transcript(t, handle)
			if last.State != "answered" || last.Attempt != calls-1 || last.Step != 1 || !last.Answered.Valid ||
				last.Answered.Int64 != last.Last.Int64+1 || len(rows) != int(last.Answered.Int64)+1 || rows[len(rows)-1].Content != tc.content {
				t.Fatalf("unexpected answer or synthetic rows: envelopes=%+v rows=%d", envs, len(rows))
			}
			var usage protocol.Usage
			decodeJSON(t, info.Usage, &usage)
			if !reflect.DeepEqual(res.Usage, usage) || usage.Requests != int64(calls) || usage.CompletionTokens != output ||
				usage.OutputUsage == nil || usage.OutputUsage.Reasoning.Tokens != reasoning || usage.TotalTokens != int64(calls)*100+output ||
				res.Spend.ModelRequests != calls || res.Spend.KnownTokens != usage.TotalTokens {
				t.Fatalf("usage=%+v output=%+v spend=%+v", usage, usage.OutputUsage, res.Spend)
			}
			assertNoEnvelopeReasoning(t, engine, sentinel)
		})
	}
}

// Provider reasoning is run memory: neither the answer row nor an envelope nor any journal entry may
// hold it, in the database file or its WAL.
func TestHiddenReasoningNeverReachesTheDatabaseThroughEnvelopes(t *testing.T) {
	const sentinel = "HIDDEN-REASONING-SENTINEL-T1S2"
	engine := openTestEngine(t)
	handle := newTestSession(t, engine, "think")
	provider := &exitProvider{fn: func(_ context.Context, n int, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		resp := protocol.ProviderResponse{Message: protocol.Message{Content: "answer"}, FinishReason: "stop"}
		resp.Echo = protocol.NewEcho("reasoning_content", []byte(sentinel), 8)
		return resp, nil
	}}
	if _, err := engine.runAgentWith(context.Background(), handle.ID, provider, AgentOptions{Policy: "workspace", MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	if len(envelopeRows(t, engine, handle.ID)) != 1 {
		t.Fatal("no envelope was written")
	}
	assertNoEnvelopeReasoning(t, engine, sentinel)
}

func assertNoEnvelopeReasoning(t *testing.T, engine *Engine, sentinel string) {
	t.Helper()
	for _, name := range []string{"lumencortex.db", "lumencortex.db-wal"} {
		raw, err := os.ReadFile(filepath.Join(filepath.Dir(engine.store.Path()), name))
		if err != nil {
			continue
		}
		if bytes.Contains(raw, []byte(sentinel)) {
			t.Errorf("%s holds the hidden reasoning sentinel", name)
		}
	}
}

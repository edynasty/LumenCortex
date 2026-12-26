package runtime

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestAcceptedThoughtDisplayIsSeparateFromReplay(t *testing.T) {
	for _, tc := range []struct {
		name, settings string
		persist        bool
	}{
		{"default without observer", `"features":{"reasoningStream":false}`, true},
		{"disabled with observer", `"reasoning":{"persist":false}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useGlobalConfig(t, `{`+tc.settings+`,"roles":{"default":"test/a"},"title":{"enabled":false},"providers":{"test":{"settings":{"baseURL":"http://localhost:9"},"models":{"a":{}}}}}`)
			e := openTestEngine(t)
			h := newTestSession(t, e, "inspect the contract")
			ctx := t.Context()
			p := &exitProvider{fn: func(_ context.Context, n int, r protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				if n == 1 {
					r.OnDelta(protocol.StreamDelta{Thought: "display-"})
					r.OnDelta(protocol.StreamDelta{Thought: "raw-private", LiveOnly: true})
					r.OnDelta(protocol.StreamDelta{Thought: "summary"})
					out := finalResponse("accepted")
					out.Echo = protocol.NewEcho("private", []byte("signature-private"), 1)
					return out, nil
				}
				data, err := json.Marshal(r.Messages)
				if err != nil || !strings.Contains(string(data), "accepted") || strings.Contains(string(data), "display-summary") || strings.Contains(string(data), "raw-private") {
					t.Error("next run failed to replay just the answer")
				}
				for _, echo := range r.Echo {
					if !echo.IsZero() {
						t.Error("echo survived across runs")
					}
				}
				return finalResponse("continued"), nil
			}}
			bindRef(e, "a", p)
			opts := AgentOptions{Interactive: true}
			var live strings.Builder
			if !tc.persist {
				opts.OnDelta = func(d protocol.StreamDelta) { live.WriteString(d.Thought) }
			}
			if result := run(t, e, h.ID, opts); result.Final != "accepted" {
				t.Fatal(result.Status)
			}
			if !tc.persist && live.String() != "display-raw-privatesummary" {
				t.Fatal("turning persistence off changed the live stream")
			}
			seq, err := e.store.NewestMessageSeq(ctx, h.ID)
			if err != nil {
				t.Fatal(err)
			}
			if result := run(t, e, h.ID, AgentOptions{Interactive: true, Input: "continue"}); result.Final != "continued" {
				t.Fatal(result.Status)
			}
			got, err := e.store.DisplayThoughts(ctx, h.ID, 0, seq+10)
			if err != nil || (tc.persist && (len(got) != 1 || got[seq] != "display-summary")) || (!tc.persist && len(got) != 0) {
				t.Fatalf("unexpected display history: rows=%d err=%v", len(got), err)
			}
			if n := countRows(t, e, `SELECT count(*) FROM session_messages WHERE session_id=? AND
				(instr(json, 'display-summary') OR instr(json, 'raw-private') OR instr(json, 'signature-private') OR instr(reasoning_text, 'private'))`, h.ID); n != 0 {
				t.Fatal("private content reached SQLite or display text entered message JSON")
			}
		})
	}
}

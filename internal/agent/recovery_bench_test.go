package agent

import (
	"fmt"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// BenchmarkSessionRecovery includes tail reconciliation, SQLite transcript streaming
// and the first complete window. Keep the same 128-row batches and physical budget
// at all sizes. Setup, migration and seeding are outside the timed path.
func BenchmarkSessionRecovery(b *testing.B) {
	for _, n := range []int{100, 1000, 4000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			ctx := b.Context()
			db, err := session.Open(b.TempDir())
			if err != nil {
				b.Fatal(err)
			}
			defer db.Close()
			const id = "recovery"
			rows := make([]protocol.Message, 0, n)
			for i := 0; i < n; i += 4 {
				tool := fmt.Sprintf("read-%d", i)
				rows = append(rows,
					protocol.Message{Role: "user", Content: "check the current file"},
					protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call(tool, "read_file", `{"path":"report"}`)}},
					protocol.Message{Role: "tool", Name: "read_file", ToolCallID: tool, Content: strings.Repeat("line of output\n", 24)},
					protocol.Message{Role: "assistant", Content: "checked report"},
				)
			}
			if err := db.ImportSessions(ctx, []session.ImportedSession{{Session: session.Session{ID: id, Goal: "review", Status: "completed"}, Messages: rows}}); err != nil {
				b.Fatal(err)
			}
			store := realSQLiteAgentStore{s: db}
			const capacity = 1 << 20
			b.ReportAllocs()
			for b.Loop() {
				if added, err := db.Reconcile(ctx, id); err != nil || added != 0 {
					b.Fatalf("repair %d: %v", added, err)
				}
				var r run
				if err := r.load(ctx, store, id, nil, capacity); err != nil {
					b.Fatal(err)
				}
				w, err := window.Build(window.Input{Transcript: r.transcript}, window.Budget{Context: capacity})
				if err != nil || w.FirstSeq != 0 || w.LastSeq != int64(n-1) {
					b.Fatalf("window %d..%d: %v", w.FirstSeq, w.LastSeq, err)
				}
			}
		})
	}
}

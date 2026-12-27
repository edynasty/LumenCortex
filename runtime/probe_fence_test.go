package runtime

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestH09WithdrawFoldBetweenLiveRequests(t *testing.T) {
	for _, source := range []string{"request", "message"} {
		t.Run(source, func(t *testing.T) { withdrawFoldBetweenLiveRequests(t, source) })
	}
}

func withdrawFoldBetweenLiveRequests(t *testing.T, source string) {
	e, _, id := newProbeTrial(t)
	steps := probeSteps("refuted")
	db, err := sql.Open("sqlite3", "file:"+filepath.ToSlash(e.store.Path())+"?mode=rw")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p := &exitProvider{fn: func(ctx context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n <= len(steps) {
			return steps[n-1], nil
		}
		if n == len(steps)+1 {
			state, err := e.store.ContextMarks(ctx, id)
			if err != nil || len(state.Folds) != 1 {
				return protocol.ProviderResponse{}, fmt.Errorf("live anchor missing: %v", err)
			}
			m := state.Folds[0]
			assertProbeView(t, req, m.Anchor)
			// No revision bump, consumer fence or extra probe operation.
			ref := fmt.Sprintf("message:%s:%d", id, m.From+1)
			if source == "request" {
				if err := db.QueryRowContext(ctx, `SELECT 'request:'||request_id FROM request_envelopes
					WHERE session_id=? AND answered_seq=? AND purpose='main'`, id, m.From).Scan(&ref); err != nil {
					return protocol.ProviderResponse{}, err
				}
			}
			if _, err := db.ExecContext(ctx, `INSERT INTO source_fences(scope_kind,scope_ref,epoch,reason,state,created_at,updated_at)
				VALUES('source',?,3,'revoked','active','t','t')`, ref); err != nil {
				return protocol.ProviderResponse{}, err
			}
			next := toolCalls(tc("follow", "read_file", `{"path":"b2.go"}`))
			next.Echo = protocol.NewEcho("opaque", []byte("bound-to-old-anchor"), 5).BoundToPrefix()
			return next, nil
		}
		assertProbeView(t, req, window.WithheldContent)
		for _, echo := range req.Echo {
			if !echo.IsZero() {
				t.Error("signed replay survived a changed prefix")
			}
		}
		if lastToolResult(req, "follow") == "" {
			t.Error("lost post-fold receipt on reprojection")
		}
		return finalResponse("done"), nil
	}}
	result, err := e.RunAgent(t.Context(), id, AgentOptions{
		ModelRef: bindRef(e, "c", p), Policy: "workspace", Interactive: true, MaxSteps: len(steps) + 2,
		ToolAllowlist: []string{"probe", "write_file", "read_file"},
	})
	if err != nil || result.Status != "completed" || result.Final != "done" || p.n != len(steps)+2 {
		t.Fatalf("consumer stopped or provider replayed: status=%s requests=%d err=%v", result.Status, p.n, err)
	}
	if n := countRows(t, e, `SELECT count(*) FROM request_envelopes WHERE session_id=? AND state='failed' AND reason=?`, id, session.ReasonFenced); n != 1 {
		t.Fatalf("got %d stale admissions, want exactly one", n)
	}
	if marks := probeState(t, e, id); len(marks.Folds) != 1 || marks.Folds[0].Kind != "withdrawn" {
		t.Fatal("live and reloaded projections disagree on withdrawal")
	}
}

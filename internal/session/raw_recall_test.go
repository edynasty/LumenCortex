package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"
)

func openRawRecallTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "raw_recall.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestAuthorizedContextRowsFiltersBeforeLimitAndMultiHopSubtree(t *testing.T) {
	st := openRawRecallTestStore(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	// One older authorized session.
	if err := st.Create(ctx, Session{
		ID: "s_auth_old", Goal: "generic older task", Status: "completed",
		CreatedAt: base, UpdatedAt: base,
	}); err != nil {
		t.Fatal(err)
	}
	// Multi-hop subtree under exclude root: root -> child -> grandchild.
	for i, id := range []string{"s_root", "s_child", "s_grandchild"} {
		at := base.Add(time.Duration(i+1) * time.Second)
		if err := st.Create(ctx, Session{
			ID: id, Goal: "tree " + id, Status: "completed",
			CreatedAt: at, UpdatedAt: at,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.db.ExecContext(ctx,
		`INSERT INTO session_relations(child_session_id, parent_session_id, kind, created_at, metadata_json) VALUES ('s_child', 's_root', 'task', ?, '{}'), ('s_grandchild', 's_child', 'task', ?, '{}')`,
		base.Format(time.RFC3339Nano), base.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}

	// Add 20 newer fenced sessions and 10 newer maintenance sessions (> limit=5!).
	for i := 0; i < 20; i++ {
		id := fmt.Sprintf("s_fenced_%02d", i)
		at := base.Add(time.Duration(100+i) * time.Second)
		if err := st.Create(ctx, Session{ID: id, Goal: "fenced", Status: "completed", CreatedAt: at, UpdatedAt: at}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.RevokeSession(ctx, id, "test_fence"); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 10; i++ {
		id := fmt.Sprintf("s_maint_%02d", i)
		at := base.Add(time.Duration(200+i) * time.Second)
		if err := st.Create(ctx, Session{
			ID: id, Goal: "maintenance", Status: "completed", CreatedAt: at, UpdatedAt: at,
			Metadata: json.RawMessage(`{"purpose":"maintenance"}`),
		}); err != nil {
			t.Fatal(err)
		}
	}

	rows, err := st.AuthorizedContextRows(ctx, "s_root", 5, 240)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != "s_auth_old" {
		t.Fatalf("expected only [s_auth_old] despite 30 newer fenced/maintenance rows and 2-hop subtree, got %+v", rows)
	}
}

func TestReadMessagesWithinBudgetEnforcesStrictByteCap(t *testing.T) {
	st := openRawRecallTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	if err := st.Create(ctx, Session{ID: "s_big", Goal: "big", Status: "completed", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}

	// 50 x ~256 KiB rows (~13.1 MiB total) against an 8 MiB budget (exact WP2-SOL-06 counterexample).
	payload := map[string]string{
		"role":    "tool",
		"name":    "bash",
		"content": strings.Repeat("a", 256<<10),
	}
	for i := 0; i < 50; i++ {
		if _, err := st.AppendMessage(ctx, "s_big", "tool", payload); err != nil {
			t.Fatal(err)
		}
	}

	const budget = 8 << 20 // 8,388,608 B
	rows, rawBytes, hit, err := st.ReadMessagesWithinBudget(ctx, "s_big", -1, 50, budget)
	if err != nil {
		t.Fatal(err)
	}
	if !hit {
		t.Fatalf("expected budgetHit=true")
	}
	if rawBytes > budget {
		t.Fatalf("rawBytes=%d exceeded strict budget=%d", rawBytes, budget)
	}
	if len(rows) != 31 {
		t.Fatalf("expected 31 newest rows to fit in 8 MiB, got %d (rawBytes=%d)", len(rows), rawBytes)
	}
	// Must be newest 31 rows (seq 19..49) in ascending order!
	if rows[0].Seq != 19 || rows[len(rows)-1].Seq != 49 {
		t.Fatalf("expected seqs 19..49 ascending, got %d..%d", rows[0].Seq, rows[len(rows)-1].Seq)
	}

	// Single row larger than tiny budget returns 0 rows cleanly with budgetHit=true.
	tinyRows, tinyBytes, tinyHit, err := st.ReadMessagesWithinBudget(ctx, "s_big", -1, 50, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if len(tinyRows) != 0 || tinyBytes != 0 || !tinyHit {
		t.Fatalf("expected 0 rows, 0 bytes, budgetHit=true on tiny budget, got rows=%d bytes=%d hit=%v", len(tinyRows), tinyBytes, tinyHit)
	}

	// Zero remaining budget MUST still report budgetHit=true when older rows exist (WP2-R2-SOL-03).
	zeroRows, zeroBytes, zeroHit, err := st.ReadMessagesWithinBudget(ctx, "s_big", 19, 40, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(zeroRows) != 0 || zeroBytes != 0 || !zeroHit {
		t.Fatalf("expected 0 rows, 0 bytes, budgetHit=true on zero budget with older rows, got rows=%d bytes=%d hit=%v", len(zeroRows), zeroBytes, zeroHit)
	}
	hasOlder, err := st.HasMessageBefore(ctx, "s_big", 19)
	if err != nil || !hasOlder {
		t.Fatalf("HasMessageBefore(19) = %v, %v; want true, nil", hasOlder, err)
	}
	hasBeforeZero, err := st.HasMessageBefore(ctx, "s_big", 0)
	if err != nil || hasBeforeZero {
		t.Fatalf("HasMessageBefore(0) = %v, %v; want false, nil", hasBeforeZero, err)
	}
}

func TestAnySessionWithdrawnCoherentAndEmptyCancellation(t *testing.T) {
	st := openRawRecallTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	for _, id := range []string{"s1", "s2"} {
		if err := st.Create(ctx, Session{ID: id, Goal: id, Status: "completed", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	w, err := st.AnySessionWithdrawn(ctx, []string{"s1", "s2"})
	if err != nil || w {
		t.Fatalf("expected false, nil; got %v, %v", w, err)
	}
	if _, err := st.RevokeSession(ctx, "s2", "test"); err != nil {
		t.Fatal(err)
	}
	w, err = st.AnySessionWithdrawn(ctx, []string{"s1", "s2"})
	if err != nil || !w {
		t.Fatalf("expected true, nil after revoking s2; got %v, %v", w, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := st.AnySessionWithdrawn(canceled, nil); err == nil {
		t.Fatalf("expected error on canceled ctx with empty IDs")
	}
}

func TestReadToolSuffixWithinBudget_SOL02_04(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()

	insertRaw := func(t *testing.T, st *Store, sid string, seq int64, role string, raw any) {
		t.Helper()
		if _, err := st.db.ExecContext(ctx,
			`INSERT INTO session_messages(session_id, seq, role, json) VALUES(?, ?, ?, ?)`,
			sid, seq, role, raw); err != nil {
			t.Fatal(err)
		}
	}

	// 1. 12 MiB stop rows (role='tool' over cap vs role='user' boundary) transfer 0 JSON bytes
	// and never materialize 12 MiB in Go heap before enforcing the budget.
	t.Run("Oversized12MiBToolAndUserStopRows", func(t *testing.T) {
		for _, tc := range []struct {
			name         string
			role2        string
			wantComplete bool
		}{
			{"overcap_tool_row", "tool", false},
			{"non_tool_user_stop_row", "user", true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				st := openRawRecallTestStore(t)
				sid := "s_12m_" + tc.name
				if err := st.Create(ctx, Session{ID: sid, Goal: sid, Status: "completed", CreatedAt: now, UpdatedAt: now}); err != nil {
					t.Fatal(err)
				}
				insertRaw(t, st, sid, 0, "assistant", `{"role":"assistant","tool_calls":[{"id":"x","name":"bash","arguments":{}}]}`)
				insertRaw(t, st, sid, 1, "tool", `{"role":"tool","tool_call_id":"x","content":"ok"}`)
				bigBody := fmt.Sprintf(`{"role":%q,"tool_call_id":"y","content":%q}`, tc.role2, strings.Repeat("Z", 12<<20))
				insertRaw(t, st, sid, 2, tc.role2, bigBody)

				var beforeMS, afterMS goruntime.MemStats
				goruntime.ReadMemStats(&beforeMS)
				out, rawBytes, complete, err := st.ReadToolSuffixWithinBudget(ctx, sid, 2, 498, 8<<20)
				goruntime.ReadMemStats(&afterMS)
				if err != nil {
					t.Fatalf("unexpected err: %v", err)
				}
				if complete != tc.wantComplete || len(out) != 0 || rawBytes != 0 {
					t.Fatalf("got out=%d rawBytes=%d complete=%v; want 0, 0, %v", len(out), rawBytes, complete, tc.wantComplete)
				}
				if delta := afterMS.TotalAlloc - beforeMS.TotalAlloc; delta > 2<<20 {
					t.Fatalf("expected bounded Go allocation (<2 MiB) without materializing 12 MiB JSON, got TotalAlloc delta=%d", delta)
				}
			})
		}
	})

	// 2. Small eligible tool row followed by 12 MiB user stop transfers ONLY the small tool row;
	// small eligible tool row followed by 12 MiB tool row transfers 0 bytes and fails closed.
	t.Run("PrefixToolBefore12MiBUserOrTool", func(t *testing.T) {
		st := openRawRecallTestStore(t)
		big := strings.Repeat("Q", 12<<20)

		sidUser := "s_small_then_big_user"
		if err := st.Create(ctx, Session{ID: sidUser, Goal: sidUser, Status: "completed", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		small := `{"role":"tool","tool_call_id":"y","content":"small"}`
		insertRaw(t, st, sidUser, 2, "tool", small)
		insertRaw(t, st, sidUser, 3, "user", fmt.Sprintf(`{"role":"user","content":%q}`, big))
		out, rawBytes, complete, err := st.ReadToolSuffixWithinBudget(ctx, sidUser, 2, 10, 8<<20)
		if err != nil || !complete || len(out) != 1 || rawBytes != len(small) {
			t.Fatalf("small+big_user: out=%d rawBytes=%d complete=%v err=%v", len(out), rawBytes, complete, err)
		}

		sidTool := "s_small_then_big_tool"
		if err := st.Create(ctx, Session{ID: sidTool, Goal: sidTool, Status: "completed", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		insertRaw(t, st, sidTool, 2, "tool", small)
		insertRaw(t, st, sidTool, 3, "tool", fmt.Sprintf(`{"role":"tool","tool_call_id":"z","content":%q}`, big))
		out, rawBytes, complete, err = st.ReadToolSuffixWithinBudget(ctx, sidTool, 2, 10, 8<<20)
		if err != nil || complete || len(out) != 0 || rawBytes != 0 {
			t.Fatalf("small+big_tool: out=%d rawBytes=%d complete=%v err=%v (want 0, 0, false, nil)", len(out), rawBytes, complete, err)
		}
	})

	// 3. Embedded NUL (\x00) and U+000B (\v) in SQLite TEXT/BLOB json and role boundaries.
	t.Run("NULAndVerticalTabByteCountingAndRoleBoundaries", func(t *testing.T) {
		st := openRawRecallTestStore(t)
		// 3a: Embedded NUL in TEXT json followed by 12 MiB payload must still be counted by
		// octet_length(json) (unlike length(text), which truncates at NUL) and fail closed with 0 bytes.
		sidNulBig := "s_nul_big"
		if err := st.Create(ctx, Session{ID: sidNulBig, Goal: sidNulBig, Status: "completed", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		nulBig := "{\"role\":\"tool\"}\x00" + strings.Repeat("N", 12<<20)
		insertRaw(t, st, sidNulBig, 2, "tool", nulBig)
		out, rawBytes, complete, err := st.ReadToolSuffixWithinBudget(ctx, sidNulBig, 2, 10, 8<<20)
		if err != nil || complete || len(out) != 0 || rawBytes != 0 {
			t.Fatalf("nul_big: out=%d rawBytes=%d complete=%v err=%v; want 0, 0, false, nil", len(out), rawBytes, complete, err)
		}

		// 3b: Small embedded NUL and U+000B payloads under budget preserve exact raw bytes (TEXT & BLOB).
		sidNulSmall := "s_nul_small"
		if err := st.Create(ctx, Session{ID: sidNulSmall, Goal: sidNulSmall, Status: "completed", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		nulSmall := []byte("{\"role\":\"tool\"}\x00after_nul")
		vtabSmall := []byte("\v{\"role\":\"tool\",\"content\":\"v\vtab\"}")
		insertRaw(t, st, sidNulSmall, 2, "tool", string(nulSmall))
		insertRaw(t, st, sidNulSmall, 3, "tool", string(vtabSmall))
		exactTotal := len(nulSmall) + len(vtabSmall)

		out, rawBytes, complete, err = st.ReadToolSuffixWithinBudget(ctx, sidNulSmall, 2, 10, exactTotal)
		if err != nil || !complete || len(out) != 2 || rawBytes != exactTotal {
			t.Fatalf("exact nul+vtab: out=%d rawBytes=%d complete=%v err=%v (want 2, %d, true, nil)", len(out), rawBytes, complete, err, exactTotal)
		}
		if !bytes.Equal(out[0].JSON, nulSmall) || !bytes.Equal(out[1].JSON, vtabSmall) {
			t.Fatalf("raw bytes altered across NUL/U+000B transfer: got %q and %q", out[0].JSON, out[1].JSON)
		}
		// One byte less must fail closed with 0 bytes transferred.
		out, rawBytes, complete, err = st.ReadToolSuffixWithinBudget(ctx, sidNulSmall, 2, 10, exactTotal-1)
		if err != nil || complete || len(out) != 0 || rawBytes != 0 {
			t.Fatalf("exact-1 nul+vtab: out=%d rawBytes=%d complete=%v err=%v (want 0, 0, false, nil)", len(out), rawBytes, complete, err)
		}

		// 3c: Non-exact role boundaries ("tool\x00", "tool\v", "TOOL", "tool ", "assistant", "")
		// terminate suffix scan immediately with 0 JSON bytes transferred.
		for idx, stopRole := range []string{"tool\x00", "tool\x00extra", "tool\v", "\vtool", "TOOL", "tool ", "assistant", ""} {
			sid := fmt.Sprintf("s_stop_role_%d", idx)
			if err := st.Create(ctx, Session{ID: sid, Goal: sid, Status: "completed", CreatedAt: now, UpdatedAt: now}); err != nil {
				t.Fatal(err)
			}
			insertRaw(t, st, sid, 2, stopRole, strings.Repeat("S", 1<<20))
			out, rawBytes, complete, err := st.ReadToolSuffixWithinBudget(ctx, sid, 2, 10, 64)
			if err != nil || !complete || len(out) != 0 || rawBytes != 0 {
				t.Fatalf("stopRole=%q: out=%d rawBytes=%d complete=%v err=%v (want 0, 0, true, nil)", stopRole, len(out), rawBytes, complete, err)
			}
		}
	})

	// 4. Exact row caps (including maxRows == 0 boundary), negative caps, cancellation, and fencing.
	t.Run("RowCapsCancellationAndRevocation", func(t *testing.T) {
		st := openRawRecallTestStore(t)
		sid := "s_caps_revoke"
		if err := st.Create(ctx, Session{ID: sid, Goal: sid, Status: "completed", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		rowJSON := `{"role":"tool","tool_call_id":"t","content":"x"}`
		insertRaw(t, st, sid, 2, "tool", rowJSON)
		insertRaw(t, st, sid, 3, "tool", rowJSON)
		insertRaw(t, st, sid, 4, "user", `{"role":"user","content":"done"}`)

		// maxRows == 2 exact match succeeds.
		out, rawBytes, complete, err := st.ReadToolSuffixWithinBudget(ctx, sid, 2, 2, 8<<20)
		if err != nil || !complete || len(out) != 2 || rawBytes != 2*len(rowJSON) {
			t.Fatalf("maxRows=2: out=%d rawBytes=%d complete=%v err=%v", len(out), rawBytes, complete, err)
		}
		// maxRows == 1 with 2 tool rows fails closed with 0 bytes transferred.
		out, rawBytes, complete, err = st.ReadToolSuffixWithinBudget(ctx, sid, 2, 1, 8<<20)
		if err != nil || complete || len(out) != 0 || rawBytes != 0 {
			t.Fatalf("maxRows=1: out=%d rawBytes=%d complete=%v err=%v", len(out), rawBytes, complete, err)
		}
		// maxRows == 0 starting at user row (seq=4) succeeds with 0 bytes; starting at tool (seq=2) fails closed.
		out, rawBytes, complete, err = st.ReadToolSuffixWithinBudget(ctx, sid, 4, 0, 8<<20)
		if err != nil || !complete || len(out) != 0 || rawBytes != 0 {
			t.Fatalf("maxRows=0 at user: out=%d rawBytes=%d complete=%v err=%v", len(out), rawBytes, complete, err)
		}
		out, rawBytes, complete, err = st.ReadToolSuffixWithinBudget(ctx, sid, 2, 0, 8<<20)
		if err != nil || complete || len(out) != 0 || rawBytes != 0 {
			t.Fatalf("maxRows=0 at tool: out=%d rawBytes=%d complete=%v err=%v", len(out), rawBytes, complete, err)
		}
		// Negative maxRows/maxBytes fails closed cleanly with 0 bytes.
		out, rawBytes, complete, err = st.ReadToolSuffixWithinBudget(ctx, sid, 2, -1, 8<<20)
		if err != nil || complete || len(out) != 0 || rawBytes != 0 {
			t.Fatalf("maxRows=-1: out=%d rawBytes=%d complete=%v err=%v", len(out), rawBytes, complete, err)
		}

		// Canceled context fails immediately with 0 bytes.
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		out, rawBytes, complete, err = st.ReadToolSuffixWithinBudget(canceled, sid, 2, 10, 8<<20)
		if !errors.Is(err, context.Canceled) || len(out) != 0 || rawBytes != 0 || complete {
			t.Fatalf("canceled ctx: out=%d rawBytes=%d complete=%v err=%v", len(out), rawBytes, complete, err)
		}

		// Fenced session returns ErrFenced with 0 bytes (even when maxRows < 0).
		if _, err := st.RevokeSession(ctx, sid, "test_suffix_revoke"); err != nil {
			t.Fatal(err)
		}
		out, rawBytes, complete, err = st.ReadToolSuffixWithinBudget(ctx, sid, 2, 10, 8<<20)
		if !errors.Is(err, ErrFenced) || len(out) != 0 || rawBytes != 0 || complete {
			t.Fatalf("fenced session: out=%d rawBytes=%d complete=%v err=%v", len(out), rawBytes, complete, err)
		}
		out, rawBytes, complete, err = st.ReadToolSuffixWithinBudget(ctx, sid, 2, -1, -1)
		if !errors.Is(err, ErrFenced) || len(out) != 0 || rawBytes != 0 || complete {
			t.Fatalf("fenced session negative budget: out=%d rawBytes=%d complete=%v err=%v", len(out), rawBytes, complete, err)
		}
	})
}

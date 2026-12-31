package host_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
)

func BenchmarkHostSessionListBudget(b *testing.B) {
	h := newHarness(b, nil, harnessOptions{})
	ctx := b.Context()
	db, err := session.Open(h.engine.StateInfo().Path)
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	final := strings.Repeat("界", (128<<10)/3)
	metadata := json.RawMessage(`{"private":"` + strings.Repeat("x", 32<<10) + `","ui":{"pinned":true}}`)
	for i := range 201 {
		if err := db.Create(ctx, session.Session{ID: fmt.Sprintf("s-%03d", i), UpdatedAt: time.Unix(int64(i), 0).UTC(),
			Status: "completed", Goal: "goal", Final: &final, Metadata: metadata}); err != nil {
			b.Fatal(err)
		}
	}
	raw, err := json.Marshal(hostapi.ListSessionsRequest{Scope: h.client.Workspace(), Limit: 200})
	if err != nil {
		b.Fatal(err)
	}
	for _, method := range []string{hostapi.MethodListSessions, hostapi.MethodListSessionRows} {
		b.Run(method, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				page, err := h.server.Call(ctx, method, raw)
				if err != nil || len(page) > hostapi.MaxPageBytes || !bytes.Contains(page, []byte(`"nextPageToken"`)) {
					b.Fatalf("%s: %d bytes, %v", method, len(page), err)
				}
			}
		})
	}
}

func TestHostSessionListsFenceAndValidateLookahead(t *testing.T) {
	ctx := t.Context()
	h := newHarness(t, nil, harnessOptions{})
	store, err := session.Open(h.engine.StateInfo().Path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for i, id := range []string{"tail", "middle", "head", "withdrawn"} {
		if err := store.Create(ctx, session.Session{ID: id, Goal: id, Status: "completed", UpdatedAt: time.Unix(int64(i), 0).UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.RevokeSession(ctx, "withdrawn", "user_revoked"); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(hostapi.ListSessionsRequest{Scope: h.client.Workspace(), Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	methods := []string{hostapi.MethodListSessions, hostapi.MethodListSessionRows}
	for _, method := range methods {
		page, err := h.server.Call(ctx, method, raw)
		if err != nil || bytes.Contains(page, []byte("withdrawn")) || !bytes.Contains(page, []byte(`"head"`)) ||
			!bytes.Contains(page, []byte(`"middle"`)) || !bytes.Contains(page, []byte(`"nextPageToken"`)) {
			t.Fatalf("%s returned wrong visible prefix: %s, %v", method, page, err)
		}
	}
	// Neither the row-count lookahead nor an earlier byte cutoff may hide a
	// malformed recovery contract from the otherwise successful prefix.
	db, err := sql.Open("sqlite3", store.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `UPDATE sessions SET retry_contract_json='{"unknown":true}' WHERE id='tail'`); err != nil {
		t.Fatal(err)
	}
	for _, overflow := range []bool{false, true} {
		if overflow {
			if _, err := db.ExecContext(ctx, `UPDATE sessions SET goal=? WHERE id='middle'`, strings.Repeat("界", hostapi.MaxPageBytes/3+1)); err != nil {
				t.Fatal(err)
			}
		}
		for _, method := range methods {
			if page, err := h.server.Call(ctx, method, raw); err == nil || len(page) != 0 {
				t.Fatalf("%s overflow=%t returned %d bytes despite corrupt lookahead: %v", method, overflow, len(page), err)
			}
		}
	}
}

func TestP3WP4KeysetPaginationNoDuplicatesOrSkipsUnderConcurrentInsertsAndTies(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, nil, harnessOptions{})
	db, err := session.Open(h.engine.StateInfo().Path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Seed sessions including:
	// - exact timestamp ties (tie-1, tie-2, tie-3) to verify deterministic (updated_at DESC, id DESC) ordering
	// - mixed whole-second ('Z') and sub-second ('.500Z') RFC3339Nano text values to verify exact SQLite raw cursor matching.
	baseTime := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	initial := []session.Session{
		{ID: "s-01-oldest", Status: "created", Goal: "oldest", UpdatedAt: baseTime.Add(1 * time.Second)},
		{ID: "s-02-frac", Status: "created", Goal: "frac", UpdatedAt: baseTime.Add(2*time.Second + 500*time.Millisecond)},
		{ID: "s-03-whole", Status: "created", Goal: "whole", UpdatedAt: baseTime.Add(2 * time.Second)},
		{ID: "s-04-tie-a", Status: "created", Goal: "tie-a", UpdatedAt: baseTime.Add(3 * time.Second)},
		{ID: "s-04-tie-b", Status: "created", Goal: "tie-b", UpdatedAt: baseTime.Add(3 * time.Second)},
		{ID: "s-04-tie-c", Status: "created", Goal: "tie-c", UpdatedAt: baseTime.Add(3 * time.Second)},
		{ID: "s-05-newer", Status: "created", Goal: "newer", UpdatedAt: baseTime.Add(4 * time.Second)},
		{ID: "s-06-newest", Status: "created", Goal: "newest", UpdatedAt: baseTime.Add(5 * time.Second)},
	}
	for _, s := range initial {
		if err := db.Create(ctx, s); err != nil {
			t.Fatalf("seed %s: %v", s.ID, err)
		}
	}

	// Capture expected baseline order from a single full-page read before head inserts.
	baseline, err := h.client.ListSessions(ctx, hostapi.ListSessionsRequest{Scope: h.client.Workspace(), Limit: 50})
	if err != nil {
		t.Fatalf("baseline list: %v", err)
	}
	if len(baseline.Sessions) != len(initial) {
		t.Fatalf("baseline len = %d, want %d", len(baseline.Sessions), len(initial))
	}
	expectedOrder := make([]string, len(baseline.Sessions))
	for i, s := range baseline.Sessions {
		expectedOrder[i] = s.SessionID
	}

	// Page through session.list with Limit=2, inserting 3 brand-new sessions at the head after Page 1!
	// Under legacy offset pagination this caused duplicates and shifted pages; keyset pagination must
	// visit every pre-existing session strictly once with zero duplicates and zero skips.
	var listSeen []string
	var firstListToken string
	token := ""
	inserted := false
	for pageNum := 0; pageNum < 20; pageNum++ {
		p, err := h.client.ListSessions(ctx, hostapi.ListSessionsRequest{
			Scope:     h.client.Workspace(),
			Limit:     2,
			PageToken: token,
		})
		if err != nil {
			t.Fatalf("session.list page %d: %v", pageNum, err)
		}
		for _, s := range p.Sessions {
			if slices.Contains(listSeen, s.SessionID) {
				t.Fatalf("duplicate session %s returned on page %d (seen=%v)", s.SessionID, pageNum, listSeen)
			}
			listSeen = append(listSeen, s.SessionID)
		}
		if pageNum == 0 {
			firstListToken = p.NextPageToken
		}
		if !inserted {
			inserted = true
			for k := 1; k <= 3; k++ {
				if err := db.Create(ctx, session.Session{
					ID:        "head-insert-" + string(rune('0'+k)),
					Status:    "created",
					Goal:      "inserted-mid-scan",
					UpdatedAt: baseTime.Add(time.Duration(10+k) * time.Second),
				}); err != nil {
					t.Fatalf("head insert %d: %v", k, err)
				}
			}
		}
		if p.NextPageToken == "" {
			break
		}
		token = p.NextPageToken
	}
	if !slices.Equal(listSeen, expectedOrder) {
		t.Fatalf("keyset session.list order mismatch:\ngot:  %v\nwant: %v", listSeen, expectedOrder)
	}

	// Repeat keyset scan for session.rows.list while inserting another newer row mid-scan.
	rowBaseline, err := h.client.ListSessionRows(ctx, hostapi.ListSessionsRequest{Scope: h.client.Workspace(), Limit: 50})
	if err != nil {
		t.Fatalf("row baseline: %v", err)
	}
	expectedRows := make([]string, len(rowBaseline.Sessions))
	for i, r := range rowBaseline.Sessions {
		expectedRows[i] = r.Session.SessionID
	}

	var rowsSeen []string
	var firstRowToken string
	token = ""
	inserted = false
	for pageNum := 0; pageNum < 20; pageNum++ {
		p, err := h.client.ListSessionRows(ctx, hostapi.ListSessionsRequest{
			Scope:     h.client.Workspace(),
			Limit:     3,
			PageToken: token,
		})
		if err != nil {
			t.Fatalf("session.rows.list page %d: %v", pageNum, err)
		}
		for _, r := range p.Sessions {
			if slices.Contains(rowsSeen, r.Session.SessionID) {
				t.Fatalf("duplicate row %s returned on page %d", r.Session.SessionID, pageNum)
			}
			rowsSeen = append(rowsSeen, r.Session.SessionID)
		}
		if pageNum == 0 {
			firstRowToken = p.NextPageToken
		}
		if !inserted {
			inserted = true
			if err := db.Create(ctx, session.Session{
				ID:        "head-insert-rows",
				Status:    "created",
				Goal:      "inserted-during-rows-scan",
				UpdatedAt: baseTime.Add(30 * time.Second),
			}); err != nil {
				t.Fatalf("head insert rows: %v", err)
			}
		}
		if p.NextPageToken == "" {
			break
		}
		token = p.NextPageToken
	}
	if !slices.Equal(rowsSeen, expectedRows) {
		t.Fatalf("keyset session.rows.list order mismatch:\ngot:  %v\nwant: %v", rowsSeen, expectedRows)
	}

	// Wrong method is a scope mismatch, not an offset or a usable keyset position.
	if _, err := h.client.ListSessionRows(ctx, hostapi.ListSessionsRequest{Scope: h.client.Workspace(), PageToken: firstListToken}); codeOf(t, err) != hostapi.CodeCursorScopeMismatch {
		t.Fatalf("using session.list token on session.rows.list: err=%v, want CURSOR_SCOPE_MISMATCH", err)
	}
	if _, err := h.client.ListSessions(ctx, hostapi.ListSessionsRequest{Scope: h.client.Workspace(), PageToken: firstRowToken}); codeOf(t, err) != hostapi.CodeCursorScopeMismatch {
		t.Fatalf("using session.rows.list token on session.list: err=%v, want CURSOR_SCOPE_MISMATCH", err)
	}
	legacyOffsetTok := base64.RawURLEncoding.EncodeToString([]byte("p2"))
	if _, err := h.client.ListSessions(ctx, hostapi.ListSessionsRequest{Scope: h.client.Workspace(), PageToken: legacyOffsetTok}); codeOf(t, err) != hostapi.CodeCursorExpired {
		t.Fatalf("legacy offset token on session.list: err=%v, want CURSOR_EXPIRED", err)
	}
}

func TestSolP3KeysetRescanConvergesAfterForeignDeleteAndUpdate(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, rows := range []bool{false, true} {
		name := hostapi.MethodListSessions
		if rows {
			name = hostapi.MethodListSessionRows
		}
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, nil, harnessOptions{})
			peer, err := session.Open(h.engine.StateInfo().Path)
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			at := time.Now().UTC().Add(-time.Hour)
			for i, id := range []string{"tail", "moves", "deleted", "head"} {
				if err := peer.Create(ctx, session.Session{ID: id, Goal: id, Status: "created", UpdatedAt: at.Add(time.Duration(i) * time.Second)}); err != nil {
					t.Fatal(err)
				}
			}
			page := func(token string, limit int) ([]string, string) {
				t.Helper()
				var ids []string
				req := hostapi.ListSessionsRequest{Scope: h.client.Workspace(), Limit: limit, PageToken: token}
				if rows {
					p, err := h.client.ListSessionRows(ctx, req)
					if err != nil {
						t.Fatal(err)
					}
					for _, row := range p.Sessions {
						ids = append(ids, row.Session.SessionID)
					}
					return ids, p.NextPageToken
				}
				p, err := h.client.ListSessions(ctx, req)
				if err != nil {
					t.Fatal(err)
				}
				for _, row := range p.Sessions {
					ids = append(ids, row.SessionID)
				}
				return ids, p.NextPageToken
			}
			first, token := page("", 1)
			if !slices.Equal(first, []string{"head"}) || token == "" {
				t.Fatalf("first page = %v, continuation present = %v", first, token != "")
			}
			if err := peer.Delete(ctx, "deleted"); err != nil {
				t.Fatal(err)
			}
			if err := peer.PatchSessionPresentation(ctx, "moves", json.RawMessage(`{"title":"new title"}`)); err != nil {
				t.Fatal(err)
			}
			tail, next := page(token, 1)
			if !slices.Equal(tail, []string{"tail"}) || next != "" {
				t.Fatalf("continuation after peer write = %v, next = %q", tail, next)
			}
			all, _ := page("", 10)
			if !slices.Equal(all, []string{"moves", "head", "tail"}) {
				t.Fatalf("rescan did not converge: %v", all)
			}
		})
	}
}

func TestP3WP4OversizedRecordBoundedOmissionNeverStallsPagination(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, nil, harnessOptions{})
	db, err := session.Open(h.engine.StateInfo().Path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	baseTime := time.Date(2026, 12, 6, 13, 0, 0, 0, time.UTC)
	giantFinal := strings.Repeat("F", 2<<20) // 2 MiB
	giantGoal := strings.Repeat("G", 3<<20)  // 3 MiB -> combined > 5 MiB (> 4 MiB MaxPageBytes)
	seed := []session.Session{
		{ID: "oldest-ok", Status: "completed", Goal: "small oldest", UpdatedAt: baseTime.Add(1 * time.Second)},
		{ID: "giant-mid", Status: "completed", Goal: giantGoal, Final: &giantFinal, UpdatedAt: baseTime.Add(2 * time.Second)},
		{ID: "newest-ok", Status: "completed", Goal: "small newest", UpdatedAt: baseTime.Add(3 * time.Second)},
	}
	for _, s := range seed {
		if err := db.Create(ctx, s); err != nil {
			t.Fatalf("seed %s: %v", s.ID, err)
		}
	}

	// Get may also omit oversized content; its revision still describes the full projection.
	fullGiant, err := h.client.GetSession(ctx, "giant-mid")
	if err != nil {
		t.Fatalf("GetSession(giant-mid): %v", err)
	}
	if !fullGiant.ContentOmitted || len(fullGiant.OmittedFields) == 0 {
		t.Fatal("v1.4 Get did not identify the omitted content")
	}

	// 1. Page through session.list with Limit=10: must NOT stall with PAYLOAD_TOO_LARGE, must visit all 3!
	var gotList []hostapi.SessionView
	token := ""
	for i := 0; i < 10; i++ {
		p, err := h.client.ListSessions(ctx, hostapi.ListSessionsRequest{Scope: h.client.Workspace(), Limit: 10, PageToken: token})
		if err != nil {
			t.Fatalf("session.list page %d failed (must not stall on oversized row): %v", i, err)
		}
		gotList = append(gotList, p.Sessions...)
		if p.NextPageToken == "" {
			break
		}
		token = p.NextPageToken
	}
	if len(gotList) != 3 || gotList[0].SessionID != "newest-ok" || gotList[1].SessionID != "giant-mid" || gotList[2].SessionID != "oldest-ok" {
		t.Fatalf("session.list did not page cleanly past giant row: len=%d ids=%v", len(gotList), []string{gotList[0].SessionID, gotList[1].SessionID, gotList[2].SessionID})
	}
	giantView := gotList[1]
	if !giantView.ContentOmitted || len(giantView.OmittedFields) == 0 || giantView.OriginalBytes <= hostapi.MaxPageBytes {
		t.Fatalf("giant SessionView missing omission metadata: omitted=%v fields=%v origBytes=%d", giantView.ContentOmitted, giantView.OmittedFields, giantView.OriginalBytes)
	}
	if giantView.ResourceRevision != fullGiant.ResourceRevision {
		t.Fatalf("bounded list ResourceRevision %q != canonical session.get ResourceRevision %q", giantView.ResourceRevision, fullGiant.ResourceRevision)
	}

	// 2. Page through session.rows.list with Limit=10: must ALSO never stall and reach oldest-ok!
	var gotRows []hostapi.SessionRow
	token = ""
	for i := 0; i < 10; i++ {
		p, err := h.client.ListSessionRows(ctx, hostapi.ListSessionsRequest{Scope: h.client.Workspace(), Limit: 10, PageToken: token})
		if err != nil {
			t.Fatalf("session.rows.list page %d failed: %v", i, err)
		}
		gotRows = append(gotRows, p.Sessions...)
		if p.NextPageToken == "" {
			break
		}
		token = p.NextPageToken
	}
	if len(gotRows) != 3 || gotRows[0].Session.SessionID != "newest-ok" || gotRows[1].Session.SessionID != "giant-mid" || gotRows[2].Session.SessionID != "oldest-ok" {
		t.Fatalf("session.rows.list did not page cleanly past giant row: len=%d", len(gotRows))
	}
	if !gotRows[1].Session.ContentOmitted || len(gotRows[1].Session.OmittedFields) == 0 {
		t.Fatalf("giant SessionRow missing omission metadata: %+v", gotRows[1].Session)
	}

	// Legacy pages may return complete rows only; a giant row gives an explicit limit error.
	srv13 := h.newTransport(t)
	hsRaw, _ := json.Marshal(hostapi.HandshakeRequest{ClientName: "v13-pager", ClientVersion: "1.0", HostAPI: "1.3"})
	if _, err := srv13.Call(ctx, hostapi.MethodHandshake, hsRaw); err != nil {
		t.Fatalf("1.3 handshake: %v", err)
	}
	reqRaw, _ := json.Marshal(hostapi.ListSessionsRequest{Scope: h.client.Workspace(), Limit: 10})
	respRaw, err := srv13.Call(ctx, hostapi.MethodListSessionRows, reqRaw)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{`"contentOmitted"`, `"omittedFields"`, `"originalBytes"`, `"resourceRevision"`} {
		if bytes.Contains(respRaw, []byte(forbidden)) {
			t.Fatalf("1.3 leaked %s", forbidden)
		}
	}
	var page hostapi.SessionRowPage
	if err := json.Unmarshal(respRaw, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Sessions) != 1 || page.Sessions[0].Session.SessionID != "newest-ok" || page.NextPageToken == "" {
		t.Fatalf("legacy complete prefix or continuation lost: %+v", page)
	}
	reqRaw, _ = json.Marshal(hostapi.ListSessionsRequest{Scope: h.client.Workspace(), Limit: 10, PageToken: page.NextPageToken})
	if raw, err := srv13.Call(ctx, hostapi.MethodListSessionRows, reqRaw); hostapi.CodeOf(err) != hostapi.CodePayloadTooLarge || len(raw) != 0 {
		t.Fatalf("legacy giant row did not fail closed: %v", err)
	}
}

package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
)

// notebookStore opens a store with one session, ready for notebook tests.
func notebookStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	ctx := context.Background()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err := store.Create(ctx, Session{ID: "s1", Goal: "notebook tests", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	return store, ctx
}

func TestNotebookCreateReadUpdateAndDelete(t *testing.T) {
	store, ctx := notebookStore(t)
	body := "# Plan\n\n## Plan\n\n- [ ] read the code\n\n## Handoff\n\nstart with internal/session\n"
	doc, err := store.CreateNotebook(ctx, "s1", "plan", body, "agent:run1")
	if err != nil {
		t.Fatal(err)
	}
	if doc.ID == "" || doc.Version != 1 || doc.Bytes != len(body) || doc.UpdatedBy != "agent:run1" {
		t.Fatalf("created = %#v", doc)
	}
	if strings.Join(doc.Sections, ",") != "Plan,Handoff" {
		t.Fatalf("sections = %v", doc.Sections)
	}

	// The id and the title both name the notebook.
	for _, ref := range []string{doc.ID, "plan"} {
		got, err := store.GetNotebook(ctx, "s1", ref)
		if err != nil {
			t.Fatalf("get %q: %v", ref, err)
		}
		if got.Body != body || got.Version != 1 {
			t.Fatalf("get %q = %#v", ref, got)
		}
	}
	if _, err := store.GetNotebook(ctx, "s1", "missing"); !errors.Is(err, ErrNotebookNotFound) {
		t.Fatalf("missing notebook: %v", err)
	}

	// An append extends the current version in one transaction.
	updated, err := store.UpdateNotebook(ctx, "s1", "plan", "agent:run2", "append", -1,
		func(current string) (string, error) { return current + "\n## Verification\n\nnot yet\n", nil })
	if err != nil {
		t.Fatal(err)
	}
	if updated.Version != 2 || !strings.Contains(updated.Body, "## Verification") || updated.UpdatedBy != "agent:run2" {
		t.Fatalf("updated = %#v", updated)
	}

	// A compare-and-set against the old version is refused and writes nothing.
	_, err = store.UpdateNotebook(ctx, "s1", "plan", "agent:run3", "replace", 1,
		func(string) (string, error) { return "clobbered", nil })
	var conflict *NotebookConflict
	if !errors.As(err, &conflict) || !errors.Is(err, ErrNotebookVersionConflict) || conflict.CurrentVersion != 2 {
		t.Fatalf("stale write = %v, want a conflict carrying version 2", err)
	}
	if got, _ := store.GetNotebook(ctx, "s1", "plan"); got.Version != 2 || got.Body != updated.Body {
		t.Fatalf("a refused write changed the notebook: %#v", got)
	}

	// The revision history holds both versions, newest first.
	revisions, err := store.NotebookRevisions(ctx, "s1", "plan")
	if err != nil {
		t.Fatal(err)
	}
	if len(revisions) != 2 || revisions[0].Version != 2 || revisions[0].Op != "append" || revisions[1].Op != "create" {
		t.Fatalf("revisions = %#v", revisions)
	}
	if revisions[0].Body != "" {
		t.Fatal("a revision list carried a body")
	}
	first, err := store.NotebookRevision(ctx, "s1", "plan", 1)
	if err != nil {
		t.Fatal(err)
	}
	if first.Body != body || first.Bytes != len(body) {
		t.Fatalf("revision 1 = %#v", first)
	}
	if _, err := store.NotebookRevision(ctx, "s1", "plan", 99); err == nil {
		t.Fatal("an unknown revision was accepted")
	}

	list, err := store.ListNotebooks(ctx, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Title != "plan" || list[0].Version != 2 || list[0].Bytes != len(updated.Body) {
		t.Fatalf("list = %#v", list)
	}

	deleted, err := store.DeleteNotebook(ctx, "s1", "plan")
	if err != nil {
		t.Fatal(err)
	}
	if deleted.Title != "plan" || deleted.Version != 2 {
		t.Fatalf("deleted metadata = %#v", deleted)
	}
	if _, err := store.GetNotebook(ctx, "s1", "plan"); !errors.Is(err, ErrNotebookNotFound) {
		t.Fatalf("deleted notebook still readable: %v", err)
	}
	if revisions, err := store.NotebookRevisions(ctx, "s1", "plan"); !errors.Is(err, ErrNotebookNotFound) || revisions != nil {
		t.Fatalf("deleted notebook's revisions: %v, %v", revisions, err)
	}
}

// A host write of a withdrawn session is refused inside the write, with no revision; a run's write of
// its own session is not. The host holds a version it read before the revocation committed.
func TestHostNotebookWriteOfAWithdrawnSessionIsRefused(t *testing.T) {
	store, ctx := notebookStore(t)
	doc, err := store.CreateNotebook(ctx, "s1", "plan", "# Plan\nkept\n", "agent:run1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.RevokeSession(ctx, "s1", "user_revoked"); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"replace", "append", "section"} {
		if _, err := store.UpdateNotebook(ctx, "s1", doc.ID, "host", op, doc.Version,
			func(string) (string, error) { return "", nil }); !errors.Is(err, ErrNotebookWithdrawn) {
			t.Fatalf("host %s of a withdrawn session: %v", op, err)
		}
	}
	if got, err := store.GetNotebook(ctx, "s1", doc.ID); err != nil || got.Version != 1 || got.Body != doc.Body {
		t.Fatalf("notebook after the refused writes %+v %v", got, err)
	}
	if revs, err := store.NotebookRevisions(ctx, "s1", doc.ID); err != nil || len(revs) != 1 {
		t.Fatalf("revisions after the refused writes %+v %v", revs, err)
	}
	if got, err := store.UpdateNotebook(ctx, "s1", doc.ID, "agent:run2", "append", doc.Version,
		func(current string) (string, error) { return current + "more\n", nil }); err != nil || got.Version != 2 {
		t.Fatalf("the run's own append %+v %v", got, err)
	}
}

func TestNotebookLimitsAreRefused(t *testing.T) {
	store, ctx := notebookStore(t)

	big := strings.Repeat("x", MaxNotebookBytes+1)
	if _, err := store.CreateNotebook(ctx, "s1", "big", big, "host"); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Fatalf("oversized body = %v", err)
	}
	long := strings.Repeat("t", MaxNotebookTitleChars+1)
	if _, err := store.CreateNotebook(ctx, "s1", long, "x", "host"); err == nil || !strings.Contains(err.Error(), "characters") {
		t.Fatalf("oversized title = %v", err)
	}
	if _, err := store.CreateNotebook(ctx, "s1", "  ", "x", "host"); err == nil {
		t.Fatal("blank title accepted")
	}
	if _, err := store.CreateNotebook(ctx, "s1", "two\nlines", "x", "host"); err == nil {
		t.Fatal("multi-line title accepted")
	}
	if _, err := store.CreateNotebook(ctx, "ghost", "plan", "x", "host"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown session = %v", err)
	}

	if _, err := store.CreateNotebook(ctx, "s1", "plan", "x", "host"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateNotebook(ctx, "s1", "plan", "y", "host"); err == nil || !strings.Contains(err.Error(), "already holds") {
		t.Fatalf("duplicate title = %v", err)
	}
	for i := 2; i <= MaxNotebooksPerSession; i++ {
		if _, err := store.CreateNotebook(ctx, "s1", fmt.Sprintf("n%d", i), "x", "host"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.CreateNotebook(ctx, "s1", "one too many", "x", "host"); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("notebook count limit = %v", err)
	}
	// An update cannot grow a notebook past the body limit either.
	if _, err := store.UpdateNotebook(ctx, "s1", "plan", "host", "replace", 1,
		func(string) (string, error) { return big, nil }); err == nil {
		t.Fatal("an update grew the body past the limit")
	}
}

func TestNotebookRevisionsKeepTheNewestFifty(t *testing.T) {
	store, ctx := notebookStore(t)
	doc, err := store.CreateNotebook(ctx, "s1", "plan", "v1\n", "host")
	if err != nil {
		t.Fatal(err)
	}
	for i := range MaxNotebookRevisions + 10 {
		if _, err := store.UpdateNotebook(ctx, "s1", "plan", "host", "append", -1,
			func(current string) (string, error) { return current + fmt.Sprintf("line %d\n", i), nil }); err != nil {
			t.Fatal(err)
		}
	}
	revisions, err := store.NotebookRevisions(ctx, "s1", "plan")
	if err != nil {
		t.Fatal(err)
	}
	if len(revisions) != MaxNotebookRevisions {
		t.Fatalf("kept %d revisions, want %d", len(revisions), MaxNotebookRevisions)
	}
	if newest, oldest := revisions[0].Version, revisions[len(revisions)-1].Version; newest != doc.Version+MaxNotebookRevisions+10 || oldest != newest-MaxNotebookRevisions+1 {
		t.Fatalf("kept versions %d..%d", oldest, newest)
	}
}

func TestNotebookConcurrentWritersHaveOneWinner(t *testing.T) {
	store, ctx := notebookStore(t)
	if _, err := store.CreateNotebook(ctx, "s1", "plan", "start\n", "host"); err != nil {
		t.Fatal(err)
	}
	const writers = 8
	var wg sync.WaitGroup
	results := make([]error, writers)
	for i := range writers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, results[i] = store.UpdateNotebook(ctx, "s1", "plan", fmt.Sprintf("agent:run%d", i), "replace", 1,
				func(string) (string, error) { return fmt.Sprintf("writer %d\n", i), nil })
		}(i)
	}
	wg.Wait()
	won, lost := 0, 0
	for _, err := range results {
		if err == nil {
			won++
			continue
		}
		var conflict *NotebookConflict
		if !errors.As(err, &conflict) || conflict.CurrentVersion != 2 {
			t.Fatalf("loser got %v, want a conflict at version 2", err)
		}
		lost++
	}
	if won != 1 || lost != writers-1 {
		t.Fatalf("winners=%d losers=%d", won, lost)
	}
	doc, err := store.GetNotebook(ctx, "s1", "plan")
	if err != nil {
		t.Fatal(err)
	}
	if doc.Version != 2 {
		t.Fatalf("version = %d, want 2", doc.Version)
	}
	revisions, err := store.NotebookRevisions(ctx, "s1", "plan")
	if err != nil {
		t.Fatal(err)
	}
	if len(revisions) != 2 {
		t.Fatalf("revisions = %d, want 2 (create and the one winning write)", len(revisions))
	}
}

func TestNotebooksArePurgedWithTheirSession(t *testing.T) {
	store, ctx := notebookStore(t)
	doc, err := store.CreateNotebook(ctx, "s1", "plan", "# Plan\n\n## Handoff\nwork\n", "host")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpdateNotebook(ctx, "s1", "plan", "host", "append", doc.Version,
		func(current string) (string, error) { return current + "more\n", nil }); err != nil {
		t.Fatal(err)
	}
	deletion, _, err := store.BeginPrivacyDeletion(ctx, []string{"s1"})
	if err != nil {
		t.Fatal(err)
	}
	for {
		done, err := store.PurgeStep(ctx, deletion)
		if err != nil {
			t.Fatal(err)
		}
		if done {
			break
		}
	}
	for _, table := range []string{"notebooks", "notebook_revisions"} {
		var n int
		if err := store.db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatalf("%s holds %d rows after the session was deleted", table, n)
		}
	}
}

func TestNotebookBodyIsContentNotJournal(t *testing.T) {
	store, ctx := notebookStore(t)
	doc, err := store.CreateNotebook(ctx, "s1", "plan", "SECRET-BODY", "host")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Journal(ctx, "notebook.updated", map[string]any{
		"sessionId": "s1", "id": doc.ID, "version": doc.Version, "bytes": doc.Bytes,
	}); err != nil {
		t.Fatal(err)
	}
	var payload string
	if err := store.db.QueryRow(`SELECT payload_json FROM journal WHERE event = 'notebook.updated'`).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(payload, "SECRET-BODY") {
		t.Fatalf("journal row carries the body: %s", payload)
	}
	// The notebook id is an identifier, like a session or call id: the whitelist keeps it, and it is
	// not content.
	if !strings.Contains(payload, doc.ID) {
		t.Fatalf("journal row lost the notebook id: %s", payload)
	}
	if !strings.Contains(payload, `"bytes"`) {
		t.Fatalf("journal row lost the byte count: %s", payload)
	}
}

// TestNotebookStorageBytes measures what the notebook tables cost at their limits: 32 notebooks, each
// with 50 kept revisions, of 8 KiB bodies (ADR-0020 §Limits). It reports the database size rather than
// asserting one, because the figure depends on SQLite's page layout.
func TestNotebookStorageBytes(t *testing.T) {
	if testing.Short() {
		t.Skip("measurement")
	}
	store, ctx := notebookStore(t)
	body := strings.Repeat("x", 8<<10)
	for i := range MaxNotebooksPerSession {
		title := fmt.Sprintf("n%d", i)
		if _, err := store.CreateNotebook(ctx, "s1", title, body, "host"); err != nil {
			t.Fatal(err)
		}
		for range MaxNotebookRevisions - 1 {
			if _, err := store.UpdateNotebook(ctx, "s1", title, "host", "replace", -1,
				func(string) (string, error) { return body, nil }); err != nil {
				t.Fatal(err)
			}
		}
	}
	var notebooks, revisions int64
	if err := store.db.QueryRow(`SELECT count(*) FROM notebooks`).Scan(&notebooks); err != nil {
		t.Fatal(err)
	}
	if err := store.db.QueryRow(`SELECT count(*) FROM notebook_revisions`).Scan(&revisions); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	var pages, pageSize int64
	if err := store.db.QueryRow(`PRAGMA page_count`).Scan(&pages); err != nil {
		t.Fatal(err)
	}
	if err := store.db.QueryRow(`PRAGMA page_size`).Scan(&pageSize); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d notebooks x %d revisions x %d byte bodies: %d bytes of bodies, database %d bytes (%d pages x %d)",
		notebooks, revisions/MaxNotebooksPerSession, len(body), revisions*int64(len(body)), info.Size(), pages, pageSize)
}

// RT-state-15: NotebookRevisions and NotebookRevision must report exact UTF-8 byte lengths
// (matching len(body) / notebooks.bytes), including multi-byte UTF-8 and embedded NUL bytes.
func TestNotebookRevisionBytesCountUTF8AndEmbeddedNUL(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Create(ctx, Session{ID: "s1", Goal: "utf8 bytes", Status: "running"}); err != nil {
		store.Close()
		t.Fatal(err)
	}

	v1Body := "# 计划\n\n## 检查\n中文 + café + 🎉\n"
	doc1, err := store.CreateNotebook(ctx, "s1", "utf8", v1Body, "host")
	if err != nil {
		store.Close()
		t.Fatal(err)
	}
	if doc1.Bytes != len(v1Body) {
		store.Close()
		t.Fatalf("v1 doc.Bytes = %d, want %d", doc1.Bytes, len(v1Body))
	}

	v2Body := "alpha\x00中文🎉\n"
	doc2, err := store.UpdateNotebook(ctx, "s1", doc1.ID, "host", "replace", doc1.Version,
		func(string) (string, error) { return v2Body, nil })
	if err != nil {
		store.Close()
		t.Fatal(err)
	}
	if doc2.Bytes != len(v2Body) {
		store.Close()
		t.Fatalf("v2 doc.Bytes = %d, want %d", doc2.Bytes, len(v2Body))
	}

	check := func(label string, s *Store) {
		t.Helper()
		list, err := s.ListNotebooks(ctx, "s1")
		if err != nil || len(list) != 1 || list[0].Bytes != len(v2Body) {
			t.Fatalf("%s list = %+v, %v; want Bytes=%d", label, list, err, len(v2Body))
		}
		revs, err := s.NotebookRevisions(ctx, "s1", doc1.ID)
		if err != nil || len(revs) != 2 {
			t.Fatalf("%s revisions = %+v, %v", label, revs, err)
		}
		if revs[0].Version != 2 || revs[0].Bytes != len(v2Body) {
			t.Fatalf("%s rev2 list Bytes = %d, want %d (UTF-8 bytes incl. post-NUL)", label, revs[0].Bytes, len(v2Body))
		}
		if revs[1].Version != 1 || revs[1].Bytes != len(v1Body) {
			t.Fatalf("%s rev1 list Bytes = %d, want %d (UTF-8 bytes)", label, revs[1].Bytes, len(v1Body))
		}
		rev1, err := s.NotebookRevision(ctx, "s1", doc1.ID, 1)
		if err != nil || rev1.Bytes != len(v1Body) || rev1.Body != v1Body {
			t.Fatalf("%s rev1 = %+v, %v; want Bytes=%d", label, rev1, err, len(v1Body))
		}
		rev2, err := s.NotebookRevision(ctx, "s1", doc1.ID, 2)
		if err != nil || rev2.Bytes != len(v2Body) || rev2.Body != v2Body {
			t.Fatalf("%s rev2 = %+v, %v; want Bytes=%d", label, rev2, err, len(v2Body))
		}
	}

	check("open", store)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	check("reopened", reopened)
}

// RT-state-16: checkNotebookBody enforces raw input UTF-8 and byte bounds before normalizing CRLF/CR
// to LF, computes derived bytes on the stored normalized body, and never rewrites legacy bodies.
func TestNotebookBodyNormalizesCRLFWithinInputBoundsWithoutRewritingLegacy(t *testing.T) {
	store, ctx := notebookStore(t)

	rawV1 := "# 计划\r\n\r\n## Handoff\r\nline1\r\nline2\r"
	wantV1 := "# 计划\n\n## Handoff\nline1\nline2\n"
	doc, err := store.CreateNotebook(ctx, "s1", "crlf", rawV1, "host")
	if err != nil {
		t.Fatal(err)
	}
	if doc.Body != wantV1 || doc.Bytes != len(wantV1) {
		t.Fatalf("created = %q (%d bytes), want %q (%d bytes)", doc.Body, doc.Bytes, wantV1, len(wantV1))
	}
	if got, err := store.GetNotebook(ctx, "s1", doc.ID); err != nil || got.Body != wantV1 || got.Bytes != len(wantV1) {
		t.Fatalf("get v1 = %+v, %v", got, err)
	}
	if revs, err := store.NotebookRevisions(ctx, "s1", doc.ID); err != nil || len(revs) != 1 || revs[0].Bytes != len(wantV1) {
		t.Fatalf("revisions v1 = %+v, %v", revs, err)
	}
	if rev1, err := store.NotebookRevision(ctx, "s1", doc.ID, 1); err != nil || rev1.Body != wantV1 || rev1.Bytes != len(wantV1) {
		t.Fatalf("revision 1 = %+v, %v", rev1, err)
	}

	rawV2 := "# 计划\r\n\r\n## Next\r\n中文🎉\r\n"
	wantV2 := "# 计划\n\n## Next\n中文🎉\n"
	updated, err := store.UpdateNotebook(ctx, "s1", doc.ID, "host", "replace", doc.Version,
		func(string) (string, error) { return rawV2, nil })
	if err != nil {
		t.Fatal(err)
	}
	if updated.Body != wantV2 || updated.Bytes != len(wantV2) {
		t.Fatalf("updated = %q (%d bytes), want %q (%d bytes)", updated.Body, updated.Bytes, wantV2, len(wantV2))
	}

	// Input-side resource bound is checked BEFORE CRLF->LF shrinking.
	oversizedCRLF := strings.Repeat("\r\n", MaxNotebookBytes/2+1)
	if len(oversizedCRLF) <= MaxNotebookBytes {
		t.Fatalf("test fixture bug: len=%d", len(oversizedCRLF))
	}
	if _, err := store.CreateNotebook(ctx, "s1", "oversized-crlf", oversizedCRLF, "host"); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Fatalf("oversized CRLF create = %v, want size limit error", err)
	}
	if _, err := store.UpdateNotebook(ctx, "s1", doc.ID, "host", "replace", updated.Version,
		func(string) (string, error) { return oversizedCRLF, nil }); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Fatalf("oversized CRLF update = %v, want size limit error", err)
	}

	// An exact-limit CRLF input is accepted and stored with its normalized LF byte count.
	exactCRLF := strings.Repeat("\r\n", MaxNotebookBytes/2)
	exactDoc, err := store.CreateNotebook(ctx, "s1", "exact-crlf", exactCRLF, "host")
	if err != nil {
		t.Fatalf("exact-limit CRLF create failed: %v", err)
	}
	wantExactBytes := MaxNotebookBytes / 2
	if exactDoc.Bytes != wantExactBytes || len(exactDoc.Body) != wantExactBytes || strings.Contains(exactDoc.Body, "\r") {
		t.Fatalf("exact-limit CRLF stored bytes=%d len=%d hasCR=%v, want %d LF bytes",
			exactDoc.Bytes, len(exactDoc.Body), strings.Contains(exactDoc.Body, "\r"), wantExactBytes)
	}
	if revs, err := store.NotebookRevisions(ctx, "s1", exactDoc.ID); err != nil || len(revs) != 1 || revs[0].Bytes != wantExactBytes {
		t.Fatalf("exact-limit CRLF revisions = %+v, %v", revs, err)
	}

	// Legacy persisted CRLF + UTF-8 rows must NOT be rewritten on read or when a newer version is written.
	legacyBody := "# Legacy\r\n\r\n## Notes\r\n中文 legacy\r\n"
	legacyID := "0123456789abcdef0123456789abcdef"
	stamp := "2026-11-01T00:00:00Z"
	if _, err := store.db.ExecContext(ctx, `
INSERT INTO notebooks(id, session_id, title, body, bytes, headings_json, version, created_at, updated_at, updated_by)
VALUES(?, 's1', 'legacy-crlf', ?, ?, '["Notes"]', 1, ?, ?, 'host')`,
		legacyID, legacyBody, len(legacyBody), stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `
INSERT INTO notebook_revisions(notebook_id, version, body, op, updated_by, created_at)
VALUES(?, 1, ?, 'create', 'host', ?)`, legacyID, legacyBody, stamp); err != nil {
		t.Fatal(err)
	}

	gotLegacy, err := store.GetNotebook(ctx, "s1", legacyID)
	if err != nil || gotLegacy.Body != legacyBody || gotLegacy.Bytes != len(legacyBody) {
		t.Fatalf("legacy GetNotebook = %+v, %v; want untouched CRLF body", gotLegacy, err)
	}
	legacyRevs, err := store.NotebookRevisions(ctx, "s1", legacyID)
	if err != nil || len(legacyRevs) != 1 || legacyRevs[0].Bytes != len(legacyBody) {
		t.Fatalf("legacy NotebookRevisions = %+v, %v; want UTF-8 Bytes=%d", legacyRevs, err, len(legacyBody))
	}
	legacyRev1, err := store.NotebookRevision(ctx, "s1", legacyID, 1)
	if err != nil || legacyRev1.Body != legacyBody || legacyRev1.Bytes != len(legacyBody) {
		t.Fatalf("legacy NotebookRevision(1) = %+v, %v; want untouched CRLF body and UTF-8 Bytes=%d", legacyRev1, err, len(legacyBody))
	}
	var rawRowBody string
	if err := store.db.QueryRowContext(ctx, `SELECT body FROM notebooks WHERE id = ?`, legacyID).Scan(&rawRowBody); err != nil || rawRowBody != legacyBody {
		t.Fatalf("legacy notebooks row changed on read: %q %v", rawRowBody, err)
	}

	// Updating a legacy notebook normalizes only the new version; revision 1 remains untouched.
	legacyV2, err := store.UpdateNotebook(ctx, "s1", legacyID, "host", "replace", 1,
		func(current string) (string, error) { return current + "added\r\n", nil })
	if err != nil {
		t.Fatal(err)
	}
	wantLegacyV2 := "# Legacy\n\n## Notes\n中文 legacy\nadded\n"
	if legacyV2.Body != wantLegacyV2 || legacyV2.Bytes != len(wantLegacyV2) {
		t.Fatalf("legacy v2 = %q (%d), want %q (%d)", legacyV2.Body, legacyV2.Bytes, wantLegacyV2, len(wantLegacyV2))
	}
	if rev1After, err := store.NotebookRevision(ctx, "s1", legacyID, 1); err != nil || rev1After.Body != legacyBody || rev1After.Bytes != len(legacyBody) {
		t.Fatalf("legacy revision 1 was mutated after v2 write: %+v, %v", rev1After, err)
	}
}

// RT-state-20: Host CreateNotebook must check sessionFence inside the write transaction, refusing
// withdrawn sessions with ErrNotebookWithdrawn (writing nothing and leaking no title/count oracle),
// while agent writes to its own session remain allowed and concurrent revoke/create linearizes.
func TestHostCreateNotebookOfAWithdrawnSessionIsRefusedInTx(t *testing.T) {
	store, ctx := notebookStore(t)
	existing, err := store.CreateNotebook(ctx, "s1", "existing-title", "# Kept\n", "agent:run1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.RevokeSession(ctx, "s1", "user_revoked"); err != nil {
		t.Fatal(err)
	}

	// Host create on a revoked session fails closed with ErrNotebookWithdrawn — including when
	// probing a duplicate title (must not leak duplicate-title oracle).
	for _, title := range []string{"post-revoke", "existing-title"} {
		if _, err := store.CreateNotebook(ctx, "s1", title, "# Host\n", "host"); !errors.Is(err, ErrNotebookWithdrawn) {
			t.Fatalf("host CreateNotebook(%q) on revoked session = %v, want ErrNotebookWithdrawn", title, err)
		}
	}
	list, err := store.ListNotebooks(ctx, "s1")
	if err != nil || len(list) != 1 || list[0].ID != existing.ID {
		t.Fatalf("notebooks after refused host creates = %+v, %v", list, err)
	}
	var revCount int
	if err := store.db.QueryRowContext(ctx, `SELECT count(*) FROM notebook_revisions`).Scan(&revCount); err != nil || revCount != 1 {
		t.Fatalf("notebook_revisions count = %d, %v; want 1", revCount, err)
	}

	// Agent's own create is not a host write and remains allowed.
	agentDoc, err := store.CreateNotebook(ctx, "s1", "agent-post-revoke", "# Agent\n", "agent:run2")
	if err != nil || agentDoc.Version != 1 {
		t.Fatalf("agent CreateNotebook on fenced session = %+v, %v", agentDoc, err)
	}

	// Privacy deletion fences immediately and keeps host CreateNotebook refused before and after purge.
	if err := store.Create(ctx, Session{ID: "s2", Goal: "privacy delete", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	deletion, _, err := store.BeginPrivacyDeletion(ctx, []string{"s2"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateNotebook(ctx, "s2", "mid-purge", "# X\n", "host"); !errors.Is(err, ErrNotebookWithdrawn) {
		t.Fatalf("host CreateNotebook mid-purge = %v, want ErrNotebookWithdrawn", err)
	}
	for {
		done, err := store.PurgeStep(ctx, deletion)
		if err != nil {
			t.Fatal(err)
		}
		if done {
			break
		}
	}
	if _, err := store.CreateNotebook(ctx, "s2", "post-purge", "# X\n", "host"); !errors.Is(err, ErrNotebookWithdrawn) {
		t.Fatalf("host CreateNotebook post-purge = %v, want ErrNotebookWithdrawn", err)
	}

	// Concurrent RevokeSession vs host CreateNotebook linearizes inside writeTx.
	for iter := range 12 {
		sid := fmt.Sprintf("race-%d", iter)
		if err := store.Create(ctx, Session{ID: sid, Goal: "race", Status: "running"}); err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		const creators = 4
		errs := make([]error, creators)
		var wg sync.WaitGroup
		wg.Add(creators + 1)
		go func() {
			defer wg.Done()
			<-start
			if _, err := store.RevokeSession(ctx, sid, "user_revoked"); err != nil {
				t.Errorf("iter %d revoke: %v", iter, err)
			}
		}()
		for i := range creators {
			go func(i int) {
				defer wg.Done()
				<-start
				_, errs[i] = store.CreateNotebook(ctx, sid, fmt.Sprintf("nb-%d", i), "body\n", "host")
			}(i)
		}
		close(start)
		wg.Wait()

		succeeded := 0
		for i, err := range errs {
			switch {
			case err == nil:
				succeeded++
			case errors.Is(err, ErrNotebookWithdrawn):
			default:
				t.Fatalf("iter %d creator %d got unexpected error: %v", iter, i, err)
			}
		}
		// Every succeeding create committed before revoke; failed creates left zero rows.
		got, err := store.ListNotebooks(ctx, sid)
		if err != nil || len(got) != succeeded {
			t.Fatalf("iter %d stored %d notebooks, want %d (err=%v)", iter, len(got), succeeded, err)
		}
		// After revocation committed, host CreateNotebook is always refused.
		if _, err := store.CreateNotebook(ctx, sid, "after-race", "body\n", "host"); !errors.Is(err, ErrNotebookWithdrawn) {
			t.Fatalf("iter %d post-revoke host CreateNotebook = %v, want ErrNotebookWithdrawn", iter, err)
		}
	}
}

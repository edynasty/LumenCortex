package host_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
)

// wp8R3Peer opens the engine's store for fixture setup (fencing, metadata, messages).
func wp8R3Peer(t *testing.T, h *harness) *session.Store {
	t.Helper()
	peer, err := session.Open(h.engine.StateInfo().Path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { peer.Close() })
	return peer
}

// TestWP8R304CheckFingerprintProjection proves a worktree session's WP8 checks detail
// carries no physical path in any fingerprint, acceptance by the projected opaque digest
// and the legacy raw fingerprint both commit, and a mismatched digest is refused.
func TestWP8R304CheckFingerprintProjection(t *testing.T) {
	h := newHarness(t, answer("unused"), harnessOptions{trusted: true, git: true,
		checks: `{"gate": {"kind": "test", "command": "exit 1"}}`, grants: hostapi.SupportedCapabilities()})
	ctx := context.Background()
	s := h.session("wp8 r3 fingerprint")
	identity, err := h.engine.AttachWorktree(ctx, s.SessionID, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	setView, err := h.client.CheckApproval(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.client.ApproveCurrentChecks(ctx, hostapi.ApproveCurrentChecksRequest{Scope: h.client.Workspace(),
		SetDigest: setView.SetDigest, ExpectedEpoch: setView.ApprovalRevision, ExpectedState: ""}); err != nil {
		t.Fatal(err)
	}
	detail, err := h.client.WP8ChecksSessionDetail(ctx, hostapi.WP8ChecksSessionDetailRequest{Scope: h.client.Session(s.SessionID)})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(detail)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{h.workspace, identity.Path} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("physical path %q leaked in checks detail: %s", secret, raw)
		}
	}
	if len(detail.Checks) != 1 || detail.Checks[0].Acceptance == nil {
		t.Fatalf("approved check without acceptance target: %+v", detail)
	}
	projected := detail.Checks[0].Acceptance.Fingerprint
	if !strings.HasPrefix(projected, "sha256:") || strings.ContainsAny(projected, "/\\") {
		t.Fatalf("acceptance fingerprint is not an opaque projection: %q", projected)
	}
	for _, check := range detail.Checks {
		for _, result := range []*hostapi.WP8CheckResult{check.Deciding, check.Newest} {
			if result != nil && strings.ContainsAny(result.Fingerprint, "/\\") {
				t.Fatalf("result fingerprint leaked a path: %q", result.Fingerprint)
			}
		}
	}
	target := detail.Checks[0].Acceptance
	if _, err := h.client.AcceptCheckResult(ctx, hostapi.AcceptCheckResultRequest{Scope: h.client.Session(s.SessionID),
		CheckID: detail.Checks[0].ID, ExpectedSpecDigest: target.SpecDigest, ExpectedApprovalEpoch: target.ApprovalEpoch,
		ExpectedFingerprint: "sha256:0000000000000000000000000000000000000000000000000000000000000000"}); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("mismatched digest = %v, want PRECONDITION_FAILED", err)
	}
	if _, err := h.client.AcceptCheckResult(ctx, hostapi.AcceptCheckResultRequest{Scope: h.client.Session(s.SessionID),
		CheckID: detail.Checks[0].ID, ExpectedSpecDigest: target.SpecDigest, ExpectedApprovalEpoch: target.ApprovalEpoch,
		ExpectedFingerprint: "  " + projected + "  "}); err == nil {
		t.Fatal("padded opaque projection accepted")
	}
	accepted, err := h.client.AcceptCheckResult(ctx, hostapi.AcceptCheckResultRequest{Scope: h.client.Session(s.SessionID),
		CheckID: detail.Checks[0].ID, ExpectedSpecDigest: target.SpecDigest, ExpectedApprovalEpoch: target.ApprovalEpoch,
		ExpectedFingerprint: projected, DecisionRef: "wp8-r304"})
	if err != nil {
		t.Fatalf("acceptance by projected fingerprint: %v", err)
	}
	if strings.ContainsAny(accepted.Fingerprint, "/\\") {
		t.Fatalf("acceptance view echoed a path-bearing fingerprint: %q", accepted.Fingerprint)
	}

	// The legacy exact raw fingerprint stays acceptable: an older client holding it must not
	// break. The raw value comes from the internal engine view; every wire view is projected.
	internal, err := h.engine.SessionChecks(ctx, s.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(internal.Checks) != 1 || internal.Checks[0].Acceptance == nil {
		t.Fatalf("internal view without acceptance: %+v", internal)
	}
	rawFingerprint := internal.Checks[0].Acceptance.Fingerprint
	if !strings.Contains(rawFingerprint, identity.Path) {
		t.Fatalf("raw fingerprint does not embed the worktree path (fixture assumption): %q", rawFingerprint)
	}
	sum := sha256.Sum256([]byte("lc.check.fingerprint.v1\x00" + rawFingerprint))
	want := "sha256:" + hex.EncodeToString(sum[:])
	if projected != want {
		t.Fatalf("projection mismatch: got %q want %q (raw %q)", projected, want, rawFingerprint)
	}
	acceptedRaw, err := h.client.AcceptCheckResult(ctx, hostapi.AcceptCheckResultRequest{Scope: h.client.Session(s.SessionID),
		CheckID: detail.Checks[0].ID, ExpectedSpecDigest: target.SpecDigest, ExpectedApprovalEpoch: target.ApprovalEpoch,
		ExpectedFingerprint: rawFingerprint, DecisionRef: "wp8-r304-raw"})
	if err != nil {
		t.Fatalf("acceptance by legacy raw fingerprint: %v", err)
	}
	if strings.ContainsAny(acceptedRaw.Fingerprint, "/\\") {
		t.Fatalf("raw acceptance view echoed a path-bearing fingerprint: %q", acceptedRaw.Fingerprint)
	}
	// Both wire views after acceptance: no path anywhere, and the deciding/newest results
	// share the deterministic opaque fingerprint.
	legacy, err := h.client.ChecksSessionView(ctx, s.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	detail2, err := h.client.WP8ChecksSessionDetail(ctx, hostapi.WP8ChecksSessionDetailRequest{Scope: h.client.Session(s.SessionID)})
	if err != nil {
		t.Fatal(err)
	}
	if len(legacy.Checks) != 1 || len(detail2.Checks) != 1 {
		t.Fatalf("post-acceptance views drifted: %+v / %+v", legacy, detail2)
	}
	lc, wc := legacy.Checks[0], detail2.Checks[0]
	for _, fp := range []string{lc.Acceptance.Fingerprint, wc.Acceptance.Fingerprint} {
		if strings.ContainsAny(fp, "/\\") {
			t.Fatalf("wire acceptance fingerprint bears a path: %q", fp)
		}
	}
	if wc.Deciding == nil || wc.Newest == nil {
		t.Fatalf("post-acceptance deciding/newest missing: %+v", wc)
	}
	if wc.Deciding.Fingerprint != projected || wc.Newest.Fingerprint != projected || accepted.Fingerprint != projected || acceptedRaw.Fingerprint != projected {
		t.Fatalf("fingerprints differ from the single opaque projection %q: deciding=%q newest=%q accepted=%q acceptedRaw=%q",
			projected, wc.Deciding.Fingerprint, wc.Newest.Fingerprint, accepted.Fingerprint, acceptedRaw.Fingerprint)
	}
	if strings.ContainsAny(wc.Deciding.Fingerprint, "/\\") {
		t.Fatalf("result fingerprint bears a path: %q", wc.Deciding.Fingerprint)
	}
	if lc.Deciding == nil || strings.ContainsAny(lc.Deciding.Fingerprint, "/\\") {
		t.Fatalf("legacy deciding missing or path-bearing: %+v", lc.Deciding)
	}
}

// TestWP8R306HiddenSessionByteIdentical proves fenced and missing sessions are
// indistinguishable across events.history.search, hub.messages and checks.sessionDetail.
func TestWP8R306HiddenSessionByteIdentical(t *testing.T) {
	h := wp8R3Harness(t, true)
	ctx := context.Background()
	fenced := h.session("wp8 r3 fenced")
	peer := wp8R3Peer(t, h)
	if _, err := peer.RevokeSession(ctx, fenced.SessionID, "wp8-r306"); err != nil {
		t.Fatal(err)
	}
	missing := h.client.Session("wp8-r3-never-existed")
	fencedScope := h.client.Session(fenced.SessionID)
	type query struct {
		name string
		call func(scope hostapi.Scope) error
	}
	queries := []query{
		{"checks.sessionDetail", func(scope hostapi.Scope) error {
			_, err := h.client.WP8ChecksSessionDetail(ctx, hostapi.WP8ChecksSessionDetailRequest{Scope: scope})
			return err
		}},
		{"hub.messages", func(scope hostapi.Scope) error {
			_, err := h.client.WP8HubMessages(ctx, hostapi.WP8HubMessagesRequest{Scope: scope, After: "!!malformed"})
			return err
		}},
		{"events.history.search", func(scope hostapi.Scope) error {
			_, err := h.client.WP8EventsHistorySearch(ctx, hostapi.WP8EventsHistorySearchRequest{Scope: scope, Search: "needle", After: "!!malformed"})
			return err
		}},
	}
	for _, q := range queries {
		fencedErr := q.call(fencedScope)
		missingErr := q.call(missing)
		if fencedErr == nil || missingErr == nil {
			t.Fatalf("%s: fenced=%v missing=%v, both must fail", q.name, fencedErr, missingErr)
		}
		if hostapi.CodeOf(fencedErr) != hostapi.CodeNotFound || hostapi.CodeOf(missingErr) != hostapi.CodeNotFound {
			t.Fatalf("%s: fenced=%v missing=%v, want NOT_FOUND", q.name, fencedErr, missingErr)
		}
		if fencedErr.Error() != missingErr.Error() {
			t.Fatalf("%s: fenced/missing errors differ: %q vs %q", q.name, fencedErr, missingErr)
		}
	}
}

// TestWP8R307HubMessagesPageCap proves hub.messages paginates at the 512 KiB projection
// cap with continuation and no loss, and an oversized atomic tree detail fails closed.
func TestWP8R307HubMessagesPageCap(t *testing.T) {
	h := wp8R3Harness(t, true)
	ctx := context.Background()
	root := h.session("wp8 r3 hub root")
	peer := wp8R3Peer(t, h)
	workerID := "wp8-r307-worker"
	if err := peer.Create(ctx, session.Session{ID: workerID, Goal: "wp8-r307", Status: "created"}); err != nil {
		t.Fatal(err)
	}
	if err := peer.AddRelation(ctx, session.Relation{ParentSessionID: root.SessionID, ChildSessionID: workerID, Kind: "execution"}); err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat("m", 8000)
	for i := 0; i < 100; i++ {
		if _, err := peer.SendWorkerMessage(ctx, session.WorkerMessage{RootID: root.SessionID, SenderID: workerID, RecipientID: root.SessionID,
			ID: fmt.Sprintf("msg-%03d", i), Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[int64]bool{}
	after := ""
	pages := 0
	for {
		page, err := h.client.WP8HubMessages(ctx, hostapi.WP8HubMessagesRequest{Scope: h.client.Session(root.SessionID), After: after, Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(page)
		if err != nil {
			t.Fatal(err)
		}
		if len(raw) > hostapi.MaxProjectionPageBytes {
			t.Fatalf("page %d exceeds 512 KiB projection cap: %d bytes", pages, len(raw))
		}
		if len(page.Messages) == 0 && page.HasMore {
			t.Fatal("zero-progress page")
		}
		for _, m := range page.Messages {
			if seen[m.Seq] {
				t.Fatalf("duplicate seq %d across pages", m.Seq)
			}
			seen[m.Seq] = true
		}
		pages++
		if !page.HasMore {
			break
		}
		if page.Next == "" || page.Next == after {
			t.Fatalf("cursor did not advance: %q", page.Next)
		}
		after = page.Next
		if pages > 30 {
			t.Fatal("pagination did not terminate")
		}
	}
	if len(seen) != 100 {
		t.Fatalf("lost messages across pages: got %d of 100 in %d pages", len(seen), pages)
	}
	if pages < 2 {
		t.Fatalf("800 KiB of messages fit one page; cap not enforced: %d pages", pages)
	}
}

// TestWP8R307TreeDetailOversizedFailsClosed proves an atomic projection above the 512 KiB
// cap is refused rather than silently served at the 4 MiB message cap.
func TestWP8R307TreeDetailOversizedFailsClosed(t *testing.T) {
	h := wp8R3Harness(t, true)
	ctx := context.Background()
	root := h.session("wp8 r3 tree root")
	peer := wp8R3Peer(t, h)
	goal := strings.Repeat("g", 6<<10)
	for i := 0; i < 100; i++ {
		id := fmt.Sprintf("wp8-r307-child-%03d", i)
		if err := peer.Create(ctx, session.Session{ID: id, Goal: goal, Status: "created"}); err != nil {
			t.Fatal(err)
		}
		if err := peer.AddRelation(ctx, session.Relation{ParentSessionID: root.SessionID, ChildSessionID: id, Kind: "execution"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.client.WP8SubagentsTreeDetail(ctx, hostapi.WP8SubagentsTreeDetailRequest{Scope: h.client.Session(root.SessionID)}); hostapi.CodeOf(err) != hostapi.CodePayloadTooLarge {
		t.Fatalf("oversized tree detail = %v, want PAYLOAD_TOO_LARGE", err)
	}
}

// TestWP8R311WorktreesInspectionAndPlan proves incomplete inspections withhold both
// digests and a plan against a local session is a typed non-INTERNAL refusal.
func TestWP8R311WorktreesInspectionAndPlan(t *testing.T) {
	h := wp8R3Harness(t, true)
	ctx := context.Background()
	owner := h.session("wp8 r3 wt owner")
	if _, err := h.engine.AttachWorktree(ctx, owner.SessionID, "HEAD"); err != nil {
		t.Fatal(err)
	}
	inspection, err := h.client.WP8WorktreesInspect(ctx, hostapi.WP8WorktreesInspectRequest{Scope: h.client.Session(owner.SessionID), Kind: "inspection"})
	if err != nil {
		t.Fatal(err)
	}
	if inspection.Inspection == nil {
		t.Fatalf("no inspection: %+v", inspection)
	}
	if inspection.Incomplete && (inspection.Inspection.StatusDigest != "" || inspection.Inspection.TreeWitness != "") {
		t.Fatalf("incomplete inspection published digests: %+v", inspection.Inspection)
	}
	if !inspection.Incomplete && inspection.Inspection.StatusDigest == "" {
		t.Fatalf("complete inspection lost its digest: %+v", inspection.Inspection)
	}

	// A borrower binding is always incomplete; its digests must never publish.
	runtime8, err := h.engine.SessionRuntime(ctx, owner.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	peer := wp8R3Peer(t, h)
	borrower := h.session("wp8 r3 wt borrower")
	bindRaw, err := json.Marshal(runtime8)
	if err != nil {
		t.Fatal(err)
	}
	if err := peer.SetCoreMetadataKey(ctx, borrower.SessionID, session.MetadataKeyRuntime, bindRaw); err != nil {
		t.Fatal(err)
	}
	borrowed, err := h.client.WP8WorktreesInspect(ctx, hostapi.WP8WorktreesInspectRequest{Scope: h.client.Session(borrower.SessionID), Kind: "inspection"})
	if err != nil {
		t.Fatal(err)
	}
	if !borrowed.Incomplete {
		t.Fatalf("borrower inspection complete: %+v", borrowed)
	}
	if borrowed.Inspection != nil && (borrowed.Inspection.StatusDigest != "" || borrowed.Inspection.TreeWitness != "") {
		t.Fatalf("borrower incomplete inspection published digests: %+v", borrowed.Inspection)
	}

	// A handoff plan for a session without a worktree is a typed refusal, never INTERNAL.
	local := h.session("wp8 r3 wt local")
	if _, err := h.client.WP8WorktreesInspect(ctx, hostapi.WP8WorktreesInspectRequest{Scope: h.client.Session(local.SessionID), Kind: "plan"}); err == nil || hostapi.CodeOf(err) == hostapi.CodeInternal {
		t.Fatalf("local plan = %v, want typed non-INTERNAL refusal", err)
	}
}

// TestWP8R313HubFenceAndJobs proves a fenced worker's hub task withholds its state and
// an unavailable jobs projection marks the view incomplete.
func TestWP8R313HubFenceAndJobs(t *testing.T) {
	h := wp8R3Harness(t, true)
	ctx := context.Background()
	root := h.session("wp8 r3 hub fence root")
	peer := wp8R3Peer(t, h)
	workerID := "wp8-r313-worker"
	if err := peer.Create(ctx, session.Session{ID: workerID, Goal: "wp8-r313", Status: "created"}); err != nil {
		t.Fatal(err)
	}
	if err := peer.AddRelation(ctx, session.Relation{ParentSessionID: root.SessionID, ChildSessionID: workerID, Kind: "execution"}); err != nil {
		t.Fatal(err)
	}
	state := fmt.Sprintf(`{"workUnits":{"version":1,"order":["u1"],"items":{"u1":{"id":"u1","goal":"leased goal","status":"active","risk":"low","createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z"}}},"tasks":[{"id":"t1","objective":"obj","state":"running","workUnitId":"u1","sessionId":%q}],"resolution":{"state":"open"}}`, workerID)
	if _, err := peer.PutTaskState(ctx, root.SessionID, session.TaskStateWrite{Base: 0, Reason: "fixture", JSON: json.RawMessage(state)}); err != nil {
		t.Fatal(err)
	}
	view := func() hostapi.WP8HubViewResponse {
		t.Helper()
		v, err := h.client.WP8HubView(ctx, hostapi.WP8HubViewRequest{Scope: h.client.Session(root.SessionID)})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	before := view()
	if len(before.Tasks) != 1 {
		t.Fatalf("fixture task missing: %+v", before.Tasks)
	}
	if _, err := peer.RevokeSession(ctx, workerID, "wp8-r313"); err != nil {
		t.Fatal(err)
	}
	after := view()
	if len(after.Tasks) != 1 || !after.Tasks[0].Withheld {
		t.Fatalf("fenced worker task not withheld: %+v", after.Tasks)
	}
	if after.Tasks[0].State != "" || after.Tasks[0].WorkerID != "" || after.Tasks[0].Goal != "" {
		t.Fatalf("withheld task leaked state/worker/goal: %+v", after.Tasks[0])
	}
	if !after.Incomplete {
		t.Fatal("withheld worker did not mark the view incomplete")
	}
}

// TestWP8R314TaskContextVersion validates version>=1 empty JSON is unavailable state.
func TestWP8R314TaskContextVersion(t *testing.T) {
	h := wp8R3Harness(t, true)
	ctx := context.Background()
	s := h.session("wp8 r3 task ctx")
	peer := wp8R3Peer(t, h)
	if _, err := peer.PutTaskState(ctx, s.SessionID, session.TaskStateWrite{Base: 0, Reason: "fixture", JSON: json.RawMessage(`{"brief":"real"}`)}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite3", "file:"+filepath.Join(h.engine.StateInfo().Path, "lumencortex.db")+"?_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// The corruption fixture writes state the CHECK constraint rightly forbids in production.
	if _, err := conn.ExecContext(ctx, `PRAGMA ignore_check_constraints=ON`); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "   ", "  \t\n "} {
		if _, err := conn.ExecContext(ctx, `UPDATE task_states SET json=? WHERE session_id=?`, bad, s.SessionID); err != nil {
			t.Fatal(err)
		}
		view, err := h.client.WP8TaskContextView(ctx, hostapi.WP8TaskContextViewRequest{Scope: h.client.Session(s.SessionID)})
		if err != nil {
			t.Fatalf("json %q: %v", bad, err)
		}
		if !view.StateUnavailable {
			t.Fatalf("version>=1 empty json %q treated as valid empty state: %+v", bad, view)
		}
	}
}

// TestWP8R317SafeRelativeAndFencedBorrower proves case-folded protected components are
// rejected in delivery paths and a borrowed worktree whose owner is fenced withholds
// runtime metadata entirely.
func TestWP8R317SafeRelativeAndFencedBorrower(t *testing.T) {
	h := wp8R3Harness(t, true)
	ctx := context.Background()
	owner := h.session("wp8 r3 role owner")
	if _, err := h.engine.AttachWorktree(ctx, owner.SessionID, "HEAD"); err != nil {
		t.Fatal(err)
	}
	runtime8, err := h.engine.SessionRuntime(ctx, owner.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	peer := wp8R3Peer(t, h)
	borrower := h.session("wp8 r3 role borrower")
	bindRaw, err := json.Marshal(runtime8)
	if err != nil {
		t.Fatal(err)
	}
	if err := peer.SetCoreMetadataKey(ctx, borrower.SessionID, session.MetadataKeyRuntime, bindRaw); err != nil {
		t.Fatal(err)
	}
	viewer := h.session("wp8 r3 role viewer")
	if err := peer.AddRelation(ctx, session.Relation{ParentSessionID: viewer.SessionID, ChildSessionID: borrower.SessionID, Kind: "execution"}); err != nil {
		t.Fatal(err)
	}
	detail, err := h.client.WP8SubagentsTreeDetail(ctx, hostapi.WP8SubagentsTreeDetailRequest{Scope: h.client.Session(viewer.SessionID)})
	if err != nil {
		t.Fatal(err)
	}
	var node *hostapi.WP8ChildNode
	for i := range detail.Nodes {
		if detail.Nodes[i].SessionID == borrower.SessionID {
			node = &detail.Nodes[i]
		}
	}
	if node == nil || node.Runtime == nil {
		t.Fatalf("borrower node missing runtime: %+v", detail.Nodes)
	}
	if node.Runtime.Role != "borrower" {
		t.Fatalf("borrower role = %q: %+v", node.Runtime.Role, node.Runtime)
	}
	if _, err := peer.RevokeSession(ctx, owner.SessionID, "wp8-r317"); err != nil {
		t.Fatal(err)
	}
	// The viewer is unfenced: the tree still serves, but the borrowed runtime metadata of
	// a fenced owner must be entirely withheld and the view incomplete.
	fenced, err := h.client.WP8SubagentsTreeDetail(ctx, hostapi.WP8SubagentsTreeDetailRequest{Scope: h.client.Session(viewer.SessionID)})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(fenced)
	for _, secret := range []string{runtime8.Path, runtime8.Branch} {
		if secret != "" && strings.Contains(string(raw), secret) {
			t.Fatalf("fenced borrowed-owner metadata leaked: %s", raw)
		}
	}
	if !fenced.Incomplete {
		t.Fatalf("fenced owner view complete: %+v", fenced)
	}
	var fencedNode *hostapi.WP8ChildNode
	for i := range fenced.Nodes {
		if fenced.Nodes[i].SessionID == borrower.SessionID {
			fencedNode = &fenced.Nodes[i]
		}
	}
	if fencedNode == nil || fencedNode.Runtime != nil {
		t.Fatalf("borrower not redacted: %+v", fencedNode)
	}
}

// TestWP8R311ConflictsPaging proves conflict rows page by cursor with unique non-empty rows.
func TestWP8R311ConflictsPaging(t *testing.T) {
	h := wp8R3Harness(t, true)
	ctx := context.Background()
	owner := h.session("wp8 r311 conflict owner")
	wt, err := h.engine.AttachWorktree(ctx, owner.SessionID, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a-conflict.txt", "b-conflict.txt"} {
		if err := os.WriteFile(filepath.Join(wt.Path, name), []byte("wt\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(h.workspace, name), []byte("main\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]bool{}
	cursor := ""
	pages := 0
	for {
		out, err := h.client.WP8WorktreesInspect(ctx, hostapi.WP8WorktreesInspectRequest{Scope: h.client.Workspace(), Kind: "conflicts", Cursor: cursor, Limit: 1})
		if err != nil {
			t.Fatal(err)
		}
		if out.Conflicts == nil {
			t.Fatal("no conflicts page")
		}
		for _, row := range *out.Conflicts {
			if row.Path == "" {
				t.Fatal("empty conflict path")
			}
			if seen[row.Path] {
				t.Fatalf("duplicate conflict row across pages: %q", row.Path)
			}
			seen[row.Path] = true
		}
		pages++
		if !out.HasMore {
			break
		}
		if out.Next == "" || out.Next == cursor {
			t.Fatalf("cursor did not advance: %q", out.Next)
		}
		cursor = out.Next
		if pages > 10 {
			t.Fatal("paging did not terminate")
		}
	}
	if pages != 2 || !seen["a-conflict.txt"] || !seen["b-conflict.txt"] {
		t.Fatalf("expected exactly two pages with both conflict files, got pages=%d seen=%v", pages, seen)
	}
}

package session

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestAppendCognitiveHintAtomicAndIdempotent(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	createSession(t, s, "src_prec", "")
	sourceThread(t, s, "src_prec")
	createSession(t, s, "consumer", "")

	sess, _, err := s.BeginRun(ctx, "consumer", RunStart{RunID: "run_hint_01"})
	if err != nil {
		t.Fatalf("BeginRun: %v", err)
	}
	owner := RunOwner{SessionID: "consumer", RunID: sess.CurrentRunID, Epoch: sess.RunEpoch}
	epoch, err := s.FenceEpoch(ctx)
	if err != nil || epoch != 0 {
		t.Fatalf("FenceEpoch: epoch=%d err=%v, want 0", epoch, err)
	}

	hintMsg := protocol.Message{
		Role:    "user",
		Origin:  protocol.OriginCognitiveHint,
		Content: "Locator hint: inspect precedent session src_prec step 2.",
	}
	writeReq := CognitiveHintWrite{
		Owner:              owner,
		HintID:             "hint_atomic_01",
		ExpectedFenceEpoch: epoch,
		Message:            hintMsg,
		SourceSessionIDs:   []string{"src_prec"},
	}
	seq1, dup1, err := s.AppendCognitiveHint(ctx, writeReq)
	if err != nil || dup1 || seq1 < 0 {
		t.Fatalf("AppendCognitiveHint first: seq=%d dup=%v err=%v", seq1, dup1, err)
	}

	// Idempotent replay with the same HintID returns the existing seq with 0 duplicate rows.
	seq2, dup2, err := s.AppendCognitiveHint(ctx, writeReq)
	if err != nil || !dup2 || seq2 != seq1 {
		t.Fatalf("AppendCognitiveHint replay: seq=%d dup=%v err=%v, want seq=%d dup=true", seq2, dup2, err, seq1)
	}

	var msgCount int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM session_messages WHERE session_id = 'consumer' AND json_extract(json, '$.origin') = ?`, protocol.OriginCognitiveHint).Scan(&msgCount); err != nil || msgCount != 1 {
		t.Fatalf("expected 1 cognitive_hint message row, got count=%d err=%v", msgCount, err)
	}
	targetRef := fmt.Sprintf("message:consumer:%d", seq1)
	var edgeCount int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM derived_origins WHERE session_id = 'consumer' AND kind = 'message' AND target_ref = ? AND lineage_complete = 1`, targetRef).Scan(&edgeCount); err != nil || edgeCount != 2 {
		t.Fatalf("expected 2 atomic derived_origins edges (idempotency + session), got count=%d err=%v", edgeCount, err)
	}

	// Fail-closed validation checks: wrong role, wrong origin, self-source, missing source, stale owner.
	if _, _, err := s.AppendCognitiveHint(ctx, CognitiveHintWrite{
		Owner: owner, HintID: "bad_role", ExpectedFenceEpoch: epoch,
		Message: protocol.Message{Role: "assistant", Origin: protocol.OriginCognitiveHint, Content: "x"},
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("wrong role: got %v, want ErrInvalid", err)
	}
	if _, _, err := s.AppendCognitiveHint(ctx, CognitiveHintWrite{
		Owner: owner, HintID: "bad_origin", ExpectedFenceEpoch: epoch,
		Message: protocol.Message{Role: "user", Origin: protocol.OriginKnowledge, Content: "x"},
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("wrong origin: got %v, want ErrInvalid", err)
	}
	if _, _, err := s.AppendCognitiveHint(ctx, CognitiveHintWrite{
		Owner: owner, HintID: "self_src", ExpectedFenceEpoch: epoch,
		Message: hintMsg, SourceSessionIDs: []string{"consumer"},
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("self source: got %v, want ErrInvalid", err)
	}
	if _, _, err := s.AppendCognitiveHint(ctx, CognitiveHintWrite{
		Owner: owner, HintID: "missing_src", ExpectedFenceEpoch: epoch,
		Message: hintMsg, SourceSessionIDs: []string{"does_not_exist"},
	}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing source: got %v, want ErrNotFound", err)
	}
	staleOwner := owner
	staleOwner.RunID = "wrong_run_id"
	if _, _, err := s.AppendCognitiveHint(ctx, CognitiveHintWrite{
		Owner: staleOwner, HintID: "stale_owner", ExpectedFenceEpoch: epoch,
		Message: hintMsg,
	}); err == nil {
		t.Fatalf("stale run owner must fail closed")
	}
	// Failed writes must not leave orphan rows.
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM session_messages WHERE session_id = 'consumer' AND json_extract(json, '$.origin') = ?`, protocol.OriginCognitiveHint).Scan(&msgCount); err != nil || msgCount != 1 {
		t.Fatalf("failed writes leaked rows: count=%d err=%v", msgCount, err)
	}
}

func TestAppendCognitiveHintFenceEpochAndSourceFenceReject(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	createSession(t, s, "revoked_src", "")
	createSession(t, s, "unrelated_src", "")
	createSession(t, s, "consumer", "")

	sess, _, err := s.BeginRun(ctx, "consumer", RunStart{RunID: "run_fence_01"})
	if err != nil {
		t.Fatalf("BeginRun: %v", err)
	}
	owner := RunOwner{SessionID: "consumer", RunID: sess.CurrentRunID, Epoch: sess.RunEpoch}
	epochBefore, err := s.FenceEpoch(ctx)
	if err != nil || epochBefore != 0 {
		t.Fatalf("FenceEpoch before revoke: %d %v", epochBefore, err)
	}

	rev, err := s.RevokeSession(ctx, "revoked_src", "privacy_revoked")
	if err != nil {
		t.Fatalf("RevokeSession: %v", err)
	}
	epochAfter, err := s.FenceEpoch(ctx)
	if err != nil || epochAfter != rev.Epoch || epochAfter <= epochBefore {
		t.Fatalf("FenceEpoch after revoke: %d (rev=%d, before=%d) err=%v", epochAfter, rev.Epoch, epochBefore, err)
	}

	hintMsg := protocol.Message{
		Role:    "user",
		Origin:  protocol.OriginCognitiveHint,
		Content: "Locator hint bound to epoch snapshot.",
	}
	// Stale ExpectedFenceEpoch fails closed even when citing an unrelated unfenced source.
	if _, _, err := s.AppendCognitiveHint(ctx, CognitiveHintWrite{
		Owner:              owner,
		HintID:             "stale_epoch_hint",
		ExpectedFenceEpoch: epochBefore,
		Message:            hintMsg,
		SourceSessionIDs:   []string{"unrelated_src"},
	}); !errors.Is(err, ErrFenced) {
		t.Fatalf("stale fence epoch: got %v, want ErrFenced", err)
	}

	// Current epoch but citing fenced source via SourceSessionIDs fails closed.
	if _, _, err := s.AppendCognitiveHint(ctx, CognitiveHintWrite{
		Owner:              owner,
		HintID:             "fenced_same_db_src",
		ExpectedFenceEpoch: epochAfter,
		Message:            hintMsg,
		SourceSessionIDs:   []string{"revoked_src"},
	}); !errors.Is(err, ErrFenced) {
		t.Fatalf("fenced same-db source: got %v, want ErrFenced", err)
	}

	// Verify 0 rows committed.
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM session_messages WHERE session_id = 'consumer'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("fenced rejections left %d rows (err=%v)", count, err)
	}
}

func TestCognitiveHintRevocationProjectionAndPurgeVacuumZeroBytes(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "lumencortex.db")
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	const (
		sourceSecret  = "PRIVACY_SOURCE_SECRET_SENTINEL_7731"
		locatorSecret = "COGNITIVE_HINT_LOCATOR_SENTINEL_8842"
	)
	createSession(t, s, "src_private", "")
	sourceThread(t, s, "src_private")
	createSession(t, s, "consumer", "")
	if _, err := s.AppendMessage(ctx, "src_private", "user", protocol.Message{
		Role:    "user",
		Content: sourceSecret,
	}); err != nil {
		t.Fatalf("AppendMessage source secret: %v", err)
	}

	sess, _, err := s.BeginRun(ctx, "consumer", RunStart{RunID: "run_priv_01"})
	if err != nil {
		t.Fatalf("BeginRun: %v", err)
	}
	owner := RunOwner{SessionID: "consumer", RunID: sess.CurrentRunID, Epoch: sess.RunEpoch}
	epoch, err := s.FenceEpoch(ctx)
	if err != nil {
		t.Fatalf("FenceEpoch: %v", err)
	}
	hintSeq, _, err := s.AppendCognitiveHint(ctx, CognitiveHintWrite{
		Owner:              owner,
		HintID:             "hint_privacy_01",
		ExpectedFenceEpoch: epoch,
		Message: protocol.Message{
			Role:    "user",
			Origin:  protocol.OriginCognitiveHint,
			Content: "Precedent locator: " + locatorSecret,
		},
		SourceSessionIDs: []string{"src_private"},
	})
	if err != nil {
		t.Fatalf("AppendCognitiveHint: %v", err)
	}

	// DeletionPreview MUST detect the consumer's cognitive_hint copy via derived_origins.
	preview, err := s.DeletionPreview(ctx, []string{"src_private"})
	if err != nil {
		t.Fatalf("DeletionPreview: %v", err)
	}
	if preview.Copies < 1 || !slices.Contains(preview.Readers, "consumer") {
		t.Fatalf("DeletionPreview missed cognitive_hint copy/reader: %+v", preview)
	}

	// Revoking source BEFORE any answered model request saw the hint makes the hint projectable
	// (Withheld) rather than permanently isolating an otherwise unexposed consumer.
	if _, err := s.RevokeSession(ctx, "src_private", "privacy_revoke"); err != nil {
		t.Fatalf("RevokeSession: %v", err)
	}
	proj, err := s.Projection(ctx, "consumer")
	if err != nil {
		t.Fatalf("Projection: %v", err)
	}
	if proj.Isolated != "" || !slices.Equal(proj.Withheld, []int64{hintSeq}) {
		t.Fatalf("unexposed cognitive_hint should be Withheld without isolation, got: %+v", proj)
	}

	// Execute full privacy deletion + PurgeStep + VACUUM + WAL truncate.
	completed := "completed"
	if err := s.Update(ctx, "consumer", Patch{Status: &completed}); err != nil {
		t.Fatalf("Update consumer status: %v", err)
	}
	del, _, err := s.BeginPrivacyDeletion(ctx, []string{"src_private"})
	if err != nil {
		t.Fatalf("BeginPrivacyDeletion: %v", err)
	}
	done := false
	for i := 0; i < 32 && !done; i++ {
		done, err = s.PurgeStep(ctx, del)
		if err != nil {
			t.Fatalf("PurgeStep[%d]: %v", i, err)
		}
	}
	if !done {
		t.Fatalf("PurgeStep did not converge within 32 steps")
	}

	// Consumer transcript must no longer hold the locator sentinel plaintext.
	rows, err := s.RecentMessages(ctx, "consumer", 100)
	if err != nil {
		t.Fatalf("RecentMessages(consumer): %v", err)
	}
	for _, row := range rows {
		raw := string(row.JSON)
		if strings.Contains(raw, locatorSecret) || strings.Contains(raw, sourceSecret) {
			t.Fatalf("purged consumer message still contains secret sentinel: %s", raw)
		}
	}

	// Close store and inspect raw SQLite DB + WAL + SHM bytes on disk: MUST contain 0 occurrences.
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		p := dbPath + suffix
		raw, rErr := os.ReadFile(p)
		if errors.Is(rErr, os.ErrNotExist) {
			continue
		}
		if rErr != nil {
			t.Fatalf("ReadFile(%s): %v", p, rErr)
		}
		if bytes.Contains(raw, []byte(locatorSecret)) {
			t.Fatalf("raw SQLite artifact %s still contains purged cognitive_hint sentinel after VACUUM", filepath.Base(p))
		}
		if bytes.Contains(raw, []byte(sourceSecret)) {
			t.Fatalf("raw SQLite artifact %s still contains purged source sentinel after VACUUM", filepath.Base(p))
		}
	}
}

func TestCognitiveHintRejectsExternalAuthorityAfterEligibility(t *testing.T) {
	ctx := context.Background()
	source, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	episode, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer episode.Close()
	createSession(t, source, "external_source", "")
	createSession(t, episode, "consumer", "")
	sess, _, err := episode.BeginRun(ctx, "consumer", RunStart{RunID: "run_external"})
	if err != nil {
		t.Fatal(err)
	}
	if withdrawn, err := source.SessionWithdrawn(ctx, "external_source"); err != nil || withdrawn {
		t.Fatalf("pre-eligibility source: withdrawn=%v err=%v", withdrawn, err)
	}
	if _, err := source.RevokeSession(ctx, "external_source", "privacy_revoke"); err != nil {
		t.Fatal(err)
	}
	_, _, err = episode.AppendCognitiveHint(ctx, CognitiveHintWrite{
		Owner: RunOwner{SessionID: "consumer", RunID: sess.CurrentRunID, Epoch: sess.RunEpoch}, HintID: "external_hint",
		Message:         protocol.Message{Role: "user", Origin: protocol.OriginCognitiveHint, Content: "external_source#0"},
		ExternalSources: []CognitiveHintExternalSource{{SourceRef: "precedent:external_source#0", DerivedFrom: "external", SourceSessionID: "external_source"}},
	})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("external hint admitted after source withdrawal: %v", err)
	}
	if _, err := episode.ReadFrozenPrecedent(ctx, "consumer", "external_source"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("resolver reached outside its revocation authority: %v", err)
	}
	if p := projection(t, episode, "consumer"); len(p.Withheld) != 0 || p.Isolated != "" {
		t.Fatalf("cross-store denial polluted local projection: %+v", p)
	}
	if rows, err := episode.RecentMessages(ctx, "consumer", 10); err != nil || len(rows) != 0 {
		t.Fatalf("unrevocable copy committed: %v %v", rows, err)
	}
}

func TestCognitiveHintExposedEchoIsIsolatedNotErased(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	createSession(t, s, "src", "")
	sourceThread(t, s, "src")
	createSession(t, s, "consumer", "")
	sess, _, err := s.BeginRun(ctx, "consumer", RunStart{RunID: "run1"})
	if err != nil {
		t.Fatal(err)
	}
	const echoed = "Diagnostic locator src#0"
	seq, _, err := s.AppendCognitiveHint(ctx, CognitiveHintWrite{
		Owner:  RunOwner{SessionID: "consumer", RunID: sess.CurrentRunID, Epoch: sess.RunEpoch},
		HintID: "hint_exposed", Message: protocol.Message{Role: "user", Origin: protocol.OriginCognitiveHint, Content: echoed},
		SourceSessionIDs: []string{"src"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := answer(t, s, "consumer", "consumer-a", seq, assistant(echoed)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RevokeSession(ctx, "src", "privacy_revoke"); err != nil {
		t.Fatal(err)
	}
	if p := projection(t, s, "consumer"); p.Isolated != IsolatedExposed {
		t.Fatalf("exposed echo not isolated: %+v", p)
	}
	completed := "completed"
	if err := s.Update(ctx, "consumer", Patch{Status: &completed}); err != nil {
		t.Fatal(err)
	}
	del, _, err := s.BeginPrivacyDeletion(ctx, []string{"src"})
	if err != nil {
		t.Fatal(err)
	}
	done := false
	for i := 0; i < 32 && !done; i++ {
		done, err = s.PurgeStep(ctx, del)
		if err != nil {
			t.Fatal(err)
		}
	}
	if !done {
		t.Fatal("purge did not finish")
	}
	rows, err := s.RecentMessages(ctx, "consumer", 10)
	if err != nil {
		t.Fatal(err)
	}
	var assistantEcho bool
	for _, row := range rows {
		if strings.Contains(string(row.JSON), echoed) {
			if row.Role != "assistant" {
				t.Fatal("purge retained direct cognitive hint text")
			}
			assistantEcho = true
		}
	}
	if !assistantEcho {
		t.Fatal("purge rewrote an assistant-authored row")
	}
	if p := projection(t, s, "consumer"); p.Isolated == "" {
		t.Fatalf("purge exposed retained assistant echo: %+v", p)
	}
}

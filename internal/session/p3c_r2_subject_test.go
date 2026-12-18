package session

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/edynasty/LumenCortex/config"
)

func TestP3CR2ChildSubjectAndTransactionalRevision(t *testing.T) {
	ctx := context.Background()
	s, c := recoveryTree(t, config.Budget{}, nil)
	c = exhaustFaults(t, s, c)
	subject := func() NativeChildSubject {
		t.Helper()
		o, e := s.NativeChildSubject(ctx, c.ParentID, c.ChildID)
		if e != nil || o.Revision == "" {
			t.Fatal(o, e)
		}
		return o
	}
	host := WithHostRecovery(ctx, c)
	base := subject().Revision
	bound := WithRecoveryRevision(host, c, base)
	if err := s.AuthorizeChildRecovery(bound, c, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.PatchSessionUI(ctx, c.ChildID, json.RawMessage(`{"title":"presentation only"}`)); err != nil {
		t.Fatal(err)
	}
	if subject().Revision != base {
		t.Fatal("UI changed the bound H1 subject")
	}
	if st, e := s.NativeChildGrant(ctx, c, true); e != nil || st != "recorded" {
		t.Fatal(st, e)
	}
	a, _, err := s.AdmitChildRecovery(bound, c, "sixth")
	if err != nil {
		t.Fatal(err)
	}
	// Same run/epoch but distinct durable stop class AFTER admission. The authoritative
	// BeginRun and even same-ID grant replay must reject the stale subject in-transaction.
	recSQL(t, s, `UPDATE sessions SET error_json='{"kind":"storage"}' WHERE id=?`, c.ChildID)
	if subject().Revision == base {
		t.Fatal("stop class did not change")
	}
	if err := s.AuthorizeChildRecovery(bound, c, ""); !errors.Is(err, ErrChildSubjectChanged) {
		t.Fatal("stale H1", err)
	}
	if _, _, e := s.BeginRun(bound, c.ChildID, RunStart{RunID: "sixth", Admission: &a, Recovery: &c}); !errors.Is(e, ErrChildSubjectChanged) {
		t.Fatal("stale H2", e)
	}
	if _, ok, e := s.ChildCommandResult(ctx, c); e != nil || ok {
		t.Fatal("stale CAS committed", ok, e)
	}
	fresh := subject().Revision
	runctx := WithRecoveryRevision(host, c, fresh)
	r, _, e := s.BeginRun(runctx, c.ChildID, RunStart{RunID: "sixth", Admission: &a, Recovery: &c})
	if e != nil || r.RunEpoch != c.Epoch+1 {
		t.Fatal(r, e)
	}
	if st, e := s.NativeChildGrant(ctx, c, true); e != nil || st != "consumed" {
		t.Fatal(st, e)
	}
}

func TestP3CR2PresentationPatchPreservesGrantThroughCommit(t *testing.T) {
	ctx := context.Background()
	s, c := recoveryTree(t, config.Budget{}, nil)
	c = exhaustFaults(t, s, c)
	sub, err := s.NativeChildSubject(ctx, c.ParentID, c.ChildID)
	if err != nil || sub.Revision == "" {
		t.Fatal(sub, err)
	}
	bound := WithRecoveryRevision(WithHostRecovery(ctx, c), c, sub.Revision)
	if err = s.AuthorizeChildRecovery(bound, c, ""); err != nil {
		t.Fatal(err)
	}
	if err = s.PatchSessionUI(ctx, c.ChildID, json.RawMessage(`{"label":"after H1"}`)); err != nil {
		t.Fatal(err)
	}
	a, _, err := s.AdmitChildRecovery(bound, c, "sixth-after-ui")
	if err != nil {
		t.Fatal(err)
	}
	row, _, err := s.BeginRun(bound, c.ChildID, RunStart{RunID: "sixth-after-ui", Admission: &a, Recovery: &c})
	if err != nil || row.RunEpoch != c.Epoch+1 || row.CurrentRunID != "sixth-after-ui" {
		t.Fatal(row, err)
	}
	if st, e := s.NativeChildGrant(ctx, c, true); e != nil || st != "consumed" {
		t.Fatal(st, e)
	}
}

func TestP3CR2ChildAbandonExpiresGrant(t *testing.T) {
	ctx := context.Background()
	s, c := recoveryTree(t, config.Budget{}, nil)
	c = exhaustFaults(t, s, c)
	if err := s.AuthorizeChildRecovery(WithHostRecovery(ctx, c), c, ""); err != nil {
		t.Fatal(err)
	}
	a := c
	a.Action = ChildAbandon
	a.CommandID = "abandon"
	if st, e := s.NativeChildGrant(ctx, c, true); e != nil || st != "recorded" {
		t.Fatal(st, e)
	}
	if err := s.AbandonChild(WithHostRecovery(ctx, a), a); err != nil {
		t.Fatal(err)
	}
	if st, e := s.NativeChildGrant(ctx, c, true); e != nil || st != "superseded" {
		t.Fatal(st, e)
	}
}

func TestP3CR2CorruptInspectionClassification(t *testing.T) {
	ctx := context.Background()
	store, child := inspectorFixture(t)
	cmd := ChildInspectionCommand{CommandID: "test-inspection", RunID: "run1", RunEpoch: 1, ExecutionID: "witnessed-write"}
	calls := 0
	receipt, err := store.InspectChild(ctx, "p", child, cmd, fixedObserver(&calls))
	if err != nil || calls != 1 || receipt.CommandID != cmd.CommandID {
		t.Fatal(receipt, err, calls)
	}
	if read, err := store.GetChildInspection(ctx, "p", child, cmd.RunID, cmd.RunEpoch, cmd.CommandID); err != nil || read != receipt {
		t.Fatal(read, err)
	}
	// The real record remains immutable. Check a detached copy at the reader
	// boundary, without disabling the store's immutable-history protection.
	receipt.EvidenceDigest = ""
	bad, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decodeReceipt(string(bad), verbInspect); !errors.Is(err, ErrStoredInspectionCorrupt) || errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestP3CR3CorruptHubCommandsClassification(t *testing.T) {
	ctx := context.Background()
	store, child := inspectorFixture(t)
	cmd := ChildInspectionCommand{CommandID: "seed-inspection", RunID: "run1", RunEpoch: 1, ExecutionID: "witnessed-write"}
	calls := 0
	receipt, err := store.InspectChild(ctx, "p", child, cmd, fixedObserver(&calls))
	if err != nil || calls != 1 {
		t.Fatal(receipt, err, calls)
	}

	// 1. commitInspection ON CONFLICT against a corrupt hub_commands row must preserve ErrStoredInspectionCorrupt (not ErrInvalid).
	corruptCopy := receipt
	corruptCopy.CommandID = "corrupt-commit-collision"
	corruptCopy.EvidenceDigest = ""
	badBody, err := json.Marshal(corruptCopy)
	if err != nil {
		t.Fatal(err)
	}
	recSQL(t, store, `INSERT INTO hub_commands(command_id, session_id, run_id, verb, result, created_at) VALUES(?,?,?,?,?,?)`,
		corruptCopy.CommandID, child, receipt.RunID, verbInspect, string(badBody), receipt.CreatedAt)
	src, err := loadSource(ctx, store.db, child, cmd.ExecutionID)
	if err != nil {
		t.Fatal(err)
	}
	fp, err := sourceFingerprint(src, "p", child, cmd.RunID, cmd.RunEpoch)
	if err != nil {
		t.Fatal(err)
	}
	candidate := receipt
	candidate.CommandID = corruptCopy.CommandID
	if _, err := store.commitInspection(ctx, "p", child, corruptCopy.CommandID, candidate, fp, ""); !errors.Is(err, ErrStoredInspectionCorrupt) || errors.Is(err, ErrInvalid) {
		t.Fatalf("commitInspection masked stored corruption: got %v, want ErrStoredInspectionCorrupt", err)
	}

	// 2. childCurrentEffectIn against a sealed hub_commands row whose stored ParentID/OriginID disagrees with the effect must return ErrStoredInspectionCorrupt (not ErrInvalid).
	mismatched := receipt
	mismatched.CommandID = "mismatched-current-effect"
	mismatched.ParentID = "other-parent"
	mismatched, err = sealReceipt(mismatched)
	if err != nil {
		t.Fatal(err)
	}
	mismatchedBody, err := json.Marshal(mismatched)
	if err != nil {
		t.Fatal(err)
	}
	recSQL(t, store, `INSERT INTO hub_commands(command_id, session_id, run_id, verb, result, created_at) VALUES(?,?,?,?,?,?)`,
		mismatched.CommandID, child, mismatched.RunID, verbInspect, string(mismatchedBody), mismatched.CreatedAt)
	if _, err := store.NativeChildCurrentEffect(ctx, "p", child, cmd.RunID, cmd.RunEpoch, cmd.ExecutionID); !errors.Is(err, ErrStoredInspectionCorrupt) || errors.Is(err, ErrInvalid) {
		t.Fatalf("childCurrentEffectIn misclassified field mismatch: got %v, want ErrStoredInspectionCorrupt", err)
	}
}

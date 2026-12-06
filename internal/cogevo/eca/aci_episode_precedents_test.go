package eca

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestCOREACI04_HintReceiptRequiresEveryCoSource(t *testing.T) {
	ctx := context.Background()
	s, err := session.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const primary, coSource, consumer = "precedent", "schema_source", "consumer"
	for _, id := range []string{primary, coSource} {
		const summary, body = "Diagnostic fixture", "Inspect allocation invariants."
		if err := s.SeedFrozenPrecedent(ctx, id, summary, body, sha256Hex(summary+"\n"+body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Create(ctx, session.Session{ID: consumer}); err != nil {
		t.Fatal(err)
	}
	run, _, err := s.BeginRun(ctx, consumer, session.RunStart{RunID: "test_run"})
	if err != nil {
		t.Fatal(err)
	}
	owner := session.RunOwner{SessionID: consumer, RunID: run.CurrentRunID, Epoch: run.RunEpoch}
	const payload = "Open locator=precedent#0"
	w := session.CognitiveHintWrite{
		Owner: owner, HintID: "hint_id", Message: protocol.Message{Role: "user", Origin: protocol.OriginCognitiveHint, Content: payload},
		SourceSessionIDs: []string{primary, coSource},
	}
	seq, _, err := s.AppendCognitiveHint(ctx, w)
	if err != nil {
		t.Fatal(err)
	}
	verify := func() error {
		return verifyCommittedCognitiveHintInSQLite(ctx, s.Path(), consumer, ArmACIExplore, true, seq, w.HintID, sha256Hex(payload), w.SourceSessionIDs)
	}
	if err := verify(); err != nil {
		t.Fatalf("full closure refused: %v", err)
	}
	// A receipt expecting another co-source may not be minted from the otherwise valid row.
	w.SourceSessionIDs = append(w.SourceSessionIDs, "missing_source")
	if err := verify(); !errors.Is(err, ErrCalibrationSplitContamination) {
		t.Fatalf("receipt accepted missing co-source: %v", err)
	}
	w.SourceSessionIDs = w.SourceSessionIDs[:2]
	if _, err := s.RevokeSession(ctx, coSource, "privacy_revoke"); err != nil {
		t.Fatal(err)
	}
	if err := verify(); !errors.Is(err, ErrCalibrationSplitContamination) {
		t.Fatalf("receipt accepted revoked co-source: %v", err)
	}
	if _, err := s.ReadFrozenPrecedent(ctx, consumer, coSource); !errors.Is(err, session.ErrFenced) {
		t.Fatalf("revoked co-source resolved: %v", err)
	}
	proj, err := s.Projection(ctx, consumer)
	if err != nil || proj.Isolated != "" || !slices.Equal(proj.Withheld, []int64{seq}) {
		t.Fatalf("revoking co-source did not withhold unexposed hint: %+v, %v", proj, err)
	}
}

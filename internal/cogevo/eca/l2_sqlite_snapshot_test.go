package eca

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
	"github.com/edynasty/LumenCortex/internal/session"
	_ "github.com/mattn/go-sqlite3"
)

// TestPhase5L2ExhaustiveSmallConflictGraphs exhaustively tests ALL 4,096 directed support+base
// combinations on a 2-key (4-party: A+, B- on k1; C+, D- on k2) conflict graph against the
// independent brute-force 2^K Stable Conflict Model Oracle (Owner §6 exhaustive small-graph gate).
func TestPhase5L2ExhaustiveSmallConflictGraphs(t *testing.T) {
	mkFile := belief.Locator{Kind: belief.File, Ref: "a", Pin: "ok"}
	ids := []string{"A", "B", "C", "D"}
	keys := []string{"k1", "k1", "k2", "k2"}
	pols := []int8{+1, -1, +1, -1}
	// Each party has 3 binary support options: direct file, or depend on either party of the other key.
	// 4 parties * 3 bits = 12 bits = 4,096 exhaustive graphs!
	other := [4][2]string{
		{"C", "D"}, // A (k1+)
		{"C", "D"}, // B (k1-)
		{"A", "B"}, // C (k2+)
		{"A", "B"}, // D (k2-)
	}
	snap := &EvidenceSnapshot{
		Consistent: true,
		Files:      map[string]belief.FileState{"a": {Exists: true, Hashable: true, Blob: "ok"}},
		Versions:   map[string]string{"A": "v1", "B": "v1", "C": "v1", "D": "v1"},
	}

	unsafe := 0
	multiModel := 0
	zeroModel := 0
	skeptical := 0
	for mask := 0; mask < (1 << 12); mask++ {
		items := make([]EpistemicItem, 4)
		for i := 0; i < 4; i++ {
			bits := (mask >> (3 * i)) & 7
			var just [][]belief.Locator
			if bits&1 != 0 {
				just = append(just, []belief.Locator{mkFile})
			}
			if bits&2 != 0 {
				just = append(just, []belief.Locator{{Kind: belief.Item, Ref: other[i][0], Pin: "v1"}})
			}
			if bits&4 != 0 {
				just = append(just, []belief.Locator{{Kind: belief.Item, Ref: other[i][1], Pin: "v1"}})
			}
			items[i] = EpistemicItem{ID: ids[i], Version: "v1", ClaimKey: keys[i], Polarity: pols[i], Justifications: just}
		}
		alwaysApp, modelCount := independentStableConflictOracle(items, snap)
		if modelCount == 0 {
			zeroModel++
		} else if modelCount > 1 {
			multiModel++
		}
		g, _ := NewEpistemicGraph(items, true)
		got, _ := EvalSnapshot(g, snap)
		if modelCount > 0 {
			for _, id := range ids {
				evApp := got[id].Logical == LogicApplicable
				if evApp && !alwaysApp[id] {
					unsafe++
					t.Fatalf("exhaustive soundness failure at mask=%d id=%s: got=%v alwaysApp=%v models=%d",
						mask, id, got[id].Logical, alwaysApp[id], modelCount)
				}
				if !evApp && alwaysApp[id] {
					skeptical++
				}
			}
		}
	}
	t.Logf("Exhaustive 4,096 2-key conflict graphs: unsafe=%d, zeroModel=%d, multiModel=%d, skepticalItemCases=%d",
		unsafe, zeroModel, multiModel, skeptical)
}

// sqliteStoreSnapshotWorld proves zero-second-store alignment with Core's existing SQLite WAL
// session.Store (Owner §6): acquires one MVCC read transaction (`BEGIN`) reading `source_fences.epoch`,
// active `source_fences`, and `derived_origins`, then re-validates `source_fences.epoch` at exposure.
type sqliteStoreSnapshotWorld struct {
	dbPath         string
	files          map[string]belief.FileState
	obs            map[string]bool
	versions       map[string]string
	onAfterAcquire func()
}

func (w *sqliteStoreSnapshotWorld) AcquireSnapshot(ctx context.Context, keys SnapshotKeys) (*EvidenceSnapshot, error) {
	db, err := sql.Open("sqlite3", fmt.Sprintf("file:%s?mode=ro&_busy_timeout=5000", w.dbPath))
	if err != nil {
		return nil, err
	}
	defer db.Close()

	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var fenceEpoch uint64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(epoch), 0) FROM source_fences`).Scan(&fenceEpoch); err != nil {
		return nil, err
	}

	fenced := map[string]bool{}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT scope_ref FROM source_fences WHERE scope_kind = 'session'`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var sid string
		if err := rows.Scan(&sid); err != nil {
			rows.Close()
			return nil, err
		}
		fenced[sid] = true
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	derived := map[string][]string{}
	drows, err := tx.QueryContext(ctx, `SELECT DISTINCT session_id, source_ref FROM derived_origins WHERE source_kind = 'session'`)
	if err == nil {
		for drows.Next() {
			var child, parent string
			if err := drows.Scan(&child, &parent); err == nil {
				derived[child] = append(derived[child], parent)
			}
		}
		drows.Close()
	}

	snap := &EvidenceSnapshot{
		Revision: SnapshotRevision{
			StoreEpoch: fenceEpoch,
			FenceEpoch: fenceEpoch,
			CapturedAt: time.Now().UTC(),
		},
		Consistent:         true,
		Files:              w.files,
		ObsExists:          w.obs,
		Versions:           w.versions,
		FencedSessions:     fenced,
		SessionDerivedFrom: derived,
	}
	if w.onAfterAcquire != nil {
		w.onAfterAcquire()
	}
	return snap, nil
}

func (w *sqliteStoreSnapshotWorld) ValidateExposure(ctx context.Context, rev SnapshotRevision, effectiveSources []string) error {
	db, err := sql.Open("sqlite3", fmt.Sprintf("file:%s?mode=ro&_busy_timeout=5000", w.dbPath))
	if err != nil {
		return err
	}
	defer db.Close()

	var curEpoch uint64
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(MAX(epoch), 0) FROM source_fences`).Scan(&curEpoch); err != nil {
		return err
	}
	if curEpoch != rev.FenceEpoch {
		return fmt.Errorf("%w: fence epoch moved %d -> %d", ErrSnapshotStale, rev.FenceEpoch, curEpoch)
	}
	for _, sid := range effectiveSources {
		var cnt int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(1) FROM source_fences WHERE scope_kind = 'session' AND scope_ref = ?`, sid).Scan(&cnt); err != nil {
			return err
		}
		if cnt > 0 {
			return fmt.Errorf("source %s fenced at exposure", sid)
		}
	}
	return nil
}

func TestPhase5L2RealSQLiteStoreSnapshotConsistency(t *testing.T) {
	ctx := context.Background()
	st, err := session.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	now := time.Now().UTC()
	for _, id := range []string{"s1", "s2"} {
		if err := st.Create(ctx, session.Session{ID: id, Goal: id, Status: "completed", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}

	g, err := NewEpistemicGraph([]EpistemicItem{
		{
			ID:                 "multi_src_fact",
			Version:            "v1",
			ProvenanceSessions: []string{"s1", "s2"},
			Justifications: [][]belief.Locator{
				{{Kind: belief.Obs, Ref: "s1:1"}},
				{{Kind: belief.Obs, Ref: "s2:1"}},
			},
		},
	}, true)
	if err != nil {
		t.Fatal(err)
	}

	sw := &sqliteStoreSnapshotWorld{
		dbPath:   st.Path(),
		obs:      map[string]bool{"s1:1": true, "s2:1": true},
		versions: map[string]string{"multi_src_fact": "v1"},
	}

	// 1. Before any revocation: MVCC snapshot at FenceEpoch=0 -> Usable=true!
	v1, rev1, err := EvalWithExposureGate(ctx, g, sw)
	if err != nil || !v1["multi_src_fact"].Usable || rev1.FenceEpoch != 0 {
		t.Fatalf("expected usable before revocation: err=%v rev=%+v verdict=%+v", err, rev1, v1["multi_src_fact"])
	}

	// 2. Concurrent RevokeSession(s1) between snapshot capture and exposure -> MUST reject!
	sw.onAfterAcquire = func() {
		if _, rerr := st.RevokeSession(ctx, "s1", "privacy_audit"); rerr != nil {
			t.Errorf("RevokeSession failed: %v", rerr)
		}
	}
	v2, _, err := EvalWithExposureGate(ctx, g, sw)
	if !errors.Is(err, ErrSnapshotStale) || v2["multi_src_fact"].Usable {
		t.Fatalf("expected ErrSnapshotStale on concurrent RevokeSession: err=%v verdict=%+v", err, v2["multi_src_fact"])
	}

	// 3. Subsequent read at FenceEpoch=1: even though s2 still logically holds, s1's fence MUST
	// enforce PrivacyWithheld & Usable=false (INV-3 over real SQLite source_fences!).
	sw.onAfterAcquire = nil
	v3, rev3, err := EvalWithExposureGate(ctx, g, sw)
	if err != nil || rev3.FenceEpoch != 1 || v3["multi_src_fact"].Logical != LogicApplicable ||
		v3["multi_src_fact"].Privacy != PrivacyWithheld || v3["multi_src_fact"].Usable {
		t.Fatalf("post-revocation SQLite snapshot check failed: err=%v rev=%+v verdict=%+v", err, rev3, v3["multi_src_fact"])
	}
}

package eca

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/belief"
	_ "github.com/mattn/go-sqlite3"
)

// SQLiteSnapshotWorld is a non-test SnapshotWorld adapter aligned with Core's existing SQLite WAL
// session.Store (Owner §6 / P5-L2-08):
//   - Acquires one read-only SQLite WAL transaction reading `source_fences.epoch`, active
//     `source_fences`, and `derived_origins` (failing closed on ANY SQL error, including
//     `derived_origins` queries — never swallowing errors).
//   - Captures WorkspaceFingerprint via WorkspaceFingerprinter (when provided) and re-verifies BOTH
//     `source_fences.epoch` and `WorkspaceFingerprint` at exposure time (`ValidateExposure`).
//
// NOTE (Production Boundary / IDEP-P5-3): SQLiteSnapshotWorld validates single-decision snapshot
// consistency against Core's SQLite WAL store; atomic delivery + derived_origins commit remains a
// Core Engine boundary requirement registered under IDEP-P5-2/IDEP-P5-3.
type SQLiteSnapshotWorld struct {
	DBPath                 string
	Files                  map[string]belief.FileState
	Checks                 map[string]belief.CheckState
	Obs                    map[string]bool
	Versions               map[string]string
	WithdrawnItems         map[string]bool
	WorkspaceFingerprinter func(ctx context.Context) (string, error)
	OnAfterAcquire         func()
}

func (w *SQLiteSnapshotWorld) AcquireSnapshot(ctx context.Context, _ SnapshotKeys) (*EvidenceSnapshot, error) {
	if w == nil || w.DBPath == "" {
		return nil, fmt.Errorf("%w: empty sqlite db path", ErrSnapshotInconsistent)
	}
	db, err := sql.Open("sqlite3", fmt.Sprintf("file:%s?mode=ro&_busy_timeout=5000", w.DBPath))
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
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	// P5-L2-08: fail closed on derived_origins errors — NEVER swallow query or scan errors.
	derived := map[string][]string{}
	drows, err := tx.QueryContext(ctx, `SELECT DISTINCT session_id, source_ref FROM derived_origins WHERE source_kind = 'session'`)
	if err != nil {
		return nil, fmt.Errorf("read derived_origins failed: %w", err)
	}
	for drows.Next() {
		var child, parent string
		if err := drows.Scan(&child, &parent); err != nil {
			drows.Close()
			return nil, fmt.Errorf("scan derived_origins failed: %w", err)
		}
		derived[child] = append(derived[child], parent)
	}
	if err := drows.Err(); err != nil {
		drows.Close()
		return nil, fmt.Errorf("iterate derived_origins failed: %w", err)
	}
	if err := drows.Close(); err != nil {
		return nil, err
	}

	var wsFP string
	if w.WorkspaceFingerprinter != nil {
		wsFP, err = w.WorkspaceFingerprinter(ctx)
		if err != nil {
			return nil, fmt.Errorf("capture workspace fingerprint failed: %w", err)
		}
	}

	snap := &EvidenceSnapshot{
		Revision: SnapshotRevision{
			StoreEpoch:           fenceEpoch,
			FenceEpoch:           fenceEpoch,
			WorkspaceFingerprint: wsFP,
			CapturedAt:           time.Now().UTC(),
		},
		Consistent:         true,
		Files:              w.Files,
		Checks:             w.Checks,
		ObsExists:          w.Obs,
		Versions:           w.Versions,
		WithdrawnItems:     w.WithdrawnItems,
		FencedSessions:     fenced,
		SessionDerivedFrom: derived,
	}
	if w.OnAfterAcquire != nil {
		w.OnAfterAcquire()
	}
	return snap, nil
}

func (w *SQLiteSnapshotWorld) ValidateExposure(ctx context.Context, rev SnapshotRevision, effectiveSources []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if w == nil || w.DBPath == "" {
		return fmt.Errorf("%w: empty sqlite db path", ErrSnapshotInconsistent)
	}
	if w.WorkspaceFingerprinter != nil && rev.WorkspaceFingerprint != "" {
		curFP, err := w.WorkspaceFingerprinter(ctx)
		if err != nil {
			return err
		}
		if curFP != rev.WorkspaceFingerprint {
			return fmt.Errorf("%w: workspace fingerprint moved %q -> %q", ErrSnapshotStale, rev.WorkspaceFingerprint, curFP)
		}
	}

	db, err := sql.Open("sqlite3", fmt.Sprintf("file:%s?mode=ro&_busy_timeout=5000", w.DBPath))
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
			return fmt.Errorf("%w: source %s fenced at exposure", ErrSnapshotStale, sid)
		}
	}
	return nil
}

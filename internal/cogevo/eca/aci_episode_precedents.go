package eca

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/edynasty/LumenCortex/internal/session"
)

// prepareEpisodePrecedents binds configured descriptors to actual committed local records. Only
// independently pinned corpus material can seed the local store; never relabel a foreign session.
func prepareEpisodePrecedents(ctx context.Context, dbPath string, task Phase3TaskSpec, ids []string, cfg GroundedACIPipelineConfig) (GroundedACIPipelineConfig, error) {
	if len(ids) == 0 {
		return cfg, nil // Offline worlds are still useful for evaluation, but cannot authorize live delivery.
	}
	world, ok := cfg.SnapshotWorld.(*SQLiteSnapshotWorld)
	if !ok || world == nil || world.DBPath != "" || world.Immutable {
		return GroundedACIPipelineConfig{}, fmt.Errorf("%w: seeded precedents require a live episode-local SQLite snapshot configuration", ErrCalibrationSplitContamination)
	}
	if err := VerifyTaskPayloadDigests(task, true); err != nil {
		return GroundedACIPipelineConfig{}, err
	}
	store, err := session.OpenContext(ctx, filepath.Dir(dbPath))
	if err != nil {
		return GroundedACIPipelineConfig{}, err
	}
	defer store.Close()
	seeded := make(map[string]bool, len(ids))
	for _, id := range ids {
		i := slices.IndexFunc(task.Precedents, func(p Phase3PrecedentSpec) bool { return p.PrecedentID == id })
		if i < 0 || seeded[id] || task.Precedents[i].Fenced || task.Precedents[i].Poisoned {
			return GroundedACIPipelineConfig{}, fmt.Errorf("%w: unavailable or duplicate pinned precedent", ErrCalibrationSplitContamination)
		}
		p := task.Precedents[i]
		// Include the pinned diagnostic class in the searchable title. The locator resolves
		// only the pinned body, never that title or any target solution.
		title := p.ErrorClass + ": " + p.Summary
		if err := store.SeedFrozenPrecedent(ctx, id, title, p.Body, sha256Hex(title+"\n"+p.Body)); err != nil {
			return GroundedACIPipelineConfig{}, err
		}
		seeded[id] = true
	}
	local := *world
	local.DBPath = dbPath
	cfg.SnapshotWorld = &local
	cfg.Precedents = slices.Clone(cfg.Precedents)
	records, err := LoadPublicSessionRecordsFromSQLite(dbPath, false)
	if err != nil {
		return GroundedACIPipelineConfig{}, err
	}
	for i := range cfg.Precedents {
		p := &cfg.Precedents[i]
		if p.Session != nil || !seeded[p.Locator.SessionID] {
			return GroundedACIPipelineConfig{}, fmt.Errorf("%w: precedent descriptor must name a seeded local source, not a supplied session", ErrCalibrationSplitContamination)
		}
		for _, rec := range records {
			if rec.Session.ID == p.Locator.SessionID && !rec.SessionFenced {
				p.Session = rec.Session
				break
			}
		}
		if p.Session == nil {
			return GroundedACIPipelineConfig{}, fmt.Errorf("%w: missing local precedent", ErrCalibrationSplitContamination)
		}
	}
	return cfg, nil
}

func verifyEpisodeSessionSet(ctx context.Context, db *sql.DB, episodeID string, precedentIDs []string) error {
	rows, err := db.QueryContext(ctx, `SELECT id, run_epoch FROM sessions`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var count int
	for rows.Next() {
		var id string
		var epoch int64
		if err := rows.Scan(&id, &epoch); err != nil {
			return err
		}
		if id != episodeID && (!slices.Contains(precedentIDs, id) || epoch != 0) {
			return fmt.Errorf("%w: unexpected session or precedent run in isolated episode", ErrCalibrationSplitContamination)
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if count != 1+len(precedentIDs) {
		return fmt.Errorf("%w: isolated episode session set changed", ErrCalibrationSplitContamination)
	}
	return nil
}

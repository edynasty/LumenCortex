package migrate

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"testing/fstest"
)

// Format 32 reserves optional stepsTruncated / checksTruncated fields on experience traces in
// cognition_nodes.json. Legacy format-31 rows stay untouched and readable; format-31 binaries
// refuse format-32 workspaces with ErrSchemaTooNew; downgrade from 32 to 31 succeeds only when
// no experience node carries the new split-truncation fields.
func TestExperienceTraceTruncationMigrationAndDowngrade(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	v31, v32 := embeddedUpTo(t, 31), embeddedUpTo(t, 32)
	path := filepath.Join(dir, dbFile)

	ws := open(t, dir, v31)
	mustExec(t, ws.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json) VALUES('s-owner','2026-12-06T00:00:00Z','2026-12-06T00:00:00Z','completed','goal','{}')`)
	legacyTrue := `{"id":"exp-legacy-true","version":1,"sessionId":"s-owner","kind":"experience","title":"legacy truncated","status":"active","experience":{"origin":{"trace":{"steps":[],"files":[],"checks":[],"truncated":true,"incomplete":false}}}}`
	legacyFalse := `{"id":"exp-legacy-false","version":1,"sessionId":"s-owner","kind":"experience","title":"legacy clean","status":"active","experience":{"origin":{"trace":{"steps":[],"files":[],"checks":[],"truncated":false,"incomplete":false}}}}`
	mustExec(t, ws.DB, `INSERT INTO cognition_nodes(id,version,session_id,project_id,kind,created_at,json) VALUES('exp-legacy-true',1,'s-owner','p','experience','2026-12-06T00:00:00Z',?)`, legacyTrue)
	mustExec(t, ws.DB, `INSERT INTO cognition_nodes(id,version,session_id,project_id,kind,created_at,json) VALUES('exp-legacy-false',1,'s-owner','p','experience','2026-12-06T00:00:00Z',?)`, legacyFalse)
	closeWS(t, ws)

	beforeSchema := normalizedSchema(t, path)
	beforeData := dumpAll(t, inspect(t, path))

	// Failed 0032 migration must roll back cleanly without mutating v31 state.
	body, err := embedded.ReadFile("sql/0032_experience_trace_truncation.sql")
	if err != nil {
		t.Fatal(err)
	}
	fsys := embeddedFSUpTo(t, 31)
	fsys["0032_experience_trace_truncation.sql"] = &fstest.MapFile{Data: append(body, []byte("\nINSERT INTO no_such_table VALUES(1);")...)}
	broken, err := Load(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(ctx, dir, broken); err == nil {
		t.Fatal("broken 0032 migration was accepted")
	}
	if uv := qInt(t, inspect(t, path), `PRAGMA user_version`); uv != 31 {
		t.Fatalf("user_version after failed 0032 = %d, want 31", uv)
	}
	if normalizedSchema(t, path) != beforeSchema || dumpAll(t, inspect(t, path)) != beforeData {
		t.Fatal("failed 0032 migration modified existing v31 state")
	}

	// Upgrade v31 -> v32 preserves legacy rows untouched.
	ws32 := open(t, dir, v32)
	if ws32.From != 31 || ws32.To != 32 {
		closeWS(t, ws32)
		t.Fatalf("upgrade From=%d To=%d, want 31->32", ws32.From, ws32.To)
	}
	closeWS(t, ws32)
	if dumpAll(t, inspect(t, path)) != beforeData {
		t.Fatal("upgrade 31->32 mutated legacy cognition_nodes")
	}

	// Format-31 binary must refuse to open a format-32 workspace.
	if older, err := Open(ctx, dir, v31); !errors.Is(err, ErrSchemaTooNew) {
		if older != nil {
			closeWS(t, older)
		}
		t.Fatalf("format-31 binary opened format-32 workspace: %v", err)
	}

	// Clean round-trip: downgrade 32 -> 31 succeeds when no split fields exist, then re-upgrade 31 -> 32.
	from, now, err := Downgrade(ctx, dir, v32, 31)
	if err != nil || from != 32 || now != 31 {
		t.Fatalf("clean downgrade 32->31 = (%d, %d, %v), want (32, 31, nil)", from, now, err)
	}
	if dumpAll(t, inspect(t, path)) != beforeData {
		t.Fatal("clean downgrade 32->31 mutated legacy rows")
	}
	closeWS(t, open(t, dir, v31))
	closeWS(t, open(t, dir, v32))

	// Refused downgrade when stepsTruncated or checksTruncated is persisted on any experience node.
	for _, tc := range []struct {
		name string
		id   string
		raw  string
	}{
		{
			name: "stepsTruncated",
			id:   "exp-v32-steps",
			raw:  `{"id":"exp-v32-steps","version":1,"sessionId":"s-owner","kind":"experience","title":"steps truncated","status":"active","experience":{"origin":{"trace":{"steps":[],"files":[],"checks":[],"truncated":false,"stepsTruncated":true,"incomplete":false}}}}`,
		},
		{
			name: "checksTruncated",
			id:   "exp-v32-checks",
			raw:  `{"id":"exp-v32-checks","version":1,"sessionId":"s-owner","kind":"experience","title":"checks truncated","status":"active","experience":{"origin":{"trace":{"steps":[],"files":[],"checks":[],"truncated":false,"checksTruncated":true,"incomplete":false}}}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			subDir := t.TempDir()
			subPath := filepath.Join(subDir, dbFile)
			w := open(t, subDir, v32)
			mustExec(t, w.DB, `INSERT INTO sessions(id,created_at,updated_at,status,goal,metadata_json) VALUES('s-owner','2026-12-06T00:00:00Z','2026-12-06T00:00:00Z','completed','goal','{}')`)
			mustExec(t, w.DB, `INSERT INTO cognition_nodes(id,version,session_id,project_id,kind,created_at,json) VALUES(?,1,'s-owner','p','experience','2026-12-06T00:00:00Z',?)`, tc.id, tc.raw)
			closeWS(t, w)

			snapshot := dumpAll(t, inspect(t, subPath))
			from, now, err := Downgrade(ctx, subDir, v32, 31)
			if err == nil || from != 32 || now != 32 {
				t.Fatalf("downgrade with %s = (%d, %d, %v), want refusal at 32", tc.name, from, now, err)
			}
			if uv := qInt(t, inspect(t, subPath), `PRAGMA user_version`); uv != 32 {
				t.Fatalf("user_version after refused downgrade = %d, want 32", uv)
			}
			if dumpAll(t, inspect(t, subPath)) != snapshot {
				t.Fatalf("refused downgrade for %s mutated database", tc.name)
			}
		})
	}
}

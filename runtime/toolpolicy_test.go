package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// openPolicyEngine opens a real Engine whose state lives in a temporary directory, so the tool-policy
// store is written beside that state and never in the developer's home or the workspace.
func openPolicyEngine(t *testing.T, workspace string) *Engine {
	t.Helper()
	engine, err := Open(Options{Workspace: workspace, RepoDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.Close() })
	return engine
}

func writeLegacyPermissions(t *testing.T, workspace, body string) string {
	t.Helper()
	dir := filepath.Join(workspace, ".lumencortex")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "tool-permissions.json")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// The read path never mutates: a Host that only reads the policy must not make Core write state, and
// an unimported desktop file is still reported deny-only instead of as an empty table.
func TestToolPolicyReadIsPureAndReportsLegacyDenyOnly(t *testing.T) {
	workspace := t.TempDir()
	legacyPath := writeLegacyPermissions(t, workspace, `{"disabled":["write_file"]}`)
	engine := openPolicyEngine(t, workspace)
	ctx := context.Background()

	policy, err := engine.ToolPolicy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if policy.Source != ToolPolicySourceLegacy || policy.Revision != 0 {
		t.Fatalf("source=%s revision=%d, want legacy revision 0", policy.Source, policy.Revision)
	}
	if len(policy.DisabledToolIDs) != 1 || policy.DisabledToolIDs[0] != "write_file" || policy.LegacyDigest == "" {
		t.Fatalf("legacy policy = %+v", policy)
	}
	for _, name := range []string{toolPolicyFileName, toolPolicyMarkerFileName} {
		if _, err := os.Stat(filepath.Join(engine.repoDir, name)); !os.IsNotExist(err) {
			t.Fatalf("ToolPolicy wrote %s: %v", name, err)
		}
	}
	if raw, err := os.ReadFile(legacyPath); err != nil || len(raw) != len(`{"disabled":["write_file"]}`) {
		t.Fatalf("the legacy file changed: %q %v", raw, err)
	}
}

func TestProjectStorageCannotResetToolPolicy(t *testing.T) {
	for _, custom := range []bool{false, true} {
		t.Run(fmt.Sprintf("custom=%t", custom), func(t *testing.T) {
			isolatedState(t)
			ws := newWorkspace(t)
			customRoot := ""
			if custom {
				customRoot = fmt.Sprintf(`,"dir":%q`, newWorkspace(t))
			}
			useGlobalConfig(t, fmt.Sprintf(`{"trustedWorkspaces":[%q],"storage":{"mode":"central"%s}}`, ws, customRoot))
			central := openWorkspace(t, ws)
			if _, err := central.UpdateToolPolicy(t.Context(), 0, []string{"bash"}); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(ws, "lumencortex.yaml"), []byte("storage: {mode: workspace}\n"), 0600); err != nil {
				t.Fatal(err)
			}
			probe, err := WorkspaceToolPolicy(t.Context(), ws)
			if err != nil || probe.Revision != 1 || !equalStrings(probe.DisabledToolIDs, []string{"bash"}) {
				t.Fatalf("workspace preview lost prior denial: %+v, %v", probe, err)
			}
			local := openWorkspace(t, ws)
			if local.StateInfo().Mode != StateLegacy {
				t.Fatal("project override did not select its own database")
			}
			if _, err := local.UpdateToolPolicy(t.Context(), 1, []string{"bash", "write_file"}); err != nil {
				t.Fatal(err)
			}
			policy, err := central.ToolPolicy(t.Context())
			if err != nil || policy.Revision != 2 || !equalStrings(policy.DisabledToolIDs, []string{"bash", "write_file"}) {
				t.Fatalf("independent databases diverged: %+v, %v", policy, err)
			}
		})
	}
}

func TestLegacyCorePolicySurvivesFirstCentralSave(t *testing.T) {
	isolatedState(t)
	ws := newWorkspace(t)
	useGlobalConfig(t, `{"storage":{"mode":"workspace"}}`)
	e := openWorkspace(t, ws)
	// An older Core saved the policy beside the workspace database.
	old := toolPolicyFile{Version: toolPolicyVersion, Revision: 4, DisabledToolIDs: []string{"bash"}, Source: ToolPolicySourceCore}
	old.Digest = toolPolicyFileDigest(&old)
	raw, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.repoDir, toolPolicyFileName), raw, 0600); err != nil {
		t.Fatal(err)
	}
	policy, err := e.ToolPolicy(t.Context())
	if err != nil || policy.Revision != 4 || !equalStrings(policy.DisabledToolIDs, []string{"bash"}) {
		t.Fatalf("missed legacy Core policy: %+v, %v", policy, err)
	}
	if _, err := e.UpdateToolPolicy(t.Context(), 4, []string{"write_file"}); err != nil {
		t.Fatal(err)
	}
	useGlobalConfig(t, `{"storage":{"mode":"central"}}`)
	policy, err = WorkspaceToolPolicy(t.Context(), ws)
	if err != nil || policy.Revision != 5 || !equalStrings(policy.DisabledToolIDs, []string{"write_file"}) {
		t.Fatalf("lost explicit policy edit on reopen: %+v, %v", policy, err)
	}
}

func TestToolPolicyDefaultsAndRevisionCAS(t *testing.T) {
	workspace := t.TempDir()
	engine := openPolicyEngine(t, workspace)
	ctx := context.Background()

	policy, err := engine.ToolPolicy(ctx)
	if err != nil || policy.Source != ToolPolicySourceDefault || policy.Revision != 0 {
		t.Fatalf("default policy = %+v, %v", policy, err)
	}
	created, err := engine.UpdateToolPolicy(ctx, 0, []string{"replace_in_file", "write_file", "write_file"})
	if err != nil {
		t.Fatal(err)
	}
	if created.Revision != 1 || created.Source != ToolPolicySourceCore || !equalStrings(created.DisabledToolIDs, []string{"replace_in_file", "write_file"}) {
		t.Fatalf("created = %+v", created)
	}
	if _, err := engine.UpdateToolPolicy(ctx, 0, nil); !errors.Is(err, ErrToolPolicyConflict) {
		t.Fatalf("stale revision accepted: %v", err)
	}
	updated, err := engine.UpdateToolPolicy(ctx, 1, []string{"write_file"})
	if err != nil || updated.Revision != 2 || len(updated.DisabledToolIDs) != 1 {
		t.Fatalf("updated = %+v, %v", updated, err)
	}
}

func TestToolPolicyImportRecordsEvidenceAndDetectsSecondWriter(t *testing.T) {
	workspace := t.TempDir()
	legacyPath := writeLegacyPermissions(t, workspace, `{"disabled":["write_file"]}`)
	engine := openPolicyEngine(t, workspace)
	ctx := context.Background()

	// The first authorized write imports the deskop file once and records its digest.
	imported, err := engine.UpdateToolPolicy(ctx, 0, []string{"write_file"})
	if err != nil {
		t.Fatal(err)
	}
	if imported.Source != ToolPolicySourceCore || imported.Revision != 1 ||
		imported.LegacyPath != ToolPolicyLegacyPath || imported.LegacyDigest == "" || imported.LegacyChanged {
		t.Fatalf("imported = %+v", imported)
	}
	if _, err := os.Stat(filepath.Join(engine.repoDir, toolPolicyMarkerFileName)); err != nil {
		t.Fatalf("migration marker missing: %v", err)
	}
	if raw, err := os.ReadFile(legacyPath); err != nil || len(raw) == 0 {
		t.Fatalf("the archived source was removed: %q %v", raw, err)
	}

	// A second writer changing the file is detected, and no mutation adopts either version.
	if err := os.WriteFile(legacyPath, []byte(`{"disabled":["shell"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	drifted, err := engine.ToolPolicy(ctx)
	if err != nil || !drifted.LegacyChanged {
		t.Fatalf("drift not detected: %+v %v", drifted, err)
	}
	if _, err := engine.UpdateToolPolicy(ctx, 1, []string{"shell"}); !errors.Is(err, ErrToolPolicySourceChanged) {
		t.Fatalf("changed source accepted: %v", err)
	}
}

func TestToolPolicyCommitRejectsLegacyChangeAfterPreparation(t *testing.T) {
	workspace := t.TempDir()
	source := writeLegacyPermissions(t, workspace, `{"disabled":["write_file"]}`)
	engine := openPolicyEngine(t, workspace)
	ctx := context.Background()
	prepared, err := engine.PrepareToolPolicy(ctx, 0, []string{"write_file"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte(`{"disabled":["replace_in_file"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.CommitToolPolicy(ctx, prepared); !errors.Is(err, ErrToolPolicySourceChanged) {
		t.Fatalf("changed migration source committed: %v", err)
	}
	policy, err := engine.ToolPolicy(ctx)
	if err != nil || policy.Revision != 0 || !equalStrings(policy.DisabledToolIDs, []string{"replace_in_file"}) {
		t.Fatalf("failed commit changed authority: %+v, %v", policy, err)
	}
}

func TestToolPolicyFailsClosedOnUnprovableState(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name  string
		setup func(t *testing.T, workspace string) string
	}{
		{"malformed", func(t *testing.T, ws string) string {
			return writeLegacyPermissions(t, ws, `{"disabled":`)
		}},
		{"unknown field", func(t *testing.T, ws string) string {
			return writeLegacyPermissions(t, ws, `{"disabled":["write_file"],"allowed":["write_file"]}`)
		}},
		{"trailing data", func(t *testing.T, ws string) string {
			return writeLegacyPermissions(t, ws, `{"disabled":[]}{"disabled":[]}`)
		}},
		{"invalid id", func(t *testing.T, ws string) string {
			return writeLegacyPermissions(t, ws, `{"disabled":["write file!"]}`)
		}},
		{"oversized", func(t *testing.T, ws string) string {
			body := `{"disabled":["`
			for len(body) < MaxToolPolicyLegacyBytes+1 {
				body += "a"
			}
			return writeLegacyPermissions(t, ws, body)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workspace := t.TempDir()
			tc.setup(t, workspace)
			engine := openPolicyEngine(t, workspace)
			if _, err := engine.ToolPolicy(ctx); !errors.Is(err, ErrToolPolicyUnavailable) {
				t.Fatalf("unprovable legacy policy was accepted: %v", err)
			}
			if _, err := engine.PrepareToolPolicy(ctx, 0, nil); !errors.Is(err, ErrToolPolicyUnavailable) {
				t.Fatalf("mutation accepted an unprovable policy: %v", err)
			}
		})
	}
}

func TestToolPolicyRefusesSymlinkedSourceAndMissingPolicy(t *testing.T) {
	ctx := context.Background()
	workspace := t.TempDir()
	outside := filepath.Join(t.TempDir(), "tool-permissions.json")
	if err := os.WriteFile(outside, []byte(`{"disabled":["write_file"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(workspace, ".lumencortex"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(workspace, ".lumencortex", "tool-permissions.json")); err != nil {
		t.Fatal(err)
	}
	engine := openPolicyEngine(t, workspace)
	if _, err := engine.ToolPolicy(ctx); !errors.Is(err, ErrToolPolicyUnavailable) {
		t.Fatalf("symlinked source accepted: %v", err)
	}

	// A migration marker that outlives its policy must not be reported as an empty table.
	other := t.TempDir()
	writeLegacyPermissions(t, other, `{"disabled":["write_file"]}`)
	migrated := openPolicyEngine(t, other)
	if _, err := migrated.UpdateToolPolicy(ctx, 0, []string{"write_file"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(migrated.repoDir, toolPolicyFileName)); err != nil {
		t.Fatal(err)
	}
	if _, err := migrated.ToolPolicy(ctx); !errors.Is(err, ErrToolPolicyUnavailable) {
		t.Fatalf("a deleted imported policy was reported instead of failing closed: %v", err)
	}
	if _, err := migrated.PrepareToolPolicy(ctx, 0, nil); !errors.Is(err, ErrToolPolicyUnavailable) {
		t.Fatalf("mutation accepted a deleted imported policy: %v", err)
	}
}

func TestToolPolicyInvalidInputIsRefused(t *testing.T) {
	// Invalid requests must fail before accessing workspace state.
	var engine Engine
	ctx := t.Context()
	if _, err := engine.PrepareToolPolicy(ctx, -1, nil); !errors.Is(err, ErrToolPolicyInvalid) {
		t.Fatalf("negative revision accepted: %v", err)
	}
	tooMany := make([]string, MaxToolPolicyDisabledToolIDs+1)
	for i := range tooMany {
		tooMany[i] = "tool" + string(rune('a'+i%26)) + string(rune('A'+i/26))
	}
	if _, err := engine.PrepareToolPolicy(ctx, 0, tooMany); !errors.Is(err, ErrToolPolicyInvalid) {
		t.Fatalf("oversized policy accepted: %v", err)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

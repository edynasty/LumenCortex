package runtime

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestToolPolicySurvivesHistoryRootChanges(t *testing.T) {
	isolatedState(t)
	ws, a, b := newWorkspace(t), newWorkspace(t), newWorkspace(t)
	selectRoot := func(dir string) {
		if dir == "" {
			useGlobalConfig(t, `{}`)
			return
		}
		useGlobalConfig(t, fmt.Sprintf(`{"storage":{"dir":%q}}`, dir))
	}
	selectRoot(a)
	first := openWorkspace(t, ws)
	if _, err := first.UpdateToolPolicy(t.Context(), 0, []string{"bash"}); err != nil {
		t.Fatal(err)
	}
	if err := CheckToolPolicyStorageChange(t.Context(), a, b); err != nil {
		t.Fatal(err)
	}
	selectRoot(b)
	preview, err := WorkspaceToolPolicy(t.Context(), ws)
	if err != nil || preview.Revision != 1 || !equalStrings(preview.DisabledToolIDs, []string{"bash"}) {
		t.Fatalf("new root lost policy in preview: %+v, %v", preview, err)
	}
	if _, err := os.Stat(filepath.Join(b, "workspaces")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preview created history: %v", err)
	}
	second := openWorkspace(t, ws)
	if got, err := second.toolDenylist(t.Context(), []string{"read_file"}, []string{"write_file", "read_file"}); err != nil || !equalStrings(got, []string{"bash", "read_file", "write_file"}) {
		t.Fatalf("admission widened: %v, %v", got, err)
	}
	if _, err := second.UpdateToolPolicy(t.Context(), 1, []string{"write_file"}); err != nil {
		t.Fatal(err)
	}
	if _, err := first.UpdateToolPolicy(t.Context(), 1, nil); !errors.Is(err, ErrToolPolicyConflict) {
		t.Fatalf("old engine overwrote the new revision: %v", err)
	}
	for _, dir := range []string{"", a, b} {
		selectRoot(dir)
		got, err := WorkspaceToolPolicy(t.Context(), ws)
		if err != nil || got.Revision != 2 || !equalStrings(got.DisabledToolIDs, []string{"write_file"}) {
			t.Fatalf("reopened %q: %+v, %v", dir, got, err)
		}
	}
}

func TestToolPolicyOldCustomStorageNeedsCarryBeforeChangingRoot(t *testing.T) {
	isolatedState(t)
	ws, a, b := newWorkspace(t), newWorkspace(t), newWorkspace(t)
	useGlobalConfig(t, fmt.Sprintf(`{"storage":{"dir":%q,"mode":"workspace"}}`, a))
	// A pre-upgrade Core stored the imported policy at the configured root,
	// even when the database was selected by a workspace mode override.
	legacy := writeLegacyPermissions(t, ws, `{"disabled":["bash"]}`)
	_, digest, _, err := readLegacyToolPermissions(ws)
	if err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(a, "workspaces", workspaceKey(ws))
	record := &toolPolicyFile{Version: 1, Revision: 3, Source: ToolPolicySourceCore, DisabledToolIDs: []string{"bash"}, LegacyPath: ToolPolicyLegacyPath, LegacyDigest: digest}
	if err := writeToolPolicyFile(old, record); err != nil {
		t.Fatal(err)
	}
	if err := CheckToolPolicyStorageChange(t.Context(), a, a); err != nil {
		t.Fatalf("unrelated save refused: %v", err)
	}
	preview, err := WorkspaceToolPolicy(t.Context(), ws)
	if err != nil || preview.Revision != 3 || preview.LegacyChanged || !equalStrings(preview.DisabledToolIDs, []string{"bash"}) {
		t.Fatalf("legacy preview: %+v, %v", preview, err)
	}
	for _, target := range []string{b, ""} {
		if err := CheckToolPolicyStorageChange(t.Context(), a, target); !errors.Is(err, ErrToolPolicyUnavailable) {
			t.Fatalf("allowed a switch before adoption to %q: %v", target, err)
		}
	}
	root, err := stateRoot()
	if err != nil {
		t.Fatal(err)
	}
	fixed := stablePolicyDir(root, workspaceKey(ws))
	if _, err := os.Stat(fixed); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preview or precondition wrote policy: %v", err)
	}
	e := openWorkspace(t, ws)
	if err := CheckToolPolicyStorageChange(t.Context(), a, b); err != nil {
		t.Fatal(err)
	}
	if _, err := e.UpdateToolPolicy(t.Context(), 3, []string{"write_file"}); err != nil {
		t.Fatal(err)
	}
	if err := CheckToolPolicyStorageChange(t.Context(), a, ""); err != nil {
		t.Fatal(err)
	}
	useGlobalConfig(t, `{}`)
	got, err := WorkspaceToolPolicy(t.Context(), ws)
	if err != nil || got.Revision != 4 || got.LegacyDigest != digest || !equalStrings(got.DisabledToolIDs, []string{"write_file"}) {
		t.Fatalf("lost carried edit: %+v, %v", got, err)
	}
	if err := os.Remove(legacy); err != nil {
		t.Fatal(err)
	}
	if _, err := e.toolDenylist(t.Context(), nil, nil); !errors.Is(err, ErrToolPolicySourceChanged) {
		t.Fatalf("admission ignored source drift: %v", err)
	}
	if err := os.Remove(filepath.Join(fixed, toolPolicyFileName)); err != nil {
		t.Fatal(err)
	}
	if _, err := WorkspaceToolPolicy(t.Context(), ws); !errors.Is(err, ErrToolPolicyUnavailable) {
		t.Fatalf("missing imported policy not detected: %v", err)
	}
}

func TestToolPolicyOldDefaultAndCustomConflictFailsClosed(t *testing.T) {
	isolatedState(t)
	ws, custom := newWorkspace(t), newWorkspace(t)
	useGlobalConfig(t, fmt.Sprintf(`{"storage":{"dir":%q}}`, custom))
	old, err := externalStateDir(ws)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeToolPolicyFile(old, &toolPolicyFile{Version: 1, Revision: 2, Source: ToolPolicySourceCore, DisabledToolIDs: []string{"bash"}}); err != nil {
		t.Fatal(err)
	}
	got, err := WorkspaceToolPolicy(t.Context(), ws)
	if err != nil || got.Revision != 2 || !equalStrings(got.DisabledToolIDs, []string{"bash"}) {
		t.Fatalf("old default lost on custom selection: %+v, %v", got, err)
	}
	other := filepath.Join(custom, "workspaces", workspaceKey(ws))
	if err := writeToolPolicyFile(other, &toolPolicyFile{Version: 1, Revision: 8, Source: ToolPolicySourceCore, DisabledToolIDs: []string{"read_file"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := WorkspaceToolPolicy(t.Context(), ws); !errors.Is(err, ErrToolPolicyUnavailable) {
		t.Fatalf("conflicting denials silently selected: %v", err)
	}
	if e, err := Open(Options{Workspace: ws}); !errors.Is(err, ErrToolPolicyUnavailable) {
		if e != nil {
			e.Close()
		}
		t.Fatalf("opened with ambiguous authority: %v", err)
	}
}

func TestToolPolicyNoStateForEmptyCustomRoot(t *testing.T) {
	isolatedState(t)
	ws, a := newWorkspace(t), newWorkspace(t)
	useGlobalConfig(t, fmt.Sprintf(`{"storage":{"dir":%q}}`, a))
	e := openWorkspace(t, ws)
	policy, err := e.ToolPolicy(t.Context())
	if err != nil || policy.Source != ToolPolicySourceDefault {
		t.Fatalf("empty workspace: %+v, %v", policy, err)
	}
	if err := CheckToolPolicyStorageChange(t.Context(), a, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(e.policyDir.dir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("empty workspace created a policy root: %v", err)
	}
}

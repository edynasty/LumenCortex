package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
)

// desktopPermissions is exactly what Desktop's saveToolPermissions writes for one disabled tool.
const desktopPermissions = "{\n  \"disabled\": [\n    \"write_file\"\n  ]\n}\n"

// aliasedWorkspace returns a real workspace holding Desktop's permission file and a symlink naming it.
func aliasedWorkspace(t *testing.T) (real, alias string) {
	t.Helper()
	real = t.TempDir()
	alias = filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(real, alias); err != nil {
		t.Fatal(err)
	}
	writeLegacyPermissions(t, real, desktopPermissions)
	return real, alias
}

// HP1C-ACC-F01: a workspace opened through a symlinked path reads the same deny-only policy as its
// canonical path, and every start path (CLI RunAgent, RunSupervisor) runs with the disabled tool
// absent from the wire and refused on a direct attempt.
func TestToolPolicyThroughAWorkspaceAliasMatchesTheCanonicalPath(t *testing.T) {
	real, alias := aliasedWorkspace(t)
	ctx := context.Background()
	canonical, err := openPolicyEngine(t, real).ToolPolicy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	engine := openPolicyEngine(t, alias)
	aliased, err := engine.ToolPolicy(ctx)
	if err != nil {
		t.Fatalf("policy through the alias: %v", err)
	}
	if aliased.Source != ToolPolicySourceLegacy || aliased.LegacyDigest != canonical.LegacyDigest || !equalStrings(aliased.DisabledToolIDs, []string{"write_file"}) {
		t.Fatalf("alias policy %+v differs from canonical %+v", aliased, canonical)
	}

	attempt := func() *toolWireProvider {
		return &toolWireProvider{responses: []protocol.ProviderResponse{
			{Message: protocol.Message{ToolCalls: []protocol.ToolCall{{ID: "w1", Name: "write_file",
				Arguments: json.RawMessage(`{"path":"written.txt","content":"must not be written"}`)}}}, FinishReason: "tool_calls"},
			{Message: protocol.Message{Content: "finished"}, FinishReason: "stop"},
		}}
	}
	refused := func(name, sessionID string, p *toolWireProvider) {
		t.Helper()
		if toolPolicyOffers(offeredToolNames(p.first()), "write_file") {
			t.Errorf("%s: the disabled tool is offered on the wire", name)
		}
		if content := toolResultContent(t, engine, sessionID, "w1"); !strings.Contains(content, "not allowed") {
			t.Errorf("%s: the direct attempt was not refused: %q", name, content)
		}
		if _, err := os.Stat(filepath.Join(real, "written.txt")); !os.IsNotExist(err) {
			t.Fatalf("%s: a disabled tool wrote the workspace: %v", name, err)
		}
	}

	cli, err := engine.NewSession(ctx, SessionOptions{Goal: "alias cli"})
	if err != nil {
		t.Fatal(err)
	}
	p := attempt()
	result, err := engine.runAgentWith(ctx, cli.ID, p, AgentOptions{Policy: "workspace", MaxSteps: 3})
	if err != nil || result.Status != "completed" {
		t.Fatalf("RunAgent through the alias: status=%q err=%v", result.Status, err)
	}
	refused("RunAgent", cli.ID, p)

	sup, err := NewRunSupervisor(engine)
	if err != nil {
		t.Fatal(err)
	}
	defer sup.Close()
	desk, err := engine.NewSession(ctx, SessionOptions{Goal: "alias supervisor"})
	if err != nil {
		t.Fatal(err)
	}
	p = attempt()
	if _, err := sup.startWith(ctx, desk.ID, p, AgentOptions{Policy: "workspace", MaxSteps: 3}); err != nil {
		t.Fatalf("RunSupervisor.Start through the alias: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for sup.Active(desk.ID) {
		if time.Now().After(deadline) {
			t.Fatal("supervised run did not finish")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, info, err := engine.Session(ctx, desk.ID); err != nil || info.Status != "completed" {
		t.Fatalf("supervised run through the alias: status=%q err=%v", info.Status, err)
	}
	refused("RunSupervisor", desk.ID, p)
}

// The import, its recorded digest and the later drift check all use the canonical file: an import
// through the alias is the canonical workspace's policy, and an external edit is still detected.
func TestToolPolicyImportThroughAnAliasDetectsExternalChange(t *testing.T) {
	real, alias := aliasedWorkspace(t)
	ctx := context.Background()
	engine := openPolicyEngine(t, alias)
	imported, err := engine.UpdateToolPolicy(ctx, 0, []string{"write_file"})
	if err != nil {
		t.Fatalf("import through the alias: %v", err)
	}
	if imported.LegacyDigest == "" || imported.LegacyChanged {
		t.Fatalf("imported = %+v", imported)
	}
	if err := os.WriteFile(filepath.Join(real, ".lumencortex", "tool-permissions.json"), []byte(`{"disabled":["bash"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	drifted, err := engine.ToolPolicy(ctx)
	if err != nil || !drifted.LegacyChanged || !equalStrings(drifted.DisabledToolIDs, []string{"write_file"}) {
		t.Fatalf("drift through the alias: %+v %v", drifted, err)
	}
	if _, err := engine.UpdateToolPolicy(ctx, 1, nil); !errors.Is(err, ErrToolPolicySourceChanged) {
		t.Fatalf("a changed source was adopted through the alias: %v", err)
	}
}

// An alias that is retargeted after Open does not make the Engine read the new target's file: the
// policy stays the one of the workspace the Engine's state is bound to.
func TestToolPolicyIgnoresAnAliasRetargetedAfterOpen(t *testing.T) {
	_, alias := aliasedWorkspace(t)
	other := t.TempDir()
	writeLegacyPermissions(t, other, `{"disabled":[]}`)
	ctx := context.Background()
	engine := openPolicyEngine(t, alias)
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, alias); err != nil {
		t.Fatal(err)
	}
	policy, err := engine.ToolPolicy(ctx)
	if err != nil || !equalStrings(policy.DisabledToolIDs, []string{"write_file"}) {
		t.Fatalf("retargeted alias changed the policy: %+v %v", policy, err)
	}
}

// The file and its directory keep their own constraints when the workspace is reached through an
// alias: a symlinked .lumencortex or permission file is refused, never followed.
func TestToolPolicyAliasStillRefusesSymlinkedPolicyDirectoryOrFile(t *testing.T) {
	ctx := context.Background()
	outside := t.TempDir()
	writeLegacyPermissions(t, outside, desktopPermissions)
	cases := map[string]func(t *testing.T, real string){
		"directory": func(t *testing.T, real string) {
			if err := os.Symlink(filepath.Join(outside, ".lumencortex"), filepath.Join(real, ".lumencortex")); err != nil {
				t.Fatal(err)
			}
		},
		"file": func(t *testing.T, real string) {
			if err := os.MkdirAll(filepath.Join(real, ".lumencortex"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(outside, ".lumencortex", "tool-permissions.json"), filepath.Join(real, ".lumencortex", "tool-permissions.json")); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			real := t.TempDir()
			alias := filepath.Join(t.TempDir(), "alias")
			if err := os.Symlink(real, alias); err != nil {
				t.Fatal(err)
			}
			setup(t, real)
			for _, ws := range []string{real, alias} {
				engine := openPolicyEngine(t, ws)
				if _, err := engine.ToolPolicy(ctx); !errors.Is(err, ErrToolPolicyUnavailable) {
					t.Fatalf("%s through %s accepted: %v", name, ws, err)
				}
				if _, err := engine.PrepareToolPolicy(ctx, 0, nil); !errors.Is(err, ErrToolPolicyUnavailable) {
					t.Fatalf("mutation through %s accepted a symlinked %s: %v", ws, name, err)
				}
			}
		})
	}
}

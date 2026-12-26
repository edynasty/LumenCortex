package runtime

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/toolset"
)

func TestConfiguredDebugTrustAndAuthority(t *testing.T) {
	for _, tc := range []struct {
		name, mode                           string
		trusted, requested, manager, granted bool
	}{
		{"unset", "", true, true, false, false},
		{"off", "off", true, true, false, false},
		{"untrusted always", "always", false, false, false, false},
		{"untrusted request", "on-demand", false, true, false, false},
		{"waiting for request", "on-demand", true, false, true, false},
		{"explicit request", "on-demand", true, true, true, true},
		{"automatic", "always", true, false, true, true},
		{"auto discovery only", "auto", true, false, true, false},
		{"auto request", "auto", true, true, true, true},
		{"untrusted auto", "auto", false, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eff := config.Effective{Trusted: tc.trusted, Features: config.Features{DAP: tc.mode}, DAP: config.DAP{AllowAttach: true}}
			opts := ConfiguredDebug(eff)
			if (opts != nil) != tc.manager || (opts != nil && !opts.Discover) {
				t.Fatalf("unexpected adapter discovery: %+v", opts)
			}
			want := DebugGrant{Enabled: tc.granted, AllowAttach: tc.granted, AllowEvaluate: tc.granted}
			if got := ConfiguredDebugGrant(eff, tc.requested); got != want {
				t.Fatalf("grant = %+v, want %+v", got, want)
			}
			eff.DAP.AllowEvaluate = new(bool)
			want.AllowEvaluate = false
			if got := ConfiguredDebugGrant(eff, tc.requested); got != want {
				t.Fatalf("explicit evaluate denial: grant = %+v, want %+v", got, want)
			}
		})
	}
}

func TestConfiguredDebugSessionAvailabilityAndRevocation(t *testing.T) {
	ctx := t.Context()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	useGlobalConfig(t, modelConfig(`"trustedWorkspaces":[`+quoteJSON(root)+`], "features":{"dap":"on-demand"},
		"dap":{"discover":false,"allowEvaluate":true,"maxSessions":2,"lifetimeSeconds":60,
		"adapters":[{"id":"local","language":"go","command":`+quoteJSON(exe)+`,"launch":{"mode":"exec"}}]}`))
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	eff := cfg.Effective()
	opts := ConfiguredDebug(eff)
	if opts == nil || opts.Discover || opts.MaxSessions != 2 || opts.LifetimeSeconds != 60 {
		t.Fatalf("unexpected manager configuration: %+v", opts)
	}
	e, err := Open(Options{Workspace: root, Debug: opts})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if adapters := e.DebugAdapters(); len(adapters) != 1 || adapters[0].ID != "local" || !adapters[0].Available || adapters[0].Command != "" || adapters[0].Launch != nil {
		t.Fatalf("expected one available adapter without host settings, got %+v", adapters)
	}
	s := newTestSession(t, e, "debug a program")
	checkCatalog := func(id, policy string, want bool) {
		t.Helper()
		view, err := e.EffectivePrompt(ctx, EffectivePromptRequest{SessionID: id, Policy: policy})
		if err != nil {
			t.Fatal(err)
		}
		for _, tool := range view.Tools {
			if tool.Name == "debug_start" && tool.Included {
				if !want {
					t.Fatalf("unexpected debug_start for session %s, policy %s", id, policy)
				}
				return
			}
		}
		if want {
			t.Fatal("granted full-policy session lacks debug_start")
		}
	}
	checkCatalog(s.ID, toolset.PolicyFull, false)
	grant := ConfiguredDebugGrant(eff, true)
	if grant != (DebugGrant{Enabled: true, AllowEvaluate: true}) {
		t.Fatalf("unexpected on-demand authority: %+v", grant)
	}
	if err := e.SetDebugGrant(ctx, s.ID, grant); err != nil {
		t.Fatal(err)
	}
	checkCatalog(s.ID, toolset.PolicyFull, true)
	checkCatalog(s.ID, toolset.PolicyWorkspace, false)
	checkCatalog(newTestSession(t, e, "another session").ID, toolset.PolicyFull, false)
	bound, err := e.assembleTools(ctx, toolPlan{cfg: cfg, workspace: root, sessionID: s.ID, runID: "run", policy: toolset.PolicyFull, trusted: eff.Trusted})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.SetDebugGrant(ctx, s.ID, DebugGrant{}); err != nil {
		t.Fatal(err)
	}
	checkCatalog(s.ID, toolset.PolicyFull, false)
	// A tool already advertised to the model must also lose its authority.
	_, err = bound.Execute(ctx, "debug_start", map[string]any{"adapter_id": "local", "program": "fixture"}, nil)
	if !errors.Is(err, ErrDebugDisabled) {
		t.Fatalf("stale debug_start after revocation: %v", err)
	}
}

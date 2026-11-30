package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// Exercise the public Host operation on a real interrupted execution child. No
// edited launch contract, hand-built recovery receipt, or bypass of worktree checks.
func TestHostResumeExecutionPolicy(t *testing.T) {
	ctx := context.Background()
	initial := catalogWithAgents(delegationAgents)
	narrowed := strings.Replace(initial, `"policy": "workspace"`, `"policy": "read-only"`, 1)
	for _, tc := range []struct {
		name, config string
		refuse       bool
	}{
		{"narrowed_delegate", narrowed, false},
		{"unchanged_after_cognition_enable", initial, false},
		{"delegation_withdrawn", strings.Replace(narrowed, `"fixer": {"use": "delegation"`, `"fixer": {"use": "conversation"`, 1), true},
		{"pinned_agent_removed", strings.Replace(narrowed, `"fixer":`, `"replacement":`, 1), true},
		{"role_replaced", strings.Replace(narrowed, `"Fixes one failing test."`, `"Fixes one failing test.", "instructions":"different role"`, 1), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useGlobalConfig(t, initial)
			root := t.TempDir()
			initGitRepo(t, root)
			e, s := openTaskEngine(t, root)
			defer func() { s.Close(); _ = e.Close() }()
			parent := newParentSession(t, e, &recordingProvider{})
			var original protocol.ProviderRequest
			bindRef(e, "b62", &exitProvider{fn: func(_ context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				original = req
				return toolCallResponse("first", "list_dir", `{"path":"."}`), nil
			}})
			task, err := s.startExecutionTask(ctx, parent, "inventory without side effects", "", "fixer", AgentOptions{MaxSteps: 1})
			if err != nil {
				t.Fatal(err)
			}
			id := task.SessionID
			waitInactive(t, s, id)
			row, err := e.store.Get(ctx, id)
			if err != nil || row.Status != "interrupted" || row.AgentID != "fixer" || !hasTool(original, "write_file") {
				t.Fatalf("first execution %s %s: %v", row.Status, row.AgentID, err)
			}
			before, err := e.store.ChildLaunch(ctx, id)
			if err != nil || before == nil || before.CognitionCeiling || before.Policy != config.PolicyWorkspace {
				t.Fatalf("initial contract %+v: %v", before, err)
			}
			c := ChildRecoveryCommand{CommandID: "continue", Action: ChildResume, ChildID: id, ParentID: parent, RunID: row.CurrentRunID, Epoch: row.RunEpoch}
			s.Close()
			if err := e.Close(); err != nil {
				t.Fatal(err)
			}
			dir, err := config.GlobalDir()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(tc.config), 0600); err != nil {
				t.Fatal(err)
			}
			e, s = openTaskEngine(t, root)
			if err := e.EnableCognition(ctx); err != nil {
				t.Fatal(err)
			}
			provider := &recordingProvider{final: "inventory complete"}
			bindRef(e, "b62", provider)
			recovered, err := s.RecoverNativeChild(ctx, c)
			if tc.refuse {
				want := ErrChildLaunchContract
				if tc.name == "pinned_agent_removed" {
					want = agent.ErrAgentNotInCatalog
				}
				if !errors.Is(err, want) {
					t.Fatalf("expected %v, got %v", want, err)
				}
				unchanged, getErr := e.store.Get(ctx, id)
				if getErr != nil || unchanged.RunEpoch != row.RunEpoch || len(provider.requests) != 0 || len(envelopeRows(t, e, id)) != 1 {
					t.Fatalf("refusal advanced run or sent request: %+v %v", unchanged, getErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			waitInactive(t, s, id)
			current, err := e.store.Get(ctx, id)
			if err != nil || current.AgentID != before.Agent || current.ModelRef != before.Model || current.CurrentRunID != recovered.RunID {
				t.Fatalf("changed execution identity: agent %q, model %q, run %q: %v", current.AgentID, current.ModelRef, current.CurrentRunID, err)
			}
			if recovered.SessionID != id || recovered.Epoch != row.RunEpoch+1 || recovered.RunID == row.CurrentRunID || len(provider.requests) != 1 {
				t.Fatalf("resume %+v calls=%d", recovered, len(provider.requests))
			}
			req := provider.requests[0]
			if !slices.Equal(systemContents(original.Messages), systemContents(req.Messages)) || !hasTool(req, "read_file") {
				t.Fatal("role changed or read capability lost")
			}
			if on, err := e.store.ChildCognitionCeiling(ctx, id); err != nil || on {
				t.Fatalf("new executed cognition=%t %v", on, err)
			}
			for _, name := range postureCognitiveTools {
				if hasTool(req, name) {
					t.Fatalf("global enable added %s", name)
				}
			}
			after, err := e.store.ChildLaunch(ctx, id)
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("immutable contract changed")
			}
			for _, spec := range req.Tools {
				if !slices.Contains(before.Tools, spec.Name) {
					t.Fatalf("replacement capability %s", spec.Name)
				}
			}
			if tc.name == "narrowed_delegate" {
				for _, spec := range req.Tools {
					if spec.MutatesWorkspace || spec.Permission == "write" || spec.Permission == "exec" {
						t.Fatalf("non-read-only tool %s %q", spec.Name, spec.Permission)
					}
				}
				if hasTool(req, "write_file") {
					t.Fatal("workspace write retained")
				}
				notice := checkRemovedToolNotice(t, req, before.Tools)
				var copies int
				if err := e.store.EachMessageFrom(ctx, id, 0, func(r session.Message) error {
					var m protocol.Message
					if err := json.Unmarshal(r.JSON, &m); err != nil {
						return err
					}
					if m.Origin == protocol.OriginRuntimeNotice && m.Content == notice {
						copies++
					}
					return nil
				}); err != nil || copies != 1 {
					t.Fatalf("durable policy notices=%d %v", copies, err)
				}
				env, err := e.store.LastMainRequest(ctx, id)
				if err != nil || env == nil || env.RunID != recovered.RunID || !slices.Contains(env.Refs, "origin:runtime_notice") {
					t.Fatalf("missing E4 receipt: %+v %v", env, err)
				}
			}
		})
	}
}

// Compare notice names against the frozen contract and the actual provider request,
// not against a separate prediction of what the tool registry should have removed.
func checkRemovedToolNotice(t *testing.T, req protocol.ProviderRequest, reserved []string) string {
	t.Helper()
	var want []string
	for _, name := range reserved {
		if !hasTool(req, name) {
			want = append(want, name)
		}
	}
	for _, m := range req.Messages {
		header, raw, ok := strings.Cut(m.Content, "\n")
		if !ok || m.Origin != protocol.OriginRuntimeNotice || !strings.HasPrefix(header, "[runtime] Recovery evidence:") {
			continue
		}
		var data struct {
			Removed []string `json:"removedTools"`
			More    int      `json:"omittedTools"`
		}
		if err := json.Unmarshal([]byte(raw), &data); err != nil {
			t.Fatal(err)
		}
		if len(data.Removed) == 0 {
			continue
		}
		if !slices.Equal(data.Removed, want) || data.More != 0 || !strings.Contains(header, "not authorization") {
			t.Fatalf("removed tools %v (+%d), want %v; header %q", data.Removed, data.More, want, header)
		}
		return m.Content
	}
	t.Fatalf("no durable recovery notice listing removed tools %v", want)
	return ""
}

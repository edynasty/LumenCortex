package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/commandeffect"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/skills"
	"github.com/edynasty/LumenCortex/runtime"
)

func v17ESession(t *testing.T, f *p4Fixture) hostapi.Scope {
	t.Helper()
	s, err := f.engine.NewSession(context.Background(), runtime.SessionOptions{Goal: "private-user-row"})
	if err != nil {
		t.Fatal(err)
	}
	scope := f.scope()
	scope.SessionID = s.ID
	return scope
}

func TestV17ExecutionRunShell(t *testing.T) {
	f := newP4Fixture(t, true)
	r := hostapi.ExecutionRunShellRequest{Scope: v17ESession(t, f), AttachmentID: f.attachment, Command: `printf x >> marker; printf 'fixture-out'; printf 'fixture-err' >&2; exit 7`}
	call := func() hostapi.ExecutionRunShellView {
		t.Helper()
		raw, err := v17Call(t, f, hostapi.MethodExecutionRunShell, "shell-fixture", r)
		if err != nil {
			t.Fatal(err)
		}
		var v hostapi.ExecutionRunShellView
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	first := call()
	if first.ExitCode != 7 || first.Cancelled || first.Stdout == nil || first.Stderr == nil || first.Stdout.Text != "fixture-out" || first.Stderr.Text != "fixture-err" {
		t.Fatalf("missing command result: %+v", first)
	}
	replay := call()
	if replay.ExitCode != 7 || replay.Stdout != nil || replay.Stderr != nil {
		t.Fatalf("replayed streams or lost exit: %+v", replay)
	}
	if b, err := os.ReadFile(filepath.Join(f.ws, "marker")); err != nil || string(b) != "x" {
		t.Fatalf("effect count: %q, %v", b, err)
	}
	for _, cmd := range []string{" \n", "bad\x00command", strings.Repeat("x", (32<<10)+1)} {
		r.Command = cmd
		if _, err := v17Call(t, f, hostapi.MethodExecutionRunShell, "bad-shell", r); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
			t.Fatalf("invalid command: %v", err)
		}
	}
}

func TestV17ShellPolicyAndCancellation(t *testing.T) {
	f := newP4Fixture(t, true)
	r := &hostapi.ExecutionRunShellRequest{Scope: v17ESession(t, f), AttachmentID: f.attachment, Command: "printf ready; while :; do :; done"}
	h := &callEnv{WorkspaceFacade: f.facade, cc: f.cc("shell-cancel")}
	h.cc.HostAPIMinor = 7
	deadline, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	ctx, cancel := context.WithCancel(deadline)
	defer cancel()
	tracked, started := commandeffect.Track(ctx)
	h.cc.IntentAuthority.Policy = hostapi.PolicyReadOnly
	if _, err := handleV17E(tracked, h, r); hostapi.CodeOf(err) != hostapi.CodePermissionDenied || started.Load() {
		t.Fatalf("read-only shell: %v", err)
	}
	h.cc.IntentAuthority.Policy = hostapi.PolicyWorkspace
	events, unsubscribe := f.engine.Events(32)
	defer unsubscribe()
	done := make(chan error, 1)
	go func() { _, err := handleV17E(tracked, h, r); done <- err }()
	for {
		select {
		case event := <-events:
			if event.SessionID == r.Scope.SessionID && event.Type == "tool.output" {
				cancel()
			}
		case err := <-done:
			if !started.Load() || hostapi.CodeOf(err) != hostapi.CodeCancelled {
				t.Fatalf("spawn/cancel: started=%t err=%v", started.Load(), err)
			}
			return
		case <-deadline.Done():
			cancel()
			t.Fatalf("shell did not stop on cancellation: %v", <-done)
		}
	}
}

func TestV17ShellOutputBoundary(t *testing.T) {
	partial := v17ShellStream(runtime.StreamSnapshot{Head: []byte("abcde"), Tail: []byte("defgh"), Total: 8})
	if partial.Text != "abcdefgh" || partial.Total != 8 || partial.Truncated {
		t.Fatalf("overlapping prefix and suffix: %+v", partial)
	}
	const prefix, suffix = "ok sk-live-abc", "defghijklmnopqrstuvwxyz0123456789"
	split := v17ShellStream(runtime.StreamSnapshot{Head: []byte(prefix), Tail: []byte(suffix), Total: int64(len(prefix) + len(suffix))})
	if strings.Contains(split.Text, "abcdefghijklmnopqrstuvwxyz") || !strings.Contains(split.Text, "ok") {
		t.Fatal("split secret was not masked")
	}
	huge := v17ShellStream(runtime.StreamSnapshot{Head: []byte(strings.Repeat("界", 12000)), Total: 36000})
	if !huge.Truncated || huge.Total != 36000 || len(huge.Text) > 32<<10 || !utf8.ValidString(huge.Text) {
		t.Fatal("invalid stream bounds")
	}
}

func TestV17WriteLeasesList(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx := context.Background()
	req := hostapi.FilesWriteLeasesListRequest{Scope: f.scope(), AttachmentID: f.attachment}
	list := func() []hostapi.FilesWriteLeaseView {
		t.Helper()
		raw, err := v17Call(t, f, hostapi.MethodFilesWriteLeasesList, "", req)
		if err != nil {
			t.Fatal(err)
		}
		var out hostapi.FilesWriteLeasesListView
		if err := json.Unmarshal(raw, &out); err != nil || out.Leases == nil || strings.Contains(string(raw), f.ws) {
			t.Fatalf("bad lease projection: %v", err)
		}
		return out.Leases
	}
	lease := runtime.WriteLeaseRequest{Path: "main.go", Holder: "fixture-session"}
	got, err := f.engine.AcquireWriteLease(ctx, lease)
	if err != nil {
		t.Fatal(err)
	}
	current := list()
	if len(current) != 1 || current[0].Target != "main.go" || current[0].Holder != lease.Holder || current[0].ID != got.ID || !current[0].Expires.Equal(got.Expires) {
		t.Fatalf("leases: %+v", current)
	}
	if err := f.engine.ReleaseWriteLease(ctx, lease); err != nil {
		t.Fatal(err)
	}
	if len(list()) != 0 {
		t.Fatal("released lease remained visible")
	}
}

func TestV17SessionToolOutputs(t *testing.T) {
	f := newP4Fixture(t, true)
	req := hostapi.SessionToolOutputsRequest{Scope: v17ESession(t, f), AttachmentID: f.attachment, Limit: 40}
	store, err := session.Open(f.engine.StateInfo().Path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, m := range []struct{ role, name, content string }{
		{"assistant", "", "private-assistant"},
		{"tool", "debug_start", `{"token":"private-token","reasoning":"private-nested"}`},
		{"tool", "debug_continue", `{"error":"debug control epoch is stale","details":"private-detail"}`},
		{"assistant", "", "private-final"},
	} {
		if _, err := store.AppendMessage(context.Background(), req.Scope.SessionID, m.role, map[string]string{"role": m.role, "name": m.name, "content": m.content, "reasoning": "private-extra"}); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := v17Call(t, f, hostapi.MethodSessionToolOutputs, "", req)
	if err != nil {
		t.Fatal(err)
	}
	var v hostapi.SessionToolOutputsView
	if err := json.Unmarshal(raw, &v); err != nil || len(v.Outputs) != 2 || v.Outputs[0].Role != "tool" || v.Outputs[1].Role != "tool" || v.Outputs[1].JSON.Content != "debug control epoch is stale" || strings.Contains(string(raw), "private-") || strings.Contains(string(raw), "reasoning") {
		t.Fatalf("unsafe or incomplete tool summary: %v", err)
	}
	req.Limit = 1
	raw, err = v17Call(t, f, hostapi.MethodSessionToolOutputs, "", req)
	if err != nil || json.Unmarshal(raw, &v) != nil || len(v.Outputs) != 0 {
		t.Fatalf("limit applied after filtering: %v", err)
	}
	for _, n := range []int{0, 101} {
		req.Limit = n
		if _, err := v17Call(t, f, hostapi.MethodSessionToolOutputs, "", req); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
			t.Fatalf("limit %d: %v", n, err)
		}
	}
	hidden := v17ToolOutputs([]runtime.Message{{Role: "tool", Withheld: true, JSON: json.RawMessage(`{"role":"tool","name":"debug_start"}`)}, {Role: "tool", JSON: json.RawMessage(`{"role":"assistant"}`)}})
	if len(hidden.Outputs) != 0 {
		t.Fatal("withheld or inconsistent tool row exposed")
	}
}

func TestV17ConfiguredSkillCannotBeEnabled(t *testing.T) {
	f := newP4Fixture(t, true)
	if err := f.engine.SaveSkill(skills.ScopeProject, "locked", "project instructions"); err != nil {
		t.Fatal(err)
	}
	if err := f.engine.SetSkillEnabled(skills.ScopeProject, "locked", false); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.ws, "lumencortex.yaml")
	if err := os.WriteFile(path, []byte("skills: {disabled: [locked]}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	r := hostapi.SkillsSetEnabledRequest{Scope: f.scope(), AttachmentID: f.attachment, SkillScope: "workspace", ID: "locked", Enabled: true}
	if _, err := v17Call(t, f, hostapi.MethodSkillsSetEnabled, "blocked-enable", r); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("expected configuration refusal: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	items, err := f.engine.Skills(skills.ScopeProject)
	if err != nil || len(items) != 1 || items[0].ID != r.ID || items[0].Enabled {
		t.Fatalf("refusal left a latent enable: %+v, %v", items, err)
	}
}

func TestV17WorkspaceSkills(t *testing.T) {
	f := newP4Fixture(t, true)
	r := hostapi.SkillsSaveRequest{Scope: f.scope(), AttachmentID: f.attachment, SkillScope: "workspace", ID: "fixture", Content: "---\ndescription: Local fixture\n---\nprivate-skill-body"}
	check := func(method, id, status string, req any) {
		t.Helper()
		raw, err := v17Call(t, f, method, id, req)
		if err != nil {
			t.Fatal(err)
		}
		var out hostapi.SkillMutationView
		if err := json.Unmarshal(raw, &out); err != nil || out.Status != status || strings.Contains(string(raw), "private-skill-body") {
			t.Fatalf("%s: %v, status %q", method, err, out.Status)
		}
	}
	check(hostapi.MethodSkillsSave, "fixture-save", "saved", r)
	if body, err := f.engine.SkillContent(skills.ScopeProject, r.ID); err != nil || body != r.Content {
		t.Fatalf("workspace save: %v", err)
	}
	toggle := hostapi.SkillsSetEnabledRequest{Scope: r.Scope, AttachmentID: r.AttachmentID, SkillScope: r.SkillScope, ID: r.ID}
	for _, status := range []string{"disabled", "enabled"} {
		toggle.Enabled = status == "enabled"
		check(hostapi.MethodSkillsSetEnabled, "fixture-"+status, status, toggle)
		items, err := f.engine.Skills(skills.ScopeProject)
		if err != nil || len(items) != 1 || items[0].ID != r.ID || items[0].Enabled != toggle.Enabled {
			t.Fatalf("workspace enablement %s: %v", status, err)
		}
	}
	del := hostapi.SkillsDeleteRequest{Scope: r.Scope, AttachmentID: r.AttachmentID, SkillScope: r.SkillScope, ID: r.ID}
	check(hostapi.MethodSkillsDelete, "fixture-delete", "deleted", del)
	check(hostapi.MethodSkillsSave, "fixture-save", "saved", r)
	if _, err := f.engine.SkillContent(skills.ScopeProject, r.ID); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("replay recreated removed skill: %v", err)
	}
	if _, err := v17Call(t, f, hostapi.MethodSkillsDelete, "fixture-missing", del); hostapi.CodeOf(err) != hostapi.CodeNotFound {
		t.Fatalf("missing skill: %v", err)
	}
	for _, id := range []string{".", "..", ".hidden", "../other", "bad/id", strings.Repeat("x", 65)} {
		r.ID = id
		if _, err := v17Call(t, f, hostapi.MethodSkillsSave, "invalid-skill", r); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
			t.Fatalf("skill %q: %v", id, err)
		}
	}
	if _, err := v17Call(t, f, hostapi.MethodSkillsSetEnabled, "fixture-missing-toggle", toggle); hostapi.CodeOf(err) != hostapi.CodeNotFound {
		t.Fatalf("unknown enablement: %v", err)
	}
	toggle.SkillScope = "project"
	if _, err := v17Call(t, f, hostapi.MethodSkillsSetEnabled, "invalid-scope", toggle); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("internal scope: %v", err)
	}
}

func TestV17SkillPartialDeletion(t *testing.T) {
	f := newP4Fixture(t, true)
	if err := f.engine.SaveSkill(skills.ScopeProject, "fixture", "fixture"); err != nil {
		t.Fatal(err)
	}
	// Compact input fits, but its pretty-printed replacement exceeds the
	// registry's state limit after SKILL.md has already been removed.
	state := make(map[string]any)
	for i := range 2200 {
		state[fmt.Sprint(i)] = map[string]bool{"enabled": true}
	}
	raw, err := json.Marshal(map[string]any{"skills": state})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.ws, ".lumencortex", "skills-state.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	r := hostapi.SkillsDeleteRequest{Scope: f.scope(), AttachmentID: f.attachment, SkillScope: "workspace", ID: "fixture"}
	if _, err := v17Call(t, f, hostapi.MethodSkillsDelete, "partial-delete", r); hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
		t.Fatalf("partial delete: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.ws, ".lumencortex", "skills", "fixture", "SKILL.md")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("deletion did not reach the file: %v", err)
	}
}

func TestV17SkillRejectsRedirectedRoot(t *testing.T) {
	f := newP4Fixture(t, true)
	outside := t.TempDir()
	parent := filepath.Join(f.ws, ".lumencortex")
	if err := os.MkdirAll(parent, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(parent, "skills")); err != nil {
		t.Fatal(err)
	}
	r := hostapi.SkillsSaveRequest{Scope: f.scope(), AttachmentID: f.attachment, SkillScope: "workspace", ID: "fixture", Content: "fixture"}
	if _, err := v17Call(t, f, hostapi.MethodSkillsSave, "redirected-save", r); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("redirected write: %v", err)
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Fatalf("outside directory changed: %v", err)
	}
}

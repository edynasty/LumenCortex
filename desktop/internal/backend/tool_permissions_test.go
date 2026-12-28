package backend

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

// DT-04c: the permissions pane reads and writes Core's workspace tool policy through the Host
// (tools.policy.get / tools.policy.update). Core is the only writer; Desktop no longer writes
// .lumencortex/tool-permissions.json.

func TestToolPermissionsGlobalWithoutWorkspaceAndLayerIsolation(t *testing.T) {
	f := newDaemonFixture(t)
	r := f.r
	initial, err := r.ToolPermissions()
	if err != nil || initial.Scope != "global" || initial.GlobalDisabled == nil || initial.Disabled == nil {
		t.Fatalf("Welcome policy: %+v, %v", initial, err)
	}
	if _, err := r.SaveToolPermissions(ToolPermissions{Disabled: []string{"bash"}}); !errors.Is(err, ErrNoWorkspace) {
		t.Fatalf("implicit workspace save: %v", err)
	}
	initial.Disabled = []string{"shell", "bash"}
	global, err := r.SaveToolPermissions(initial)
	if err != nil || global.GlobalDigest == initial.GlobalDigest || !slices.Equal(global.GlobalDisabled, []string{"bash"}) || !slices.Equal(global.Disabled, global.GlobalDisabled) {
		t.Fatalf("saved global policy: %+v, %v", global, err)
	}
	if _, err := r.SaveToolPermissions(initial); hostCode(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("stale global edit: %v", err)
	}
	f.open(t)
	initialProject, err := r.ToolPermissions()
	if err != nil || initialProject.AttachmentID == "" {
		t.Fatalf("missing workspace policy attachment: %+v, %v", initialProject, err)
	}
	initialProject.Disabled = []string{"write_file"}
	project, err := r.SaveToolPermissions(initialProject)
	if err != nil || project.Scope != "workspace" || project.Revision != 1 || !slices.Equal(project.Disabled, []string{"write_file"}) || !slices.Equal(project.GlobalDisabled, global.GlobalDisabled) {
		t.Fatalf("workspace and global policy were mixed: %+v, %v", project, err)
	}
	global.Disabled = []string{}
	cleared, err := r.SaveToolPermissions(global)
	if err != nil || cleared.Scope != "workspace" || cleared.Revision != project.Revision || !slices.Equal(cleared.Disabled, project.Disabled) || len(cleared.GlobalDisabled) != 0 {
		t.Fatalf("global clear changed workspace policy: %+v, %v", cleared, err)
	}
	if _, err := r.OpenWorkspace(t.Context(), canonicalDir(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SaveToolPermissions(initialProject); !errors.Is(err, ErrWorkspaceChanged) {
		t.Fatalf("stale workspace edit with matching revision zero: %v", err)
	}
	if next, err := r.ToolPermissions(); err != nil || next.Revision != 0 || len(next.Disabled) != 0 {
		t.Fatalf("saved an old workspace edit in a new project: %+v, %v", next, err)
	}
}

func TestToolPermissionsSaveThroughTheHostUnderARevision(t *testing.T) {
	r, _ := openHostRuntime(t)

	initial, err := r.ToolPermissions()
	if err != nil || initial.Revision != 0 || len(initial.Disabled) != 0 || initial.Disabled == nil {
		t.Fatalf("initial=%+v err=%v", initial, err)
	}
	saved, err := r.SaveToolPermissions(ToolPermissions{
		Revision: initial.Revision, Disabled: []string{"shell", "lsp_rename", "shell", "mcp__server__write"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Core canonicalizes ids: "shell" is the command tool's name before ADR-0019, stored as "bash".
	if want := []string{"bash", "lsp_rename", "mcp__server__write"}; !slices.Equal(saved.Disabled, want) || saved.Revision != 1 {
		t.Fatalf("saved=%+v, want %v at revision 1", saved, want)
	}
	if loaded, err := r.ToolPermissions(); err != nil || !slices.Equal(loaded.Disabled, saved.Disabled) || loaded.Revision != 1 {
		t.Fatalf("loaded=%+v err=%v", loaded, err)
	}

	// A save based on a revision that is no longer current writes nothing.
	if _, err := r.SaveToolPermissions(ToolPermissions{Revision: 0, Disabled: []string{}}); hostCode(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("stale revision: err=%v, want PRECONDITION_FAILED", err)
	}
	if loaded, _ := r.ToolPermissions(); loaded.Revision != 1 || len(loaded.Disabled) != 3 {
		t.Fatalf("a refused save changed the policy: %+v", loaded)
	}
	// Re-enabling everything is an empty list, not an omitted one.
	if cleared, err := r.SaveToolPermissions(ToolPermissions{Revision: 1}); err != nil || len(cleared.Disabled) != 0 || cleared.Revision != 2 {
		t.Fatalf("cleared=%+v err=%v", cleared, err)
	}
}

func TestToolPermissionsRejectInvalidAndOversizedLists(t *testing.T) {
	r, _ := openHostRuntime(t)
	if _, err := r.SaveToolPermissions(ToolPermissions{Disabled: []string{"bad tool name"}}); hostCode(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("invalid id: err=%v, want INVALID_ARGUMENT", err)
	}
	values := make([]string, hostapi.MaxToolPolicyDisabledToolIDs+1)
	for i := range values {
		values[i] = "tool_" + string(rune('a'+i%26)) + string(rune('a'+i/26%26))
	}
	if _, err := r.SaveToolPermissions(ToolPermissions{Disabled: values}); hostCode(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("too many ids: err=%v, want INVALID_ARGUMENT", err)
	}
	if loaded, _ := r.ToolPermissions(); loaded.Revision != 0 {
		t.Fatalf("a refused save wrote a policy: %+v", loaded)
	}
}

// A project that still carries the Desktop file keeps its disabled tools: Core reads the file until
// the first save imports it, and from then on refuses to guess if the file is edited behind it.
func TestToolPermissionsImportTheRetiredDesktopFile(t *testing.T) {
	useCatalogDir(t)
	root := canonicalDir(t)
	legacy := filepath.Join(root, ".lumencortex", "tool-permissions.json")
	writeFile(t, legacy, `{"disabled":["shell"]}`+"\n")
	r := openRuntime(t, root)

	read, err := r.ToolPermissions()
	if err != nil || !slices.Equal(read.Disabled, []string{"bash"}) || read.LegacyChanged {
		t.Fatalf("legacy read=%+v err=%v", read, err)
	}
	saved, err := r.SaveToolPermissions(ToolPermissions{Revision: read.Revision, Disabled: []string{"shell", "lsp_rename"}})
	if err != nil || saved.Revision != read.Revision+1 {
		t.Fatalf("import save=%+v err=%v", saved, err)
	}
	if got := readFile(t, legacy); got != `{"disabled":["shell"]}`+"\n" {
		t.Fatalf("Desktop rewrote the retired file: %q", got)
	}

	writeFile(t, legacy, `{"disabled":[]}`+"\n")
	changed, err := r.ToolPermissions()
	if err != nil || !changed.LegacyChanged {
		t.Fatalf("an edited retired file is not reported: %+v err=%v", changed, err)
	}
	if _, err := r.SaveToolPermissions(ToolPermissions{Revision: changed.Revision, Disabled: []string{}}); hostCode(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("save over an edited retired file: err=%v, want PRECONDITION_FAILED", err)
	}
	session, err := r.CreateSession(context.Background(), "run while the file is edited")
	if err != nil {
		t.Fatal(err)
	}
	var refusal *StartRefusal
	if _, err := r.StartAgent(context.Background(), session.ID, AgentConfig{Policy: "read-only", MaxSteps: 1}); !errors.As(err, &refusal) ||
		refusal.Reason != hostapi.StartPolicyChanged || refusal.Code != hostapi.CodePreconditionFailed {
		t.Fatalf("Start over an edited retired file: err=%v, want the tool_policy_source_changed refusal", err)
	}
}

// The policy reaches the model: a run started after the save is not offered the disabled tool,
// although Desktop no longer merges the policy into the run's denylist itself.
func TestToolPermissionsApplyToTheNextRun(t *testing.T) {
	var mu sync.Mutex
	var offered [][]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		var request struct {
			Tools []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
		}
		_ = json.Unmarshal(body, &request)
		names := make([]string, 0, len(request.Tools))
		for _, tool := range request.Tools {
			names = append(names, tool.Function.Name)
		}
		mu.Lock()
		offered = append(offered, names)
		mu.Unlock()
		replyText(w, "done")
	}))
	defer server.Close()
	writeTestCatalog(t, useConfigDir(t), server.URL+"/v1", "test/a")
	r := openRuntime(t, canonicalDir(t))
	ctx := context.Background()

	run := func() []string {
		t.Helper()
		session, err := r.CreateSession(ctx, "list the files")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.StartAgent(ctx, session.ID, AgentConfig{Policy: "full", MaxSteps: 1}); err != nil {
			t.Fatal(err)
		}
		waitIdle(t, r, ctx)
		mu.Lock()
		defer mu.Unlock()
		if len(offered) == 0 {
			t.Fatal("the run made no model request")
		}
		return offered[len(offered)-1]
	}

	if before := run(); !slices.Contains(before, "bash") || !slices.Contains(before, "write_file") {
		t.Fatalf("control: a full run is missing bash or write_file: %v", before)
	}
	policy, err := r.ToolPermissions()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.SaveToolPermissions(ToolPermissions{Scope: "global", GlobalDigest: policy.GlobalDigest, Disabled: []string{"write_file"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SaveToolPermissions(ToolPermissions{Disabled: []string{"bash"}}); err != nil {
		t.Fatal(err)
	}
	if after := run(); slices.Contains(after, "bash") || slices.Contains(after, "write_file") || len(after) == 0 {
		t.Fatalf("after disabling bash in the workspace and write_file globally the run is offered %v", after)
	}
}

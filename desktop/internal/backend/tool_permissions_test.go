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

	if before := run(); !slices.Contains(before, "bash") {
		t.Fatalf("control: a full run is offered %v, without bash", before)
	}
	if _, err := r.SaveToolPermissions(ToolPermissions{Disabled: []string{"bash"}}); err != nil {
		t.Fatal(err)
	}
	if after := run(); slices.Contains(after, "bash") || len(after) == 0 {
		t.Fatalf("after disabling bash the run is offered %v", after)
	}
}

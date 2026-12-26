package runtime

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestNativeChildLaunchContractSurvivesReopen(t *testing.T) {
	for _, kind := range []string{RelationSubagent, RelationExecution} {
		t.Run(kind, func(t *testing.T) { checkRecordedChild(t, kind) })
	}
}

func checkRecordedChild(t *testing.T, kind string) {
	deadline := time.Now().UTC().Add(2 * time.Minute)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	t.Cleanup(func() { s.Close(); _ = e.Close() })
	p := &recordingProvider{final: "done"}
	parent := newParentSession(t, e, p)
	const objective = "verify-private-contract-fixture"
	// A full workspace policy can exceed the entire serialized contract budget.
	ids := []string{"find_files"}
	for len(ids) < MaxToolPolicyDisabledToolIDs {
		ids = append(ids, fmt.Sprintf("%0*d", MaxToolPolicyNameBytes, len(ids)))
	}
	if _, err := e.UpdateToolPolicy(ctx, 0, ids); err != nil {
		t.Fatal(err)
	}
	opts := AgentOptions{MaxSteps: 2, MaxToolCallsPerStep: 3, MaxTokens: 123, ToolDenylist: []string{"list_dir", "shell"}, Budget: &config.Budget{MaxModelRequests: 3}}
	var id string
	if kind == RelationExecution {
		task, err := s.startExecutionTask(ctx, parent, objective, "", "", opts)
		if err != nil {
			t.Fatal(err)
		}
		id = task.SessionID
	} else {
		ctrl := subagentController{supervisor: s, parentID: parent, parentOpts: opts}
		node, err := ctrl.Spawn(ctx, objective, "", "")
		if err != nil {
			t.Fatal(err)
		}
		id = node.(SubagentNode).SessionID
	}
	waitInactive(t, s, id)
	if len(p.requests) == 0 {
		t.Fatal("no first request")
	}
	sent := toolNames(p.requests[0])
	slices.Sort(sent)
	s.Close()
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, rs := openTaskEngine(t, root)
	defer reopened.Close()
	defer rs.Close()
	c, err := reopened.store.ChildLaunch(ctx, id)
	if err != nil || c == nil {
		t.Fatalf("contract after reopen = %+v (%v)", c, err)
	}
	if c.Version != 1 || c.ChildID != id || c.ParentID != parent || c.Kind != kind || c.Agent == "" || c.Model != "test/b0" || c.SpawnRef != nil {
		t.Fatalf("contract identity = %+v", c)
	}
	if kind == RelationExecution && (c.Workspace.Kind != RuntimeWorktree || c.Workspace.Owner != id) || kind == RelationSubagent && c.Workspace.Kind != RuntimeLocal || !c.NoDelegation || !c.NoMCP {
		t.Fatalf("contract workspace or grant = %+v", c)
	}
	if c.Deadline == nil || !c.Deadline.Equal(deadline) || c.Budget.MaxModelRequests != 3 || c.MaxSteps != 2 || c.MaxToolCallsPerStep != 3 || c.MaxTokens != 123 || c.AutoCeiling == "" || c.CognitionCeiling {
		t.Fatalf("lost original execution limits or granted legacy parent cognition: %+v", c)
	}
	if !slices.Contains(sent, "use_extension") || !slices.Equal(c.ExtensionMethods, []string{"notebook_list", "notebook_read", "notebook_update"}) {
		t.Fatalf("gateway and its separate method ceiling: sent=%v methods=%v", sent, c.ExtensionMethods)
	}
	if !slices.Equal(sent, c.Tools) || !slices.Contains(sent, "read_file") || slices.Contains(sent, "list_dir") || slices.Contains(sent, "find_files") || slices.Contains(sent, "bash") || !slices.Equal(c.Deny, []string{"bash", "list_dir"}) {
		t.Fatalf("stored vs sent tools: stored=%v sent=%v denied=%v", c.Tools, sent, c.Deny)
	}
	db, err := sql.Open("sqlite3", "file:"+reopened.store.Path()+"?mode=ro&_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var raw string
	if err := db.QueryRowContext(ctx, `SELECT contract_json FROM sessions WHERE id = ?`, id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if c.RouteDigest == "" || strings.Contains(raw, "http://127.0.0.1") || strings.Contains(raw, "baseURL") {
		t.Fatal("stored child route is missing or contains a raw endpoint")
	}
	if strings.Contains(raw, objective) || strings.Contains(raw, explorePrompt) || strings.Contains(raw, strings.Split(workerPrompt, "\n")[0]) {
		t.Fatal("the stored contract carries the objective or raw role")
	}
}

// A native execution child with no recorded basis is refused before any model request or workspace use.
func TestUnverifiedNativeChildCannotStart(t *testing.T) {
	ctx := context.Background()
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	p := &executionRetryProvider{responses: []protocol.ProviderResponse{finalResponse("done")}}
	parent := newParentSession(t, e, p)
	child, err := e.createSession(ctx, SessionOptions{Goal: "unverified child", Metadata: map[string]any{
		session.MetadataKeySubagent: map[string]any{"parentSessionId": parent, "mode": RelationExecution},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.store.AddRelation(ctx, session.Relation{ParentSessionID: parent, ChildSessionID: child.ID, Kind: RelationExecution}); err != nil {
		t.Fatal(err)
	}
	_, err = s.Start(ctx, child.ID, AgentOptions{MaxSteps: 4})
	if !errors.Is(err, ErrChildLaunchContract) || p.requests != 0 {
		t.Fatalf("unverified native child started: err=%v requests=%d", err, p.requests)
	}
	// A host completing an interrupted proposal approval has an internal parent
	// identity, but that is still no replacement for the missing reservation.
	_, err = s.materializeProposedTask(ctx, parent, child.ID, config.AgentWorker, taskstate.Task{
		ID: "old", Bounds: &taskstate.TaskBounds{DeadlineKnown: true, Budget: &config.Budget{}},
	})
	if !errors.Is(err, ErrChildLaunchContract) || p.requests != 0 {
		t.Fatalf("legacy proposal reservation started: err=%v requests=%d", err, p.requests)
	}
}

// A live tool may be available under the read-only policy but absent from the
// original reservation. This checks the actual first request, not a catalog.
func TestFirstChildRequestCannotAddToolsToItsReservation(t *testing.T) {
	for _, allowed := range [][]string{{"read_file"}, {}} {
		t.Run(strings.Join(allowed, "_")+"_reserved", func(t *testing.T) {
			ctx := context.Background()
			root, _ := taskRepo(t)
			e, s := openTaskEngine(t, root)
			defer e.Close()
			defer s.Close()
			p := &recordingProvider{final: "done"}
			parent := newParentSession(t, e, p)
			ctrl := subagentController{supervisor: s, parentID: parent}
			opts := ctrl.childOptions("test/b0", config.AgentExplore)
			edge := session.Relation{Kind: RelationSubagent, ParentSessionID: parent}
			original := opts
			original.ToolAllowlist = allowed
			contract, err := e.snapshotChildLaunch(ctx, edge, config.AgentExplore, original, SessionRuntime{Kind: RuntimeLocal, Path: e.workspace})
			if err != nil {
				t.Fatal(err)
			}
			edge.Launch = contract
			child, err := e.createLinkedSession(ctx, SessionOptions{Goal: "check the reserved tools", Metadata: map[string]any{
				session.MetadataKeySubagent: map[string]any{"parentSessionId": parent, "mode": "read-only"},
			}}, &edge)
			if err != nil {
				t.Fatal(err)
			}
			// A stored relation and contract determine the slot and maximum tools,
			// but neither authorizes a Host to consume this unstarted reservation.
			if _, err := e.RunAgent(ctx, child.ID, AgentOptions{}); !errors.Is(err, ErrChildLaunchContract) {
				t.Fatalf("ordinary synchronous Host consumed a reserved child: %v", err)
			}
			if _, err := s.Start(ctx, child.ID, AgentOptions{}); !errors.Is(err, ErrChildLaunchContract) {
				t.Fatalf("ordinary supervised Host consumed a reserved child: %v", err)
			}
			if _, err := s.Start(ctx, child.ID, opts); err != nil {
				t.Fatal(err)
			}
			waitInactive(t, s, child.ID)
			if len(p.requests) != 1 {
				t.Fatalf("sent %d requests, want the original launch only", len(p.requests))
			}
			if sent := toolNames(p.requests[0]); !slices.Equal(sent, allowed) {
				t.Fatalf("stored ceiling %v, first request offered %v", allowed, sent)
			}
		})
	}
}

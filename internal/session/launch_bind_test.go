package session

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

// A contract written for one child can never be bound to another session: the refused write leaves the other row as it was.
func TestChildLaunchCannotBindAnotherSession(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Create(ctx, Session{ID: "p", Goal: "parent", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Create(ctx, Session{ID: "other", Goal: "other", Status: "created"}); err != nil {
		t.Fatal(err)
	}
	contract := ChildLaunchContract{Version: 1, ChildID: "other", ParentID: "p", Kind: "subagent", Agent: "explore", Model: "test/b62",
		RoleDigest: "sha256:8888888888888888888888888888888888888888888888888888888888888888", RouteDigest: "sha256:7777777777777777777777777777777777777777777777777777777777777777", Policy: "read-only",
		NoDelegation: true, NoMCP: true, Tools: []string{}, AutoCeiling: "high", Workspace: LaunchBinding{Kind: "local", Path: filepath.Join(t.TempDir(), "work")}}
	err = store.CreateChildWithMessage(ctx, Session{ID: "c-new", Goal: "g", Status: "created"}, protocol.Message{Role: "user", Content: "t"},
		Relation{ParentSessionID: "p", ChildSessionID: "c-new", Kind: "subagent", Launch: &contract})
	if err == nil {
		t.Fatal("a contract naming another session was bound to the new child")
	}
	if n := retryInt(t, store, `SELECT contract_version FROM sessions WHERE id = 'other'`); n != 0 {
		t.Fatalf("the unrelated session gained a contract: version %d", n)
	}
	if n := retryInt(t, store, `SELECT count(*) FROM sessions WHERE id = 'c-new'`); n != 0 {
		t.Fatalf("refused bind left the new child: %d", n)
	}
}

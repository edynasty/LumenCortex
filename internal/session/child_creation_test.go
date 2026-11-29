package session

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/protocol"
)

// A child is created with its edge to a live parent in one transaction, and a refused parent leaves no residue.
func TestChildCreationAtomicWithParentAuthority(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	peer, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	gapSession(t, store, "parent", "running", "")
	first := protocol.Message{Role: "user", Content: "task"}
	edge := Relation{ParentSessionID: "parent", ChildSessionID: "child", Kind: "subagent", Metadata: []byte(`{"mode":"read-only"}`)}
	if err := store.CreateChildWithMessage(ctx, Session{ID: "child", Goal: "task", Status: "created"}, first, edge); err != nil {
		t.Fatalf("create child: %v", err)
	}
	if n := retryInt(t, peer, `SELECT count(*) FROM session_relations WHERE child_session_id = 'child' AND parent_session_id = 'parent'`); n != 1 {
		t.Fatalf("edges from the peer handle = %d, want 1", n)
	}
	if n := retryInt(t, peer, `SELECT count(*) FROM session_messages WHERE session_id = 'child'`); n != 1 {
		t.Fatalf("child messages from the peer handle = %d, want 1", n)
	}

	refused := []struct {
		name string
		edge Relation
		want error
		prep func()
	}{
		{"missing parent", Relation{ParentSessionID: "absent", ChildSessionID: "c2", Kind: "subagent"}, ErrNotFound, nil},
		{"empty parent", Relation{ParentSessionID: "", ChildSessionID: "c3", Kind: "subagent"}, nil, nil},
		{"self-related", Relation{ParentSessionID: "c4", ChildSessionID: "c4", Kind: "subagent"}, nil, nil},
		{"fenced parent", Relation{ParentSessionID: "parent", ChildSessionID: "c5", Kind: "subagent"}, ErrFenced, func() {
			if _, err := store.RevokeSession(ctx, "parent", "user_revoked"); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, c := range refused {
		if c.prep != nil {
			c.prep()
		}
		err := store.CreateChildWithMessage(ctx, Session{ID: c.edge.ChildSessionID, Goal: "x", Status: "created"}, first, c.edge)
		if err == nil || (c.want != nil && !errors.Is(err, c.want)) {
			t.Fatalf("%s: err=%v, want %v", c.name, err, c.want)
		}
		if n := retryInt(t, peer, `SELECT count(*) FROM sessions WHERE id = '`+c.edge.ChildSessionID+`'`); n != 0 {
			t.Fatalf("%s left %d session row(s)", c.name, n)
		}
		if n := retryInt(t, peer, `SELECT count(*) FROM session_messages WHERE session_id = '`+c.edge.ChildSessionID+`'`); n != 0 {
			t.Fatalf("%s left %d message row(s)", c.name, n)
		}
		if n := retryInt(t, peer, `SELECT count(*) FROM session_relations WHERE child_session_id = '`+c.edge.ChildSessionID+`'`); n != 0 {
			t.Fatalf("%s left %d edge row(s)", c.name, n)
		}
	}
}

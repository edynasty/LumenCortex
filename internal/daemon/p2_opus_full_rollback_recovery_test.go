//go:build darwin || linux

package daemon

// Evidence for the documented full-local-rollback limit (CORE_P2_REPLAY_CONTINUITY_DESIGN.md §3,
// Opus O04). The limit itself is unchanged: when the workspace DB AND the daemon state are rolled back
// together, no local authority can tell. This test verifies which documented recovery is effective:
// a fresh handshake alone returns the SAME namespace (ineffective); revoking the affected client
// (`lcx-go daemon client revoke`, here through the same store calls with the daemon stopped) and
// registering a new client fences every old command id before any retry.

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func p2oCopyTree(t *testing.T, from, to string) {
	t.Helper()
	_ = os.RemoveAll(to)
	err := filepath.Walk(from, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		dst := filepath.Join(to, rel)
		if info.IsDir() {
			return os.MkdirAll(dst, 0o700)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		src, err := os.Open(p)
		if err != nil {
			return err
		}
		defer src.Close()
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
		if err != nil {
			return err
		}
		defer out.Close()
		_, err = io.Copy(out, src)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestP2OpusFullLocalRollbackDocumentedRecoveryIsEffective(t *testing.T) {
	var e *p2oEnv
	e = p2oNewEnv(t, p2oRealEngine(&e))
	wsState := filepath.Join(e.base, "home", "xdg-state", "lumencortex")
	oldID, tok := e.register(t, "rollback-old", nil)
	ns := e.handshake(t, tok)
	wsID := e.mustOpen(t, tok, ns, "open-1").Workspace.WorkspaceID
	sess, he := e.create(t, tok, wsID, ns, "sess-1")
	if he != nil {
		t.Fatal(he)
	}
	scope := hostapi.Scope{WorkspaceID: wsID, SessionID: sess.SessionID}
	e.stop(t)
	snapD, snapW := filepath.Join(e.base, "snap-d"), filepath.Join(e.base, "snap-w")
	p2oCopyTree(t, e.daemonState, snapD)
	p2oCopyTree(t, wsState, snapW)
	e.start(t)
	e.mustOpen(t, tok, ns, "open-2")
	if _, he := e.startIntent(t, tok, scope, ns, "start-1"); he != nil {
		t.Fatal(he)
	}
	e.settle(t, tok, hostapi.Scope{WorkspaceID: wsID}, ns, "start-1")
	calls := e.qp.calls.Load()

	// Full-authority rollback of BOTH domains.
	e.stop(t)
	p2oCopyTree(t, snapD, e.daemonState)
	p2oCopyTree(t, snapW, wsState)

	// Documented-but-ineffective step: a fresh handshake returns the same namespace.
	e.start(t)
	if again := e.handshake(t, tok); again != ns {
		t.Logf("note: fresh handshake rotated (%s -> %s)", ns, again)
	} else {
		t.Logf("confirmed limit: fresh handshake after full rollback returns the same namespace %s", ns)
	}
	e.stop(t)

	// Effective recovery, offline, exactly the calls of `lcx-go daemon client revoke <id>`.
	store, err := OpenClientStore(e.daemonState, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Revoke(oldID); err != nil {
		t.Fatal(err)
	}
	gs, err := OpenGlobalReceiptStoreForAdmin(context.Background(), e.daemonState)
	if err != nil {
		t.Fatal(err)
	}
	if err := gs.RetireActiveForPrincipal(context.Background(), oldID); err != nil {
		t.Fatal(err)
	}
	_ = gs.Close()

	e.start(t)
	// The revoked client can no longer retry anything.
	if _, he := e.startIntent(t, tok, scope, ns, "start-1"); p2oCode(he) != hostapi.CodeNotAuthenticated {
		t.Fatalf("revoked client retry = %v, want NOT_AUTHENTICATED", he)
	}
	// A newly registered client gets a fresh namespace and cannot replay the old principal's ids.
	_, tokNew := e.register(t, "rollback-new", nil)
	nsNew := e.handshake(t, tokNew)
	if nsNew == ns {
		t.Fatal("new client received the rolled-back namespace")
	}
	e.mustOpen(t, tokNew, nsNew, "open-new")
	if _, he := e.startIntent(t, tokNew, scope, ns, "start-1"); he == nil {
		t.Fatal("replay of the rolled-back command id was admitted")
	}
	if e.qp.calls.Load() != calls {
		t.Fatalf("provider calls %d -> %d: the rolled-back command executed again", calls, e.qp.calls.Load())
	}
}

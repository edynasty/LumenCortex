package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/evalruntime"
)

func TestP4WP3EvalColdReadsAndOptions(t *testing.T) {
	useGlobalConfig(t, boundCatalog("test/b0"))
	ctx := context.Background()
	root := t.TempDir()
	opts := &EvalOptions{Python: "configured", Broker: &evalruntime.BrokerOptions{Socket: filepath.Join(root, "missing"), GrantID: "one-use"}, Boundary: &evalapi.BoundaryContext{JobID: "bound"}}
	e, err := Open(Options{Workspace: root, RepoDir: filepath.Join(root, "state"), Eval: opts})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	owner := newTestSession(t, e, "read only").ID
	opts.Python = "changed"
	opts.Boundary.JobID = "changed"
	opts.Broker.GrantID = "changed"
	snapshot := e.EvalConfiguration()
	if snapshot.Python != "configured" || snapshot.Broker.GrantID != "one-use" || snapshot.Boundary.JobID != "bound" {
		t.Fatal("Open retained caller-owned configuration")
	}
	snapshot.Python = "mutated"
	snapshot.Boundary.JobID = "mutated"
	snapshot.Broker.GrantID = "mutated"
	if got := e.EvalConfiguration(); got.Python != "configured" || got.Broker.GrantID != "one-use" || got.Boundary.JobID != "bound" {
		t.Fatal("configuration view aliases engine options")
	}
	if kernels, err := e.EvalSessions(ctx, owner); err != nil || kernels == nil || len(kernels) != 0 {
		t.Fatalf("cold list: %+v, %v", kernels, err)
	}
	if _, err := e.HostEvalSession(ctx, owner, "absent"); !errors.Is(err, evalapi.ErrNotFound) {
		t.Fatalf("cold lookup: %v", err)
	}
	if _, err := e.EvalInspect(ctx, owner, "absent", evalapi.InspectOptions{}); !errors.Is(err, evalapi.ErrNotFound) {
		t.Fatalf("cold inspect: %v", err)
	}
	if _, err := e.HostExecuteEval(ctx, owner, evalapi.Request{SessionID: "absent", Code: "print(1)"}, 1, func(context.Context) error { return nil }); !errors.Is(err, evalapi.ErrNotFound) {
		t.Fatalf("missing kernel silently initialized broker: %v", err)
	}
	if e.evalManager != nil {
		t.Fatal("cold reads initialized a manager")
	}
	if _, err := os.Stat(filepath.Join(root, "state", "eval")); !os.IsNotExist(err) {
		t.Fatalf("unexpected eval filesystem state: %v", err)
	}
}

// The existing broker Host lacks guarded admission. Even without an explicit
// generation, a host command must not degrade to the ordinary tool path.
type p4EvalRemote struct {
	evalruntime.Host
	kernel evalapi.Session
}

func (r p4EvalRemote) Session(context.Context, string, string) (evalapi.Session, error) {
	return r.kernel, nil
}

func TestP4WP3EvalRemoteFailsClosed(t *testing.T) {
	useGlobalConfig(t, boundCatalog("test/b0"))
	e, err := Open(Options{Workspace: t.TempDir(), Eval: &EvalOptions{Broker: &evalruntime.BrokerOptions{Socket: "no-fallback"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	owner := newTestSession(t, e, "remote").ID
	ctx := context.Background()
	remote := p4EvalRemote{kernel: evalapi.Session{ID: "k", OwnerID: owner, Generation: 1, State: evalapi.StateReady}}
	e.evalMu.Lock()
	e.evalManager = remote
	e.evalMu.Unlock()
	defer func() { e.evalMu.Lock(); e.evalManager = nil; e.evalMu.Unlock() }()
	for _, generation := range []uint64{0, 1} {
		_, err := e.HostExecuteEval(ctx, owner, evalapi.Request{SessionID: "k", Code: "print(42)"}, generation, func(context.Context) error { return nil })
		if !errors.Is(err, evalapi.ErrUnsupportedCapability) {
			t.Fatalf("remote guarded execution: %v", err)
		}
	}
	if _, err := e.EvalInspect(ctx, owner, "k", evalapi.InspectOptions{}); !errors.Is(err, evalapi.ErrUnsupportedCapability) {
		t.Fatalf("remote inspection: %v", err)
	}
	if err := e.EvalRestart(ctx, owner, "k"); !errors.Is(err, evalapi.ErrUnsupportedCapability) {
		t.Fatalf("remote restart: %v", err)
	}
	other := newTestSession(t, e, "not owner").ID
	if _, err := e.HostEvalSession(ctx, other, "k"); !errors.Is(err, evalapi.ErrNotFound) {
		t.Fatalf("an observer may not inspect the heap: %v", err)
	}
}

//go:build darwin || linux

package host

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

func r3SingleSlot(t *testing.T, python string) *p4EvalFixture {
	t.Helper()
	return newP4EvalFixture(t, &runtime.EvalOptions{
		Python: python, JavaScript: filepath.Join(t.TempDir(), "absent-node"),
		Budget: evalapi.Budget{WallSeconds: 30, MaxWorkers: 1},
	})
}

func r3CreateRequest(f *p4EvalFixture, runtimeID string) hostapi.EvalKernelCreateRequest {
	return hostapi.EvalKernelCreateRequest{Scope: f.owner, AttachmentID: f.attachment, RuntimeID: runtimeID}
}

func r3PrivateDir(f *p4EvalFixture) string {
	return filepath.Join(f.engine.StateInfo().Path, "eval-workspaces", f.owner.SessionID)
}

func r3CheckRefusal(t *testing.T, f *p4EvalFixture, runtimeID string, want hostapi.Code) {
	t.Helper()
	dir := r3PrivateDir(f)
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected a fresh session: %v", err)
	}
	req := p4MustJSON(t, r3CreateRequest(f, runtimeID))
	for _, id := range []string{"first", "second"} {
		raw, err := f.facade.Call(context.Background(), f.cc(id), hostapi.MethodEvalKernelCreate, req)
		if len(raw) != 0 || hostapi.CodeOf(err) != want {
			t.Errorf("%s: got %s (%d result bytes), want %s", id, hostapi.CodeOf(err), len(raw), want)
		}
		r2Disposition(t, f, id, want)
		if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: refused create left a private directory: %v", id, err)
		}
	}
}

func TestP4WP3R3EvalCreateRefusal(t *testing.T) {
	for _, id := range []string{"nonexistent", "python"} {
		t.Run(id, func(t *testing.T) {
			f := r3SingleSlot(t, filepath.Join(t.TempDir(), "absent-python"))
			r3CheckRefusal(t, f, id, hostapi.CodeNotFound)
		})
	}
	t.Run("full", func(t *testing.T) {
		f := r3SingleSlot(t, os.Getenv("LCX_TEST_PYTHON"))
		requireP4PythonWorker(t, f)
		var k hostapi.EvalKernelView
		f.call("fill", hostapi.MethodEvalKernelCreate, r3CreateRequest(f, "python"), &k, "")
		other, err := f.engine.NewSession(context.Background(), runtime.SessionOptions{Goal: "second owner"})
		if err != nil {
			t.Fatal(err)
		}
		second := *f
		second.owner.SessionID = other.ID
		r3CheckRefusal(t, &second, "python", hostapi.CodeCapacityExceeded)

		f.call("free", hostapi.MethodEvalKernelLifecycle, hostapi.EvalKernelLifecycleRequest{
			Scope: f.owner, AttachmentID: f.attachment, KernelID: k.KernelID, Action: hostapi.KernelActionClose,
		}, nil, "")
		var recovered hostapi.EvalKernelView
		second.call("retry", hostapi.MethodEvalKernelCreate, r3CreateRequest(&second, "python"), &recovered, "")
		if !recovered.Alive || recovered.KernelID == k.KernelID {
			t.Fatal("second owner could not acquire the released slot")
		}
	})
}

func TestP4WP3R3EvalCreateRecovery(t *testing.T) {
	f := r3SingleSlot(t, os.Getenv("LCX_TEST_PYTHON"))
	requireP4PythonWorker(t, f)
	dir := r3PrivateDir(f)
	req := r3CreateRequest(f, "python")
	// A file in place of the parent prevents preparation. A file in place
	// of the owner directory fails newSession's directory check instead.
	for _, fault := range []struct{ id, path string }{{"parent", filepath.Dir(dir)}, {"owner", dir}} {
		if err := os.MkdirAll(filepath.Dir(fault.path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fault.path, []byte("occupied"), 0600); err != nil {
			t.Fatal(err)
		}
		f.call(fault.id, hostapi.MethodEvalKernelCreate, req, nil, hostapi.CodePreconditionFailed)
		r2Disposition(t, f, fault.id, hostapi.CodePreconditionFailed)
		if err := os.Remove(fault.path); err != nil {
			t.Fatal(err)
		}
	}
	var k hostapi.EvalKernelView
	f.call("recovered", hostapi.MethodEvalKernelCreate, req, &k, "")
	if !k.Alive || k.Generation != "1" {
		t.Fatal("failed preparation or initialization consumed the only slot")
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		t.Fatalf("expected private owner directory after creation: %v", err)
	}
}

func TestP4WP3R3EvalCreatePostEffect(t *testing.T) {
	f := r3SingleSlot(t, os.Getenv("LCX_TEST_PYTHON"))
	requireP4PythonWorker(t, f)
	const method = hostapi.MethodEvalKernelCreate
	// Fail inside the handler after real startup, before executeWP3 can
	// infer success from the return value. Only the effect marker remains.
	err := r2Command(t, f, "late", method, r3CreateRequest(f, "python"), func(ctx context.Context, h *callEnv, raw json.RawMessage) (any, error) {
		if _, err := handlers[method](ctx, h, raw); err != nil {
			t.Fatal(err)
		}
		kernels, err := f.engine.EvalSessions(ctx, f.owner.SessionID)
		if err != nil || len(kernels) != 1 || !kernels[0].Alive() {
			t.Fatalf("kernel was not running at the injected failure: %v", err)
		}
		return nil, hostapi.NewError(hostapi.CodeNotFound, "")
	})
	if hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
		t.Errorf("post-start error: %v", err)
	}
	r2Disposition(t, f, "late", "")
}

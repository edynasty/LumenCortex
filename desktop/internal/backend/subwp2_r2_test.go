package backend

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

// interceptTransport forwards to the real Embedded Host; intercept may answer a call itself.
type interceptTransport struct {
	inner     hostapi.Transport
	intercept func(method string, request json.RawMessage) (json.RawMessage, bool, error)
}

func (t interceptTransport) Call(ctx context.Context, method string, request json.RawMessage) (json.RawMessage, error) {
	if t.intercept != nil {
		if answer, handled, err := t.intercept(method, request); handled {
			return answer, err
		}
	}
	return t.inner.Call(ctx, method, request)
}

func (t interceptTransport) Stream(ctx context.Context, method string, request json.RawMessage) (hostapi.Stream, error) {
	return t.inner.Stream(ctx, method, request)
}

// useInterceptedClient replaces the Runtime's Host client by one dialled over the real Embedded Host
// through intercept, for the rest of the test.
func useInterceptedClient(t *testing.T, r *Runtime, intercept func(string, json.RawMessage) (json.RawMessage, bool, error)) {
	t.Helper()
	client, err := hostclient.Dial(t.Context(), interceptTransport{inner: r.host.embedded.Embedded, intercept: intercept}, hostClientName, HostClientVersion)
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	previous := r.host.client
	r.host.client = client
	r.mu.Unlock()
	t.Cleanup(func() {
		r.mu.Lock()
		r.host.client = previous
		r.mu.Unlock()
	})
}

func recordFinder(t *testing.T) *[]string {
	t.Helper()
	previous := finderOpenHook
	t.Cleanup(func() { finderOpenHook = previous })
	var calls []string
	finderOpenHook = func(_ context.Context, path string, reveal bool) error {
		mode := "open"
		if reveal {
			mode = "reveal"
		}
		calls = append(calls, mode+" "+path)
		return nil
	}
	return &calls
}

// NEON-SUBWP2-F01: the workspace reveal authorizes every target, the root included, on the Host.
func TestRevealInFinderAuthorizesEveryTargetOnTheHost(t *testing.T) {
	useConfigDir(t)
	r, root := openHostRuntime(t)
	ctx := t.Context()
	writeFile(t, filepath.Join(root, "target.txt"), "show\n")
	calls := recordFinder(t)
	workspace := r.WorkspacePath()

	for _, target := range []string{"", ".", "/", "target.txt"} {
		if err := r.RevealInFinder(ctx, target); err != nil {
			t.Fatalf("authorized reveal of %q: %v", target, err)
		}
	}
	want := []string{"open " + workspace, "open " + workspace, "open " + workspace, "reveal " + filepath.Join(workspace, "target.txt")}
	if len(*calls) != len(want) {
		t.Fatalf("Finder calls %v, want %v", *calls, want)
	}
	for i := range want {
		if (*calls)[i] != want[i] {
			t.Fatalf("Finder calls %v, want %v", *calls, want)
		}
	}

	for _, target := range []string{"../secret", "./target.txt", "a//b", "a/../target.txt"} {
		if err := r.RevealInFinder(ctx, target); hostCode(err) != hostapi.CodeInvalidArgument {
			t.Fatalf("reveal of %q: want INVALID_ARGUMENT, got %v", target, err)
		}
	}

	r.host.embedded.SetGrants([]string{hostapi.CapSessionsRead})
	t.Cleanup(func() { r.host.embedded.SetGrants(nil) })
	for _, target := range []string{"", ".", "/", "target.txt"} {
		if err := r.RevealInFinder(ctx, target); hostCode(err) != hostapi.CodePermissionDenied {
			t.Fatalf("revoked reveal of %q: want PERMISSION_DENIED, got %v", target, err)
		}
	}
	if len(*calls) != len(want) {
		t.Fatalf("a refused reveal reached the Finder: %v", (*calls)[len(want):])
	}
}

// NEON-SUBWP2-F01: the root Finder opens is the root the Host authorized. The Runtime lock is held
// across the Host listing, so no workspace switch can land between authorization and the open.
func TestRevealInFinderHoldsTheWorkspaceAcrossAuthorization(t *testing.T) {
	useConfigDir(t)
	r, _ := openHostRuntime(t)
	calls := recordFinder(t)
	locked := false
	useInterceptedClient(t, r, func(method string, _ json.RawMessage) (json.RawMessage, bool, error) {
		if method == hostapi.MethodWP8FilesInventory {
			if r.mu.TryLock() {
				r.mu.Unlock()
			} else {
				locked = true
			}
		}
		return nil, false, nil
	})
	if err := r.RevealInFinder(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	if !locked {
		t.Fatal("the Host authorized the reveal while a workspace switch could take the Runtime lock")
	}
	if len(*calls) != 1 || (*calls)[0] != "open "+r.WorkspacePath() {
		t.Fatalf("Finder calls %v", *calls)
	}
}

// NEON-SUBWP2-N01: a worktrees.inspect answer without the member its kind names is a broken peer,
// refused as INTERNAL instead of dereferenced.
func TestWorktreeInspectWithoutItsMemberIsRefused(t *testing.T) {
	useConfigDir(t)
	r, _ := openHostRuntime(t)
	ctx := t.Context()
	session, err := r.CreateSession(ctx, "inspect")
	if err != nil {
		t.Fatal(err)
	}
	useInterceptedClient(t, r, func(method string, request json.RawMessage) (json.RawMessage, bool, error) {
		if method != hostapi.MethodWP8WorktreesInspect {
			return nil, false, nil
		}
		var req hostapi.WP8WorktreesInspectRequest
		if err := json.Unmarshal(request, &req); err != nil {
			return nil, true, err
		}
		answer, err := json.Marshal(hostapi.WP8WorktreesInspectResponse{Kind: req.Kind})
		return answer, true, err
	})
	checks := map[string]func() error{
		"runtime": func() error { _, err := r.SessionRuntime(ctx, session.ID); return err },
		"inspection": func() error {
			_, err := r.host.worktreeInspection(ctx, session.ID)
			return err
		},
		"conflicts": func() error { _, err := r.WorktreeConflicts(ctx); return err },
		"plan":      func() error { _, err := r.WorktreeHandoffPlan(ctx, session.ID); return err },
	}
	for kind, call := range checks {
		if err := call(); hostCode(err) != hostapi.CodeInternal {
			t.Fatalf("%s without its member: want INTERNAL, got %v", kind, err)
		}
	}
}

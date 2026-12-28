package backend

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/desktop/internal/daemontest"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

// daemonFixture is a daemon-session Runtime over the pinned Core executable (LCX_WAVE0_DAEMON) in a
// private root: its own HOME, daemon runtime and state directories and client identity file. The
// daemon is started by the Runtime itself (daemon ensure), as in production.
type daemonFixture struct {
	r     *Runtime
	ws    string
	root  string
	flags []string
}

// newDaemonFixture skips without LCX_WAVE0_DAEMON. Cleanup closes the Runtime, stops the daemon and
// removes the root.
func newDaemonFixture(t *testing.T) *daemonFixture {
	t.Helper()
	bin := os.Getenv(DaemonBinaryEnv)
	if bin == "" {
		t.Skip("set LCX_WAVE0_DAEMON to the pinned Core executable")
	}
	// macOS limits UDS paths to 104 bytes: keep the root short.
	root, err := daemontest.NewRoot("lcx-w3-")
	if err != nil {
		t.Fatal(err)
	}
	f := &daemonFixture{root: root, ws: filepath.Join(root, "project"),
		flags: []string{"--runtime-dir", filepath.Join(root, "run"), "--state-dir", filepath.Join(root, "state")}}
	if err := os.Mkdir(f.ws, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "user-state"))
	t.Setenv(daemonRuntimeDirEnv, filepath.Join(root, "run"))
	t.Setenv(daemonStateDirEnv, filepath.Join(root, "state"))
	t.Setenv(daemonClientFileEnv, filepath.Join(root, "desktop-client.json"))
	t.Setenv(daemonTokenEnv, "")
	t.Cleanup(func() {
		if f.r != nil {
			_ = f.r.Close()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = exec.CommandContext(ctx, bin, append([]string{"daemon", "stop", "--confirm"}, f.flags...)...).Run()
		_ = os.RemoveAll(root)
	})
	// The fixture owns its daemon root above, so it builds the Runtime with New() rather than
	// newTestRuntime, whose daemontest.Isolate would point the Runtime at another root.
	f.r = New()
	if f.r.daemonInitErr != nil {
		t.Fatalf("daemon session not set up: %v", f.r.daemonInitErr)
	}
	return f
}

// open attaches the fixture workspace.
func (f *daemonFixture) open(t *testing.T) WorkspaceState {
	t.Helper()
	state, err := f.r.OpenWorkspace(context.Background(), f.ws)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

// control is the fixture's daemon control client.
func (f *daemonFixture) control(t *testing.T) *hostclient.Client {
	t.Helper()
	c, _, err := f.r.daemon.client(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// trust marks the fixture workspace trusted through config.trust.set (D-10, WP6 and the 1.6 writes
// require it).
func (f *daemonFixture) trust(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	c := f.control(t)
	f.r.mu.RLock()
	scope := hostapi.Scope{WorkspaceID: f.r.attachment.WorkspaceID}
	f.r.mu.RUnlock()
	view, err := c.ConfigGet(ctx, hostapi.ConfigGetRequest{Scope: &scope})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.ConfigTrustSet(hostclient.WithCommand(ctx, newCommandMeta(c, "fixture-trust")), hostapi.ConfigTrustSetRequest{
		Scope: scope, Trusted: true, ExpectedGlobalDigest: view.GlobalDigest,
	}); err != nil {
		t.Fatal(err)
	}
}

// workspaces lists the daemon's managed workspaces.
func (f *daemonFixture) workspaces(t *testing.T) []hostapi.ManagedWorkspaceView {
	t.Helper()
	c, err := f.cliClient(t)
	if err != nil {
		t.Fatal(err)
	}
	list, err := c.WorkspaceList(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return list.Workspaces
}

// cliClient dials a fresh client with the Desktop identity, independent of the Runtime's connection.
func (f *daemonFixture) cliClient(t *testing.T) (*hostclient.Client, error) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.root, "desktop-client.json"))
	if err != nil {
		return nil, err
	}
	var rec daemonClientRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return nil, err
	}
	tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: filepath.Join(f.root, "run", "daemon.sock"), Token: rec.Token})
	if err != nil {
		return nil, err
	}
	t.Cleanup(tr.Close)
	return hostclient.Dial(context.Background(), tr, "fixture", "0")
}

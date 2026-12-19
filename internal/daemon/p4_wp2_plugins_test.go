//go:build darwin || linux

package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	"github.com/edynasty/LumenCortex/pluginapi"
	"github.com/edynasty/LumenCortex/runtime"
)

// Each Engine receives its own instance. The first keeps a real data callback
// open; the second can stop while the first is still draining.
type p4DaemonPlugin struct {
	toggleTestPlugin
	entered chan struct{}
	release chan struct{}
	stopped chan os.FileInfo
	path    string
}

func (p *p4DaemonPlugin) Manifest() pluginapi.Manifest {
	m := p.toggleTestPlugin.Manifest()
	m.Capabilities = []string{pluginapi.CapabilityDeclarative}
	return m
}

func (p *p4DaemonPlugin) DeclarativeContributions(context.Context) ([]pluginapi.DeclarativeContribution, error) {
	return []pluginapi.DeclarativeContribution{{
		ID: "status", ContributionAPIVersion: 1, RequiredContributionVersion: 1,
		Renderer: "status_list", Actions: []pluginapi.DeclarativeAction{{ID: "read", Kind: "data"}},
	}}, nil
}

func (p *p4DaemonPlugin) DeclarativeData(context.Context, pluginapi.DeclarativeDataRequest) (pluginapi.DeclarativePage, error) {
	close(p.entered)
	<-p.release
	return pluginapi.DeclarativePage{Snapshot: 1, Total: 1, Rows: []map[string]string{{"item": "late"}}}, nil
}

func (*p4DaemonPlugin) DeclarativeAction(context.Context, pluginapi.DeclarativeActionRequest) error {
	return nil
}

func (p *p4DaemonPlugin) Stop(ctx context.Context) error {
	info, err := os.Stat(p.path)
	if err != nil {
		return err
	}
	if p.stops.Add(1) == 1 {
		p.stopped <- info
	}
	return nil
}

func TestP4WP2PluginLifecycleDeclSingleWriter(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const id = "fixture.toggle"
	first, second := &p4DaemonPlugin{}, &p4DaemonPlugin{}
	var firstPath string
	d, base, _ := newTestDaemonWithConfig(t, func(cfg *Config) {
		cfg.OpenEngine = func(ctx context.Context, path string) (*runtime.Engine, error) {
			instance := second
			if path == firstPath {
				instance = first
			}
			return runtime.OpenContext(ctx, runtime.Options{
				Workspace: path, ProviderFactory: cfg.ProviderFactory, Plugins: []pluginapi.Plugin{instance},
			})
		}
	})
	t.Setenv("XDG_CACHE_HOME", filepath.Join(base, "cache"))
	paths := make([]string, 2)
	for i := range paths {
		canonical, err := runtime.CanonicalWorkspacePath(makeWorkspaceDir(t, base, "plugin-"+strconv.Itoa(i)))
		if err != nil {
			t.Fatal(err)
		}
		paths[i] = canonical
	}
	firstPath = paths[0]
	gdir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	trust, err := json.Marshal(map[string]any{"trustedWorkspaces": paths})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gdir, config.FileName), trust, 0o600); err != nil {
		t.Fatal(err)
	}
	stateFile := filepath.Join(gdir, runtime.PluginStateFileName)
	for _, p := range []*p4DaemonPlugin{first, second} {
		p.id, p.path = id, stateFile
		p.entered, p.release, p.stopped = make(chan struct{}), make(chan struct{}), make(chan os.FileInfo, 1)
	}
	unblock := sync.OnceFunc(func() { close(first.release) })
	defer unblock()
	close(second.release)
	var effects atomic.Int32
	d.testPostEffectHook = func(method string) error {
		if method == hostapi.MethodPluginsDesiredUpdate {
			effects.Add(1)
		}
		return nil
	}
	_, token, err := d.Clients().Register(RegisterOptions{
		ClientID: "plugin-owner", PrincipalName: "fixture", WorkspaceScopes: []string{"*"}, Grants: p4IPCGrants(),
	})
	if err != nil {
		t.Fatal(err)
	}
	tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: d.Endpoint().SocketPath, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	client, err := hostclient.Dial(ctx, tr, "p4-plugins", "1")
	if err != nil {
		t.Fatal(err)
	}
	command := func(cid string) context.Context {
		return hostclient.WithCommand(ctx, hostapi.IPCCommandMeta{CommandNamespace: client.Handshake().CommandNamespace, CommandID: cid})
	}
	var targets [2]hostapi.PluginsRuntimeStatusRequest
	status := func(i int) (uint64, hostapi.PluginRuntimeView) {
		t.Helper()
		view, err := client.PluginsRuntimeStatus(ctx, targets[i])
		if err != nil {
			t.Fatal(err)
		}
		observed, err := strconv.ParseUint(view.ObservedGeneration, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range view.Plugins {
			if row.PluginID == id {
				return observed, row
			}
		}
		t.Fatal("missing fixture status")
		return 0, hostapi.PluginRuntimeView{}
	}
	var before [2]uint64
	var initial [2]hostapi.PluginRuntimeView
	for i, path := range paths {
		ws, err := client.WorkspaceOpen(command("open-plugin-"+strconv.Itoa(i)), hostapi.WorkspaceOpenRequest{Path: path, KeepOpen: true})
		if err != nil {
			t.Fatal(err)
		}
		targets[i] = hostapi.PluginsRuntimeStatusRequest{Scope: hostapi.Scope{WorkspaceID: ws.Workspace.WorkspaceID}, AttachmentID: ws.AttachmentID}
		before[i], initial[i] = status(i)
		if initial[i].State != "running" || !initial[i].Enabled || !hostapi.ValidP4Pos(initial[i].InstanceGeneration) {
			t.Fatal("fixture not running at entry")
		}
	}
	if targets[0].Scope == targets[1].Scope || initial[0].InstanceGeneration == initial[1].InstanceGeneration ||
		first.starts.Load() != 1 || second.starts.Load() != 1 {
		t.Fatal("workspaces did not open independent plugin instances")
	}
	if _, err := os.Stat(stateFile); !os.IsNotExist(err) {
		t.Fatal("opening or observing workspaces wrote plugin state")
	}
	req := hostapi.PluginsDeclarativeDataRequest{
		Scope: targets[0].Scope, AttachmentID: targets[0].AttachmentID, PluginID: id,
		PluginInstanceGeneration: initial[0].InstanceGeneration, ContributionID: "status", ActionID: "read",
	}
	dataDone := make(chan error, 1)
	go func() {
		_, err := client.PluginsDeclarativeData(ctx, req)
		dataDone <- err
	}()
	select {
	case <-first.entered:
	case err := <-dataDone:
		t.Fatalf("data call failed before entry: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	prevConfig := d.ConfigGeneration()
	update := func() hostapi.PluginsDesiredUpdateResult {
		t.Helper()
		result, err := client.PluginsDesiredUpdate(command("disable-once"), hostapi.PluginsDesiredUpdateRequest{PluginID: id, Enabled: false})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	off := update()
	if off.Enabled || off.Digest == "" || off.DesiredGeneration != prevConfig+1 || len(off.Workspaces) != 2 {
		t.Fatal("single global write did not reconcile both workspaces")
	}
	for i, target := range targets {
		observed, row := status(i)
		if observed != before[i]+1 || row.Enabled || row.InstanceGeneration == initial[i].InstanceGeneration || row.Failures != 0 {
			t.Fatalf("workspace %d did not independently withdraw the instance: %+v", i, row)
		}
		if i == 0 && (row.State != "draining" || !row.Pending || row.LeasedHandles != 1 || first.stops.Load() != 0) {
			t.Fatalf("lost pending drain: %+v", row)
		}
		if i == 1 && (row.State != "disabled" || row.Pending || row.LeasedHandles != 0 || second.stops.Load() != 1) {
			t.Fatalf("other workspace blocked on first drain: %+v", row)
		}
		if off.Workspaces[0].WorkspaceID != target.Scope.WorkspaceID && off.Workspaces[1].WorkspaceID != target.Scope.WorkspaceID {
			t.Fatal("workspace missing from writer receipt")
		}
	}
	firstWrite := <-second.stopped
	unblock()
	select {
	case err := <-dataDone:
		if hostapi.CodeOf(err) != hostapi.CodeStaleEpoch {
			t.Fatalf("late page was not revoked: %v", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case info := <-first.stopped:
		if !os.SameFile(firstWrite, info) {
			t.Fatal("second reconciliation rewrote the atomic plugins.json file")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	replay := update()
	for i := range targets {
		observed, row := status(i)
		if observed != before[i]+1 || row.State != "disabled" || row.LeasedHandles != 0 || row.Pending {
			t.Fatalf("did not converge, or replay reconciled again: %+v", row)
		}
	}
	info, err := os.Stat(stateFile)
	if err != nil || !os.SameFile(firstWrite, info) || effects.Load() != 1 || d.ConfigGeneration() != prevConfig+1 || replay.Digest != off.Digest {
		t.Fatal("repeated command or status query caused another desired write")
	}
	doc, err := runtime.ReadPluginStateDocument(stateFile)
	if err != nil || doc.Digest != off.Digest || len(doc.Disabled) != 1 || doc.Disabled[0] != id || first.stops.Load() != 1 || second.stops.Load() != 1 {
		t.Fatal("registry observations differ from the sole persisted desired state")
	}
}

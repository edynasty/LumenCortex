package backend

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

func TestDaemonPluginCatalogAndRefusal(t *testing.T) {
	f := newDaemonFixture(t)
	f.open(t)
	f.trust(t)
	ctx := t.Context()
	catalog, err := f.r.PluginDeclarativeCatalog(ctx)
	if err != nil || catalog.Contributions == nil {
		t.Fatalf("read declarative catalog = %#v, %v", catalog, err)
	}
	id := "not-registered"
	control := f.control(t)
	_, want := control.PluginsDesiredUpdate(hostclient.WithCommand(ctx, newCommandMeta(control, "fixture-missing")), hostapi.PluginsDesiredUpdateRequest{PluginID: id})
	got := f.r.SetPluginEnabled(ctx, id, false)
	if hostapi.CodeOf(got) != hostapi.CodeNotFound || !reflect.DeepEqual(got, want) {
		t.Fatalf("plugin refusal = %#v, want unmodified %#v", got, want)
	}
}

func TestDaemonPluginDesiredCAS(t *testing.T) {
	f := newDaemonFixture(t)
	f.open(t)
	f.trust(t)
	ctx := t.Context()
	const id = "omp-import"
	if err := f.r.SetPluginEnabled(ctx, id, false); err != nil {
		t.Fatalf("disable against pristine desired document: %v", err)
	}
	status, err := f.r.Plugins(ctx)
	if err != nil || status.Runtime == nil {
		t.Fatalf("plugin runtime status missing: %#v, %v", status, err)
	}
	var disabled bool
	for _, row := range status.Runtime.Plugins {
		if row.PluginID == id {
			disabled = !row.Enabled && row.State == "disabled" && !row.Pending
		}
	}
	if !disabled {
		t.Fatalf("plugin disable did not converge: %#v", status.Runtime.Plugins)
	}
	if err := f.r.SetPluginEnabled(ctx, id, true); err != nil {
		t.Fatalf("repeat toggle did not use the last successful CAS digest: %v", err)
	}
	f.r.mu.RLock()
	digest := f.r.host.pluginDesired.digest
	f.r.mu.RUnlock()
	control := f.control(t)
	if _, err := control.PluginsDesiredUpdate(hostclient.WithCommand(ctx, newCommandMeta(control, "fixture-external")), hostapi.PluginsDesiredUpdateRequest{
		PluginID: id, Enabled: false, ExpectedDigest: digest,
	}); err != nil {
		t.Fatalf("external desired-state change: %v", err)
	}
	got := f.r.SetPluginEnabled(ctx, id, true)
	herr, ok := hostapi.AsError(got)
	if !ok || herr.Code != hostapi.CodePreconditionFailed || herr.Message != "plugins.json changed concurrently" || len(herr.Details) != 0 {
		t.Fatalf("stale CAS must refuse without a digest or overwrite: %#v", got)
	}
}

type pluginActionOutcomeTransport struct {
	hostapi.Transport
	calls    int
	refusals int
	lost     *hostapi.Error
}

func (tr *pluginActionOutcomeTransport) Call(_ context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
	if method != hostapi.MethodHandshake {
		tr.refusals++
		return nil, errors.New("unexpected action read or resend")
	}
	var capabilities []hostapi.CapabilityStatus
	for _, cap := range hostapi.V16RequiredCapabilities(hostapi.MethodPluginsDeclarativeAction, false, true) {
		capabilities = append(capabilities, hostapi.CapabilityStatus{Name: cap, Supported: true, Available: true, Permitted: true})
	}
	return json.Marshal(hostapi.HandshakeResponse{
		HostAPI: hostapi.APIVersion, Transport: hostapi.TransportDaemon, CommandNamespace: "plugin-test",
		Workspace: hostapi.WorkspaceView{WorkspaceID: "workspace"}, Capabilities: capabilities,
	})
}

func (tr *pluginActionOutcomeTransport) CallWithReceipt(_ context.Context, _ string, _ json.RawMessage) (json.RawMessage, *hostapi.CommandReceipt, error) {
	tr.calls++
	return nil, nil, tr.lost
}

func TestDaemonPluginDeclarativeActionDoesNotResend(t *testing.T) {
	tr := &pluginActionOutcomeTransport{lost: hostapi.NewError(hostapi.CodeOutcomeUnknown, "lost after admission")}
	client, err := hostclient.Dial(t.Context(), tr, "plugin-test", "0")
	if err != nil {
		t.Fatal(err)
	}
	r := &Runtime{daemonRequested: true, daemon: &daemonConn{}, host: &hostAdapter{client: client}, attachment: daemonAttachment{AttachmentID: "attachment"}}
	_, err = r.PluginDeclarativeAction(t.Context(), PluginContributionTarget{
		PluginID: "plugin", PluginInstanceGeneration: "1", ContributionID: "list", ActionID: "clear",
	}, nil)
	if err != tr.lost || tr.calls != 1 || tr.refusals != 0 {
		t.Fatalf("got error %v after %d command(s) and %d extra RPC(s)", err, tr.calls, tr.refusals)
	}
}

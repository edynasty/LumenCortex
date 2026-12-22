package backend

import (
	"context"
	"sync"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

// Core 1.6 supplies the plugin document CAS digest only on successful updates, not on
// catalog or runtime reads. An empty digest authorizes an update only to a pristine store.
type daemonPluginDesired struct {
	mu     sync.Mutex
	digest string
}

func (r *Runtime) daemonSetPluginEnabled(ctx context.Context, id string, enabled bool) error {
	r.mu.RLock()
	h, attachment, err := r.daemonHostLocked()
	r.mu.RUnlock()
	if err != nil {
		return err
	}
	return h.setPluginDesired(ctx, attachment, id, enabled)
}

func (h *hostAdapter) setPluginDesired(ctx context.Context, attachment daemonAttachment, id string, enabled bool) error {
	state := &h.pluginDesired
	state.mu.Lock()
	defer state.mu.Unlock()
	result, err := h.client.PluginsDesiredUpdate(hostclient.WithCommand(ctx, h.command("plugin-desired")), hostapi.PluginsDesiredUpdateRequest{
		PluginID: id, Enabled: enabled, ExpectedDigest: state.digest,
	})
	if err != nil {
		return err
	}
	state.digest = result.Digest
	_, err = h.pluginRuntimeStatus(ctx, attachment)
	return err
}

func (h *hostAdapter) pluginRuntimeStatus(ctx context.Context, attachment daemonAttachment) (hostapi.PluginsRuntimeStatusView, error) {
	return h.client.PluginsRuntimeStatus(ctx, hostapi.PluginsRuntimeStatusRequest{
		Scope: h.client.Workspace(), AttachmentID: attachment.AttachmentID,
	})
}

// PluginContributionTarget refers only to a generation-pinned entry in Core's declarative catalog.
type PluginContributionTarget struct {
	PluginID                 string `json:"pluginId"`
	PluginInstanceGeneration string `json:"pluginInstanceGeneration"`
	ContributionID           string `json:"contributionId"`
	ActionID                 string `json:"actionId"`
}

func (r *Runtime) PluginDeclarativeCatalog(ctx context.Context) (hostapi.PluginsDeclarativeCatalogView, error) {
	r.mu.RLock()
	h, attachment, err := r.daemonHostLocked()
	r.mu.RUnlock()
	if err != nil {
		return hostapi.PluginsDeclarativeCatalogView{}, err
	}
	return h.client.PluginsDeclarativeCatalog(ctx, hostapi.PluginsDeclarativeCatalogRequest{
		Scope: h.client.Workspace(), AttachmentID: attachment.AttachmentID,
	})
}

func (r *Runtime) PluginDeclarativeData(ctx context.Context, target PluginContributionTarget, cursor string) (hostapi.PluginsDeclarativeDataView, error) {
	r.mu.RLock()
	h, attachment, err := r.daemonHostLocked()
	r.mu.RUnlock()
	if err != nil {
		return hostapi.PluginsDeclarativeDataView{}, err
	}
	return h.client.PluginsDeclarativeData(ctx, hostapi.PluginsDeclarativeDataRequest{
		Scope: h.client.Workspace(), AttachmentID: attachment.AttachmentID,
		PluginID: target.PluginID, PluginInstanceGeneration: target.PluginInstanceGeneration,
		ContributionID: target.ContributionID, ActionID: target.ActionID, Cursor: cursor, Limit: 25,
	})
}

func (r *Runtime) PluginDeclarativeAction(ctx context.Context, target PluginContributionTarget, params map[string]string) (hostapi.PluginsDeclarativeActionResult, error) {
	r.mu.RLock()
	h, attachment, err := r.daemonHostLocked()
	r.mu.RUnlock()
	if err != nil {
		return hostapi.PluginsDeclarativeActionResult{}, err
	}
	result, _, err := h.client.PluginsDeclarativeAction(ctx, h.command("plugin-action"), hostapi.PluginsDeclarativeActionRequest{
		Scope: h.client.Workspace(), AttachmentID: attachment.AttachmentID,
		PluginID: target.PluginID, PluginInstanceGeneration: target.PluginInstanceGeneration,
		ContributionID: target.ContributionID, ActionID: target.ActionID, Params: params,
	})
	return result, err
}

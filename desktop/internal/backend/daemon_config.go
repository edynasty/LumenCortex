package backend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
)

// redactedConfigValue is what config.get shows instead of a literal provider header value.
const redactedConfigValue = "[redacted]"

// daemonConfigRead is one config.get (global, plus the attached workspace when workspaceID is set)
// with the merged view decoded. Core does the merge; no local file is read.
func (r *Runtime) daemonConfigRead(ctx context.Context, workspaceID string) (hostapi.ConfigView, config.Effective, error) {
	c, _, err := r.daemon.client(ctx)
	if err != nil {
		return hostapi.ConfigView{}, config.Effective{}, err
	}
	var scope *hostapi.Scope
	if workspaceID != "" {
		// The daemon's workspace id of the attachment, not the path: the control client is unscoped.
		r.mu.RLock()
		attachedWorkspaceID := r.attachment.WorkspaceID
		r.mu.RUnlock()
		if attachedWorkspaceID != "" {
			scope = &hostapi.Scope{WorkspaceID: attachedWorkspaceID}
		}
	}
	if _, err := c.ConfigSchema(ctx); err != nil {
		return hostapi.ConfigView{}, config.Effective{}, err
	}
	view, err := c.ConfigGet(ctx, hostapi.ConfigGetRequest{Scope: scope})
	if err != nil {
		return hostapi.ConfigView{}, config.Effective{}, err
	}
	var eff config.Effective
	if err := json.Unmarshal(view.Effective, &eff); err != nil {
		return hostapi.ConfigView{}, config.Effective{}, err
	}
	return view, eff, nil
}

// daemonEffective is the daemon's merged configuration of the open workspace (global alone on Welcome).
func (r *Runtime) daemonEffective(ctx context.Context) (config.Effective, hostapi.ConfigView, error) {
	view, eff, err := r.daemonConfigRead(ctx, r.currentWorkspace())
	return eff, view, err
}

// daemonGlobalPath is where the global file is shown to be; it names the path and reads nothing.
func daemonGlobalPath() string {
	if globalDir, err := config.GlobalDir(); err == nil {
		return globalDir + "/" + config.FileName
	}
	return ""
}

// daemonConfigView adapts Core's redacted daemon view to existing settings DTOs.
func (r *Runtime) daemonConfigView(ctx context.Context, workspaceID string) (ConfigState, hostapi.ConfigView, error) {
	view, eff, err := r.daemonConfigRead(ctx, workspaceID)
	if err != nil {
		return ConfigState{}, hostapi.ConfigView{}, err
	}
	state := ConfigState{Workspace: workspaceID, Trusted: view.Trusted, Model: string(eff.Model), Failover: []string{}, Models: eff.Catalog, Warnings: append([]ConfigWarning{}, eff.Warnings...), GlobalDigest: view.GlobalDigest,
		Concurrency: Concurrency{Current: eff.Concurrency, Default: (*config.Concurrency)(nil).Limits(), Max: AgentConcurrency{MaxAgents: config.MaxMaxAgents, MaxChildrenPerParent: config.MaxMaxChildrenPerParent}}}
	state.GlobalPath = daemonGlobalPath()
	for _, ref := range eff.Failover {
		state.Failover = append(state.Failover, string(ref))
	}
	return state, view, nil
}

// refuseRedactedHeaders refuses a document that still carries a header config.get redacted (NEON-W3S1-02).
// config.get shows literal provider header values as "[redacted]"; config.patch replaces the whole file,
// so writing such a document back would overwrite the real values on disk. Nothing is sent instead.
func refuseRedactedHeaders(f config.File) error {
	for id, p := range f.Providers {
		if p.Settings == nil {
			continue
		}
		for name, value := range p.Settings.Headers {
			if value == redactedConfigValue {
				return hostapi.NewError(hostapi.CodePreconditionFailed, fmt.Sprintf(
					"provider %q header %q holds a literal value the daemon does not show; saving this configuration would replace it with %q. Change the header to an {env:NAME} or {secret:NAME} reference first",
					id, name, redactedConfigValue))
			}
		}
	}
	return nil
}

// daemonPatchDocument sends one config.patch of the global file or of the attached workspace's file.
// Every daemon configuration write goes through it, so the redacted-header guard covers each of them.
func (r *Runtime) daemonPatchDocument(ctx context.Context, kind, digest string, raw []byte) (hostapi.ConfigPatchResult, error) {
	var file config.File
	if err := json.Unmarshal(raw, &file); err != nil {
		return hostapi.ConfigPatchResult{}, err
	}
	if err := refuseRedactedHeaders(file); err != nil {
		return hostapi.ConfigPatchResult{}, err
	}
	var scope *hostapi.Scope
	if kind == "workspace" {
		// The control client is not workspace-scoped: the workspace is the attachment's (NEON-W3S1-01).
		r.mu.RLock()
		attachedWorkspaceID := r.attachment.WorkspaceID
		r.mu.RUnlock()
		if attachedWorkspaceID == "" {
			return hostapi.ConfigPatchResult{}, ErrNoWorkspace
		}
		scope = &hostapi.Scope{WorkspaceID: attachedWorkspaceID}
	}
	c, _, err := r.daemon.client(ctx)
	if err != nil {
		return hostapi.ConfigPatchResult{}, err
	}
	return c.ConfigPatch(ctx, hostapi.ConfigPatchRequest{Scope: scope, ScopeKind: kind, ExpectedDigest: digest, Document: raw})
}

func (r *Runtime) daemonPatchConfig(digest, kind string, mutate func(*config.File)) (ConfigState, error) {
	_, view, err := r.daemonConfigView(context.Background(), r.currentWorkspace())
	if err != nil {
		return ConfigState{}, err
	}
	raw, current := view.GlobalDocument, view.GlobalDigest
	if kind == "workspace" {
		raw, current = view.WorkspaceDocument, view.WorkspaceDigest
	}
	if len(raw) == 0 {
		return ConfigState{}, ErrNoWorkspace
	}
	if current != digest { // let Host's CAS refusal remain the authority
		_, err := r.daemonPatchDocument(context.Background(), kind, digest, raw)
		return ConfigState{}, err
	}
	var f config.File
	if err := json.Unmarshal(raw, &f); err != nil {
		return ConfigState{}, err
	}
	mutate(&f)
	encoded, err := json.Marshal(f)
	if err != nil {
		return ConfigState{}, err
	}
	if _, err = r.daemonPatchDocument(context.Background(), kind, digest, encoded); err != nil {
		return ConfigState{}, err
	}
	state, _, err := r.daemonConfigView(context.Background(), r.currentWorkspace())
	return state, err
}

// daemonScopeFile is one scope's file of a config.get view with its digest: ErrNoWorkspace for the
// workspace scope without an attached workspace, and an error naming a provider the file lacks.
func daemonScopeFile(view hostapi.ConfigView, scope, providerID string) (config.File, string, error) {
	raw, digest := view.GlobalDocument, view.GlobalDigest
	if normalizedScope(scope) == "workspace" {
		raw, digest = view.WorkspaceDocument, view.WorkspaceDigest
	}
	if len(raw) == 0 {
		return config.File{}, "", ErrNoWorkspace
	}
	var file config.File
	if err := json.Unmarshal(raw, &file); err != nil {
		return config.File{}, "", err
	}
	if _, ok := file.Providers[providerID]; !ok {
		return config.File{}, "", fmt.Errorf("provider %q is not defined in the %s configuration", providerID, normalizedScope(scope))
	}
	return file, digest, nil
}

// withProviderAPIKey returns file with one provider's apiKey reference replaced; the other settings stay.
func withProviderAPIKey(file config.File, providerID, apiKey string) config.File {
	provider := file.Providers[providerID]
	settings := config.ProviderSettings{}
	if provider.Settings != nil {
		settings = *provider.Settings
	}
	settings.APIKey = apiKey
	provider.Settings = &settings
	file.Providers[providerID] = provider
	return file
}

func (r *Runtime) daemonCredentialStatus(ctx context.Context, scope, providerID string) (CredentialStatus, error) {
	cs, _, err := r.daemon.client(ctx)
	if err != nil {
		return CredentialStatus{}, err
	}
	view, err := cs.CredentialsStatus(ctx)
	if err != nil {
		return CredentialStatus{}, err
	}
	_, configView, err := r.daemonConfigView(ctx, r.currentWorkspace())
	if err != nil {
		return CredentialStatus{}, err
	}
	status := CredentialStatus{ProviderID: providerID, Scope: normalizedScope(scope), Source: credentialSourceNone}
	file, _, err := daemonScopeFile(configView, scope, providerID)
	if err != nil {
		return CredentialStatus{}, err
	}
	p := file.Providers[providerID]
	ref := ""
	if p.Settings != nil {
		ref = p.Settings.APIKey
	}
	if _, ok := config.EnvName(ref); ok {
		status.Source, status.Ref = credentialSourceEnv, ref
		status.Set = false
		return status, nil
	}
	if name, ok := config.SecretName(ref); ok {
		status.Source, status.Ref = credentialSourceStored, ref
		for _, item := range view.Credentials {
			if item.Name == name {
				status.Set = item.Configured
				break
			}
		}
		return status, nil
	}
	return status, nil
}

// daemonSaveProviderCredential points the provider at an {env:NAME} reference, or stores the key in
// the daemon's credential store and points it at the {secret:NAME} item. Every check (workspace,
// provider, redacted headers) runs before the store is touched. A key stored into a slot that was
// empty is deleted again when the config.patch is refused; an existing slot's value cannot be read
// back (the store is write-only), so it is never deleted.
func (r *Runtime) daemonSaveProviderCredential(ctx context.Context, scope, providerID, apiKey string) (CredentialStatus, error) {
	value := strings.TrimSpace(apiKey)
	if value == "" {
		return CredentialStatus{}, fmt.Errorf("the API key of provider %s is empty", providerID)
	}
	envName, isEnv, err := classifyCredentialValue(value)
	if err != nil {
		return CredentialStatus{}, fmt.Errorf("the API key of provider %s is not accepted: %w", providerID, err)
	}
	_, view, err := r.daemonConfigView(ctx, r.currentWorkspace())
	if err != nil {
		return CredentialStatus{}, err
	}
	file, digest, err := daemonScopeFile(view, scope, providerID)
	if err != nil {
		return CredentialStatus{}, err
	}
	kind := normalizedScope(scope)
	if isEnv {
		encoded, err := json.Marshal(withProviderAPIKey(file, providerID, "{env:"+envName+"}"))
		if err != nil {
			return CredentialStatus{}, err
		}
		if _, err = r.daemonPatchDocument(ctx, kind, digest, encoded); err != nil {
			return CredentialStatus{}, err
		}
		return r.daemonCredentialStatus(ctx, scope, providerID)
	}
	name := credentialName(scope, providerID)
	next := withProviderAPIKey(file, providerID, credentialRefPrefix+name+"}")
	if err := refuseRedactedHeaders(next); err != nil {
		return CredentialStatus{}, err
	}
	encoded, err := json.Marshal(next)
	if err != nil {
		return CredentialStatus{}, err
	}
	c, _, err := r.daemon.client(ctx)
	if err != nil {
		return CredentialStatus{}, err
	}
	before, err := c.CredentialsStatus(ctx)
	if err != nil {
		return CredentialStatus{}, err
	}
	existed := false
	for _, item := range before.Credentials {
		if item.Name == name && item.Configured {
			existed = true
			break
		}
	}
	if _, err := c.CredentialsSet(ctx, hostapi.CredentialsSetRequest{Name: name, Value: value}); err != nil {
		return CredentialStatus{}, err
	}
	if _, err := r.daemonPatchDocument(ctx, kind, digest, encoded); err != nil {
		if !existed {
			if _, cleanupErr := c.CredentialsDelete(ctx, hostapi.CredentialsDeleteRequest{Name: name}); cleanupErr != nil {
				return CredentialStatus{}, errors.Join(err, fmt.Errorf("removing the key stored for provider %s failed: %w", providerID, cleanupErr))
			}
		}
		return CredentialStatus{}, err
	}
	return r.daemonCredentialStatus(ctx, scope, providerID)
}

// daemonRemoveProviderCredential clears the provider's {secret:NAME} reference first and deletes the
// stored item only once that config.patch succeeded: a refused patch leaves both as they were, and
// the file never names a deleted item. An {env:NAME} reference is the user's own and stays.
func (r *Runtime) daemonRemoveProviderCredential(ctx context.Context, scope, providerID string) (CredentialStatus, error) {
	_, view, err := r.daemonConfigView(ctx, r.currentWorkspace())
	if err != nil {
		return CredentialStatus{}, err
	}
	file, digest, err := daemonScopeFile(view, scope, providerID)
	if err != nil {
		return CredentialStatus{}, err
	}
	ref := ""
	if provider := file.Providers[providerID]; provider.Settings != nil {
		ref = provider.Settings.APIKey
	}
	name, secret := config.SecretName(ref)
	if !secret {
		return r.daemonCredentialStatus(ctx, scope, providerID)
	}
	encoded, err := json.Marshal(withProviderAPIKey(file, providerID, ""))
	if err != nil {
		return CredentialStatus{}, err
	}
	if _, err := r.daemonPatchDocument(ctx, normalizedScope(scope), digest, encoded); err != nil {
		return CredentialStatus{}, err
	}
	c, _, err := r.daemon.client(ctx)
	if err != nil {
		return CredentialStatus{}, err
	}
	if _, err := c.CredentialsDelete(ctx, hostapi.CredentialsDeleteRequest{Name: name}); err != nil {
		return CredentialStatus{}, fmt.Errorf("the reference was cleared but deleting the key of provider %s failed: %w", providerID, err)
	}
	return r.daemonCredentialStatus(ctx, scope, providerID)
}

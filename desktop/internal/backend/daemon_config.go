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

// attachedScope is the daemon's workspace id of the attachment, or nil without one: the control
// client is not workspace-scoped (NEON-W3S1-01).
func (r *Runtime) attachedScope() *hostapi.Scope {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.attachment.WorkspaceID == "" {
		return nil
	}
	return &hostapi.Scope{WorkspaceID: r.attachment.WorkspaceID}
}

// Scope an operation to the canonical project the editor actually read, never
// to a different attachment installed while it was preparing the change.
func (r *Runtime) configScope(workspace string) (*hostapi.Scope, error) {
	if workspace == "" {
		return nil, nil
	}
	pin, err := r.pinWorkspace()
	if err != nil {
		return nil, err
	}
	if pin.workspace != workspace {
		return nil, ErrWorkspaceChanged
	}
	scope := pin.host.client.Workspace()
	return &scope, nil
}

// A daemon can close a workspace while Desktop still has its old attachment.
// Only this explicit pre-admission refusal means the optional scope is absent;
// permission, parsing, validation and transport failures remain visible.
func workspaceNotOpen(err error) bool {
	he, ok := hostapi.AsError(err)
	return ok && he.Code == hostapi.CodeNotFound && he.Message == "workspace is not open"
}

// daemonConfigRead is one config.get (global, plus the attached workspace when workspaceID is set)
// with the merged view decoded. Core does the merge; no local file is read.
func (r *Runtime) daemonConfigRead(ctx context.Context, workspaceID string) (hostapi.ConfigView, config.Effective, error) {
	c, _, err := r.daemon.client(ctx)
	if err != nil {
		return hostapi.ConfigView{}, config.Effective{}, err
	}
	scope, err := r.configScope(workspaceID)
	if err != nil {
		return hostapi.ConfigView{}, config.Effective{}, err
	}
	if _, err := c.ConfigSchema(ctx); err != nil {
		return hostapi.ConfigView{}, config.Effective{}, err
	}
	view, err := c.ConfigGet(ctx, hostapi.ConfigGetRequest{Scope: scope})
	if scope != nil && workspaceNotOpen(err) {
		view, err = c.ConfigGet(ctx, hostapi.ConfigGetRequest{})
	}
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

// Prefer the daemon's actual selected document, including its extension. Older daemons only
// support JSON and did not send the path. Neither branch reads a local configuration file.
func daemonGlobalPath(eff config.Effective) string {
	if eff.GlobalPath != "" {
		return eff.GlobalPath
	}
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
	state := ConfigState{Workspace: eff.Workspace, Trusted: view.Trusted, Model: string(eff.Model), Failover: []string{}, Models: eff.Catalog, Warnings: append([]ConfigWarning{}, eff.Warnings...), GlobalDigest: view.GlobalDigest,
		Concurrency: Concurrency{Current: eff.Concurrency, Default: (*config.Concurrency)(nil).Limits(), Max: AgentConcurrency{MaxAgents: config.MaxMaxAgents, MaxChildrenPerParent: config.MaxMaxChildrenPerParent}}}
	state.GlobalPath = daemonGlobalPath(eff)
	state.WorkspaceDigest = view.WorkspaceDigest
	state.WorkspacePath = eff.WorkspacePath
	if state.WorkspacePath == "" && eff.Workspace != "" {
		state.WorkspacePath = eff.Workspace + "/" + config.FileName
	}
	for _, ref := range eff.Failover {
		state.Failover = append(state.Failover, string(ref))
	}
	return state, view, nil
}

// daemonPatchDocument sends one config.patch of the global file or of the attached workspace's file.
// config.get shows a literal provider header value as "[redacted]" and the document goes back with
// that marker. Core 1.7 (NEON-W3S1-02, CORE-V17-HF1) restores an unchanged marker from the stored
// value of the same scope at digest and refuses one with no stored value (INVALID_ARGUMENT), so the
// marker is passed through as read and never resolved or refused here.
func (r *Runtime) daemonPatchDocument(ctx context.Context, workspace, kind, digest string, raw []byte) (hostapi.ConfigPatchResult, error) {
	// The read determines whether Core should validate an inherited workspace
	// protocol. Never infer a new target at save time or retry a mutation.
	scope, err := r.configScope(workspace)
	if err != nil {
		return hostapi.ConfigPatchResult{}, err
	}
	if kind == hostapi.ConfigScopeWorkspace && scope == nil {
		return hostapi.ConfigPatchResult{}, ErrNoWorkspace
	}
	c, _, err := r.daemon.client(ctx)
	if err != nil {
		return hostapi.ConfigPatchResult{}, err
	}
	return c.ConfigPatch(ctx, hostapi.ConfigPatchRequest{Scope: scope, ScopeKind: kind, ExpectedDigest: digest, Document: raw})
}

func (r *Runtime) daemonPatchConfig(digest, kind string, mutate func(*config.File)) (ConfigState, error) {
	ctx := context.Background()
	if err := r.daemonUpdateConfig(ctx, digest, kind, mutate); err != nil {
		return ConfigState{}, err
	}
	state, _, err := r.daemonConfigView(ctx, r.currentWorkspace())
	return state, err
}

func (r *Runtime) daemonUpdateConfig(ctx context.Context, digest, kind string, mutate func(*config.File)) error {
	view, eff, err := r.daemonConfigRead(ctx, r.currentWorkspace())
	if err != nil {
		return err
	}
	raw, current := view.GlobalDocument, view.GlobalDigest
	if kind == hostapi.ConfigScopeWorkspace {
		raw, current = view.WorkspaceDocument, view.WorkspaceDigest
	}
	if len(raw) == 0 {
		return ErrNoWorkspace
	}
	if current != digest {
		return hostapi.NewError(hostapi.CodePreconditionFailed, config.ErrConflict.Error())
	}
	var f config.File
	if err := json.Unmarshal(raw, &f); err != nil {
		return err
	}
	mutate(&f)
	encoded, err := json.Marshal(f)
	if err != nil {
		return err
	}
	_, err = r.daemonPatchDocument(ctx, eff.Workspace, kind, digest, encoded)
	return err
}

// daemonScopeFile is one scope's file of a config.get view with its digest: ErrNoWorkspace for the
// workspace scope without an attached workspace, and an error naming a provider the file lacks.
func daemonScopeFile(view hostapi.ConfigView, scope, providerID string) (config.File, string, error) {
	raw, digest := view.GlobalDocument, view.GlobalDigest
	switch normalizedScope(scope) {
	case "":
		return config.File{}, "", hostapi.NewError(hostapi.CodeInvalidArgument, "invalid provider scope")
	case hostapi.ConfigScopeWorkspace:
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
// the daemon's credential store and points it at the {secret:NAME} item. The workspace and provider
// checks run before the store is touched. A key stored into a slot that was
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
	state, view, err := r.daemonConfigView(ctx, r.currentWorkspace())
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
		if _, err = r.daemonPatchDocument(ctx, state.Workspace, kind, digest, encoded); err != nil {
			return CredentialStatus{}, err
		}
		return r.daemonCredentialStatus(ctx, scope, providerID)
	}
	name := credentialName(scope, providerID)
	encoded, err := json.Marshal(withProviderAPIKey(file, providerID, credentialRefPrefix+name+"}"))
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
	if _, err := r.daemonPatchDocument(ctx, state.Workspace, kind, digest, encoded); err != nil {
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
	state, view, err := r.daemonConfigView(ctx, r.currentWorkspace())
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
	if _, err := r.daemonPatchDocument(ctx, state.Workspace, normalizedScope(scope), digest, encoded); err != nil {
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

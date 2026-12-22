package daemon

import (
	"context"
	"errors"
	"strings"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/provider"
)

func (d *Daemon) handleProvidersTestConnection(ctx context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.ProvidersTestConnectionRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	list, failure, err := d.probeProvider(ctx, client, p.Scope, p.ProviderID, p.Draft)
	if err != nil {
		return nil, nil, err
	}
	return hostapi.ProvidersTestConnectionView{OK: failure == nil, ModelCount: len(list.IDs), Failure: failure}, nil, nil
}

func (d *Daemon) handleProvidersDiscoverModels(ctx context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.ProvidersDiscoverModelsRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	list, failure, err := d.probeProvider(ctx, client, p.Scope, p.ProviderID, p.Draft)
	if err != nil {
		return nil, nil, err
	}
	if list.IDs == nil {
		list.IDs = []string{}
	}
	return hostapi.ProvidersDiscoverModelsView{Models: list.IDs, Truncated: list.Truncated, Failure: failure}, nil, nil
}

// probeProvider resolves the target and requests its model list once. Nothing it handles is persisted
// or logged, and no error or failure quotes a credential, an address or upstream text.
func (d *Daemon) probeProvider(ctx context.Context, client *AuthenticatedClient, scope *hostapi.Scope, providerID string, draft *hostapi.ProviderProbeDraft) (provider.ModelList, *hostapi.ProviderProbeFailure, error) {
	target, key, err := d.probeTarget(client, scope, strings.TrimSpace(providerID), draft)
	if errors.Is(err, config.ErrCredentialNotFound) {
		return provider.ModelList{}, &hostapi.ProviderProbeFailure{Reason: hostapi.ProviderProbeCredentialMissing}, nil
	}
	if err != nil {
		return provider.ModelList{}, nil, err
	}
	// No lock is held here: a slow provider must not block configuration writes.
	list, err := provider.ListModels(ctx, target, key, provider.ModelListTimeout)
	switch {
	case errors.Is(err, config.ErrInvalidConfig):
		return provider.ModelList{}, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "the provider address names no http(s) model list")
	case errors.Is(err, context.Canceled):
		return provider.ModelList{}, nil, hostapi.NewError(hostapi.CodeCancelled, "")
	case errors.Is(err, context.DeadlineExceeded):
		return provider.ModelList{}, nil, hostapi.NewError(hostapi.CodeDeadlineExceeded, "")
	case err != nil:
		return provider.ModelList{}, nil, err
	case list.Failure != "":
		return provider.ModelList{}, &hostapi.ProviderProbeFailure{Reason: hostapi.ProviderProbeReason(list.Failure), HTTPStatus: list.HTTPStatus}, nil
	}
	return list, nil, nil
}

// probeTarget returns the provider to ask and its key. A saved key or header is used only with the
// saved address, so a draft cannot redirect it to another host.
func (d *Daemon) probeTarget(client *AuthenticatedClient, scope *hostapi.Scope, providerID string, draft *hostapi.ProviderProbeDraft) (config.ResolvedProvider, string, error) {
	invalid := func(message string) (config.ResolvedProvider, string, error) {
		return config.ResolvedProvider{}, "", hostapi.NewError(hostapi.CodeInvalidArgument, message)
	}
	if providerID == "" && (draft == nil || strings.TrimSpace(draft.BaseURL) == "") {
		return invalid("providerId or draft.baseUrl is required")
	}
	wsPath := ""
	if scope != nil && strings.TrimSpace(scope.WorkspaceID) != "" {
		var err error
		if wsPath, _, err = d.workspaces.AuthorizeWorkspace(client, scope.WorkspaceID); err != nil {
			return config.ResolvedProvider{}, "", err
		}
	}

	target := config.ResolvedProvider{Package: config.PackageOpenAICompatible}
	if providerID != "" {
		d.coordMu.Lock()
		cfg, err := config.Load(wsPath)
		d.coordMu.Unlock()
		if err != nil {
			return config.ResolvedProvider{}, "", mapConfigError(err)
		}
		// Without trust the project's own settings are dropped, and a key meant for them would go to a
		// global provider of the same name.
		if wsPath != "" && !cfg.Effective().Trusted {
			return config.ResolvedProvider{}, "", hostapi.NewError(hostapi.CodeWorkspaceUntrusted, "")
		}
		if target, err = cfg.Provider(providerID); err != nil {
			if errors.Is(err, config.ErrUnknownProvider) {
				return config.ResolvedProvider{}, "", hostapi.NewError(hostapi.CodeNotFound, "the provider is not configured")
			}
			return config.ResolvedProvider{}, "", mapConfigError(err)
		}
	}
	if draft != nil {
		key := strings.TrimSpace(draft.APIKey)
		if isSecretRef(key) || strings.ContainsFunc(key, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return invalid("draft.apiKey must be the key itself")
		}
		if draft.Package != "" {
			pkg, err := config.NormalizePackage(draft.Package)
			if err != nil {
				return invalid("draft.package is not a supported provider package")
			}
			target.Package = pkg
		}
		// A saved endpoint wins over the saved base URL, so any drafted address replaces both.
		if base := strings.TrimSpace(draft.BaseURL); base != "" && (base != target.BaseURL || target.Endpoint != "") {
			if key == "" && (target.APIKeyRef != "" || len(target.Headers) > 0) {
				return invalid("the saved credential belongs to the saved address: draft.apiKey is required with a new draft.baseUrl")
			}
			target.BaseURL, target.Endpoint, target.APIKeyRef, target.Headers = base, "", "", nil
		}
		if key != "" {
			return target, key, nil
		}
	}

	if target.APIKeyRef == "" {
		return target, "", nil
	}
	store, err := d.openCredentialStore()
	if err != nil {
		return config.ResolvedProvider{}, "", hostapi.NewError(hostapi.CodePreconditionFailed, "credential store is unavailable")
	}
	key, err := target.ResolveAPIKey(store)
	if err != nil && !errors.Is(err, config.ErrCredentialNotFound) {
		err = hostapi.NewError(hostapi.CodePreconditionFailed, "the saved credential could not be read")
	}
	return target, key, err
}

package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/configfile"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"github.com/edynasty/LumenCortex/runtime"
)

// HP-P2 C7: Single-writer Configuration, Trust, Write-Only Credentials, MCP Config CAS, and
// Multi-Engine Plugin Desired-State Coordinator (10 Host API 1.3 RPCs).

func (d *Daemon) handleConfigSchema(_ context.Context, _ *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.ConfigSchemaRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	return hostapi.ConfigSchemaView{
		Digest: config.SchemaDigest(),
		Schema: json.RawMessage(config.SchemaBytes()),
	}, nil, nil
}

func (d *Daemon) handleConfigGet(ctx context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.ConfigGetRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	wsPath := ""
	if p.Scope != nil && strings.TrimSpace(p.Scope.WorkspaceID) != "" {
		var err error
		wsPath, _, err = d.workspaces.AuthorizeWorkspace(client, p.Scope.WorkspaceID)
		if err != nil {
			return nil, nil, err
		}
	}

	d.coordMu.Lock()
	cfg, err := config.Load(wsPath)
	gen := d.ConfigGeneration()
	d.coordMu.Unlock()
	if err != nil {
		return nil, nil, mapConfigError(err)
	}

	minor := effectiveIPCMinor(ctx)
	globalDoc := cfg.Global()
	globalRaw, err := json.Marshal(redactConfigFile(globalDoc.File, minor))
	if err != nil {
		return nil, nil, hostapi.NewError(hostapi.CodeInternal, "failed to encode global configuration")
	}
	eff := cfg.Effective()
	if minor < hostapi.StartServiceTierMinor || !client.Gate.Permitted(hostapi.CapExecutionIntent) {
		for i := range eff.Catalog {
			eff.Catalog[i].SupportsFast = false
		}
	}
	// Agent launch authority belongs to the local global file. Avoid echoing
	// environment values or executable search paths in effective settings.
	eff.Execution.PathPrepend, eff.Execution.Env = nil, nil
	// These prompts live in separate files, not in the editable documents.
	// Keep their full-content digests and resolved models, but do not send up
	// to 128 KiB per definition in every settings or draft read.
	for _, agents := range [][]config.AgentInfo{eff.Agents, eff.DisabledAgents} {
		for i := range agents {
			if agents[i].Markdown {
				agents[i].Instructions = ""
			}
		}
	}
	// Older editors decode notebooks as *bool. Omit the new automatic mode
	// (also the effective default) rather than making every read fail.
	if minor < 9 && eff.Features.Notebooks == "auto" {
		eff.Features.Notebooks = ""
	}
	effRaw, err := json.Marshal(eff)
	if err != nil {
		return nil, nil, hostapi.NewError(hostapi.CodeInternal, "failed to encode effective configuration")
	}
	view := hostapi.ConfigView{
		SchemaDigest:     config.SchemaDigest(),
		GlobalDigest:     globalDoc.Digest,
		ConfigGeneration: gen,
		Trusted:          eff.Trusted,
		GlobalDocument:   json.RawMessage(globalRaw),
		Effective:        json.RawMessage(effRaw),
	}
	if wsPath != "" {
		wsDoc := cfg.Workspace()
		wsRaw, merr := json.Marshal(redactConfigFile(wsDoc.File, minor))
		if merr != nil {
			return nil, nil, hostapi.NewError(hostapi.CodeInternal, "failed to encode workspace configuration")
		}
		view.WorkspaceDigest = wsDoc.Digest
		view.WorkspaceDocument = json.RawMessage(wsRaw)
	}
	return view, nil, nil
}

func (d *Daemon) handleConfigPatch(ctx context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.ConfigPatchRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	if p.ScopeKind != hostapi.ConfigScopeGlobal && p.ScopeKind != hostapi.ConfigScopeWorkspace {
		return nil, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "scopeKind must be \"global\" or \"workspace\"")
	}
	if len(bytes.TrimSpace(p.Document)) == 0 {
		return nil, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "document is required")
	}

	var targetPath, attached string
	if p.ScopeKind == hostapi.ConfigScopeGlobal {
		if p.Scope != nil && p.Scope.WorkspaceID != "" {
			var err error
			attached, _, err = d.workspaces.AuthorizeWorkspace(client, p.Scope.WorkspaceID)
			if err != nil {
				return nil, nil, err
			}
		}
		gdir, err := config.GlobalDir()
		if err != nil {
			return nil, nil, hostapi.NewError(hostapi.CodePreconditionFailed, "global configuration directory is unavailable")
		}
		targetPath = filepath.Join(gdir, config.FileName)
	} else {
		if p.Scope == nil || strings.TrimSpace(p.Scope.WorkspaceID) == "" {
			return nil, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "scope.workspaceId is required for workspace config.patch")
		}
		wsPath, _, err := d.workspaces.AuthorizeWorkspace(client, p.Scope.WorkspaceID)
		if err != nil {
			return nil, nil, err
		}
		targetPath = filepath.Join(wsPath, config.FileName)
	}

	parsed, err := config.Parse(p.Document)
	if err != nil {
		return nil, nil, mapConfigError(err)
	}
	if parsed.ACP != nil {
		return nil, nil, hostapi.NewError(hostapi.CodePermissionDenied, "edit ACP exposure in the local configuration file")
	}
	if p.ScopeKind == hostapi.ConfigScopeWorkspace {
		if err := rejectWorkspaceGlobalOnlyKeys(parsed); err != nil {
			return nil, nil, err
		}
	} else if parsed.Harnesses != nil || parsed.Execution != nil && (parsed.Execution.PathPrepend != nil || parsed.Execution.Env != nil) {
		return nil, nil, hostapi.NewError(hostapi.CodePermissionDenied, "edit agent launch settings in the local global configuration file")
	}

	digest := PlainIntentDigest(hostapi.MethodConfigPatch, client.ClientID, req.Params)
	return d.RunGlobalDurable(ctx, client, hostapi.MethodConfigPatch, req, digest, func(effect *GlobalEffect) (any, error) {
		d.coordMu.Lock()
		// A matching digest does not prove that an older typed editor kept
		// fields it cannot represent. Inspect the target revision, never the
		// replacement or the merged view. Save still enforces the final CAS.
		var existing *config.Document
		legacy := effectiveIPCMinor(ctx) < 9
		if p.ExpectedDigest != "" {
			doc, err := config.ReadDocument(targetPath)
			if err != nil {
				d.coordMu.Unlock()
				return nil, markPreEffect(mapConfigError(err))
			}
			if doc.Digest != p.ExpectedDigest {
				d.coordMu.Unlock()
				return nil, markPreEffect(hostapi.NewError(hostapi.CodePreconditionFailed, "cannot read the expected configuration revision"))
			}
			if legacy && configRequiresV19(doc.File) {
				d.coordMu.Unlock()
				return nil, markPreEffect(hostapi.NewError(hostapi.CodeVersionIncompatible, "editing this configuration requires Host API 1.9 or later"))
			}
			existing = &doc
			targetPath = doc.Path
			// The stdio exposure policy is file-only in both scopes. Never
			// turn an explicit opt-out back on through a full-document edit.
			parsed.ACP = doc.File.ACP
		}
		if p.ScopeKind == hostapi.ConfigScopeGlobal {
			var previous []string
			if existing != nil {
				previous = existing.File.DisabledTools
				// Neither a legacy client nor a newer full-document editor can
				// drop or replace local launch settings. Restore only from the
				// exact revision protected by the subsequent save CAS.
				parsed.Harnesses = existing.File.Harnesses
				if launch := existing.File.Execution; launch != nil && (launch.PathPrepend != nil || launch.Env != nil) {
					if parsed.Execution == nil {
						parsed.Execution = &config.Execution{}
					}
					parsed.Execution.PathPrepend, parsed.Execution.Env = launch.PathPrepend, launch.Env
				}
			}
			if len(previous) != 0 && parsed.DisabledTools == nil {
				d.coordMu.Unlock()
				return nil, markPreEffect(hostapi.NewError(hostapi.CodeVersionIncompatible, "preserve disabledTools or explicitly clear it with an empty list"))
			}
			if !slices.Equal(previous, parsed.DisabledTools) {
				release, err := client.Gate.HoldGeneration(ctx, hostapi.CapConfiguration, 0, hostapi.CapToolPolicyWrite)
				if err != nil {
					d.coordMu.Unlock()
					return nil, markPreEffect(err)
				}
				defer release()
			}
		}
		if err := restoreRedactedHeaders(targetPath, p.ExpectedDigest, parsed, existing); err != nil {
			d.coordMu.Unlock()
			return nil, markPreEffect(err)
		}
		saveConfig := config.Save
		if p.ScopeKind == hostapi.ConfigScopeWorkspace {
			saveConfig = config.SaveWorkspace
		} else if err := config.ValidateGlobalForWorkspace(parsed, attached); err != nil {
			d.coordMu.Unlock()
			return nil, markPreEffect(mapConfigError(err))
		} else if existing != nil && existing.File.Storage != nil {
			// Do not orphan a denylist in a custom root that the new
			// configuration would make undiscoverable, even without an attachment.
			var next string
			if parsed.Storage != nil {
				next = parsed.Storage.Dir
			}
			if err := runtime.CheckToolPolicyStorageChange(ctx, existing.File.Storage.Dir, next); err != nil {
				d.coordMu.Unlock()
				return nil, markPreEffect(hostapi.NewError(hostapi.CodePreconditionFailed, "cannot change storage.dir: verify and migrate existing workspace tool policies first"))
			}
		}
		newDigest, saveErr := saveConfig(targetPath, parsed, p.ExpectedDigest)
		if saveErr != nil {
			d.coordMu.Unlock()
			// Opus O03: errors strictly before atomic rename publish (ErrSaveUnpublished) leave the
			// target file untouched and settle as rejected; rename/publish ambiguity marks in-progress
			// so RunGlobalDurable settles honestly as outcome_unknown.
			if errors.Is(saveErr, config.ErrSaveUnpublished) {
				return nil, markPreEffect(mapConfigError(saveErr))
			}
			var result *safefs.PublicationError
			if errors.As(saveErr, &result) && result.Evidence.Outcome == safefs.PostcommitFinalizeUnknown {
				effect.MarkCommitted()
			} else {
				effect.MarkInProgress()
			}
			return nil, markEffectUncertain(mapConfigError(saveErr))
		}
		gen := d.BumpConfigGeneration()
		d.coordMu.Unlock()
		effect.MarkCommitted()
		if p.ScopeKind == hostapi.ConfigScopeGlobal {
			d.bots.refreshTrust()
		}
		if herr := d.checkPostEffectHook(hostapi.MethodConfigPatch); herr != nil {
			return nil, herr
		}
		return hostapi.ConfigPatchResult{
			ScopeKind:        p.ScopeKind,
			Digest:           newDigest,
			ConfigGeneration: gen,
		}, nil
	})
}

func (d *Daemon) handleConfigTrustSet(ctx context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.ConfigTrustSetRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	wsPath, engine, err := d.workspaces.AuthorizeWorkspace(client, p.Scope.WorkspaceID)
	if err != nil {
		return nil, nil, err
	}
	gdir, err := config.GlobalDir()
	if err != nil {
		return nil, nil, hostapi.NewError(hostapi.CodePreconditionFailed, "global configuration directory is unavailable")
	}
	digest := PlainIntentDigest(hostapi.MethodConfigTrustSet, client.ClientID, req.Params)
	return d.RunGlobalDurable(ctx, client, hostapi.MethodConfigTrustSet, req, digest, func(effect *GlobalEffect) (any, error) {
		d.coordMu.Lock()
		doc, rerr := config.ReadDocument(filepath.Join(gdir, config.FileName))
		if rerr != nil {
			d.coordMu.Unlock()
			return nil, mapConfigError(rerr)
		}
		if doc.Digest != p.ExpectedGlobalDigest {
			d.coordMu.Unlock()
			return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "global configuration changed concurrently")
		}
		if err := config.ApplyWorkspaceTrust(&doc.File, wsPath, p.Trusted); err != nil {
			d.coordMu.Unlock()
			return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "workspace path cannot be trusted")
		}
		// Revocation must not depend on routing through the project being
		// removed. Save still checks the document, membership and digest.
		if p.Trusted {
			if err := config.ValidateGlobalForWorkspace(doc.File, wsPath); err != nil {
				d.coordMu.Unlock()
				return nil, markPreEffect(mapConfigError(err))
			}
		}
		newDigest, serr := config.Save(doc.Path, doc.File, p.ExpectedGlobalDigest)
		if serr != nil {
			d.coordMu.Unlock()
			if errors.Is(serr, config.ErrSaveUnpublished) {
				return nil, markPreEffect(mapConfigError(serr))
			}
			var result *safefs.PublicationError
			if errors.As(serr, &result) && result.Evidence.Outcome == safefs.PostcommitFinalizeUnknown {
				effect.MarkCommitted()
			} else {
				effect.MarkInProgress()
			}
			return nil, markEffectUncertain(mapConfigError(serr))
		}
		gen := d.BumpConfigGeneration()
		d.coordMu.Unlock()
		effect.MarkCommitted()
		if !p.Trusted {
			d.bots.revokeWorkspace(p.Scope.WorkspaceID)
			if engine != nil {
				engine.InvalidateHarnesses()
			}
		}
		if herr := d.checkPostEffectHook(hostapi.MethodConfigTrustSet); herr != nil {
			return nil, herr
		}
		return hostapi.ConfigTrustSetResult{
			WorkspaceID:      p.Scope.WorkspaceID,
			Trusted:          p.Trusted,
			GlobalDigest:     newDigest,
			ConfigGeneration: gen,
		}, nil
	})
}

func (d *Daemon) handleCredentialsStatus(_ context.Context, _ *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.CredentialsStatusRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	store, err := d.openCredentialStore()
	if err != nil {
		return hostapi.CredentialsStatusView{
			StoreAvailable: false,
			Credentials:    []hostapi.CredentialRefStatus{},
		}, nil, nil
	}
	d.coordMu.Lock()
	names, nerr := store.Names()
	d.coordMu.Unlock()
	if nerr != nil {
		return hostapi.CredentialsStatusView{
			StoreAvailable: false,
			Credentials:    []hostapi.CredentialRefStatus{},
		}, nil, nil
	}
	items := make([]hostapi.CredentialRefStatus, 0, len(names))
	for _, name := range names {
		items = append(items, hostapi.CredentialRefStatus{
			Name:       name,
			Configured: true,
		})
	}
	return hostapi.CredentialsStatusView{
		StoreAvailable: true,
		Credentials:    items,
	}, nil, nil
}

func (d *Daemon) handleCredentialsSet(ctx context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.CredentialsSetRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	name := strings.TrimSpace(p.Name)
	if name == "" {
		return nil, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "credential name is required")
	}
	if p.Value == "" {
		return nil, nil, hostapi.NewError(hostapi.CodeInvalidArgument, fmt.Sprintf("credential %q value must not be empty", name))
	}
	// CRITICAL: credentials.set carries a write-only secret value. NEVER pass req.Params or p.Value
	// to PlainIntentDigest, logs, errors, or receipt payloads. Use HMAC-SHA256 keyed by the private
	// 0600 receipt_hmac.key inside stateDir (P2-ENG-02).
	digest := d.globalReceipts.SensitiveIntentDigest(hostapi.MethodCredentialsSet, client.ClientID, name, p.Value)
	return d.RunGlobalDurable(ctx, client, hostapi.MethodCredentialsSet, req, digest, func(effect *GlobalEffect) (any, error) {
		store, err := d.openCredentialStore()
		if err != nil {
			return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "credential store is unavailable")
		}
		d.coordMu.Lock()
		effect.MarkInProgress()
		serr := store.Set(name, p.Value)
		d.coordMu.Unlock()
		if serr != nil {
			return nil, mapCredentialError(name, serr)
		}
		effect.MarkCommitted()
		if herr := d.checkPostEffectHook(hostapi.MethodCredentialsSet); herr != nil {
			return nil, herr
		}
		return hostapi.CredentialsMutationResult{
			Name:       name,
			Configured: true,
		}, nil
	})
}

func (d *Daemon) handleCredentialsDelete(ctx context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.CredentialsDeleteRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	name := strings.TrimSpace(p.Name)
	if name == "" {
		return nil, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "credential name is required")
	}
	digest := PlainIntentDigest(hostapi.MethodCredentialsDelete, client.ClientID, req.Params)
	return d.RunGlobalDurable(ctx, client, hostapi.MethodCredentialsDelete, req, digest, func(effect *GlobalEffect) (any, error) {
		store, err := d.openCredentialStore()
		if err != nil {
			return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "credential store is unavailable")
		}
		d.coordMu.Lock()
		effect.MarkInProgress()
		derr := store.Delete(name)
		d.coordMu.Unlock()
		if derr != nil {
			return nil, mapCredentialError(name, derr)
		}
		effect.MarkCommitted()
		if herr := d.checkPostEffectHook(hostapi.MethodCredentialsDelete); herr != nil {
			return nil, herr
		}
		return hostapi.CredentialsMutationResult{
			Name:       name,
			Configured: false,
		}, nil
	})
}

func (d *Daemon) handleMCPConfigGet(_ context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.MCPConfigGetRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	d.coordMu.Lock()
	path, scopeKind, _, err := d.resolveMCPConfigTarget(client, p.Scope, p.ScopeKind)
	if err != nil {
		d.coordMu.Unlock()
		return nil, nil, err
	}
	servers, digest, rerr := readMCPConfigRevision(path, scopeKind, nil)
	gen := d.ConfigGeneration()
	d.coordMu.Unlock()
	if rerr != nil {
		return nil, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "MCP configuration file is invalid")
	}
	rawServers, merr := json.Marshal(redactMCPServers(servers))
	if merr != nil {
		return nil, nil, hostapi.NewError(hostapi.CodeInternal, "failed to encode MCP server configuration")
	}
	return hostapi.MCPConfigView{
		ScopeKind:        scopeKind,
		Digest:           digest,
		ConfigGeneration: gen,
		Servers:          json.RawMessage(rawServers),
	}, nil, nil
}

func (d *Daemon) handleMCPConfigUpdate(ctx context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.MCPConfigUpdateRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	_, scopeKind, _, err := d.resolveMCPConfigTarget(client, p.Scope, p.ScopeKind)
	if err != nil {
		return nil, nil, err
	}
	servers, err := decodeStrictMCPServers(p.Servers)
	if err != nil {
		return nil, nil, err
	}

	digest := PlainIntentDigest(hostapi.MethodMCPConfigUpdate, client.ClientID, req.Params)
	return d.RunGlobalDurable(ctx, client, hostapi.MethodMCPConfigUpdate, req, digest, func(effect *GlobalEffect) (any, error) {
		commit, err := d.commitMCPConfig(ctx, client, effect, mcpConfigWrite{
			scope: p.Scope, kind: scopeKind, expected: p.ExpectedDigest, replacement: servers,
		})
		if err != nil {
			return nil, err
		}
		canonicalRaw, merr := json.Marshal(redactMCPServers(servers))
		if merr != nil {
			return nil, hostapi.NewError(hostapi.CodeInternal, "failed to encode updated MCP configuration")
		}
		return hostapi.MCPConfigView{
			ScopeKind:        scopeKind,
			Digest:           commit.digest,
			ConfigGeneration: commit.generation,
			Servers:          json.RawMessage(canonicalRaw),
		}, nil
	})
}

// Only the 1.3 document method supplies a replacement. Record edits operate on
// the current disk image, never on the caller's redacted scope projection.
type mcpConfigWrite struct {
	scope       *hostapi.Scope
	kind        string
	expected    string
	replacement map[string]mcp.Config
	record      *p4MCPRecordEdit
}

type mcpConfigCommit struct {
	digest     string
	generation uint64
	reload     hostapi.MCPConfigReload
}

func (d *Daemon) commitMCPConfig(ctx context.Context, client *AuthenticatedClient, effect *GlobalEffect, w mcpConfigWrite) (*mcpConfigCommit, error) {
	d.coordMu.Lock()
	// Bind to the currently authorized Engine, not an earlier incarnation
	// that may have closed while the command was reserved.
	path, _, wsEng, err := d.resolveMCPConfigTarget(client, w.scope, w.kind)
	if err != nil {
		d.coordMu.Unlock()
		if w.record != nil && w.kind == hostapi.ConfigScopeWorkspace {
			return nil, hostapi.NewError(hostapi.CodeNotFound, "")
		}
		return nil, err
	}
	servers := w.replacement
	if w.record != nil {
		if w.kind == hostapi.ConfigScopeWorkspace && wsEng == nil {
			d.coordMu.Unlock()
			return nil, hostapi.NewError(hostapi.CodeNotFound, "")
		}
		servers, err = w.record.apply(path, w.kind, w.expected)
		if err != nil {
			d.coordMu.Unlock()
			return nil, err
		}
	} else if err := restoreMCPValues(path, w.kind, w.expected, servers); err != nil {
		d.coordMu.Unlock()
		return nil, markPreEffect(err)
	}
	scope := mcp.ScopeProject
	targets := make(map[string]*runtime.Engine)
	save := mcp.SaveProjectConfigCAS
	if w.kind == hostapi.ConfigScopeGlobal {
		scope = mcp.ScopeGlobal
		targets = d.workspaces.Engines()
		save = mcp.SaveConfigCAS
	} else if wsEng != nil {
		targets[w.scope.WorkspaceID] = wsEng
	}
	ids := slices.Sorted(maps.Keys(targets))
	engines := make([]*runtime.Engine, 0, len(ids))
	for _, id := range ids {
		engines = append(engines, targets[id])
	}
	if err := effect.armCleanup(ctx, engines...); err != nil {
		d.coordMu.Unlock()
		return nil, err
	}
	if d.testMCPSave != nil {
		save = d.testMCPSave
	}
	// Pin the requested physical parent before publication; a later spelling
	// alone cannot derive a different Engine's discharge authority.
	participant, entry, _ := safefs.PinCatalogAliasParticipant(path)
	if participant != nil {
		defer participant.Close()
	}
	var newDigest string
	var serr error
	if w.record == nil {
		effect.MarkInProgress()
		newDigest, serr = save(path, servers, w.expected)
	} else {
		release, err := holdP4Global(ctx)
		if err != nil {
			d.coordMu.Unlock()
			for _, eng := range engines {
				effect.verifyCleanup(eng)
			}
			return nil, markPreEffect(err)
		}
		effect.MarkInProgress()
		newDigest, serr = save(path, servers, w.expected)
		release()
	}
	var finalizeErr error
	var result *safefs.PublicationError
	if errors.As(serr, &result) && result.Evidence.Outcome == safefs.PostcommitFinalizeUnknown && safefs.SameCatalogParticipant(participant, entry, result.Evidence.Document) && safefs.SameCatalogParticipant(participant, entry, path) && result.Evidence.Expected == w.expected && result.Evidence.Transaction != "" && result.Evidence.Target != "" {
		// The validated document committed. Keep this fact distinct from the
		// failure of metadata finalization and still join actual release.
		newDigest, finalizeErr, serr = result.Evidence.Target, serr, nil
		effect.MarkCommitted()
	}
	if serr != nil {
		d.coordMu.Unlock()
		if !errors.Is(serr, mcp.ErrSaveUnpublished) {
			// A visible-but-unsynced or otherwise ambiguous attempt cannot
			// prove this command left each armed Engine untouched.
			return nil, markEffectUncertain(hostapi.NewError(hostapi.CodeOutcomeUnknown, "MCP document publication is not confirmed"))
		}
		for _, eng := range engines {
			effect.verifyCleanup(eng)
		}
		if errors.Is(serr, mcp.ErrConfigConflict) {
			return nil, markPreEffect(hostapi.NewError(hostapi.CodePreconditionFailed, "MCP configuration changed concurrently"))
		}
		return nil, markPreEffect(hostapi.NewError(hostapi.CodeInvalidArgument, "MCP configuration cannot be saved"))
	}
	gen := d.BumpConfigGeneration()
	// Order live publication with disk CAS. No release waits under coordMu.
	finishes := make([]func() error, len(engines))
	commandKey := effect.base.Namespace + "\x00" + effect.base.CommandID
	for i, eng := range engines {
		finish, err := eng.PrepareMCPReloadReleaseForCommand(commandKey, scope, servers)
		if errors.Is(err, mcp.ErrScopeUnavailable) {
			// No resources in this layer, but this Engine cannot apply the edit.
			effect.verifyCleanup(eng)
		} else if err == nil {
			finishes[i] = finish
		}
	}
	d.coordMu.Unlock()
	effect.MarkCommitted()

	reload := hostapi.MCPConfigReload{ReconciledWorkspaces: make([]hostapi.MCPConfigReconciledWorkspace, 0, len(ids))}
	for i, finish := range finishes {
		degraded := finish == nil || finish() != nil
		if !degraded {
			effect.verifyCleanup(engines[i])
		}
		reload.Required = reload.Required || degraded
		// Reconcile every affected Engine, but disclose only visible IDs.
		if w.record != nil && client.WorkspaceAllowed(engines[i].StateInfo().Workspace, ids[i]) {
			reload.ReconciledWorkspaces = append(reload.ReconciledWorkspaces, hostapi.MCPConfigReconciledWorkspace{WorkspaceID: ids[i], Degraded: degraded})
		}
	}
	if finalizeErr != nil {
		for _, eng := range engines {
			eng.ReportMCPCatalogFinalization(finalizeErr)
		}
		return nil, markEffectUncertain(hostapi.NewError(hostapi.CodeOutcomeUnknown, "MCP configuration committed; persistence finalization requires reconciliation"))
	}
	if herr := d.checkPostEffectHook(effect.base.Method); herr != nil {
		return nil, herr
	}
	return &mcpConfigCommit{digest: newDigest, generation: gen, reload: reload}, nil
}

func (d *Daemon) handlePluginsDesiredUpdate(ctx context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.PluginsDesiredUpdateRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	pluginID := strings.TrimSpace(p.PluginID)
	if !runtime.ValidPluginID(pluginID) {
		return nil, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "invalid pluginId")
	}
	gdir, err := config.GlobalDir()
	if err != nil {
		return nil, nil, hostapi.NewError(hostapi.CodePreconditionFailed, "global configuration directory is unavailable")
	}
	statePath := filepath.Join(gdir, runtime.PluginStateFileName)

	// If open workspaces exist, verify the plugin is registered in at least one open Engine before
	// mutating plugins.json so typos fail fast with NOT_FOUND.
	engines := d.workspaces.Engines()
	if len(engines) > 0 {
		found := false
		for _, eng := range engines {
			for _, info := range eng.Plugins().Plugins {
				if info.Manifest.ID == pluginID {
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		if !found {
			return nil, nil, hostapi.NewError(hostapi.CodeNotFound, fmt.Sprintf("plugin %q is not registered", pluginID))
		}
	}

	digest := PlainIntentDigest(hostapi.MethodPluginsDesiredUpdate, client.ClientID, req.Params)
	return d.RunGlobalDurable(ctx, client, hostapi.MethodPluginsDesiredUpdate, req, digest, func(effect *GlobalEffect) (any, error) {
		d.coordMu.Lock()
		effect.MarkInProgress()
		newDigest, disabled, serr := runtime.SavePluginStateCAS(statePath, pluginID, p.Enabled, p.ExpectedDigest)
		if serr != nil {
			d.coordMu.Unlock()
			switch {
			case errors.Is(serr, runtime.ErrPluginStateConflict):
				return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "plugins.json changed concurrently")
			case errors.Is(serr, runtime.ErrPluginStateInvalid):
				return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "plugins.json is invalid and must be repaired before updating")
			default:
				return nil, hostapi.NewError(hostapi.CodeInvalidArgument, serr.Error())
			}
		}
		gen := d.BumpConfigGeneration()
		d.coordMu.Unlock()
		// WP-B2: plugins.json is already durably written on disk; reconcile or context errors from
		// here onward MUST preserve settled truth (never regress to rejected).
		effect.MarkCommitted()

		// Reconcile every currently open Engine in deterministic workspaceId order WITHOUT
		// re-writing plugins.json; report per-workspace degraded/failure counts honestly.
		liveEngines := d.workspaces.Engines()
		wsIDs := make([]string, 0, len(liveEngines))
		for wsID := range liveEngines {
			wsIDs = append(wsIDs, wsID)
		}
		sort.Strings(wsIDs)

		views := make([]hostapi.PluginWorkspaceReconcileView, 0, len(wsIDs))
		for _, wsID := range wsIDs {
			eng := liveEngines[wsID]
			recErr := eng.ReconcilePluginsDesired(ctx, disabled)
			cat := eng.Plugins()
			degraded := recErr != nil || cat.StateError != ""
			failures := 0
			for _, info := range cat.Plugins {
				failures += info.Failures
				if info.State == runtime.PluginFailed {
					degraded = true
				}
			}
			if recErr != nil && failures == 0 {
				failures = 1
			}
			views = append(views, hostapi.PluginWorkspaceReconcileView{
				WorkspaceID:        wsID,
				ObservedGeneration: gen,
				Degraded:           degraded,
				FailureCount:       failures,
			})
		}
		if herr := d.checkPostEffectHook(hostapi.MethodPluginsDesiredUpdate); herr != nil {
			return nil, herr
		}

		return hostapi.PluginsDesiredUpdateResult{
			PluginID:          pluginID,
			Enabled:           p.Enabled,
			DesiredGeneration: gen,
			Digest:            newDigest,
			Workspaces:        views,
		}, nil
	})
}

func (d *Daemon) openCredentialStore() (*config.FileCredentialStore, error) {
	path, err := config.DefaultCredentialStorePath()
	if err != nil {
		return nil, err
	}
	return config.NewFileCredentialStore(path), nil
}

func (d *Daemon) resolveMCPConfigTarget(client *AuthenticatedClient, scope *hostapi.Scope, scopeKind string) (path string, resolvedKind string, eng *runtime.Engine, err error) {
	switch scopeKind {
	case hostapi.ConfigScopeGlobal:
		gdir, gerr := config.GlobalDir()
		if gerr != nil {
			return "", "", nil, hostapi.NewError(hostapi.CodePreconditionFailed, "global configuration directory is unavailable")
		}
		path, err := configfile.Select(filepath.Join(gdir, config.MCPFileName))
		if err != nil {
			return "", "", nil, invalidP4MCPConfig()
		}
		return path, hostapi.ConfigScopeGlobal, nil, nil
	case hostapi.ConfigScopeWorkspace:
		if scope == nil || strings.TrimSpace(scope.WorkspaceID) == "" {
			return "", "", nil, hostapi.NewError(hostapi.CodeInvalidArgument, "scope.workspaceId is required for workspace MCP config")
		}
		wsPath, wsEng, aerr := d.workspaces.AuthorizeWorkspace(client, scope.WorkspaceID)
		if aerr != nil {
			return "", "", nil, aerr
		}
		path, err := mcp.ProjectConfigPath(wsPath)
		if err != nil {
			return "", "", nil, invalidP4MCPConfig()
		}
		return path, hostapi.ConfigScopeWorkspace, wsEng, nil
	default:
		return "", "", nil, hostapi.NewError(hostapi.CodeInvalidArgument, "scopeKind must be \"global\" or \"workspace\"")
	}
}

func decodeStrictMCPServers(raw json.RawMessage) (map[string]mcp.Config, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "servers object is required")
	}
	if len(trimmed) > mcp.MaxConfigBytes {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "MCP servers payload exceeds runtime limit")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	var servers map[string]mcp.Config
	if err := dec.Decode(&servers); err != nil {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "invalid MCP servers JSON")
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "unexpected trailing data in MCP servers JSON")
	}
	if servers == nil {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "servers must be a JSON object")
	}
	return servers, nil
}

func rejectWorkspaceGlobalOnlyKeys(f config.File) error {
	var bad []string
	if len(f.TrustedWorkspaces) > 0 {
		bad = append(bad, "trustedWorkspaces")
	}
	if f.DisabledTools != nil {
		bad = append(bad, "disabledTools")
	}
	if f.Concurrency != nil {
		bad = append(bad, "concurrency")
	}
	if f.Execution != nil {
		bad = append(bad, "execution")
	}
	if f.Harnesses != nil {
		bad = append(bad, "harnesses")
	}
	if f.LSP != nil {
		bad = append(bad, "lsp")
	}
	if f.DAP != nil {
		bad = append(bad, "dap")
	}
	if f.Storage != nil && f.Storage.Dir != "" {
		bad = append(bad, "storage.dir")
	}
	if f.Skills != nil && len(f.Skills.Roots) != 0 {
		bad = append(bad, "skills.roots")
	}
	if len(bad) > 0 {
		return hostapi.NewError(hostapi.CodeInvalidArgument, fmt.Sprintf("workspace configuration cannot set global-only keys: %s", strings.Join(bad, ", ")))
	}
	return nil
}

func mapConfigError(err error) *hostapi.Error {
	if err == nil {
		return nil
	}
	if he, ok := hostapi.AsError(err); ok {
		return he
	}
	var ambiguous *configfile.AmbiguousError
	switch {
	case errors.As(err, &ambiguous):
		return hostapi.NewError(hostapi.CodeInvalidArgument, ambiguous.Error())
	case errors.Is(err, config.ErrTrustMembershipUnresolved):
		return hostapi.NewError(hostapi.CodePreconditionFailed, "trusted workspace membership cannot change until the previous physical membership is verified").
			WithDetails(map[string]string{"reason": "GTA_OPAQUE_MEMBERSHIP_RECOVERY_LIMITATION"})
	case errors.Is(err, config.ErrConflict):
		return hostapi.NewError(hostapi.CodePreconditionFailed, "configuration file changed concurrently")
	case errors.Is(err, config.ErrInvalidConfig):
		var ve *config.ValidationError
		if errors.As(err, &ve) {
			// ValidationError carries only pointers and schema keywords. Keep
			// the selected path, not unrelated internal error wrappers.
			var file *os.PathError
			if errors.As(err, &file) && file.Op == "config" {
				return hostapi.NewError(hostapi.CodeInvalidArgument, fmt.Sprintf("config %s: %s", file.Path, ve.Error()))
			}
			return hostapi.NewError(hostapi.CodeInvalidArgument, ve.Error())
		}
		return hostapi.NewError(hostapi.CodeInvalidArgument, err.Error())
	case errors.Is(err, config.ErrCredentialRedirect):
		return hostapi.NewError(hostapi.CodeInvalidArgument, "workspace provider cannot redirect global credentials")
	default:
		return hostapi.NewError(hostapi.CodeInternal, "configuration operation failed")
	}
}

func mapCredentialError(name string, err error) *hostapi.Error {
	if err == nil {
		return nil
	}
	if errors.Is(err, config.ErrInvalidConfig) {
		return hostapi.NewError(hostapi.CodeInvalidArgument, fmt.Sprintf("invalid credential request for %q", name))
	}
	return hostapi.NewError(hostapi.CodePreconditionFailed, "credential store operation failed")
}

// isSecretRef reports whether v is a {env:NAME} or {secret:NAME} reference rather than a literal.
func isSecretRef(v string) bool {
	if _, ok := config.SecretName(v); ok {
		return true
	}
	_, ok := config.EnvName(v)
	return ok
}

// configRequiresV19 identifies settings lost in a pre-1.9 config.File round trip.
// Both JSON and YAML can contain them. Inspect explicit values, not defaults.
func configRequiresV19(f config.File) bool {
	if f.Roles != nil || f.Skills != nil || f.Compaction != nil || f.Reasoning != nil || f.Title != nil || f.Storage != nil || f.DisabledTools != nil {
		return true
	}
	if e := f.Execution; e != nil && (e.SoftTimeoutSeconds != 0 || e.LeaseSeconds != 0 || e.Watchdog != nil || e.PathPrepend != nil || e.Env != nil) {
		return true
	}
	if f.Features != nil && f.Features.Notebooks == "auto" {
		return true
	}
	// Older omitempty encoders drop an explicit false or empty effort ladder.
	if f.DAP != nil && f.DAP.AllowEvaluate != nil && !*f.DAP.AllowEvaluate {
		return true
	}
	for _, agent := range f.Agents {
		if agent.Enabled != nil || agent.Model != nil || agent.ServiceTier != "" {
			return true
		}
	}
	for _, provider := range f.Providers {
		if provider.Settings != nil && provider.Settings.ServiceTier != "" {
			return true
		}
		for _, model := range provider.Models {
			if model.ServiceTier != "" || model.Reasoning != nil && model.Reasoning.Efforts != nil && len(model.Reasoning.Efforts) == 0 {
				return true
			}
		}
	}
	return false
}

const redactedProviderHeader = "[redacted]"

// restoreRedactedHeaders runs under coordMu on the request's private document.
// Resolve markers only from the target scope and revision, never the merged config.
// Save still performs its own CAS against concurrent external writers.
func restoreRedactedHeaders(path, expectedDigest string, parsed config.File, existingDoc *config.Document) error {
	for id, prov := range parsed.Providers {
		if prov.Settings == nil {
			continue
		}
		for key, value := range prov.Settings.Headers {
			if value != redactedProviderHeader {
				continue
			}
			if existingDoc == nil {
				doc, err := config.ReadDocument(path)
				if err != nil || doc.Digest != expectedDigest {
					return hostapi.NewError(hostapi.CodePreconditionFailed, "cannot restore headers from the expected configuration revision")
				}
				existingDoc = &doc
			}
			old := existingDoc.File.Providers[id].Settings
			if old == nil || old.Headers[key] == "" || old.Headers[key] == redactedProviderHeader {
				return hostapi.NewError(hostapi.CodeInvalidArgument, "redacted header has no stored value")
			}
			prov.Settings.Headers[key] = old.Headers[key]
		}
	}
	return nil
}

func redactConfigFile(f config.File, minor int) config.File {
	f.Harnesses, f.ACP = nil, nil
	if f.Execution != nil && (f.Execution.Env != nil || f.Execution.PathPrepend != nil) {
		execution := *f.Execution
		execution.PathPrepend, execution.Env = nil, nil
		f.Execution = &execution
	}
	if minor < 9 && f.Features != nil && f.Features.Notebooks == "auto" {
		features := *f.Features
		features.Notebooks = ""
		f.Features = &features
	}
	if len(f.Providers) == 0 {
		return f
	}
	out := f
	out.Providers = make(map[string]config.Provider, len(f.Providers))
	for id, prov := range f.Providers {
		cp := prov
		if prov.Settings != nil && len(prov.Settings.Headers) > 0 {
			settings := *prov.Settings
			settings.Headers = make(map[string]string, len(prov.Settings.Headers))
			for k, v := range prov.Settings.Headers {
				if v != "" && !isSecretRef(v) {
					v = redactedProviderHeader
				}
				settings.Headers[k] = v
			}
			cp.Settings = &settings
		}
		out.Providers[id] = cp
	}
	return out
}

const redactedMCPValue = "[redacted]"

func redactMCPServers(servers map[string]mcp.Config) map[string]mcp.Config {
	mask := func(values map[string]string) map[string]string {
		out := maps.Clone(values)
		for key, value := range out {
			if !isSecretRef(value) {
				out[key] = redactedMCPValue
			}
		}
		return out
	}
	out := make(map[string]mcp.Config, len(servers))
	for id, cfg := range servers {
		cfg.Headers, cfg.Env = mask(cfg.Headers), mask(cfg.Env)
		out[id] = cfg
	}
	return out
}

// A legacy document marker preserves only a masked slot on the same server,
// never a value from another scope, revision, endpoint or executable. Resolve
// on the private request under coordMu; publication still checks the disk CAS.
func restoreMCPValues(path, kind, expected string, servers map[string]mcp.Config) error {
	masked := func(values map[string]string) bool {
		for _, value := range values {
			if value == redactedMCPValue {
				return true
			}
		}
		return false
	}
	var current map[string]mcp.Config
	for id, cfg := range servers {
		if id != strings.TrimSpace(id) || cfg.ID != "" && cfg.ID != id {
			return invalidP4MCPConfig()
		}
		if !masked(cfg.Env) && !masked(cfg.Headers) {
			continue
		}
		if current == nil {
			var err error
			current, _, err = readMCPConfigRevision(path, kind, &expected)
			if err != nil {
				return err
			}
		}
		old, exists := current[id]
		if !exists || old.Transport != cfg.Transport || old.Command != cfg.Command || old.URL != cfg.URL ||
			old.Command != strings.TrimSpace(cfg.Command) || old.URL != strings.TrimSpace(cfg.URL) || !slices.Equal(old.Args, cfg.Args) {
			return invalidP4MCPConfig()
		}
		for _, slots := range []struct{ next, prior map[string]string }{{cfg.Env, old.Env}, {cfg.Headers, old.Headers}} {
			for key, value := range slots.next {
				if value != redactedMCPValue {
					continue
				}
				original, ok := slots.prior[key]
				if !ok || original == redactedMCPValue || isSecretRef(original) {
					return invalidP4MCPConfig()
				}
				slots.next[key] = original
			}
		}
	}
	return nil
}

package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/internal/safefs"
)

func (d *Daemon) handleMCPConfigScopeGet(_ context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.MCPConfigScopeGetRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	d.coordMu.Lock()
	defer d.coordMu.Unlock()

	globalPath, _, _, err := d.resolveMCPConfigTarget(client, nil, hostapi.ConfigScopeGlobal)
	if err != nil {
		return nil, nil, err
	}
	var local map[string]mcp.Config
	var localDigest string
	trusted := false
	if p.Scope != nil || p.ScopeKind != hostapi.ConfigScopeGlobal {
		path, _, engine, err := d.resolveMCPConfigTarget(client, p.Scope, hostapi.ConfigScopeWorkspace)
		if err != nil || engine == nil {
			return nil, nil, hostapi.NewError(hostapi.CodeNotFound, "")
		}
		local, localDigest, err = readP4MCPConfig(path, hostapi.ConfigScopeWorkspace, nil)
		if err != nil {
			return nil, nil, err
		}
		cfg, err := config.Load(engine.StateInfo().Workspace)
		trusted = err == nil && cfg.Effective().Trusted
	}
	global, globalDigest, err := readP4MCPConfig(globalPath, hostapi.ConfigScopeGlobal, nil)
	if err != nil {
		return nil, nil, err
	}

	// A view can change when the other layer or trust changes, even without
	// a daemon generation bump. Only a physical file digest is a write CAS.
	revision := p4MCPDigest([]byte(strings.Join([]string{p.ScopeKind, globalDigest, localDigest, strconv.FormatBool(trusted)}, "\x00")))
	view := hostapi.MCPConfigScopeView{
		ScopeKind: p.ScopeKind, ScopeRevision: revision, ConfigGeneration: strconv.FormatUint(d.ConfigGeneration(), 10),
		Records: []hostapi.MCPConfigRecordView{},
	}
	switch p.ScopeKind {
	case hostapi.ConfigScopeGlobal:
		view.ScopeDigest = globalDigest
	case hostapi.ConfigScopeWorkspace:
		view.ScopeDigest = localDigest
	case mcp.ScopeEffective:
		view.ScopeDigest = revision
	default:
		return nil, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "")
	}

	// Mirror Registry.ConfigsScope using the disk snapshot, not potentially
	// stale live configs. A project-only blocked record stays visible.
	add := func(scope string, servers map[string]mcp.Config) {
		for id, server := range servers {
			_, hasGlobal := global[id]
			_, hasLocal := local[id]
			effective := hostapi.ConfigScopeGlobal
			if hasLocal && (trusted || !hasGlobal) {
				effective = hostapi.ConfigScopeWorkspace
			}
			if p.ScopeKind != scope && !(p.ScopeKind == mcp.ScopeEffective && scope == effective) {
				continue
			}
			record := p4MCPConfigRecord(server)
			record.Scope = scope
			record.EffectiveScope = effective
			record.Shadowed = scope != effective
			record.BlockedByTrust = scope == hostapi.ConfigScopeWorkspace && !trusted
			view.Records = append(view.Records, record)
		}
	}
	add(hostapi.ConfigScopeGlobal, global)
	add(hostapi.ConfigScopeWorkspace, local)
	slices.SortFunc(view.Records, func(a, b hostapi.MCPConfigRecordView) int {
		return strings.Compare(a.ServerID, b.ServerID)
	})
	return view, nil, nil
}

func p4MCPConfigRecord(c mcp.Config) hostapi.MCPConfigRecordView {
	masked := func(values map[string]string) map[string]hostapi.MCPConfigMaskedValue {
		out := make(map[string]hostapi.MCPConfigMaskedValue, len(values))
		for key, value := range values {
			out[key] = hostapi.MCPConfigMaskedValue{Masked: value != ""}
		}
		return out
	}
	tools := make(map[string]hostapi.MCPConfigTool, len(c.Tools))
	for key, tool := range c.Tools {
		tools[key] = hostapi.MCPConfigTool(tool)
	}
	transport := string(c.Transport)
	if transport == "" {
		transport = mcp.TransportStdio
	}
	return hostapi.MCPConfigRecordView{
		ServerID: c.ID, Name: c.Name, Transport: transport,
		CommandMasked: c.Command != "", ArgsMasked: len(c.Args) != 0, URLMasked: c.URL != "",
		Headers: masked(c.Headers), Env: masked(c.Env),
		ProtocolMode: string(c.ProtocolMode), Disabled: c.Disabled, HostOnly: c.HostOnly,
		Tools: tools, Include: append([]string{}, c.Include...), Session: (*hostapi.MCPConfigSession)(c.Session),
	}
}

func p4MCPDigest(raw []byte) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256(raw))
}

// Read a bounded, pinned image. Check the exact bytes before parsing: even
// an invalid external edit supersedes the client's CAS. Refuse fields the
// typed writer would silently discard rather than overwrite a newer format.
func readP4MCPConfig(path, kind string, expected *string) (map[string]mcp.Config, string, error) {
	if kind == hostapi.ConfigScopeGlobal {
		parent, err := safefs.CanonicalCatalogDirectory(filepath.Dir(path))
		if err != nil {
			return nil, "", invalidP4MCPConfig()
		}
		path = filepath.Join(parent, filepath.Base(path))
	}
	var raw []byte
	var present bool
	pin, err := safefs.PinCatalogDocument(path)
	if err == nil {
		defer pin.Close()
		raw, present, err = pin.Read(mcp.MaxConfigBytes)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, "", invalidP4MCPConfig()
	}
	digest := ""
	if present {
		digest = p4MCPDigest(raw)
	}
	if expected != nil && *expected != digest {
		return nil, "", hostapi.NewError(hostapi.CodePreconditionFailed, "MCP configuration changed concurrently")
	}
	if !present {
		return map[string]mcp.Config{}, "", nil
	}
	var doc struct {
		Servers map[string]map[string]json.RawMessage `json:"servers,omitempty"`
	}
	if host.DecodeStrict(raw, &doc) != nil || len(doc.Servers) > mcp.MaxServers {
		return nil, "", invalidP4MCPConfig()
	}
	servers := make(map[string]mcp.Config, len(doc.Servers))
	for id, fields := range doc.Servers {
		// mcp.json permits the map key to supply the otherwise required id.
		// Keep all other fields strict, including duplicate nested map keys.
		if _, ok := fields["id"]; !ok {
			fields["id"], _ = json.Marshal(id)
		}
		record, err := json.Marshal(fields)
		var c mcp.Config
		if err != nil || host.DecodeStrict(record, &c) != nil || c.ID != id {
			return nil, "", invalidP4MCPConfig()
		}
		if c.ProtocolMode == "" {
			c.ProtocolMode = mcp.ModeLegacy
		}
		if !host.ValidP4MCPConfig(c) {
			return nil, "", invalidP4MCPConfig()
		}
		servers[id] = c
	}
	return servers, digest, nil
}

func (d *Daemon) handleMCPConfigRecordUpsert(ctx context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.MCPConfigRecordUpsertRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	return d.runP4Global(ctx, client, req, func(effect *GlobalEffect) (any, error) {
		return d.writeP4MCPConfig(ctx, client, effect, mcpConfigWrite{
			scope: p.Scope, kind: p.ScopeKind, expected: p.ExpectedDigest,
			record: &p4MCPRecordEdit{id: p.Record.ServerID, patch: &p.Record},
		})
	})
}

func (d *Daemon) handleMCPConfigRecordDelete(ctx context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.MCPConfigRecordDeleteRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	return d.runP4Global(ctx, client, req, func(effect *GlobalEffect) (any, error) {
		return d.writeP4MCPConfig(ctx, client, effect, mcpConfigWrite{
			scope: p.Scope, kind: p.ScopeKind, expected: p.ExpectedDigest,
			record: &p4MCPRecordEdit{id: p.ServerID},
		})
	})
}

func (d *Daemon) writeP4MCPConfig(ctx context.Context, client *AuthenticatedClient, effect *GlobalEffect, w mcpConfigWrite) (any, error) {
	commit, err := d.commitMCPConfig(ctx, client, effect, w)
	if err != nil {
		return nil, err
	}
	return hostapi.MCPConfigRecordMutationResult{
		Persisted: hostapi.MCPConfigPersisted{Digest: commit.digest, ConfigGeneration: strconv.FormatUint(commit.generation, 10)},
		Reload:    commit.reload,
	}, nil
}

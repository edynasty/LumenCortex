package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"github.com/edynasty/LumenCortex/runtime"
)

const p4DiscoveryFile = "debug-discovery.json"

type p4Preference struct {
	Discover bool   `json:"discover"`
	Revision string `json:"revision"`
}

func p4ReadPreference(dir string) (p4Preference, []byte, error) {
	var pref p4Preference
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return pref, nil, err
	}
	fs, err := safefs.Open(root)
	if err != nil {
		return pref, nil, err
	}
	defer fs.Close()
	raw, err := fs.ReadFile(p4DiscoveryFile, 1024)
	if errors.Is(err, os.ErrNotExist) {
		return pref, nil, nil
	}
	if err != nil {
		return pref, nil, err
	}
	if err = host.DecodeStrict(raw, &pref); err != nil || !hostapi.ValidP4Digest(pref.Revision) {
		return p4Preference{}, nil, hostapi.NewError(hostapi.CodePreconditionFailed, "")
	}
	return pref, raw, nil
}

// Invalid host configuration never falls through to a different adapter.
// It disables discovery and remains distinguishable from no configuration.
func p4DebugOptions(dir string) (*runtime.DebugOptions, string, bool) {
	if dir == "" {
		return nil, "none", false
	}
	if path := os.Getenv("LCX_DEBUG_CONFIG"); path != "" {
		if !filepath.IsAbs(path) {
			return nil, "environment", true
		}
		parent, err := filepath.EvalSymlinks(filepath.Dir(path))
		if err != nil {
			return nil, "environment", true
		}
		fs, err := safefs.Open(parent)
		if err != nil {
			return nil, "environment", true
		}
		defer fs.Close()
		raw, err := fs.ReadFile(filepath.Base(path), 1<<20)
		if err != nil {
			return nil, "environment", true
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		var options *runtime.DebugOptions
		if dec.Decode(&options) != nil || options == nil || dec.Decode(new(any)) != io.EOF {
			return nil, "environment", true
		}
		return options, "environment", false
	}
	pref, _, err := p4ReadPreference(dir)
	if err != nil {
		return nil, "preference", true
	}
	if pref.Discover {
		return &runtime.DebugOptions{Discover: true}, "preference", false
	}
	return nil, "none", false
}

func (d *Daemon) handleDebugDAPHost(_ context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var in hostapi.DebugDAPHostRequest
	if err := host.DecodeStrict(req.Params, &in); err != nil {
		return nil, nil, err
	}
	d.coordMu.Lock()
	pref, _, err := p4ReadPreference(d.paths.StateDir)
	d.coordMu.Unlock()
	view := hostapi.DebugDAPHostView{Environment: os.Getenv("LCX_DEBUG_CONFIG") != "", DiscoverPreference: pref.Discover, Revision: pref.Revision, EffectiveSource: "none", DiscoveryFailed: err != nil, Adapters: []hostapi.DebugDAPAdapterView{}}
	if in.Scope == nil {
		_, source, failed := p4DebugOptions(d.paths.StateDir)
		view.EffectiveSource = source
		view.DiscoveryFailed = view.DiscoveryFailed || failed
		return view, nil, nil
	}
	m := d.workspaces
	m.mu.Lock()
	entry := m.byID[in.Scope.WorkspaceID]
	if entry == nil || entry.engine == nil || !client.WorkspaceAllowed(entry.canonicalPath, in.Scope.WorkspaceID) {
		m.mu.Unlock()
		return nil, nil, hostapi.NewError(hostapi.CodeNotFound, "")
	}
	eng := entry.engine
	view.EffectiveSource = entry.debugSource
	view.DiscoveryFailed = view.DiscoveryFailed || entry.debugFailed
	m.mu.Unlock()
	for _, a := range eng.DebugAdapters() {
		if !hostapi.ValidP4ID(a.ID) {
			view.DiscoveryFailed = true
			continue
		}
		adapter := hostapi.DebugDAPAdapterView{ID: a.ID, Available: a.Available, Preset: a.Preset}
		if hostapi.ValidP4ID(a.Language) {
			adapter.Language = a.Language
		}
		if hostapi.ValidP4ID(a.Version) {
			adapter.Version = a.Version
		}
		if !a.Available && a.Reason != "" {
			adapter.Reason = "adapter unavailable"
			view.DiscoveryFailed = true
		}
		view.Adapters = append(view.Adapters, adapter)
	}
	return view, nil, nil
}

func (d *Daemon) handleDebugDAPDiscoverySet(ctx context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var in hostapi.DebugDAPDiscoverySetRequest
	if err := host.DecodeStrict(req.Params, &in); err != nil {
		return nil, nil, err
	}
	return d.runP4Global(ctx, client, req, func(effect *GlobalEffect) (any, error) {
		d.coordMu.Lock()
		defer d.coordMu.Unlock()
		pref, before, err := p4ReadPreference(d.paths.StateDir)
		if err != nil || pref.Revision != in.ExpectedRevision {
			return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "")
		}
		root, err := filepath.EvalSymlinks(d.paths.StateDir)
		if err != nil {
			return nil, hostapi.NewError(hostapi.CodeUnavailable, "")
		}
		fs, err := safefs.Open(root)
		if err != nil {
			return nil, hostapi.NewError(hostapi.CodeUnavailable, "")
		}
		defer fs.Close()
		// Chain revisions to avoid ABA when a setting is toggled twice.
		sum := sha256.Sum256([]byte(strings.Join([]string{pref.Revision, req.Command.CommandNamespace, req.Command.CommandID}, "\x00")))
		next := p4Preference{Discover: in.Discover, Revision: "sha256:" + hex.EncodeToString(sum[:])}
		raw, _ := json.Marshal(next)
		release, err := holdP4Global(ctx)
		if err != nil {
			return nil, err
		}
		effect.MarkInProgress()
		err = fs.CompareAndSwap(p4DiscoveryFile, before, raw, before != nil)
		release()
		if err != nil {
			return nil, markPreEffect(hostapi.NewError(hostapi.CodePreconditionFailed, ""))
		}
		effect.MarkCommitted()
		if err := d.checkPostEffectHook(hostapi.MethodDebugDAPDiscoverySet); err != nil {
			return nil, err
		}
		return hostapi.DebugDAPDiscoveryResult{Discover: in.Discover, Revision: next.Revision, EffectiveOnNextOpen: true}, nil
	})
}

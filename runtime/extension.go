package runtime

import (
	"context"
	"errors"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/internal/workflow"
)

type debugGrantSource uint8

const (
	debugHost      debugGrantSource = iota // SetDebugGrant, including an explicit veto
	debugBinding                           // binding configuration or slash command
	debugAutomatic                         // use_extension describe
)

type debugAuthority struct {
	DebugGrant
	source debugGrantSource
}

func notebookIndexAllowed(mode config.NotebookMode, allow, deny []string, wf *workflow.Snapshot) bool {
	allowed := func(names []string) bool {
		return toolset.ExtensionAllowed("notebook_list", names, deny) &&
			(mode != "auto" || toolset.ExtensionAllowed(toolset.ToolUseExtension, names, deny))
	}
	if !allowed(allow) {
		return false
	}
	if wf != nil {
		// An incomplete persisted snapshot grants no access to the index.
		if wf.Definition == nil || wf.Definition.Actions[wf.CurrentAction] == nil {
			return false
		}
		if tools := wf.Definition.Actions[wf.CurrentAction].AllowedTools; tools != nil {
			return allowed(*tools)
		}
	}
	return true
}

// ReleaseDebugGrant retires an enabled grant without clearing a veto.
func (e *Engine) ReleaseDebugGrant(ctx context.Context, id string) error {
	if e.dapManager == nil {
		return ErrDebugDisabled
	}
	if err := e.runtimeEventAccess(ctx, id); err != nil {
		return err
	}
	e.dapMu.Lock()
	if !e.dapGrants[id].Enabled {
		e.dapMu.Unlock()
		return nil
	}
	delete(e.dapGrants, id)
	cleanup := e.dapManager.RevokeOwner(id)
	e.dapMu.Unlock()
	return cleanup()
}

// ApplyDebugBinding reconciles a session binding's configuration and optional
// /debug choice. A nil configuration releases the binding, not a host grant.
func (e *Engine) ApplyDebugBinding(ctx context.Context, id string, eff *config.Effective, requested *bool) error {
	if e.dapManager == nil {
		return ErrDebugDisabled
	}
	if err := e.runtimeEventAccess(ctx, id); err != nil {
		return err
	}
	var allowed DebugGrant
	if eff != nil {
		allowed = ConfiguredDebugGrant(*eff, true)
	}
	e.dapMu.Lock()
	old, exists := e.dapGrants[id]
	next := debugAuthority{source: debugBinding}
	keep := true
	switch {
	case exists && old.source == debugHost:
		// Never turn a host restriction into a discoverable absence.
		next = old
		if allowed.Enabled && old.Enabled {
			next.Enabled = config.Enabled(requested, true)
			next.AllowAttach = next.Enabled && old.AllowAttach && allowed.AllowAttach
			next.AllowEvaluate = next.Enabled && old.AllowEvaluate && allowed.AllowEvaluate
		}
	case exists && !old.Enabled && !config.Enabled(requested, false):
		// Only an explicit /debug on can lift a binding veto after rebind.
		next = old
	case !allowed.Enabled:
		keep = false
	case requested != nil:
		if *requested {
			next.DebugGrant = allowed
		}
	case eff.Features.DAP == "always":
		next.DebugGrant = allowed
	case eff.Features.DAP == "auto" && old.source == debugAutomatic && old.DebugGrant == allowed:
		next = old
	default:
		// An equally permissive always grant still cannot skip describe.
		keep = false
	}
	if !keep {
		delete(e.dapGrants, id)
	} else if !exists || old != next {
		e.dapGrants[id] = next
	}
	var cleanup func() error
	if old.Enabled && (!next.Enabled || old.AllowAttach && !next.AllowAttach || old.AllowEvaluate && !next.AllowEvaluate) {
		cleanup = e.dapManager.RevokeOwner(id)
	}
	e.dapMu.Unlock()
	if cleanup != nil {
		return cleanup()
	}
	return nil
}

func (e *Engine) bindExtensions(ctx context.Context, p toolPlan, eff *config.Effective, set *toolset.Set, preview bool) error {
	id := p.sessionID
	opts := toolset.ExtensionOptions{Allow: p.allow, Deny: p.deny}
	if eff.Features.Notebooks == "auto" {
		opts.Notebook = newNotebookAccess(e, id, p.runID)
	} else if !preview {
		e.notebookActive.Delete(id)
	}
	var grant DebugGrant
	if e.dapManager != nil && id != "" {
		auto := eff.Features.DAP == "auto"
		if auto && p.trusted && p.policy == toolset.PolicyFull && eff.Trusted {
			for _, a := range e.DebugAdapters() {
				if a.Available {
					opts.AdapterIDs = append(opts.AdapterIDs, a.ID)
				}
			}
			if len(opts.AdapterIDs) != 0 {
				grant = ConfiguredDebugGrant(*eff, true)
			}
		}
		e.dapMu.Lock()
		current, exists := e.dapGrants[id]
		var cleanup func() error
		if !preview && current.source == debugAutomatic && current.DebugGrant != grant {
			delete(e.dapGrants, id)
			exists = false
			cleanup = e.dapManager.RevokeOwner(id)
		}
		e.dapMu.Unlock()
		if cleanup != nil {
			if err := cleanup(); err != nil {
				return err
			}
		}
		if grant.Enabled && (!exists || current.Enabled) {
			opts.Debugger = runDebugger{engine: e, life: ctx, sessionID: id, runID: p.runID}
		} else if !auto && current.source != debugAutomatic {
			if err := e.debugTools(ctx, id, p.runID, p.policy, p.trusted, set); err != nil {
				return err
			}
		}
	}
	opts.Access = func(call context.Context, domain string, describe bool) error {
		if preview || id == "" {
			return errors.New("extensions require a running session")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if domain == "notebook" {
			if describe {
				e.notebookActive.Store(id, struct{}{})
			} else if _, active := e.notebookActive.Load(id); !active {
				return toolset.ErrExtensionInactive
			}
			return nil
		}
		if !grant.Enabled || domain != "debugger" {
			return toolset.ErrExtensionDisabled
		}
		if err := e.runtimeEventAccess(call, id); err != nil {
			return err
		}
		e.dapMu.Lock()
		defer e.dapMu.Unlock()
		if err := call.Err(); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if e.dapContext.Err() != nil {
			return toolset.ErrExtensionDisabled
		}
		if current, exists := e.dapGrants[id]; exists {
			// Even a second describe must not upgrade or undo host authority.
			if !current.Enabled {
				return toolset.ErrExtensionDisabled
			}
			return nil
		}
		if !describe {
			return toolset.ErrExtensionInactive
		}
		e.dapGrants[id] = debugAuthority{DebugGrant: grant, source: debugAutomatic}
		return nil
	}
	return set.BindExtensions(opts)
}

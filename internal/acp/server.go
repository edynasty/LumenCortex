package acp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/mcp"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// Bind warnings and concurrent prompt diagnostics can share a non-thread-safe writer.
type diagnosticWriter struct {
	mu  sync.Mutex
	out io.Writer
}

func (w *diagnosticWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.out.Write(p)
}

type server struct {
	*connection
	factory      lcx.ProviderFactory
	diagnostics  io.Writer
	initialized  bool
	sessions     map[string]*binding
	workspaces   map[string]*workspace
	catalogReady chan catalogRefresh // only the dispatcher touches the bindings
	warmers      sync.WaitGroup
}

type workspace struct {
	cwd      string
	mu       sync.Mutex
	engine   *lcx.Engine
	visible  bool               // a catalog-only Engine must not widen an unfiltered session/list
	stopWarm context.CancelFunc // dispatcher-owned
}

func (w *workspace) open(ctx context.Context, factory lcx.ProviderFactory) (*lcx.Engine, *rpcError) {
	return w.openEngine(ctx, factory, true)
}

func (w *workspace) openEngine(ctx context.Context, factory lcx.ProviderFactory, visible bool) (*lcx.Engine, *rpcError) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.engine == nil {
		// Keep a stable, inert manager even if DAP is off today. Only a trusted
		// prompt or /debug can initialize its catalog, never a list or rebind.
		e, err := lcx.OpenContext(ctx, lcx.Options{Workspace: w.cwd, ProviderFactory: factory, DeferScheduler: true, Debug: lcx.DeferredDebug()})
		if err != nil {
			return nil, failed("Cannot open workspace; check LumenCortex configuration and state access")
		}
		w.engine = e
	}
	w.visible = w.visible || visible
	return w.engine, nil
}

func (s *server) workspace(path string) (*workspace, *rpcError) {
	if !filepath.IsAbs(path) {
		return nil, invalid("cwd must be an absolute directory path")
	}
	cwd, err := lcx.CanonicalWorkspacePath(path)
	if err != nil {
		return nil, invalid("cwd is not an accessible directory")
	}
	w := s.workspaces[cwd]
	if w == nil {
		w = &workspace{cwd: cwd}
		s.workspaces[cwd] = w
	}
	return w, nil
}

func (s *server) close() error {
	for _, w := range s.workspaces {
		if w.stopWarm != nil {
			w.stopWarm()
		}
	}
	s.warmers.Wait()
	for _, b := range s.sessions {
		b.stop(true)
		b.detach()
	}
	var errs []error
	for _, w := range s.workspaces {
		if w.engine != nil {
			if err := w.engine.Close(); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

type binding struct {
	id             string
	ws             *workspace
	selection      selection
	commands       []slashCommand
	agentID        string
	trusted        bool
	execAlways     bool
	debug          *bool
	debugGranted   bool
	servers        []mcp.Config
	approved       map[string]bool     // only for this immutable set of client server definitions
	draft          *lcx.SessionOptions // first commit and /space synchronize via mu
	draftSpace     int                 // no inbox until the first user row exists
	meter          usageMeter
	mu             sync.Mutex
	active         *turn
	detached       bool
	lastTitle      string // owned by the active turn, otherwise protected by mu
	stopLeaseHints func() // released only after the active turn has joined
}

type turn struct {
	cancel         context.CancelFunc
	done           chan struct{}
	pendingTitle   *lcx.Engine // invalidation only; guarded by binding.mu
	pendingCatalog bool        // refresh only after the prompt releases its picker
}

func (b *binding) stop(join bool) {
	b.mu.Lock()
	t := b.active
	b.mu.Unlock()
	if t != nil {
		t.cancel()
		if join {
			<-t.done
		}
	}
}

func (b *binding) detach() {
	b.mu.Lock()
	b.detached = true
	b.mu.Unlock()
	if b.stopLeaseHints != nil {
		b.stopLeaseHints()
		b.stopLeaseHints = nil
	}
}

func (b *binding) busy() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.active != nil
}

var (
	busy     = &rpcError{-32010, "A prompt is already running for this session"}
	notFound = &rpcError{-32002, "Session not found in this workspace"}
)

type params struct {
	Version int               `json:"protocolVersion"`
	Cwd     string            `json:"cwd"`
	ID      string            `json:"sessionId"`
	Servers []json.RawMessage `json:"mcpServers"`
	Cursor  string            `json:"cursor"`
	Mode    string            `json:"modeId"`
	Model   string            `json:"modelId"`
	Option  string            `json:"configId"`
	Value   string            `json:"value"`
	Prompt  []json.RawMessage `json:"prompt"`
}

func (s *server) dispatch(ctx context.Context, f frame) *rpcError {
	var p params
	if len(f.Params) > 0 && json.Unmarshal(f.Params, &p) != nil {
		return invalid("Invalid ACP parameters")
	}
	if f.Method == "initialize" {
		if p.Version < 1 {
			return invalid("protocolVersion is required")
		}
		s.initialized = true
		// Standard initialize precedes the first cwd. Consult the global catalog
		// in that case; never infer a workspace from the launch directory.
		capabilities := map[string]bool{"embeddedContext": true}
		if p.Cwd == "" || filepath.IsAbs(p.Cwd) {
			if cfg, err := config.Load(p.Cwd); err == nil {
				for _, m := range cfg.Effective().Catalog {
					if m.ToolCalling && slices.Contains(m.InputModalities, "image") {
						capabilities["image"] = true
						break
					}
				}
			}
		}
		s.reply(f.ID, map[string]any{
			"protocolVersion": 1,
			"agentInfo":       map[string]any{"name": "lumencortex", "title": "LumenCortex", "version": lcx.GoRuntimePreviewVersion},
			"authMethods":     []any{},
			"agentCapabilities": map[string]any{
				"loadSession":         true,
				"mcpCapabilities":     map[string]bool{"http": true, "sse": true},
				"promptCapabilities":  capabilities,
				"sessionCapabilities": map[string]any{"list": struct{}{}, "resume": struct{}{}, "close": struct{}{}},
			},
		}, nil)
		return nil
	}
	if !s.initialized {
		return &rpcError{-32002, "Initialize the ACP connection first"}
	}
	switch f.Method {
	case "session/new", "session/load", "session/resume":
		return s.bind(ctx, f, p)
	case "session/list":
		return s.list(ctx, f.ID, p)
	case "session/close", "session/cancel", "session/prompt", "session/set_mode", "session/set_model", "session/set_config_option":
	default:
		return &rpcError{-32601, "Method not found"}
	}
	b := s.sessions[p.ID]
	if b == nil {
		return notFound
	}
	switch f.Method {
	case "session/close", "session/cancel":
		closing := f.Method == "session/close"
		b.stop(closing)
		if closing {
			if err := b.revokeDebug(ctx); err != nil {
				return failed("Cannot release debugger")
			}
			b.detach()
			delete(s.sessions, p.ID)
		}
		if f.ID != nil {
			s.reply(f.ID, struct{}{}, nil)
		}
		return nil
	case "session/prompt":
		return s.prompt(ctx, f.ID, b, p.Prompt)
	default:
		if b.busy() {
			return busy
		}
		key, value := p.Option, p.Value
		switch f.Method {
		case "session/set_model":
			key, value = "model", p.Model
		case "session/set_mode":
			key, value = "mode", p.Mode
		}
		// Never re-authorize a cached external route after trust, config or
		// binary identity changed. Pinned LCX sessions need no external I/O.
		if problem := s.setOption(ctx, b, key, value); problem != nil {
			return problem
		}
		if b.selection.external.id != "" {
			b.approved, b.execAlways = nil, false
		}
		if b.selection.external.id != "" || key == "mode" && value != "full" {
			b.clearDebugRequest()
			if err := b.revokeDebug(ctx); err != nil {
				return failed("Cannot release debugger")
			}
		}
		options := s.notifySelection(ctx, b, key, value)
		result := map[string]any{}
		if f.Method == "session/set_config_option" {
			result["configOptions"] = options
		}
		s.reply(f.ID, result, nil)
		return nil
	}
}

// Both slash commands and ACP pickers must replace the client's entire set of
// options and refresh its context gauge before acknowledging a route change.
func (s *server) notifySelection(ctx context.Context, b *binding, key, value string) any {
	if key == "mode" {
		s.updateContext(ctx, b.id, map[string]any{"sessionUpdate": "current_mode_update", "currentModeId": value})
	}
	options := s.notifyOptions(ctx, b)
	if b.selection.external.id != "" {
		s.setCommands(ctx, b, []slashCommand{})
	} else {
		if key == "model" {
			s.updateWindow(ctx, b)
		}
		s.commandConfig(ctx, b)
	}
	return options
}

func (s *server) notifyOptions(ctx context.Context, b *binding) any {
	options := b.selection.describe()["configOptions"]
	s.updateContext(ctx, b.id, map[string]any{"sessionUpdate": "config_option_update", "configOptions": options})
	return options
}

func (s *server) bind(ctx context.Context, f frame, p params) *rpcError {
	w, problem := s.workspace(p.Cwd)
	if problem != nil {
		return problem
	}
	servers, problem := clientServers(w.cwd, p.Servers, s.diagnostics)
	if problem != nil {
		return problem
	}
	b := &binding{id: p.ID, ws: w, servers: servers}
	cfg, err := config.Load(w.cwd)
	if err != nil {
		return configurationError
	}
	effective := pickerCatalog(cfg)
	for _, warning := range effective.Warnings {
		fmt.Fprintln(s.diagnostics, "lcx: warning:", warning.Message)
	}
	var pinned config.ModelRef
	var executor string
	var agentID string
	var e *lcx.Engine
	var prev *binding
	if f.Method == "session/new" {
		b.draft = &lcx.SessionOptions{}
		b.id, err = b.draft.ReserveID()
		if err != nil {
			return failed("Could not allocate a session ID")
		}
	} else {
		if b.id == "" || len(b.id) > 128 {
			return invalid("Invalid sessionId")
		}
		prev = s.sessions[b.id]
		if prev != nil {
			if prev.ws != w {
				return notFound
			}
			if prev.busy() {
				return busy
			}
			b.draft, b.draftSpace = prev.draft, prev.draftSpace
		}
	}
	if b.draft == nil {
		e, problem = w.open(ctx, s.factory)
		if problem != nil {
			return problem
		}
		infos, err := visibleSessions(ctx, e, []string{b.id})
		if err != nil {
			return failed("Cannot read session")
		}
		if len(infos) == 0 {
			return notFound
		}
		pinned = config.ModelRef(infos[0].ModelRef)
		agentID = infos[0].Agent
		// The fenced membership projection deliberately excludes usage.
		_, info, err := e.Session(ctx, b.id)
		if err != nil {
			return failed("Cannot read session usage")
		}
		b.meter.resume(info.Usage, prev)
		executor = cmp.Or(info.Harness, "lcx")
	}
	b.selection, err = newSelection(effective, cmp.Or(os.Getenv("LCX_ACP_DEFAULT_MODE"), "full"), pinned, agentID)
	if err != nil {
		return failed("Invalid LCX_ACP_DEFAULT_MODE; expected full, workspace or read-only")
	}
	b.trusted = effective.Trusted
	b.selection.pinned = executor
	var catalog []lcx.HarnessCatalogEntry
	if executor != "lcx" && effective.ExposesHarnesses() {
		catalog = lcx.CachedHarnessCatalog(effective)
		b.selection.replacePeers(harnessPickers(catalog))
	}
	if executor != "" && executor != "lcx" {
		if !exposesHarness(effective, executor) {
			return harnessUnavailable
		}
		state, err := e.HarnessState(ctx, b.id)
		if err != nil || state.Harness != executor {
			return harnessUnavailable
		}
		b.selection.external = harnessRoute{id: executor, saved: state.Settings}
	}
	if prev != nil {
		// Transfer choices, never the previous catalog or execution and MCP
		// approvals. A server name is not proof of an unchanged definition.
		b.selection.restore(prev.selection)
		b.debug, b.debugGranted = prev.debug, prev.debugGranted
		if b.selection.external.id != "" || !lcx.ConfiguredDebugGrant(effective, true).Enabled {
			b.clearDebugRequest()
		}
	}
	if f.Method == "session/load" && e != nil {
		if err := replay(ctx, e, b.id, w.cwd, func(u map[string]any) { s.update(b.id, u) }); err != nil {
			return failed("Cannot replay session")
		}
	}
	if prev != nil {
		if b.debugGranted {
			if err := b.applyDebug(ctx, e, effective); err != nil {
				return failed("Cannot refresh debugger")
			}
		}
		prev.detach()
	}
	b.agentID = agentID
	s.sessions[b.id] = b
	result := b.selection.describe()
	if f.Method == "session/new" {
		result["sessionId"] = b.id
	}
	s.reply(f.ID, result, nil)
	if b.selection.external.id != "" {
		s.setCommands(ctx, b, []slashCommand{})
	} else {
		s.setCommands(ctx, b, availableCommands(ctx, effective))
		if e != nil {
			s.watchLeaseHints(e, b)
		}
	}
	if lcx.HarnessCatalogNeedsRefresh(catalog) {
		s.warmCatalog(ctx, w)
	}
	return nil
}

package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/acpclient"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/diag"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/protocol"
)

// The values in a harness catalog are opaque to LCX: even similarly named
// models, efforts and modes are not native provider or authorization settings.
type HarnessSetting = acpclient.Setting
type HarnessChoice = acpclient.Choice
type HarnessOption = acpclient.Option
type HarnessPermissionOption = acpclient.PermissionOption
type HarnessPermission = acpclient.Permission
type HarnessActivity = acpclient.Activity

type HarnessView struct {
	Harness       string             `json:"harness"`
	Status        string             `json:"status"`
	Version       string             `json:"version,omitempty"`
	RunID         string             `json:"runId,omitempty"`
	Text          string             `json:"text,omitempty"`
	Thought       string             `json:"thought,omitempty"`
	ConfigOptions []HarnessOption    `json:"configOptions,omitempty"`
	Settings      []HarnessSetting   `json:"settings,omitempty"`
	Activities    []HarnessActivity  `json:"activities,omitempty"`
	Permission    *HarnessPermission `json:"permission,omitempty"`
}

func externalHarness(name string) bool { return config.ValidExternalHarnessID(name) }

var ErrUnknownHarness = errors.New("unregistered external harness")

// HarnessDescriptor is the complete public registry surface. In particular
// there are no executable paths, process arguments, MCP grants or env values.
type HarnessDescriptor struct {
	ID           string `json:"id"`
	Label        string `json:"label"`
	LoginCommand string `json:"loginCommand,omitempty"`
}

func (e *Engine) HarnessRegistry(ctx context.Context) ([]HarnessDescriptor, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cfg, err := config.Load(e.workspace)
	if err != nil {
		return nil, err
	}
	eff := cfg.Effective()
	if !eff.Trusted {
		eff = config.Effective{}
	}
	registry := eff.HarnessRegistry()
	out := make([]HarnessDescriptor, 0, len(registry))
	for id, h := range registry {
		if eff.Trusted && acpclient.NativeExecutable(h.Path) {
			continue
		}
		d := HarnessDescriptor{ID: id, Label: acpclient.RegistryLabel(id, h)}
		if eff.Trusted {
			d.LoginCommand = h.LoginCommand
		}
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b HarnessDescriptor) int { return cmp.Compare(a.ID, b.ID) })
	return out, ctx.Err()
}

// ValidateHarness is the pre-effect admission check. Resolve loads fresh
// global configuration again at the launch/reuse boundary.
func (e *Engine) ValidateHarness(name string) error {
	eff, err := e.trustedHarnessConfig()
	if err != nil {
		return err
	}
	if spec, ok := eff.HarnessRegistry()[name]; !ok || acpclient.Nested() || acpclient.NativeExecutable(spec.Path) {
		return ErrUnknownHarness
	}
	return nil
}

func (e *Engine) SessionHarness(ctx context.Context, id string) (string, error) {
	return e.store.SessionHarness(ctx, id)
}

func storedHarnessSettings(settings []session.HarnessSetting) []HarnessSetting {
	out := make([]HarnessSetting, len(settings))
	for i, s := range settings {
		out[i] = HarnessSetting(s)
	}
	return out
}

func (e *Engine) requireNativeContext(ctx context.Context, id string) error {
	name, err := e.store.SessionHarness(ctx, id)
	if err != nil {
		return err
	}
	if name != "lcx" {
		return ErrHostIntentUnsupported
	}
	return nil
}

func (e *Engine) trustedHarnessConfig() (config.Effective, error) {
	cfg, err := config.Load(e.workspace)
	if err != nil {
		return config.Effective{}, err
	}
	eff := cfg.Effective()
	if !eff.Trusted {
		return config.Effective{}, ErrUntrustedWorkspace
	}
	return eff, nil
}

func (e *Engine) validateSessionHarness(ctx context.Context, opts SessionOptions) error {
	name := cmp.Or(opts.Harness, "lcx")
	if name == "lcx" {
		if len(opts.HarnessPaths) != 0 {
			return ErrHostIntentUnsupported
		}
	} else {
		if !externalHarness(name) || len(opts.Images) != 0 {
			return ErrHostIntentUnsupported
		}
		if err := e.ValidateHarness(name); err != nil {
			return err
		}
		if len(opts.HarnessPaths) > 0 {
			c, err := e.WP8OpenCheckout(ctx, "")
			if err != nil {
				return err
			}
			if err := authorizeHarnessPaths(c, opts.HarnessPaths, false); err != nil {
				return err
			}
		}
	}
	return nil
}

func authorizeHarnessPaths(c WP8Checkout, paths []string, allowMissing bool) error {
	if len(paths) > 32 {
		return session.ErrInvalid
	}
	for _, p := range paths {
		if !filepath.IsLocal(p) || strings.ContainsAny(p, `:\`) || filepath.ToSlash(filepath.Clean(p)) != p || len(p) > 4096 || strings.IndexFunc(p, unicode.IsControl) >= 0 {
			return toolset.ErrPathEscape
		}
		if _, err := c.Authorize(p, allowMissing); err != nil {
			return err
		}
	}
	return nil
}

func harnessFileURI(path string) string {
	// RFC 8089 drive paths use an empty authority and an absolute /C:/ path.
	if len(path) >= 3 && path[1] == ':' && (path[2] == '/' || path[2] == '\\') {
		path = "/" + strings.ReplaceAll(path, `\`, "/")
	} else {
		path = filepath.ToSlash(path)
	}
	u := url.URL{Scheme: "file", Path: path}
	if strings.HasPrefix(path, "//") {
		host, tail, ok := strings.Cut(path[2:], "/")
		if ok && host != "" {
			u.Host = host
			u.Path = "/" + tail
		}
	}
	return u.String()
}

// Resolve attachments under the session lease, not in the workspace from
// which the user provisioned a worktree. Never reconstruct a prompt from a
// UI message view: that projection also carries display-only thoughts.
func harnessPrompt(ctx context.Context, c WP8Checkout, text string, paths []string, initial bool) ([]map[string]any, error) {
	if strings.TrimSpace(text) == "" || !utf8.ValidString(text) {
		return nil, session.ErrInvalid
	}
	// An initial path validated in the main checkout may be absent at HEAD.
	// Resolve its nearest existing ancestor; never fall back to the original file.
	allowMissing := initial && c.worktree
	if err := authorizeHarnessPaths(c, paths, allowMissing); err != nil {
		return nil, err
	}
	blocks := make([]map[string]any, 1, 1+len(paths))
	blocks[0] = map[string]any{"type": "text", "text": text}
	// Larger or non-text files remain explicit links, never silent partial files.
	remaining := 512 << 10
	for _, p := range paths {
		abs := filepath.Join(c.root, filepath.FromSlash(p))
		info, err := os.Stat(abs)
		if allowMissing && errors.Is(err, os.ErrNotExist) {
			blocks = append(blocks, map[string]any{"type": "text", "text": "\n[Attachment unavailable in this worktree: " + p + "; no file content was provided.]\n"})
			continue
		}
		if err != nil {
			return nil, err
		}
		uri := harnessFileURI(abs)
		link := map[string]any{"type": "resource_link", "uri": uri, "name": p}
		switch {
		case info.IsDir():
			link["mimeType"] = "inode/directory"
		case !info.Mode().IsRegular():
			return nil, ErrNotRegularFile
		case remaining > 0 && info.Size() <= int64(remaining):
			raw, _, _, large, err := toolset.ReadHostFileBounded(ctx, c.root, c.protected, p, remaining)
			if err != nil {
				return nil, err
			}
			if !large && utf8.Valid(raw) && !slices.Contains(raw, byte(0)) {
				body := "\n--- File: " + p + " ---\n" + string(raw) + "\n--- End file: " + p + " ---\n"
				link = map[string]any{"type": "resource", "resource": map[string]any{"uri": uri, "mimeType": "text/plain", "text": body}}
				remaining -= len(raw)
			}
		}
		if link["type"] == "resource_link" {
			kind := "File reference"
			if info.IsDir() {
				kind = "Directory reference"
			}
			blocks = append(blocks, map[string]any{"type": "text", "text": "\n--- " + kind + ": " + p + " ---\n"})
		}
		blocks = append(blocks, link)
	}
	return blocks, nil
}

func harnessStatus(err error) string {
	switch {
	case err == nil:
		return "ready"
	case errors.Is(err, acpclient.ErrMissing):
		return "missing"
	case errors.Is(err, acpclient.ErrUntrusted), errors.Is(err, ErrUntrustedWorkspace):
		return "untrusted"
	case errors.Is(err, acpclient.ErrAuth):
		return "auth_required"
	case errors.Is(err, acpclient.ErrSetup):
		return "setup_required"
	case errors.Is(err, acpclient.ErrOutputLimit):
		return agent.KindOutputLimit
	case errors.Is(err, acpclient.ErrRefusal):
		return "refusal"
	case errors.Is(err, acpclient.ErrResumeUnsupported):
		return "resume_unsupported"
	default:
		return "protocol_error"
	}
}

var harnessProbeTimeout = 30 * time.Second

// Dispatch and interactive probes share capacity, trust revocation, and the
// draft key. The key is outside the runlock session ID alphabet.
func (e *Engine) beginHarnessProbe(ctx context.Context, id, name string) (context.Context, func(), error) {
	key := id
	if key == "" {
		key = ":" + name
	}
	e.runsMu.Lock()
	defer e.runsMu.Unlock()
	if len(e.harnessProbes) >= maxHarnessProbes || e.harnessProbes[key] != nil {
		return nil, nil, ErrAgentLimitExceeded
	}
	done, ok := e.beginWorkspaceEffectLocked()
	if !ok {
		return nil, nil, ErrRunSupervisorClosed
	}
	if e.harnessProbes == nil {
		e.harnessProbes = make(map[string]context.CancelFunc)
	}
	probe, cancel := context.WithTimeout(ctx, harnessProbeTimeout)
	e.harnessProbes[key] = cancel
	e.watchHarnessesLocked()
	e.oneShotRuns.Add(1)
	return probe, func() {
		cancel()
		e.runsMu.Lock()
		delete(e.harnessProbes, key)
		e.runsMu.Unlock()
		done()
		e.oneShotRuns.Done()
	}, nil
}

// ProbeHarness is an explicit, bounded setup operation. No draft is written
// to LCX and a live session cannot be reconfigured behind its owner's back.
func (e *Engine) ProbeHarness(ctx context.Context, id, name string, settings []HarnessSetting) (HarnessView, error) {
	return e.probeHarness(ctx, id, name, settings, nil)
}

func (e *Engine) probeHarness(ctx context.Context, id, name string, settings []HarnessSetting, entry *HarnessCatalogEntry) (HarnessView, error) {
	// Bound settings are changed only by a turn that can persist BindHarness.
	if !externalHarness(name) || id != "" && len(settings) != 0 {
		return HarnessView{}, ErrHostIntentUnsupported
	}
	if err := e.ValidateHarness(name); err != nil {
		if errors.Is(err, ErrUnknownHarness) {
			return HarnessView{}, err
		}
		return HarnessView{Harness: name, Status: harnessStatus(err)}, nil
	}
	probe, release, err := e.beginHarnessProbe(ctx, id, name)
	if err != nil {
		return HarnessView{}, err
	}
	defer release()
	var remoteID string
	var saved []HarnessSetting
	var epoch int64
	if id != "" {
		lock, err := e.acquireRun(probe, id)
		if err != nil {
			return HarnessView{}, err
		}
		defer lock.Release()
		if err = e.HostSessionAccess(probe, id); err != nil {
			return HarnessView{}, err
		}
		row, err := e.store.Get(probe, id)
		if err != nil {
			return HarnessView{}, err
		}
		binding := row.Executor
		if binding.Harness != name {
			return HarnessView{}, ErrHostIntentUnsupported
		}
		remoteID = binding.RemoteID
		saved, epoch = storedHarnessSettings(binding.Settings), row.RunEpoch
		_, lease, err := e.leaseWorkspace(probe, id)
		if err != nil {
			return HarnessView{}, err
		}
		defer lease.Release()
	}
	c, err := e.WP8OpenCheckout(probe, id)
	if err != nil {
		return HarnessView{}, err
	}
	launch, err := acpclient.Resolve(e.workspace, c.root, name)
	path := catalogPath(e.workspace, launch)
	var info acpclient.Info
	if err == nil && id != "" {
		if err := e.lockHarness(probe, id); err != nil {
			return HarnessView{}, err
		}
		var stale *harnessPeer
		if p := e.harnesses.idle[id]; p != nil {
			if p.matches(launch, remoteID, c.identity, epoch) {
				// Keep a failed inspection sticky for the next turn. It must
				// not be mistaken for a miss and retried on a fresh peer.
				path = p.catalogPath
				info, err = p.Inspect()
			} else {
				// Retire the old owner before loading the same remote ID.
				stale = e.detachHarnessLocked(id)
			}
		}
		e.runsMu.Unlock()
		if stale != nil {
			err = e.retireHarness(id, stale)
		}
	}
	if err == nil && info.SessionID == "" {
		// A catalog read never delegates additional servers or their environment.
		launch.MCPServers = nil
		var peer *acpclient.Session
		peer, err = acpclient.Open(probe, launch, remoteID)
		if err == nil {
			if id != "" {
				// Only a real turn may restore the durable settings. Show
				// the catalog as loaded, even if the peer has reset a mode.
				info, err = peer.Inspect()
			} else {
				err = peer.Turn(probe, nil, settings, nil, acpclient.Callbacks{})
				info = peer.Info()
			}
			if closeErr := peer.Close(); err == nil {
				err = closeErr
			}
		}
	}
	// Caller cancellation or revocation abandons discovery. Only the peer's
	// own deadline is a failed discovery, finalized under the live parent.
	if ctx.Err() != nil || errors.Is(probe.Err(), context.Canceled) {
		return HarnessView{}, cmp.Or(ctx.Err(), probe.Err())
	}
	if err == nil {
		err = probe.Err()
	}
	if id != "" {
		if accessErr := e.HostSessionAccess(ctx, id); accessErr != nil {
			return HarnessView{}, accessErr
		}
	}
	if _, trustErr := e.trustedHarnessConfig(); trustErr != nil {
		return HarnessView{}, trustErr
	}
	if id != "" {
		if err != nil {
			info = acpclient.Info{}
		}
		e.runsMu.Lock()
		if !e.closing && ctx.Err() == nil && !errors.Is(probe.Err(), context.Canceled) {
			e.cacheHarnessLocked(id, epoch, info)
		}
		e.runsMu.Unlock()
	}
	if ctx.Err() != nil || errors.Is(probe.Err(), context.Canceled) {
		return HarnessView{}, cmp.Or(ctx.Err(), probe.Err())
	}
	if err == nil {
		catalog := publishHarnessCatalog(ctx, path, launch, info)
		if entry != nil {
			*entry = catalog
			return HarnessView{Harness: name, Status: catalog.Status}, nil
		}
	} else if id == "" && len(settings) == 0 && path != "" {
		// A failed fresh discovery invalidates old choices. A rejected setting
		// or a resume failure says nothing about the draft catalog.
		failed := HarnessCatalogEntry{Harness: name, Label: launch.CatalogLabel(), Status: harnessStatus(err), UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
		writeCatalogEntry(ctx, path, failed)
		if entry != nil {
			*entry = failed
		}
	}
	return HarnessView{Harness: name, Status: harnessStatus(err), Version: info.Version, ConfigOptions: cloneHarnessOptions(info.ConfigOptions), Settings: saved}, nil
}

// prepareHarness runs under exactly the same session lock, capacity slot and
// checkout lease as the native loop. No ACP process exists before BeginRun.
func (e *Engine) prepareHarness(ctx context.Context, row session.Session, binding session.HarnessBinding, opts AgentOptions) (*preparedRun, error) {
	// The initial user row already exists. An unadmitted turn cannot be skipped,
	// and a run that may have reached a peer must never be replayed implicitly.
	if (row.RunEpoch == 0) != (opts.Input == "") || (opts.Input == "" && len(opts.HarnessPaths) != 0) {
		return nil, ErrHostIntentUnsupported
	}
	if start := opts.hostStart; start != nil && start.limits != nil {
		l := start.limits
		if l.PolicyCeiling != "" || l.DelegationCeiling != "" || l.MaxSteps != 0 || l.MaxTokens != 0 || l.MaxToolCallsPerStep != 0 || l.Budget != (config.Budget{}) {
			return nil, ErrHostIntentUnsupported
		}
	}
	if !externalHarness(binding.Harness) || !opts.Interactive || opts.parentSessionID != "" || opts.maintenance || opts.recovery != nil ||
		opts.Debug != nil || opts.Agent != "" || opts.ModelRef != "" || opts.Source != "" || opts.Effort != "" || opts.Policy != "" ||
		opts.ManualModel || opts.ServiceTier != "" || opts.ChildExecution != nil || opts.DeadlineReserveSeconds != 0 ||
		(opts.Delegation != "" && opts.Delegation != "none") || opts.Budget != nil || opts.Delivery != nil || opts.Review != nil || opts.Verification != nil ||
		opts.MaxSteps != 0 || opts.MaxTokens != 0 || opts.MaxToolCallsPerStep != 0 || len(opts.ToolDenylist)+len(opts.ToolAllowlist)+len(opts.Images) != 0 ||
		opts.Temperature != nil || opts.SystemPrompt != "" || len(opts.Workflow)+len(opts.WorkUnits) != 0 || opts.EvalEnabled || opts.Retry != nil {
		return nil, ErrHostIntentUnsupported
	}
	if err := e.HostSessionAccess(ctx, row.ID); err != nil {
		return nil, err
	}
	eff, err := e.trustedHarnessConfig()
	if err != nil {
		return nil, err
	}
	if _, ok := eff.HarnessRegistry()[binding.Harness]; !ok {
		return nil, ErrUnknownHarness
	}
	checkout, err := e.WP8OpenCheckout(ctx, row.ID)
	if err != nil {
		return nil, err
	}
	start := session.RunStart{RunID: opts.admission.RunID, Admission: opts.admission, Harness: binding.Harness}
	if opts.hostStart != nil {
		start.CommitGuard, start.HostReceipt = opts.hostStart.commit, opts.hostStart.durableReceipt
	}
	text, paths := opts.Input, opts.HarnessPaths
	if text == "" {
		messages, err := e.store.RecentMessages(ctx, row.ID, 1)
		if err != nil {
			return nil, err
		}
		var first protocol.Message
		if len(messages) != 1 || messages[0].Role != "user" || json.Unmarshal(messages[0].JSON, &first) != nil || first.Origin != "" {
			return nil, session.ErrInvalid
		}
		text, paths = first.Content, binding.Paths
	} else {
		start.Input = &protocol.Message{Role: "user", Content: text}
	}
	blocks, err := harnessPrompt(ctx, checkout, text, paths, row.RunEpoch == 0)
	if err != nil {
		return nil, err
	}
	turn := &harnessTurn{
		view: HarnessView{Harness: binding.Harness, Status: agent.StatusRunning, RunID: start.RunID},
		dir:  checkout.root, checkout: checkout.identity, worktree: checkout.worktree, remoteID: binding.RemoteID,
		saved: storedHarnessSettings(binding.Settings), settings: slices.Clone(opts.HarnessSettings), prompt: blocks,
		streamThought: config.Enabled(eff.Features.ReasoningStream, true), persistThought: config.Enabled(eff.Reasoning.Persist, true),
		onDelta: opts.OnDelta, onActivity: opts.OnHarnessActivity, approve: opts.ApproveHarness,
	}
	committed, seqs, err := e.store.BeginRun(ctx, row.ID, start)
	if err != nil {
		return nil, err
	}
	e.runsMu.Lock()
	e.runs[row.ID].harness = turn
	e.watchHarnessesLocked()
	e.runsMu.Unlock()
	e.noteRunStarted(row.ID, start.RunID)
	for _, seq := range seqs {
		e.events.publish("session.message", row.ID, map[string]any{"seq": seq, "role": "user"})
	}
	owner := session.RunOwner{SessionID: row.ID, RunID: start.RunID, Epoch: committed.RunEpoch}
	return &preparedRun{engine: e, sessionID: row.ID, info: sessionInfo(committed), hostStart: opts.hostStart,
		runID: start.RunID, external: turn, loopOpts: agent.Options{RunID: start.RunID, Interactive: true, RecoveryOwner: owner}}, nil
}

func (r *preparedRun) executeHarness(ctx context.Context) (AgentResult, error) {
	e, t, owner := r.engine, r.external, r.loopOpts.RecoveryOwner
	answer := AgentResult{SessionID: r.sessionID}
	// The agent is an independent executor. Never feed its output through the
	// native loop, title model, retry, cognition, verification or task state.
	err := r.callHarness(ctx)
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err == nil {
		text, thought := t.acceptedText()
		// end_turn is authoritative even for tool-only agents. An explicit
		// neutral summary is not evidence that any particular tool succeeded.
		if strings.TrimSpace(text) == "" {
			text = "External agent completed the turn without a text response."
		}
		var seq int64
		seq, err = e.store.FinishHarness(ctx, owner, agent.StatusCompleted, "", text, thought)
		if err == nil {
			answer.Status, answer.Final = agent.StatusCompleted, text
			t.end(answer.Status)
			e.parkHarness(ctx, r.sessionID, t.peer)
			e.events.publish("session.message", r.sessionID, map[string]any{"seq": seq, "role": "assistant"})
			e.events.publish("session.complete", r.sessionID, map[string]any{"runId": r.runID})
			t.delta(protocol.StreamDelta{Committed: true, Seq: seq})
			return answer, nil
		}
	}
	if t.peer != nil {
		e.closeHarnessPeer(t.peer)
	}
	answer.Status, answer.ExitKind = agent.StatusFailed, harnessStatus(err)
	switch {
	case errors.Is(err, errHarnessOutputLimit):
		answer.ExitKind = agent.KindOutputLimit
	case errors.Is(err, context.DeadlineExceeded), errors.Is(context.Cause(ctx), agent.ErrRunDeadline):
		answer.Status, answer.ExitKind = agent.StatusInterrupted, agent.KindDeadline
	case errors.Is(err, context.Canceled), ctx.Err() != nil:
		answer.Status, answer.ExitKind = agent.StatusInterrupted, agent.KindCancelled
	case errors.Is(err, session.ErrFenced):
		answer.ExitKind = agent.KindFenced
	}
	persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, finishErr := e.store.FinishHarness(persist, owner, answer.Status, answer.ExitKind, "", "")
	t.end(answer.Status)
	if finishErr == nil {
		e.events.publish("session."+answer.Status, r.sessionID, map[string]any{"kind": answer.ExitKind, "runId": r.runID})
	}
	t.delta(protocol.StreamDelta{Reset: true})
	return answer, errors.Join(err, finishErr)
}

func (r *preparedRun) callHarness(ctx context.Context) error {
	e, t := r.engine, r.external
	launch, err := acpclient.Resolve(e.workspace, t.dir, t.view.Harness)
	if err != nil {
		return err
	}
	owner := r.loopOpts.RecoveryOwner
	call, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	t.peer, err = e.takeHarness(call, r.sessionID, owner.Epoch, t, launch)
	if err != nil {
		return err
	}
	bind := func(info acpclient.Info) error {
		if err := e.ValidateHarness(t.view.Harness); err != nil {
			return err
		}
		settings := acpclient.Confirmed(info.ConfigOptions)
		stored := make([]session.HarnessSetting, len(settings))
		for i, s := range settings {
			stored[i] = session.HarnessSetting(s)
		}
		if err := e.store.BindHarness(call, owner, info.SessionID, stored); err != nil {
			return err
		}
		publishHarnessCatalog(call, t.peer.catalogPath, launch, info)
		e.runsMu.Lock()
		if !e.closing && call.Err() == nil {
			e.cacheHarnessLocked(r.sessionID, owner.Epoch, info)
		}
		e.runsMu.Unlock()
		t.mu.Lock()
		t.view.Version, t.view.ConfigOptions, t.view.Settings = info.Version, info.ConfigOptions, settings
		t.mu.Unlock()
		return call.Err()
	}
	// Session identity is fixed at Open. Bind only the options delivered for
	// this turn, never a later reset from the parked peer.
	snapshot := t.peer.Info()
	err = t.peer.Turn(call, t.saved, t.settings, t.prompt, acpclient.Callbacks{
		Ready: bind,
		Text: func(s string) {
			if !t.appendText(s) {
				cancel(errHarnessOutputLimit)
			}
		},
		Thought: t.appendThought, Activity: t.activity,
		Config: func(options []HarnessOption) {
			snapshot.ConfigOptions = options
			if err := bind(snapshot); err != nil {
				cancel(err)
			}
		},
		Permission: func(ask context.Context, p HarnessPermission) string {
			choice := t.permission(ask, p)
			if ask.Err() != nil || choice == "" {
				return ""
			}
			if _, err := e.trustedHarnessConfig(); err != nil {
				cancel(ErrUntrustedWorkspace)
				return ""
			}
			if err := e.HostSessionAccess(ask, r.sessionID); err != nil {
				cancel(err)
				return ""
			}
			return choice
		},
	})
	if errors.Is(err, context.Canceled) {
		cancel(context.Canceled)
	}
	if cause := context.Cause(call); cause != nil {
		return cause
	}
	return err
}

func (t *harnessTurn) acceptedText() (string, string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var thought string
	if t.persistThought {
		thought = harnessPrefix(diag.MaskSecrets(t.thought.String()), session.MaxDisplayThoughtBytes)
	}
	return diag.MaskSecrets(t.text.String()), thought
}

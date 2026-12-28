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
	Activities    []HarnessActivity  `json:"activities,omitempty"`
	Permission    *HarnessPermission `json:"permission,omitempty"`
}

func externalHarness(name string) bool { return name == "omp" || name == "agy" }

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
		if _, err := e.trustedHarnessConfig(); err != nil {
			return err
		}
		if len(opts.HarnessPaths) > 0 {
			c, err := e.WP8OpenCheckout(ctx, "")
			if err != nil {
				return err
			}
			if err := authorizeHarnessPaths(c, opts.HarnessPaths); err != nil {
				return err
			}
		}
	}
	return nil
}

func authorizeHarnessPaths(c WP8Checkout, paths []string) error {
	if len(paths) > 32 {
		return session.ErrInvalid
	}
	for _, p := range paths {
		if !filepath.IsLocal(p) || strings.ContainsAny(p, `:\`) || filepath.ToSlash(filepath.Clean(p)) != p || len(p) > 4096 || strings.IndexFunc(p, unicode.IsControl) >= 0 {
			return toolset.ErrPathEscape
		}
		if _, err := c.Authorize(p, false); err != nil {
			return err
		}
	}
	return nil
}

// Resolve attachments under the session lease, not in the workspace from
// which the user provisioned a worktree. Never reconstruct a prompt from a
// UI message view: that projection also carries display-only thoughts.
func harnessPrompt(ctx context.Context, c WP8Checkout, text string, paths []string) ([]map[string]any, error) {
	if strings.TrimSpace(text) == "" || !utf8.ValidString(text) {
		return nil, session.ErrInvalid
	}
	if err := authorizeHarnessPaths(c, paths); err != nil {
		return nil, err
	}
	blocks := make([]map[string]any, 1, 1+len(paths))
	blocks[0] = map[string]any{"type": "text", "text": text}
	// Larger or non-text files remain explicit links, never silent partial files.
	remaining := 512 << 10
	for _, p := range paths {
		abs := filepath.Join(c.root, filepath.FromSlash(p))
		info, err := os.Stat(abs)
		if err != nil {
			return nil, err
		}
		uri := (&url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}).String()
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
				link = map[string]any{"type": "resource", "resource": map[string]any{"uri": uri, "mimeType": "text/plain", "text": string(raw)}}
				remaining -= len(raw)
			}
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
	default:
		return "protocol_error"
	}
}

// ProbeHarness is an explicit, bounded setup operation. No draft is written
// to LCX and a live session cannot be reconfigured behind its owner's back.
func (e *Engine) ProbeHarness(ctx context.Context, id, name string, settings []HarnessSetting) (HarnessView, error) {
	if !externalHarness(name) {
		return HarnessView{}, ErrHostIntentUnsupported
	}
	key := name + ":" + id
	e.runsMu.Lock()
	if len(e.harnessProbes) >= 4 || e.harnessProbes[key] != nil {
		e.runsMu.Unlock()
		return HarnessView{}, ErrAgentLimitExceeded
	}
	done, ok := e.beginWorkspaceEffectLocked()
	if !ok {
		e.runsMu.Unlock()
		return HarnessView{}, ErrRunSupervisorClosed
	}
	if e.harnessProbes == nil {
		e.harnessProbes = make(map[string]context.CancelFunc)
	}
	probe, cancel := context.WithTimeout(ctx, 30*time.Second)
	e.harnessProbes[key] = cancel
	e.oneShotRuns.Add(1)
	e.runsMu.Unlock()
	defer func() {
		cancel()
		e.runsMu.Lock()
		delete(e.harnessProbes, key)
		e.runsMu.Unlock()
		done()
		e.oneShotRuns.Done()
	}()
	var remoteID string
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
	var info acpclient.Info
	if err == nil {
		// A catalog read never delegates additional servers or their environment.
		launch.MCPServers = nil
		info, err = acpclient.Run(probe, launch, remoteID, settings, nil, acpclient.Callbacks{})
	}
	if ctx.Err() != nil {
		return HarnessView{}, ctx.Err()
	}
	return HarnessView{Harness: name, Status: harnessStatus(err), Version: info.Version, ConfigOptions: info.ConfigOptions}, nil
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
	blocks, err := harnessPrompt(ctx, checkout, text, paths)
	if err != nil {
		return nil, err
	}
	turn := &harnessTurn{
		view: HarnessView{Harness: binding.Harness, Status: agent.StatusRunning, RunID: start.RunID},
		dir:  checkout.root, remoteID: binding.RemoteID, settings: slices.Clone(opts.HarnessSettings), prompt: blocks,
		streamThought: config.Enabled(eff.Features.ReasoningStream, true), persistThought: config.Enabled(eff.Reasoning.Persist, true),
		onDelta: opts.OnDelta, approve: opts.ApproveHarness,
	}
	committed, seqs, err := e.store.BeginRun(ctx, row.ID, start)
	if err != nil {
		return nil, err
	}
	e.runsMu.Lock()
	e.runs[row.ID].harness = turn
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
	var seq int64
	if err == nil {
		text, thought := t.acceptedText()
		if strings.TrimSpace(text) == "" {
			err = acpclient.ErrProtocol
		} else {
			seq, err = e.store.FinishHarness(ctx, owner, agent.StatusCompleted, "", text, thought)
			if err == nil {
				answer.Status, answer.Final = agent.StatusCompleted, text
				t.end(answer.Status)
				e.events.publish("session.message", r.sessionID, map[string]any{"seq": seq, "role": "assistant"})
				e.events.publish("session.complete", r.sessionID, map[string]any{"runId": r.runID})
				t.delta(protocol.StreamDelta{Committed: true, Seq: seq})
				return answer, nil
			}
		}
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
	call, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	_, err = acpclient.Run(call, launch, t.remoteID, t.settings, t.prompt, acpclient.Callbacks{
		Ready: func(info acpclient.Info) error {
			if _, err := e.trustedHarnessConfig(); err != nil {
				return err
			}
			if err := e.store.BindHarness(call, r.loopOpts.RecoveryOwner, info.SessionID); err != nil {
				return err
			}
			t.mu.Lock()
			t.view.Version, t.view.ConfigOptions = info.Version, info.ConfigOptions
			t.mu.Unlock()
			return nil
		},
		Text: func(s string) {
			if !t.appendText(s) {
				cancel(errHarnessOutputLimit)
			}
		},
		Thought: t.appendThought, Activity: t.activity, Config: t.config,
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

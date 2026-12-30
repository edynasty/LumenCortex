package acpclient

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/shell"
)

const (
	EffectLaunch     = "acp_launch"
	EffectSession    = "acp_session"
	EffectPrompt     = "acp_prompt"
	EffectPermission = "acp_permission"
)

// DispatchObserver belongs to one execution. Issue runs at StartManaged or on
// the single pipe writer, outside transport locks. It must synchronously fence
// and invoke write at most once. Opened durably binds the new remote identity
// before a setter (or a business prompt) can be sent.
type DispatchObserver struct {
	Issue  func(ctx context.Context, effect string, write func() error) error
	Opened func(Info) error
}

type DispatchResult struct {
	Probed, Confirmed, Forced bool
	Model, Mode, StopReason   string
	// Selector metadata only, never the peer's session ID or an approval.
	Version       string   `json:"-"`
	ConfigOptions []Option `json:"-"`
	Exit          shell.ProcessExit
}

// Dispatch controls are opaque. Never select by display name or collapse
// ambiguous categories. A setter can replace the menu, so resolve it again
// after configuration and on every in-turn state notification.
func dispatchControls(options []Option) (model, mode Option, err error) {
	for _, o := range options {
		switch optionKind(o) {
		case "model":
			if model.ID != "" {
				return Option{}, Option{}, ErrSetup
			}
			model = o
		case "mode":
			if mode.ID != "" {
				return Option{}, Option{}, ErrSetup
			}
			mode = o
		}
	}
	if model.ID == "" || mode.ID == "" || !model.accepts(model.CurrentValue) || !mode.accepts(mode.CurrentValue) {
		return Option{}, Option{}, ErrSetup
	}
	return model, mode, nil
}

// RunDispatch owns a fresh peer until its unique waiter and both pipes have
// drained. An empty objective is a bounded discovery operation, never a turn.
// This path has no remote ID input, session pool, resume or retry operation.
func RunDispatch(ctx context.Context, launch Launch, model, mode, objective string, obs *DispatchObserver, cb Callbacks) (out DispatchResult, err error) {
	probe := objective == ""
	if launch.Harness != "omp" || len(launch.MCPServers) != 0 || !probe && (strings.TrimSpace(objective) == "" || model == "" || mode == "" || obs == nil || obs.Opened == nil || obs.Issue == nil || cb.Ready == nil) {
		return out, ErrSetup
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	var t *transport
	defer func() {
		if t == nil {
			return
		}
		// An orderly stdin EOF is not a signal. Allow the CLI to flush its
		// session before escalation; never count a forced exit as success.
		grace := termGrace
		if ctx.Err() != nil {
			grace = stopGrace
		}
		closeErr := t.closeWithin(grace)
		out.Exit, out.Forced = t.exit, t.forced
		if err == nil {
			err = closeErr
		}
		if err == nil && (out.Forced || !out.Exit.CleanupConfirmed || out.Exit.ExitCode == nil || *out.Exit.ExitCode != 0 || t.waitErr != nil) {
			err = ErrProtocol
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
	}()
	launchPeer := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		var startErr error
		t, startErr = start(context.Background(), launch)
		return startErr
	}
	if probe {
		// No approval callback or business scope during discovery.
		cb = Callbacks{}
		obs = &DispatchObserver{Issue: func(_ context.Context, _ string, write func() error) error { return write() }}
		err = launchPeer()
	} else {
		err = obs.Issue(ctx, EffectLaunch, launchPeer)
	}
	if err != nil {
		return out, err
	}
	if t == nil {
		return out, ErrProtocol
	}
	s := Session{c: client{transport: t, harness: launch.Harness, dispatch: obs}}
	setup, stop := context.WithTimeout(ctx, 30*time.Second)
	err = s.c.open(setup, launch, "")
	stop()
	if err != nil {
		return out, err
	}
	out.Probed = true
	if !probe {
		if err := obs.Opened(s.Info()); err != nil {
			return out, err
		}
	}
	m, p, err := dispatchControls(s.Info().ConfigOptions)
	if err != nil {
		return out, err
	}
	var settings []Setting
	if model != "" {
		settings = append(settings, Setting{ID: m.ID, Value: model})
	}
	if mode != "" {
		settings = append(settings, Setting{ID: p.ID, Value: mode})
	}
	ready := cb.Ready
	cb.Ready = func(info Info) error {
		m, p, err := dispatchControls(info.ConfigOptions)
		if err != nil || model != "" && m.CurrentValue != model || mode != "" && p.CurrentValue != mode {
			return ErrSetup
		}
		out.Model, out.Mode, out.Confirmed = m.CurrentValue, p.CurrentValue, true
		out.Version, out.ConfigOptions = info.Version, info.ConfigOptions
		if ready != nil {
			return ready(info)
		}
		return nil
	}
	turn, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var prompt []map[string]any
	if !probe {
		prompt = []map[string]any{{"type": "text", "text": objective}}
		cb.Config = func(opts []Option) {
			m, p, err := dispatchControls(opts)
			if err != nil || m.CurrentValue != model || p.CurrentValue != mode {
				out.Confirmed = false
				cancel(ErrSetup)
				return
			}
			out.ConfigOptions = opts
		}
	}
	err = s.Turn(turn, nil, settings, prompt, cb)
	if errors.Is(context.Cause(turn), ErrSetup) {
		err = ErrSetup
	}
	switch s.c.stopReason {
	case "end_turn", "cancelled", "max_tokens", "max_turn_requests", "refusal":
		out.StopReason = s.c.stopReason
	}
	return out, err
}

package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	lcx "github.com/edynasty/LumenCortex/runtime"
)

type ProgramDebugSnapshot struct {
	lcx.DebugSnapshot
	Target        *ProgramDebugRef `json:"target,omitempty"`
	HostStopEpoch string           `json:"hostStopEpoch,omitempty"`
	FirstOffset   string           `json:"firstOffset,omitempty"`
	NextOffset    string           `json:"nextOffset,omitempty"`
}

type ProgramDebugStart = lcx.DebugStartOptions

type ProgramDebugControl struct {
	SessionID     string              `json:"sessionId"`
	DebugID       string              `json:"debugId"`
	Epoch         uint64              `json:"epoch"`
	Action        string              `json:"action"`
	ThreadID      int                 `json:"threadId,omitempty"`
	Actor         string              `json:"-"`
	Host          *lcx.DebugHostGuard `json:"-"`
	Target        *ProgramDebugRef    `json:"target,omitempty"`
	HostStopEpoch string              `json:"hostStopEpoch,omitempty"`
}

// ProgramDebugRef is the daemon's opaque controller identity, not the legacy numeric epoch.
type ProgramDebugRef struct {
	ServerInstanceID string `json:"serverInstanceId"`
	DebugID          string `json:"debugId"`
	ControlEpoch     string `json:"controlEpoch"`
}

func (c ProgramDebugControl) embedded() lcx.DebugControl {
	return lcx.DebugControl{SessionID: c.SessionID, DebugID: c.DebugID, Epoch: c.Epoch, Action: c.Action, ThreadID: c.ThreadID, Actor: c.Actor, Host: c.Host}
}

type ProgramDebugGrant = lcx.DebugGrant
type ProgramDebugBreakpoint = lcx.DebugBreakpoint
type ProgramDebugSession = ProgramDebugSnapshot
type ProgramDebugStopInfo = lcx.DebugStopInfo
type ProgramDebugWait = lcx.DebugWaitOptions

// ProgramDebugAdapter is one adapter with the discovery status the host probe reported. An adapter
// that is not available carries the reason here, so the UI can explain the gap before a Start is
// attempted instead of surfacing a failed launch.
type ProgramDebugAdapter struct {
	ID        string `json:"id"`
	Language  string `json:"language"`
	Available bool   `json:"available"`
	Version   string `json:"version,omitempty"`
	Reason    string `json:"reason,omitempty"`
	Preset    bool   `json:"preset,omitempty"`
}

type ProgramDebugState struct {
	Adapters []ProgramDebugAdapter  `json:"adapters"`
	Sessions []ProgramDebugSnapshot `json:"sessions"`
	Grant    lcx.DebugGrant         `json:"grant"`
}

// ProgramDebugStop is the result of a control call that waited for a stop: the session snapshot and
// the StopInfo of the stop it observed (reason, frames, exception) or of the wait's end
// ("pending" for an async call, "timeout" when no stop arrived in time, "lost" for a dead adapter).
type ProgramDebugStop struct {
	Session     ProgramDebugSnapshot `json:"session"`
	Stop        lcx.DebugStopInfo    `json:"stop"`
	Accepted    *bool                `json:"accepted,omitempty"`
	WaitOutcome string               `json:"waitOutcome,omitempty"`
}

// ProgramDebugBreakpointState is one breakpoint as the adapter answered it. Verified is the
// adapter's fact, never an echo of the request: an unverified line is shown as unverified.
type ProgramDebugBreakpointState struct {
	Line     int    `json:"line"`
	Verified bool   `json:"verified"`
	Message  string `json:"message,omitempty"`
	Source   string `json:"source,omitempty"`
}

type ProgramDebugBreakpointResult struct {
	Path             string                        `json:"path"`
	Breakpoints      []ProgramDebugBreakpointState `json:"breakpoints"`
	ExceptionFilters []string                      `json:"exceptionFilters"`
}

// ProgramDebugExceptionResult reports the exception filters the adapter advertises and the ones now
// selected. A filter the adapter does not support is refused by Core, not silently accepted.
type ProgramDebugExceptionResult struct {
	Selected  []string `json:"selected"`
	Supported []string `json:"supported"`
}

// ProgramDebugEvaluation is one expression result. NotGranted is Core's distinct refusal of a
// side-effecting expression: the session is still usable and debugging did not fail.
type ProgramDebugEvaluation struct {
	Expression    string `json:"expression"`
	Value         string `json:"value"`
	NotGranted    bool   `json:"notGranted,omitempty"`
	Stale         bool   `json:"stale,omitempty"`
	HostStopEpoch string `json:"hostStopEpoch,omitempty"`
	Omitted       bool   `json:"omitted,omitempty"`
}

// ProgramDebugStopResult reports the cleanup Core actually ran when a session stopped:
// "disconnect" (the adapter asked the debuggee to exit), "detach" (left it running) or "kill".
type ProgramDebugStopResult struct {
	Session       ProgramDebugSnapshot `json:"session"`
	Cleanup       string               `json:"cleanup"`
	TargetOutcome string               `json:"targetOutcome,omitempty"`
}

// ProgramDebugFrame names a source for display and opens it only if the debugger's path was inside
// the session's checkout. Raw debugger paths are not part of the Desktop inspection contract.
type ProgramDebugFrame struct {
	ID     int                     `json:"id"`
	Name   string                  `json:"name"`
	Line   int                     `json:"line"`
	Source ProgramDebugFrameSource `json:"source"`
}

type ProgramDebugFrameSource struct {
	Name            string `json:"name,omitempty"`
	Path            string `json:"path,omitempty"` // checkout-relative
	OutsideCheckout bool   `json:"outsideCheckout"`
}

// ProgramDebugInspection is one bounded stack/scope/variables read. Stale reports that the reference
// was minted at an earlier stop; the caller must refresh threads/stack instead of reading an empty
// list as a fact.
type ProgramDebugInspection struct {
	Threads       []lcx.DebugThread   `json:"threads,omitempty"`
	StackFrames   []ProgramDebugFrame `json:"stackFrames,omitempty"`
	Scopes        []lcx.DebugScope    `json:"scopes,omitempty"`
	Variables     []lcx.DebugVariable `json:"variables,omitempty"`
	Truncated     bool                `json:"truncated"`
	Stale         bool                `json:"stale,omitempty"`
	HostStopEpoch string              `json:"hostStopEpoch,omitempty"`
	TotalFrames   *int                `json:"totalFrames,omitempty"`
}

// staleReferenceMarker is Core's stale-reference text. Core keeps the sentinel inside its debugger
// package, so the adapter matches the documented message; a mismatch degrades to a plain error.
const staleReferenceMarker = "debug reference is from an earlier stop"

// Where the open project's debugger configuration came from (module-4-debug DESIGN §3.1): the
// host's LCX_DEBUG_CONFIG file, or the app's "find this Mac's debuggers" setting. "" = none.
const (
	DebugSourceEnvironment = "environment"
	DebugSourceSetting     = "setting"
)

// ProgramDebugHost is the debugger configuration of this Mac and of the open project: whether
// LCX_DEBUG_CONFIG decides it, whether discovery is switched on, what the open project was opened
// with and the adapters that found. Core builds its debugger when a project opens, so a setting
// changed since shows here as Discover disagreeing with Source.
type ProgramDebugHost struct {
	Environment     bool                  `json:"environment"`
	Discover        bool                  `json:"discover"`
	Source          string                `json:"source"`
	Adapters        []ProgramDebugAdapter `json:"adapters"`
	Revision        *string               `json:"revision,omitempty"`
	DiscoveryFailed bool                  `json:"discoveryFailed,omitempty"`
}

// hostDebugOptions is the configuration a project opens with: LCX_DEBUG_CONFIG when set, else
// Core's preset discovery when the setting is on (Core's defaults for sessions and lifetime), else
// no debugger.
func hostDebugOptions(discover bool) (*lcx.DebugOptions, string, error) {
	if os.Getenv("LCX_DEBUG_CONFIG") != "" {
		options, err := debugOptions()
		return options, DebugSourceEnvironment, err
	}
	if discover {
		return &lcx.DebugOptions{Discover: true}, DebugSourceSetting, nil
	}
	return nil, "", nil
}

// SetProgramDebugDiscovery hands off the Embedded preference before project open. The daemon
// uses its own preference; only the revision-bound Settings action writes it.
func (r *Runtime) SetProgramDebugDiscovery(on bool) {
	if r.daemonRequested {
		return
	}
	r.mu.Lock()
	r.debugDiscover = on
	r.mu.Unlock()
}

func (r *Runtime) ProgramDebugHost() ProgramDebugHost {
	r.mu.RLock()
	engine, discover, source := r.engine, r.debugDiscover, r.debugSource
	r.mu.RUnlock()
	host := ProgramDebugHost{Environment: os.Getenv("LCX_DEBUG_CONFIG") != "", Discover: discover, Source: source, Adapters: []ProgramDebugAdapter{}}
	if engine != nil {
		host.Adapters = debugAdapters(engine)
	}
	return host
}

// Configuration is a host-selected file, never a repository auto-discovery or a
// model tool input. Unconfigured hosts expose no adapters and launch nothing.
func debugOptions() (*lcx.DebugOptions, error) {
	path := os.Getenv("LCX_DEBUG_CONFIG")
	if path == "" {
		return nil, nil
	}
	if !filepath.IsAbs(path) {
		return nil, errors.New("LCX_DEBUG_CONFIG must be absolute")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 65537))
	if err != nil {
		return nil, err
	}
	if len(data) > 65536 {
		return nil, errors.New("debug configuration exceeds 64 KiB")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var options lcx.DebugOptions
	if err = decoder.Decode(&options); err != nil {
		return nil, err
	}
	var trailing any
	if err = decoder.Decode(&trailing); err != io.EOF {
		return nil, errors.New("trailing debug configuration data")
	}
	return &options, nil
}

// ProgramDebugState reads the adapters (always, so an unavailable host explains itself), the grant
// and — only when the grant is on — the sessions. A lost adapter keeps its session row with state
// "lost" so the UI shows what died instead of an empty list.
func (r *Runtime) ProgramDebugState(ctx context.Context, id string) (ProgramDebugState, error) {
	if r.daemonRequested {
		return r.daemonProgramDebugState(ctx, id)
	}
	e, err := r.currentEngine()
	if err != nil {
		return ProgramDebugState{}, err
	}
	grant, err := e.DebugGrant(ctx, id)
	if err != nil {
		return ProgramDebugState{}, err
	}
	state := ProgramDebugState{Adapters: debugAdapters(e), Grant: grant, Sessions: []ProgramDebugSnapshot{}}
	if grant.Enabled {
		var sessions []lcx.DebugSnapshot
		sessions, err = e.DebugSessions(ctx, id)
		if sessions == nil {
			state.Sessions = nil
		} else {
			state.Sessions = make([]ProgramDebugSnapshot, len(sessions))
			for i, session := range sessions {
				state.Sessions[i].DebugSnapshot = session
			}
		}
	}
	return state, err
}

func debugAdapters(e *lcx.Engine) []ProgramDebugAdapter {
	adapters := e.DebugAdapters()
	out := make([]ProgramDebugAdapter, 0, len(adapters))
	for _, adapter := range adapters {
		out = append(out, ProgramDebugAdapter{
			ID: adapter.ID, Language: adapter.Language, Available: adapter.Available,
			Version: adapter.Version, Reason: adapter.Reason, Preset: adapter.Preset,
		})
	}
	return out
}

func (r *Runtime) ProgramDebugGrant(ctx context.Context, id string, g ProgramDebugGrant) error {
	if r.daemonRequested {
		return r.daemonProgramDebugGrant(ctx, id, g)
	}
	e, err := r.currentEngine()
	if err != nil {
		return err
	}
	return e.SetDebugGrant(ctx, id, g)
}
func (r *Runtime) ProgramDebugStart(ctx context.Context, o ProgramDebugStart) (ProgramDebugSnapshot, error) {
	if r.daemonRequested {
		return r.daemonProgramDebugStart(ctx, o)
	}
	e, err := r.currentEngine()
	if err != nil {
		return ProgramDebugSnapshot{}, err
	}
	session, err := e.DebugStart(ctx, o)
	return ProgramDebugSnapshot{DebugSnapshot: session}, err
}
func (r *Runtime) ProgramDebugAttach(ctx context.Context, c ProgramDebugControl) (ProgramDebugSnapshot, error) {
	e, err := r.currentEngine()
	if err != nil {
		return ProgramDebugSnapshot{}, err
	}
	session, err := e.DebugAttach(ctx, c.embedded())
	return ProgramDebugSnapshot{DebugSnapshot: session}, err
}
func (r *Runtime) ProgramDebugCommand(ctx context.Context, c ProgramDebugControl) (ProgramDebugSnapshot, error) {
	e, err := r.currentEngine()
	if err != nil {
		return ProgramDebugSnapshot{}, err
	}
	session, err := e.DebugCommand(ctx, c.embedded())
	return ProgramDebugSnapshot{DebugSnapshot: session}, err
}

// ProgramDebugControlWait resumes, steps or pauses and waits for the resulting stop, so the UI shows
// the stop's reason and frames from one call. An async wait returns StopInfo.Reason "pending"; a wait
// that expires returns "timeout" with the session still running; both are states the UI reports
// instead of treating as errors.
//
// A stop action is the same choice StopProgramDebug offers, and the stop's reason is what Core then
// did, not what was asked: a disconnect with terminateDebuggee ends the program ("terminated"); a
// disconnect without it, or a session another server owns, leaves the program running ("detached");
// when the adapter does not answer the disconnect in time Core kills the adapter, and the program
// with it ("killed") whatever was asked.
func (r *Runtime) ProgramDebugControlWait(ctx context.Context, c ProgramDebugControl, w ProgramDebugWait, terminateDebuggee bool) (ProgramDebugStop, error) {
	if r.daemonRequested {
		return r.daemonProgramDebugControlWait(ctx, c, w, terminateDebuggee)
	}
	e, err := r.currentEngine()
	if err != nil {
		return ProgramDebugStop{}, err
	}
	if strings.TrimSpace(c.Action) == "stop" {
		session, cleanup, err := e.DebugDisconnect(ctx, c.embedded(), terminateDebuggee)
		if err != nil {
			return ProgramDebugStop{}, err
		}
		return ProgramDebugStop{Session: ProgramDebugSnapshot{DebugSnapshot: session}, Stop: lcx.DebugStopInfo{Reason: stopReason(cleanup, terminateDebuggee), State: session.State, StopEpoch: session.StopEpoch}}, nil
	}
	session, stop, err := e.DebugControlAndWait(ctx, c.embedded(), w)
	if err != nil {
		return ProgramDebugStop{}, err
	}
	return ProgramDebugStop{Session: ProgramDebugSnapshot{DebugSnapshot: session}, Stop: stop}, nil
}

// stopReason names what a stop did to the program from the cleanup Core ran.
func stopReason(cleanup string, terminateDebuggee bool) string {
	switch {
	case cleanup == "disconnect" && terminateDebuggee:
		return "terminated"
	case cleanup == "disconnect", cleanup == "detach":
		return "detached"
	default:
		return "killed"
	}
}

// ProgramDebugStop stops the session and reports the cleanup method Core ran.
func (r *Runtime) ProgramDebugStop(ctx context.Context, c ProgramDebugControl, terminateDebuggee bool) (ProgramDebugStopResult, error) {
	if r.daemonRequested {
		return r.daemonProgramDebugStop(ctx, c, terminateDebuggee)
	}
	e, err := r.currentEngine()
	if err != nil {
		return ProgramDebugStopResult{}, err
	}
	session, cleanup, err := e.DebugDisconnect(ctx, c.embedded(), terminateDebuggee)
	if err != nil {
		return ProgramDebugStopResult{}, err
	}
	return ProgramDebugStopResult{Session: ProgramDebugSnapshot{DebugSnapshot: session}, Cleanup: cleanup}, nil
}

func (r *Runtime) ProgramDebugTakeover(ctx context.Context, c ProgramDebugControl, owner string) (ProgramDebugSnapshot, error) {
	if r.daemonRequested {
		return r.daemonProgramDebugTakeover(ctx, c, owner)
	}
	e, err := r.currentEngine()
	if err != nil {
		return ProgramDebugSnapshot{}, err
	}
	session, err := e.DebugTakeover(ctx, c.embedded(), owner)
	return ProgramDebugSnapshot{DebugSnapshot: session}, err
}

// ProgramDebugBreakpoints sets one source's breakpoints and returns the adapter's verification:
// each line's verified flag, the resolved line and the adapter's message, plus the exception filters
// the adapter advertises.
func (r *Runtime) ProgramDebugBreakpoints(ctx context.Context, c ProgramDebugControl, path string, points []ProgramDebugBreakpoint) (ProgramDebugBreakpointResult, error) {
	if r.daemonRequested {
		return r.daemonProgramDebugBreakpoints(ctx, c, path, points)
	}
	e, err := r.currentEngine()
	if err != nil {
		return ProgramDebugBreakpointResult{}, err
	}
	raw, err := e.DebugSetBreakpoints(ctx, c.embedded(), path, points)
	if err != nil {
		return ProgramDebugBreakpointResult{}, err
	}
	result := ProgramDebugBreakpointResult{Path: path, Breakpoints: []ProgramDebugBreakpointState{}, ExceptionFilters: []string{}}
	if len(raw) == 0 {
		return result, nil
	}
	var body struct {
		Breakpoints []struct {
			Line     int    `json:"line"`
			Verified *bool  `json:"verified"`
			Message  string `json:"message"`
			Source   struct {
				Path string `json:"path"`
			} `json:"source"`
		} `json:"breakpoints"`
		ExceptionFilters []string `json:"exceptionFilters"`
	}
	if err = json.Unmarshal(raw, &body); err != nil {
		return ProgramDebugBreakpointResult{}, err
	}
	for _, point := range body.Breakpoints {
		verified := false
		if point.Verified != nil {
			verified = *point.Verified
		}
		result.Breakpoints = append(result.Breakpoints, ProgramDebugBreakpointState{
			Line: point.Line, Verified: verified, Message: point.Message, Source: point.Source.Path,
		})
	}
	if body.ExceptionFilters != nil {
		result.ExceptionFilters = body.ExceptionFilters
	}
	return result, nil
}

// ProgramDebugExceptionFilters replaces the session's exception breakpoint filters.
func (r *Runtime) ProgramDebugExceptionFilters(ctx context.Context, c ProgramDebugControl, filters []string) (ProgramDebugExceptionResult, error) {
	if r.daemonRequested {
		return r.daemonProgramDebugExceptionFilters(ctx, c, filters)
	}
	e, err := r.currentEngine()
	if err != nil {
		return ProgramDebugExceptionResult{}, err
	}
	raw, err := e.DebugSetExceptionBreakpoints(ctx, c.embedded(), filters)
	if err != nil {
		return ProgramDebugExceptionResult{}, err
	}
	result := ProgramDebugExceptionResult{Selected: filters, Supported: []string{}}
	if len(raw) == 0 {
		return result, nil
	}
	var body struct {
		Filters   []string `json:"filters"`
		Supported []string `json:"supported"`
	}
	if err = json.Unmarshal(raw, &body); err != nil {
		return ProgramDebugExceptionResult{}, err
	}
	if body.Filters != nil {
		result.Selected = body.Filters
	}
	if body.Supported != nil {
		result.Supported = body.Supported
	}
	return result, nil
}

// ProgramDebugView reads one bounded inspection. A stale reference comes back as Stale rather than
// as an error, because the UI must refresh the stack instead of showing an empty variable list.
func (r *Runtime) ProgramDebugView(ctx context.Context, c ProgramDebugControl, kind string, reference, start, count int) (ProgramDebugInspection, error) {
	if r.daemonRequested {
		return r.daemonProgramDebugView(ctx, c, kind, reference, start, count)
	}
	e, err := r.currentEngine()
	if err != nil {
		return ProgramDebugInspection{}, err
	}
	view, err := e.DebugView(ctx, c.embedded(), kind, reference, start, count)
	if err != nil {
		if isStaleReference(err) {
			return ProgramDebugInspection{Stale: true}, nil
		}
		return ProgramDebugInspection{}, err
	}
	result := ProgramDebugInspection{Threads: view.Threads, Scopes: view.Scopes, Variables: view.Variables, Truncated: view.Truncated}
	if len(view.StackFrames) != 0 {
		// The debugger is still an Embedded seam. Resolve the checkout only after the scoped
		// debugger read succeeds, using the same Engine. A missing binding leaves frames readable,
		// but not navigable.
		root, _ := sessionCheckoutRoot(ctx, e, c.SessionID)
		result.StackFrames = make([]ProgramDebugFrame, 0, len(view.StackFrames))
		for _, frame := range view.StackFrames {
			result.StackFrames = append(result.StackFrames, ProgramDebugFrame{
				ID: frame.ID, Name: frame.Name, Line: frame.Line, Source: debugFrameSource(root, frame.Source.Name, frame.Source.Path),
			})
		}
	}
	return result, nil
}

func debugFrameSource(root, name, path string) ProgramDebugFrameSource {
	if name == "" {
		name = path
	}
	// Adapter labels often contain the full path, including Windows paths from remote adapters.
	name = name[strings.LastIndexAny(name, `/\`)+1:]
	source := ProgramDebugFrameSource{Name: name, OutsideCheckout: true}
	if !filepath.IsAbs(root) || !filepath.IsAbs(path) || path != filepath.Clean(path) {
		return source
	}
	if runtime.GOOS == "darwin" {
		// Core and the adapter may use different spellings of macOS's /var and /tmp roots.
		root = trimDebugPrivatePrefix(root)
		path = trimDebugPrivatePrefix(path)
	}
	rel, err := filepath.Rel(root, path)
	if err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		source.Path = filepath.ToSlash(rel)
		source.OutsideCheckout = false
	}
	return source
}

func trimDebugPrivatePrefix(path string) string {
	if strings.HasPrefix(path, "/private/var/") || strings.HasPrefix(path, "/private/tmp/") {
		return strings.TrimPrefix(path, "/private")
	}
	return path
}

// ProgramDebugEvaluate evaluates one expression in a frame. A not-granted refusal is a distinct
// state, not a debugging failure; the message the UI shows must not read as "debugging stopped".
func (r *Runtime) ProgramDebugEvaluate(ctx context.Context, c ProgramDebugControl, frame int, expression string, sideEffects bool) (ProgramDebugEvaluation, error) {
	if r.daemonRequested {
		return r.daemonProgramDebugEvaluate(ctx, c, frame, expression, sideEffects)
	}
	e, err := r.currentEngine()
	if err != nil {
		return ProgramDebugEvaluation{}, err
	}
	raw, err := e.DebugEvaluate(ctx, c.embedded(), frame, expression, sideEffects)
	if err != nil {
		if errors.Is(err, lcx.ErrEvaluateNotGranted) {
			return ProgramDebugEvaluation{Expression: expression, NotGranted: true}, nil
		}
		if isStaleReference(err) {
			return ProgramDebugEvaluation{Expression: expression, Stale: true}, nil
		}
		return ProgramDebugEvaluation{}, err
	}
	var result struct {
		Result string `json:"result"`
	}
	if err = json.Unmarshal(raw, &result); err != nil {
		return ProgramDebugEvaluation{}, err
	}
	return ProgramDebugEvaluation{Expression: expression, Value: result.Result}, nil
}

func isStaleReference(err error) bool {
	return err != nil && strings.Contains(err.Error(), staleReferenceMarker)
}

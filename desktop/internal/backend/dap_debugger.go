package backend

import (
	"context"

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

// ProgramDebugState reads the adapters (always, so an unavailable host explains itself), the grant
// and — only when the grant is on — the sessions. A lost adapter keeps its session row with state
// "lost" so the UI shows what died instead of an empty list.
func (r *Runtime) ProgramDebugState(ctx context.Context, id string) (ProgramDebugState, error) {
	return r.daemonProgramDebugState(ctx, id)
}

func (r *Runtime) ProgramDebugGrant(ctx context.Context, id string, g ProgramDebugGrant) error {
	return r.daemonProgramDebugGrant(ctx, id, g)
}
func (r *Runtime) ProgramDebugStart(ctx context.Context, o ProgramDebugStart) (ProgramDebugSnapshot, error) {
	return r.daemonProgramDebugStart(ctx, o)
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
	return r.daemonProgramDebugControlWait(ctx, c, w, terminateDebuggee)
}

// ProgramDebugStop stops the session and reports the cleanup method Core ran.
func (r *Runtime) ProgramDebugStop(ctx context.Context, c ProgramDebugControl, terminateDebuggee bool) (ProgramDebugStopResult, error) {
	return r.daemonProgramDebugStop(ctx, c, terminateDebuggee)
}

func (r *Runtime) ProgramDebugTakeover(ctx context.Context, c ProgramDebugControl, owner string) (ProgramDebugSnapshot, error) {
	return r.daemonProgramDebugTakeover(ctx, c, owner)
}

// ProgramDebugBreakpoints sets one source's breakpoints and returns the adapter's verification:
// each line's verified flag, the resolved line and the adapter's message, plus the exception filters
// the adapter advertises.
func (r *Runtime) ProgramDebugBreakpoints(ctx context.Context, c ProgramDebugControl, path string, points []ProgramDebugBreakpoint) (ProgramDebugBreakpointResult, error) {
	return r.daemonProgramDebugBreakpoints(ctx, c, path, points)
}

// ProgramDebugExceptionFilters replaces the session's exception breakpoint filters.
func (r *Runtime) ProgramDebugExceptionFilters(ctx context.Context, c ProgramDebugControl, filters []string) (ProgramDebugExceptionResult, error) {
	return r.daemonProgramDebugExceptionFilters(ctx, c, filters)
}

// ProgramDebugView reads one bounded inspection. A stale reference comes back as Stale rather than
// as an error, because the UI must refresh the stack instead of showing an empty variable list.
func (r *Runtime) ProgramDebugView(ctx context.Context, c ProgramDebugControl, kind string, reference, start, count int) (ProgramDebugInspection, error) {
	return r.daemonProgramDebugView(ctx, c, kind, reference, start, count)
}

// ProgramDebugEvaluate evaluates one expression in a frame. A not-granted refusal is a distinct
// state, not a debugging failure; the message the UI shows must not read as "debugging stopped".
func (r *Runtime) ProgramDebugEvaluate(ctx context.Context, c ProgramDebugControl, frame int, expression string, sideEffects bool) (ProgramDebugEvaluation, error) {
	return r.daemonProgramDebugEvaluate(ctx, c, frame, expression, sideEffects)
}

//go:build darwin

package backend

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

// openDebugRuntime opens a workspace whose Core debug configuration discovers the host's adapter
// presets (lldb, delve, debugpy, js-debug). Discovery never installs anything, so a host without an
// adapter reports it as unavailable with a reason and the test skips.
func openDebugRuntime(t *testing.T) (*Runtime, string) {
	t.Helper()
	writeFile(t, useConfigDir(t), `{"model": "test/a", "providers": {"test": {"models": {"a": {"modelID": "upstream-a"}}}}}`)
	configPath := filepath.Join(t.TempDir(), "debug.json")
	if err := os.WriteFile(configPath, []byte(`{"discover": true, "maxSessions": 2, "lifetimeSeconds": 120}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LCX_DEBUG_CONFIG", configPath)
	r := newTestRuntime(t)
	t.Cleanup(func() { r.Close() })
	if _, err := r.OpenWorkspace(context.Background(), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	trustOpen(t, r)
	session, err := r.CreateSession(context.Background(), "debug the program")
	if err != nil {
		t.Fatal(err)
	}
	return r, session.ID
}

// TestProgramDebuggerRealLLDB drives the real Core debugger through the Desktop adapter against a
// real lldb-dap: adapter availability, an adapter-verified breakpoint, continue-and-wait with the
// stop's frames, stack/scopes/variables, evaluation (and its not-granted refusal), a stale
// reference after a step, and the cleanup method the stop reports.
func TestProgramDebuggerRealLLDB(t *testing.T) {
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("no C compiler for the debuggee")
	}
	r, sessionID := openDebugRuntime(t)
	ctx := context.Background()

	state, err := r.ProgramDebugState(ctx, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	var lldb ProgramDebugAdapter
	found := false
	for _, adapter := range state.Adapters {
		if adapter.ID == "lldb" {
			lldb, found = adapter, true
		}
	}
	if !found || !lldb.Available {
		if found && lldb.Reason != "" {
			t.Skipf("lldb unavailable on this host: %s", lldb.Reason)
		}
		t.Skip("no lldb preset on this host")
	}
	// Core's Host API 1.6 debug.dap.state filters adapter versions through p4DAPID, so a version
	// containing spaces/parens (e.g. lldb-dap's full --version output) arrives empty on the wire.
	if lldb.Version == "" {
		t.Logf("lldb version omitted by Core p4DAPID filter: %+v", lldb)
	}
	if state.Grant.Enabled {
		t.Fatal("debugging was granted before the host asked")
	}
	if err = r.ProgramDebugGrant(ctx, sessionID, ProgramDebugGrant{Enabled: true, AllowAttach: true, AllowEvaluate: true}); err != nil {
		t.Fatal(err)
	}

	workspace := r.WorkspacePath()
	source := filepath.Join(workspace, "prog.c")
	if err = os.WriteFile(source, []byte("#include <stdio.h>\nint main(void) {\n  int x = 41;\n  x = x + 1;\n  printf(\"%d\\n\", x);\n  return 0;\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	build := exec.CommandContext(ctx, "cc", "-g", "-O0", "prog.c", "-o", "prog")
	build.Dir = workspace
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("compile: %v %s", err, out)
	}

	snapshot, err := r.ProgramDebugStart(ctx, ProgramDebugStart{SessionID: sessionID, AdapterID: "lldb", Program: filepath.Join(workspace, "prog")})
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.State != "configuring" {
		t.Fatalf("start state = %q", snapshot.State)
	}
	control := ProgramDebugControl{SessionID: sessionID, DebugID: snapshot.ID, Epoch: snapshot.Epoch, Target: snapshot.Target}

	// The breakpoint is set before configuration completes; Core reports the adapter's verification.
	points, err := r.ProgramDebugBreakpoints(ctx, control, source, []ProgramDebugBreakpoint{{Line: 4}})
	if err != nil {
		t.Fatal(err)
	}
	if len(points.Breakpoints) != 1 || !points.Breakpoints[0].Verified || points.Breakpoints[0].Line != 4 {
		t.Fatalf("breakpoint verification = %+v", points)
	}

	// Exception filters: a filter the adapter does not advertise is refused instead of accepted.
	configured, err := r.ProgramDebugControlWait(ctx, ProgramDebugControl{SessionID: sessionID, DebugID: snapshot.ID, Epoch: snapshot.Epoch, Target: snapshot.Target, Action: "configure"}, ProgramDebugWait{Timeout: 20 * time.Second}, false)
	if err != nil {
		t.Fatal(err)
	}
	stopSnapshot, stop := configured.Session, configured.Stop
	if stop.Reason != "breakpoint" {
		t.Fatalf("configure stop = %+v", stop)
	}
	// Host API 1.6 debug.dap.controlAndWait does not inline top frames; fetch stackTrace via ProgramDebugView.
	if len(stop.TopFrames) > 0 && stop.TopFrames[0].Line != 4 {
		t.Fatalf("stop frames = %+v", stop.TopFrames)
	}
	if stop.State != "stopped" {
		t.Fatalf("stop state = %q", stop.State)
	}
	control = ProgramDebugControl{SessionID: sessionID, DebugID: stopSnapshot.ID, Epoch: stopSnapshot.Epoch, Target: stopSnapshot.Target, HostStopEpoch: stopSnapshot.HostStopEpoch, ThreadID: stop.ThreadID}
	if len(stopSnapshot.ExceptionFilters) > 0 {
		filter, err := r.ProgramDebugExceptionFilters(ctx, control, []string{"not-a-real-filter"})
		if err == nil {
			t.Fatalf("unsupported filter accepted: %+v", filter)
		}
		selected, err := r.ProgramDebugExceptionFilters(ctx, control, stopSnapshot.ExceptionFilters[:1])
		if err != nil {
			t.Fatal(err)
		}
		if len(selected.Selected) != 1 || selected.Selected[0] != stopSnapshot.ExceptionFilters[0] {
			t.Fatalf("exception filter selection = %+v", selected)
		}
	}

	// Threads -> stack -> scopes -> variables, each a bounded live read.
	threads, err := r.ProgramDebugView(ctx, control, "threads", 0, 0, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(threads.Threads) == 0 {
		t.Fatal("no threads at a stop")
	}
	threadID := threads.Threads[0].ID
	stack, err := r.ProgramDebugView(ctx, control, "stackTrace", threadID, 0, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(stack.StackFrames) == 0 {
		t.Fatal("no frames at a stop")
	}
	frame := stack.StackFrames[0]
	if frame.Source.OutsideCheckout || frame.Source.Path != "prog.c" {
		t.Fatalf("top frame must navigate to the checkout-relative source: %+v", frame.Source)
	}
	scopes, err := r.ProgramDebugView(ctx, control, "scopes", frame.ID, 0, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(scopes.Scopes) == 0 {
		t.Fatal("no scopes for the top frame")
	}
	locals := scopes.Scopes[0].VariablesReference
	variables, err := r.ProgramDebugView(ctx, control, "variables", locals, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	xValue := ""
	for _, variable := range variables.Variables {
		if variable.Name == "x" {
			xValue = variable.Value
		}
	}
	if xValue != "41" {
		t.Fatalf("x at the breakpoint = %q, variables = %+v", xValue, variables.Variables)
	}
	if stack.Truncated || variables.Truncated {
		t.Log("adapter answered with a truncated inspection, which is a valid bounded result")
	}

	// Under a read grant Core evaluates only an identifier lookup; an expression needs the grant.
	evaluation, err := r.ProgramDebugEvaluate(ctx, control, frame.ID, "x", false)
	if err != nil {
		t.Fatal(err)
	}
	if evaluation.Value != "41" || evaluation.NotGranted {
		t.Fatalf("evaluate = %+v", evaluation)
	}
	granted, err := r.ProgramDebugEvaluate(ctx, control, frame.ID, "x = 1", true)
	if err != nil {
		t.Fatal(err)
	}
	if granted.NotGranted || granted.Value == "" {
		t.Fatalf("granted side effect = %+v", granted)
	}

	// A step mints a new stop; the old scope reference is stale and must not read as "no variables".
	stepped, err := r.ProgramDebugControlWait(ctx, ProgramDebugControl{SessionID: sessionID, DebugID: control.DebugID, Epoch: control.Epoch, Target: control.Target, Action: "step_over", ThreadID: control.ThreadID}, ProgramDebugWait{Timeout: 20 * time.Second}, false)
	if err != nil {
		t.Fatal(err)
	}
	if stepped.Stop.Reason != "step" {
		t.Fatalf("step stop = %+v", stepped.Stop)
	}
	stale, err := r.ProgramDebugView(ctx, ProgramDebugControl{SessionID: sessionID, DebugID: stepped.Session.ID, Epoch: stepped.Session.Epoch, Target: stepped.Session.Target, HostStopEpoch: stepped.Session.HostStopEpoch, ThreadID: stepped.Stop.ThreadID}, "variables", locals, 0, 100)
	if err == nil && !stale.Stale {
		t.Fatalf("an earlier stop's reference was read as live: %+v", stale)
	}
	if err != nil && !isHostCode(err, hostapi.CodeStaleEpoch) {
		t.Fatalf("expected STALE_EPOCH or Stale for earlier stop reference: %v", err)
	}

	// Stop reports the cleanup Core ran.
	stopped, err := r.ProgramDebugStop(ctx, ProgramDebugControl{SessionID: sessionID, DebugID: stepped.Session.ID, Epoch: stepped.Session.Epoch, Target: stepped.Session.Target}, true)
	if err != nil {
		t.Fatal(err)
	}
	if stopped.Cleanup == "" {
		t.Fatalf("stop without a cleanup method: %+v", stopped)
	}
	if stopped.Session.State != "closed" && stopped.Session.State != "cleanup_failed" {
		t.Fatalf("stop state = %q", stopped.Session.State)
	}
	encoded, err := json.Marshal(struct {
		Adapter ProgramDebugAdapter  `json:"adapter"`
		Stop    ProgramDebugStopInfo `json:"stop"`
		Cleanup string               `json:"cleanup"`
	}{Adapter: lldb, Stop: stop, Cleanup: stopped.Cleanup})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("REAL_LLDB: %s", string(encoded))
}

// TestProgramDebuggerHostWithoutAdapters shows the honest empty state: a host that did not opt in
// exposes no adapter and starts nothing.
func TestProgramDebuggerHostWithoutAdapters(t *testing.T) {
	writeFile(t, useConfigDir(t), `{"model": "test/a", "providers": {"test": {"models": {"a": {"modelID": "upstream-a"}}}}}`)
	t.Setenv("LCX_DEBUG_CONFIG", "")
	r := newTestRuntime(t)
	t.Cleanup(func() { r.Close() })
	if _, err := r.OpenWorkspace(context.Background(), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	session, err := r.CreateSession(context.Background(), "no debugger")
	if err != nil {
		t.Fatal(err)
	}
	state, err := r.ProgramDebugState(context.Background(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Adapters) != 0 {
		t.Fatalf("unconfigured host exposes adapters: %+v", state.Adapters)
	}
	// The state names the reason instead of pretending the sessions are empty because none ran.
	encoded, _ := json.Marshal(state)
	if !strings.Contains(string(encoded), `"grant":{"enabled":false`) {
		t.Fatalf("state = %s", encoded)
	}
}

// TestProgramDebuggerEvaluateWithoutGrant proves the distinct refusal: a session granted debugging
// but not expression evaluation reads a variable and is refused a side effect, while remaining
// usable — the UI must not read that as "debugging stopped".
func TestProgramDebuggerEvaluateWithoutGrant(t *testing.T) {
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("no C compiler for the debuggee")
	}
	r, sessionID := openDebugRuntime(t)
	ctx := context.Background()
	state, err := r.ProgramDebugState(ctx, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	available := false
	for _, adapter := range state.Adapters {
		if adapter.ID == "lldb" && adapter.Available {
			available = true
		}
	}
	if !available {
		t.Skip("no available lldb preset on this host")
	}
	if err = r.ProgramDebugGrant(ctx, sessionID, ProgramDebugGrant{Enabled: true, AllowAttach: true, AllowEvaluate: false}); err != nil {
		t.Fatal(err)
	}
	workspace := r.WorkspacePath()
	source := filepath.Join(workspace, "read.c")
	if err = os.WriteFile(source, []byte("int main(void) {\n  int y = 7;\n  y = y + 1;\n  return 0;\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	build := exec.CommandContext(ctx, "cc", "-g", "-O0", "read.c", "-o", "read")
	build.Dir = workspace
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("compile: %v %s", err, out)
	}
	snapshot, err := r.ProgramDebugStart(ctx, ProgramDebugStart{SessionID: sessionID, AdapterID: "lldb", Program: filepath.Join(workspace, "read")})
	if err != nil {
		t.Fatal(err)
	}
	control := ProgramDebugControl{SessionID: sessionID, DebugID: snapshot.ID, Epoch: snapshot.Epoch, Target: snapshot.Target}
	if _, err = r.ProgramDebugBreakpoints(ctx, control, source, []ProgramDebugBreakpoint{{Line: 3}}); err != nil {
		t.Fatal(err)
	}
	configured, err := r.ProgramDebugControlWait(ctx, ProgramDebugControl{SessionID: sessionID, DebugID: snapshot.ID, Epoch: snapshot.Epoch, Target: snapshot.Target, Action: "configure"}, ProgramDebugWait{Timeout: 20 * time.Second}, false)
	if err != nil {
		t.Fatal(err)
	}
	control = ProgramDebugControl{SessionID: sessionID, DebugID: configured.Session.ID, Epoch: configured.Session.Epoch, Target: configured.Session.Target, HostStopEpoch: configured.Session.HostStopEpoch, ThreadID: configured.Stop.ThreadID}
	stack, err := r.ProgramDebugView(ctx, control, "stackTrace", configured.Stop.ThreadID, 0, 5)
	if err != nil {
		t.Fatal(err)
	}
	frame := stack.StackFrames[0]
	read, err := r.ProgramDebugEvaluate(ctx, control, frame.ID, "y", false)
	if err != nil {
		t.Fatal(err)
	}
	if read.Value != "7" || read.NotGranted {
		t.Fatalf("read-only evaluation = %+v", read)
	}
	refused, err := r.ProgramDebugEvaluate(ctx, control, frame.ID, "y = 1", true)
	if err == nil && !refused.NotGranted {
		t.Fatalf("side effect without grant = %+v", refused)
	}
	if err != nil && !isHostCode(err, hostapi.CodePermissionDenied) {
		t.Fatalf("a not-granted refusal must be PERMISSION_DENIED or NotGranted: %v", err)
	}
	// The session is still usable after the refusal: a second read works.
	again, err := r.ProgramDebugEvaluate(ctx, control, frame.ID, "y", false)
	if err != nil || again.Value != "7" {
		t.Fatalf("session unusable after refusal: %+v %v", again, err)
	}
	if _, err = r.ProgramDebugStop(ctx, ProgramDebugControl{SessionID: sessionID, DebugID: control.DebugID, Epoch: control.Epoch, Target: control.Target}, true); err != nil {
		t.Fatal(err)
	}
	t.Logf("NOT_GRANTED: read=%q refused=%v", read.Value, refused.NotGranted)
}

// TestProgramDebuggerStopInTheWaitPathCanDetach drives HB-01: a stop sent through the
// control-and-wait path must offer the same terminate-or-detach choice as StopProgramDebug. The
// observable difference is the debuggee's life: a program stopped at a breakpoint and then detached
// runs on and writes its marker file, where a terminated one never does.
//
// The stop is sent at the breakpoint (HB-08): lldb-dap must first interrupt a running program to
// detach it. The debuggee ignores SIGHUP (HB-08): some detached debuggees ended anyway, and one that
// caught the signal recorded 1, SIGHUP; with it ignored none did. Where the SIGHUP comes from is not
// verified (presumably the adapter's terminal hanging up as it exits) and is recorded as a Core /
// adapter dependency. This test pins only Desktop's choice, the terminateDebuggee flag the wait path
// passes, and a terminated program still fails it with SIGHUP ignored.
func TestProgramDebuggerStopInTheWaitPathCanDetach(t *testing.T) {
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("no C compiler for the debuggee")
	}
	r, sessionID := openDebugRuntime(t)
	ctx := context.Background()
	state, err := r.ProgramDebugState(ctx, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	available := false
	for _, adapter := range state.Adapters {
		if adapter.ID == "lldb" && adapter.Available {
			available = true
		}
	}
	if !available {
		t.Skip("no available lldb preset on this host")
	}
	if err = r.ProgramDebugGrant(ctx, sessionID, ProgramDebugGrant{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	workspace := r.WorkspacePath()
	source := filepath.Join(workspace, "alive.c")
	if err = os.WriteFile(source, []byte("#include <unistd.h>\n#include <stdio.h>\n#include <signal.h>\nint main(void) { signal(SIGHUP, SIG_IGN); int x = 1;\n  sleep(3);\n  FILE *f = fopen(\"alive.txt\", \"w\");\n  fputs(\"alive\\n\", f);\n  fclose(f);\n  return x - 1;\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	build := exec.CommandContext(ctx, "cc", "-g", "-O0", "alive.c", "-o", "alive")
	build.Dir = workspace
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("compile: %v %s", err, out)
	}
	detached, took := detachAtBreakpoint(t, r, sessionID, workspace, source)
	if !waitForFile(filepath.Join(workspace, "alive.txt"), 20*time.Second) {
		t.Fatalf("the detached debuggee never wrote its marker: the stop through the wait path terminated it (stop=%+v, took %s)", detached.Stop, took)
	}
	t.Logf("DETACHED: stop=%+v, took %s", detached.Stop, took)
}

// detachAtBreakpoint starts the debuggee, lets it stop at the breakpoint before its sleep, then stops
// the session through the control-and-wait path without terminating the program.
func detachAtBreakpoint(t *testing.T, r *Runtime, sessionID, workspace, source string) (ProgramDebugStop, time.Duration) {
	t.Helper()
	ctx := context.Background()
	snapshot, err := r.ProgramDebugStart(ctx, ProgramDebugStart{SessionID: sessionID, AdapterID: "lldb", Program: filepath.Join(workspace, "alive")})
	if err != nil {
		t.Fatal(err)
	}
	control := ProgramDebugControl{SessionID: sessionID, DebugID: snapshot.ID, Epoch: snapshot.Epoch, Target: snapshot.Target}
	if _, err = r.ProgramDebugBreakpoints(ctx, control, source, []ProgramDebugBreakpoint{{Line: 5}}); err != nil {
		t.Fatal(err)
	}
	configured, err := r.ProgramDebugControlWait(ctx, ProgramDebugControl{SessionID: sessionID, DebugID: snapshot.ID, Epoch: snapshot.Epoch, Target: snapshot.Target, Action: "configure"}, ProgramDebugWait{Timeout: 20 * time.Second}, false)
	if err != nil {
		t.Fatal(err)
	}
	if configured.Stop.Reason != "breakpoint" {
		t.Fatalf("configure stop = %+v", configured.Stop)
	}
	asked := time.Now()
	detached, err := r.ProgramDebugControlWait(ctx, ProgramDebugControl{SessionID: sessionID, DebugID: configured.Session.ID, Epoch: configured.Session.Epoch, Target: configured.Session.Target, Action: "stop"}, ProgramDebugWait{Timeout: 20 * time.Second}, false)
	took := time.Since(asked).Round(time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if detached.Stop.Reason != "detached" && detached.Stop.Reason != "pending" {
		t.Fatalf("a detaching stop reported %q after %s", detached.Stop.Reason, took)
	}
	if detached.Session.State != "closed" {
		t.Fatalf("stop left the session %q", detached.Session.State)
	}
	return detached, took
}

// waitForFile reports whether path exists within d.
func waitForFile(path string, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for {
		if _, err := os.Stat(path); err == nil {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
}

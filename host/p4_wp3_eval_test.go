package host

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/evalruntime"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/ipynb"
	"github.com/edynasty/LumenCortex/runtime"
)

func TestP4WP3EvalPreflightBounds(t *testing.T) {
	scope := hostapi.Scope{SessionID: "s1", WorkspaceID: "ws1"}
	const attachment = "att"
	const maxGeneration = "18446744073709551615"
	input := hostapi.EvalInput{EvalSessionID: "s", ArtifactID: "a", Name: "input.txt"}
	exec := hostapi.EvalKernelExecuteRequest{Scope: scope, AttachmentID: attachment, KernelID: "k", Code: "pass", CellID: "c", ExpectedGeneration: maxGeneration}
	inspect := hostapi.EvalKernelInspectRequest{Scope: scope, AttachmentID: attachment, KernelID: "k", Limit: 1000, Names: []string{"alpha"}}
	interrupt := hostapi.EvalKernelInterruptRequest{Scope: scope, AttachmentID: attachment, KernelID: "k", RequestID: "req", Generation: maxGeneration}
	// With no gate, an otherwise valid request reaches authentication. Static
	// failures must win even over that error, without probing any workspace.
	check := func(method string, body any, want hostapi.Code) {
		t.Helper()
		m, _ := hostapi.LookupMethod(method)
		var meta *hostapi.IPCCommandMeta
		if m.Kind == hostapi.KindCommand {
			meta = &hostapi.IPCCommandMeta{CommandNamespace: "ns", CommandID: "cmd"}
		}
		_, err := PreflightP4(context.Background(), 6, nil, method, p4MustJSON(t, body), meta)
		if got := hostapi.CodeOf(err); got != want {
			t.Fatalf("%s: got %v, want %s", method, err, want)
		}
	}
	const ok = hostapi.CodeNotAuthenticated
	const invalid = hostapi.CodeInvalidArgument
	check(hostapi.MethodEvalConfig, hostapi.EvalConfigRequest{}, ok)
	check(hostapi.MethodEvalKernelsList, hostapi.EvalKernelsListRequest{Scope: scope, AttachmentID: attachment}, ok)
	check(hostapi.MethodEvalKernelCreate, hostapi.EvalKernelCreateRequest{Scope: scope, AttachmentID: attachment, RuntimeID: "python"}, ok)
	check(hostapi.MethodEvalKernelRestart, hostapi.EvalKernelRestartRequest{Scope: scope, AttachmentID: attachment, KernelID: "k"}, ok)
	check(hostapi.MethodEvalKernelLifecycle, hostapi.EvalKernelLifecycleRequest{Scope: scope, AttachmentID: attachment, KernelID: "k", Action: hostapi.KernelActionClose}, ok)
	check(hostapi.MethodEvalKernelLifecycle, hostapi.EvalKernelLifecycleRequest{Scope: scope, AttachmentID: attachment, KernelID: "k", Action: "restart"}, invalid)
	check(hostapi.MethodEvalKernelExecute, exec, ok)
	check(hostapi.MethodEvalKernelInterrupt, interrupt, ok)
	check(hostapi.MethodEvalKernelInspect, inspect, ok)
	for _, bad := range []string{"", ".", "..", "a/b", "a\\b", "x y", "x\x00", "name?", strings.Repeat("k", 129)} {
		check(hostapi.MethodEvalKernelCreate, hostapi.EvalKernelCreateRequest{Scope: scope, AttachmentID: attachment, RuntimeID: bad}, invalid)
		check(hostapi.MethodEvalKernelRestart, hostapi.EvalKernelRestartRequest{Scope: scope, AttachmentID: attachment, KernelID: bad}, invalid)
		r := interrupt
		r.RequestID = bad
		check(hostapi.MethodEvalKernelInterrupt, r, invalid)
		a := exec
		a.KernelID = bad
		check(hostapi.MethodEvalKernelExecute, a, invalid)
		a = exec
		a.Inputs = []hostapi.EvalInput{input}
		a.Inputs[0].ArtifactID = bad
		check(hostapi.MethodEvalKernelExecute, a, invalid)
		a.Inputs[0] = input
		a.Inputs[0].EvalSessionID = bad
		check(hostapi.MethodEvalKernelExecute, a, invalid)
		if bad != "" {
			a = exec
			a.CellID = bad
			check(hostapi.MethodEvalKernelExecute, a, invalid)
		}
	}
	for _, bad := range []string{"0", "-1", "+1", "01", "1.0", " 1", "18446744073709551616"} {
		r := interrupt
		r.Generation = bad
		check(hostapi.MethodEvalKernelInterrupt, r, invalid)
		a := exec
		a.ExpectedGeneration = bad
		check(hostapi.MethodEvalKernelExecute, a, invalid)
	}
	for _, bad := range []string{"", " \n", "pass\x00", strings.Repeat("x", ipynb.MaxCellSourceBytes+1)} {
		a := exec
		a.Code = bad
		check(hostapi.MethodEvalKernelExecute, a, invalid)
	}
	for _, bad := range []string{"", " ", ".", "..", "../x", "a/b", "a\\b", "/tmp/x", "C:x", "x\x00", "x\n", strings.Repeat("x", 121)} {
		a := exec
		a.Inputs = []hostapi.EvalInput{input}
		a.Inputs[0].Name = bad
		check(hostapi.MethodEvalKernelExecute, a, invalid)
	}
	a := exec
	a.ExpectedGeneration = ""
	a.Code = strings.Repeat("x", ipynb.MaxCellSourceBytes)
	a.Inputs = make([]hostapi.EvalInput, 65)
	for i := range a.Inputs {
		a.Inputs[i] = input
	}
	a.Inputs[0].Name = strings.Repeat("x", 120)
	check(hostapi.MethodEvalKernelExecute, a, invalid)
	a.Inputs = a.Inputs[:64]
	check(hostapi.MethodEvalKernelExecute, a, ok)
	for _, bad := range []string{"", " ", "x\x00", "x\n", strings.Repeat("x", 129)} {
		r := inspect
		r.Names = []string{bad}
		check(hostapi.MethodEvalKernelInspect, r, invalid)
	}
	for _, limit := range []int{-1, 1001} {
		r := inspect
		r.Limit = limit
		check(hostapi.MethodEvalKernelInspect, r, invalid)
	}
	r := inspect
	r.Limit = 0
	r.Names = make([]string, 1001)
	for i := range r.Names {
		r.Names[i] = "a"
	}
	r.Names[0] = strings.Repeat("x", 128)
	check(hostapi.MethodEvalKernelInspect, r, invalid)
	r.Names = r.Names[:1000]
	check(hostapi.MethodEvalKernelInspect, r, ok)
}

func TestP4WP3EvalProjectionBounds(t *testing.T) {
	r := evalapi.Result{RequestID: "req", SessionID: "kernel", Generation: 9, StateStatus: evalapi.StateStatusLost, Status: evalapi.ResultStatusCrashed,
		Limit: "memory", Enforcement: "supervised", ExitCode: 137, PartialEffects: true, Stdout: strings.Repeat("x", (256<<10)-1) + "\u20ac",
		Usage:     evalapi.Usage{WallMS: 600, CPUMs: 12, MemoryPeakBytes: 1234, OutputBytes: 1 << 20},
		Artifacts: []evalapi.Artifact{{ID: "a", SessionID: "kernel", Path: "hidden-path", SHA256: "digest", Size: 20000}},
		Displays:  []evalapi.Display{{MIME: "image/png", Encoding: "base64", Text: strings.Repeat("YQ==", 20000), ArtifactID: "a", Size: 20000}}}
	out := p4EvalResult(r)
	if !out.Lost || out.Generation != "9" || !out.PartialEffects || out.ExitCode != 137 || out.Limit != "memory" || out.Enforcement != "supervised" || out.Usage.CPUMS != 12 || out.Usage.MemoryPeakBytes != 1234 || out.Usage.OutputBytes != 1<<20 {
		t.Fatalf("missing result metadata: %+v", out.Usage)
	}
	if !out.OutputTruncated || !out.Omitted || !utf8.ValidString(out.Stdout) || len(out.Stdout) != (256<<10)-1 || !out.Displays[0].Omitted || out.Displays[0].Text != "" || out.Displays[0].ArtifactID != "a" || out.Artifacts[0].SHA256 != "digest" || strings.Contains(string(p4MustJSON(t, out)), "hidden-path") {
		t.Fatal("unbounded output, partial display or private artifact path")
	}
}

type p4EvalFixture struct {
	*p4Fixture
	owner hostapi.Scope
}

func newP4EvalFixture(t *testing.T, opts *runtime.EvalOptions) *p4EvalFixture {
	t.Helper()
	f := newP4FixtureOptions(t, true, func(o *runtime.Options) { o.Eval = opts })
	s, err := f.engine.NewSession(context.Background(), runtime.SessionOptions{Goal: "test eval"})
	if err != nil {
		t.Fatal(err)
	}
	scope := f.scope()
	scope.SessionID = s.ID
	return &p4EvalFixture{f, scope}
}
func (f *p4EvalFixture) call(cmd, method string, req, out any, want hostapi.Code) json.RawMessage {
	f.t.Helper()
	raw, err := f.facade.Call(context.Background(), f.cc(cmd), method, p4MustJSON(f.t, req))
	if hostapi.CodeOf(err) != want {
		f.t.Fatalf("%s: got %v, want %s", method, err, want)
	}
	if err == nil && out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			f.t.Fatal(err)
		}
	}
	return raw
}

func TestP4WP3EvalDisabledAndEmpty(t *testing.T) {
	t.Setenv("LCX_EVAL_ENABLED", "true")
	t.Setenv("LCX_EVAL_PYTHON", "python3")
	missing := filepath.Join(t.TempDir(), "absent-interpreter")
	for _, tc := range []struct {
		name string
		opts *runtime.EvalOptions
		want hostapi.Code
	}{
		{"disabled", nil, hostapi.CodeNotSupported},
		{"unavailable", &runtime.EvalOptions{Python: missing, JavaScript: missing}, ""},
		{"broker", &runtime.EvalOptions{Python: missing, JavaScript: missing, Broker: &evalruntime.BrokerOptions{Socket: "private-socket", GrantID: "private-grant"}}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newP4EvalFixture(t, tc.opts)
			workspace := f.scope()
			var config hostapi.EvalConfigView
			raw := f.call("", hostapi.MethodEvalConfig, hostapi.EvalConfigRequest{Scope: &workspace, AttachmentID: f.attachment}, &config, "")
			enabled := tc.opts != nil
			if config.Enabled != enabled || config.PythonExplicit != enabled || config.JavaScriptExplicit != enabled || config.Runtimes == nil || len(config.Runtimes) != 0 || strings.Contains(string(raw), missing) || strings.Contains(string(raw), "private-") {
				t.Fatalf("incorrect config: %s", raw)
			}
			var kernels hostapi.EvalKernelsListView
			f.call("", hostapi.MethodEvalKernelsList, hostapi.EvalKernelsListRequest{Scope: f.owner, AttachmentID: f.attachment}, &kernels, tc.want)
			if enabled && (kernels.Kernels == nil || len(kernels.Kernels) != 0) {
				t.Fatalf("cold kernels: %+v", kernels)
			}
			want := tc.want
			if enabled {
				want = hostapi.CodeNotFound
			}
			f.call("", hostapi.MethodEvalKernelInspect, hostapi.EvalKernelInspectRequest{Scope: f.owner, AttachmentID: f.attachment, KernelID: "missing"}, nil, want)
		})
	}
}

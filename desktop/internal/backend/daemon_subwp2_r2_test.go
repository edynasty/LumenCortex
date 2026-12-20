package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

// longCellSeconds outlasts the bounded control call timeout: a cell that sleeps this long is a
// legitimate execution well inside Core's 300s wall budget.
var longCellSeconds = int((daemonCallTimeout + 2*time.Second) / time.Second)

func evalEnabledFixture(t *testing.T) *daemonFixture {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3 for the eval kernel")
	}
	t.Setenv("LCX_EVAL_ENABLED", "1")
	t.Setenv("LCX_EVAL_PYTHON", python)
	f := newDaemonFixture(t)
	f.open(t)
	f.trust(t)
	return f
}

// setSource sets a cell's source from a computed string (the source type is Core-internal).
func setSource[T ~string](dst *T, src string) { *dst = T(src) }

// cellStdout is the stream text a notebook cell printed.
func cellStdout(cell ExecutionCell) string {
	var b strings.Builder
	for _, o := range cell.Outputs {
		if o.OutputType == "stream" {
			b.WriteString(string(o.Text))
		}
	}
	return b.String()
}

// NEON-W3S2-01: an Eval execution and a notebook cell that run longer than daemonCallTimeout finish
// with their result, and the kernel that ran them is the same live kernel with its state intact.
func TestDaemonLongExecutionOutlivesTheControlTimeout(t *testing.T) {
	f := evalEnabledFixture(t)
	ctx := t.Context()
	evalSession, err := f.r.CreateSession(ctx, "long eval cell")
	if err != nil {
		t.Fatal(err)
	}
	nbSession, err := f.r.CreateSession(ctx, "long notebook cell")
	if err != nil {
		t.Fatal(err)
	}
	sleep := fmt.Sprintf("import time\ntime.sleep(%d)\n", longCellSeconds)

	k, err := f.r.CreateEvalKernel(ctx, evalSession.ID, "python")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.r.ExecuteEvalKernel(ctx, evalSession.ID, k.ID, "x = 41", nil, k.Generation); err != nil {
		t.Fatal(err)
	}
	nb, err := f.r.CreateExecutionNotebook(ctx, nbSession.ID, "Long", "python")
	if err != nil {
		t.Fatal(err)
	}
	for _, src := range []string{"y = 7\n" + sleep + "y += 1\nprint(y)", "print(y)"} {
		cell := ExecutionCell{CellType: "code"}
		setSource(&cell.Source, src)
		if nb, err = f.r.AddExecutionCell(ctx, nbSession.ID, nb.ID, cell, -1, nb.Version); err != nil {
			t.Fatal(err)
		}
	}

	var wg sync.WaitGroup
	var evalRes EvalKernelResult
	var evalErr, nbErr error
	var evalTook, nbTook time.Duration
	var ran ExecutionNotebook
	wg.Add(2)
	go func() {
		defer wg.Done()
		started := time.Now()
		evalRes, evalErr = f.r.ExecuteEvalKernel(ctx, evalSession.ID, k.ID, sleep+"x += 1\nprint(x)", nil, k.Generation)
		evalTook = time.Since(started)
	}()
	go func() {
		defer wg.Done()
		started := time.Now()
		ran, nbErr = f.r.RunExecutionCell(ctx, nbSession.ID, nb.ID, nb.Document.Cells[0].ID)
		nbTook = time.Since(started)
	}()
	wg.Wait()
	if evalErr != nil || nbErr != nil {
		t.Fatalf("cells of %ds: eval after %s: %v; notebook after %s: %v", longCellSeconds,
			evalTook.Round(time.Millisecond), evalErr, nbTook.Round(time.Millisecond), nbErr)
	}
	if evalTook <= daemonCallTimeout || evalRes.Status != "completed" || evalRes.Lost || strings.TrimSpace(evalRes.Stdout) != "42" {
		t.Fatalf("eval cell after %s: %+v", evalTook, evalRes)
	}
	kernels, err := f.r.EvalKernels(ctx, evalSession.ID)
	if err != nil || len(kernels) != 1 || !kernels[0].Alive || kernels[0].Generation != k.Generation {
		t.Fatalf("eval kernel after the long cell = %+v, %v (generation was %d)", kernels, err, k.Generation)
	}
	after, err := f.r.ExecuteEvalKernel(ctx, evalSession.ID, k.ID, "print(x)", nil, k.Generation)
	if err != nil || strings.TrimSpace(after.Stdout) != "42" {
		t.Fatalf("eval kernel state after the long cell: %+v, %v", after, err)
	}

	if nbTook <= daemonCallTimeout || strings.TrimSpace(cellStdout(ran.Document.Cells[0])) != "8" {
		t.Fatalf("notebook cell after %s: %#v", nbTook, ran.Document.Cells[0])
	}
	nbKernels, err := f.r.ExecutionKernels(ctx, nbSession.ID)
	if err != nil || len(nbKernels) != 1 || !nbKernels[0].Alive {
		t.Fatalf("notebook kernel after the long cell = %+v, %v", nbKernels, err)
	}
	second, err := f.r.RunExecutionCell(ctx, nbSession.ID, nb.ID, ran.Document.Cells[1].ID)
	if err != nil || strings.TrimSpace(cellStdout(second.Document.Cells[1])) != "8" {
		t.Fatalf("notebook kernel state after the long cell: %#v, %v", second.Document.Cells, err)
	}
	if again, err := f.r.ExecutionKernels(ctx, nbSession.ID); err != nil || len(again) != 1 || again[0].Generation != nbKernels[0].Generation || again[0].SessionID != nbKernels[0].SessionID {
		t.Fatalf("notebook kernel changed: %+v -> %+v, %v", nbKernels, again, err)
	}
	f.noEngine(t)
}

// The long execution timeout takes nothing from the ways to stop a cell: an interrupt (a separate,
// bounded command) and the caller's context each end a cell that would run for ten minutes.
func TestDaemonLongExecutionStillStopsOnInterruptAndCancel(t *testing.T) {
	f := evalEnabledFixture(t)
	ctx := t.Context()
	session, err := f.r.CreateSession(ctx, "stoppable cell")
	if err != nil {
		t.Fatal(err)
	}
	k, err := f.r.CreateEvalKernel(ctx, session.ID, "python")
	if err != nil {
		t.Fatal(err)
	}
	const forever = "import time\ntime.sleep(600)"

	type answer struct {
		res EvalKernelResult
		err error
	}
	done := make(chan answer, 1)
	go func() {
		res, err := f.r.ExecuteEvalKernel(ctx, session.ID, k.ID, forever, nil, k.Generation)
		done <- answer{res, err}
	}()
	requestID := ""
	for deadline := time.Now().Add(20 * time.Second); requestID == "" && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if kernels, err := f.r.EvalKernels(ctx, session.ID); err == nil && len(kernels) == 1 {
			requestID = kernels[0].ActiveRequestID
		}
	}
	if requestID == "" {
		t.Fatal("the cell never became the kernel's active request")
	}
	interrupted := time.Now()
	if _, err := f.r.InterruptEvalKernel(ctx, session.ID, k.ID, requestID, k.Generation); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-done:
		if got.err == nil && got.res.Status == "completed" {
			t.Fatalf("an interrupted cell completed: %+v", got.res)
		}
		t.Logf("interrupt answered in %s: status=%q err=%v", time.Since(interrupted).Round(time.Millisecond), got.res.Status, got.err)
	case <-time.After(15 * time.Second):
		t.Fatal("the interrupt did not end the cell")
	}

	kernels, err := f.r.EvalKernels(ctx, session.ID)
	if err != nil || len(kernels) != 1 {
		t.Fatalf("kernels = %+v, %v", kernels, err)
	}
	cctx, cancel := context.WithCancel(ctx)
	go func() {
		res, err := f.r.ExecuteEvalKernel(cctx, session.ID, k.ID, forever, nil, kernels[0].Generation)
		done <- answer{res, err}
	}()
	time.Sleep(time.Second)
	cancelled := time.Now()
	cancel()
	select {
	case got := <-done:
		if got.err == nil {
			t.Fatalf("a cancelled call answered %+v", got.res)
		}
		t.Logf("cancel answered in %s: %v", time.Since(cancelled).Round(time.Millisecond), got.err)
	case <-time.After(5 * time.Second):
		t.Fatal("cancelling the caller's context did not end the call")
	}
}

// NEON-W3S2-02: a client registered with the 1.6 grant set on a non-default daemon instance (custom
// runtime and state directories) is widened to Desktop's full 1.7 set when it connects, and a 1.7
// method that needs one of the new explicit grants then answers.
func TestDaemonGrantWideningOnACustomInstance(t *testing.T) {
	f := newDaemonFixture(t)
	bin := os.Getenv(DaemonBinaryEnv)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	run := func(args ...string) []byte {
		t.Helper()
		out, err := exec.CommandContext(ctx, bin, args...).Output()
		if err != nil {
			var stderr string
			if ee, ok := err.(*exec.ExitError); ok {
				stderr = string(ee.Stderr)
			}
			t.Fatalf("lcx-go %s: %v: %s", strings.Join(args[:3], " "), err, stderr)
		}
		return out
	}
	run(append([]string{"daemon", "ensure"}, f.flags...)...)
	var reduced []string
	for _, g := range desktopDaemonGrants() {
		if !hostapi.IsV17ExplicitCapability(g) {
			reduced = append(reduced, g)
		}
	}
	if len(reduced) == len(desktopDaemonGrants()) {
		t.Fatal("no 1.7 explicit grant to withhold")
	}
	const clientID = "lumencortex-desktop-v16grants"
	out := run(append(append([]string{"daemon", "client", "register"}, f.flags...),
		"--principal", hostPrincipal, "--client-id", clientID, "--policy", "full", "--delegation", "isolated", "--grants", strings.Join(reduced, ","))...)
	var view struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(out, &view); err != nil || view.Token == "" {
		t.Fatalf("register answered %s", out)
	}
	raw, err := json.Marshal(daemonClientRecord{ClientID: clientID, Token: view.Token})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.root, "desktop-client.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	f.open(t)
	c := f.control(t)
	if missing := withheldGrants(c); len(missing) != 0 {
		t.Fatalf("still withheld after connecting: %v", missing)
	}
	for _, g := range desktopDaemonGrants() {
		if s := c.Capability(g); !s.Permitted {
			t.Fatalf("%s not permitted: %+v", g, s)
		}
	}
	if rec := f.r.daemon.loadRecord(); rec.ClientID != clientID {
		t.Fatalf("the kept identity changed to %q: widening registered a new client", rec.ClientID)
	}
	session, err := f.r.CreateSession(t.Context(), "widened")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.r.SessionToolOutputs(t.Context(), session.ID, 10); err != nil {
		t.Fatalf("session.toolOutputs (%s) after widening: %v", hostapi.CapSessionsToolOutputsRead, err)
	}
}

//go:build unix

package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
)

const childRecoveryRootEnv = "LCX_TEST_CHILD_RECOVERY_ROOT"

// TestHelperNativeChildRecoveryOwner is the process that owns a native child's run. It holds the run until the parent
// test kills it; the parent's already-open Engine then observes the abandoned row.
func TestHelperNativeChildRecoveryOwner(t *testing.T) {
	root := os.Getenv(childRecoveryRootEnv)
	if root == "" {
		t.Skip("helper process only")
	}
	engine := openEngineAt(t, root)
	s, err := NewRunSupervisor(engine)
	if err != nil {
		t.Fatal(err)
	}
	p := &lifecycleProvider{entered: make(chan struct{})}
	parent := newParentSession(t, engine, p)
	c := subagentController{supervisor: s, parentID: parent}
	res, err := c.Spawn(context.Background(), "hold the child", "", "")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.entered:
	case <-time.After(time.Minute):
		t.Fatal("child never reached the provider")
	}
	line, err := json.Marshal(map[string]string{"parent": parent, "child": res.(SubagentNode).SessionID})
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout.WriteString(string(line) + "\n")
	time.Sleep(time.Minute)
}

// TestExplicitNativeChildReconciliationDoesNotReplay: an already-open host reconciles one abandoned native child. While
// its owner holds the run, the host is refused; after the owner dies, the host settles the residue once, leaves a live job
// for repair, and never replays the request or the tool.
func TestExplicitNativeChildReconciliationDoesNotReplay(t *testing.T) {
	useGlobalConfig(t, catalogWithAgents(delegationAgents))
	ctx := context.Background()
	root := t.TempDir()
	peer := openEngineAt(t, root)
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperNativeChildRecoveryOwner$", "-test.count=1")
	cmd.Env = append(os.Environ(), childRecoveryRootEnv+"="+root)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	killed := false
	t.Cleanup(func() {
		if !killed {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	line := make(chan string, 1)
	go func() {
		text, _ := bufio.NewReader(out).ReadString('\n')
		line <- text
	}()
	var hs struct {
		Parent string `json:"parent"`
		Child  string `json:"child"`
	}
	select {
	case text := <-line:
		if err := json.Unmarshal([]byte(strings.TrimSpace(text)), &hs); err != nil || hs.Child == "" {
			t.Fatalf("helper handshake %q: %v", text, err)
		}
	case <-time.After(90 * time.Second):
		t.Fatal("helper did not hold the child")
	}

	before := envelopeRows(t, peer, hs.Child)
	if len(before) != 1 || before[0].State != "admitted" {
		t.Fatalf("envelopes while held = %+v, want one admitted request", before)
	}
	if _, err := peer.ReconcileNativeChild(ctx, hs.Parent, hs.Child); !errors.Is(err, ErrRunHeld) {
		t.Fatalf("reconciling a held child: %v, want ErrRunHeld", err)
	}
	if page, err := peer.ListNativeChildUnknownEffects(ctx, hs.Parent, hs.Child, ChildEffectQuery{RunID: "held-run", RunEpoch: 1}); !errors.Is(err, ErrRunHeld) || len(page.Effects) != 0 {
		t.Fatalf("listing effects of a held child: %+v (%v), want ErrRunHeld and no effects", page, err)
	}
	if got := envelopeRows(t, peer, hs.Child); len(got) != 1 || got[0].ID != before[0].ID || got[0].State != "admitted" {
		t.Fatalf("a refused reconciliation changed the envelopes: %+v", got)
	}

	if err := cmd.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	killed = true
	waitErr := cmd.Wait()
	var ee *exec.ExitError
	if !errors.As(waitErr, &ee) {
		t.Fatalf("expected a killed helper: %v", waitErr)
	}
	if st, ok := ee.Sys().(syscall.WaitStatus); !ok || !st.Signaled() || st.Signal() != syscall.SIGKILL {
		t.Fatalf("helper exit status: %v", ee)
	}
	running, err := peer.store.Get(ctx, hs.Child)
	if err != nil || running.Status != "running" || running.RunEpoch != 1 || running.CurrentRunID == "" {
		t.Fatalf("the already-open host lost the abandoned run: %+v (%v)", running, err)
	}
	runID := running.CurrentRunID

	job, err := peer.SubmitJob(ctx, JobRequest{SessionID: hs.Child, Command: "sleep 30", TimeoutSeconds: 30})
	if err != nil {
		t.Fatal(err)
	}
	waitJobState(t, peer, job.ID, "running", 10*time.Second)
	fresh := openEngineAt(t, root)
	opened, err := fresh.store.Get(ctx, hs.Child)
	if err != nil {
		t.Fatal(err)
	}
	if opened.Status != "running" || opened.CurrentRunID != runID || opened.RunEpoch != 1 {
		t.Fatalf("opening a fresh Engine settled a native child with a live Job: status=%s epoch=%d sameRun=%t", opened.Status, opened.RunEpoch, opened.CurrentRunID == runID)
	}
	if got := envelopeRows(t, fresh, hs.Child); len(got) != 1 || got[0].ID != before[0].ID || got[0].State != "admitted" {
		t.Fatal("opening a fresh Engine settled the unanswered request with a live Job")
	}
	held, err := fresh.ReconcileNativeChild(ctx, hs.Parent, hs.Child)
	if err != nil || held.Decision != ChildNeedsRepair {
		t.Fatalf("reconciling with a live job = %+v (%v), want needs_repair", held, err)
	}
	if got := envelopeRows(t, peer, hs.Child); len(got) != 1 || got[0].ID != before[0].ID || got[0].State != "admitted" {
		t.Fatalf("repair refusal did not preserve the sole admitted request: count=%d", len(got))
	}
	if row, err := peer.store.Get(ctx, hs.Child); err != nil || row.Status != "running" || row.RunEpoch != 1 {
		t.Fatalf("repair refusal changed the row: %+v (%v)", row, err)
	}
	if j, err := peer.store.GetJob(ctx, job.ID); err != nil || j.State != "running" || j.CancelRequested {
		t.Fatalf("repair refusal changed the job: state=%q cancel=%t (%v)", j.State, j.CancelRequested, err)
	}
	if _, err := peer.CancelJob(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	waitJobState(t, peer, job.ID, "cancelled", 10*time.Second)

	unrelated := newTestSession(t, peer, "unrelated")
	if _, err := peer.ReconcileNativeChild(ctx, unrelated.ID, hs.Child); !errors.Is(err, session.ErrChildLaunchContract) {
		t.Fatalf("wrong parent: %v, want ErrChildLaunchContract", err)
	}

	messages := func() int64 {
		seq, err := peer.store.NewestMessageSeq(ctx, hs.Child)
		if err != nil {
			t.Fatal(err)
		}
		return seq
	}
	seqBefore := messages()
	first, err := peer.ReconcileNativeChild(ctx, hs.Parent, hs.Child)
	if err != nil || first.Decision != ChildReconciled || first.Status != "interrupted" || first.UnknownRequests != 1 ||
		first.UnknownExecutions != 0 || first.RunEpoch != 1 || first.RunID != runID {
		t.Fatalf("explicit reconciliation = %+v (%v)", first, err)
	}
	stored, err := peer.store.Get(ctx, hs.Child)
	if err != nil {
		t.Fatal(err)
	}
	var cause struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(stored.Error, &cause); err != nil || cause.Kind != session.KindStaleRunRecovered {
		t.Fatalf("stored error = %s (%v), want %s", stored.Error, err, session.KindStaleRunRecovered)
	}
	if got := envelopeRows(t, peer, hs.Child); len(got) != 1 || got[0].ID != before[0].ID || got[0].State != "unknown" {
		t.Fatalf("envelopes after reconciliation = %+v, want the one request now unknown", got)
	}

	second, err := peer.ReconcileNativeChild(ctx, hs.Parent, hs.Child)
	if err != nil {
		t.Fatal(err)
	}
	effects, err := peer.ListNativeChildUnknownEffects(ctx, hs.Parent, hs.Child, ChildEffectQuery{RunID: runID, RunEpoch: 1})
	if err != nil || len(effects.Effects) != 0 || effects.Next != 0 {
		t.Fatalf("effect page after reconciliation = %+v (%v), want an empty stable page", effects, err)
	}
	if got := envelopeRows(t, peer, hs.Child); len(got) != 1 || got[0].ID != before[0].ID || got[0].State != "unknown" {
		t.Fatalf("effect read changed the envelope: %+v", got)
	}
	if second != first || second.AppendedToolRows != 0 || messages() != seqBefore {
		t.Fatalf("second reconciliation = %+v (%v), want identical facts and nothing appended", second, err)
	}
	raw, err := json.Marshal(second)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "command") || strings.Contains(string(raw), "reasoning") || strings.Contains(string(raw), "hold the child") {
		t.Fatalf("the report exposes private material: %d bytes", len(raw))
	}
}

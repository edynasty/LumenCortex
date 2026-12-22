//go:build darwin || linux

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// A real first Run commits one tool result and stops at max_steps. Resume must
// run a new request on this very worker, not create a replacement checkout.
func interruptedCheckout(t *testing.T, e *Engine, s *RunSupervisor, parent string) (ChildRecoveryCommand, string) {
	t.Helper()
	ctx := context.Background()
	task, err := s.startExecutionTask(ctx, parent, "continue work in this checkout", "", "", AgentOptions{MaxSteps: 1})
	if err != nil {
		t.Fatal(err)
	}
	id := task.SessionID
	waitInactive(t, s, id)
	row, err := e.store.Get(ctx, id)
	if err != nil || row.Status != "interrupted" || sessionErrorFields(t, e, id)["kind"] != "max_steps" {
		t.Fatalf("initial run %q %s: %v", row.Status, row.Error, err)
	}
	binding, err := e.SessionRuntime(ctx, id)
	if err != nil || binding.Owner != id {
		t.Fatalf("binding %+v: %v", binding, err)
	}
	return ChildRecoveryCommand{CommandID: "resume-" + id, ParentID: parent, ChildID: id, RunID: row.CurrentRunID, Epoch: row.RunEpoch, Action: ChildResume}, binding.Path
}

func TestNativeChildWorktreeDriftColdReopen(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	initGitRepo(t, root)
	e, s := openTaskEngine(t, root)
	t.Cleanup(func() { s.Close(); _ = e.Close() })
	p := &executionRetryProvider{responses: []protocol.ProviderResponse{toolCallResponse("first", "write_file", `{"path":"from-worker","content":"owned by worker"}`)}}
	parent := newParentSession(t, e, p)
	c, path := interruptedCheckout(t, e, s, parent)
	requireFile := func(rel, want string) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(path, rel))
		if err != nil || string(b) != want {
			t.Fatalf("%s=%q %v", rel, b, err)
		}
	}
	requireFile("from-worker", "owned by worker")
	original, err := e.store.Get(ctx, c.ChildID)
	if err != nil {
		t.Fatal(err)
	}
	var meta struct {
		Subagent struct {
			Witness struct {
				Digest string `json:"digest"`
				RunID  string `json:"runId"`
				Epoch  int64  `json:"epoch"`
			} `json:"worktreeWitness"`
		} `json:"subagent"`
	}
	if err := json.Unmarshal(original.Metadata, &meta); err != nil {
		t.Fatal(err)
	}
	witness := meta.Subagent.Witness
	if witness.RunID != c.RunID || witness.Epoch != c.Epoch || len(witness.Digest) != 71 || strings.Contains(string(original.Metadata), "owned by worker") {
		t.Fatalf("invalid body-free witness %+v", witness)
	}
	plan, err := e.NativeChildRecoveryPlan(ctx, c.ParentID, "")
	if err != nil || len(plan) != 1 || plan[0].WorktreeDigest != witness.Digest {
		t.Fatalf("recovery plan does not carry the recorded worktree digest %s: %+v %v", witness.Digest, plan, err)
	}
	// Neither arbitrary Host metadata nor an agent task-state write owns the protected sample.
	if err := e.store.SetHostMetadataKey(ctx, c.ChildID, "subagent", json.RawMessage(`{"worktreeWitness":null}`)); !errors.Is(err, session.ErrCoreMetadataKey) {
		t.Fatalf("host overwrite: %v", err)
	}
	priorState, err := e.store.LatestTaskState(ctx, c.ChildID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.PutTaskState(ctx, c.ChildID, session.TaskStateWrite{Base: priorState.Version, Reason: "agent", JSON: priorState.JSON}); err != nil {
		t.Fatal(err)
	}
	checked, err := e.store.Get(ctx, c.ChildID)
	if err != nil || string(checked.Metadata) != string(original.Metadata) {
		t.Fatalf("task update changed metadata: %v", err)
	}
	s.Close()
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	gitIn(t, path, "commit", "--allow-empty", "-m", "external HEAD change")
	peer, sup := openTaskEngine(t, root)
	defer peer.Close()
	defer sup.Close()
	after := &executionRetryProvider{responses: []protocol.ProviderResponse{toolCallResponse("resumed", "write_file", `{"path":"resumed","content":"new work"}`)}}
	bindRef(peer, "b0", after)
	refusal := func(missing bool) string {
		t.Helper()
		_, err := sup.RecoverNativeChild(ctx, c)
		var d *ChildWorktreeDrift
		if !errors.As(err, &d) || d.MissingWitness != missing || len(d.CurrentDigest) != 71 {
			t.Fatalf("want drift missing=%v, got %v (%+v)", missing, err, d)
		}
		row, err := peer.store.Get(ctx, c.ChildID)
		if err != nil || row.RunEpoch != c.Epoch || row.CurrentRunID != c.RunID || after.requests != 0 {
			t.Fatalf("refusal ran a worker: epoch=%d calls=%d error=%v", row.RunEpoch, after.requests, err)
		}
		return d.CurrentDigest
	}
	first := refusal(false)
	c.ConfirmWorktreeDigest = first
	// Inject a second change after early authorization, before atomic Start.
	var peerLeaseError error
	func() {
		testHookBeforeBeginRun = func() {
			_, peerLeaseError = peer.SessionGitStage(ctx, c.ChildID, "from-worker")
			if err := os.WriteFile(filepath.Join(path, "external"), []byte("external-dirty"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		defer func() { testHookBeforeBeginRun = nil }()
		c.ConfirmWorktreeDigest = refusal(false)
	}()
	if c.ConfirmWorktreeDigest == first || !errors.Is(peerLeaseError, ErrWorktreeBusy) {
		t.Fatalf("second sample/lease: %v equal=%v", peerLeaseError, c.ConfirmWorktreeDigest == first)
	}
	r, err := sup.RecoverNativeChild(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	waitInactive(t, sup, c.ChildID)
	requireFile("resumed", "new work")
	requireFile("external", "external-dirty")
	if r.Epoch != 2 || r.SessionID != c.ChildID || r.RunID == c.RunID || after.requests != 1 {
		t.Fatalf("result %+v, calls=%d", r, after.requests)
	}
	// A successful command receipt is independent of current checkout, after another cold Open.
	sup.Close()
	if err := peer.Close(); err != nil {
		t.Fatal(err)
	}
	last, ls := openTaskEngine(t, root)
	defer last.Close()
	defer ls.Close()
	noCalls := &executionRetryProvider{}
	bindRef(last, "b0", noCalls)
	again, err := ls.RecoverNativeChild(ctx, c)
	if err != nil || again != r {
		t.Fatalf("replayed receipt %+v %v", again, err)
	}
	next := c
	next.Epoch = r.Epoch
	next.RunID = r.RunID
	next.CommandID = "next-epoch"
	gitIn(t, path, "add", "external")
	if _, err = ls.RecoverNativeChild(ctx, next); err == nil {
		t.Fatal("old token authorized subsequent epoch/index change")
	} else {
		var fresh *ChildWorktreeDrift
		if !errors.As(err, &fresh) || fresh.CurrentDigest == c.ConfirmWorktreeDigest {
			t.Fatalf("stale epoch token %v", err)
		}
	}
	c.ConfirmWorktreeDigest = first
	if _, err := ls.RecoverNativeChild(ctx, c); !errors.Is(err, session.ErrRunAdmission) {
		t.Fatalf("same id changed intent: %v", err)
	}
	if noCalls.requests != 0 {
		t.Fatalf("%d extra requests", noCalls.requests)
	}
}

func TestNativeChildWorktreeLegacyAndUnobservable(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	initGitRepo(t, root)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	p := &executionRetryProvider{responses: []protocol.ProviderResponse{toolCallResponse("original", "list_dir", `{"path":"."}`)}}
	parent := newParentSession(t, e, p)
	c, path := interruptedCheckout(t, e, s, parent)
	// This is the pre-witness native marker. Ordinary metadata writers cannot perform this fixture change.
	marker, _ := json.Marshal(map[string]string{"mode": "execution", "parentSessionId": parent})
	if err := e.store.SetCoreMetadataKey(ctx, c.ChildID, "subagent", marker); err != nil {
		t.Fatal(err)
	}
	_, err := s.RecoverNativeChild(ctx, c)
	var d *ChildWorktreeDrift
	if !errors.As(err, &d) || !d.MissingWitness {
		t.Fatalf("legacy state silently accepted: %v", err)
	}
	c.ConfirmWorktreeDigest = d.CurrentDigest
	outside := t.TempDir()
	file := filepath.Join(outside, "private-name")
	if err := os.WriteFile(file, []byte("private-content"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, filepath.Join(path, "outside")); err != nil {
		t.Fatal(err)
	}
	_, err = s.RecoverNativeChild(ctx, c)
	if !errors.Is(err, ErrWorktreeUnverifiable) || strings.Contains(err.Error(), "private") || p.requests != 1 {
		t.Fatalf("unobservable allowed or disclosed: calls=%d %v", p.requests, err)
	}
	if err := os.Remove(filepath.Join(path, "outside")); err != nil {
		t.Fatal(err)
	}
	r, err := s.RecoverNativeChild(ctx, c)
	if err != nil || r.Epoch != 2 {
		t.Fatalf("explicit confirmation %+v %v", r, err)
	}
	waitInactive(t, s, c.ChildID)
}

// A worktree confirmation and a fault-budget extension authorize different
// things. Neither is transferable, even between two observations of one epoch.
func TestExhaustedRecoveryGrantBindsConfirmedCheckout(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	initGitRepo(t, root)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	p := &executionRetryProvider{responses: []protocol.ProviderResponse{toolCallResponse("initial", "list_dir", `{"path":"."}`), toolCallResponse("finish", "work_unit_update", `{"id":"task","status":"completed","summary":"confirmed"}`)}}
	parent := newParentSession(t, e, p)
	c, path := interruptedCheckout(t, e, s, parent)
	for i := 0; i <= session.DefaultChildFaultRecoveries; i++ {
		r := crashAuthorizedRun(t, root, c)
		if r.SessionID != c.ChildID || r.Epoch != c.Epoch+1 || r.FaultDebit != (i > 0) {
			t.Fatalf("crash %d: %+v", i, r)
		}
		c.Epoch, c.RunID, c.CommandID = r.Epoch, r.RunID, "recover-"+r.RunID
	}
	if _, err := s.RecoverNativeChild(ctx, c); !errors.Is(err, session.ErrRecoveryLimit) {
		t.Fatalf("exhausted recovery without an extension: %v", err)
	}
	before := len(envelopeRows(t, e, c.ChildID))
	setBody := func(value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(path, "reviewed"), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	setBody("A")
	var a *ChildWorktreeDrift
	if err := s.AuthorizeNativeChildRecovery(ctx, c); !errors.As(err, &a) {
		t.Fatalf("grant reserved before the Host observed the changed checkout: %v", err)
	}
	c.ConfirmWorktreeDigest = a.CurrentDigest
	if err := s.AuthorizeNativeChildRecovery(ctx, c); err != nil {
		t.Fatal(err)
	}
	setBody("B")
	var b *ChildWorktreeDrift
	if _, err := s.RecoverNativeChild(ctx, c); !errors.As(err, &b) || a.CurrentDigest == b.CurrentDigest {
		t.Fatalf("original grant accepted a different checkout: %v", err)
	}
	replacement := c
	replacement.ConfirmWorktreeDigest = b.CurrentDigest
	if _, err := s.RecoverNativeChild(ctx, replacement); !errors.Is(err, session.ErrRunAdmission) {
		t.Fatalf("changed intent spent the original grant: %v", err)
	}
	if err := s.AuthorizeNativeChildRecovery(ctx, replacement); !errors.Is(err, session.ErrRunAdmission) {
		t.Fatalf("same ID replaced the original grant: %v", err)
	}
	replacement.CommandID = "replacement"
	if err := s.AuthorizeNativeChildRecovery(ctx, replacement); !errors.Is(err, session.ErrRunAdmission) {
		t.Fatalf("second ID replaced this epoch's grant: %v", err)
	}
	row, err := e.store.Get(ctx, c.ChildID)
	if err != nil || row.RunEpoch != c.Epoch || row.CurrentRunID != c.RunID || row.Status != "interrupted" || len(envelopeRows(t, e, c.ChildID)) != before || p.requests != 1 {
		t.Fatalf("refused grant started a worker: %+v, %v, sends=%d", row, err, p.requests)
	}
	setBody("A")
	r, err := s.RecoverNativeChild(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	waitInactive(t, s, c.ChildID)
	again, err := s.RecoverNativeChild(ctx, c)
	if err != nil || r != again || r.Epoch != c.Epoch+1 || !r.FaultDebit || len(envelopeRows(t, e, c.ChildID)) != before+1 || p.requests != 2 {
		t.Fatalf("confirmed recovery/replay: %+v, %+v, %v, sends=%d", r, again, err, p.requests)
	}
}

func TestTwoResumedWorktreesConflictingApplyIsAtomic(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	initGitRepo(t, root)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	p := &executionRetryProvider{responses: []protocol.ProviderResponse{toolCallResponse("first-a", "write_file", `{"path":"a-first","content":"retained A"}`), toolCallResponse("first-b", "write_file", `{"path":"b-first","content":"retained B"}`), toolCallResponse("resume-a", "write_file", `{"path":"shared.txt","content":"resumed A"}`), toolCallResponse("resume-b", "write_file", `{"path":"shared.txt","content":"resumed B"}`)}}
	parent := newParentSession(t, e, p)
	a, ap := interruptedCheckout(t, e, s, parent)
	b, bp := interruptedCheckout(t, e, s, parent)
	if ap == bp {
		t.Fatal("shared checkout")
	}
	for _, c := range []ChildRecoveryCommand{a, b} {
		r, err := s.RecoverNativeChild(ctx, c)
		if err != nil || r.Epoch != 2 || r.SessionID != c.ChildID {
			t.Fatalf("clean resume %+v: %v", r, err)
		}
		waitInactive(t, s, c.ChildID)
	}
	for i, path := range []string{ap, bp} {
		got, err := os.ReadFile(filepath.Join(path, "shared.txt"))
		want := []string{"resumed A", "resumed B"}[i]
		if err != nil || string(got) != want {
			t.Fatalf("worktree %d got %q %v", i, got, err)
		}
		gitIn(t, path, "add", ".")
		gitIn(t, path, "commit", "-m", want)
	}
	if _, err := e.ApplySessionWorktree(ctx, a.ChildID); err != nil {
		t.Fatal(err)
	}
	head := gitHead(t, root)
	res, err := e.ApplySessionWorktree(ctx, b.ChildID)
	if err == nil || res.Plan.CanApply || !reflect.DeepEqual(res.Plan.OverlappingFiles, []string{"shared.txt"}) {
		t.Fatalf("conflicting apply %+v %v", res.Plan, err)
	}
	got, err := os.ReadFile(filepath.Join(root, "shared.txt"))
	if err != nil || string(got) != "resumed A" || gitHead(t, root) != head || gitIn(t, root, "status", "--porcelain") != "" {
		t.Fatalf("partial apply, shared=%q err=%v", got, err)
	}
	if _, err := os.Stat(filepath.Join(root, "b-first")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("nonoverlapping portion of refused commit reached parent")
	}
	if p.requests != 4 {
		t.Fatalf("unexpected requests %d", p.requests)
	}
}

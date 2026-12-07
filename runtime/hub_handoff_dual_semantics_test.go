package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

func leaseRefFor(l HubTaskLease) HubTaskLeaseRef {
	return HubTaskLeaseRef{
		RootID:    l.RootID,
		UnitID:    l.UnitID,
		Holder:    l.Holder,
		LeaseID:   l.LeaseID,
		ExpiresAt: l.ExpiresAt,
		UpdatedAt: l.UpdatedAt,
	}
}

// TestHubHandoffSecondHandoffFromIdleSourceFailsClosed reproduces HUB-XR-O1 (D3):
// after A hands off u1 to B, a second handoff from idle non-holder A to C with a new CommandID
// must fail closed instead of starting an unleased competing worker C alongside live owner B.
func TestHubHandoffSecondHandoffFromIdleSourceFailsClosed(t *testing.T) {
	useGlobalConfig(t, withConcurrency(8, 4))
	dir := t.TempDir()
	e, err := Open(Options{Workspace: dir})
	if err != nil {
		t.Fatal(err)
	}
	sup, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		sup.Close()
		e.Close()
	})

	p := &handoffProvider{hold: true, gate: make(chan struct{})}
	sourceA := newParentSession(t, e, p)
	targetB := newParentSession(t, e, p)
	targetC := newParentSession(t, e, p)
	ctx := context.Background()

	if err := e.ConfigureHub(ctx, sourceA, []HubTaskSpec{{ID: "u1", Goal: "HUB:unit"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := sup.Start(ctx, sourceA, AgentOptions{Policy: "read-only", Interactive: true, MaxSteps: 3}); err != nil {
		t.Fatal(err)
	}
	p.waitRequest(t)
	u1, err := e.ClaimHubTask(ctx, HubLeaseRequest{Root: sourceA, Unit: "u1", Holder: sourceA, TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}

	if got, err := sup.Handoff(ctx, HubHandoff{
		Source:    sourceA,
		Target:    targetB,
		Mode:      HubHandoffModeTaskTransfer,
		Leases:    []HubTaskLeaseRef{leaseRefFor(u1)},
		Note:      "first handoff",
		CommandID: "handoff-1",
	}); err != nil || got != targetB {
		t.Fatalf("first handoff A->B: got=%q err=%v", got, err)
	}
	p.waitCount(t, 2)

	// A is now idle and holds 0 live leases while B holds u1. A second handoff A->C must fail closed.
	if got, err := sup.Handoff(ctx, HubHandoff{
		Source:    sourceA,
		Target:    targetC,
		Note:      "second handoff from idle source",
		CommandID: "handoff-2",
	}); !errors.Is(err, ErrHubLeaseNotHeld) {
		t.Fatalf("second handoff from idle non-holder A->C: got=%q err=%v, want ErrHubLeaseNotHeld", got, err)
	}
	if sup.Active(targetC) {
		t.Fatal("refused second handoff started competing worker C")
	}
	if !sup.Active(targetB) {
		t.Fatal("refused second handoff disturbed live owner B")
	}
	leases, err := e.HubTaskLeases(ctx, sourceA)
	if err != nil {
		t.Fatal(err)
	}
	if len(leases) != 1 || leases[0].Holder != targetB {
		t.Fatalf("leases after refused second handoff: %+v, want u1 held by %s", leases, targetB)
	}

	sup.Cancel(targetB)
	waitInactive(t, sup, sourceA, targetB, targetC)
	sup.Close()
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(Options{Workspace: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	cRow, err := reopened.store.Get(ctx, targetC)
	if err != nil {
		t.Fatal(err)
	}
	if cRow.RunEpoch != 0 {
		t.Fatalf("refused target C was admitted (run_epoch=%d)", cRow.RunEpoch)
	}
}

// TestHubHandoffRollbackNeverStealsTargetsPreExistingLease reproduces the blanket rollback defect:
// if target already owns a live lease u2 and a handoff of u1 from source -> target fails at target
// admission, neither atomic failure nor exact-CAS rollback ever steals target's pre-existing lease u2.
func TestHubHandoffRollbackNeverStealsTargetsPreExistingLease(t *testing.T) {
	useGlobalConfig(t, withConcurrency(8, 4))
	dir := t.TempDir()
	e, err := Open(Options{Workspace: dir})
	if err != nil {
		t.Fatal(err)
	}
	sup, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		sup.Close()
		e.Close()
	})

	p := &handoffProvider{hold: true, gate: make(chan struct{})}
	source := newParentSession(t, e, p)
	otherRoot := newParentSession(t, e, p)
	target := newParentSession(t, e, p)
	ctx := context.Background()

	if err := e.ConfigureHub(ctx, source, []HubTaskSpec{{ID: "u1", Goal: "HUB:source-unit"}}); err != nil {
		t.Fatal(err)
	}
	if err := e.ConfigureHub(ctx, otherRoot, []HubTaskSpec{{ID: "u2", Goal: "HUB:target-unit"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := sup.Start(ctx, source, AgentOptions{Policy: "read-only", Interactive: true, MaxSteps: 3}); err != nil {
		t.Fatal(err)
	}
	p.waitRequest(t)
	u1Before, err := e.ClaimHubTask(ctx, HubLeaseRequest{Root: source, Unit: "u1", Holder: source, TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	u2Before, err := e.ClaimHubTask(ctx, HubLeaseRequest{Root: otherRoot, Unit: "u2", Holder: target, TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	// Hold target's run lock externally (as another Engine/process would): s.Active(target) is
	// false so pre-check passes, and target admission fails inside s.Start with ErrRunHeld.
	targetLock, err := e.acquireRun(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sup.Handoff(ctx, HubHandoff{
		Source: source,
		Target: target,
		Mode:   HubHandoffModeTaskTransfer,
		Leases: []HubTaskLeaseRef{leaseRefFor(u1Before)},
		Note:   "must fail cleanly",
	}); !errors.Is(err, ErrRunHeld) {
		targetLock.Release()
		t.Fatalf("handoff to locked target err = %v, want ErrRunHeld", err)
	}
	targetLock.Release()

	// Source must still own u1 with its exact original identity (zero pre-commit move).
	srcLeases, err := e.HubTaskLeases(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	if len(srcLeases) != 1 || srcLeases[0].Holder != source || srcLeases[0].LeaseID != u1Before.LeaseID || !srcLeases[0].UpdatedAt.Equal(u1Before.UpdatedAt) {
		t.Fatalf("source u1 after failed handoff: %+v, want untouched %+v", srcLeases, u1Before)
	}
	// Target's pre-existing lease u2 must NEVER be stolen or mutated!
	otherLeases, err := e.HubTaskLeases(ctx, otherRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(otherLeases) != 1 || otherLeases[0].Holder != target || otherLeases[0].LeaseID != u2Before.LeaseID || !otherLeases[0].UpdatedAt.Equal(u2Before.UpdatedAt) {
		t.Fatalf("target pre-existing lease u2 was stolen or mutated: %+v, want %+v", otherLeases, u2Before)
	}

	// Also exercise explicit exact-CAS transfer + rollback helper directly: rolling back u1 restores
	// u1 to source while never touching target's pre-existing u2.
	moved, err := e.TransferHubTaskLeasesExact(ctx, source, target, []HubTaskLeaseRef{{
		RootID: source, UnitID: "u1", Holder: source,
		LeaseID: u1Before.LeaseID, ExpiresAt: u1Before.ExpiresAt, UpdatedAt: u1Before.UpdatedAt,
	}})
	if err != nil || len(moved) != 1 {
		t.Fatalf("TransferHubTaskLeasesExact: moved=%+v err=%v", moved, err)
	}
	restored, err := e.RollbackHubTaskLeaseTransfer(ctx, moved)
	if err != nil || restored != 1 {
		t.Fatalf("RollbackHubTaskLeaseTransfer: restored=%d err=%v", restored, err)
	}
	sup.Close()
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(Options{Workspace: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	srcAfter, err := reopened.HubTaskLeases(ctx, source)
	if err != nil || len(srcAfter) != 1 || srcAfter[0].Holder != source || srcAfter[0].LeaseID != u1Before.LeaseID {
		t.Fatalf("reopened u1 = %+v (err=%v), want %+v", srcAfter, err, u1Before)
	}
	otherAfter, err := reopened.HubTaskLeases(ctx, otherRoot)
	if err != nil || len(otherAfter) != 1 || otherAfter[0].Holder != target || otherAfter[0].LeaseID != u2Before.LeaseID || !otherAfter[0].UpdatedAt.Equal(u2Before.UpdatedAt) {
		t.Fatalf("reopened u2 = %+v (err=%v), want untouched %+v", otherAfter, err, u2Before)
	}
}

// TestHubHandoffConversationOnlyUnblockedByHistoricalExpiredAndForeignLeases proves:
//  1. Explicit conversation-only handoff is never blocked by historical task graphs, expired lease
//     rows, or live leases held by another session, and never reads/transfers/resurrects/touches them.
//  2. Default Mode == "" with a historical task graph or expired lease rows (0 live leases) succeeds
//     as conversation-only without resurrecting expired rows.
func TestHubHandoffConversationOnlyUnblockedByHistoricalExpiredAndForeignLeases(t *testing.T) {
	useGlobalConfig(t, withConcurrency(8, 4))
	dir := t.TempDir()
	e, err := Open(Options{Workspace: dir})
	if err != nil {
		t.Fatal(err)
	}
	sup, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		sup.Close()
		e.Close()
	})

	p := &handoffProvider{hold: true, gate: make(chan struct{})}
	source := newParentSession(t, e, p)
	foreignHolder := newParentSession(t, e, p)
	convTarget1 := newParentSession(t, e, p)
	convTarget2 := newParentSession(t, e, p)
	ctx := context.Background()

	if err := e.ConfigureHub(ctx, source, []HubTaskSpec{
		{ID: "u-live", Goal: "HUB:foreign-live"},
		{ID: "u-exp", Goal: "HUB:historical-expired"},
	}); err != nil {
		t.Fatal(err)
	}
	foreignLive, err := e.ClaimHubTask(ctx, HubLeaseRequest{Root: source, Unit: "u-live", Holder: foreignHolder, TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	// Create a short lease on source and expire it.
	if _, err := e.ClaimHubTask(ctx, HubLeaseRequest{Root: source, Unit: "u-exp", Holder: source, TTL: 20 * time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(40 * time.Millisecond)

	// Explicit conversation-only handoff must succeed even while foreignHolder holds u-live and u-exp is expired!
	got, err := sup.Handoff(ctx, HubHandoff{
		Source:    source,
		Target:    convTarget1,
		Mode:      HubHandoffModeConversation,
		Note:      "conversation continuity only",
		CommandID: "conv-1",
	})
	if err != nil || got != convTarget1 {
		t.Fatalf("explicit conversation handoff failed: got=%q err=%v", got, err)
	}
	p.waitRequest(t)
	sup.Cancel(convTarget1)
	waitInactive(t, sup, convTarget1)

	// Verify foreign live lease is completely untouched and expired lease was NOT resurrected.
	rawLeases, err := e.store.TaskLeases(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range rawLeases {
		switch l.UnitID {
		case "u-live":
			if l.Holder != foreignHolder || l.LeaseID != foreignLive.LeaseID || !l.UpdatedAt.Equal(foreignLive.UpdatedAt) {
				t.Fatalf("conversation handoff mutated foreign live lease: %+v, want %+v", l, foreignLive)
			}
		case "u-exp":
			if !l.Expired || l.Holder != source {
				t.Fatalf("conversation handoff resurrected expired lease: %+v", l)
			}
		}
	}

	// Release foreignLive so only the historical task graph + expired row u-exp remain (0 live leases).
	if err := e.ReleaseHubTaskLease(ctx, source, "u-live", foreignHolder); err != nil {
		t.Fatal(err)
	}
	// Compatibility default Mode == "" with only expired rows / historical task graph must succeed
	// as conversation-only and NEVER resurrect the expired row.
	got2, err := sup.Handoff(ctx, HubHandoff{
		Source:    source,
		Target:    convTarget2,
		Note:      "compat conversation with expired row",
		CommandID: "conv-2",
	})
	if err != nil || got2 != convTarget2 {
		t.Fatalf("compat conversation handoff with expired row failed: got=%q err=%v", got2, err)
	}
	p.waitCount(t, 2)
	sup.Cancel(convTarget2)
	waitInactive(t, sup, convTarget2)

	// Confirm zero task.lease.transferred events were emitted and u-exp remained expired (never moved to convTarget2).
	page, err := e.QueryRuntimeEvents(ctx, RuntimeEventQuery{SessionID: source, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range page.Events {
		if ev.Type == "task.lease.transferred" {
			t.Fatalf("conversation-only handoff published task.lease.transferred: %+v", ev)
		}
	}
	rawAfter, err := e.store.TaskLeases(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range rawAfter {
		if l.UnitID == "u-exp" && (!l.Expired || l.Holder != source) {
			t.Fatalf("compat handoff resurrected expired lease: %+v", l)
		}
	}
	sup.Close()
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(Options{Workspace: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	liveAfterReopen, err := reopened.HubTaskLeases(ctx, source)
	if err != nil || len(liveAfterReopen) != 0 {
		t.Fatalf("reopened live leases = %+v (err=%v), want 0", liveAfterReopen, err)
	}
}

// TestHubHandoffExplicitTaskTransferExactTupleAndCommandJSON validates explicit task_transfer
// mode (including via HubVerbHandoff JSON args), selective unit transfer, exact tuple mismatch
// refusal, silent preemption refusal, and malformed request rejection.
func TestHubHandoffExplicitTaskTransferExactTupleAndCommandJSON(t *testing.T) {
	useGlobalConfig(t, withConcurrency(8, 4))
	dir := t.TempDir()
	e, err := Open(Options{Workspace: dir})
	if err != nil {
		t.Fatal(err)
	}
	sup, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		sup.Close()
		e.Close()
	})

	p := &handoffProvider{hold: true, gate: make(chan struct{})}
	source := newParentSession(t, e, p)
	target := newParentSession(t, e, p)
	other := newParentSession(t, e, p)
	ctx := context.Background()

	if err := e.ConfigureHub(ctx, source, []HubTaskSpec{
		{ID: "u1", Goal: "HUB:u1"},
		{ID: "u2", Goal: "HUB:u2"},
		{ID: "u3", Goal: "HUB:u3-other"},
	}); err != nil {
		t.Fatal(err)
	}
	u1, err := e.ClaimHubTask(ctx, HubLeaseRequest{Root: source, Unit: "u1", Holder: source, TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	u2, err := e.ClaimHubTask(ctx, HubLeaseRequest{Root: source, Unit: "u2", Holder: source, TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	u3, err := e.ClaimHubTask(ctx, HubLeaseRequest{Root: source, Unit: "u3", Holder: other, TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}

	// Malformed requests fail closed with ErrHubHandoffInvalid.
	for name, req := range map[string]HubHandoff{
		"unknown_mode": {Source: source, Target: target, Mode: HubHandoffMode("bogus")},
		"task_transfer_without_leases": {
			Source: source, Target: target, Mode: HubHandoffModeTaskTransfer,
		},
		"conversation_with_leases": {
			Source: source, Target: target, Mode: HubHandoffModeConversation,
			Leases: []HubTaskLeaseRef{{RootID: source, UnitID: "u1", Holder: source, LeaseID: u1.LeaseID, ExpiresAt: u1.ExpiresAt, UpdatedAt: u1.UpdatedAt}},
		},
		"missing_version_token": {
			Source: source, Target: target, Mode: HubHandoffModeTaskTransfer,
			Leases: []HubTaskLeaseRef{{RootID: source, UnitID: "u1", Holder: source, LeaseID: u1.LeaseID, ExpiresAt: u1.ExpiresAt}},
		},
	} {
		if _, err := sup.Handoff(ctx, req); !errors.Is(err, ErrHubHandoffInvalid) {
			t.Fatalf("%s: err=%v, want ErrHubHandoffInvalid", name, err)
		}
	}

	// Silent preemption (u3 held by other) & stale tuple must fail closed with ErrHubLeaseNotHeld.
	for name, ref := range map[string]HubTaskLeaseRef{
		"silent_preemption_other_holder": {
			RootID: source, UnitID: "u3", Holder: other, LeaseID: u3.LeaseID, ExpiresAt: u3.ExpiresAt, UpdatedAt: u3.UpdatedAt,
		},
		"silent_preemption_spoofed_holder": {
			RootID: source, UnitID: "u3", Holder: source, LeaseID: u3.LeaseID, ExpiresAt: u3.ExpiresAt, UpdatedAt: u3.UpdatedAt,
		},
		"stale_lease_id": {
			RootID: source, UnitID: "u1", Holder: source, LeaseID: "stale-id", ExpiresAt: u1.ExpiresAt, UpdatedAt: u1.UpdatedAt,
		},
		"stale_updated_at": {
			RootID: source, UnitID: "u1", Holder: source, LeaseID: u1.LeaseID, ExpiresAt: u1.ExpiresAt, UpdatedAt: u1.UpdatedAt.Add(-time.Second),
		},
		"stale_expires_at": {
			RootID: source, UnitID: "u1", Holder: source, LeaseID: u1.LeaseID, ExpiresAt: u1.ExpiresAt.Add(time.Second), UpdatedAt: u1.UpdatedAt,
		},
	} {
		if _, err := sup.Handoff(ctx, HubHandoff{
			Source: source, Target: target, Mode: HubHandoffModeTaskTransfer, Leases: []HubTaskLeaseRef{ref},
		}); !errors.Is(err, ErrHubLeaseNotHeld) {
			t.Fatalf("%s: err=%v, want ErrHubLeaseNotHeld", name, err)
		}
	}

	// Execute explicit selective task_transfer of u1 ONLY via HubVerbHandoff JSON command.
	argsRaw, err := json.Marshal(HubArgs{
		Target: target,
		Note:   "transfer u1 only",
		Mode:   HubHandoffModeTaskTransfer,
		Leases: []HubTaskLeaseRef{leaseRefFor(u1)},
	})
	if err != nil {
		t.Fatal(err)
	}
	// While source is idle, explicit task_transfer must fail closed with ErrHubRunInactive.
	if resIdle, errIdle := sup.Command(ctx, HubCommand{
		SessionID: source, Verb: HubVerbHandoff, CommandID: "cmd-explicit-u1-idle", Args: argsRaw,
	}); !errors.Is(errIdle, ErrHubRunInactive) || resIdle.Status != HubRejected {
		t.Fatalf("HubVerbHandoff explicit task_transfer on idle source: res=%+v err=%v, want ErrHubRunInactive", resIdle, errIdle)
	}
	// Start live source and execute explicit selective task_transfer of u1 ONLY.
	if _, err := sup.Start(ctx, source, AgentOptions{Policy: "read-only", Interactive: true, MaxSteps: 3}); err != nil {
		t.Fatal(err)
	}
	p.waitRequest(t)
	hubView, err := sup.View(ctx, source)
	if err != nil || len(hubView.Agents) == 0 {
		t.Fatalf("sup.View(source): view=%+v err=%v", hubView, err)
	}
	res, err := sup.Command(ctx, HubCommand{
		SessionID:        source,
		RunID:            hubView.Agents[0].RunID,
		ExpectedRevision: hubView.Agents[0].Revision,
		Verb:             HubVerbHandoff,
		CommandID:        "cmd-explicit-u1",
		Args:             argsRaw,
	})
	if err != nil || res.Status != HubAccepted {
		t.Fatalf("HubVerbHandoff explicit task_transfer: res=%+v err=%v", res, err)
	}
	p.waitCount(t, 2)
	// Confirm u1 transferred with fresh LeaseID + advanced UpdatedAt, while u2 stays on source and u3 stays on other.
	leases, err := e.HubTaskLeases(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	byUnit := map[string]HubTaskLease{}
	for _, l := range leases {
		byUnit[l.UnitID] = l
	}
	if byUnit["u1"].Holder != target || byUnit["u1"].LeaseID == u1.LeaseID || !byUnit["u1"].UpdatedAt.After(u1.UpdatedAt) {
		t.Fatalf("u1 not atomically transferred with rotated identity: got=%+v before=%+v", byUnit["u1"], u1)
	}
	if byUnit["u2"].Holder != source || byUnit["u2"].LeaseID != u2.LeaseID || !byUnit["u2"].UpdatedAt.Equal(u2.UpdatedAt) {
		t.Fatalf("unselected u2 was unexpectedly modified: got=%+v before=%+v", byUnit["u2"], u2)
	}
	if byUnit["u3"].Holder != other || byUnit["u3"].LeaseID != u3.LeaseID || !byUnit["u3"].UpdatedAt.Equal(u3.UpdatedAt) {
		t.Fatalf("foreign u3 was unexpectedly modified: got=%+v before=%+v", byUnit["u3"], u3)
	}

	// Cancel target and reopen to check durable state.
	sup.Cancel(target)
	waitInactive(t, sup, source, target)
	sup.Close()
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(Options{Workspace: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	// After target's cancelled run released u1, u2 (source) and u3 (other) remain durably intact.
	reopenedLeases, err := reopened.HubTaskLeases(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	gotByUnit := map[string]HubTaskLease{}
	for _, l := range reopenedLeases {
		gotByUnit[l.UnitID] = l
	}
	if gotByUnit["u2"].Holder != source || gotByUnit["u2"].LeaseID != u2.LeaseID {
		t.Fatalf("reopened u2 = %+v, want %+v", gotByUnit["u2"], u2)
	}
	if gotByUnit["u3"].Holder != other || gotByUnit["u3"].LeaseID != u3.LeaseID {
		t.Fatalf("reopened u3 = %+v, want %+v", gotByUnit["u3"], u3)
	}
}

// TestHubHandoffConcurrentStartBothOrderings verifies deterministic behavior in BOTH orderings
// between a task-transfer Handoff(source -> target) and a concurrent ordinary sup.Start(target):
//   - Ordering 1: ordinary Start(target) wins admission -> Handoff fails with ErrRunHeld, zero leases move.
//   - Ordering 2: Handoff(source -> target) wins admission -> ordinary Start(target) fails with ErrRunHeld,
//     target runs with transferred lease and zero duplicate run.
func TestHubHandoffConcurrentStartBothOrderings(t *testing.T) {
	t.Run("ordinary_start_wins_before_handoff_commit", func(t *testing.T) {
		useGlobalConfig(t, withConcurrency(8, 4))
		dir := t.TempDir()
		e, err := Open(Options{Workspace: dir})
		if err != nil {
			t.Fatal(err)
		}
		sup, err := NewRunSupervisor(e)
		if err != nil {
			t.Fatal(err)
		}
		reached, release := make(chan struct{}), make(chan struct{})
		var releaseOnce sync.Once
		unblock := func() { releaseOnce.Do(func() { close(release) }) }
		t.Cleanup(func() {
			unblock()
			testHookBeforeHandoffStart = nil
			sup.Close()
			e.Close()
		})

		p := &handoffProvider{hold: true, gate: make(chan struct{})}
		source := newParentSession(t, e, p)
		target := newParentSession(t, e, p)
		ctx := context.Background()
		if err := e.ConfigureHub(ctx, source, []HubTaskSpec{{ID: "u1", Goal: "HUB:u1"}}); err != nil {
			t.Fatal(err)
		}
		if _, err := sup.Start(ctx, source, AgentOptions{Policy: "read-only", Interactive: true, MaxSteps: 3}); err != nil {
			t.Fatal(err)
		}
		p.waitRequest(t)
		origLease, err := e.ClaimHubTask(ctx, HubLeaseRequest{Root: source, Unit: "u1", Holder: source, TTL: time.Minute})
		if err != nil {
			t.Fatal(err)
		}

		// Park Handoff right before s.Start(target) so concurrent ordinary Start(target) deterministically wins first.
		testHookBeforeHandoffStart = func() { close(reached); <-release }
		handoffErr := make(chan error, 1)
		go func() {
			_, err := sup.Handoff(ctx, HubHandoff{
				Source: source, Target: target, Mode: HubHandoffModeTaskTransfer,
				Leases: []HubTaskLeaseRef{leaseRefFor(origLease)},
			})
			handoffErr <- err
		}()
		select {
		case <-reached:
		case <-time.After(10 * time.Second):
			t.Fatal("handoff did not reach pre-start hook")
		}
		// Ordinary Start wins target admission first.
		if _, err := sup.Start(ctx, target, AgentOptions{Policy: "read-only", Interactive: true, MaxSteps: 3}); err != nil {
			t.Fatalf("ordinary Start(target) failed: %v", err)
		}
		p.waitCount(t, 2)
		unblock()
		if err := <-handoffErr; !errors.Is(err, ErrRunHeld) {
			t.Fatalf("losing handoff err = %v, want ErrRunHeld", err)
		}
		// Verify zero lease movement and ordinary target run undisturbed.
		leases, err := e.HubTaskLeases(ctx, source)
		if err != nil || len(leases) != 1 || leases[0].Holder != source ||
			leases[0].LeaseID != origLease.LeaseID || !leases[0].UpdatedAt.Equal(origLease.UpdatedAt) {
			t.Fatalf("losing handoff mutated lease: %+v (err=%v), want %+v", leases, err, origLease)
		}
		if !sup.Active(target) {
			t.Fatal("ordinary target run was disturbed by losing handoff")
		}
		sup.Cancel(target)
		waitInactive(t, sup, target)
		sup.Close()
		if err := e.Close(); err != nil {
			t.Fatal(err)
		}
		reopened, err := Open(Options{Workspace: dir})
		if err != nil {
			t.Fatal(err)
		}
		defer reopened.Close()
		reopenedLeases, err := reopened.HubTaskLeases(ctx, source)
		if err != nil || len(reopenedLeases) != 1 || reopenedLeases[0].Holder != source || reopenedLeases[0].LeaseID != origLease.LeaseID {
			t.Fatalf("reopened leases = %+v (err=%v), want untouched %+v", reopenedLeases, err, origLease)
		}
	})

	t.Run("handoff_wins_before_ordinary_start", func(t *testing.T) {
		useGlobalConfig(t, withConcurrency(8, 4))
		dir := t.TempDir()
		e, err := Open(Options{Workspace: dir})
		if err != nil {
			t.Fatal(err)
		}
		sup, err := NewRunSupervisor(e)
		if err != nil {
			t.Fatal(err)
		}
		reached, release := make(chan struct{}), make(chan struct{})
		var releaseOnce sync.Once
		unblock := func() { releaseOnce.Do(func() { close(release) }) }
		t.Cleanup(func() {
			unblock()
			testHookBeforeBeginRun = nil
			sup.Close()
			e.Close()
		})

		p := &handoffProvider{hold: true, gate: make(chan struct{})}
		source := newParentSession(t, e, p)
		target := newParentSession(t, e, p)
		ctx := context.Background()
		if err := e.ConfigureHub(ctx, source, []HubTaskSpec{{ID: "u1", Goal: "HUB:u1"}}); err != nil {
			t.Fatal(err)
		}
		if _, err := sup.Start(ctx, source, AgentOptions{Policy: "read-only", Interactive: true, MaxSteps: 3}); err != nil {
			t.Fatal(err)
		}
		p.waitRequest(t)
		origLease, err := e.ClaimHubTask(ctx, HubLeaseRequest{Root: source, Unit: "u1", Holder: source, TTL: time.Minute})
		if err != nil {
			t.Fatal(err)
		}

		// Park Handoff's target Start inside prepareRun (holding target's run lock, right before BeginRun).
		// Concurrent ordinary Start(target) must fail with ErrRunHeld, and Handoff commits atomically.
		var hookOnce sync.Once
		testHookBeforeBeginRun = func() {
			hookOnce.Do(func() {
				close(reached)
				<-release
			})
		}
		handoffErr := make(chan error, 1)
		go func() {
			_, err := sup.Handoff(ctx, HubHandoff{
				Source: source, Target: target, Mode: HubHandoffModeTaskTransfer,
				Leases: []HubTaskLeaseRef{leaseRefFor(origLease)},
			})
			handoffErr <- err
		}()
		select {
		case <-reached:
		case <-time.After(10 * time.Second):
			t.Fatal("handoff Start did not reach BeginRun hook")
		}
		// While Handoff is parked BEFORE BeginRun, lease has NOT moved yet.
		midLeases, err := e.HubTaskLeases(ctx, source)
		if err != nil || len(midLeases) != 1 || midLeases[0].Holder != source || midLeases[0].LeaseID != origLease.LeaseID {
			t.Fatalf("lease moved before BeginRun commit: %+v (err=%v)", midLeases, err)
		}
		// Concurrent ordinary Start(target) loses immediately with ErrRunHeld.
		if _, err := sup.Start(ctx, target, AgentOptions{Policy: "read-only", Interactive: true, MaxSteps: 3}); !errors.Is(err, ErrRunHeld) {
			t.Fatalf("concurrent ordinary Start(target) err = %v, want ErrRunHeld", err)
		}
		unblock()
		if err := <-handoffErr; err != nil {
			t.Fatalf("winning handoff failed: %v", err)
		}
		p.waitCount(t, 2)
		leases, err := e.HubTaskLeases(ctx, source)
		if err != nil || len(leases) != 1 || leases[0].Holder != target || leases[0].LeaseID == origLease.LeaseID {
			t.Fatalf("leases after winning handoff = %+v (err=%v), want holder=%s with fresh leaseId", leases, err, target)
		}
		targetRow, err := e.store.Get(ctx, target)
		if err != nil || targetRow.Status != "running" || targetRow.RunEpoch != 1 {
			t.Fatalf("target row after winning handoff = %+v (err=%v)", targetRow, err)
		}
		sup.Cancel(target)
		waitInactive(t, sup, target)
		sup.Close()
		if err := e.Close(); err != nil {
			t.Fatal(err)
		}
		reopened, err := Open(Options{Workspace: dir})
		if err != nil {
			t.Fatal(err)
		}
		defer reopened.Close()
		reopenedTarget, err := reopened.store.Get(ctx, target)
		if err != nil || reopenedTarget.RunEpoch != 1 {
			t.Fatalf("reopened target = %+v (err=%v), want RunEpoch=1", reopenedTarget, err)
		}
	})
}

// TestHubHandoffPreCommitCancellationAndFenceMoveZeroLeases proves that cancellation, target
// revocation/fencing, or lease mutation right before BeginRun commits leaves ZERO leases moved,
// ZERO target admission, and pre-existing target leases untouched (verified after reopen).
func TestHubHandoffPreCommitCancellationAndFenceMoveZeroLeases(t *testing.T) {
	for _, tc := range []struct {
		name      string
		setupHook func(ctx context.Context, e *Engine, source, target string, cancel context.CancelFunc)
		wantErr   error
	}{
		{
			name: "cancel_before_begin_run",
			setupHook: func(_ context.Context, _ *Engine, _, _ string, cancel context.CancelFunc) {
				cancel()
			},
			wantErr: context.Canceled,
		},
		{
			name: "fence_target_before_begin_run",
			setupHook: func(ctx context.Context, e *Engine, _, target string, _ context.CancelFunc) {
				if _, err := e.store.RevokeSession(ctx, target, "revoked_before_begin_run"); err != nil {
					t.Errorf("RevokeSession failed: %v", err)
				}
			},
			wantErr: session.ErrFenced,
		},
		{
			name: "lease_renewed_before_begin_run",
			setupHook: func(ctx context.Context, e *Engine, source, _ string, _ context.CancelFunc) {
				_, _ = e.RenewHubTaskLeases(ctx, source)
			},
			wantErr: ErrHubLeaseNotHeld,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useGlobalConfig(t, withConcurrency(8, 4))
			dir := t.TempDir()
			e, err := Open(Options{Workspace: dir})
			if err != nil {
				t.Fatal(err)
			}
			sup, err := NewRunSupervisor(e)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				testHookBeforeBeginRun = nil
				sup.Close()
				e.Close()
			})

			p := &handoffProvider{hold: true, gate: make(chan struct{})}
			source := newParentSession(t, e, p)
			otherRoot := newParentSession(t, e, p)
			target := newParentSession(t, e, p)
			ctx := context.Background()
			if err := e.ConfigureHub(ctx, source, []HubTaskSpec{{ID: "u1", Goal: "HUB:u1"}}); err != nil {
				t.Fatal(err)
			}
			if err := e.ConfigureHub(ctx, otherRoot, []HubTaskSpec{{ID: "u2", Goal: "HUB:u2"}}); err != nil {
				t.Fatal(err)
			}
			if _, err := sup.Start(ctx, source, AgentOptions{Policy: "read-only", Interactive: true, MaxSteps: 3}); err != nil {
				t.Fatal(err)
			}
			p.waitRequest(t)
			u1, err := e.ClaimHubTask(ctx, HubLeaseRequest{Root: source, Unit: "u1", Holder: source, TTL: time.Minute})
			if err != nil {
				t.Fatal(err)
			}
			u2, err := e.ClaimHubTask(ctx, HubLeaseRequest{Root: otherRoot, Unit: "u2", Holder: target, TTL: time.Minute})
			if err != nil {
				t.Fatal(err)
			}

			handoffCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			testHookBeforeBeginRun = func() {
				tc.setupHook(ctx, e, source, target, cancel)
			}
			_, err = sup.Handoff(handoffCtx, HubHandoff{
				Source: source, Target: target, Mode: HubHandoffModeTaskTransfer,
				Leases: []HubTaskLeaseRef{{
					RootID: source, UnitID: "u1", Holder: source,
					LeaseID: u1.LeaseID, ExpiresAt: u1.ExpiresAt, UpdatedAt: u1.UpdatedAt,
				}},
			})
			testHookBeforeBeginRun = nil
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("%s: Handoff err = %v, want %v", tc.name, err, tc.wantErr)
			}

			sup.Close()
			if err := e.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := Open(Options{Workspace: dir})
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			targetRow, err := reopened.store.Get(ctx, target)
			if err != nil {
				t.Fatal(err)
			}
			if targetRow.Status == "running" || targetRow.RunEpoch != 0 {
				t.Fatalf("%s: target admitted on failed BeginRun: status=%q epoch=%d", tc.name, targetRow.Status, targetRow.RunEpoch)
			}
			srcLeases, err := reopened.HubTaskLeases(ctx, source)
			if err != nil || len(srcLeases) != 1 || srcLeases[0].Holder != source || srcLeases[0].LeaseID != u1.LeaseID {
				t.Fatalf("%s: reopened u1 = %+v (err=%v), want holder=%s leaseId=%s", tc.name, srcLeases, err, source, u1.LeaseID)
			}
			otherLeases, err := reopened.HubTaskLeases(ctx, otherRoot)
			if err != nil || len(otherLeases) != 1 || otherLeases[0].Holder != target || otherLeases[0].LeaseID != u2.LeaseID {
				t.Fatalf("%s: reopened u2 = %+v (err=%v), want untouched %+v", tc.name, otherLeases, err, u2)
			}
			page, err := reopened.QueryRuntimeEvents(ctx, RuntimeEventQuery{SessionID: source, Limit: 200})
			if err != nil {
				t.Fatal(err)
			}
			for _, ev := range page.Events {
				if ev.Type == "task.lease.transferred" || ev.Type == "agent.handoff" {
					t.Fatalf("%s: failed handoff published %s", tc.name, ev.Type)
				}
			}
		})
	}
}

// TestHubHandoffRetryDoesNotReplayOneShotLeaseTransfer proves that rememberRun and hubRetry strip
// the private one-shot handoffLeases field so retrying the handed-off target never replays a stale
// lease transfer or steals/disturbs another worker's later claim.
func TestHubHandoffRetryDoesNotReplayOneShotLeaseTransfer(t *testing.T) {
	useGlobalConfig(t, withConcurrency(8, 4))
	e := openTestEngine(t)
	sup, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	defer sup.Close()

	p := &handoffProvider{hold: true, gate: make(chan struct{})}
	source := newParentSession(t, e, p)
	target := newParentSession(t, e, p)
	other := newParentSession(t, e, p)
	ctx := context.Background()

	if err := e.ConfigureHub(ctx, source, []HubTaskSpec{{ID: "u1", Goal: "HUB:u1"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := sup.Start(ctx, source, AgentOptions{Policy: "read-only", Interactive: true, MaxSteps: 3}); err != nil {
		t.Fatal(err)
	}
	p.waitRequest(t)
	u1, err := e.ClaimHubTask(ctx, HubLeaseRequest{Root: source, Unit: "u1", Holder: source, TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sup.Handoff(ctx, HubHandoff{
		Source: source, Target: target, Mode: HubHandoffModeTaskTransfer,
		Note:   "one-shot transfer only",
		Leases: []HubTaskLeaseRef{leaseRefFor(u1)},
	}); err != nil {
		t.Fatalf("handoff failed: %v", err)
	}
	p.waitCount(t, 2)
	// Confirm rememberRun stripped handoffLeases from stored retry options.
	sup.mu.RLock()
	rec, ok := sup.lastRuns[target]
	sup.mu.RUnlock()
	if !ok {
		t.Fatal("target run was not recorded in lastRuns")
	}
	if rec.opts.handoffLeases != nil {
		t.Fatal("rememberRun retained one-shot handoffLeases in lastRuns")
	}

	// Stop target (which releases u1), let another worker claim u1, then retry target.
	sup.Cancel(target)
	waitInactive(t, sup, target)
	otherLease, err := e.ClaimHubTask(ctx, HubLeaseRequest{Root: source, Unit: "u1", Holder: other, TTL: time.Minute})
	if err != nil {
		t.Fatalf("other worker could not claim released u1: %v", err)
	}
	res, err := sup.Command(ctx, HubCommand{SessionID: target, Verb: HubVerbRetry, CommandID: "retry-after-handoff"})
	if err != nil || res.Status != HubAccepted {
		t.Fatalf("retry of handed-off target failed (stale handoffLeases replayed?): res=%+v err=%v", res, err)
	}
	p.waitCount(t, 3)
	// Verify other worker's live lease u1 is completely untouched!
	leases, err := e.HubTaskLeases(ctx, source)
	if err != nil || len(leases) != 1 || leases[0].Holder != other || leases[0].LeaseID != otherLease.LeaseID {
		t.Fatalf("retry disturbed other worker's live lease: %+v (err=%v), want %+v", leases, err, otherLease)
	}
	sup.Cancel(target)
	waitInactive(t, sup, target)

	// Observable-only boundary check: handoff note & events carry only observable host/metadata text.
	state, err := e.loadTaskState(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	rawState, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawState), "one-shot transfer only") {
		t.Fatalf("expected observable host note in task state, got %s", string(rawState))
	}
}

// TestSolD301StrictDualSemanticsAndIdleRejection permanently guards SOL-D3-01:
//   - Explicit task_transfer from an idle source fails closed with ErrHubRunInactive.
//   - Zero-value Mode with explicit Leases fails closed with ErrHubHandoffInvalid.
//   - Zero-value Mode cross-session handoff while source holds live leases fails closed with
//     ErrHubHandoffInvalid (no compatAutoTransfer).
//   - Live explicit task_transfer and idle explicit conversation handoff both succeed.
func TestSolD301StrictDualSemanticsAndIdleRejection(t *testing.T) {
	setup := func(t *testing.T, live bool) (*Engine, *RunSupervisor, *handoffProvider, string, string, HubTaskLease) {
		t.Helper()
		useGlobalConfig(t, withConcurrency(8, 4))
		e := openTestEngine(t)
		sup, err := NewRunSupervisor(e)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { sup.Close() })
		p := &handoffProvider{hold: true, gate: make(chan struct{})}
		src := newParentSession(t, e, p)
		dst := newParentSession(t, e, p)
		ctx := context.Background()
		if err := e.ConfigureHub(ctx, src, []HubTaskSpec{{ID: "u1", Goal: "HUB:unit"}}); err != nil {
			t.Fatal(err)
		}
		if live {
			if _, err := sup.Start(ctx, src, AgentOptions{Policy: "read-only", Interactive: true, MaxSteps: 3}); err != nil {
				t.Fatal(err)
			}
			p.waitRequest(t)
		}
		lease, err := e.ClaimHubTask(ctx, HubLeaseRequest{Root: src, Unit: "u1", Holder: src, TTL: time.Minute})
		if err != nil {
			t.Fatal(err)
		}
		return e, sup, p, src, dst, lease
	}

	t.Run("idle_task_transfer_rejected", func(t *testing.T) {
		ctx := context.Background()
		e, sup, _, src, dst, lease := setup(t, false)
		if _, err := sup.Handoff(ctx, HubHandoff{
			Source: src, Target: dst, Mode: HubHandoffModeTaskTransfer,
			Leases: []HubTaskLeaseRef{leaseRefFor(lease)},
		}); !errors.Is(err, ErrHubRunInactive) {
			t.Fatalf("idle task_transfer err = %v, want ErrHubRunInactive", err)
		}
		got, err := e.HubTaskLeases(ctx, src)
		if err != nil || len(got) != 1 || got[0].Holder != src || got[0].LeaseID != lease.LeaseID {
			t.Fatalf("lease mutated after rejected idle task_transfer: %+v (err=%v)", got, err)
		}
	})

	t.Run("zero_mode_with_leases_rejected", func(t *testing.T) {
		ctx := context.Background()
		e, sup, _, src, dst, lease := setup(t, true)
		if _, err := sup.Handoff(ctx, HubHandoff{
			Source: src, Target: dst, Mode: "",
			Leases: []HubTaskLeaseRef{leaseRefFor(lease)},
		}); !errors.Is(err, ErrHubHandoffInvalid) {
			t.Fatalf("zero-mode with leases err = %v, want ErrHubHandoffInvalid", err)
		}
		if !sup.Active(src) {
			t.Fatal("live source stopped on rejected zero-mode with leases")
		}
		got, err := e.HubTaskLeases(ctx, src)
		if err != nil || len(got) != 1 || got[0].Holder != src || got[0].LeaseID != lease.LeaseID {
			t.Fatalf("lease mutated after rejected zero-mode with leases: %+v (err=%v)", got, err)
		}
	})

	t.Run("zero_mode_cross_session_with_live_leases_rejected", func(t *testing.T) {
		ctx := context.Background()
		e, sup, _, src, dst, lease := setup(t, true)
		if _, err := sup.Handoff(ctx, HubHandoff{
			Source: src, Target: dst, Mode: "",
		}); !errors.Is(err, ErrHubHandoffInvalid) {
			t.Fatalf("zero-mode cross-session with live leases err = %v, want ErrHubHandoffInvalid", err)
		}
		if !sup.Active(src) {
			t.Fatal("live source stopped on rejected zero-mode cross-session handoff")
		}
		got, err := e.HubTaskLeases(ctx, src)
		if err != nil || len(got) != 1 || got[0].Holder != src || got[0].LeaseID != lease.LeaseID {
			t.Fatalf("lease mutated after rejected zero-mode cross-session handoff: %+v (err=%v)", got, err)
		}
	})

	t.Run("live_task_transfer_and_idle_conversation_controls", func(t *testing.T) {
		ctx := context.Background()
		e, sup, p, src, dst, lease := setup(t, true)
		if got, err := sup.Handoff(ctx, HubHandoff{
			Source: src, Target: dst, Mode: HubHandoffModeTaskTransfer,
			Leases: []HubTaskLeaseRef{leaseRefFor(lease)},
		}); err != nil || got != dst {
			t.Fatalf("live task_transfer = (%q, %v), want (%q, nil)", got, err, dst)
		}
		p.waitCount(t, 2)
		leases, err := e.HubTaskLeases(ctx, src)
		if err != nil || len(leases) != 1 || leases[0].Holder != dst || leases[0].LeaseID == lease.LeaseID {
			t.Fatalf("leases after live task_transfer = %+v (err=%v)", leases, err)
		}
		sup.Cancel(dst)
		waitInactive(t, sup, src, dst)
		third := newParentSession(t, e, p)
		if got, err := sup.Handoff(ctx, HubHandoff{
			Source: dst, Target: third, Mode: HubHandoffModeConversation,
		}); err != nil || got != third {
			t.Fatalf("idle conversation handoff = (%q, %v), want (%q, nil)", got, err, third)
		}
		sup.Cancel(third)
		waitInactive(t, sup, src, dst, third)
	})
}

type failingModelProvider struct {
	err error
}

func (*failingModelProvider) Model() string { return "failing-model-fixture" }

func (p *failingModelProvider) Complete(_ context.Context, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	return protocol.ProviderResponse{}, p.err
}

// TestAfterModelCallLeaseRenewalPreservesLiveFailureAndSkipsCancelled proves:
//  1. A failed model call under a live run context (ctx.Err() == nil) preserves existing step-boundary
//     lease renewal behavior.
//  2. A cancelled run context (e.g., stopForHandoff cancelling a live source) does NOT renew or mutate
//     the source's exact lease tuple, so BeginRun exact-tuple CAS succeeds cleanly.
func TestAfterModelCallLeaseRenewalPreservesLiveFailureAndSkipsCancelled(t *testing.T) {
	t.Run("failed_model_call_with_live_context_preserves_renewal", func(t *testing.T) {
		useGlobalConfig(t, withConcurrency(8, 4))
		e := openTestEngine(t)
		sup, err := NewRunSupervisor(e)
		if err != nil {
			t.Fatal(err)
		}
		defer sup.Close()

		p := &failingModelProvider{err: &protocol.ProviderError{Class: protocol.ClassBadRequest, Status: 400, Err: errors.New("bad request")}}
		id := newParentSession(t, e, p)
		ctx := context.Background()
		if err := e.ConfigureHub(ctx, id, []HubTaskSpec{{ID: "u1", Goal: "HUB:fail-live"}}); err != nil {
			t.Fatal(err)
		}
		orig, err := e.ClaimHubTask(ctx, HubLeaseRequest{Root: id, Unit: "u1", Holder: id, TTL: 300 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		liveEvents, unsubscribe, err := e.SubscribeRuntimeEventsFiltered(ctx, id, "task.lease.renewed", 16)
		if err != nil {
			t.Fatal(err)
		}
		defer unsubscribe()
		time.Sleep(25 * time.Millisecond)
		if _, err := sup.Start(ctx, id, AgentOptions{Policy: "read-only", Interactive: true, MaxSteps: 1}); err != nil {
			t.Fatal(err)
		}
		waitInactive(t, sup, id)

		var liveExpiry time.Time
		var rawLive []byte
		select {
		case ev := <-liveEvents:
			rawLive = ev.Data
			var payload struct {
				ExpiresAt time.Time `json:"expiresAt"`
			}
			if err := json.Unmarshal(ev.Data, &payload); err == nil {
				liveExpiry = payload.ExpiresAt
			}
		case <-time.After(2 * time.Second):
			t.Fatal("failed model call with live context did not publish live task.lease.renewed")
		}
		if !liveExpiry.After(orig.ExpiresAt) {
			t.Fatalf("renewed expiry %v did not advance past original %v (raw=%s)", liveExpiry, orig.ExpiresAt, string(rawLive))
		}

		page, err := e.QueryRuntimeEvents(ctx, RuntimeEventQuery{SessionID: id, Limit: 200})
		if err != nil {
			t.Fatal(err)
		}
		renewed := 0
		for _, ev := range page.Events {
			if ev.Type == "task.lease.renewed" {
				renewed++
			}
		}
		if renewed == 0 {
			t.Fatal("failed model call with live context did not record durable task.lease.renewed")
		}
	})

	t.Run("cancelled_context_skips_renewal_and_preserves_exact_cas_tuple", func(t *testing.T) {
		useGlobalConfig(t, withConcurrency(8, 4))
		e := openTestEngine(t)
		sup, err := NewRunSupervisor(e)
		if err != nil {
			t.Fatal(err)
		}
		defer sup.Close()

		p := &handoffProvider{hold: true, gate: make(chan struct{})}
		src := newParentSession(t, e, p)
		dst := newParentSession(t, e, p)
		ctx := context.Background()
		if err := e.ConfigureHub(ctx, src, []HubTaskSpec{{ID: "u1", Goal: "HUB:cancel-no-renew"}}); err != nil {
			t.Fatal(err)
		}
		if _, err := sup.Start(ctx, src, AgentOptions{Policy: "read-only", Interactive: true, MaxSteps: 3}); err != nil {
			t.Fatal(err)
		}
		p.waitRequest(t)
		orig, err := e.ClaimHubTask(ctx, HubLeaseRequest{Root: src, Unit: "u1", Holder: src, TTL: time.Minute})
		if err != nil {
			t.Fatal(err)
		}

		var preBeginLease HubTaskLease
		testHookBeforeBeginRun = func() {
			ls, err := e.HubTaskLeases(ctx, src)
			if err == nil && len(ls) == 1 {
				preBeginLease = ls[0]
			}
		}
		defer func() { testHookBeforeBeginRun = nil }()

		if got, err := sup.Handoff(ctx, HubHandoff{
			Source: src, Target: dst, Mode: HubHandoffModeTaskTransfer,
			Leases: []HubTaskLeaseRef{leaseRefFor(orig)},
			Note:   "exact tuple must survive stopForHandoff cancellation",
		}); err != nil || got != dst {
			t.Fatalf("live explicit task_transfer = (%q, %v), want (%q, nil)", got, err, dst)
		}
		p.waitCount(t, 2)
		if preBeginLease.LeaseID != orig.LeaseID || !preBeginLease.UpdatedAt.Equal(orig.UpdatedAt) || !preBeginLease.ExpiresAt.Equal(orig.ExpiresAt) {
			t.Fatalf("cancelled source mutated lease before BeginRun: got=%+v, want exact %+v", preBeginLease, orig)
		}
		page, err := e.QueryRuntimeEvents(ctx, RuntimeEventQuery{SessionID: src, Limit: 200})
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range page.Events {
			if ev.Type == "task.lease.renewed" {
				t.Fatalf("cancelled source emitted unexpected task.lease.renewed: %+v", ev)
			}
		}
		leases, err := e.HubTaskLeases(ctx, src)
		if err != nil || len(leases) != 1 || leases[0].Holder != dst || leases[0].LeaseID == orig.LeaseID {
			t.Fatalf("post-handoff leases = %+v (err=%v), want transferred to %s", leases, err, dst)
		}
		sup.Cancel(dst)
		waitInactive(t, sup, src, dst)
	})
}

package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/agent"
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

type d3SwitchProvider struct {
	calls   atomic.Int32
	entered chan struct{}
	gate    chan struct{}
}

func (*d3SwitchProvider) Model() string { return "d3-switch-provider" }
func (p *d3SwitchProvider) Complete(ctx context.Context, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	if p.calls.Add(1) == 1 {
		return protocol.ProviderResponse{
			Message:      protocol.Message{Role: "assistant", Content: "bootstrap ok"},
			FinishReason: "stop",
		}, nil
	}
	select {
	case p.entered <- struct{}{}:
	default:
	}
	select {
	case <-p.gate:
		return protocol.ProviderResponse{
			Message:      protocol.Message{Role: "assistant", Content: "done"},
			FinishReason: "stop",
		}, nil
	case <-ctx.Done():
		return protocol.ProviderResponse{}, ctx.Err()
	}
}

func captureAfterModelBoundary(t *testing.T, e *Engine, sessionID string) func(context.Context, agent.DebugBoundary) error {
	t.Helper()
	ctx := context.Background()
	lock, err := e.acquireRun(ctx, sessionID)
	if err != nil {
		t.Fatalf("acquireRun: %v", err)
	}
	bootCtx, bootDone := e.trackRun(ctx, sessionID)
	prepOpts, err := e.admitCognitionRun(bootCtx, sessionID, AgentOptions{Policy: "read-only", Interactive: true, MaxSteps: 1})
	if err != nil {
		bootDone()
		_ = lock.Release()
		t.Fatalf("admitCognitionRun: %v", err)
	}
	prepared, err := e.prepareRun(bootCtx, sessionID, prepOpts)
	if err != nil {
		bootDone()
		_ = lock.Release()
		t.Fatalf("prepareRun: %v", err)
	}
	fn := prepared.loop.DebugBoundary
	if fn == nil {
		bootDone()
		_ = lock.Release()
		t.Fatal("prepareRun produced nil DebugBoundary")
	}
	if _, err := prepared.execute(bootCtx); err != nil {
		bootDone()
		_ = lock.Release()
		t.Fatalf("bootstrap execute: %v", err)
	}
	bootDone()
	_ = lock.Release()
	return fn
}

// TestD3CoupledRenewalHandoffSerializationBarriers covers all 6 deterministic barrier scenarios for
// D3-SCRATCH-COUPLED-01:
//  1. Renewal before cancel
//  2. Cancel before renewal
//  3. Renewal passed pre-check (ctx.Err()==nil) but not committed yet (pre-lock + in-SQLite cancel)
//  4. Concurrent Handoff & Renewal
//  5. Concurrent target Start
//  6. Store Close/Reopen durable state
func TestD3CoupledRenewalHandoffSerializationBarriers(t *testing.T) {
	t.Run("1_renewal_before_cancel", func(t *testing.T) {
		useGlobalConfig(t, withConcurrency(8, 4))
		e := openTestEngine(t)
		sup, err := NewRunSupervisor(e)
		if err != nil {
			t.Fatal(err)
		}
		defer sup.Close()

		pSrc := &d3SwitchProvider{entered: make(chan struct{}, 1), gate: make(chan struct{})}
		pDst := &handoffProvider{hold: true, gate: make(chan struct{})}
		src := newParentSession(t, e, pSrc)
		dst := newParentSession(t, e, pDst)
		ctx := context.Background()

		afterModel := captureAfterModelBoundary(t, e, src)
		if err := e.ConfigureHub(ctx, src, []HubTaskSpec{{ID: "u1", Goal: "HUB:d3-s1"}}); err != nil {
			t.Fatal(err)
		}
		if _, err := sup.Start(ctx, src, AgentOptions{Policy: "read-only", Interactive: true, MaxSteps: 2}); err != nil {
			t.Fatal(err)
		}
		<-pSrc.entered
		orig, err := e.ClaimHubTask(ctx, HubLeaseRequest{Root: src, Unit: "u1", Holder: src, TTL: 2 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(15 * time.Millisecond)

		// Renewal commits T0 -> T1 before Handoff starts (ignore closed bootstrap debugControl error).
		_ = afterModel(ctx, agent.DebugBoundary{Event: "AfterModelCall", Step: 1})
		leases, err := e.HubTaskLeases(ctx, src)
		if err != nil || len(leases) != 1 || leases[0].UpdatedAt.Equal(orig.UpdatedAt) {
			t.Fatalf("expected renewed lease T1, got %+v (err=%v)", leases, err)
		}

		// Handoff with stale T0 must fail closed BEFORE marking run.handoff or cancelling live src.
		if _, err := sup.Handoff(ctx, HubHandoff{
			Source: src, Target: dst, Mode: HubHandoffModeTaskTransfer,
			Leases: []HubTaskLeaseRef{leaseRefFor(orig)},
		}); !errors.Is(err, ErrHubLeaseNotHeld) {
			t.Fatalf("stale T0 handoff err = %v, want ErrHubLeaseNotHeld", err)
		}
		if !sup.Active(src) {
			t.Fatal("stale T0 handoff must not cancel live source")
		}
		// Normal source completion releases T1 cleanly (zero orphaned leases).
		close(pSrc.gate)
		waitInactive(t, sup, src)
		afterExit, err := e.HubTaskLeases(ctx, src)
		if err != nil || len(afterExit) != 0 {
			t.Fatalf("expected 0 leases after normal source exit, got %+v (err=%v)", afterExit, err)
		}
	})

	t.Run("2_cancel_before_renewal", func(t *testing.T) {
		useGlobalConfig(t, withConcurrency(8, 4))
		e := openTestEngine(t)
		sup, err := NewRunSupervisor(e)
		if err != nil {
			t.Fatal(err)
		}
		defer sup.Close()

		pSrc := &d3SwitchProvider{entered: make(chan struct{}, 1), gate: make(chan struct{})}
		pDst := &handoffProvider{hold: true, gate: make(chan struct{})}
		src := newParentSession(t, e, pSrc)
		dst := newParentSession(t, e, pDst)
		ctx := context.Background()

		afterModel := captureAfterModelBoundary(t, e, src)
		if err := e.ConfigureHub(ctx, src, []HubTaskSpec{{ID: "u1", Goal: "HUB:d3-s2"}}); err != nil {
			t.Fatal(err)
		}
		if _, err := sup.Start(ctx, src, AgentOptions{Policy: "read-only", Interactive: true, MaxSteps: 2}); err != nil {
			t.Fatal(err)
		}
		<-pSrc.entered
		orig, err := e.ClaimHubTask(ctx, HubLeaseRequest{Root: src, Unit: "u1", Holder: src, TTL: 2 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(15 * time.Millisecond)

		// Pause renewal right after ctx.Err()==nil and before acquiring leaseRenewalLock.
		atPreLock := make(chan struct{})
		releasePreLock := make(chan struct{})
		testHookBeforeRenewLock = func(sid string) {
			if sid == src {
				close(atPreLock)
				<-releasePreLock
			}
		}
		defer func() { testHookBeforeRenewLock = nil }()

		runCtx, cancelRun := context.WithCancel(ctx)
		defer cancelRun()
		renewDone := make(chan error, 1)
		go func() {
			renewDone <- afterModel(runCtx, agent.DebugBoundary{Event: "AfterModelCall", Step: 1})
		}()
		<-atPreLock

		// Handoff acquires leaseRenewalLock first, validates untouched T0, marks run.handoff,
		// cancels src, and transfers exact T0 to dst.
		got, err := sup.Handoff(ctx, HubHandoff{
			Source: src, Target: dst, Mode: HubHandoffModeTaskTransfer,
			Leases: []HubTaskLeaseRef{leaseRefFor(orig)},
		})
		if err != nil || got != dst {
			close(releasePreLock)
			t.Fatalf("handoff = (%q, %v), want (%q, nil)", got, err, dst)
		}
		pDst.waitRequest(t)

		// Cancel runCtx and release the paused renewal; it must not touch dst's transferred lease.
		cancelRun()
		close(releasePreLock)
		<-renewDone

		leases, err := e.HubTaskLeases(ctx, src)
		if err != nil || len(leases) != 1 || leases[0].Holder != dst || leases[0].LeaseID == orig.LeaseID {
			t.Fatalf("post-handoff leases = %+v (err=%v), want transferred to %s", leases, err, dst)
		}
		sup.Cancel(dst)
		waitInactive(t, sup, src, dst)
	})

	t.Run("3_renewal_passed_precheck_not_committed_yet", func(t *testing.T) {
		useGlobalConfig(t, withConcurrency(8, 4))
		e := openTestEngine(t)
		sup, err := NewRunSupervisor(e)
		if err != nil {
			t.Fatal(err)
		}
		defer sup.Close()

		pSrc := &d3SwitchProvider{entered: make(chan struct{}, 1), gate: make(chan struct{})}
		pDst := &handoffProvider{hold: true, gate: make(chan struct{})}
		src := newParentSession(t, e, pSrc)
		dst := newParentSession(t, e, pDst)
		ctx := context.Background()

		afterModel := captureAfterModelBoundary(t, e, src)
		if err := e.ConfigureHub(ctx, src, []HubTaskSpec{{ID: "u1", Goal: "HUB:d3-s3"}}); err != nil {
			t.Fatal(err)
		}
		if _, err := sup.Start(ctx, src, AgentOptions{Policy: "read-only", Interactive: true, MaxSteps: 2}); err != nil {
			t.Fatal(err)
		}
		<-pSrc.entered
		orig, err := e.ClaimHubTask(ctx, HubLeaseRequest{Root: src, Unit: "u1", Holder: src, TTL: 2 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(15 * time.Millisecond)

		// Block SQLite BEGIN IMMEDIATE so renewal is past ctx.Err()==nil and past leaseRenewalLock
		// liveness check, waiting to commit inside RenewHubTaskLeases.
		dsn := "file:" + filepath.ToSlash(e.store.Path()) + "?_journal_mode=WAL&_foreign_keys=on&_busy_timeout=5000&_synchronous=NORMAL"
		blockerDB, err := sql.Open("sqlite3", dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer blockerDB.Close()
		blockerConn, err := blockerDB.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer blockerConn.Close()
		if _, err := blockerConn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
			t.Fatal(err)
		}
		inLock := make(chan struct{})
		testHookInRenewLock = func(sid string) {
			if sid == src {
				close(inLock)
			}
		}
		defer func() { testHookInRenewLock = nil }()

		runCtx, cancelRun := context.WithCancel(ctx)
		defer cancelRun()
		renewDone := make(chan error, 1)
		go func() {
			renewDone <- afterModel(runCtx, agent.DebugBoundary{Event: "AfterModelCall", Step: 1})
		}()
		<-inLock
		// Allow RenewHubTaskLeases to enter SQLite BEGIN IMMEDIATE wait.
		time.Sleep(30 * time.Millisecond)

		// Cancel runCtx BEFORE releasing BEGIN IMMEDIATE: once SQLite unblocks, renewCtx
		// (derived from runCtx) must abort with context.Canceled without mutating T0.
		cancelRun()
		time.Sleep(40 * time.Millisecond)
		_, _ = blockerConn.ExecContext(context.Background(), "ROLLBACK")
		select {
		case <-renewDone:
		case <-time.After(3 * time.Second):
			t.Fatal("in-flight renewal did not return after runCtx cancel and write-lock release")
		}

		leases, err := e.HubTaskLeases(ctx, src)
		if err != nil || len(leases) != 1 || !leases[0].UpdatedAt.Equal(orig.UpdatedAt) || !leases[0].ExpiresAt.Equal(orig.ExpiresAt) {
			t.Fatalf("cancelled renewal mutated lease: got %+v, want exact %+v (err=%v)", leases, orig, err)
		}

		// Exact-tuple task_transfer handoff still succeeds cleanly.
		got, err := sup.Handoff(ctx, HubHandoff{
			Source: src, Target: dst, Mode: HubHandoffModeTaskTransfer,
			Leases: []HubTaskLeaseRef{leaseRefFor(orig)},
		})
		if err != nil || got != dst {
			t.Fatalf("handoff = (%q, %v), want (%q, nil)", got, err, dst)
		}
		pDst.waitRequest(t)
		sup.Cancel(dst)
		waitInactive(t, sup, src, dst)
	})

	t.Run("4_concurrent_handoff_and_renewal", func(t *testing.T) {
		useGlobalConfig(t, withConcurrency(8, 4))
		e := openTestEngine(t)
		sup, err := NewRunSupervisor(e)
		if err != nil {
			t.Fatal(err)
		}
		defer sup.Close()

		pSrc := &d3SwitchProvider{entered: make(chan struct{}, 1), gate: make(chan struct{})}
		pDst := &handoffProvider{hold: true, gate: make(chan struct{})}
		src := newParentSession(t, e, pSrc)
		dst := newParentSession(t, e, pDst)
		ctx := context.Background()

		afterModel := captureAfterModelBoundary(t, e, src)
		if err := e.ConfigureHub(ctx, src, []HubTaskSpec{{ID: "u1", Goal: "HUB:d3-s4"}}); err != nil {
			t.Fatal(err)
		}
		if _, err := sup.Start(ctx, src, AgentOptions{Policy: "read-only", Interactive: true, MaxSteps: 2}); err != nil {
			t.Fatal(err)
		}
		<-pSrc.entered
		orig, err := e.ClaimHubTask(ctx, HubLeaseRequest{Root: src, Unit: "u1", Holder: src, TTL: 2 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(15 * time.Millisecond)

		// Hold leaseRenewalLock inside renewal while Handoff concurrently attempts to validate+stop src.
		inLock := make(chan struct{})
		releaseLock := make(chan struct{})
		testHookInRenewLock = func(sid string) {
			if sid == src {
				close(inLock)
				<-releaseLock
			}
		}
		defer func() { testHookInRenewLock = nil }()

		renewDone := make(chan error, 1)
		go func() {
			renewDone <- afterModel(ctx, agent.DebugBoundary{Event: "AfterModelCall", Step: 1})
		}()
		<-inLock

		handoffErr := make(chan error, 1)
		go func() {
			_, err := sup.Handoff(ctx, HubHandoff{
				Source: src, Target: dst, Mode: HubHandoffModeTaskTransfer,
				Leases: []HubTaskLeaseRef{leaseRefFor(orig)},
			})
			handoffErr <- err
		}()

		// Give Handoff time to reach acquireLeaseRenewalLock; it must stay blocked until renewal finishes.
		select {
		case err := <-handoffErr:
			close(releaseLock)
			t.Fatalf("handoff returned while renewal held leaseRenewalLock: %v", err)
		case <-time.After(40 * time.Millisecond):
		}

		// Release renewal: it commits T0 -> T1, releases lock, then Handoff validates under lock and
		// rejects stale T0 WITHOUT cancelling live src!
		close(releaseLock)
		<-renewDone
		if err := <-handoffErr; !errors.Is(err, ErrHubLeaseNotHeld) {
			t.Fatalf("concurrent handoff with stale T0 err = %v, want ErrHubLeaseNotHeld", err)
		}
		if !sup.Active(src) {
			t.Fatal("concurrent rejected handoff must not stop live source")
		}
		renewed, err := e.HubTaskLeases(ctx, src)
		if err != nil || len(renewed) != 1 || renewed[0].UpdatedAt.Equal(orig.UpdatedAt) {
			t.Fatalf("expected renewed T1 on live src, got %+v (err=%v)", renewed, err)
		}

		// Refreshing to exact live T1 succeeds and transfers cleanly to dst.
		got, err := sup.Handoff(ctx, HubHandoff{
			Source: src, Target: dst, Mode: HubHandoffModeTaskTransfer,
			Leases: []HubTaskLeaseRef{leaseRefFor(renewed[0])},
		})
		if err != nil || got != dst {
			t.Fatalf("refreshed T1 handoff = (%q, %v), want (%q, nil)", got, err, dst)
		}
		pDst.waitRequest(t)
		sup.Cancel(dst)
		waitInactive(t, sup, src, dst)
	})

	t.Run("5_concurrent_target_start", func(t *testing.T) {
		useGlobalConfig(t, withConcurrency(8, 4))
		e := openTestEngine(t)
		sup, err := NewRunSupervisor(e)
		if err != nil {
			t.Fatal(err)
		}
		defer sup.Close()

		pSrc := &handoffProvider{hold: true, gate: make(chan struct{})}
		pDst := &handoffProvider{hold: true, gate: make(chan struct{})}
		src := newParentSession(t, e, pSrc)
		dst := newParentSession(t, e, pDst)
		ctx := context.Background()

		if err := e.ConfigureHub(ctx, src, []HubTaskSpec{
			{ID: "u1", Goal: "HUB:d3-s5-src"},
			{ID: "u2", Goal: "HUB:d3-s5-dst"},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := sup.Start(ctx, src, AgentOptions{Policy: "read-only", Interactive: true, MaxSteps: 2}); err != nil {
			t.Fatal(err)
		}
		pSrc.waitRequest(t)
		srcLease, err := e.ClaimHubTask(ctx, HubLeaseRequest{Root: src, Unit: "u1", Holder: src, TTL: time.Minute})
		if err != nil {
			t.Fatal(err)
		}
		// Pre-existing lease held by dst must never be stolen if handoff rolls back/fails.
		dstLease, err := e.ClaimHubTask(ctx, HubLeaseRequest{Root: src, Unit: "u2", Holder: dst, TTL: time.Minute})
		if err != nil {
			t.Fatal(err)
		}

		// Right before Handoff calls target Start, start dst concurrently so BeginRun fails with ErrRunHeld.
		testHookBeforeHandoffStart = func() {
			if _, err := sup.Start(ctx, dst, AgentOptions{Policy: "read-only", Interactive: true, MaxSteps: 2}); err != nil {
				t.Errorf("concurrent target Start: %v", err)
			}
			pDst.waitRequest(t)
		}
		defer func() { testHookBeforeHandoffStart = nil }()

		if _, err := sup.Handoff(ctx, HubHandoff{
			Source: src, Target: dst, Mode: HubHandoffModeTaskTransfer,
			Leases: []HubTaskLeaseRef{leaseRefFor(srcLease)},
		}); !errors.Is(err, ErrRunHeld) {
			t.Fatalf("handoff against concurrent target Start err = %v, want ErrRunHeld", err)
		}

		// u1 must NOT have moved to dst, and dst's pre-existing u2 lease must remain intact.
		leases, err := e.HubTaskLeases(ctx, src)
		if err != nil {
			t.Fatal(err)
		}
		byUnit := map[string]HubTaskLease{}
		for _, l := range leases {
			byUnit[l.UnitID] = l
		}
		if u1, ok := byUnit["u1"]; !ok || u1.Holder != src || u1.LeaseID != srcLease.LeaseID {
			t.Fatalf("u1 unexpectedly mutated after failed target Start: %+v", u1)
		}
		if u2, ok := byUnit["u2"]; !ok || u2.Holder != dst || u2.LeaseID != dstLease.LeaseID {
			t.Fatalf("dst pre-existing u2 lease stolen or mutated: %+v", u2)
		}
		sup.Cancel(dst)
		waitInactive(t, sup, src, dst)
	})

	t.Run("6_store_close_reopen_durable_state", func(t *testing.T) {
		useGlobalConfig(t, withConcurrency(8, 4))
		ws := t.TempDir()
		e1, err := Open(Options{Workspace: ws})
		if err != nil {
			t.Fatal(err)
		}
		sup1, err := NewRunSupervisor(e1)
		if err != nil {
			_ = e1.Close()
			t.Fatal(err)
		}
		p := &handoffProvider{hold: true, gate: make(chan struct{})}
		src := newParentSession(t, e1, p)
		dst := newParentSession(t, e1, p)
		ctx := context.Background()

		if err := e1.ConfigureHub(ctx, src, []HubTaskSpec{{ID: "u1", Goal: "HUB:d3-s6"}}); err != nil {
			t.Fatal(err)
		}
		if _, err := sup1.Start(ctx, src, AgentOptions{Policy: "read-only", Interactive: true, MaxSteps: 2}); err != nil {
			t.Fatal(err)
		}
		p.waitRequest(t)
		orig, err := e1.ClaimHubTask(ctx, HubLeaseRequest{Root: src, Unit: "u1", Holder: src, TTL: time.Minute})
		if err != nil {
			t.Fatal(err)
		}

		got, err := sup1.Handoff(ctx, HubHandoff{
			Source: src, Target: dst, Mode: HubHandoffModeTaskTransfer,
			Leases: []HubTaskLeaseRef{leaseRefFor(orig)},
			Note:   "persist across close/reopen",
		})
		if err != nil || got != dst {
			t.Fatalf("handoff = (%q, %v), want (%q, nil)", got, err, dst)
		}
		p.waitCount(t, 2)

		beforeClose, err := e1.HubTaskLeases(ctx, src)
		if err != nil || len(beforeClose) != 1 || beforeClose[0].Holder != dst || beforeClose[0].LeaseID == orig.LeaseID {
			t.Fatalf("pre-close leases = %+v (err=%v)", beforeClose, err)
		}

		// Close supervisor & engine cleanly, then reopen SQLite store on the same workspace.
		// Note: closing supervisor cancels dst (which releases dst's live lease), so verify both:
		//  - durable agent.handoff checkpoint persisted across close/reopen, AND
		//  - a fresh lease persisted before Close survives reopen when held by an idle owner.
		sup1.Close()
		reopenLease, err := e1.ClaimHubTask(ctx, HubLeaseRequest{Root: src, Unit: "u1", Holder: dst, TTL: time.Minute})
		if err != nil {
			t.Fatalf("claim durable lease before close: %v", err)
		}
		if err := e1.Close(); err != nil {
			t.Fatalf("close e1: %v", err)
		}

		e2, err := Open(Options{Workspace: ws})
		if err != nil {
			t.Fatalf("reopen e2: %v", err)
		}
		defer e2.Close()

		afterReopen, err := e2.HubTaskLeases(ctx, src)
		if err != nil || len(afterReopen) != 1 || afterReopen[0].Holder != dst || afterReopen[0].LeaseID != reopenLease.LeaseID {
			t.Fatalf("post-reopen leases = %+v (err=%v), want exact %+v", afterReopen, err, reopenLease)
		}
		page, err := e2.QueryRuntimeEvents(ctx, RuntimeEventQuery{SessionID: src, Limit: 200})
		if err != nil {
			t.Fatalf("post-reopen query events: %v", err)
		}
		sawHandoff := false
		for _, ev := range page.Events {
			if ev.Type == "agent.handoff" {
				sawHandoff = true
				break
			}
		}
		if !sawHandoff {
			t.Fatalf("expected durable agent.handoff event after reopen, got %d events", len(page.Events))
		}
	})
}

// TestSolResidualD3IdleHandoffPreservesIndependentSessionTask permanently regresses
// SOL-RESIDUAL-D3-IDLE-01: handing off an idle parent session (same-session or cross-session,
// explicit conversation mode or default empty mode) must NEVER cancel unrelated independent
// sessionTask children, and the independent child must run to normal completion.
func TestSolResidualD3IdleHandoffPreservesIndependentSessionTask(t *testing.T) {
	cases := []struct {
		name         string
		mode         HubHandoffMode
		crossSession bool
	}{
		{name: "conversation_same_session", mode: HubHandoffModeConversation, crossSession: false},
		{name: "default_same_session", mode: "", crossSession: false},
		{name: "conversation_cross_session", mode: HubHandoffModeConversation, crossSession: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := taskRepo(t)
			e, sup := openTaskEngine(t, root)
			defer e.Close()
			defer sup.Close()
			ctx := context.Background()

			parentProvider := &handoffProvider{hold: true, gate: make(chan struct{})}
			parent := newParentSession(t, e, parentProvider)
			target := parent
			if tc.crossSession {
				target = newParentSession(t, e, &handoffProvider{hold: true, gate: make(chan struct{})})
			}
			child := newTestSession(t, e, "independent task")
			if err := e.store.AddRelation(ctx, session.Relation{
				ParentSessionID: parent, ChildSessionID: child.ID, Kind: RelationExecution, Metadata: json.RawMessage(`{}`),
			}); err != nil {
				t.Fatal(err)
			}
			childProvider := &handoffProvider{hold: true, gate: make(chan struct{})}
			if _, err := sup.Start(ctx, child.ID, AgentOptions{
				ModelRef: bind(e, childProvider), Policy: "workspace", MaxSteps: 2, sessionTask: true, parentSessionID: parent,
			}); err != nil {
				t.Fatal(err)
			}
			childProvider.waitRequest(t)
			sup.mu.RLock()
			original := sup.runs[child.ID]
			idle := sup.runs[parent] == nil
			sup.mu.RUnlock()
			if !idle || original == nil {
				t.Fatal("fixture needs idle source and active session task")
			}

			got, err := sup.Handoff(ctx, HubHandoff{
				Source: parent,
				Target: target,
				Mode:   tc.mode,
				Note:   "resume conversation without disturbing independent child",
			})
			if err != nil || got != target {
				t.Fatalf("handoff did not admit its target: %q, %v", got, err)
			}

			sup.mu.RLock()
			same := sup.runs[child.ID] == original
			cancelled := original.cancelRequested
			sup.mu.RUnlock()
			if !same || cancelled {
				t.Fatalf("handoff of idle parent cancelled its independent session task: still active=%v cancelRequested=%v", same, cancelled)
			}

			// Release the independent child and confirm it completes cleanly without cancellation.
			close(childProvider.gate)
			waitInactive(t, sup, child.ID)
			childRow, err := e.store.Get(ctx, child.ID)
			if err != nil {
				t.Fatal(err)
			}
			if childRow.Status == "cancelled" || childRow.Status == "canceled" {
				t.Fatalf("independent child ended cancelled after idle parent handoff: status=%q", childRow.Status)
			}
			sup.Cancel(target)
			waitInactive(t, sup, target)
		})
	}
}

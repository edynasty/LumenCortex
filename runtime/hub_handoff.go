package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
)

// Agent handoff (Hub §3.3, collaboration §4, D3 dual semantics): stop the source, write an observable
// handoff note into the source's Task State, then start the target. The note is host- and agent-authored
// text — never model reasoning — and it is the only state that crosses the handoff besides the transcript
// and the task graph the two sessions already share.
//
// Handoff supports two explicit semantics:
//
//   - Conversation-only handoff (HubHandoffModeConversation): transfers conversation continuity only.
//     It never reads, blocks on, transfers, preempts, or rolls back Task Leases, and is never blocked by
//     historical task graphs, expired lease rows, or live leases held by other sessions.
//   - Task-lease transfer handoff (HubHandoffModeTaskTransfer): requires a live source run and explicit
//     live Task Lease tuples (root, unit, holder, lease ID, expiry, and UpdatedAt version token), and
//     transfers them atomically inside the target's BeginRun transaction. Failed, cancelled, fenced, or
//     raced target Starts commit neither target admission nor lease movement, so no compensating transfer
//     can steal target leases.
//   - Zero-value Mode (Mode == ""): permitted only for plain conversation-only threads without
//     transferable task leases (or same-session agent switches, which retain the session's own leases).
//     Carrying explicit Leases with Mode == "" or requesting a cross-session Mode == "" handoff while the
//     source holds live task leases fails closed with ErrHubHandoffInvalid; cross-session handoff from a
//     source holding no live leases fails closed with ErrHubLeaseNotHeld when another session holds a live
//     lease on the source's task root, and otherwise proceeds as conversation-only without resurrecting
//     expired rows.
//
// What else moves, and what cannot:
//
//   - A shared-workspace write lease does not move: the source stopped writing when the handoff stopped
//     it, so its claims are released before the target starts. Editing refuses another holder's covered
//     path, so a claim left behind would refuse the target's own writes until it expired; the target
//     takes the leases it needs when it writes. Each claim is released by the canonical target the lease
//     store holds it under, never re-resolved against the workspace's own spelling, so a workspace opened
//     through a symlink (whose leases name the real path) frees them too.
//   - A worktree stays with the session that owns it. A worktree directory is bound to its session by
//     name (worktreeRole: the directory's session is the owner), so a handoff to another session while
//     the source owns a worktree is refused instead of faked: the host applies the worktree first
//     (WorktreeHandoffPlan/ApplyWorktreeHandoff) and hands off after that.
//   - The agent may change within the same session: the target is the same session with another catalog
//     agent, so its worktree, transcript and Task State continue as they are.

// HubHandoffMode selects conversation-only handoff versus atomic task-lease transfer handoff.
type HubHandoffMode string

const (
	// HubHandoffModeConversation transfers conversation continuity only without touching Task Leases.
	HubHandoffModeConversation HubHandoffMode = "conversation"
	// HubHandoffModeTaskTransfer verifies and transfers exact live Task Leases atomically with target admission.
	HubHandoffModeTaskTransfer HubHandoffMode = "task_transfer"
)

// HubHandoff is one handoff request.
type HubHandoff struct {
	Source    string            `json:"source"`
	Target    string            `json:"target,omitempty"`
	Agent     string            `json:"agent,omitempty"`
	Note      string            `json:"note,omitempty"`
	CommandID string            `json:"commandId,omitempty"`
	Mode      HubHandoffMode    `json:"mode,omitempty"`
	Leases    []HubTaskLeaseRef `json:"leases,omitempty"`
}

// ErrHubWorktreeOwned refuses a cross-session handoff of a worktree owner: the owner rule binds the
// directory to its session, so the worktree must be applied first.
var ErrHubWorktreeOwned = errors.New("the source owns a worktree; apply the worktree handoff before handing the task to another session")

// ErrHubHandoffInvalid reports a malformed handoff mode or lease reference list.
var ErrHubHandoffInvalid = errors.New("invalid hub handoff request")

// handoffStopWait bounds how long a handoff waits for the source run to settle.
const handoffStopWait = 20 * time.Second

// Test-only boundary right before target Start/BeginRun commits (before any lease has moved).
var testHookBeforeHandoffStart func()

// Handoff stops the source and starts the target with the handoff note, returning the target session.
func (s *RunSupervisor) Handoff(ctx context.Context, h HubHandoff) (string, error) {
	if s == nil || s.engine == nil {
		return "", ErrRunSupervisorClosed
	}
	// A handoff can outlive the source's run cleanup. Keep the store open until it
	// has either committed the target Start or finished refusing cleanly.
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return "", ErrRunSupervisorClosed
	}
	s.handoffs.Add(1)
	s.mu.Unlock()
	defer s.handoffs.Done()
	e := s.engine
	if h.Source == "" {
		return "", errors.New("a handoff needs a source session")
	}
	mode, err := normalizeHandoffMode(h.Mode, h.Leases)
	if err != nil {
		return "", err
	}
	if err := e.runtimeEventAccess(ctx, h.Source); err != nil {
		return "", err
	}
	sourceRow, err := e.store.Get(ctx, h.Source)
	if err != nil {
		return "", err
	}
	target := h.Target
	if target == "" {
		target = h.Source
	}
	if err := e.runtimeEventAccess(ctx, target); err != nil {
		return "", err
	}
	// A native handoff would stop the source and write notes that an external
	// loop cannot consume. Refuse both directions before any such effect.
	if sourceRow.Executor.Harness != "lcx" {
		return "", ErrHostIntentUnsupported
	}
	if target != h.Source {
		if err := e.requireNativeContext(ctx, target); err != nil {
			return "", err
		}
	}
	agentID := strings.TrimSpace(h.Agent)
	if agentID == "" {
		agentID = sourceRow.AgentID
	}
	if agentID == "" {
		agentID = config.AgentDefault
	}
	// Any configured agent may take the work over: the handoff is the host's explicit choice, and the
	// target run's own Start still narrows its grant to the agent's ceilings.
	if err := e.delegationAgent(agentID, func(config.AgentInfo) bool { return true }); err != nil {
		return "", err
	}
	// A handoff the target's state refuses is refused before the source is touched: a busy target or a
	// worktree the source owns never costs the source its run.
	if target != h.Source {
		if s.Active(target) {
			return "", ErrRunHeld
		}
		identity, err := e.SessionRuntime(ctx, h.Source)
		if err != nil {
			return "", err
		}
		if identity.Kind == RuntimeWorktree && identity.Owner == h.Source {
			return "", ErrHubWorktreeOwned
		}
	}

	var (
		explicitRefs  []HubTaskLeaseRef
		keepLeases    bool
		requireLive   bool
		validateFn    func() error
		effectiveMode = HubHandoffModeConversation
	)
	switch mode {
	case HubHandoffModeConversation:
		effectiveMode = HubHandoffModeConversation
		keepLeases = false
	case HubHandoffModeTaskTransfer:
		validateFn = func() error {
			refs, verr := e.validateExplicitHandoffLeases(ctx, h.Source, h.Leases)
			if verr != nil {
				return verr
			}
			explicitRefs = refs
			return nil
		}
		effectiveMode = HubHandoffModeTaskTransfer
		keepLeases = true
		requireLive = true
	default:
		if target == h.Source {
			effectiveMode = HubHandoffModeConversation
			keepLeases = true
		} else {
			held, err := e.store.LiveTaskLeasesHeldBy(ctx, h.Source)
			if err != nil {
				return "", err
			}
			if len(held) > 0 {
				return "", fmt.Errorf("%w: cross-session handoff with live task leases requires explicit mode %q and explicit lease references", ErrHubHandoffInvalid, HubHandoffModeTaskTransfer)
			}
			foreign, err := e.hasForeignLiveTaskLeases(ctx, h.Source)
			if err != nil {
				return "", err
			}
			if foreign {
				return "", ErrHubLeaseNotHeld
			}
			effectiveMode = HubHandoffModeConversation
			keepLeases = false
		}
	}

	// Nothing of the source may run while the target starts: the two never hold the workspace together.
	if err := s.stopForHandoff(ctx, h.Source, keepLeases, requireLive, validateFn); err != nil {
		return "", err
	}
	// Both sessions must be free before the note and target admission; a target started meanwhile still
	// refuses the handoff here without having moved any lease.
	if s.Active(target) {
		return "", ErrRunHeld
	}
	var (
		moved    []HubTransferredTaskLease
		transfer *session.TaskLeaseTransfer
	)
	if len(explicitRefs) > 0 {
		transfer = &session.TaskLeaseTransfer{
			From:        h.Source,
			To:          target,
			TTL:         DefaultHubTaskLeaseTTL,
			Leases:      explicitRefs,
			Transferred: &moved,
		}
	}
	// The source stopped writing with the run the handoff stopped, so its shared-workspace write leases
	// go with it: editing refuses another holder's covered path, and a claim left behind would refuse the
	// target's own writes for the rest of its life. The target takes what it needs when it writes.
	var released int
	if target != h.Source {
		released, err = e.releaseHandoffWriteLeases(ctx, h.Source)
		if err != nil {
			return "", err
		}
	}
	if err := e.writeHandoffNote(ctx, h.Source, target, agentID, h.Note); err != nil {
		return "", err
	}
	if testHookBeforeHandoffStart != nil {
		testHookBeforeHandoffStart()
	}
	// The target reads the handoff note through the Task State block of its next request, so its input
	// is only a pointer. Any task-lease transfer commits atomically inside target Start's BeginRun
	// transaction; if Start fails for any reason, zero leases move.
	opts := AgentOptions{
		Agent:         agentID,
		Input:         handoffInput(h.Source, target, h.Note),
		handoffLeases: transfer,
	}
	if _, err := s.Start(ctx, target, opts); err != nil {
		e.events.publish("agent.handoff.failed", h.Source, map[string]any{
			"mode":   string(effectiveMode),
			"target": target,
			"error":  err.Error(),
		})
		return "", err
	}
	if len(moved) > 0 {
		e.publishLeaseTransferred(h.Source, target, moved)
	}
	e.events.publish("agent.handoff", h.Source, map[string]any{
		"mode":        string(effectiveMode),
		"target":      target,
		"agent":       agentID,
		"leases":      len(moved),
		"writeLeases": released,
		"commandId":   h.CommandID,
	})
	_, _ = e.store.AppendCheckpoint(context.Background(), h.Source, "agent.handoff", map[string]any{
		"mode":        string(effectiveMode),
		"target":      target,
		"agent":       agentID,
		"leases":      len(moved),
		"writeLeases": released,
	})
	return target, nil
}

func normalizeHandoffMode(mode HubHandoffMode, leases []HubTaskLeaseRef) (HubHandoffMode, error) {
	switch mode {
	case "":
		if len(leases) > 0 {
			return "", fmt.Errorf("%w: leases require explicit handoff mode %q", ErrHubHandoffInvalid, HubHandoffModeTaskTransfer)
		}
		return "", nil
	case HubHandoffModeConversation:
		if len(leases) > 0 {
			return "", fmt.Errorf("%w: conversation handoff cannot carry task leases", ErrHubHandoffInvalid)
		}
		return HubHandoffModeConversation, nil
	case HubHandoffModeTaskTransfer:
		if len(leases) == 0 {
			return "", fmt.Errorf("%w: task_transfer handoff requires explicit live lease references", ErrHubHandoffInvalid)
		}
		return HubHandoffModeTaskTransfer, nil
	default:
		return "", fmt.Errorf("%w: unsupported handoff mode %q", ErrHubHandoffInvalid, mode)
	}
}

func (e *Engine) validateExplicitHandoffLeases(ctx context.Context, source string, refs []HubTaskLeaseRef) ([]HubTaskLeaseRef, error) {
	type unitKey struct{ rootID, unitID string }
	seen := make(map[unitKey]struct{}, len(refs))
	normalized := make([]HubTaskLeaseRef, 0, len(refs))
	for _, ref := range refs {
		if ref.RootID == "" || len(ref.RootID) > 128 ||
			ref.UnitID == "" || len(ref.UnitID) > 128 ||
			ref.LeaseID == "" || len(ref.LeaseID) > 128 ||
			ref.ExpiresAt.IsZero() || ref.UpdatedAt.IsZero() {
			return nil, fmt.Errorf("%w: each lease reference requires rootId, unitId, leaseId, expiresAt, and updatedAt", ErrHubHandoffInvalid)
		}
		if ref.Holder != "" && ref.Holder != source {
			return nil, ErrHubLeaseNotHeld
		}
		key := unitKey{rootID: ref.RootID, unitID: ref.UnitID}
		if _, dup := seen[key]; dup {
			return nil, fmt.Errorf("%w: duplicate lease reference for %s/%s", ErrHubHandoffInvalid, ref.RootID, ref.UnitID)
		}
		seen[key] = struct{}{}
		if err := e.runtimeEventAccess(ctx, ref.RootID); err != nil {
			return nil, err
		}
		ref.Holder = source
		normalized = append(normalized, ref)
	}
	held, err := e.store.LiveTaskLeasesHeldBy(ctx, source)
	if err != nil {
		return nil, err
	}
	liveByUnit := make(map[unitKey]HubTaskLease, len(held))
	for _, l := range held {
		liveByUnit[unitKey{rootID: l.RootID, unitID: l.UnitID}] = l
	}
	for _, ref := range normalized {
		cur, ok := liveByUnit[unitKey{rootID: ref.RootID, unitID: ref.UnitID}]
		if !ok ||
			cur.Holder != source ||
			cur.LeaseID != ref.LeaseID ||
			!cur.ExpiresAt.Equal(ref.ExpiresAt) ||
			!cur.UpdatedAt.Equal(ref.UpdatedAt) {
			return nil, ErrHubLeaseNotHeld
		}
	}
	return normalized, nil
}

func (e *Engine) hasForeignLiveTaskLeases(ctx context.Context, source string) (bool, error) {
	roots := []string{source}
	root, err := e.workerRoot(ctx, source)
	if err != nil {
		return false, err
	}
	if root != "" && root != source {
		roots = append(roots, root)
	}
	for _, r := range roots {
		live, err := e.store.LiveTaskLeasesOnRoot(ctx, r)
		if err != nil {
			return false, err
		}
		for _, l := range live {
			if l.Holder != source {
				return true, nil
			}
		}
	}
	return false, nil
}

// releaseHandoffWriteLeases frees the shared-workspace write leases a handoff left behind: the source
// stopped writing when the handoff stopped it, and editing refuses a write by any other holder of a
// covered path, so its claim would refuse the target's writes until the lease expired. It reports how
// many leases it dropped.
//
// A listed lease is released by the identity it is stored under (its canonical Target and Holder). It is
// not turned back into a WriteLeaseRequest: Root keeps the workspace as it was spelled while Target has
// its symlinks resolved, so re-resolving Target against Root refuses it as a workspace escape whenever
// the workspace was opened through a symlink.
func (e *Engine) releaseHandoffWriteLeases(ctx context.Context, sessionID string) (int, error) {
	leases, err := e.WriteLeases(ctx)
	if err != nil {
		return 0, err
	}
	store := e.editing.Leases()
	released := 0
	for _, lease := range leases {
		if lease.Holder != sessionID {
			continue
		}
		if err := ctx.Err(); err != nil {
			return released, err
		}
		store.Release(lease.Target, lease.Holder)
		released++
	}
	return released, nil
}

type sessionLeaseLockKey struct {
	engine    *Engine
	sessionID string
}

type sessionLeaseLockEntry struct {
	ch   chan struct{}
	refs int
}

var (
	sessionLeaseLocksMu sync.Mutex
	sessionLeaseLocks   = map[sessionLeaseLockKey]*sessionLeaseLockEntry{}

	// Optional test-only hooks for deterministic barrier synchronization (always nil in production).
	testHookBeforeRenewLock func(sessionID string)
	testHookInRenewLock     func(sessionID string)
)

// acquireLeaseRenewalLock serializes step-boundary lease renewal against task-transfer handoff
// validation and source cancellation for one (Engine, sessionID). Lock order is strictly
// leaseRenewalLock -> (SQLite | RunSupervisor.mu), so neither SQLite nor RunSupervisor.mu holders
// ever acquire it.
func acquireLeaseRenewalLock(ctx context.Context, e *Engine, sessionID string) (func(), error) {
	key := sessionLeaseLockKey{engine: e, sessionID: sessionID}
	sessionLeaseLocksMu.Lock()
	entry := sessionLeaseLocks[key]
	if entry == nil {
		entry = &sessionLeaseLockEntry{ch: make(chan struct{}, 1)}
		sessionLeaseLocks[key] = entry
	}
	entry.refs++
	sessionLeaseLocksMu.Unlock()

	releaseRef := func() {
		sessionLeaseLocksMu.Lock()
		entry.refs--
		if entry.refs == 0 && sessionLeaseLocks[key] == entry {
			delete(sessionLeaseLocks, key)
		}
		sessionLeaseLocksMu.Unlock()
	}

	select {
	case entry.ch <- struct{}{}:
		return func() {
			<-entry.ch
			releaseRef()
		}, nil
	case <-ctx.Done():
		releaseRef()
		return nil, ctx.Err()
	}
}

// renewHeldLeasesIfLive renews the session's held task leases at the AfterModelCall step boundary
// only while the run is live, not cancelled, and not frozen for handoff. Both the liveness check
// and the SQLite renewal execute inside the per-session lease-renewal lock with a context derived
// from the run context, closing the TOCTOU window between ctx.Err() == nil and SQLite commit.
func (e *Engine) renewHeldLeasesIfLive(ctx context.Context, sessionID string) {
	if ctx.Err() != nil {
		return
	}
	if hook := testHookBeforeRenewLock; hook != nil {
		hook(sessionID)
	}
	release, err := acquireLeaseRenewalLock(ctx, e, sessionID)
	if err != nil {
		return
	}
	defer release()
	if ctx.Err() != nil {
		return
	}
	if sup := e.agentRunnerRef(); sup != nil {
		sup.mu.Lock()
		run := sup.runs[sessionID]
		blocked := run != nil && (run.handoff || run.cancelRequested || run.terminal || run.leasesKept)
		sup.mu.Unlock()
		if blocked {
			return
		}
	}
	if hook := testHookInRenewLock; hook != nil {
		hook(sessionID)
	}
	if ctx.Err() != nil {
		return
	}
	renewCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if _, err := e.RenewHubTaskLeases(renewCtx, sessionID); err != nil && ctx.Err() == nil {
		e.events.publish("task.lease.error", sessionID, map[string]any{"phase": "renew", "error": err.Error()})
	}
}

// stopForHandoff cancels the source's run and waits for its cleanup to finish, so no goroutine of the
// source writes after the handoff note. When keepLeases is true, the run is marked as stopped for a
// handoff first so its end retains the session's Task Leases for atomic transfer at target Start.
// When requireLive is true (explicit task_transfer), an idle, unadmitted, terminal, already
// cancelling, or already handoff-stopping source fails closed with ErrHubRunInactive.
// When validate is non-nil, it executes under the per-session lease-renewal lock atomically with
// marking run.handoff and cancelling the source run, preventing step-boundary renewal from mutating
// the frozen exact lease tuple after handoff validation or cancellation.
func (s *RunSupervisor) stopForHandoff(ctx context.Context, sessionID string, keepLeases, requireLive bool, validate func() error) error {
	releaseLock, err := acquireLeaseRenewalLock(ctx, s.engine, sessionID)
	if err != nil {
		return err
	}
	if validate != nil {
		if err := validate(); err != nil {
			releaseLock()
			return err
		}
	}
	s.mu.Lock()
	run := s.runs[sessionID]
	if requireLive && (run == nil || run.runID == "" || run.terminal || run.handoff || run.leasesKept || run.cancelRequested) {
		s.mu.Unlock()
		releaseLock()
		return ErrHubRunInactive
	}
	if run == nil {
		s.mu.Unlock()
		releaseLock()
		return nil
	}
	if keepLeases {
		run.handoff = true
	}
	s.cancelLocked(sessionID)
	s.mu.Unlock()
	releaseLock()
	timer := time.NewTimer(handoffStopWait)
	defer timer.Stop()
	var waitErr error
	select {
	case <-run.done:
		return nil
	case <-ctx.Done():
		waitErr = ctx.Err()
	case <-timer.C:
		waitErr = fmt.Errorf("the source run of %s did not stop within %s", sessionID, handoffStopWait)
	}
	if !keepLeases {
		return waitErr
	}
	// The wait failed. If cleanup already retained the source leases, reclaim them here; otherwise
	// clearing handoff under the same lock makes the run cleanup release them.
	s.mu.Lock()
	run.handoff = false
	leasesKept := run.leasesKept
	s.mu.Unlock()
	if leasesKept {
		s.engine.releaseHeldLeases(sessionID)
	}
	return waitErr
}

// writeHandoffNote records the handoff in the source's Task State, under the run lock the stopped run
// released. The note names the target and the goal the work continues with; it never carries model
// content of its own.
func (e *Engine) writeHandoffNote(ctx context.Context, source, target, agentID, note string) error {
	lock, err := e.acquireRun(ctx, source)
	if err != nil {
		return err
	}
	defer lock.Release()
	state, err := e.loadTaskState(ctx, source)
	if err != nil {
		return err
	}
	text, err := taskstate.NormalizeNoteText(handoffNoteText(source, target, agentID, note))
	if err != nil {
		return err
	}
	before := state.Clone()
	if _, err := state.WriteNote("", text, nil, time.Now().UTC()); err != nil {
		return err
	}
	_, err = e.putTaskState(ctx, source, taskstate.ReasonUser, state, 0, agent.HostStateEdges(before, state))
	return err
}

// handoffNoteText is the note body: a bounded, explicit statement of what happened.
func handoffNoteText(source, target, agentID, note string) string {
	text := fmt.Sprintf("## Handoff\nWork handed from %s to %s under agent %s.", source, target, agentID)
	if note = strings.TrimSpace(note); note != "" {
		text += " " + note
	}
	if len(text) > taskstate.MaxNoteTextBytes {
		text = text[:taskstate.MaxNoteTextBytes]
	}
	return text
}

// handoffInput is the target's opening row: a pointer to the handoff note, not a second copy of it.
func handoffInput(source, target, note string) string {
	text := fmt.Sprintf("[runtime] Work was handed to this session from %s. Read the Handoff note in the Task State above, check the workspace state, and continue the task from there.", source)
	if strings.TrimSpace(note) != "" && source != target {
		text += " The handoff said: " + strings.TrimSpace(note)
	}
	return text
}

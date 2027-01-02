package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/edynasty/LumenCortex/desktop/internal/backend"
	"github.com/edynasty/LumenCortex/hostapi"
)

func (a *App) CreateHarnessSession(goal string, paths []string, runtimeKind, base, harness string, generation uint64) (backend.Session, error) {
	ctx, cancel := a.controlContext()
	defer cancel()
	defer context.AfterFunc(a.life, cancel)()
	return a.backend.CreateHarnessSession(ctx, goal, paths, runtimeKind, base, harness, generation)
}

func (a *App) ListHarnesses(generation uint64) ([]hostapi.HarnessDescriptor, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	defer context.AfterFunc(a.life, cancel)()
	return a.backend.ListHarnesses(ctx, generation)
}

func (a *App) HarnessCatalog(refresh string, generation uint64) ([]hostapi.HarnessCatalogEntry, error) {
	deadline := a.inspectionContext
	if refresh != "" {
		deadline = a.controlContext
	}
	ctx, cancel := deadline()
	defer cancel()
	defer context.AfterFunc(a.life, cancel)()
	return a.backend.HarnessCatalog(ctx, refresh, generation)
}

func (a *App) DiscoverHarness(sessionID, harness string, settings []hostapi.HarnessSetting, generation uint64) (hostapi.HarnessView, error) {
	ctx, cancel := a.controlContext()
	defer cancel()
	defer context.AfterFunc(a.life, cancel)()
	return a.backend.ProbeHarness(ctx, sessionID, harness, settings, generation)
}

func (a *App) HarnessState(sessionID string) (hostapi.HarnessView, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.HarnessState(ctx, sessionID)
}

func (a *App) AnswerHarnessPermission(sessionID, runID, permissionID, optionID string) (hostapi.HarnessView, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.AnswerHarnessPermission(ctx, sessionID, runID, permissionID, optionID)
}

func (a *App) DeliveryAccess(generation uint64) (backend.DeliveryAccess, error) {
	return a.backend.DeliveryAccess(generation)
}

func (a *App) PendingWorktreeApply(generation uint64) (*hostapi.WorktreesVerifyApplyView, error) {
	ctx, cancel := a.inspectionContext()
	defer cancel()
	return a.backend.PendingWorktreeApply(ctx, generation)
}

func (a *App) VerifyAndApplySessionWorktree(generation uint64, ref hostapi.RecoveryCommandRef, req backend.WorktreeVerifyApplyRequest) (hostapi.WorktreesVerifyApplyView, error) {
	ctx, cancel := a.controlContext()
	defer cancel()
	defer context.AfterFunc(a.life, cancel)()
	return a.backend.VerifyAndApplySessionWorktree(ctx, generation, ref, req)
}

func (a *App) ResolveWorktreeApply(generation uint64, ref hostapi.RecoveryCommandRef, req backend.WorktreeApplyResolution) (hostapi.WorktreesVerifyApplyView, error) {
	ctx, cancel := a.controlContext()
	defer cancel()
	defer context.AfterFunc(a.life, cancel)()
	return a.backend.ResolveWorktreeApply(ctx, generation, ref, req)
}

func (a *App) ConfirmSessionMembership(generation uint64, sessionIDs []string) ([]hostapi.SessionMembershipEntry, error) {
	return a.backend.ConfirmSessionMembership(context.Background(), generation, sessionIDs)
}

func (a *App) RecoveryChildCapabilityStatus(generation uint64) (backend.RecoveryChildCapabilities, error) {
	return a.backend.RecoveryChildCapabilityStatus(generation)
}

func (a *App) RecoveryChildPlan(generation uint64, parentID, cursor string) (hostapi.RecoveryChildPlanResult, error) {
	return a.backend.RecoveryChildPlan(context.Background(), generation, parentID, cursor)
}

func (a *App) RecoveryChildEffects(generation uint64, req hostapi.RecoveryChildEffectsRequest) (hostapi.RecoveryChildEffectsResult, error) {
	return a.backend.RecoveryChildEffects(context.Background(), generation, req)
}

func (a *App) RecoveryChildInspections(generation uint64, req hostapi.RecoveryChildInspectionsRequest) (hostapi.RecoveryChildInspectionsResult, error) {
	return a.backend.RecoveryChildInspections(context.Background(), generation, req)
}

func (a *App) RecoveryChildInspection(generation uint64, req hostapi.RecoveryChildInspectionRequest) (hostapi.RecoveryChildInspectionResult, error) {
	return a.backend.RecoveryChildInspection(context.Background(), generation, req)
}

func (a *App) RecoveryChildReadObservation(generation uint64, req hostapi.RecoveryChildReadObservationRequest) (hostapi.RecoveryChildReadObservationResult, error) {
	return a.backend.RecoveryChildReadObservation(context.Background(), generation, req)
}

func (a *App) RecoveryChildDecision(generation uint64, parentID, childID string, ref hostapi.RecoveryCommandRef) (hostapi.RecoveryChildDecisionResult, error) {
	return a.backend.RecoveryChildDecision(context.Background(), generation, parentID, childID, ref)
}

// The five D-10 child recovery writes (recovery.child.{inspect,review,reconcile,authorize,recover}),
// daemon session only. Each is one user click carrying the command ref the page minted for it; the
// receipt comes back with the result so an unknown outcome can be checked with that same ref, never
// resent. Wails binds at most one value and an error, hence the result/receipt pairs.

type RecoveryInspectCommandResult struct {
	Result  hostapi.RecoveryChildInspectResult `json:"result"`
	Receipt *hostapi.CommandReceipt            `json:"receipt"`
}

type RecoveryReviewCommandResult struct {
	Result  hostapi.RecoveryChildReviewResult `json:"result"`
	Receipt *hostapi.CommandReceipt           `json:"receipt"`
}

type RecoveryReconcileCommandResult struct {
	Result  hostapi.RecoveryChildReconcileResult `json:"result"`
	Receipt *hostapi.CommandReceipt              `json:"receipt"`
}

type RecoveryAuthorizeCommandResult struct {
	Result  hostapi.RecoveryChildAuthorizeResult `json:"result"`
	Receipt *hostapi.CommandReceipt              `json:"receipt"`
}

type RecoveryRecoverCommandResult struct {
	Result  hostapi.RecoveryChildRecoverResult `json:"result"`
	Receipt *hostapi.CommandReceipt            `json:"receipt"`
}

func (a *App) RecoveryChildInspectCommand(generation uint64, ref hostapi.RecoveryCommandRef, req hostapi.RecoveryChildInspectRequest) (RecoveryInspectCommandResult, error) {
	result, receipt, err := a.backend.RecoveryChildInspectCommand(context.Background(), generation, ref, req)
	return RecoveryInspectCommandResult{result, receipt}, err
}

func (a *App) RecoveryChildReviewCommand(generation uint64, ref hostapi.RecoveryCommandRef, req hostapi.RecoveryChildReviewRequest) (RecoveryReviewCommandResult, error) {
	result, receipt, err := a.backend.RecoveryChildReviewCommand(context.Background(), generation, ref, req)
	return RecoveryReviewCommandResult{result, receipt}, err
}

func (a *App) RecoveryChildReconcileCommand(generation uint64, ref hostapi.RecoveryCommandRef, req hostapi.RecoveryChildReconcileRequest) (RecoveryReconcileCommandResult, error) {
	result, receipt, err := a.backend.RecoveryChildReconcileCommand(context.Background(), generation, ref, req)
	return RecoveryReconcileCommandResult{result, receipt}, err
}

func (a *App) RecoveryChildAuthorizeCommand(generation uint64, ref hostapi.RecoveryCommandRef, req hostapi.RecoveryChildAuthorizeRequest) (RecoveryAuthorizeCommandResult, error) {
	result, receipt, err := a.backend.RecoveryChildAuthorizeCommand(context.Background(), generation, ref, req)
	return RecoveryAuthorizeCommandResult{result, receipt}, err
}

func (a *App) RecoveryChildRecoverCommand(generation uint64, ref hostapi.RecoveryCommandRef, req hostapi.RecoveryChildRecoverRequest) (RecoveryRecoverCommandResult, error) {
	result, receipt, err := a.backend.RecoveryChildRecoverCommand(context.Background(), generation, ref, req)
	return RecoveryRecoverCommandResult{result, receipt}, err
}

// projectEventName is the Wails event a listed project's threads and runs are sent on, whenever they
// changed.
const projectEventName = "project:state"

const (
	// maxListedProjects bounds the projects one window lists. The daemon shares its workspaces between
	// every client.
	maxListedProjects = 12
	// A project is read again this long after its last read, by whether anything runs in it. One that
	// cannot be read is tried less and less often, up to projectRetryInterval.
	projectBusyInterval  = 2 * time.Second
	projectIdleInterval  = 20 * time.Second
	projectRetryInterval = 5 * time.Minute
)

// projectList is the projects the window lists, the open one included. Each is read by a goroutine of
// its own, so one that does not answer holds up no other.
type projectList struct {
	mu        sync.Mutex
	listed    map[string]*listedProject
	followers sync.WaitGroup
	closed    bool
	// shown is the thread in front of the user, "" while the window is in the background.
	shown string
}

// errProjectNotListed refuses an action on a project the window does not list, or no longer does.
var errProjectNotListed = errors.New("the project is not in the window's list")

// listedProject is one listed project and what the window last showed of it.
type listedProject struct {
	stop   context.CancelFunc
	gone   <-chan struct{} // closed once the project is let go
	ask    chan struct{}   // the page wants it read and sent now, changed or not
	do     chan func(context.Context, *backend.Project)
	state  backend.ProjectState
	active []string // threads that ran at the last read
	unseen []string
	sent   []byte
}

// NoProjectDir answers the folder of conversations that belong to no project.
func (a *App) NoProjectDir() (string, error) { return backend.NoProjectDir() }

// ListProjects names the projects the window lists, the open one included, and reads them again now.
// Each reaches the page as project:state, then again whenever its threads or runs change. A project that
// is not named any more is let go; what runs there keeps running.
func (a *App) ListProjects(paths []string) error {
	if len(paths) > maxListedProjects {
		return fmt.Errorf("a window lists at most %d projects", maxListedProjects)
	}
	if a.ctx == nil {
		return errNoWindowContext
	}
	p := &a.projects
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return errAppClosing
	}
	for path, l := range p.listed {
		if !slices.Contains(paths, path) {
			l.stop()
			delete(p.listed, path)
			a.island.drop(path)
		}
	}
	for _, path := range paths {
		l := p.listed[path]
		if l == nil {
			ctx, stop := context.WithCancel(a.life)
			l = &listedProject{stop: stop, gone: ctx.Done(), ask: make(chan struct{}, 1), do: make(chan func(context.Context, *backend.Project))}
			if p.listed == nil {
				p.listed = make(map[string]*listedProject)
			}
			p.listed[path] = l
			p.followers.Add(1)
			go a.followProject(ctx, path, l)
		}
		select {
		case l.ask <- struct{}{}:
		default:
		}
	}
	a.island.update(func(s *islandState, _ time.Time) { s.listed = len(p.listed) })
	return nil
}

// ShowThread says which thread the user is looking at, "" when the window is in the background. A run
// that ends in a thread nobody looks at leaves it unseen until it is shown.
func (a *App) ShowThread(sessionID string) {
	p := &a.projects
	p.mu.Lock()
	defer p.mu.Unlock()
	p.shown = sessionID
	if sessionID == "" {
		return
	}
	for _, l := range p.listed {
		if i := slices.Index(l.unseen, sessionID); i >= 0 {
			l.unseen = slices.Delete(l.unseen, i, i+1)
			a.sendProjectLocked(l)
		}
	}
}

// inListedProject runs use on the goroutine that owns the listed project at path, which reads the project
// again right after it.
func inListedProject[T any](a *App, path string, use func(context.Context, *backend.Project) (T, error)) (T, error) {
	var value T
	a.projects.mu.Lock()
	l := a.projects.listed[path]
	a.projects.mu.Unlock()
	if l == nil {
		return value, errProjectNotListed
	}
	var err error
	done := make(chan struct{})
	select {
	case l.do <- func(ctx context.Context, project *backend.Project) {
		defer close(done)
		value, err = use(ctx, project)
	}:
		<-done
		return value, err
	case <-l.gone:
		return value, errProjectNotListed
	}
}

// UpdateListedSession writes a thread's title, pin or archive state in a listed project, open or not.
func (a *App) UpdateListedSession(path, sessionID string, patch backend.SessionUIPatch) (backend.SessionPresentationResult, error) {
	return inListedProject(a, path, func(ctx context.Context, project *backend.Project) (backend.SessionPresentationResult, error) {
		return project.UpdateSessionUI(ctx, sessionID, patch)
	})
}

// StopListedSession stops a thread's run in a listed project, open or not.
func (a *App) StopListedSession(path, sessionID string) (backend.StopOutcome, error) {
	return inListedProject(a, path, func(ctx context.Context, project *backend.Project) (backend.StopOutcome, error) {
		return project.CancelSubtree(ctx, sessionID)
	})
}

// ApproveListedGate approves the gate a thread of a listed project waits at, as project:state showed it,
// and lets the run go on when no other approval is left. The run takes the policy and limits the window
// last sent with ConfigureIsland; without them nothing is approved, since the run could not go on.
func (a *App) ApproveListedGate(path, sessionID, gateID string) (backend.GateApproval, error) {
	run, ok := a.island.runConfig()
	if !ok {
		return backend.GateApproval{}, errNoRunConfig
	}
	return inListedProject(a, path, func(ctx context.Context, project *backend.Project) (backend.GateApproval, error) {
		return project.ApproveGate(ctx, sessionID, gateID, run)
	})
}

// followProject reads the project at path until ctx ends, and then lets it go.
func (a *App) followProject(ctx context.Context, path string, l *listedProject) {
	defer a.projects.followers.Done()
	project := a.backend.Project(path)
	defer project.Release()
	wait := projectIdleInterval
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		asked := false
		select {
		case <-ctx.Done():
			return
		case <-l.ask:
			asked = true
		case use := <-l.do:
			use(ctx, project)
			asked = true
		case <-timer.C:
		}
		state, err := project.Read(ctx, asked)
		a.showProject(ctx, path, l, state, err, asked)
		switch {
		case err != nil:
			wait = min(max(wait, projectIdleInterval)*2, projectRetryInterval)
		case len(state.State.ActiveRuns) > 0:
			wait = projectBusyInterval
		default:
			wait = projectIdleInterval
		}
		timer.Reset(wait)
	}
}

// showProject takes over what was read of l and sends it when it changed, or when the page asked.
func (a *App) showProject(ctx context.Context, path string, l *listedProject, state backend.ProjectState, err error, asked bool) {
	a.projects.mu.Lock()
	defer a.projects.mu.Unlock()
	if ctx.Err() != nil {
		return // let go while it was read
	}
	// ShowThread sends unseen changes synchronously under this same lock.
	// A cached successful read cannot change anything else. Never suppress
	// an explicit request, first delivery or recovery from a read error.
	if !asked && err == nil && state.Unchanged && l.sent != nil && l.state.Error == "" {
		return
	}
	if err != nil {
		// Nothing is known about its runs, so none of them ended.
		state = backend.ProjectState{Path: path, Error: err.Error(), State: backend.WorkspaceState{Sessions: []backend.Session{}, ActiveRuns: []backend.ActiveRun{}}}
	} else {
		l.settle(state.State, a.projects.shown)
	}
	l.state = state
	if asked {
		l.sent = nil
	}
	a.sendProjectLocked(l)
}

// settle marks the threads whose run ended since the last read, except the one the user looks at.
func (l *listedProject) settle(state backend.WorkspaceState, shown string) {
	var active []string
	rows := make(map[string]backend.Session, len(state.Sessions))
	for _, s := range state.Sessions {
		rows[s.ID] = s
	}
	for _, run := range state.ActiveRuns {
		active = append(active, run.SessionID)
	}
	for _, id := range l.active {
		row, listed := rows[id]
		if listed && row.ParentSessionID == "" && id != shown && !slices.Contains(active, id) && !slices.Contains(l.unseen, id) {
			l.unseen = append(l.unseen, id)
		}
	}
	l.unseen = slices.DeleteFunc(l.unseen, func(id string) bool {
		row, listed := rows[id]
		return !listed || row.Archived || slices.Contains(active, id)
	})
	l.active = active
}

func (a *App) sendProjectLocked(l *listedProject) {
	l.state.Unseen = l.unseen
	raw, err := json.Marshal(l.state)
	if err != nil || bytes.Equal(raw, l.sent) {
		return
	}
	l.sent = raw
	state := l.state
	state.Unseen = slices.Clone(l.unseen)
	a.island.project(state)
	a.emitProject(a.ctx, state)
}

// stopProjectsForShutdown waits until the listed projects are let go, which they are once a.life ended,
// and no longer than one of them may take.
func (a *App) stopProjectsForShutdown() {
	p := &a.projects
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	released := make(chan struct{})
	go func() {
		p.followers.Wait()
		close(released)
	}()
	select {
	case <-released:
	case <-time.After(backend.ReleaseTimeout):
	}
}

func (a *App) DispatchHolds(generation uint64, req backend.DispatchHoldQuery) (hostapi.DispatchHoldPage, error) {
	ctx, cancel := a.controlContext()
	defer cancel()
	defer context.AfterFunc(a.life, cancel)()
	return a.backend.DispatchHolds(ctx, generation, req)
}

func (a *App) ResolveDispatchHold(generation uint64, ref hostapi.RecoveryCommandRef, req backend.DispatchHoldResolution) (hostapi.DispatchHoldReceipt, error) {
	ctx, cancel := a.controlContext()
	defer cancel()
	defer context.AfterFunc(a.life, cancel)()
	return a.backend.ResolveDispatchHold(ctx, generation, ref, req)
}

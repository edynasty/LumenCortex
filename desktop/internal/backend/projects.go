package backend

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

const (
	// projectSessionRows is how many of a listed project's newest threads the window carries.
	projectSessionRows = 40
	// maxDoingRuns bounds the runs of one project whose current step is read.
	maxDoingRuns = 6
	// maxGateReads bounds the threads of one project whose approvals are read, the newest first.
	maxGateReads = 6
	// gateStartTimeout bounds continuing a run whose approval already stands.
	gateStartTimeout = 10 * time.Second
)

// ErrGateNotShown refuses an approval of a gate the project's last read did not have.
var ErrGateNotShown = errors.New("the approval is no longer waiting")

// ProjectState is one listed project as the window last read it.
type ProjectState struct {
	// Path is the project as the window names it; State.Workspace is Core's canonical path.
	Path  string         `json:"path"`
	State WorkspaceState `json:"state"`
	// Doing is the step each active run is on, by session. A run that is writing text has none.
	Doing map[string]RunStep `json:"doing,omitempty"`
	// Gates are the threads that wait for a person's approval, by session.
	Gates map[string]PendingGate `json:"gates,omitempty"`
	// Unseen are the threads whose run ended while the window did not show them.
	Unseen []string `json:"unseen,omitempty"`
	// Error is why the project could not be read. State then holds nothing.
	Error string `json:"error,omitempty"`
}

// RunStep is the last tool call a run started: the tool and what it acts on, as Core masks it.
type RunStep struct {
	Tool   string `json:"tool"`
	Target string `json:"target,omitempty"`
}

// PendingGate is the first human gate a thread's workflow waits at, and how many more wait behind it.
type PendingGate struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	More  int    `json:"more,omitempty"`
}

// GateApproval is an approval Core recorded. Started says the thread's run goes on; it does not while
// another human gate waits, nor when the start failed, which StartError tells. The approval stands
// either way and is not sent again.
type GateApproval struct {
	Started    bool   `json:"started"`
	StartError string `json:"startError,omitempty"`
}

// Project is one project the window lists, the open one included. It holds its own daemon attachment and
// Host client, so its threads and runs are Core's, as the open project's are, and listing it changes
// nothing of the open one. It belongs to one goroutine.
type Project struct {
	r    *Runtime
	path string

	host *hostAdapter // nil while the project is not attached
	root string       // Core's canonical path of the attached folder
	// attachment names the daemon instance last used even while nothing is attached.
	attachment daemonAttachment
	// lost is the workspace.open whose answer did not arrive. It may have attached the project.
	lost *hostapi.IPCCommandMeta
	// waiting are the workflows ProjectState.Gates was made of: an approval names the state it was shown in.
	waiting map[string]*WorkflowSummary
	// Only complete reads on this attachment may satisfy an idle poll.
	state         ProjectState
	stateRevision string
}

// Project answers the project at path. It is attached by its first Read and let go by Release.
func (r *Runtime) Project(path string) *Project { return &Project{r: r, path: path} }

// NoProjectDir is the folder of conversations that belong to no project. Desktop owns it, so such a
// conversation never reads or changes a folder the user did not choose. It is created on first use.
func NoProjectDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "LumenCortex", "conversations")
	if err := os.MkdirAll(path, 0o700); err != nil {
		return "", err
	}
	// Core names a workspace by its canonical path, and the window compares the two.
	return filepath.EvalSymlinks(path)
}

// Read reads the project's threads and runs. asked says the user wants them: only then may it start the
// daemon.
func (p *Project) Read(ctx context.Context, asked bool) (ProjectState, error) {
	out := ProjectState{Path: p.path}
	if err := p.attach(ctx, asked); err != nil {
		return out, err
	}
	out, err := p.readState(ctx, asked)
	if isHostCode(err, hostapi.CodeNotFound) {
		// Another client closed it in the daemon, and this attachment with it.
		p.host = nil
		if err = p.attach(ctx, asked); err == nil {
			return p.readState(ctx, asked)
		}
	}
	return out, err
}

func (p *Project) readState(ctx context.Context, asked bool) (ProjectState, error) {
	out := ProjectState{Path: p.path}
	previous := p.stateRevision
	p.stateRevision = ""
	if err := p.host.supported(hostapi.CapWorkspace); err != nil {
		return out, err
	}
	view, err := p.host.client.DescribeWorkspace(ctx)
	if err != nil {
		return out, err
	}
	if !asked && previous != "" && view.StateRevision == previous {
		p.stateRevision = previous
		return p.state, nil
	}
	state, err := p.host.stateFromView(ctx, projectSessionRows, view)
	if err != nil {
		return out, err
	}
	out.State = state
	complete := true
	for i, run := range state.ActiveRuns {
		if i == maxDoingRuns {
			break
		}
		step, err := p.host.runStep(ctx, run.SessionID)
		if err != nil {
			complete = false
		} else if step.Tool != "" {
			if out.Doing == nil {
				out.Doing = make(map[string]RunStep)
			}
			out.Doing[run.SessionID] = step
		}
	}
	gates, gatesComplete := p.readGates(ctx, state)
	out.Gates = gates
	if complete && gatesComplete {
		p.state, p.stateRevision = out, view.StateRevision
	}
	return out, nil
}

// readGates reads what the threads stopped at a gate wait for. One whose workflow cannot be read has no
// entry: it can be opened, not approved from the list.
func (p *Project) readGates(ctx context.Context, state WorkspaceState) (map[string]PendingGate, bool) {
	p.waiting = nil
	complete := true
	var gates map[string]PendingGate
	reads := 0
	for _, row := range state.Sessions {
		if row.Status != string(hostapi.SessionWaitingGate) || row.Archived || slices.ContainsFunc(state.ActiveRuns, func(run ActiveRun) bool { return run.SessionID == row.ID }) {
			continue
		}
		if reads++; reads > maxGateReads {
			break
		}
		summary, err := p.host.workflowSummary(ctx, row.ID)
		if err != nil {
			complete = false
			continue
		}
		human := summary.humanGates()
		if len(human) == 0 {
			continue
		}
		if gates == nil {
			gates, p.waiting = make(map[string]PendingGate), make(map[string]*WorkflowSummary)
		}
		gates[row.ID] = PendingGate{ID: human[0].ID, Title: human[0].Title, More: len(human) - 1}
		p.waiting[row.ID] = summary
	}
	return gates, complete
}

// humanGates are the gates only a person decides. The others are Core's to settle.
func (s *WorkflowSummary) humanGates() []WorkflowGateSummary {
	if s == nil {
		return nil
	}
	var out []WorkflowGateSummary
	for _, gate := range s.PendingGates {
		if gate.Type == "human" {
			out = append(out, gate)
		}
	}
	return out
}

// ApproveGate approves one human gate of a thread in the state the last Read showed, and starts the
// thread again when Core reports no human gate left: Core leaves it stopped at the gate. The run takes
// policy and limits from run and keeps the thread's own agent, model and delegation. An error means
// nothing was approved.
func (p *Project) ApproveGate(ctx context.Context, sessionID, gateID string, run AgentConfig) (GateApproval, error) {
	shown := p.waiting[sessionID]
	if !slices.ContainsFunc(shown.humanGates(), func(gate WorkflowGateSummary) bool { return gate.ID == gateID }) {
		return GateApproval{}, ErrGateNotShown
	}
	if !validPolicy(run.Policy) {
		return GateApproval{}, ErrInvalidPolicy
	}
	if err := p.attach(ctx, true); err != nil {
		return GateApproval{}, err
	}
	after, err := p.host.approveWorkflowGate(ctx, sessionID, gateID, *shown)
	if err != nil {
		return GateApproval{}, err
	}
	if len(after.humanGates()) > 0 {
		return GateApproval{}, nil
	}
	// The approval stands: a window that closes now must not leave the thread stopped behind it.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), gateStartTimeout)
	defer cancel()
	if err := p.startAgain(ctx, sessionID, run); err != nil {
		return GateApproval{StartError: err.Error()}, nil
	}
	return GateApproval{Started: true}, nil
}

func (p *Project) startAgain(ctx context.Context, sessionID string, run AgentConfig) error {
	row, err := p.host.sessionRow(ctx, sessionID)
	if err != nil {
		return err
	}
	run.Delegation = row.Delegation
	req, err := startIntentRequest(sessionID, "", run)
	if err != nil {
		return err
	}
	_, err = p.host.start(ctx, req)
	return err
}

// UpdateSessionUI writes the title, pin or archive state of one of the project's threads.
func (p *Project) UpdateSessionUI(ctx context.Context, sessionID string, patch SessionUIPatch) (SessionPresentationResult, error) {
	if err := p.attach(ctx, true); err != nil {
		return SessionPresentationResult{}, err
	}
	p.r.presentationMu.Lock()
	defer p.r.presentationMu.Unlock()
	return p.host.updateSessionUI(ctx, sessionID, patch)
}

// CancelSubtree stops one of the project's threads, as Runtime.CancelSubtree does in the open project.
func (p *Project) CancelSubtree(ctx context.Context, sessionID string) (StopOutcome, error) {
	// Only a live daemon can own the run. Quiesce permits attaching to an existing
	// workspace and stopping its runs, never ensuring a replacement daemon.
	if err := p.attach(ctx, false); err != nil {
		return StopOutcome{}, err
	}
	return p.host.cancelSubtree(ctx, sessionID)
}

// runStep reads what a run is on from its newest rows: the last tool call that has no result yet, or
// that ended without anything after it.
func (h *hostAdapter) runStep(ctx context.Context, sessionID string) (RunStep, error) {
	if h.apiMinor < 11 || h.supported(hostapi.CapMessageViews) != nil {
		return RunStep{}, nil
	}
	page, err := h.client.MessageViews(ctx, hostapi.MessageViewsRequest{Scope: h.client.Session(sessionID), Limit: 8})
	if err != nil {
		return RunStep{}, err
	}
	done := make(map[string]bool)
	for _, m := range slices.Backward(page.Messages) {
		switch {
		case m.Kind == hostapi.MessageKindToolResult:
			done[m.ToolCallID] = true
		case len(m.ToolCalls) > 0:
			call := m.ToolCalls[len(m.ToolCalls)-1]
			// Calls run in order: the first one without a result is the one that is running.
			for _, c := range m.ToolCalls {
				if !done[c.ID] {
					call = c
					break
				}
			}
			return RunStep{Tool: call.Name, Target: call.Target}, nil
		default:
			return RunStep{}, nil
		}
	}
	return RunStep{}, nil
}

// attach makes p.host the Host client of the folder p.path leads to, in the daemon that runs now.
func (p *Project) attach(ctx context.Context, asked bool) error {
	connect := p.r.daemon.live
	if asked {
		connect = p.r.daemon.client
	}
	control, endpoint, err := connect(ctx)
	if err != nil {
		return err
	}
	if p.attachment.ServerInstanceID != endpoint.ServerInstanceID {
		// What an earlier daemon had attached ended with it.
		p.host, p.lost, p.attachment = nil, nil, daemonAttachment{ServerInstanceID: endpoint.ServerInstanceID}
	}
	if p.host != nil {
		if sameDirectory(p.path, p.root) {
			return nil
		}
		p.release(ctx) // the path leads to another folder now, or to none
	}
	// Looked at here, so a folder that is gone does not cost the daemon a receipt at every read.
	info, err := os.Stat(p.path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("workspace path is not a directory")
	}
	// An open that has begun is left to end: cut off, it would only have to start over.
	ctx = context.WithoutCancel(ctx)
	view, err := p.settleLost(ctx, control)
	if err == nil && view.AttachmentID == "" {
		command := newCommandMeta(control, "project-open")
		view, err = control.WorkspaceOpen(hostclient.WithCommand(ctx, command), hostapi.WorkspaceOpenRequest{Path: p.path})
		if e, ok := hostapi.AsError(err); ok && e.Retry == hostapi.RetryAfterReconcile {
			p.lost = &command
		}
	}
	if err != nil {
		return err
	}
	p.hold(view)
	if p.host, err = openDaemonHostAdapter(ctx, p.r.daemon, view.Workspace); err != nil {
		p.release(ctx)
		return err
	}
	if !sameDirectory(p.path, p.root) {
		return p.attach(ctx, asked) // the path changed on the way
	}
	return nil
}

// settleLost finds out what became of the open whose answer was lost. Sent again under its own identity
// it answers the attachment it made; a new one would make another and leave that behind for good.
func (p *Project) settleLost(ctx context.Context, control *hostclient.Client) (hostapi.WorkspaceOpenView, error) {
	if p.lost == nil {
		return hostapi.WorkspaceOpenView{}, nil
	}
	receipt, err := control.CommandReceipt(ctx, hostapi.ReceiptRequest{CommandNamespace: p.lost.CommandNamespace, CommandID: p.lost.CommandID})
	switch {
	case isHostCode(err, hostapi.CodeNotFound), isHostCode(err, hostapi.CodeReconciliationRequired):
		// It never arrived.
	case err != nil:
		return hostapi.WorkspaceOpenView{}, err
	case receipt.Phase == hostapi.PhaseAdmitted:
		return hostapi.WorkspaceOpenView{}, errors.New("the project is still being opened")
	case receipt.Outcome == hostapi.OutcomeSucceeded:
		view, err := control.WorkspaceOpen(hostclient.WithCommand(ctx, *p.lost), hostapi.WorkspaceOpenRequest{Path: p.path})
		if err == nil || isHostCode(err, hostapi.CodeOutcomeUnknown) {
			p.lost = nil
		}
		return view, err
	}
	// Refused, or it failed: neither leaves an attachment.
	p.lost = nil
	return hostapi.WorkspaceOpenView{}, nil
}

func (p *Project) hold(view hostapi.WorkspaceOpenView) {
	p.state, p.stateRevision, p.waiting = ProjectState{}, "", nil
	p.root = view.Workspace.Path
	p.attachment.WorkspaceID, p.attachment.AttachmentID, p.attachment.DBIncarnation = view.Workspace.WorkspaceID, view.AttachmentID, view.DBIncarnation
}

func (p *Project) release(ctx context.Context) {
	p.r.releaseAttachment(ctx, p.attachment, p.attachment.ServerInstanceID)
	p.host = nil
	p.hold(hostapi.WorkspaceOpenView{})
}

// Release lets the project go within ReleaseTimeout. What runs there keeps running.
func (p *Project) Release() {
	ctx, cancel := context.WithTimeout(context.Background(), ReleaseTimeout)
	defer cancel()
	control, endpoint, err := p.r.daemon.live(ctx)
	if err != nil || endpoint.ServerInstanceID != p.attachment.ServerInstanceID {
		return // the daemon that held it is gone
	}
	if view, err := p.settleLost(ctx, control); err == nil && view.AttachmentID != "" {
		p.hold(view)
	}
	p.release(ctx)
}

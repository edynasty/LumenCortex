package backend

import (
	"context"
	"encoding/json"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// Host API 1.7 consumers (DESK-W3-SubWP3, DT-08). Every binding here is one call to the bound
// workspace's daemon: the request names the workspace or session scope and the attachment, a durable
// command carries a fresh caller-chosen identity, and a Host error is returned unchanged (never retried
// under a new identity, never rewritten). Desktop keeps no copy of the state these methods change.

// v17Host is the open workspace's daemon adapter and its attachment ID.
func (r *Runtime) v17Host() (*hostAdapter, string, error) {
	h, att, err := r.daemonHost()
	if err != nil {
		return nil, "", err
	}
	return h, att.AttachmentID, nil
}

// v17Scope is the workspace scope for "" and the session scope otherwise. The two stay distinct: a
// session-scoped Git write acts on that session's checkout, a workspace one on the main checkout.
func v17Scope(h *hostAdapter, sessionID string) hostapi.Scope {
	if sessionID == "" {
		return h.client.Workspace()
	}
	return h.client.Session(sessionID)
}

// ---- Domain A: Git writes (git.stage/unstage/revert/commit/push) ----

// gitActionResult is the bridge answer to an accepted Git write. Host API 1.7 answers only whether the
// action completed; it does not return git's own output, so Output stays empty.
func gitActionResult(hostapi.GitActionView) GitActionResult { return GitActionResult{} }

func (r *Runtime) gitStage(ctx context.Context, sessionID, path string) (GitActionResult, error) {
	h, att, err := r.v17Host()
	if err != nil {
		return GitActionResult{}, err
	}
	view, _, err := h.client.GitStage(ctx, h.command("git-stage"), hostapi.GitStageRequest{Scope: v17Scope(h, sessionID), AttachmentID: att, Path: path})
	if err != nil {
		return GitActionResult{}, err
	}
	return gitActionResult(view), nil
}

func (r *Runtime) gitUnstage(ctx context.Context, sessionID, path string) (GitActionResult, error) {
	h, att, err := r.v17Host()
	if err != nil {
		return GitActionResult{}, err
	}
	view, _, err := h.client.GitUnstage(ctx, h.command("git-unstage"), hostapi.GitUnstageRequest{Scope: v17Scope(h, sessionID), AttachmentID: att, Path: path})
	if err != nil {
		return GitActionResult{}, err
	}
	return gitActionResult(view), nil
}

func (r *Runtime) gitRevert(ctx context.Context, sessionID, path string) (GitActionResult, error) {
	h, att, err := r.v17Host()
	if err != nil {
		return GitActionResult{}, err
	}
	view, _, err := h.client.GitRevert(ctx, h.command("git-revert"), hostapi.GitRevertRequest{Scope: v17Scope(h, sessionID), AttachmentID: att, Path: path})
	if err != nil {
		return GitActionResult{}, err
	}
	return gitActionResult(view), nil
}

func (r *Runtime) gitCommit(ctx context.Context, sessionID, message string) (GitActionResult, error) {
	h, att, err := r.v17Host()
	if err != nil {
		return GitActionResult{}, err
	}
	view, _, err := h.client.GitCommit(ctx, h.command("git-commit"), hostapi.GitCommitRequest{Scope: v17Scope(h, sessionID), AttachmentID: att, Message: message})
	if err != nil {
		return GitActionResult{}, err
	}
	return gitActionResult(view), nil
}

func (r *Runtime) gitPush(ctx context.Context, sessionID string) (GitActionResult, error) {
	h, att, err := r.v17Host()
	if err != nil {
		return GitActionResult{}, err
	}
	view, _, err := h.client.GitPush(ctx, h.command("git-push"), hostapi.GitPushRequest{Scope: v17Scope(h, sessionID), AttachmentID: att})
	if err != nil {
		return GitActionResult{}, err
	}
	return gitActionResult(view), nil
}

// GitStage stages path in the main checkout.
func (r *Runtime) GitStage(ctx context.Context, path string) (GitActionResult, error) {
	return r.gitStage(ctx, "", path)
}

// GitUnstage unstages path in the main checkout.
func (r *Runtime) GitUnstage(ctx context.Context, path string) (GitActionResult, error) {
	return r.gitUnstage(ctx, "", path)
}

// GitRevert discards path's changes in the main checkout.
func (r *Runtime) GitRevert(ctx context.Context, path string) (GitActionResult, error) {
	return r.gitRevert(ctx, "", path)
}

// GitCommit commits the main checkout's index.
func (r *Runtime) GitCommit(ctx context.Context, message string) (GitActionResult, error) {
	return r.gitCommit(ctx, "", message)
}

// GitPush pushes the main checkout's branch.
func (r *Runtime) GitPush(ctx context.Context) (GitActionResult, error) {
	return r.gitPush(ctx, "")
}

// SessionGitStage stages path in the session's checkout.
func (r *Runtime) SessionGitStage(ctx context.Context, sessionID, path string) (GitActionResult, error) {
	if sessionID == "" {
		return GitActionResult{}, hostapi.NewError(hostapi.CodeInvalidArgument, "a session is required")
	}
	return r.gitStage(ctx, sessionID, path)
}

// SessionGitUnstage unstages path in the session's checkout.
func (r *Runtime) SessionGitUnstage(ctx context.Context, sessionID, path string) (GitActionResult, error) {
	if sessionID == "" {
		return GitActionResult{}, hostapi.NewError(hostapi.CodeInvalidArgument, "a session is required")
	}
	return r.gitUnstage(ctx, sessionID, path)
}

// SessionGitRevert discards path's changes in the session's checkout.
func (r *Runtime) SessionGitRevert(ctx context.Context, sessionID, path string) (GitActionResult, error) {
	if sessionID == "" {
		return GitActionResult{}, hostapi.NewError(hostapi.CodeInvalidArgument, "a session is required")
	}
	return r.gitRevert(ctx, sessionID, path)
}

// SessionGitCommit commits the session checkout's index.
func (r *Runtime) SessionGitCommit(ctx context.Context, sessionID, message string) (GitActionResult, error) {
	if sessionID == "" {
		return GitActionResult{}, hostapi.NewError(hostapi.CodeInvalidArgument, "a session is required")
	}
	return r.gitCommit(ctx, sessionID, message)
}

// SessionGitPush pushes the session checkout's branch.
func (r *Runtime) SessionGitPush(ctx context.Context, sessionID string) (GitActionResult, error) {
	if sessionID == "" {
		return GitActionResult{}, hostapi.NewError(hostapi.CodeInvalidArgument, "a session is required")
	}
	return r.gitPush(ctx, sessionID)
}

// ---- Domain C: task state, thread, checks, checkpoints, effective prompt ----

// ThreadNote is one thread note as the Host projects it: the note, each cite's freshness against the
// main checkout, and whether the note is stale (ADR-0010 D3, D4).
type ThreadNote = hostapi.TaskThreadNote

func (r *Runtime) editTaskState(ctx context.Context, sessionID string, req hostapi.TaskStateEditRequest) (TaskContextView, error) {
	h, att, err := r.v17Host()
	if err != nil {
		return TaskContextView{}, err
	}
	req.Scope, req.AttachmentID = h.client.Session(sessionID), att
	view, _, err := h.client.TaskStateEdit(ctx, h.command("task-edit"), req)
	if err != nil {
		return TaskContextView{}, err
	}
	return taskContextFromEdit(view), nil
}

// SetTaskBrief queues a brief edit; "" restores the goal. A running loop applies it at its next step.
func (r *Runtime) SetTaskBrief(ctx context.Context, sessionID, brief string) (TaskContextView, error) {
	return r.editTaskState(ctx, sessionID, hostapi.TaskStateEditRequest{Brief: &brief})
}

// EditTaskReference queues a reference edit.
func (r *Runtime) EditTaskReference(ctx context.Context, sessionID string, edit TaskReferenceEdit) (TaskContextView, error) {
	return r.editTaskState(ctx, sessionID, hostapi.TaskStateEditRequest{Reference: &hostapi.TaskReferenceEdit{
		Kind: edit.Kind, Target: edit.Target, State: edit.State, Note: edit.Note,
	}})
}

// EditTaskNote queues a note edit as the user; a running loop applies it at its next step.
func (r *Runtime) EditTaskNote(ctx context.Context, sessionID string, edit TaskNoteEdit) (TaskContextView, error) {
	return r.editTaskState(ctx, sessionID, hostapi.TaskStateEditRequest{Note: &hostapi.TaskNoteEdit{
		ID: edit.ID, Text: edit.Text, Remove: edit.Remove,
	}})
}

// ThreadNotes returns the thread's notes with each cite's freshness. Stale notes are flagged, never
// hidden; the slice is never nil.
func (r *Runtime) ThreadNotes(ctx context.Context, sessionID string) ([]ThreadNote, error) {
	h, att, err := r.v17Host()
	if err != nil {
		return nil, err
	}
	view, err := h.client.TaskThreadNotes(ctx, hostapi.TaskThreadNotesRequest{Scope: h.client.Session(sessionID), AttachmentID: att})
	if err != nil {
		return nil, err
	}
	if view.Notes == nil {
		return []ThreadNote{}, nil
	}
	return view.Notes, nil
}

// ResolveThread sets the thread's resolution (open, done or dropped). The actor is the authenticated
// daemon principal: Desktop names none of its own (M-11).
func (r *Runtime) ResolveThread(ctx context.Context, sessionID, state string) (TaskContextView, error) {
	h, att, err := r.v17Host()
	if err != nil {
		return TaskContextView{}, err
	}
	view, _, err := h.client.TaskThreadResolve(ctx, h.command("thread-resolve"), hostapi.TaskThreadResolveRequest{Scope: h.client.Session(sessionID), AttachmentID: att, State: state})
	if err != nil {
		return TaskContextView{}, err
	}
	return taskContextFromEdit(view), nil
}

// ResetContext starts later requests after the current transcript. Core refuses while a run holds the
// session.
func (r *Runtime) ResetContext(ctx context.Context, sessionID string) (TaskContextView, error) {
	h, att, err := r.v17Host()
	if err != nil {
		return TaskContextView{}, err
	}
	view, _, err := h.client.TaskContextReset(ctx, h.command("context-reset"), hostapi.TaskContextResetRequest{Scope: h.client.Session(sessionID), AttachmentID: att})
	if err != nil {
		return TaskContextView{}, err
	}
	return taskContextFromEdit(view), nil
}

// CheckResult is one stored check result: provenance "runtime" or "human:<id>".
type CheckResult = lcx.CheckResult

// CheckArtifact is a check's log or the diff a non-passing result covers, as text the Host already made
// valid UTF-8.
type CheckArtifact = hostapi.ChecksArtifactGetView

// defaultCheckResultsLimit is the page a limit of 0 reads: Core's cap.
const defaultCheckResultsLimit = 200

// CheckResults pages the session's results newest first; beforeSeq -1 is the newest page. The Host
// validates beforeSeq (>= -1) and limit (1..200); 0 reads the largest page.
func (r *Runtime) CheckResults(ctx context.Context, sessionID string, beforeSeq int64, limit int) ([]CheckResult, error) {
	if limit <= 0 {
		limit = defaultCheckResultsLimit
	}
	h, att, err := r.v17Host()
	if err != nil {
		return nil, err
	}
	view, err := h.client.ChecksResultsList(ctx, hostapi.ChecksResultsListRequest{Scope: h.client.Session(sessionID), AttachmentID: att, BeforeSeq: beforeSeq, Limit: limit})
	if err != nil {
		return nil, err
	}
	out := make([]CheckResult, 0, len(view.Results))
	for i := range view.Results {
		out = append(out, *checkResultFromHost(&view.Results[i]))
	}
	return out, nil
}

// CheckArtifact reads one artifact of the session.
func (r *Runtime) CheckArtifact(ctx context.Context, sessionID, hash string) (CheckArtifact, error) {
	h, att, err := r.v17Host()
	if err != nil {
		return CheckArtifact{}, err
	}
	return h.client.ChecksArtifactGet(ctx, hostapi.ChecksArtifactGetRequest{Scope: h.client.Session(sessionID), AttachmentID: att, Hash: hash})
}

// SessionCheckpoint is one durable checkpoint of a session with its typed detail.
type SessionCheckpoint = hostapi.SessionCheckpointView

// SessionCheckpoints lists the session's newest checkpoints.
func (r *Runtime) SessionCheckpoints(ctx context.Context, sessionID string, limit int) ([]SessionCheckpoint, error) {
	h, att, err := r.v17Host()
	if err != nil {
		return nil, err
	}
	view, err := h.client.SessionCheckpointsList(ctx, hostapi.SessionCheckpointsListRequest{Scope: h.client.Session(sessionID), AttachmentID: att, Limit: limit})
	if err != nil {
		return nil, err
	}
	if view.Checkpoints == nil {
		return []SessionCheckpoint{}, nil
	}
	return view.Checkpoints, nil
}

// EffectivePrompt is Core's description of the prompt a run would send: its layers with their
// provenance and the tools its step could offer. Workspace is the open project's path (the page keys its
// drafts by it); Desktop displays the rest as it is and never assembles a prompt of its own.
type EffectivePrompt struct {
	Workspace      string                         `json:"workspace"`
	Trusted        bool                           `json:"trusted"`
	Agent          string                         `json:"agent"`
	Policy         string                         `json:"policy"`
	Delegation     string                         `json:"delegation"`
	Layers         []PromptLayer                  `json:"layers"`
	Tools          []PromptTool                   `json:"tools"`
	LastProjection *hostapi.AgentPromptProjection `json:"lastProjection,omitempty"`
	Warnings       []string                       `json:"warnings,omitempty"`
}

// PromptLayer is one piece of that prompt (a file, the skills block, the agent's instructions).
type PromptLayer = hostapi.AgentPromptLayer

// PromptTool is one tool the run's step could offer, with the filter that withholds it.
type PromptTool = hostapi.AgentPromptTool

// EffectivePromptRequest selects the run to describe. It carries the host's grant only: Core narrows it
// by the agent's ceilings, exactly as at a Start, so the page cannot show a prompt the run would not send.
type EffectivePromptRequest struct {
	// SessionID is the open session, "" for a first run in the workspace.
	SessionID   string `json:"sessionId,omitempty"`
	Agent       string `json:"agent,omitempty"`
	Policy      string `json:"policy,omitempty"`
	Delegation  string `json:"delegation,omitempty"`
	Interactive bool   `json:"interactive,omitempty"`
}

// EffectivePrompt reads the prompt Core would assemble for req. agent.effectivePrompt is a query: no run
// starts and nothing is written.
func (r *Runtime) EffectivePrompt(ctx context.Context, req EffectivePromptRequest) (EffectivePrompt, error) {
	h, att, err := r.v17Host()
	if err != nil {
		return EffectivePrompt{}, err
	}
	view, err := h.client.AgentEffectivePrompt(ctx, hostapi.AgentEffectivePromptRequest{
		Scope: v17Scope(h, req.SessionID), AttachmentID: att, Agent: req.Agent,
		Policy: hostapi.Policy(req.Policy), Delegation: req.Delegation, Interactive: req.Interactive,
	})
	if err != nil {
		return EffectivePrompt{}, err
	}
	r.mu.RLock()
	workspace := r.workspace
	r.mu.RUnlock()
	out := EffectivePrompt{Workspace: workspace, Trusted: view.Trusted, Agent: view.Agent, Policy: view.Policy, Delegation: view.Delegation,
		Layers: view.Layers, Tools: view.Tools, LastProjection: view.LastProjection, Warnings: view.Warnings}
	if out.Layers == nil {
		out.Layers = []PromptLayer{}
	}
	if out.Tools == nil {
		out.Tools = []PromptTool{}
	}
	return out, nil
}

// ---- Domain D/E: hub, proposed task, shell, write leases ----

// ConfigureHub seeds the root's task DAG. Assignment and dependencies are fixed here; Core owns the rest
// of the task lifecycle.
func (r *Runtime) ConfigureHub(ctx context.Context, id string, specs []HubTaskSpec) error {
	h, att, err := r.v17Host()
	if err != nil {
		return err
	}
	if specs == nil {
		specs = []HubTaskSpec{}
	}
	_, _, err = h.client.HubConfigure(ctx, h.command("hub-configure"), hostapi.HubConfigureRequest{Scope: h.client.Session(id), AttachmentID: att, Specs: specs})
	return err
}

// ControlHub routes one Hub command to Core (hub.control). The UI's CommandID is the durable command
// identity, so a resent command returns the first outcome instead of a second effect. Core refuses a
// direct start or retry of a child (child_requires_parent) and every Hub retry (retry_in_thread) before
// anything is journalled; a refusal, and Core's pending/unrecorded journal answers, come back as an
// outcome with a nil error. A run the command starts belongs to the daemon and outlives the call.
func (r *Runtime) ControlHub(ctx context.Context, command HubCommand) (HubCommandOutcome, error) {
	h, att, err := r.v17Host()
	if err != nil {
		return HubCommandOutcome{}, err
	}
	req := hostapi.HubControlRequest{Scope: h.client.Session(command.SessionID), AttachmentID: att, Verb: command.Verb,
		RunID: command.RunID, ExpectedRevision: command.ExpectedRevision}
	if len(command.Args) != 0 && string(command.Args) != "null" {
		var args hostapi.HubControlArgs
		if err := json.Unmarshal(command.Args, &args); err != nil {
			return HubCommandOutcome{}, hostapi.NewError(hostapi.CodeInvalidArgument, "invalid Hub command arguments")
		}
		req.Args = &args
	}
	meta := h.command("hub-control")
	if command.CommandID != "" {
		meta.CommandID = command.CommandID
	}
	view, _, err := h.client.HubControl(ctx, meta, req)
	if err != nil {
		return HubCommandOutcome{}, err
	}
	agent, err := hubViewAgent(view.Agent)
	if err != nil {
		return HubCommandOutcome{}, err
	}
	return HubCommandOutcome{Status: view.Status, Verb: view.Verb, CommandID: view.CommandID, Code: view.Code, Error: view.Error,
		Note: view.Note, Target: view.Target, Duplicate: view.Duplicate, Agent: agent,
		ExpectedRevision: view.ExpectedRevision, Revision: view.Revision}, nil
}

// SendWorkerMessage posts one root-scoped message to a worker. The message is data: it grants no
// authority and carries no verification result.
func (r *Runtime) SendWorkerMessage(ctx context.Context, root, recipient, id, body string) (WorkerMessage, error) {
	h, att, err := r.v17Host()
	if err != nil {
		return WorkerMessage{}, err
	}
	view, _, err := h.client.HubMessagesSend(ctx, h.command("hub-message"), hostapi.HubMessagesSendRequest{Scope: h.client.Session(root), AttachmentID: att, Recipient: recipient, ID: id, Body: body})
	if err != nil {
		return WorkerMessage{}, err
	}
	m := view.Message
	return WorkerMessage{RootID: root, Seq: m.Seq, SenderID: m.SenderID, RecipientID: m.RecipientID, ID: m.ID, Body: m.Body,
		CreatedAt: m.CreatedAt, ReceivedAt: m.ReceivedAt, Withdrawn: m.Withdrawn, Delivery: m.Delivery, DeliveredSeq: m.DeliveredSeq,
		DeliveredRun: m.DeliveredRun, DeliveredAt: m.DeliveredAt, AckedAt: m.AckedAt, Attempts: m.Attempts}, nil
}

// ExecutionTask is a started execution task (ADR-0006 D4): the child session, its runtime and base.
type ExecutionTask struct {
	SessionID       string         `json:"sessionId"`
	ParentSessionID string         `json:"parentSessionId"`
	TaskID          string         `json:"taskId,omitempty"`
	Base            string         `json:"base"`
	Runtime         SessionRuntime `json:"runtime"`
	Status          string         `json:"status"`
}

// StartProposedTask starts exactly the parent's proposed task taskID, as the user's approval. Core holds
// the parent's run lock and refuses an unknown or already started proposal, a workspace without a commit
// and a parent at its child limit.
func (r *Runtime) StartProposedTask(ctx context.Context, parentID, taskID string) (ExecutionTask, error) {
	h, att, err := r.v17Host()
	if err != nil {
		return ExecutionTask{}, err
	}
	view, _, err := h.client.TaskProposedStart(ctx, h.command("task-start"), hostapi.TaskProposedStartRequest{Scope: h.client.Session(parentID), AttachmentID: att, TaskID: taskID})
	if err != nil {
		return ExecutionTask{}, err
	}
	return ExecutionTask{SessionID: view.SessionID, ParentSessionID: view.ParentSessionID, TaskID: view.TaskID, Base: view.Base,
		Runtime: SessionRuntime{Kind: view.Runtime.Kind, Branch: view.Runtime.Branch}, Status: view.Status}, nil
}

// RunShell runs one user command in the session's checkout (execution.runShell, on the long execution
// transport). The Host returns each stream as bounded text.
func (r *Runtime) RunShell(ctx context.Context, sessionID, command string) (ShellResult, error) {
	h, att, err := r.v17Host()
	if err != nil {
		return ShellResult{}, err
	}
	view, _, err := h.client.ExecutionRunShell(ctx, h.command("run-shell"), hostapi.ExecutionRunShellRequest{Scope: h.client.Session(sessionID), AttachmentID: att, Command: command})
	if err != nil {
		return ShellResult{}, err
	}
	return ShellResult{Command: command, ExitCode: view.ExitCode, StartedAt: view.StartedAt, DurationMS: view.DurationMS,
		Stdout: shellStream(view.Stdout), Stderr: shellStream(view.Stderr), Cancelled: view.Cancelled}, nil
}

// ShellResult is one finished user command: its exit code, timing and both streams as bounded text.
type ShellResult struct {
	Command    string      `json:"command"`
	ExitCode   int         `json:"exitCode"`
	StartedAt  time.Time   `json:"startedAt"`
	DurationMS int64       `json:"durationMs"`
	Stdout     ShellStream `json:"stdout"`
	Stderr     ShellStream `json:"stderr"`
	Cancelled  bool        `json:"cancelled"`
}

// ShellStream is one stream of a shell command: the text the Host kept, the total size and whether the
// text was cut.
type ShellStream = hostapi.ExecutionShellStreamView

func shellStream(v *hostapi.ExecutionShellStreamView) ShellStream {
	if v == nil {
		return ShellStream{}
	}
	return *v
}

// WriteLease is one active write lease of the workspace.
type WriteLease = hostapi.FilesWriteLeaseView

// WriteLeases lists the active leases of the workspace, expired ones already dropped.
func (r *Runtime) WriteLeases(ctx context.Context) ([]WriteLease, error) {
	h, att, err := r.v17Host()
	if err != nil {
		return nil, err
	}
	view, err := h.client.FilesWriteLeasesList(ctx, hostapi.FilesWriteLeasesListRequest{Scope: h.client.Workspace(), AttachmentID: att})
	if err != nil {
		return nil, err
	}
	if view.Leases == nil {
		return []WriteLease{}, nil
	}
	return view.Leases, nil
}

// ---- Domain F: skills ----

// daemonSkillScope translates the UI's "project" skill scope to Core 1.7's wire value "workspace"
// (host/v17_shell_skills.go validV17E accepts only "workspace" or "global").
func daemonSkillScope(scope string) string {
	if scope == "project" {
		return "workspace"
	}
	return scope
}

// SaveSkill writes one skill (global or project scope) through the bound workspace; Desktop writes no
// skill file itself.
func (r *Runtime) SaveSkill(scope, id, content string) error {
	h, att, err := r.v17Host()
	if err != nil {
		return err
	}
	_, _, err = h.client.SkillsSave(context.Background(), h.command("skill-save"), hostapi.SkillsSaveRequest{Scope: h.client.Workspace(), AttachmentID: att, SkillScope: daemonSkillScope(scope), ID: id, Content: content})
	return err
}

// DeleteSkill removes one skill through the bound workspace.
func (r *Runtime) DeleteSkill(scope, id string) error {
	h, att, err := r.v17Host()
	if err != nil {
		return err
	}
	_, _, err = h.client.SkillsDelete(context.Background(), h.command("skill-delete"), hostapi.SkillsDeleteRequest{Scope: h.client.Workspace(), AttachmentID: att, SkillScope: daemonSkillScope(scope), ID: id})
	return err
}

// SetSkillEnabled enables or disables one skill through the bound workspace.
func (r *Runtime) SetSkillEnabled(scope, id string, enabled bool) error {
	h, att, err := r.v17Host()
	if err != nil {
		return err
	}
	_, _, err = h.client.SkillsSetEnabled(context.Background(), h.command("skill-enable"), hostapi.SkillsSetEnabledRequest{Scope: h.client.Workspace(), AttachmentID: att, SkillScope: daemonSkillScope(scope), ID: id, Enabled: enabled})
	return err
}

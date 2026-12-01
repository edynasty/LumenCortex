package host

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

// ---- handshake and workspace ----

func handleHandshake(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	var req hostapi.HandshakeRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	major, _, err := hostapi.ParseVersion(req.HostAPI)
	if err != nil {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "hostApi must be <major>.<minor>")
	}
	if major != hostapi.APIMajor {
		return nil, hostapi.NewError(hostapi.CodeVersionIncompatible,
			fmt.Sprintf("this server speaks Host API %s; a %d.x client is not supported", hostapi.APIVersion, major))
	}
	caps := h.capabilities()
	byName := make(map[string]hostapi.CapabilityStatus, len(caps))
	for _, c := range caps {
		byName[c.Name] = c
	}
	var unsupported, denied []string
	for _, name := range req.RequiredCapabilities {
		c, ok := byName[name]
		switch {
		case !ok || !c.Supported || !c.Available:
			unsupported = append(unsupported, name)
		case !c.Permitted:
			denied = append(denied, name)
		}
	}
	if len(unsupported) > 0 {
		return nil, hostapi.NewError(hostapi.CodeNotSupported, "required capabilities are not supported").
			WithDetails(map[string][]string{"capabilities": unsupported})
	}
	if len(denied) > 0 {
		return nil, hostapi.NewError(hostapi.CodePermissionDenied, "required capabilities are not granted").
			WithDetails(map[string][]string{"capabilities": denied})
	}
	ws, err := h.workspaceView()
	if err != nil {
		return nil, err
	}
	return hostapi.HandshakeResponse{
		HostAPI: hostapi.APIVersion, WireProtocol: "", ProductVersion: h.product, Transport: hostapi.TransportEmbedded,
		ServerInstanceID: h.instanceID, CommandNamespace: h.receipts.current(), Workspace: ws, Capabilities: caps,
	}, nil
}

// capabilities is the handshake's capability list: every implemented capability (supported, available,
// permitted per grant) followed by every defined but unimplemented one (unsupported, with its phase).
func (h *Embedded) capabilities() []hostapi.CapabilityStatus {
	var out []hostapi.CapabilityStatus
	for _, name := range hostapi.SupportedCapabilities() {
		c := hostapi.CapabilityStatus{Name: name, Supported: true, Available: true, Permitted: h.permitted(name)}
		if !c.Permitted {
			c.Reason = "not granted to this client"
		}
		out = append(out, c)
	}
	unsupported := hostapi.UnsupportedCapabilities()
	names := make([]string, 0, len(unsupported))
	for name := range unsupported {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		out = append(out, hostapi.CapabilityStatus{Name: name, Reason: unsupported[name]})
	}
	return out
}

func (h *Embedded) workspaceView() (hostapi.WorkspaceView, error) {
	// Trust is read now, as a Start does (ADR-0013); a configuration that does not load is untrusted, so
	// the view never claims more than Core would grant.
	cfg, err := config.Load(h.workspacePath)
	trusted := err == nil && cfg.Effective().Trusted
	return hostapi.WorkspaceView{
		WorkspaceID: h.workspaceID, Path: h.workspacePath, DisplayName: filepath.Base(h.workspacePath),
		Trusted: trusted, StateMode: string(h.engine.StateInfo().Mode),
	}, nil
}

func handleDescribeWorkspace(_ context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	var req hostapi.DescribeWorkspaceRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	return h.workspaceView()
}

// ---- sessions ----

func sessionView(info runtime.SessionInfo) hostapi.SessionView {
	v := hostapi.SessionView{
		SessionID: info.ID, Status: hostapi.SessionStatus(info.Status), CreatedAt: info.CreatedAt, UpdatedAt: info.UpdatedAt,
		Goal: info.Goal, ModelRef: info.ModelRef, AgentID: info.Agent, Final: info.Final, Kind: "thread",
		ErrorKind: errorKind(info.Error),
	}
	var meta map[string]json.RawMessage
	if len(info.Metadata) > 0 && json.Unmarshal(info.Metadata, &meta) == nil {
		if _, ok := meta[session.MetadataKeySubagent]; ok {
			v.Kind = "child"
		} else if _, ok := meta[session.MetadataKeyPurpose]; ok {
			v.Kind = "maintenance"
		}
		var ui runtime.SessionUIState
		if rawUI, ok := meta["ui"]; ok && json.Unmarshal(rawUI, &ui) == nil {
			v.Title, v.Pinned, v.Archived = ui.Title, ui.Pinned, ui.Archived
		}
	}
	return v
}

func errorKind(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var e struct {
		Kind string `json:"kind"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return ""
	}
	return e.Kind
}

func handleCreateSession(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	var req hostapi.CreateSessionRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.Goal) == "" {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "goal is required")
	}
	handle, err := h.engine.NewSession(ctx, runtime.SessionOptions{Goal: req.Goal, Input: req.Input})
	if err != nil {
		return nil, err
	}
	_, info, err := h.engine.Session(ctx, handle.ID)
	if err != nil {
		return nil, err
	}
	return sessionView(info), nil
}

// Session page tokens are opaque positions ("p" + offset); a page is not a snapshot.
func pageToken(offset int) string {
	return base64.RawURLEncoding.EncodeToString([]byte("p" + strconv.Itoa(offset)))
}

func parsePageToken(tok string) (int, error) {
	if tok == "" {
		return 0, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(tok)
	if err != nil || len(raw) < 2 || raw[0] != 'p' {
		return 0, hostapi.NewError(hostapi.CodeInvalidArgument, "pageToken is not a token of this server")
	}
	n, err := strconv.Atoi(string(raw[1:]))
	if err != nil || n < 0 {
		return 0, hostapi.NewError(hostapi.CodeInvalidArgument, "pageToken is not a token of this server")
	}
	return n, nil
}

func handleListSessions(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	var req hostapi.ListSessionsRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	offset, err := parsePageToken(req.PageToken)
	if err != nil {
		return nil, err
	}
	limit := hostapi.ClampLimit(req.Limit, 50)
	items, err := h.engine.ListSessions(ctx, limit+1, offset)
	if err != nil {
		return nil, err
	}
	page := hostapi.SessionPage{Sessions: make([]hostapi.SessionView, 0, min(len(items), limit))}
	for i, info := range items {
		if i == limit {
			page.NextPageToken = pageToken(offset + limit)
			break
		}
		page.Sessions = append(page.Sessions, sessionView(info))
	}
	return page, nil
}

func handleGetSession(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	var req hostapi.GetSessionRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	_, info, err := h.engine.Session(ctx, req.Scope.SessionID)
	if err != nil {
		return nil, err
	}
	return sessionView(info), nil
}

func handleMessages(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	var req hostapi.MessagesRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	if req.Before < 0 {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "before must not be negative")
	}
	// Core pages from the newest row with a negative bound; the contract uses 0 (see MessagesRequest).
	before := req.Before
	if before == 0 {
		before = -1
	}
	page, err := h.engine.MessagePage(ctx, req.Scope.SessionID, before, hostapi.ClampLimit(req.Limit, 50))
	if err != nil {
		return nil, err
	}
	return boundMessages(page), nil
}

// boundMessages converts a Core page (oldest first) and bounds it: a message over
// MaxMessageContentBytes keeps only its size, and the page keeps its newest messages within
// MaxPageBytes, moving NextBefore to the oldest kept one so paging never skips a row.
func boundMessages(page runtime.MessagePage) hostapi.MessagePage {
	out := hostapi.MessagePage{HasMore: page.HasMore, NextBefore: max(page.NextBefore, 0), Messages: make([]hostapi.MessageView, len(page.Messages))}
	if !out.HasMore {
		out.NextBefore = 0
	}
	total := 0
	first := len(page.Messages)
	for i := len(page.Messages) - 1; i >= 0; i-- {
		m := page.Messages[i]
		v := hostapi.MessageView{Seq: m.Seq, Role: m.Role, ContentBytes: len(m.JSON), Withheld: m.Withheld}
		if len(m.JSON) > hostapi.MaxMessageContentBytes {
			v.ContentOmitted = true
		} else {
			v.Content = m.JSON
		}
		size := len(v.Content) + 128
		if total+size > hostapi.MaxPageBytes && first < len(page.Messages) {
			out.HasMore = true
			out.NextBefore = page.Messages[first].Seq
			break
		}
		total += size
		out.Messages[i] = v
		first = i
	}
	out.Messages = out.Messages[first:]
	return out
}

func handleUpdateSessionUI(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	var req hostapi.UpdateSessionUIRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	info, err := h.engine.UpdateSessionUI(ctx, req.Scope.SessionID, runtime.SessionUIPatch{Title: req.Title, Pinned: req.Pinned, Archived: req.Archived})
	if err != nil {
		return nil, err
	}
	return sessionView(info), nil
}

func handleDeleteSession(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	var req hostapi.DeleteSessionRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	opts := runtime.WorktreeCleanup{KeepBranch: req.KeepBranch}
	if req.Discard != nil {
		if req.Discard.ExpectHead == "" || req.Discard.ExpectStatusDigest == "" {
			return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "discard needs expectHead and expectStatusDigest")
		}
		opts.Discard = &runtime.WorktreeDiscard{ExpectHead: req.Discard.ExpectHead, ExpectStatusDigest: req.Discard.ExpectStatusDigest}
	}
	res, err := h.engine.DeleteSession(ctx, req.Scope.SessionID, opts)
	if err != nil {
		return nil, err
	}
	return hostapi.DeleteSessionResult{
		SessionID: res.SessionID, DeletedChildren: res.DeletedChildren, WorktreeAction: res.Worktree.Action,
		DirectoryRemoved: res.Worktree.DirectoryRemoved, BranchKept: res.Worktree.BranchKept,
		BranchDeleted: res.Worktree.BranchDeleted, Discarded: res.Worktree.Discarded,
	}, nil
}

// ---- execution ----

const maxCommandID = 128

func handleStartExecution(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	var req hostapi.StartExecutionRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	if req.CommandID == "" || len(req.CommandID) > maxCommandID {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, fmt.Sprintf("commandId must be 1-%d bytes", maxCommandID))
	}
	switch req.Policy {
	case "", hostapi.PolicyReadOnly, hostapi.PolicyWorkspace, hostapi.PolicyFull:
	default:
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "policy is not a v1 policy")
	}
	for _, name := range req.RequiredCapabilities {
		if !h.usable(name) {
			return nil, hostapi.NewError(hostapi.CodeNotSupported, "a required capability is not usable").
				WithDetails(map[string][]string{"capabilities": {name}})
		}
	}
	entry, owner, err := h.receipts.reserve(req.CommandNamespace, req.CommandID, intentOf(req))
	if err != nil {
		return nil, err
	}
	if owner {
		h.admitStart(ctx, entry, req)
	} else if err := entry.wait(ctx); err != nil {
		return nil, err
	}
	if entry.err != nil {
		return nil, entry.err
	}
	return h.receipt(ctx, req.CommandNamespace, req.CommandID, entry)
}

// admitStart runs the Start that entry reserves. The run gets a lifetime of its own, like a direct
// host's Start: the request's cancellation is honoured before admission (Call checked it), and an
// admitted run is not cancelled because the request ends. Admission itself is bounded by Core.
func (h *Embedded) admitStart(ctx context.Context, entry *receiptEntry, req hostapi.StartExecutionRequest) {
	defer close(entry.done)
	opts := runtime.AgentOptions{
		Input: req.Input, Agent: req.AgentID, ModelRef: config.ModelRef(req.ModelRef), Effort: config.Effort(req.Effort),
		Policy: string(req.Policy), Interactive: req.Interactive,
	}
	entry.sessID = req.Scope.SessionID
	_, runID, err := h.supervisor.StartRun(context.WithoutCancel(ctx), req.Scope.SessionID, opts)
	if err != nil {
		entry.err = h.mapError(err)
		return
	}
	entry.runID = runID
}

func (h *Embedded) usable(name string) bool {
	for _, c := range h.capabilities() {
		if c.Name == name {
			return c.Usable()
		}
	}
	return false
}

// receipt builds a command's receipt. Settlement is read from the session row in one read: a run
// that is the session's current run and has ended is settled with its outcome; a run that is still
// executing, or that a newer run has superseded, stays admitted with no outcome (the row holds only the
// newest run's result, and the receipt never guesses an older one).
func (h *Embedded) receipt(ctx context.Context, namespace, commandID string, e *receiptEntry) (hostapi.CommandReceipt, error) {
	r := hostapi.CommandReceipt{
		CommandNamespace: namespace, CommandID: commandID, SessionID: e.sessID, RunID: e.runID,
		Durability: hostapi.ReceiptDurabilityProcess,
	}
	if e.err != nil {
		r.Phase, r.Error = hostapi.PhaseRejected, e.err
		return r, nil
	}
	r.Phase = hostapi.PhaseAdmitted
	if active, ok := h.supervisor.ActiveRun(e.sessID); ok && active.RunID == e.runID {
		return r, nil
	}
	id, err := h.engine.RunIdentity(ctx, e.sessID)
	if errors.Is(err, session.ErrNotFound) {
		return r, nil // deleted since: the admission stands, its outcome is no longer readable here
	}
	if err != nil {
		return hostapi.CommandReceipt{}, err
	}
	if id.RunID != e.runID {
		return r, nil
	}
	switch id.Status {
	case string(hostapi.SessionCompleted):
		r.Phase, r.Outcome = hostapi.PhaseSettled, hostapi.OutcomeSucceeded
	case string(hostapi.SessionFailed):
		r.Phase, r.Outcome = hostapi.PhaseSettled, hostapi.OutcomeFailed
	case string(hostapi.SessionInterrupted):
		r.Phase = hostapi.PhaseSettled
		if errorKind(id.Error) == "cancelled" {
			r.Outcome = hostapi.OutcomeCancelled
		} else {
			// Interrupted by anything else (a crash, a lost owner): the run's effects are not known.
			r.Outcome = hostapi.OutcomeUnknown
		}
	}
	return r, nil
}

func handleCommandReceipt(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	var req hostapi.ReceiptRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	e, err := h.receipts.lookup(req.CommandNamespace, req.CommandID)
	if err != nil {
		return nil, err
	}
	if err := e.wait(ctx); err != nil {
		return nil, err
	}
	if req.Scope.SessionID != "" && req.Scope.SessionID != e.sessID {
		return nil, hostapi.NewError(hostapi.CodeNotFound, "no command with this id was received for this session")
	}
	return h.receipt(ctx, req.CommandNamespace, req.CommandID, e)
}

func handleCancelExecution(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	var req hostapi.CancelExecutionRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	sessionID := req.Scope.SessionID
	if _, _, err := h.engine.Session(ctx, sessionID); err != nil {
		return nil, err
	}
	want := req.Preconditions.RunID
	if want == "" {
		return hostapi.CancelExecutionResult{Requested: h.supervisor.Cancel(sessionID)}, nil
	}
	active, cancelled := h.supervisor.CancelRun(sessionID, want)
	if cancelled {
		return hostapi.CancelExecutionResult{Requested: true, RunID: want}, nil
	}
	if active != "" && active != want {
		return nil, hostapi.NewError(hostapi.CodeStaleEpoch, "")
	}
	// Not active here: a newer durable run makes the request stale; otherwise there is nothing to stop.
	id, err := h.engine.RunIdentity(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if id.RunID != want {
		return nil, hostapi.NewError(hostapi.CodeStaleEpoch, "")
	}
	return hostapi.CancelExecutionResult{Requested: false, RunID: want}, nil
}

func handleGetExecution(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	var req hostapi.GetExecutionRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	id, err := h.engine.RunIdentity(ctx, req.Scope.SessionID)
	if err != nil {
		return nil, err
	}
	v := hostapi.RunView{SessionID: req.Scope.SessionID, Status: hostapi.SessionStatus(id.Status), RunID: id.RunID}
	if id.Epoch > 0 {
		v.SessionEpoch = strconv.FormatInt(id.Epoch, 10)
	}
	if active, ok := h.supervisor.ActiveRun(req.Scope.SessionID); ok && active.RunID != "" && active.RunID == id.RunID {
		started := active.StartedAt
		v.ActiveHere, v.CancelRequested, v.StartedAt = true, active.CancelRequested, &started
	}
	return v, nil
}

// ---- jobs ----

func jobView(j runtime.JobInfo) hostapi.JobView {
	return hostapi.JobView{
		JobID: j.ID, SessionID: j.SessionID, RunID: j.RunID, Source: j.Source, State: hostapi.JobState(j.State),
		Command: j.Command, ExitCode: j.ExitCode, CreatedAt: j.CreatedAt, StartedAt: j.StartedAt, FinishedAt: j.FinishedAt,
		StdoutBytes: j.StdoutBytes, StderrBytes: j.StderrBytes, OutputTruncated: j.OutputTruncated,
	}
}

func handleListJobs(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	var req hostapi.ListJobsRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	q := runtime.JobQuery{SessionID: req.Scope.SessionID, Limit: hostapi.ClampLimit(req.Limit, 50)}
	for _, s := range req.States {
		if !s.Known() {
			return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "states names an unknown job state")
		}
		q.States = append(q.States, string(s))
	}
	items, err := h.engine.Jobs(ctx, q)
	if err != nil {
		return nil, err
	}
	page := hostapi.JobPage{Jobs: make([]hostapi.JobView, 0, len(items))}
	for _, j := range items {
		page.Jobs = append(page.Jobs, jobView(j))
	}
	return page, nil
}

// job reads a job and checks it belongs to the request's session, when one is named.
func (h *Embedded) job(ctx context.Context, raw json.RawMessage) (hostapi.JobRequest, runtime.JobInfo, error) {
	var req hostapi.JobRequest
	if err := decode(raw, &req); err != nil {
		return req, runtime.JobInfo{}, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return req, runtime.JobInfo{}, err
	}
	if req.JobID == "" {
		return req, runtime.JobInfo{}, hostapi.NewError(hostapi.CodeInvalidArgument, "jobId is required")
	}
	j, err := h.engine.Job(ctx, req.JobID)
	if err != nil {
		return req, runtime.JobInfo{}, err
	}
	if req.Scope.SessionID != "" && j.SessionID != req.Scope.SessionID {
		return req, runtime.JobInfo{}, hostapi.NewError(hostapi.CodeNotFound, "")
	}
	return req, j, nil
}

func handleGetJob(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	_, j, err := h.job(ctx, raw)
	if err != nil {
		return nil, err
	}
	return jobView(j), nil
}

func handleJobOutput(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	req, _, err := h.job(ctx, raw)
	if err != nil {
		return nil, err
	}
	out, err := h.engine.JobOutput(ctx, req.JobID)
	if err != nil {
		return nil, err
	}
	stream := func(s runtime.JobStream) hostapi.JobStream {
		return hostapi.JobStream{Head: s.Head, Tail: s.Tail, Total: s.Total, Truncated: s.Truncated, Omitted: s.Omitted}
	}
	return hostapi.JobOutputView{JobID: out.JobID, State: hostapi.JobState(out.State), Stdout: stream(out.Stdout), Stderr: stream(out.Stderr)}, nil
}

func handleCancelJob(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	req, _, err := h.job(ctx, raw)
	if err != nil {
		return nil, err
	}
	j, err := h.engine.CancelJob(ctx, req.JobID)
	if err != nil {
		return nil, err
	}
	return jobView(j), nil
}

// ---- task state ----

func handleTaskState(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	var req hostapi.TaskStateRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	ts, err := h.engine.TaskState(ctx, req.Scope.SessionID)
	if err != nil {
		return nil, err
	}
	state, err := json.Marshal(ts.State)
	if err != nil {
		return nil, err
	}
	v := hostapi.TaskStateView{
		SessionID: ts.SessionID, Revision: "tv" + strconv.FormatInt(ts.Version, 10), PendingEdits: ts.PendingEdits,
		State: state, Obligations: ts.Obligations, ReadyForReview: ts.ReadyForReview, EvidenceError: ts.EvidenceError != "",
	}
	if v.Obligations == nil {
		v.Obligations = []string{}
	}
	if len(ts.Notifications) > 0 {
		if v.Notifications, err = json.Marshal(ts.Notifications); err != nil {
			return nil, err
		}
	}
	return v, nil
}

// ---- tools, files, checks, plugins, subagents ----

func handleToolCapabilities(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	var req hostapi.ToolCapabilitiesRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	caps, err := h.engine.Capabilities(ctx, runtime.CapabilityQuery{SessionID: req.Scope.SessionID, Capability: req.Capability})
	if err != nil {
		return nil, err
	}
	out := hostapi.ToolCapabilityList{Tools: make([]hostapi.ToolCapabilityView, 0, len(caps))}
	for _, c := range caps {
		out.Tools = append(out.Tools, hostapi.ToolCapabilityView{
			ToolID: c.ToolID, DisplayName: c.DisplayName, Source: c.Source, Provider: c.Provider, Capability: c.Capability,
			Permission: c.Permission, Supported: true, Available: c.Availability.State == runtime.AvailabilityAvailable,
			Permitted: c.Enabled, AvailabilityState: c.Availability.State, DisabledReason: c.DisabledReason,
		})
	}
	return out, nil
}

func handleReadFile(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	var req hostapi.ReadFileRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	if req.Path == "" {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "path is required")
	}
	var f runtime.WorkspaceFile
	var err error
	if req.Scope.SessionID != "" {
		f, err = h.engine.SessionReadWorkspaceFile(ctx, req.Scope.SessionID, req.Path)
	} else {
		f, err = h.engine.ReadWorkspaceFile(ctx, req.Path)
	}
	if err != nil {
		return nil, err
	}
	return hostapi.FileView{Path: f.Path, Revision: f.Revision, Size: f.Size, Binary: f.Binary, Content: f.Content, BOM: f.BOM, EOL: f.EOL}, nil
}

func approvalView(r *runtime.ApprovalRecord) *hostapi.ApprovalView {
	if r == nil {
		return nil
	}
	return &hostapi.ApprovalView{
		Kind: r.Kind, CheckID: r.CheckID, SetDigest: r.SetDigest, Epoch: r.Epoch, ApprovedBy: r.ApprovedBy,
		Actor: r.Actor, DecisionRef: r.DecisionRef, State: r.State, CreatedAt: r.CreatedAt,
	}
}

func checkApprovalView(s runtime.CheckApprovalState) hostapi.CheckApprovalView {
	v := hostapi.CheckApprovalView{SetDigest: s.SetDigest, Approved: s.Approved, Epoch: s.Epoch, Checks: make([]hostapi.CheckItem, 0, len(s.Checks)), Previous: approvalView(s.Previous)}
	for _, c := range s.Checks {
		v.Checks = append(v.Checks, hostapi.CheckItem{
			ID: c.Spec.ID, Kind: c.Spec.Kind, Command: c.Spec.Command, Required: c.Spec.Required, Source: c.Spec.Source,
			Files: c.Spec.Files, SpecDigest: c.SpecDigest, Approved: c.Approved, Change: c.Change,
		})
	}
	for i := range s.Removed {
		v.Removed = append(v.Removed, *approvalView(&s.Removed[i]))
	}
	return v
}

func handleCheckApproval(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	var req hostapi.CheckApprovalRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	s, err := h.engine.CheckApprovalState(ctx)
	if err != nil {
		return nil, err
	}
	return checkApprovalView(s), nil
}

// handleApproveChecks records an approval by the user through this host. The approver kind is "user"
// and the actor is the configured principal: a request cannot name either (strict decoding refuses
// approvedBy/actor fields), and Core re-checks the set digest against the configuration now.
func handleApproveChecks(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	var req hostapi.ApproveChecksRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.SetDigest) == "" {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "setDigest is required")
	}
	s, err := h.engine.ApproveChecks(ctx, runtime.ApproveChecksRequest{
		SetDigest: req.SetDigest, ApprovedBy: session.ApprovedByUser, Actor: h.principal.Name, DecisionRef: req.DecisionRef,
	})
	if err != nil {
		return nil, err
	}
	return checkApprovalView(s), nil
}

func handlePlugins(_ context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	var req hostapi.PluginsRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, false); err != nil {
		return nil, err
	}
	cat := h.engine.Plugins()
	v := hostapi.PluginCatalogView{PluginAPIVersion: cat.APIVersion, StateReadable: cat.StateError == "", Plugins: make([]hostapi.PluginView, 0, len(cat.Plugins))}
	for _, p := range cat.Plugins {
		caps := p.Manifest.Capabilities
		if caps == nil {
			caps = []string{}
		}
		v.Plugins = append(v.Plugins, hostapi.PluginView{
			ID: p.Manifest.ID, Name: p.Manifest.Name, Version: p.Manifest.Version, Description: p.Manifest.Description,
			Icon: p.Manifest.Icon, APIVersion: p.Manifest.APIVersion, Capabilities: caps, Builtin: p.Builtin,
			Enabled: p.Enabled, State: string(p.State), Failures: p.Failures,
		})
	}
	return v, nil
}

func subagentNodes(nodes []runtime.SubagentNode) []hostapi.SubagentNodeView {
	if len(nodes) == 0 {
		return nil
	}
	out := make([]hostapi.SubagentNodeView, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, hostapi.SubagentNodeView{
			SessionID: n.SessionID, ParentSessionID: n.ParentSessionID, Kind: n.Kind, AgentID: n.Agent, Goal: n.Goal,
			Status: hostapi.SessionStatus(n.Status), Final: n.Final, Withdrawn: n.Withdrawn, Verification: n.Verification,
			Completion: n.Completion, Active: n.Active, ModelRef: n.ModelRef, RunID: n.RunID, CreatedAt: n.CreatedAt,
			UpdatedAt: n.UpdatedAt, Children: subagentNodes(n.Children),
		})
	}
	return out
}

func handleSubagentTree(ctx context.Context, h *Embedded, raw json.RawMessage) (any, error) {
	var req hostapi.SubagentTreeRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if err := h.scope(req.Scope, true); err != nil {
		return nil, err
	}
	nodes, err := h.supervisor.SubagentTree(ctx, req.Scope.SessionID)
	if err != nil {
		return nil, err
	}
	tree := hostapi.SubagentTree{Nodes: subagentNodes(nodes)}
	if tree.Nodes == nil {
		tree.Nodes = []hostapi.SubagentNodeView{}
	}
	return tree, nil
}

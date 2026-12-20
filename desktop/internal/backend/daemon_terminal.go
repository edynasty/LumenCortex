package backend

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"sync"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

// ManagedTerminal identifies a running shell, not an observer or a controller lease.
type ManagedTerminal struct {
	ID        string `json:"id"`
	SessionID string `json:"sessionId,omitempty"`
	CwdKind   string `json:"cwdKind"`
	Cols      int    `json:"cols"`
	Rows      int    `json:"rows"`
}

// managedTerminalRef is encoded into the Desktop ID so a reopened view can address exactly the
// same Host generation and scope without depending on an in-memory lookup table.
type managedTerminalRef struct {
	Target    hostapi.TerminalRef
	SessionID string
}

func managedTerminal(view hostapi.TerminalView, sessionID string) ManagedTerminal {
	key, _ := json.Marshal(managedTerminalRef{Target: view.Target, SessionID: sessionID})
	return ManagedTerminal{
		ID: base64.RawURLEncoding.EncodeToString(key), SessionID: sessionID,
		CwdKind: view.CwdKind, Cols: view.Cols, Rows: view.Rows,
	}
}

func (r *Runtime) terminalHost(ownerGen uint64) (*hostAdapter, daemonAttachment, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	h, a, err := r.daemonHostLocked()
	if err != nil {
		return nil, daemonAttachment{}, err
	}
	if ownerGen != r.generation {
		return nil, daemonAttachment{}, hostapi.NewError(hostapi.CodeStaleEpoch, "the workspace changed")
	}
	return h, a, nil
}

func (r *Runtime) StartManagedTerminal(ctx context.Context, ownerGen uint64, sessionID string, cols, rows int) (ManagedTerminal, error) {
	h, a, err := r.terminalHost(ownerGen)
	if err != nil {
		return ManagedTerminal{}, err
	}
	view, _, err := h.client.TerminalStart(ctx, h.command("terminal-start"), hostapi.TerminalStartRequest{
		Scope: h.client.Session(sessionID), AttachmentID: a.AttachmentID, Cols: cols, Rows: rows,
	})
	if err != nil {
		return ManagedTerminal{}, err
	}
	return managedTerminal(view, sessionID), nil
}

// ListWorkspaceManagedTerminals covers the workspace and the session window used by WorkspaceState.
func (r *Runtime) ListWorkspaceManagedTerminals(ctx context.Context, ownerGen uint64) ([]ManagedTerminal, error) {
	h, _, err := r.terminalHost(ownerGen)
	if err != nil {
		return nil, err
	}
	page, err := h.sessionPage(ctx, stateSessionPage, "")
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(page.Sessions))
	for _, session := range page.Sessions {
		ids = append(ids, session.ID)
	}
	return r.ListManagedTerminals(ctx, ownerGen, ids)
}

// ListManagedTerminals lists root terminals and the requested session scopes. Core scopes each list
// exactly (workspace root never enumerates session terminals) and retains exited summaries, which
// are not live shells to restore. The caller's session window bounds the number of queries.
func (r *Runtime) ListManagedTerminals(ctx context.Context, ownerGen uint64, sessionIDs []string) ([]ManagedTerminal, error) {
	h, a, err := r.terminalHost(ownerGen)
	if err != nil {
		return nil, err
	}
	out := []ManagedTerminal{}
	list := func(sessionID string) error {
		page, err := h.client.TerminalList(ctx, hostapi.TerminalListRequest{
			Scope: h.client.Session(sessionID), AttachmentID: a.AttachmentID,
		})
		if err != nil {
			return err
		}
		for _, item := range page.Items {
			if item.State == "running" {
				out = append(out, managedTerminal(item, sessionID))
			}
		}
		return nil
	}
	if err := list(""); err != nil {
		return nil, err
	}
	seen := map[string]bool{"": true}
	for _, sessionID := range sessionIDs {
		if !seen[sessionID] {
			if err := list(sessionID); err != nil {
				return nil, err
			}
			seen[sessionID] = true
		}
	}
	return out, nil
}

// ManagedTerminalObserver owns one Host output stream. Drop it to release control without stopping
// the process. Control is acquired on demand, so another client can still be observed read-only.
type ManagedTerminalObserver struct {
	stream     *hostclient.TerminalOutputStream
	host       *hostAdapter
	request    hostapi.TerminalOutputRequest
	observerID string

	mu         sync.Mutex // serializes control and ordered input
	controller string
	input      terminalInput
}

func (r *Runtime) ObserveManagedTerminal(ctx context.Context, ownerGen uint64, id, offset string) (*ManagedTerminalObserver, error) {
	h, a, err := r.terminalHost(ownerGen)
	if err != nil {
		return nil, err
	}
	var ref managedTerminalRef
	key, err := base64.RawURLEncoding.DecodeString(id)
	if err != nil || json.Unmarshal(key, &ref) != nil || ref.Target.TerminalID == "" {
		return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "invalid managed terminal ID")
	}
	request := hostapi.TerminalOutputRequest{
		Scope: h.client.Session(ref.SessionID), AttachmentID: a.AttachmentID, Target: ref.Target, Offset: offset,
	}
	stream, err := h.client.TerminalOutput(ctx, request)
	if err != nil {
		return nil, err
	}
	open, err := stream.Next(ctx)
	if err == nil && (open.Kind != "open" || open.ObserverID == "" || open.Target != ref.Target) {
		err = hostapi.NewError(hostapi.CodeInternal, "the terminal stream did not open the requested terminal")
	}
	if err != nil {
		_ = stream.Close()
		return nil, err
	}
	return &ManagedTerminalObserver{stream: stream, host: h, request: request, observerID: open.ObserverID}, nil
}

func (o *ManagedTerminalObserver) Next(ctx context.Context) (hostapi.TerminalOutputItem, error) {
	return o.stream.Next(ctx)
}

// Release stops observing output; the Host drops this observer's controller lease as well.
func (o *ManagedTerminalObserver) Release() { _ = o.stream.Close() }

// acquire runs under mu. Core's controller CAS is against the latest generation, not the one
// observed at terminal.start or inventory time. A contested or stale acquire is never retried.
func (o *ManagedTerminalObserver) acquire(ctx context.Context) error {
	if o.controller != "" {
		return nil
	}
	r := &o.request
	page, err := o.host.client.TerminalList(ctx, hostapi.TerminalListRequest{
		Scope: r.Scope, AttachmentID: r.AttachmentID, Target: &r.Target,
	})
	if err != nil {
		return err
	}
	if len(page.Items) == 0 {
		return hostapi.NewError(hostapi.CodeNotFound, "")
	}
	control, _, err := o.host.client.TerminalControl(ctx, o.host.command("terminal-control"), hostapi.TerminalControlRequest{
		Scope: r.Scope, AttachmentID: r.AttachmentID, Target: r.Target, ObserverID: o.observerID,
		Action: "acquire", ExpectedControllerGeneration: page.Items[0].ControllerGeneration,
	})
	if err != nil {
		return err
	}
	o.controller = control.ControllerGeneration
	o.input.sequence, err = strconv.ParseUint(control.NextInputSequence, 10, 64)
	if err != nil {
		o.input.sealed = hostapi.NewError(hostapi.CodeInternal, "the terminal input sequence is invalid")
		return o.input.sealed
	}
	return nil
}

type terminalInput struct {
	sequence uint64
	sealed   error
}

type terminalWriter interface {
	TerminalWrite(context.Context, hostapi.IPCCommandMeta, hostapi.TerminalWriteRequest) (hostapi.TerminalWriteResult, *hostapi.CommandReceipt, error)
}

func (i *terminalInput) write(ctx context.Context, client terminalWriter, meta hostapi.IPCCommandMeta, req hostapi.TerminalWriteRequest) error {
	if i.sealed != nil {
		return i.sealed
	}
	req.InputSequence = strconv.FormatUint(i.sequence, 10)
	_, _, err := client.TerminalWrite(ctx, meta, req)
	if err == nil {
		i.sequence++
	} else if e, ok := hostapi.AsError(err); !ok || e.Retry == hostapi.RetryAfterReconcile || e.Code == hostapi.CodeOutcomeUnknown {
		// It is unsafe to send any further input under this sequence until the user reattaches.
		i.sealed = err
	}
	return err
}

func (o *ManagedTerminalObserver) Write(ctx context.Context, data string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.acquire(ctx); err != nil {
		return err
	}
	r := &o.request
	return o.input.write(ctx, o.host.client, o.host.command("terminal-write"), hostapi.TerminalWriteRequest{
		Scope: r.Scope, AttachmentID: r.AttachmentID, Target: r.Target, ObserverID: o.observerID,
		ControllerGeneration: o.controller, DataBase64: base64.StdEncoding.EncodeToString([]byte(data)),
	})
}

func (o *ManagedTerminalObserver) Resize(ctx context.Context, cols, rows int) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.acquire(ctx); err != nil {
		return err
	}
	r := &o.request
	_, _, err := o.host.client.TerminalResize(ctx, o.host.command("terminal-resize"), hostapi.TerminalResizeRequest{
		Scope: r.Scope, AttachmentID: r.AttachmentID, Target: r.Target, ObserverID: o.observerID,
		ControllerGeneration: o.controller, Cols: cols, Rows: rows,
	})
	return err
}

// Close is explicit process termination, never observer cleanup.
func (o *ManagedTerminalObserver) Close(ctx context.Context) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.acquire(ctx); err != nil {
		return err
	}
	r := &o.request
	_, _, err := o.host.client.TerminalClose(ctx, o.host.command("terminal-close"), hostapi.TerminalCloseRequest{
		Scope: r.Scope, AttachmentID: r.AttachmentID, Target: r.Target, ObserverID: o.observerID,
		ControllerGeneration: o.controller,
	})
	return err
}

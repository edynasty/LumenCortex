package agent

import (
	"context"
	"fmt"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// Push delivery of the Hub control plane's host inputs into a run's request window (Hub §3.3,
// collaboration §4). Both inputs share one injection point so one rule governs the window the run's
// model actually reads:
//
//   - free-text steer: an instruction the host queued for this run; it becomes a user row;
//   - worker messages: root-scoped messages another agent sent; they become user rows too, and the
//     delivery is recorded so an unacked message is redelivered at most once per run.
//
// The point is called at every step start and, again, when a run is released from its
// BeforeModelCall pause: a steer queued behind the pause must reach the request the pause guarded, not
// the one after it (F-STEER-1).

// SteerStore is the durable steer inbox of the run's store. A Store without it injects no steer.
type SteerStore interface {
	PendingSteers(ctx context.Context, sessionID string, limit int) ([]session.SteerMessage, error)
	PersistSteer(context.Context, session.SteerMessage) (int64, error)
	ReadSteerFloor(ctx context.Context, id string, start int64, retired func(int64, protocol.Message) error) (int64, error)
}

// WorkerMessageStore is the root's push message queue. A Store without it injects no message.
type WorkerMessageStore interface {
	PendingWorkerMessages(ctx context.Context, root, recipient, runID string, limit int) ([]session.WorkerMessage, error)
	MarkWorkerMessagesDelivered(ctx context.Context, root, recipient, runID string, messages []session.DeliveredWorkerMessage) error
}

// Bounds of one injection: a window carries at most this many steers and messages, so a flood cannot
// crowd out the transcript. Everything beyond stays queued for the next request.
const (
	maxSteersPerWindow   = 8
	maxMessagesPerWindow = 4
)

// applyPendingInputs applies the host inputs queued since the last read and reports whether the request
// window must be rebuilt. in is nil at a step start, where the window is built from the refreshed run
// state afterwards; it is the window being prepared when a run was paused at BeforeModelCall.
func (l *Loop) applyPendingInputs(ctx context.Context, sessionID, goal string, opts Options, r *run, in *window.Input) (bool, error) {
	applied, err := l.applyInbox(ctx, sessionID, r)
	if err != nil {
		return false, err
	}
	changed, err := l.applySteers(ctx, sessionID, r)
	if err != nil {
		return false, err
	}
	changed = changed || applied
	messages, err := l.applyWorkerMessages(ctx, sessionID, opts, r)
	if err != nil {
		return false, err
	}
	changed = changed || messages
	if store, ok := l.Store.(runtimeNoticeStore); ok {
		rows, basis, err := store.AppendTaskNotices(ctx, sessionID)
		if err != nil {
			return false, err
		}
		r.notices = basis
		for _, row := range rows {
			r.appendRow(row.Seq, row.Message)
		}
		changed = changed || len(rows) != 0
	}
	// A legacy reset can hide the last user row. BeginRun sees a user tail
	// and adds no resume marker, but a main admission needs a physical suffix.
	// Create the usual control row only if no newer input has supplied one.
	if len(r.retiredSteers) != 0 && len(r.transcript) == 0 {
		resume := protocol.Message{Role: "user", Origin: protocol.OriginResume, Content: protocol.ResumeContent}
		seq, _, err := l.Store.AppendMessage(ctx, sessionID, resume, nil)
		if err != nil {
			return false, err
		}
		r.appendRow(seq, resume)
		changed = true
	}
	if !changed || in == nil {
		return changed, nil
	}
	// The request is built from the run's state, so both parts of the window are rebuilt: the Task
	// State block (a brief or resolution may have changed) and the transcript (the aside rows).
	in.State = protocol.Message{Role: "user", Content: taskstate.Render(goal, r.ts, r.wf)}
	in.Transcript = r.transcript
	return true, nil
}

// applySteers writes each queued steer message into the transcript as a bounded user aside and records
// the row it became. Application order is the inbox sequence, so several concurrent steers keep the
// order the host queued them in.
func (l *Loop) applySteers(ctx context.Context, sessionID string, r *run) (bool, error) {
	store, ok := l.Store.(SteerStore)
	if !ok {
		return false, nil
	}
	pending, err := store.PendingSteers(ctx, sessionID, maxSteersPerWindow)
	if err != nil || len(pending) == 0 {
		return false, err
	}
	for _, m := range pending {
		seq, err := store.PersistSteer(ctx, m)
		if err != nil {
			return false, err
		}
		r.appendRow(seq, m.TranscriptMessage())
		if r.pendingSteer == 0 {
			r.pendingSteer = seq + 1
		}
		l.emit("agent.steer.applied", sessionID, map[string]any{
			"steerSeq": m.Seq, "requestSeq": seq, "commandId": m.CommandID,
		})
	}
	return true, nil
}

// applyWorkerMessages writes the root's undelivered messages for this recipient into the transcript as
// one bounded aside each and records the delivery. The recipient does not call worker_inbox for them;
// an explicit inbox read still works and acknowledges.
func (l *Loop) applyWorkerMessages(ctx context.Context, sessionID string, opts Options, r *run) (bool, error) {
	store, ok := l.Store.(WorkerMessageStore)
	if !ok || opts.WorkerRoot == "" {
		return false, nil
	}
	pending, err := store.PendingWorkerMessages(ctx, opts.WorkerRoot, sessionID, opts.RunID, maxMessagesPerWindow)
	if err != nil || len(pending) == 0 {
		return false, err
	}
	// Before the first projection, only the minimum ViewCap is known.
	room := min(1024, ViewCap(r.viewUsable)-r.view.tokens) - r.factUnits
	units := 0
	delivered := make([]session.DeliveredWorkerMessage, 0, len(pending))
	for _, m := range pending {
		body := m.Body

		if m.Withdrawn {
			body = "[withdrawn: the sender's content is no longer readable]"
		}
		row := protocol.Message{Role: "user", Origin: protocol.OriginWorkerMessage,
			Content: fmt.Sprintf("%s From %s, message %s:\n%s", protocol.WorkerMessageHeader, m.SenderID, m.ID, body)}
		if m.IsFact() {
			cost := window.Estimate([]protocol.Message{row})
			if cost > room-units {
				continue
			}
			units += cost
		}
		seq, _, err := l.Store.AppendMessage(ctx, sessionID, row, nil)
		if err != nil {
			return false, err
		}
		r.appendRow(seq, row)
		delivered = append(delivered, session.DeliveredWorkerMessage{Seq: m.DeliveryRow(), TranscriptSeq: seq})
	}
	if len(delivered) == 0 {
		return false, nil
	}
	if err := store.MarkWorkerMessagesDelivered(ctx, opts.WorkerRoot, sessionID, opts.RunID, delivered); err != nil {
		// The rows are in the transcript; a failed mark would deliver them again, so the run stops.
		return false, fmt.Errorf("record %d worker messages delivered: %w", len(delivered), err)
	}
	r.factUnits += units
	l.emit("worker.message.delivered", sessionID, map[string]any{"count": len(delivered), "factUnits": units, "rootId": opts.WorkerRoot})
	return true, nil
}

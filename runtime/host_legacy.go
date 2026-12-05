package runtime

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/edynasty/LumenCortex/internal/taskstate"
)

// HostLegacyMessage retains raw content only for the trusted Embedded compatibility surface.
type HostLegacyMessage struct {
	Seq      int64
	Role     string
	Bytes    int
	Content  json.RawMessage
	Withheld bool
}

func (e *Engine) HostLegacyMessages(ctx context.Context, sessionID string, before int64, limit, maxRow, maxPage int) ([]HostLegacyMessage, bool, error) {
	if _, err := e.store.Get(ctx, sessionID); err != nil {
		return nil, false, err
	}
	refs, more, err := e.store.HostMessageRefsBefore(ctx, sessionID, before, limit)
	if err != nil {
		return nil, false, err
	}
	seqs := make([]int64, 0, len(refs))
	budget := int64(maxPage)
	for i, ref := range refs {
		size := int64(maxHostProjectionOverhead)
		if ref.Bytes <= int64(maxRow) {
			size += ref.Bytes
		}
		if budget < size && i > 0 {
			refs, more = refs[:i], true
			break
		}
		budget -= size
		if ref.Bytes <= int64(maxRow) {
			seqs = append(seqs, ref.Seq)
		}
	}
	rows, err := e.store.HostMessageRows(ctx, sessionID, seqs)
	if err != nil {
		return nil, false, err
	}
	projection, err := e.store.Projection(ctx, sessionID)
	if err != nil {
		return nil, false, err
	}
	out := make([]HostLegacyMessage, 0, len(refs))
	for i := len(refs) - 1; i >= 0; i-- {
		ref := refs[i]
		_, withheld := slices.BinarySearch(projection.Withheld, ref.Seq)
		row := HostLegacyMessage{Seq: ref.Seq, Role: ref.Role, Bytes: int(ref.Bytes), Withheld: withheld || projection.Isolated != ""}
		if len(rows) > 0 && rows[0].Seq == ref.Seq {
			row.Content, rows = rows[0].JSON, rows[1:]
		}
		out = append(out, row)
	}
	return out, more, nil
}

type HostLegacyTaskState struct {
	TaskStateInfo
	Unavailable, NotificationsTruncated bool
}

func (e *Engine) HostLegacyTaskState(ctx context.Context, sessionID string) (HostLegacyTaskState, error) {
	if _, err := e.store.Get(ctx, sessionID); err != nil {
		return HostLegacyTaskState{}, err
	}
	const legacyStateBytes = 512 << 10
	row, tooLarge, err := e.store.LatestTaskStateBounded(ctx, sessionID, legacyStateBytes)
	if err != nil {
		return HostLegacyTaskState{}, err
	}
	if tooLarge {
		return HostLegacyTaskState{Unavailable: true}, nil
	}
	edits, pending, err := e.store.HostInboxEdits(ctx, sessionID, legacyStateBytes-len(row.JSON))
	if err != nil {
		return HostLegacyTaskState{}, err
	}
	if len(edits) != pending {
		return HostLegacyTaskState{Unavailable: true}, nil
	}
	state, err := taskstate.Decode(row.Version, row.JSON)
	if err != nil {
		return HostLegacyTaskState{}, err
	}
	state.Apply(queuedEdits(edits))
	refs, more, err := e.store.HostNoticeRefsLatest(ctx, sessionID, 100)
	if err != nil {
		return HostLegacyTaskState{}, err
	}
	notices, err := e.store.HostNoticePage(ctx, sessionID, refs)
	if err != nil {
		return HostLegacyTaskState{}, err
	}
	out := HostLegacyTaskState{TaskStateInfo: TaskStateInfo{SessionID: sessionID, Version: row.Version, PendingEdits: pending, State: state}, NotificationsTruncated: more}
	for _, n := range notices {
		out.Notifications = append(out.Notifications, n.Mark)
		out.NotificationsTruncated = out.NotificationsTruncated || n.Mark.Status == ""
	}
	ev, evidenceErr := e.taskEvidence(ctx, sessionID, state)
	out.Obligations = state.Obligations(ev)
	out.ReadyForReview = evidenceErr == nil && state.ReadyForReview(ev)
	if evidenceErr != nil {
		out.EvidenceError = evidenceErr.Error()
	}
	return out, nil
}

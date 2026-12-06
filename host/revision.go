package host

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

const resourceRevisionPrefix = "r1:"

func opaqueRevision(kind string, parts ...string) string {
	h := sha256.New()
	writePart := func(s string) {
		var lenBuf [20]byte
		b := strconv.AppendInt(lenBuf[:0], int64(len(s)), 10)
		_, _ = h.Write(b)
		_, _ = h.Write([]byte{':'})
		_, _ = h.Write([]byte(s))
		_, _ = h.Write([]byte{0})
	}
	writePart(kind)
	for _, p := range parts {
		writePart(p)
	}
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	return resourceRevisionPrefix + hex.EncodeToString(sum[:12])
}

// WorkspaceResourceRevision computes the opaque equality token for a WorkspaceView (HP-10/11).
// Callers must only test equality (== / !=) and never compare revisions by ordering.
func WorkspaceResourceRevision(v hostapi.WorkspaceView, dbIncarnation string) string {
	return opaqueRevision("workspace",
		v.WorkspaceID,
		v.Path,
		v.DisplayName,
		strconv.FormatBool(v.Trusted),
		v.StateMode,
		dbIncarnation,
	)
}

// SessionResourceRevision computes the opaque equality token for a SessionView (HP-10/11).
func SessionResourceRevision(v hostapi.SessionView) string {
	finalText := ""
	finalSet := "0"
	if v.Final != nil {
		finalSet = "1"
		finalText = *v.Final
	}
	return opaqueRevision("session",
		v.SessionID,
		string(v.Status),
		v.UpdatedAt.UTC().Format(time.RFC3339Nano),
		v.Goal,
		v.ModelRef,
		v.AgentID,
		v.Title,
		strconv.FormatBool(v.Pinned),
		strconv.FormatBool(v.Archived),
		v.Kind,
		finalSet,
		finalText,
		v.ErrorKind,
	)
}

// RunResourceRevision computes the opaque equality token for a RunView (HP-10/11).
func RunResourceRevision(v hostapi.RunView) string {
	return opaqueRevision("run",
		v.SessionID,
		string(v.Status),
		v.RunID,
		v.SessionEpoch,
		strconv.FormatBool(v.ActiveHere),
		v.Owner,
		strconv.FormatBool(v.CancelRequested),
	)
}

// TaskResourceRevision computes the opaque equality token for TaskView / TaskStateView (HP-10/11).
func TaskResourceRevision(sessionID string, storedVersion int64, pendingEdits int, resolution string, readyForReview, withdrawn, stateUnavailable bool) string {
	return opaqueRevision("task",
		sessionID,
		strconv.FormatInt(storedVersion, 10),
		strconv.Itoa(pendingEdits),
		resolution,
		strconv.FormatBool(readyForReview),
		strconv.FormatBool(withdrawn),
		strconv.FormatBool(stateUnavailable),
	)
}

// EventResourceRevision computes the opaque equality token for a durable EventEnvelope (HP-10/11).
// Live best-effort events have no durable revision and return "".
func EventResourceRevision(v hostapi.EventEnvelope) string {
	if v.Reliability != hostapi.ReliabilityDurable {
		return ""
	}
	return opaqueRevision("event",
		v.SessionID,
		v.ID,
		v.Type,
		v.RunID,
		v.TaskID,
		v.Phase,
		v.Cursor,
	)
}

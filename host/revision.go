package host

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	return WorkspaceResourceRevisionWithGate(v, dbIncarnation, "")
}

// WorkspaceResourceRevisionWithGate keeps the public revision shape stable while
// allowing the daemon to include a cheap live change gate in its opaque token.
func WorkspaceResourceRevisionWithGate(v hostapi.WorkspaceView, dbIncarnation, gate string) string {
	return opaqueRevision("workspace",
		v.WorkspaceID,
		v.Path,
		v.DisplayName,
		strconv.FormatBool(v.Trusted),
		v.StateMode,
		dbIncarnation,
		gate,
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
		v.Harness,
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

// taskViewRevision covers the bounded authorized facet, including notice delivery,
// ACK, disposition and visibility. It never hashes hidden or redacted source data.
func taskViewRevision(v hostapi.TaskView) (string, error) {
	v.ResourceRevision = ""
	return projectedTaskRevision("task-view", v)
}

func legacyTaskViewRevision(v hostapi.TaskStateView) (string, error) {
	v.ResourceRevision = ""
	return projectedTaskRevision("task-state", v)
}

func projectedTaskRevision(kind string, v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return opaqueRevision(kind, string(raw)), nil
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

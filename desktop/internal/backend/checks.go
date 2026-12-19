package backend

import (
	"context"
	"strings"

	lcx "github.com/edynasty/LumenCortex/runtime"
)

// CheckResult is one stored check result: provenance "runtime" or "human:<id>".
type CheckResult = lcx.CheckResult

// CheckArtifact is a check's log or the diff a non-passing result covers, as text. Invalid UTF-8 (a
// binary diff) is replaced, so the UI never receives bytes it cannot show.
type CheckArtifact struct {
	Hash      string `json:"hash"`
	Kind      string `json:"kind"`
	Size      int64  `json:"size"`
	Truncated bool   `json:"truncated"`
	Text      string `json:"text"`
}

// CheckResults pages the session's results newest first; beforeSeq -1 is the newest page.
func (r *Runtime) CheckResults(ctx context.Context, sessionID string, beforeSeq int64, limit int) ([]CheckResult, error) {
	engine, err := r.currentEngine()
	if err != nil {
		return nil, err
	}
	return engine.CheckResults(ctx, sessionID, beforeSeq, limit)
}

// CheckArtifact reads one artifact of the session.
func (r *Runtime) CheckArtifact(ctx context.Context, sessionID, hash string) (CheckArtifact, error) {
	engine, err := r.currentEngine()
	if err != nil {
		return CheckArtifact{}, err
	}
	a, err := engine.CheckArtifact(ctx, sessionID, hash)
	if err != nil {
		return CheckArtifact{}, err
	}
	return CheckArtifact{Hash: a.Hash, Kind: a.Kind, Size: a.Size, Truncated: a.Truncated, Text: strings.ToValidUTF8(string(a.Data), "\uFFFD")}, nil
}

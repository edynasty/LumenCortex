package host

import (
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/hostapi"
)

func p4EvalGeneration(n uint64) string { return strconv.FormatUint(n, 10) }

func p4EvalEnforcement(v evalapi.EnforcementView) hostapi.EvalEnforcement {
	return hostapi.EvalEnforcement{Memory: v.Memory, CPU: v.CPU, Disk: v.Disk,
		MemoryLimitBytes: v.MemoryLimitBytes, MemoryRuntimeCapBytes: v.MemoryRuntimeCapBytes, MemoryPollMS: v.MemoryPollMS}
}

func p4EvalKernel(k evalapi.Session) hostapi.EvalKernelView {
	return hostapi.EvalKernelView{KernelID: k.ID, RuntimeID: k.RuntimeID, Language: k.Language, State: k.State,
		Alive: k.Alive(), Generation: p4EvalGeneration(k.Generation), ActiveRequestID: k.ActiveRequestID,
		CreatedAt: k.CreatedAt.UTC().Format(time.RFC3339Nano), UpdatedAt: k.UpdatedAt.UTC().Format(time.RFC3339Nano),
		Enforcement: p4EvalEnforcement(k.Enforcement)}
}

func p4EvalUsage(u evalapi.Usage) hostapi.EvalUsage {
	return hostapi.EvalUsage{WallMS: u.WallMS, CPUMS: u.CPUMs, MemoryPeakBytes: u.MemoryPeakBytes,
		OutputBytes: u.OutputBytes, ArtifactBytes: u.ArtifactBytes, Callbacks: u.Callbacks, ToolCalls: u.ToolCalls,
		Depth: u.Depth, OutputTruncated: u.OutputTruncated}
}

func p4EvalArtifacts(items []evalapi.Artifact) []hostapi.EvalArtifactView {
	out := make([]hostapi.EvalArtifactView, len(items))
	for i, a := range items {
		out[i] = hostapi.EvalArtifactView{ArtifactID: a.ID, EvalSessionID: a.SessionID, CellID: a.CellID, RuntimeID: a.RuntimeID,
			Name: a.Name, MIME: a.MIME, SHA256: a.SHA256, Size: a.Size, CreatedAt: a.CreatedAt.UTC().Format(time.RFC3339Nano)}
	}
	return out
}

func p4EvalResult(r evalapi.Result) hostapi.EvalKernelExecuteResult {
	out := hostapi.EvalKernelExecuteResult{RequestID: r.RequestID, KernelID: r.SessionID, CellID: r.CellID, RuntimeID: r.RuntimeID,
		Language: r.Language, Status: r.Status, StateStatus: r.StateStatus, Lost: r.StateStatus == evalapi.StateStatusLost,
		Generation: p4EvalGeneration(r.Generation), ExitCode: r.ExitCode, PartialEffects: r.PartialEffects, Limit: r.Limit, Enforcement: r.Enforcement,
		OutputTruncated: r.Usage.OutputTruncated, Usage: p4EvalUsage(r.Usage), Artifacts: p4EvalArtifacts(r.Artifacts), Displays: make([]hostapi.EvalDisplay, len(r.Displays))}
	// The worker's configurable budget may exceed the host reply budget. Share
	// one ceiling across logs and inline displays. Never slice encoded media.
	remaining := 256 << 10
	text := func(s string) string {
		if len(s) > remaining {
			out.Omitted = true
			out.OutputTruncated = true
			for remaining > 0 && !utf8.RuneStart(s[remaining]) {
				remaining--
			}
			s = s[:remaining]
		}
		remaining -= len(s)
		return s
	}
	out.Error = text(r.Error)
	out.Traceback = text(r.Traceback)
	out.Stdout = text(r.Stdout)
	out.Stderr = text(r.Stderr)
	for i, d := range r.Displays {
		v := hostapi.EvalDisplay{MIME: d.MIME, Encoding: d.Encoding, ArtifactID: d.ArtifactID, Size: d.Size}
		if len(d.Text) > remaining || len(d.Text) > 64<<10 {
			v.Omitted = true
			out.Omitted = true
			out.OutputTruncated = true
		} else {
			v.Text = d.Text
			remaining -= len(d.Text)
		}
		out.Displays[i] = v
	}
	return out
}

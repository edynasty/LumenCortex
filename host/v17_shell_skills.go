package host

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/commandeffect"
	"github.com/edynasty/LumenCortex/internal/debugger"
	"github.com/edynasty/LumenCortex/internal/editing"
	"github.com/edynasty/LumenCortex/internal/skills"
	"github.com/edynasty/LumenCortex/runtime"
)

var v17SkillID = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]{0,63}$`)

func validV17E(req any) bool {
	validSkill := func(scope, id string) bool {
		return (scope == "workspace" || scope == "global") && v17SkillID.MatchString(id)
	}
	switch r := req.(type) {
	case *hostapi.ExecutionRunShellRequest:
		return len(r.Command) <= 32<<10 && strings.TrimSpace(r.Command) != "" && !strings.ContainsRune(r.Command, 0) && utf8.ValidString(r.Command)
	case *hostapi.FilesWriteLeasesListRequest:
		return true
	case *hostapi.SessionToolOutputsRequest:
		return r.Limit >= 1 && r.Limit <= 100
	case *hostapi.SkillsSaveRequest:
		return validSkill(r.SkillScope, r.ID) && len(r.Content) <= skills.MaxSkillBytes && strings.TrimSpace(r.Content) != "" && !strings.ContainsRune(r.Content, 0) && utf8.ValidString(r.Content)
	case *hostapi.SkillsDeleteRequest:
		return validSkill(r.SkillScope, r.ID)
	case *hostapi.SkillsSetEnabledRequest:
		return validSkill(r.SkillScope, r.ID)
	}
	return false
}

func handleV17E(ctx context.Context, h *callEnv, req any) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, h.p4Error(err)
	}
	switch r := req.(type) {
	case *hostapi.ExecutionRunShellRequest:
		if policy := h.cc.IntentAuthority.Policy; policy != hostapi.PolicyWorkspace && policy != hostapi.PolicyFull {
			return nil, hostapi.NewError(hostapi.CodePermissionDenied, "")
		}
		s, _, err := h.engine.Session(ctx, r.Scope.SessionID)
		if err != nil {
			return nil, h.p4Error(err)
		}
		// RunShell leases the session checkout and the runner marks the effect at
		// successful spawn. A cancelled wait must not be replayed as a fresh start.
		result, err := s.RunShell(ctx, r.Command)
		if err != nil {
			return nil, h.p4Error(err)
		}
		return hostapi.ExecutionRunShellView{ExitCode: result.ExitCode, StartedAt: result.StartedAt, DurationMS: result.Duration.Milliseconds(), Stdout: v17ShellStream(result.Stdout), Stderr: v17ShellStream(result.Stderr), Cancelled: result.Cancelled}, nil
	case *hostapi.FilesWriteLeasesListRequest:
		leases, err := h.engine.WriteLeases(ctx)
		if err != nil {
			return nil, h.p4Error(err)
		}
		out := hostapi.FilesWriteLeasesListView{Leases: make([]hostapi.FilesWriteLeaseView, 0, len(leases))}
		roots := make(map[string]string)
		for _, l := range leases {
			// A session checkout can have a different physical root. Keep the
			// row, but project only its checkout-relative path, never an escape.
			root, ok := roots[l.Root]
			if !ok {
				root = editing.CanonicalPath(l.Root)
				roots[l.Root] = root
			}
			rel, err := filepath.Rel(root, l.Target)
			if err != nil || !filepath.IsLocal(rel) {
				rel = "[redacted]"
			}
			holder := l.Holder
			if strings.HasPrefix(holder, "host:v1:") {
				holder = "host"
			}
			out.Leases = append(out.Leases, hostapi.FilesWriteLeaseView{ID: l.ID, Target: v17Sanitize(filepath.ToSlash(rel)), Holder: v17Sanitize(holder), Prefix: l.Prefix, AcquiredAt: l.AcquiredAt, Expires: l.Expires})
		}
		return out, nil
	case *hostapi.SessionToolOutputsRequest:
		s, _, err := h.engine.Session(ctx, r.Scope.SessionID)
		if err != nil {
			return nil, h.p4Error(err)
		}
		rows, err := s.RecentMessages(ctx, r.Limit)
		if err != nil {
			return nil, h.p4Error(err)
		}
		return v17ToolOutputs(rows), nil
	case *hostapi.SkillsSaveRequest:
		return v17SkillResult(ctx, h, "saved", h.engine.SaveSkill(v17SkillScope(r.SkillScope), r.ID, r.Content))
	case *hostapi.SkillsDeleteRequest:
		return v17SkillResult(ctx, h, "deleted", h.engine.DeleteSkill(v17SkillScope(r.SkillScope), r.ID))
	case *hostapi.SkillsSetEnabledRequest:
		status := "disabled"
		if r.Enabled {
			status = "enabled"
		}
		return v17SkillResult(ctx, h, status, h.engine.SetSkillEnabled(v17SkillScope(r.SkillScope), r.ID, r.Enabled))
	}
	return nil, hostapi.NewError(hostapi.CodeInvalidArgument, "")
}

func v17ShellStream(s runtime.StreamSnapshot) *hostapi.ExecutionShellStreamView {
	// Join continuous spans before masking, including a secret or UTF-8
	// sequence split across the runner's head/tail boundary.
	// HeadTail captures both ends independently. A short output may be
	// present in both buffers, so include only the unseen suffix.
	var text string
	if s.Truncated {
		text = string(s.Head) + "\n…\n" + string(s.Tail)
	} else {
		overlap := int64(len(s.Head)+len(s.Tail)) - s.Total
		text = string(s.Head) + string(s.Tail[overlap:])
	}
	text = v17Sanitize(strings.ToValidUTF8(text, "�"))
	truncated := s.Truncated
	// Even at six JSON bytes per byte of text, two streams fit one reply.
	if len(text) > 32<<10 {
		n := 32 << 10
		for !utf8.RuneStart(text[n]) {
			n--
		}
		text = text[:n]
		truncated = true
	}
	return &hostapi.ExecutionShellStreamView{Text: text, Total: s.Total, Truncated: truncated}
}

var v17ToolName = regexp.MustCompile(`^[a-zA-Z0-9_.:-]+$`)

// Tool outputs are not general transcript access. Only expose a bounded
// tool name, size and a closed set of public diagnostics, never arbitrary
// payloads, tool-call arguments, provider extensions or nested transcripts.
func v17ToolOutputs(rows []runtime.Message) hostapi.SessionToolOutputsView {
	out := hostapi.SessionToolOutputsView{Outputs: make([]hostapi.SessionToolOutputView, 0, len(rows))}
	for _, row := range rows {
		if row.Withheld || row.Role != "tool" {
			continue
		}
		var m struct{ Role, Name, Content string }
		if json.Unmarshal(row.JSON, &m) != nil || m.Role != "tool" {
			continue
		}
		summary := hostapi.SessionToolOutputSummary{Bytes: len(m.Content), Content: "[redacted]"}
		if len(m.Name) <= 128 && v17ToolName.MatchString(m.Name) {
			summary.Name = v17Sanitize(m.Name)
		}
		var result struct {
			Error string `json:"error"`
		}
		if len(m.Content) <= 16<<10 {
			if strings.HasPrefix(strings.TrimSpace(m.Content), "{") {
				if json.Unmarshal([]byte(m.Content), &result) == nil && result.Error != "" {
					summary.Content = "tool error"
				} else {
					result.Error = ""
				}
			} else {
				result.Error = m.Content
			}
		}
		if strings.HasPrefix(summary.Name, "debug_") {
			for _, known := range []error{debugger.ErrStale, debugger.ErrDenied, debugger.ErrNotFound, debugger.ErrState} {
				if strings.Contains(result.Error, known.Error()) {
					summary.Content = known.Error()
					break
				}
			}
		}
		out.Outputs = append(out.Outputs, hostapi.SessionToolOutputView{Role: "tool", JSON: summary})
	}
	return out
}

func v17SkillScope(scope string) string {
	if scope == "workspace" {
		return skills.ScopeProject
	}
	return scope
}

func v17SkillResult(ctx context.Context, h *callEnv, status string, err error) (any, error) {
	switch {
	case err == nil:
		commandeffect.Mark(ctx)
		return hostapi.SkillMutationView{Status: status}, nil
	case errors.Is(err, skills.ErrDisabledByConfig):
		return nil, hostapi.NewError(hostapi.CodePreconditionFailed, skills.ErrDisabledByConfig.Error())
	case errors.Is(err, skills.ErrPartialDelete):
		commandeffect.Mark(ctx)
		h.markEffectInProgress()
		return nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "")
	case errors.Is(err, fs.ErrNotExist):
		return nil, hostapi.NewError(hostapi.CodeNotFound, "")
	case errors.Is(err, fs.ErrPermission):
		return nil, hostapi.NewError(hostapi.CodePermissionDenied, "")
	default:
		return nil, hostapi.NewError(hostapi.CodePreconditionFailed, "")
	}
}

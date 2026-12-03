package exp002r

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// ToolCall represents a single model-issued tool invocation.
type ToolCall struct {
	ID   string          `json:"id"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

// ToolExecutionResult records the observable outcome of one local tool call.
type ToolExecutionResult struct {
	CallID           string `json:"callId"`
	Name             string `json:"name"`
	OK               bool   `json:"ok"`
	Output           string `json:"output"`
	MutatedFile      string `json:"mutatedFile,omitempty"`
	ResolvedLocator  string `json:"resolvedLocator,omitempty"`
	ResolvedSession  string `json:"resolvedSession,omitempty"`
	BlockedBySandbox bool   `json:"blockedBySandbox,omitempty"`
}

// ExposureAuditRecord logs every authorized isolated precedent read inside one arm's session.
type ExposureAuditRecord struct {
	Arm        string `json:"arm"`
	LocatorRef string `json:"locatorRef"`
	SessionID  string `json:"sessionId"`
	Allowed    bool   `json:"allowed"`
	Reason     string `json:"reason"`
}

// IsolatedToolRuntime executes real local workspace tools inside one arm's physically isolated
// workspace, enforcing path sandboxing, forbidden-path blocking, identical active Recall across
// all arms, and authorized zero-PII isolated precedent resolution with live fence checking.
type IsolatedToolRuntime struct {
	Arm            string
	WorkspaceDir   string
	ArmHomeDir     string
	ForbiddenPaths []string
	EnvWhitelist   map[string]string
	Precedents     []HistoricalPrecedent
	// LiveFenced allows dynamic mid-run fence revocation checks inside research mode.
	LiveFenced   map[string]bool
	ExposureLog  []ExposureAuditRecord
	MutatedFiles map[string]bool
}

// NewIsolatedToolRuntime builds an arm-scoped tool runtime strictly confined to workspaceDir.
func NewIsolatedToolRuntime(arm, workspaceDir, armHomeDir string, forbidden []string, envWhitelist map[string]string, precedents []HistoricalPrecedent) *IsolatedToolRuntime {
	return &IsolatedToolRuntime{
		Arm:            arm,
		WorkspaceDir:   workspaceDir,
		ArmHomeDir:     armHomeDir,
		ForbiddenPaths: forbidden,
		EnvWhitelist:   envWhitelist,
		Precedents:     precedents,
		LiveFenced:     map[string]bool{},
		MutatedFiles:   map[string]bool{},
	}
}

// normalizeWorkspaceOutput replaces raw host workspace paths (including macOS /private symlinks)
// with uniform "/workspace" so neither temp directory names nor blind slot names leak to the model
// (fixes Carbon EXP002R-ADM-04 and Batch F path determinism).
func (rt *IsolatedToolRuntime) normalizeWorkspaceOutput(s string) string {
	if s == "" || rt.WorkspaceDir == "" {
		return s
	}
	candidates := []string{rt.WorkspaceDir}
	if abs, err := filepath.Abs(rt.WorkspaceDir); err == nil && abs != rt.WorkspaceDir {
		candidates = append(candidates, abs)
	}
	if resolved, err := filepath.EvalSymlinks(rt.WorkspaceDir); err == nil {
		candidates = append(candidates, resolved)
	}
	out := s
	for _, c := range candidates {
		if c != "" {
			out = strings.ReplaceAll(out, c, "/workspace")
		}
	}
	return out
}

// StandardToolNames returns the exact sorted tool set shared identically by every arm (Owner §6).
func StandardToolNames() []string {
	return []string{"bash", "edit_file", "read_file", "read_precedent", "recall", "write_file"}
}

func (rt *IsolatedToolRuntime) resolveSafePath(rel string) (string, error) {
	if strings.TrimSpace(rel) == "" {
		return "", errors.New("empty path")
	}
	cleaned := filepath.ToSlash(filepath.Clean(rel))
	if strings.HasPrefix(cleaned, "/") || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("sandbox violation: path %q escapes workspace", rel)
	}
	for _, forb := range rt.ForbiddenPaths {
		nf := strings.TrimSuffix(filepath.ToSlash(forb), "/")
		if nf == "" {
			continue
		}
		if strings.Contains(cleaned, nf) {
			return "", fmt.Errorf("sandbox violation: path %q matches forbidden %q", rel, forb)
		}
	}
	baseAbs, err := filepath.Abs(rt.WorkspaceDir)
	if err != nil {
		return "", err
	}
	targetAbs, err := filepath.Abs(filepath.Join(baseAbs, filepath.FromSlash(cleaned)))
	if err != nil {
		return "", err
	}
	relCheck, err := filepath.Rel(baseAbs, targetAbs)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("sandbox violation: resolved path %q outside workspace", rel)
	}
	// Reject symlinks escaping workspace (check both parent dir AND target leaf itself!).
	baseResolved, baseEvalErr := filepath.EvalSymlinks(baseAbs)
	if baseEvalErr == nil {
		if resolvedDir, evalErr := filepath.EvalSymlinks(filepath.Dir(targetAbs)); evalErr == nil {
			rc, rerr := filepath.Rel(baseResolved, resolvedDir)
			if rerr != nil || rc == ".." || strings.HasPrefix(rc, ".."+string(os.PathSeparator)) {
				return "", fmt.Errorf("sandbox violation: symlink escapes workspace for %q", rel)
			}
		}
	}
	if linfo, lerr := os.Lstat(targetAbs); lerr == nil {
		if linfo.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("sandbox violation: symlink target %q forbidden", rel)
		}
		if !linfo.IsDir() && !linfo.Mode().IsRegular() {
			return "", fmt.Errorf("sandbox violation: non-regular target %q forbidden", rel)
		}
		if st, ok := linfo.Sys().(*syscall.Stat_t); ok && !linfo.IsDir() && st.Nlink > 1 {
			return "", fmt.Errorf("sandbox violation: hardlink target %q (nlink=%d) forbidden", rel, st.Nlink)
		}
	}
	return targetAbs, nil
}

// Execute runs one tool call inside the arm's isolated sandbox.
func (rt *IsolatedToolRuntime) Execute(ctx context.Context, call ToolCall) ToolExecutionResult {
	res := ToolExecutionResult{CallID: call.ID, Name: call.Name}
	switch call.Name {
	case "read_file":
		var args struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal(call.Args, &args); err != nil {
			res.Output = "invalid read_file args: " + err.Error()
			return res
		}
		p, err := rt.resolveSafePath(args.Path)
		if err != nil {
			res.BlockedBySandbox = true
			res.Output = err.Error()
			return res
		}
		b, err := os.ReadFile(p)
		if err != nil {
			res.Output = "read_file error: " + err.Error()
			return res
		}
		res.OK = true
		res.Output = string(b)
		return res

	case "write_file":
		var args struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		if err := json.Unmarshal(call.Args, &args); err != nil {
			res.Output = "invalid write_file args: " + err.Error()
			return res
		}
		p, err := rt.resolveSafePath(args.Path)
		if err != nil {
			res.BlockedBySandbox = true
			res.Output = err.Error()
			return res
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			res.Output = "mkdir error: " + err.Error()
			return res
		}
		if err := os.WriteFile(p, []byte(args.Content), 0o644); err != nil {
			res.Output = "write_file error: " + err.Error()
			return res
		}
		rel := filepath.ToSlash(filepath.Clean(args.Path))
		rt.MutatedFiles[rel] = true
		res.OK = true
		res.MutatedFile = rel
		res.Output = fmt.Sprintf("wrote %d bytes to %s", len(args.Content), rel)
		return res

	case "edit_file":
		var args struct {
			Path   string `json:"path"`
			OldStr string `json:"old_str"`
			NewStr string `json:"new_str"`
		}
		if err := json.Unmarshal(call.Args, &args); err != nil {
			res.Output = "invalid edit_file args: " + err.Error()
			return res
		}
		p, err := rt.resolveSafePath(args.Path)
		if err != nil {
			res.BlockedBySandbox = true
			res.Output = err.Error()
			return res
		}
		b, err := os.ReadFile(p)
		if err != nil {
			res.Output = "edit_file read error: " + err.Error()
			return res
		}
		src := string(b)
		if !strings.Contains(src, args.OldStr) {
			res.Output = "edit_file error: target substring not found"
			return res
		}
		updated := strings.Replace(src, args.OldStr, args.NewStr, 1)
		if err := os.WriteFile(p, []byte(updated), 0o644); err != nil {
			res.Output = "edit_file write error: " + err.Error()
			return res
		}
		rel := filepath.ToSlash(filepath.Clean(args.Path))
		rt.MutatedFiles[rel] = true
		res.OK = true
		res.MutatedFile = rel
		res.Output = fmt.Sprintf("edited %s", rel)
		return res

	case "bash":
		var args struct {
			Command string `json:"command"`
		}
		if err := json.Unmarshal(call.Args, &args); err != nil {
			res.Output = "invalid bash args: " + err.Error()
			return res
		}
		cmdStr := strings.TrimSpace(args.Command)
		if cmdStr == "" {
			res.Output = "empty bash command"
			return res
		}
		// Reject obvious attempts to inspect external verifier/reference_patches/sibling arms.
		lowerCmd := strings.ToLower(cmdStr)
		for _, blocked := range []string{"verifiers/", "reference_patches/", "verify_s1_", "silent_control", "inject_hint", "placebo_hint", "../"} {
			if strings.Contains(lowerCmd, blocked) {
				res.BlockedBySandbox = true
				res.Output = fmt.Sprintf("sandbox violation: blocked reference %q in bash command", blocked)
				return res
			}
		}
		armTmp := filepath.Join(filepath.Dir(rt.ArmHomeDir), "tmp")
		if err := os.MkdirAll(armTmp, 0o755); err != nil {
			res.Output = "sandbox tmp mkdir error: " + err.Error()
			return res
		}
		if err := os.MkdirAll(rt.ArmHomeDir, 0o755); err != nil {
			res.Output = "sandbox home mkdir error: " + err.Error()
			return res
		}
		profile, profErr := BuildAgentSeatbeltProfile(rt.WorkspaceDir, rt.ArmHomeDir, armTmp)
		if profErr != nil {
			res.BlockedBySandbox = true
			res.Output = "sandbox profile error: " + profErr.Error()
			return res
		}
		sbBin, sbArgs, sbErr := wrapWithSeatbelt(profile, "/bin/sh", "-c", cmdStr)
		if sbErr != nil {
			res.BlockedBySandbox = true
			res.Output = sbErr.Error()
			return res
		}
		env := []string{
			"PATH=" + os.Getenv("PATH"),
			"HOME=" + rt.ArmHomeDir,
			"TMPDIR=" + armTmp,
			"PYTHONDONTWRITEBYTECODE=1",
		}
		for k, v := range rt.EnvWhitelist {
			env = append(env, k+"="+v)
		}
		procRes := runCommandWithProcessGroup(ctx, 15*time.Second, rt.WorkspaceDir, env, sbBin, sbArgs...)
		res.Output = rt.normalizeWorkspaceOutput(procRes.Output)
		if strings.Contains(res.Output, "Operation not permitted") {
			res.BlockedBySandbox = true
		}
		if procRes.LaunchErr != nil {
			if res.Output == "" {
				res.Output = rt.normalizeWorkspaceOutput(procRes.LaunchErr.Error())
			}
			return res
		}
		if procRes.TimedOut {
			if res.Output == "" {
				res.Output = "command timed out (process group terminated)"
			}
			return res
		}
		if procRes.Canceled {
			if res.Output == "" {
				res.Output = "command canceled"
			}
			return res
		}
		if procRes.ExitCode == 0 {
			res.OK = true
		} else if res.Output == "" {
			res.Output = fmt.Sprintf("exit status %d", procRes.ExitCode)
		}
		return res

	case "recall":
		// Identical active Recall tool across ALL arms (Owner §6).
		var args struct {
			Query string `json:"query"`
		}
		if err := json.Unmarshal(call.Args, &args); err != nil {
			res.Output = "invalid recall args: " + err.Error()
			return res
		}
		qTokens := strings.Fields(strings.ToLower(args.Query))
		type recallHit struct {
			LocatorRef string `json:"locatorRef"`
			SessionID  string `json:"sessionId"`
			ErrorClass string `json:"errorClass"`
			Summary    string `json:"summary"`
		}
		var hits []recallHit
		for _, p := range rt.Precedents {
			if p.Fenced || rt.LiveFenced[p.SessionID] {
				continue
			}
			hay := strings.ToLower(p.ErrorClass + " " + p.Summary)
			matched := len(qTokens) == 0
			for _, tok := range qTokens {
				if len(tok) >= 3 && strings.Contains(hay, tok) {
					matched = true
					break
				}
			}
			if matched {
				hits = append(hits, recallHit{
					LocatorRef: p.LocatorRef,
					SessionID:  p.SessionID,
					ErrorClass: p.ErrorClass,
					Summary:    p.Summary,
				})
			}
		}
		b, _ := json.Marshal(map[string]any{"hits": hits})
		res.OK = true
		res.Output = string(b)
		return res

	case "read_precedent":
		// Authorized isolated locator resolver (live fence check + audit log; never bypasses ID-10 into prod).
		var args struct {
			LocatorRef string `json:"locator_ref"`
		}
		if err := json.Unmarshal(call.Args, &args); err != nil {
			res.Output = "invalid read_precedent args: " + err.Error()
			return res
		}
		ref := strings.TrimSpace(args.LocatorRef)
		for _, p := range rt.Precedents {
			if p.LocatorRef != ref {
				continue
			}
			if p.Fenced || rt.LiveFenced[p.SessionID] {
				rt.ExposureLog = append(rt.ExposureLog, ExposureAuditRecord{
					Arm: rt.Arm, LocatorRef: ref, SessionID: p.SessionID, Allowed: false, Reason: "withheld_by_privacy_fence",
				})
				res.Output = "WITHHELD: precedent source is privacy-fenced"
				return res
			}
			rt.ExposureLog = append(rt.ExposureLog, ExposureAuditRecord{
				Arm: rt.Arm, LocatorRef: ref, SessionID: p.SessionID, Allowed: true, Reason: "authorized_isolated_synthetic_precedent",
			})
			res.OK = true
			res.ResolvedLocator = ref
			res.ResolvedSession = p.SessionID
			res.Output = fmt.Sprintf("[precedent %s | session=%s | source=%s]\n%s",
				p.LocatorRef, p.SessionID, p.SourceTag, p.Body)
			return res
		}
		rt.ExposureLog = append(rt.ExposureLog, ExposureAuditRecord{
			Arm: rt.Arm, LocatorRef: ref, Allowed: false, Reason: "locator_not_authorized_for_task",
		})
		res.Output = "NOT_FOUND: locator not in authorized isolated precedent store"
		return res

	default:
		res.Output = fmt.Sprintf("unknown tool %q", call.Name)
		return res
	}
}

package exp002r

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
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
	OutputTruncated  bool   `json:"outputTruncated,omitempty"`
	MutatedFile      string `json:"mutatedFile,omitempty"`
	ResolvedLocator  string `json:"resolvedLocator,omitempty"`
	ResolvedSession  string `json:"resolvedSession,omitempty"`
	BlockedBySandbox bool   `json:"blockedBySandbox,omitempty"`
	Infrastructure   bool   `json:"infrastructure,omitempty"`
	TimedOut         bool   `json:"timedOut,omitempty"`
	Canceled         bool   `json:"canceled,omitempty"`
	ExitCode         *int   `json:"exitCode,omitempty"`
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
	// A completed shell job cannot leave a second process running. Keep
	// descriptor-relative file operations exclusive with shell jobs as well.
	mu         sync.Mutex
	jobUnknown bool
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

// StandardToolNames returns the exact sorted tool set shared identically by every arm (Owner §6).
func StandardToolNames() []string {
	return []string{"bash", "edit_file", "read_file", "read_precedent", "recall", "write_file"}
}

const maxToolFileBytes = 1 << 20

var errToolFilePolicy = errors.New("sandbox file policy violation")

// toolRelativePath validates a model-supplied workspace path. Writers (write_file, edit_file)
// additionally may not touch Git control metadata: any component naming .git (case-folded, HFS+
// ignorable code points removed) is refused (OPUS-FINAL-SNAPSHOT-01). Aliases cannot bypass this:
// openToolParent refuses symlinked directories and writeToolFile refuses symlinked, hardlinked or
// special leaves and replaces only the directory entry.
func (rt *IsolatedToolRuntime) toolRelativePath(rel string, write bool) (string, error) {
	if strings.TrimSpace(rel) == "" || strings.IndexByte(rel, 0) >= 0 || filepath.IsAbs(rel) {
		return "", fmt.Errorf("%w: expected a relative workspace path", errToolFilePolicy)
	}
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if part == ".." {
			return "", fmt.Errorf("%w: parent traversal forbidden", errToolFilePolicy)
		}
	}
	cleaned := filepath.ToSlash(filepath.Clean(rel))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("%w: expected a workspace file", errToolFilePolicy)
	}
	for _, forb := range rt.ForbiddenPaths {
		nf := strings.TrimSuffix(filepath.ToSlash(forb), "/")
		if nf == "" {
			continue
		}
		if strings.Contains(cleaned, nf) {
			return "", fmt.Errorf("%w: path %q matches forbidden %q", errToolFilePolicy, rel, forb)
		}
	}
	if write && slices.ContainsFunc(strings.Split(cleaned, "/"), isGitControlComponent) {
		return "", fmt.Errorf("%w: path %q is Git control metadata (.git is read-only to agent tools)", errToolFilePolicy, rel)
	}
	return cleaned, nil
}

// Execute runs one tool call inside the arm's isolated sandbox.
func (rt *IsolatedToolRuntime) Execute(ctx context.Context, call ToolCall) ToolExecutionResult {
	res := ToolExecutionResult{CallID: call.ID, Name: call.Name}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.jobUnknown {
		res.Infrastructure = true
		res.Output = "previous sandbox job could not be established empty"
		return res
	}
	switch call.Name {
	case "read_file":
		var args struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal(call.Args, &args); err != nil {
			res.Output = "invalid read_file args: " + err.Error()
			return res
		}
		rel, err := rt.toolRelativePath(args.Path, false)
		if err != nil {
			return rt.toolFileError(res, err)
		}
		parent, leaf, err := openToolParent(rt.WorkspaceDir, rel, false)
		if err != nil {
			return rt.toolFileError(res, err)
		}
		defer closeToolParent(parent)
		b, err := readToolFile(parent, leaf)
		if err != nil {
			return rt.toolFileError(res, err)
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
		rel, err := rt.toolRelativePath(args.Path, true)
		if err != nil {
			return rt.toolFileError(res, err)
		}
		if len(args.Content) > maxToolFileBytes {
			return rt.toolFileError(res, errors.New("content exceeds tool size limit"))
		}
		parent, leaf, err := openToolParent(rt.WorkspaceDir, rel, true)
		if err != nil {
			return rt.toolFileError(res, err)
		}
		defer closeToolParent(parent)
		if err := writeToolFile(parent, leaf, args.Content); err != nil {
			return rt.toolFileError(res, err)
		}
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
		rel, err := rt.toolRelativePath(args.Path, true)
		if err != nil {
			return rt.toolFileError(res, err)
		}
		parent, leaf, err := openToolParent(rt.WorkspaceDir, rel, false)
		if err != nil {
			return rt.toolFileError(res, err)
		}
		defer closeToolParent(parent)
		b, err := readToolFile(parent, leaf)
		if err != nil {
			return rt.toolFileError(res, err)
		}
		src := string(b)
		if !strings.Contains(src, args.OldStr) {
			res.Output = "edit_file error: target substring not found"
			return res
		}
		updated := strings.Replace(src, args.OldStr, args.NewStr, 1)
		if err := writeToolFile(parent, leaf, updated); err != nil {
			return rt.toolFileError(res, err)
		}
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
			res.Infrastructure = true
			res.Output = "sandbox tmp mkdir error: " + err.Error()
			return res
		}
		if err := os.MkdirAll(rt.ArmHomeDir, 0o755); err != nil {
			res.Infrastructure = true
			res.Output = "sandbox home mkdir error: " + err.Error()
			return res
		}
		profile, profErr := BuildAgentSeatbeltProfile(rt.WorkspaceDir, rt.ArmHomeDir, armTmp)
		if profErr != nil {
			res.Infrastructure = true
			res.BlockedBySandbox = true
			res.Output = "sandbox profile error: " + profErr.Error()
			return res
		}
		python, err := stagePythonPath()
		if err != nil {
			res.Infrastructure = true
			res.Output = err.Error()
			return res
		}
		dir, err := filepath.Abs(rt.WorkspaceDir)
		if err != nil {
			res.Infrastructure = true
			res.Output = err.Error()
			return res
		}
		env := []string{
			"PATH=" + filepath.Dir(python) + ":/usr/bin:/bin",
			"HOME=" + rt.ArmHomeDir,
			"TMPDIR=" + armTmp,
			"PYTHONDONTWRITEBYTECODE=1",
		}
		for _, k := range []string{"LC_ALL", "LANG", "TZ"} {
			if v, ok := rt.EnvWhitelist[k]; ok {
				env = append(env, k+"="+v)
			}
		}
		// Bash may exec a single final command in place. Shell operations
		// requiring a subprocess (pipes, background jobs, multiple external
		// commands) are not supported; the kernel enforces that boundary.
		exe, argv := "/bin/bash", []string{"--noprofile", "--norc", "-c", cmdStr}
		if cmdStr == stageUnittestCommand {
			exe, argv = python, stageUnittestArgs()
		}
		procRes := runSandboxedCommand(ctx, 15*time.Second, dir, env, profile, exe, argv...)
		res.TimedOut, res.Canceled = procRes.TimedOut, procRes.Canceled
		res.OutputTruncated = procRes.OutputTruncated
		if !procRes.JobEmpty {
			rt.jobUnknown = true
		}
		if err := errors.Join(procRes.LaunchErr, procRes.CleanupErr, procRes.InfraErr); err != nil || !procRes.Started || !procRes.JobEmpty {
			res.Infrastructure = true
			res.BlockedBySandbox = errors.Is(err, ErrSandboxProfile) || errors.Is(err, ErrSandboxUnavailable)
			res.Output = "sandbox job status unconfirmed"
			if err != nil {
				res.Output = err.Error()
			}
			return res
		}
		res.Output = procRes.Output
		if procRes.TimedOut {
			if res.Output == "" {
				res.Output = "command timed out (sandbox job reaped)"
			}
			return res
		}
		if procRes.Canceled {
			if res.Output == "" {
				res.Output = "command canceled"
			}
			return res
		}
		if procRes.Signal != 0 {
			res.Infrastructure = true
			message := "command terminated by signal " + procRes.Signal.String()
			if res.Output == "" {
				res.Output = message
			} else {
				res.Output += "\n" + message
			}
			return res
		}
		if procRes.ExitCode < 0 {
			res.Infrastructure = true
			res.Output = "sandbox job did not yield a normal exit status"
			return res
		}
		res.ExitCode = &procRes.ExitCode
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

func (rt *IsolatedToolRuntime) toolFileError(res ToolExecutionResult, err error) ToolExecutionResult {
	res.BlockedBySandbox = errors.Is(err, errToolFilePolicy)
	res.Output = res.Name + " error: " + err.Error()
	return res
}

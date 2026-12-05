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
	// Disposition and DispositionReason are set only from trusted harness state:
	// argument validation, harness policy decisions, sandbox launch evidence,
	// the structured wait status and the pre-launch single-process prediction.
	// Tool output text never takes part.
	Disposition       ToolDisposition       `json:"disposition"`
	DispositionReason ToolDispositionReason `json:"dispositionReason,omitempty"`
	// SchemaErrorCode records a closed fixed-enum L2 tool-argument schema error
	// (ToolArgSchema*) when Disposition == ToolDispositionUnsupportedCapability.
	SchemaErrorCode string `json:"schemaErrorCode,omitempty"`
}

// ToolDisposition classifies one tool result. Only ToolDispositionDomainFailure
// (of a non-read-only bash command) may define t* or drive precedent matching;
// the rule is the same for the prefork stream and every arm.
type ToolDisposition string

const (
	// The call completed successfully.
	ToolDispositionOK ToolDisposition = "ok"
	// bash: the sandbox job started, was reaped with an empty job, exited
	// normally with a non-zero status, its output is complete, and the failure
	// is not attributed to the single-process policy.
	ToolDispositionDomainFailure ToolDisposition = "domain_failure"
	// A file, recall or precedent tool passed every policy check but its
	// operation failed (missing file, substring not found, unknown or fenced locator).
	ToolDispositionToolOperationFailed ToolDisposition = "tool_operation_failed"
	// The call asked for something the tool interface does not offer (unknown
	// tool, malformed arguments, empty command); nothing ran.
	ToolDispositionUnsupportedCapability ToolDisposition = "unsupported_capability"
	// The isolation policy refused the call: a harness pre-launch decision or a
	// kernel single-process denial (see DispositionReason). BlockedBySandbox is set.
	ToolDispositionSandboxPolicyDenied ToolDisposition = "sandbox_policy_denied"
	// The sandbox could not be established for the call (profile build or
	// authenticated launch failed); the payload never ran. Infrastructure is set.
	ToolDispositionSandboxLaunchFailure ToolDisposition = "sandbox_launch_failure"
	// Harness or host failure around the call (directories, interpreter,
	// unconfirmed job cleanup, abnormal termination). Infrastructure is set.
	ToolDispositionInfrastructureFailure ToolDisposition = "infrastructure_failure"
	ToolDispositionTimeout               ToolDisposition = "timeout"
	ToolDispositionCanceled              ToolDisposition = "canceled"
	// bash exited non-zero but the retained output was truncated, so the
	// diagnostic is incomplete.
	ToolDispositionOutputTruncated ToolDisposition = "output_truncated"
)

// ToolDispositionReason names the policy behind ToolDispositionSandboxPolicyDenied.
type ToolDispositionReason string

const (
	// Harness pre-launch refusal of a bash command naming a forbidden reference.
	ReasonForbiddenReference ToolDispositionReason = "forbidden_reference"
	// Harness refusal of a file tool path outside the workspace policy.
	ReasonFilePathPolicy ToolDispositionReason = "file_path_policy"
	// The command needed /bin/bash to create a child process and bash exited
	// with its fork-failure status 128.
	ReasonShellProcessCreationDenied ToolDispositionReason = "shell_process_creation_denied"
	// The command started a program that needs a child process (nested shell,
	// xargs, time, eval/source/trap) and it exited non-zero.
	ReasonChildProcessProgramDenied ToolDispositionReason = "child_process_program_denied"
	// The command ran an Apple developer-tool shim (e.g. /usr/bin/git), which
	// cannot locate its tool without spawning xcodebuild.
	ReasonXcselectShimUnavailable ToolDispositionReason = "xcselect_shim_unavailable"
	// Stage 1B prefork isolation: recall / read_precedent are forbidden before fork point t0/t*.
	ReasonPrecedentIsolation ToolDispositionReason = "prefork_precedent_isolation"
)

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
	// PrecedentAccessDisabled enforces strict prefork historical precedent
	// isolation (Stage 1B): recall and read_precedent are refused fail-closed
	// with zero exposure before branching.
	PrecedentAccessDisabled bool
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

// PreforkIsolatedToolNames returns the sorted tool set with historical precedent
// tools (recall, read_precedent) excluded for Stage 1B prefork isolation.
func PreforkIsolatedToolNames() []string {
	return []string{"bash", "edit_file", "read_file", "write_file"}
}

var standardToolSchemaMap = openAIToolSchemas(StandardOpenAITools(nil))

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
		return res.as(ToolDispositionInfrastructureFailure)
	}
	// Layer 2 (tool-argument schema validation): verify closed per-tool schema
	// BEFORE any file access, bash spawn, or precedent exposure audit occurs.
	// Any schema violation returns ToolDispositionUnsupportedCapability with a
	// safe, schema-derived ToolResult error and ZERO side effects.
	if schema, ok := standardToolSchemaMap[call.Name]; ok {
		if code, msg := validateToolArgsL2(call.Name, call.Args, schema); code != "" {
			res.SchemaErrorCode = code
			res.Output = msg
			return res.as(ToolDispositionUnsupportedCapability)
		}
	}
	switch call.Name {
	case "read_file":
		var args struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal(call.Args, &args); err != nil {
			res.Output = "invalid read_file args: " + err.Error()
			return res.as(ToolDispositionUnsupportedCapability)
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
		return res.as(ToolDispositionOK)

	case "write_file":
		var args struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		if err := json.Unmarshal(call.Args, &args); err != nil {
			res.Output = "invalid write_file args: " + err.Error()
			return res.as(ToolDispositionUnsupportedCapability)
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
		return res.as(ToolDispositionOK)

	case "edit_file":
		var args struct {
			Path   string `json:"path"`
			OldStr string `json:"old_str"`
			NewStr string `json:"new_str"`
		}
		if err := json.Unmarshal(call.Args, &args); err != nil {
			res.Output = "invalid edit_file args: " + err.Error()
			return res.as(ToolDispositionUnsupportedCapability)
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
			return res.as(ToolDispositionToolOperationFailed)
		}
		updated := strings.Replace(src, args.OldStr, args.NewStr, 1)
		if err := writeToolFile(parent, leaf, updated); err != nil {
			return rt.toolFileError(res, err)
		}
		rt.MutatedFiles[rel] = true
		res.OK = true
		res.MutatedFile = rel
		res.Output = fmt.Sprintf("edited %s", rel)
		return res.as(ToolDispositionOK)

	case "bash":
		var args struct {
			Command string `json:"command"`
		}
		if err := json.Unmarshal(call.Args, &args); err != nil {
			res.Output = "invalid bash args: " + err.Error()
			return res.as(ToolDispositionUnsupportedCapability)
		}
		cmdStr := strings.TrimSpace(args.Command)
		if cmdStr == "" {
			res.Output = "empty bash command"
			return res.as(ToolDispositionUnsupportedCapability)
		}
		// Reject obvious attempts to inspect external verifier/reference_patches/sibling arms.
		lowerCmd := strings.ToLower(cmdStr)
		for _, blocked := range []string{"verifiers/", "reference_patches/", "verify_s1_", "silent_control", "inject_hint", "placebo_hint", "../"} {
			if strings.Contains(lowerCmd, blocked) {
				res.Output = fmt.Sprintf("sandbox violation: blocked reference %q in bash command", blocked)
				return res.denied(ReasonForbiddenReference)
			}
		}
		armTmp := filepath.Join(filepath.Dir(rt.ArmHomeDir), "tmp")
		if err := os.MkdirAll(armTmp, 0o755); err != nil {
			res.Infrastructure = true
			res.Output = "sandbox tmp mkdir error: " + err.Error()
			return res.as(ToolDispositionInfrastructureFailure)
		}
		if err := os.MkdirAll(rt.ArmHomeDir, 0o755); err != nil {
			res.Infrastructure = true
			res.Output = "sandbox home mkdir error: " + err.Error()
			return res.as(ToolDispositionInfrastructureFailure)
		}
		profile, profErr := BuildAgentSeatbeltProfile(rt.WorkspaceDir, rt.ArmHomeDir, armTmp)
		if profErr != nil {
			res.Infrastructure = true
			res.BlockedBySandbox = true
			res.Output = "sandbox profile error: " + profErr.Error()
			return res.as(ToolDispositionSandboxLaunchFailure)
		}
		python, err := stagePythonPath()
		if err != nil {
			res.Infrastructure = true
			res.Output = err.Error()
			return res.as(ToolDispositionInfrastructureFailure)
		}
		dir, err := filepath.Abs(rt.WorkspaceDir)
		if err != nil {
			res.Infrastructure = true
			res.Output = err.Error()
			return res.as(ToolDispositionInfrastructureFailure)
		}
		pathDirs := sandboxBashPATH(python)
		env := []string{
			"PATH=" + strings.Join(pathDirs, ":"),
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
		// commands) are not supported; the kernel enforces that boundary. The
		// harness predicts such shapes before launch (EXP002R-LIMIT-SINGLEPROC)
		// so a denial is never scored as a domain failure; the command itself
		// runs unchanged.
		exe, argv := "/bin/bash", []string{"--noprofile", "--norc", "-c", cmdStr}
		var shape bashProcessShape
		if cmdStr == stageUnittestCommand {
			exe, argv = python, stageUnittestArgs()
		} else {
			shape = classifyBashProcessShape(cmdStr, sandboxShimCheck(dir, pathDirs))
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
			switch {
			case !procRes.JobEmpty || procRes.CleanupErr != nil || procRes.InfraErr != nil:
				return res.as(ToolDispositionInfrastructureFailure)
			case procRes.Canceled:
				return res.as(ToolDispositionCanceled)
			case procRes.TimedOut:
				return res.as(ToolDispositionTimeout)
			}
			return res.as(ToolDispositionSandboxLaunchFailure)
		}
		res.Output = procRes.Output
		if procRes.TimedOut {
			if res.Output == "" {
				res.Output = "command timed out (sandbox job reaped)"
			}
			return res.as(ToolDispositionTimeout)
		}
		if procRes.Canceled {
			if res.Output == "" {
				res.Output = "command canceled"
			}
			return res.as(ToolDispositionCanceled)
		}
		if procRes.Signal != 0 {
			res.Infrastructure = true
			message := "command terminated by signal " + procRes.Signal.String()
			if res.Output == "" {
				res.Output = message
			} else {
				res.Output += "\n" + message
			}
			return res.as(ToolDispositionInfrastructureFailure)
		}
		if procRes.ExitCode < 0 {
			res.Infrastructure = true
			res.Output = "sandbox job did not yield a normal exit status"
			return res.as(ToolDispositionInfrastructureFailure)
		}
		res.ExitCode = &procRes.ExitCode
		if procRes.ExitCode == 0 {
			res.OK = true
			return res.as(ToolDispositionOK)
		}
		if res.Output == "" {
			res.Output = fmt.Sprintf("exit status %d", procRes.ExitCode)
		}
		if reason := shape.singleProcessDenialReason(procRes.ExitCode); reason != "" {
			if !strings.HasSuffix(res.Output, "\n") {
				res.Output += "\n"
			}
			res.Output += singleProcessRefusalNotice
			return res.denied(reason)
		}
		if res.OutputTruncated {
			return res.as(ToolDispositionOutputTruncated)
		}
		return res.as(ToolDispositionDomainFailure)

	case "recall":
		if rt.PrecedentAccessDisabled {
			res.Output = "sandbox violation: recall is disabled prior to fork (prefork precedent isolation)"
			return res.denied(ReasonPrecedentIsolation)
		}
		// Identical active Recall tool across ALL arms (Owner §6).
		var args struct {
			Query string `json:"query"`
		}
		if err := json.Unmarshal(call.Args, &args); err != nil {
			res.Output = "invalid recall args: " + err.Error()
			return res.as(ToolDispositionUnsupportedCapability)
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
		return res.as(ToolDispositionOK)

	case "read_precedent":
		if rt.PrecedentAccessDisabled {
			res.Output = "sandbox violation: read_precedent is disabled prior to fork (prefork precedent isolation)"
			return res.denied(ReasonPrecedentIsolation)
		}
		// Authorized isolated locator resolver (live fence check + audit log; never bypasses ID-10 into prod).
		var args struct {
			LocatorRef string `json:"locator_ref"`
		}
		if err := json.Unmarshal(call.Args, &args); err != nil {
			res.Output = "invalid read_precedent args: " + err.Error()
			return res.as(ToolDispositionUnsupportedCapability)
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
				return res.as(ToolDispositionToolOperationFailed)
			}
			rt.ExposureLog = append(rt.ExposureLog, ExposureAuditRecord{
				Arm: rt.Arm, LocatorRef: ref, SessionID: p.SessionID, Allowed: true, Reason: "authorized_isolated_synthetic_precedent",
			})
			res.OK = true
			res.ResolvedLocator = ref
			res.ResolvedSession = p.SessionID
			res.Output = fmt.Sprintf("[precedent %s | session=%s | source=%s]\n%s",
				p.LocatorRef, p.SessionID, p.SourceTag, p.Body)
			return res.as(ToolDispositionOK)
		}
		rt.ExposureLog = append(rt.ExposureLog, ExposureAuditRecord{
			Arm: rt.Arm, LocatorRef: ref, Allowed: false, Reason: "locator_not_authorized_for_task",
		})
		res.Output = "NOT_FOUND: locator not in authorized isolated precedent store"
		return res.as(ToolDispositionToolOperationFailed)

	default:
		res.Output = fmt.Sprintf("unknown tool %q", call.Name)
		return res.as(ToolDispositionUnsupportedCapability)
	}
}

func (rt *IsolatedToolRuntime) toolFileError(res ToolExecutionResult, err error) ToolExecutionResult {
	res.Output = res.Name + " error: " + err.Error()
	if errors.Is(err, errToolFilePolicy) {
		return res.denied(ReasonFilePathPolicy)
	}
	return res.as(ToolDispositionToolOperationFailed)
}

func (res ToolExecutionResult) as(d ToolDisposition) ToolExecutionResult {
	res.Disposition = d
	return res
}

// denied records a sandbox policy refusal with its structured reason.
func (res ToolExecutionResult) denied(reason ToolDispositionReason) ToolExecutionResult {
	res.BlockedBySandbox = true
	res.Disposition, res.DispositionReason = ToolDispositionSandboxPolicyDenied, reason
	return res
}

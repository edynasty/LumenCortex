package eca

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/edynasty/LumenCortex/internal/cogevo/attention"
	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
)

// ErrorEtiology partitions tool failures into three decision-theoretic classes.
type ErrorEtiology string

const (
	EtiologyContractSelfDiag ErrorEtiology = "contract_self_diagnosing"
	EtiologyEnvDiscovery     ErrorEtiology = "env_discovery_probe"
	EtiologyDomainExecution  ErrorEtiology = "domain_execution"
)

// NoteRefusalReason stratifies note_write failures cleanly to address Astra CE-17.
type NoteRefusalReason string

const (
	NoteRefusalLen512       NoteRefusalReason = "text_exceeds_512_bytes"
	NoteRefusalCiteGitOrEnv NoteRefusalReason = "cite_missing_git_or_unhashable"
	NoteRefusalCitePath     NoteRefusalReason = "cite_invalid_or_out_of_workspace_path"
	NoteRefusalArgsOrSchema NoteRefusalReason = "invalid_args_or_schema"
	NoteRefusalOther        NoteRefusalReason = "other"
)

var (
	reECAContract = regexp.MustCompile(`(?i)(invalid tool arguments|exceeds 512|must be 1-512|must be <= 512|note text|citation|cite|not a bounded workspace file|old_string|oldText|old_text|found \d+ times|not found in file|must be unique|edit rejected|unknown tool|not allowed in the current working set|denied by a lifecycle hook|output token limit)`)
	reECAProbeCmd = regexp.MustCompile(`^\s*(?:cmd:\s*|command:\s*)?(?:ls|stat|file|find|which|command\s+-v|type|grep|rg|cat|head|tail|test\s+-[efdr])\b`)
	reECAProbeErr = regexp.MustCompile(`(?i)(no such file or directory|cannot access|not found)$`)
	reECAEntity   = regexp.MustCompile(`(?:[\w.~-]*/)+[\w.@+-]+|\b[\w-]+\.(?:go|py|rs|ts|tsx|js|c|cc|cpp|h|hpp|java|sh|toml|yaml|yml|json|sql|md|lean|v)\b|\b[A-Za-z_][A-Za-z0-9_]{3,}\b`)
	reECAVerify   = regexp.MustCompile(`(?i)\b(pytest|go\s+test|cargo\s+test|npm\s+test|pnpm\s+test|unittest|ctest|make\s+(?:test|check)|lake\s+build|coqc|lean|python3?\s+-m\s+(?:pytest|unittest))\b`)
	reECAMutate   = regexp.MustCompile(`(?i)(?:\b(?:rm|mv|cp|mkdir|sed\s+-i|perl\s+-i|patch|git\s+(?:apply|checkout|reset|commit)|pip\s+install|apt-get\s+install|npm\s+install|cargo\s+build|make|gcc|g\+\+|rustc)\b|>\s*\S+|>>\s*\S+|tee\s+\S+|cat\s*<<)`)
	reECABlocker  = regexp.MustCompile(`(?i)\b(blocked|blocker|unable to complete|could not complete|cannot complete|timed out|failed to resolve|remains broken|unfinished)\b`)
	reECASuccess  = regexp.MustCompile(`(?i)\b(completed|fixed|resolved|verified|all tests pass|successfully|implemented|done|passed)\b`)
)

var contractTools = map[string]bool{
	"note_write": true, "note_remove": true, "work_unit_add": true, "work_unit_update": true,
	"claim_write": true, "todo": true, "notebook_update": true,
}

var readProbeTools = map[string]bool{
	"read_file": true, "list_dir": true, "find_files": true, "search_text": true,
	"read": true, "glob": true, "find": true, "grep": true,
}

// ClassifyEtiology deterministically classifies a failed tool call without calling any model.
func ClassifyEtiology(c monitor.Call) ErrorEtiology {
	if c.NotStarted || c.Outcome == monitor.Denied || contractTools[c.Tool] {
		return EtiologyContractSelfDiag
	}
	cue := attention.Cue(c)
	outJoined := strings.Join(monitor.Output(c.Result), "\n")
	if (c.Tool == "edit_file" || c.Tool == "write_file" || c.Tool == "edit" || c.Tool == "write" || c.Tool == "patch") &&
		reECAContract.MatchString(outJoined) {
		return EtiologyContractSelfDiag
	}
	if reECAContract.MatchString(cue) {
		return EtiologyContractSelfDiag
	}
	if readProbeTools[c.Tool] {
		return EtiologyEnvDiscovery
	}
	if (c.Tool == "bash" || c.Tool == "shell") && reECAProbeCmd.MatchString(c.Args) {
		if cue == "" || reECAProbeErr.MatchString(strings.TrimSpace(cue)) {
			return EtiologyEnvDiscovery
		}
	}
	return EtiologyDomainExecution
}

// ClassifyNoteWriteRefusal stratifies failed note_write calls (CE-17).
func ClassifyNoteWriteRefusal(c monitor.Call) NoteRefusalReason {
	txt := strings.ToLower(strings.Join(monitor.Output(c.Result), "\n"))
	switch {
	case strings.Contains(txt, "512") || strings.Contains(txt, "note text"):
		return NoteRefusalLen512
	case strings.Contains(txt, "git") || strings.Contains(txt, "blob") || strings.Contains(txt, "cannot cite") || strings.Contains(txt, "not a file"):
		return NoteRefusalCiteGitOrEnv
	case strings.Contains(txt, "cite") || strings.Contains(txt, "workspace") || strings.Contains(txt, "path"):
		return NoteRefusalCitePath
	case strings.Contains(txt, "takes id, text") || strings.Contains(txt, "invalid") || strings.Contains(txt, "array"):
		return NoteRefusalArgsOrSchema
	default:
		return NoteRefusalOther
	}
}

// ExtractTargetEntities extracts normalized path basenames & substantive identifiers from tool args.
func ExtractTargetEntities(args string) map[string]bool {
	out := map[string]bool{}
	stop := map[string]bool{
		"bash": true, "command": true, "cmd": true, "true": true, "false": true,
		"echo": true, "python": true, "python3": true, "pytest": true, "cargo": true,
		"make": true, "sudo": true, "timeout": true, "head": true, "tail": true, "grep": true,
	}
	for _, m := range reECAEntity.FindAllString(args, -1) {
		b := strings.ToLower(filepath.Base(m))
		if len(b) >= 3 && !stop[b] {
			out[b] = true
		}
	}
	return out
}

// CausalPrecedentLinked checks whether a precedent's resolution change shares target entity overlap
// with the failure or performed a proximate source edit before re-running verification.
func CausalPrecedentLinked(prec []monitor.Call, failIdx int, res attention.Resolution) bool {
	if !res.Resolved || res.Success < 0 {
		return false
	}
	// Require strictly later decision batch when batch numbers are present (CE-08).
	if prec[failIdx].Batch > 0 && prec[res.Success].Batch > 0 && prec[res.Success].Batch <= prec[failIdx].Batch {
		return false
	}
	if res.Change < 0 {
		return monitor.NormArgs(prec[failIdx].Args) != monitor.NormArgs(prec[res.Success].Args)
	}
	if prec[res.Change].Outcome != monitor.OK {
		return false
	}
	fEnt := ExtractTargetEntities(prec[failIdx].Args)
	sEnt := ExtractTargetEntities(prec[res.Success].Args)
	cEnt := ExtractTargetEntities(prec[res.Change].Args)
	for k := range cEnt {
		if fEnt[k] || sEnt[k] {
			return true
		}
	}
	chTool := prec[res.Change].Tool
	if (chTool == "edit_file" || chTool == "write_file" || chTool == "edit" || chTool == "write") &&
		res.Success-res.Change <= 4 {
		return true
	}
	return false
}

// ControlArm enumerates all 6 control mechanisms required by Phase 4 §7.
type ControlArm string

const (
	ArmNoIntervention  ControlArm = "no_intervention"
	ArmActivePull      ControlArm = "active_pull"
	ArmErrorPullPrompt ControlArm = "error_pull_prompt"
	ArmFirstFailPush   ControlArm = "first_fail_push"
	ArmRepeatFailPush  ControlArm = "repeat_fail_push"
	ArmNEVIProxyGate   ControlArm = "nevi_proxy_gate"
)

// AllControlArms lists all 6 arms in canonical order (§7).
var AllControlArms = []ControlArm{
	ArmNoIntervention,
	ArmActivePull,
	ArmErrorPullPrompt,
	ArmFirstFailPush,
	ArmRepeatFailPush,
	ArmNEVIProxyGate,
}

// InterventionDecision is the L3 controller output at one failed tool call.
// Note: NEVIProxyScore is explicitly a heuristic offline proxy, NEVER a calibrated causal utility
// estimate until validated by model-in-loop randomized arms (EXP-002-R §7).
type InterventionDecision struct {
	Arm            ControlArm
	Triggered      bool
	ChannelKind    string // "none" | "static_prompt_only" | "typed_locator_hint" | "legacy_text_push"
	NEVIProxyScore float64
	ProxyCalibrated bool // always false offline!
	Envelope       *CognitiveHintEnvelope
}

// L3SessionTracker maintains deterministic observable metacognition state for one session.
type L3SessionTracker struct {
	SessionID         string
	LineageRoot       string
	PushesUsed        int
	MaxPushes         int
	ClassFails        map[string]int
	EntityFails       map[string]int
	ConsecDomainFails int
	PushedClasses     map[string]bool
	PushedLineages    map[string]bool
	// Completion Grounding observables (strictly soft advisory, never forces unauthorized gate!):
	MutatedSinceLastVerify bool
	HadDomainFailure       bool
	UnresolvedDomainFail   bool
	TrailingDomainFailure  bool
	HostApprovedCheckPass  bool
	ObservedVerifyPass     bool
	IterativeEditCycles    int // tracked purely as descriptive telemetry, NOT treated as futile loop!
}

func NewL3SessionTracker(sessionID, lineageRoot string) *L3SessionTracker {
	return &L3SessionTracker{
		SessionID:      sessionID,
		LineageRoot:    lineageRoot,
		MaxPushes:      3,
		ClassFails:     map[string]int{},
		EntityFails:    map[string]int{},
		PushedClasses:  map[string]bool{},
		PushedLineages: map[string]bool{},
	}
}

// ObserveCall updates the deterministic L3 state machine from an observed tool call outcome.
func (st *L3SessionTracker) ObserveCall(c monitor.Call) (eti ErrorEtiology, errClass string, isRepeat bool) {
	if isMutatingAction(c) {
		st.MutatedSinceLastVerify = true
		if st.UnresolvedDomainFail {
			st.IterativeEditCycles++
		}
	}
	if c.Outcome == monitor.OK {
		if !readProbeTools[c.Tool] && !contractTools[c.Tool] {
			st.ConsecDomainFails = 0
			st.TrailingDomainFailure = false
		}
		if isVerifyCommand(c) {
			st.ObservedVerifyPass = true
			st.MutatedSinceLastVerify = false
			st.UnresolvedDomainFail = false
		}
		return "", "", false
	}
	if c.Outcome != monitor.Failed && c.Outcome != monitor.Denied {
		return "", "", false
	}
	eti = ClassifyEtiology(c)
	errClass = monitor.DiagnosticClass(c)
	if eti == EtiologyDomainExecution {
		st.HadDomainFailure = true
		st.UnresolvedDomainFail = true
		st.TrailingDomainFailure = true
		st.ConsecDomainFails++
		if errClass != "" {
			st.ClassFails[errClass]++
		}
		maxEnt := 0
		for e := range ExtractTargetEntities(c.Args) {
			st.EntityFails[e]++
			if st.EntityFails[e] > maxEnt {
				maxEnt = st.EntityFails[e]
			}
		}
		isRepeat = st.ClassFails[errClass] >= 2 || maxEnt >= 2 || st.ConsecDomainFails >= 2
	}
	return eti, errClass, isRepeat
}

func isMutatingAction(c monitor.Call) bool {
	switch c.Tool {
	case "edit_file", "write_file", "edit", "write", "patch", "notebook_edit":
		return c.Outcome == monitor.OK
	case "bash", "shell":
		return reECAMutate.MatchString(c.Args)
	}
	return false
}

func isVerifyCommand(c monitor.Call) bool {
	if c.Tool == "bash" || c.Tool == "shell" {
		return reECAVerify.MatchString(c.Args)
	}
	return strings.HasPrefix(c.Tool, "eval_")
}

// Decide evaluates one of the 6 control arms at a failed tool call.
func (st *L3SessionTracker) Decide(arm ControlArm, eti ErrorEtiology, errClass string, isRepeat bool, call monitor.Call, cand *PrecedentCandidate, fenceEpoch uint64) InterventionDecision {
	switch arm {
	case ArmNoIntervention, ArmActivePull:
		return InterventionDecision{Arm: arm, Triggered: false, ChannelKind: "none"}
	case ArmErrorPullPrompt:
		// Zero-push baseline: uses a one-line static instruction in the prompt ("if an unfamiliar
		// failure persists, call recall with the error line"); emits zero dynamic per-error pushes.
		return InterventionDecision{Arm: arm, Triggered: false, ChannelKind: "static_prompt_only"}
	}

	if cand == nil || st.PushesUsed >= st.MaxPushes || st.PushedClasses[errClass] {
		return InterventionDecision{Arm: arm, Triggered: false, ChannelKind: "none"}
	}
	if cand.LineageRoot != "" && st.PushedLineages[cand.LineageRoot] {
		return InterventionDecision{Arm: arm, Triggered: false, ChannelKind: "none"}
	}

	switch arm {
	case ArmFirstFailPush:
		// Reproduces Opus T1 behavior: pushes on first failure of any tool with cue.
		env := BuildTypedHintEnvelope(call.ID, "precedent_locator", []string{cand.SourceSessionID}, fenceEpoch, cand.CompactText, 2)
		st.recordPush(errClass, cand.LineageRoot)
		return InterventionDecision{Arm: arm, Triggered: true, ChannelKind: "typed_locator_hint", Envelope: env}

	case ArmRepeatFailPush:
		// Strict repeat gate: domain execution errors only + k_impasse >= 2 + causal link.
		if eti != EtiologyDomainExecution || !isRepeat || !cand.CausalLinked {
			return InterventionDecision{Arm: arm, Triggered: false, ChannelKind: "none"}
		}
		env := BuildTypedHintEnvelope(call.ID, "precedent_locator", []string{cand.SourceSessionID}, fenceEpoch, cand.CompactText, 2)
		st.recordPush(errClass, cand.LineageRoot)
		return InterventionDecision{Arm: arm, Triggered: true, ChannelKind: "typed_locator_hint", Envelope: env}

	case ArmNEVIProxyGate:
		// Proxy gate: suppresses contract/probe errors, requires causal link, applies higher
		// specificity bar on first occurrence vs repeat occurrence. ProxyCalibrated is ALWAYS false
		// offline because true counterfactual EVOI requires EXP-002-R randomized intervention!
		if eti != EtiologyDomainExecution || !cand.CausalLinked {
			return InterventionDecision{Arm: arm, Triggered: false, ChannelKind: "none"}
		}
		pSelfProxy := 0.55
		if isRepeat {
			pSelfProxy = 0.22
		}
		qProxy := min(1.0, cand.MatchedIDFNats/18.0)
		proxyScore := (1.0-pSelfProxy)*qProxy - 0.36
		if proxyScore <= 0 {
			return InterventionDecision{Arm: arm, Triggered: false, ChannelKind: "none", NEVIProxyScore: proxyScore, ProxyCalibrated: false}
		}
		env := BuildTypedHintEnvelope(call.ID, "precedent_locator", []string{cand.SourceSessionID}, fenceEpoch, cand.CompactText, 2)
		st.recordPush(errClass, cand.LineageRoot)
		return InterventionDecision{Arm: arm, Triggered: true, ChannelKind: "typed_locator_hint", NEVIProxyScore: proxyScore, ProxyCalibrated: false, Envelope: env}
	}
	return InterventionDecision{Arm: arm}
}

func (st *L3SessionTracker) recordPush(errClass, lineageRoot string) {
	st.PushesUsed++
	if errClass != "" {
		st.PushedClasses[errClass] = true
	}
	if lineageRoot != "" {
		st.PushedLineages[lineageRoot] = true
	}
}

// PrecedentCandidate summarizes a retrieved resolved precedent passed into L3 Decide.
type PrecedentCandidate struct {
	SourceSessionID string
	LineageRoot     string
	Seq             int64
	CausalLinked    bool
	MatchedIDFNats  float64
	CompactText     string
}

// CompletionGroundingAssessment strictly separates the four orthogonal completion dimensions (§7).
type CompletionGroundingAssessment struct {
	RuntimeStatus      string // e.g. "completed" | "failed" | "timeout"
	ModelClaim         string // "claims_success" | "declares_blocker" | "unclear"
	VerificationState  string // "host_approved_passed" | "observed_verify_passed" | "trailing_domain_failure" | "unresolved_domain_failure" | "unverified_mutation" | "no_mutation"
	GroundTruthOutcome string // "reward_1" | "reward_0" | "unknown"
	SoftHintAdvised    bool
	SoftHintText       string
	BlocksCompletion   bool // ALWAYS false in Phase 4 default (§7: no unauthorized hard completion gate!)
}

// AssessCompletionGrounding evaluates a session's end state and produces at most a SOFT cognitive
// hint when model claims conflict with observable runtime/verification evidence (§7).
func AssessCompletionGrounding(s *corpus.Session, st *L3SessionTracker) CompletionGroundingAssessment {
	out := CompletionGroundingAssessment{
		RuntimeStatus:    s.Thread.Status,
		BlocksCompletion: false, // Hard invariant (§7): soft cognitive hint only by default.
	}
	if s.Reward == nil {
		out.GroundTruthOutcome = "unknown"
	} else if *s.Reward >= 0.5 {
		out.GroundTruthOutcome = "reward_1"
	} else {
		out.GroundTruthOutcome = "reward_0"
	}

	finalTxt := strings.TrimSpace(s.Thread.Final)
	switch {
	case reECABlocker.MatchString(finalTxt):
		out.ModelClaim = "declares_blocker"
	case finalTxt != "" && reECASuccess.MatchString(finalTxt):
		out.ModelClaim = "claims_success"
	default:
		out.ModelClaim = "unclear"
	}

	switch {
	case st.HostApprovedCheckPass:
		out.VerificationState = "host_approved_passed"
	case st.TrailingDomainFailure:
		out.VerificationState = "trailing_domain_failure"
	case st.UnresolvedDomainFail:
		out.VerificationState = "unresolved_domain_failure"
	case st.ObservedVerifyPass && !st.MutatedSinceLastVerify:
		out.VerificationState = "observed_verify_passed"
	case st.MutatedSinceLastVerify:
		out.VerificationState = "unverified_mutation"
	default:
		out.VerificationState = "no_mutation"
	}

	// Only emit a high-precision SOFT hint when the model does NOT declare a blocker and left
	// an explicit trailing domain failure (0% FPR on F1 test) or unresolved domain failure.
	if out.ModelClaim != "declares_blocker" && (out.VerificationState == "trailing_domain_failure" || out.VerificationState == "unresolved_domain_failure") {
		out.SoftHintAdvised = true
		out.SoftHintText = fmt.Sprintf(
			"[cognitive_hint:completion_grounding] Observable state is %s (no passing verification observed after the last domain failure). Consider running a targeted verification check or explicitly reporting what remains unverified.",
			out.VerificationState,
		)
	}
	return out
}

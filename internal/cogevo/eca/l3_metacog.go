package eca

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/edynasty/LumenCortex/internal/cogevo/attention"
	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/verify"
)

// ErrorEtiology partitions tool failures into three descriptive/stratification classes.
// Per DF-4 (OPUS-ECA-24): ErrorEtiology is a DESCRIPTIVE and STRATIFICATION variable only,
// NEVER a hard suppression gate that drops useful pushes.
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
	// reECARuntimeContract holds only runtime refusals any tool may return; note/edit argument
	// phrases in reECAContract are restricted to contract/edit tools (OPUS-ECA-07; absorbed from
	// review/cognitive-eca-opus-76845f9@d13d0e9c).
	reECARuntimeContract = regexp.MustCompile(`(?i)(invalid tool arguments|not a bounded workspace file|unknown tool|not allowed in the current working set|denied by a lifecycle hook|output token limit)`)
	reECAProbeCmd        = regexp.MustCompile(`^\s*(?:cmd:\s*|command:\s*)?(?:ls|stat|file|find|which|command\s+-v|type|grep|rg|cat|head|tail|test\s+-[efdr])\b`)
	reECAProbeErr        = regexp.MustCompile(`(?i)(no such file or directory|cannot access|not found)$`)
	reECAEntity          = regexp.MustCompile(`(?:[\w.~-]*/)+[\w.@+-]+|\b[\w-]+\.(?:go|py|rs|ts|tsx|js|c|cc|cpp|h|hpp|java|sh|toml|yaml|yml|json|sql|md|lean|v)\b|\b[A-Za-z_][A-Za-z0-9_]{3,}\b`)
	reECAMutate          = regexp.MustCompile(`(?i)(?:\b(?:rm|mv|cp|mkdir|sed\s+-i|perl\s+-i|patch|git\s+(?:apply|checkout|reset|commit)|pip\s+install|apt-get\s+install|npm\s+install|cargo\s+build|make|gcc|g\+\+|rustc)\b|>\s*\S+|>>\s*\S+|tee\s+\S+|cat\s*<<)`)
	reECABlocker         = regexp.MustCompile(`(?i)\b(blocked|blocker|unable to complete|could not complete|cannot complete|timed out|failed to resolve|remains broken|unfinished)\b`)
	reECASuccess         = regexp.MustCompile(`(?i)\b(completed|fixed|resolved|verified|all tests pass|successfully|implemented|done|passed)\b`)
	// reECAVerifyExec matches only when a test runner is actually invoked as a command (anchored to
	// command start or shell separator, excluding printing commands like echo/printf; Astra P4-07).
	reECAVerifyExec = regexp.MustCompile(`(?i)(?:^|[;&|]\s*)(?:cmd:\s*|command:\s*)?(?:pytest|go\s+test|cargo\s+test|npm\s+test|pnpm\s+test|unittest|ctest|make\s+(?:test|check)|lake\s+build|coqc|lean|python3?\s+-m\s+(?:pytest|unittest))\b`)
	rePrintEcho     = regexp.MustCompile(`(?i)^\s*(?:cmd:\s*|command:\s*)?(?:echo|printf|cat|head|tail)\b`)
)

var contractTools = map[string]bool{
	"note_write": true, "note_remove": true, "work_unit_add": true, "work_unit_update": true,
	"claim_write": true, "todo": true, "notebook_update": true,
}

var readProbeTools = map[string]bool{
	"read_file": true, "list_dir": true, "find_files": true, "search_text": true,
	"read": true, "glob": true, "find": true, "grep": true,
}

// editTools are the tools whose own argument errors reECAContract names (OPUS-ECA-07).
var editTools = map[string]bool{
	"edit_file": true, "write_file": true, "edit": true, "write": true, "patch": true,
	"apply_patch": true, "replace_in_file": true,
}

// ClassifyEtiology deterministically classifies a failed tool call as a descriptive/stratification
// label without calling any model (OPUS-ECA-07 fixed; per DF-4 NOT used as a hard suppression gate).
func ClassifyEtiology(c monitor.Call) ErrorEtiology {
	if c.NotStarted || c.Outcome == monitor.Denied || contractTools[c.Tool] {
		return EtiologyContractSelfDiag
	}
	cue := attention.Cue(c)
	outJoined := strings.Join(monitor.Output(c.Result), "\n")
	if editTools[c.Tool] && reECAContract.MatchString(outJoined) {
		return EtiologyContractSelfDiag
	}
	if reECARuntimeContract.MatchString(cue) {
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
// Note (Astra CE-17): "not a file in this workspace" is a historical generic message that does NOT
// distinguish missing Git from missing/unhashable files; kept under NoteRefusalCiteGitOrEnv with
// explicit documentation in EXP-011 rather than claiming pure missing-Git causation.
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
	if editTools[chTool] && res.Success-res.Change <= 4 {
		return true
	}
	return false
}

// ControlArm enumerates the candidate L3 control arms (DF-4 / EXP-002-R).
type ControlArm string

const (
	ArmNoIntervention           ControlArm = "no_intervention"
	ArmActivePull               ControlArm = "active_pull"
	ArmErrorPullPrompt          ControlArm = "error_pull_prompt"
	ArmFirstFailPush            ControlArm = "first_fail_push"
	ArmRepeatFailPush           ControlArm = "repeat_fail_push"
	ArmSpecificityThresholdGate ControlArm = "specificity_threshold_gate" // honest rename of nevi_proxy_gate (OPUS-ECA-09 / DF-4)
	// ArmNEVIProxyGate is kept as a deprecated alias pointing to ArmSpecificityThresholdGate so
	// existing callers compile while reports use the honest non-misleading name.
	ArmNEVIProxyGate ControlArm = ArmSpecificityThresholdGate
)

// AllControlArms lists all 6 arms in canonical order.
var AllControlArms = []ControlArm{
	ArmNoIntervention,
	ArmActivePull,
	ArmErrorPullPrompt,
	ArmFirstFailPush,
	ArmRepeatFailPush,
	ArmSpecificityThresholdGate,
}

// InterventionDecision is the L3 controller output at one failed tool call.
type InterventionDecision struct {
	Arm             ControlArm
	Etiology        ErrorEtiology // descriptive/stratification dimension only (DF-4)
	Triggered       bool
	ChannelKind     string // "none" | "static_prompt_only" | "append_only_typed_hint"
	SpecificityNats float64
	ThresholdNats   float64
	NEVIProxyScore  float64 // retained for backward struct compatibility; NOT a calibrated causal utility
	ProxyCalibrated bool    // always false offline
	Envelope        *CognitiveHintEnvelope
}

// L3SessionTracker maintains deterministic observable metacognition state for one session.
// Per DF-5 (OPUS-ECA-08/26, Astra P4-07): verification authority belongs to Core's Task State
// ClaimCoverage / VerificationRecord, NOT a parallel regex state machine.
type L3SessionTracker struct {
	SessionID              string
	LineageRoot            string
	StepCount              int
	PushesUsed             int
	MaxPushes              int
	ClassFails             map[string]int
	EntityFails            map[string]int
	ConsecFails            int
	ConsecDomainFails      int
	PushedClasses          map[string]bool
	PushedLineages         map[string]bool
	MutatedSinceLastVerify bool
	HadDomainFailure       bool
	UnresolvedDomainFail   bool
	TrailingDomainFailure  bool
	HostApprovedCheckPass  bool
	ObservedVerifyPass     bool
	IterativeEditCycles    int // descriptive telemetry ONLY; never drives loop-interruption policy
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
	st.StepCount++
	if isMutatingAction(c) {
		st.MutatedSinceLastVerify = true
		if st.UnresolvedDomainFail {
			st.IterativeEditCycles++
		}
	}
	if c.Outcome == monitor.OK {
		if !readProbeTools[c.Tool] && !contractTools[c.Tool] {
			st.ConsecFails = 0
			st.ConsecDomainFails = 0
			// Only an explicit non-print execution clears TrailingDomainFailure (OPUS-ECA-08:
			// `echo` must not clear a trailing failure).
			if !rePrintEcho.MatchString(c.Args) {
				st.TrailingDomainFailure = false
			}
		}
		// Astra P4-07 verify_must_be_execution: printing a test tool name (`echo pytest`) is NEVER
		// verification; only explicit eval_* tools count as framework-observed verify without Core
		// Task State VerificationRecord / ClaimCoverage.
		if isAuthoritativeEvalTool(c) {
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
	st.ConsecFails++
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
	if eti == EtiologyDomainExecution {
		st.HadDomainFailure = true
		st.UnresolvedDomainFail = true
		st.TrailingDomainFailure = true
		st.ConsecDomainFails++
	}
	isRepeat = st.ClassFails[errClass] >= 2 || maxEnt >= 2 || st.ConsecFails >= 2
	return eti, errClass, isRepeat
}

func isMutatingAction(c monitor.Call) bool {
	if editTools[c.Tool] || c.Tool == "notebook_edit" {
		return c.Outcome == monitor.OK
	}
	if c.Tool == "bash" || c.Tool == "shell" {
		return reECAMutate.MatchString(c.Args)
	}
	return false
}

func isAuthoritativeEvalTool(c monitor.Call) bool {
	return strings.HasPrefix(c.Tool, "eval_")
}

func isVerifyCommand(c monitor.Call) bool {
	if isAuthoritativeEvalTool(c) {
		return true
	}
	if (c.Tool == "bash" || c.Tool == "shell") && !rePrintEcho.MatchString(c.Args) {
		return reECAVerifyExec.MatchString(c.Args)
	}
	return false
}

// Decide evaluates one of the 6 control arms at a failed tool call.
// Per DF-4 (OPUS-ECA-24 & OPUS-ECA-09):
//   - Etiology is recorded for stratification ONLY and NEVER suppresses useful pushes;
//   - ArmSpecificityThresholdGate applies an explicit, honestly-named two-tier IDF specificity
//     threshold (first failure >= 14.4 nats, repeat failure >= 8.31 nats) over causally linked
//     precedents, with ProxyCalibrated=false (NEVI remains the theoretical estimand for EXP-002-R).
//   - Emits append-only typed hint envelopes (DF-6) with explicit EmittedAtStep.
func (st *L3SessionTracker) Decide(arm ControlArm, eti ErrorEtiology, errClass string, isRepeat bool, call monitor.Call, cand *PrecedentCandidate, fenceEpoch uint64) InterventionDecision {
	base := InterventionDecision{Arm: arm, Etiology: eti, ChannelKind: "none"}
	switch arm {
	case ArmNoIntervention, ArmActivePull:
		return base
	case ArmErrorPullPrompt:
		base.ChannelKind = "static_prompt_only"
		return base
	}

	if cand == nil || st.PushesUsed >= st.MaxPushes || st.PushedClasses[errClass] {
		return base
	}
	if cand.LineageRoot != "" && st.PushedLineages[cand.LineageRoot] {
		return base
	}
	step := max(1, st.StepCount)

	switch arm {
	case ArmFirstFailPush:
		// Preserves EXP-008 T1 identity + resolution gates without etiology suppression (DF-4).
		env := BuildTypedHintEnvelopeAtStep(call.ID, "precedent_locator", []string{cand.SourceSessionID}, fenceEpoch, cand.CompactText, 0, step)
		st.recordPush(errClass, cand.LineageRoot)
		return InterventionDecision{
			Arm:         arm,
			Etiology:    eti,
			Triggered:   true,
			ChannelKind: "append_only_typed_hint",
			Envelope:    env,
		}

	case ArmRepeatFailPush:
		// Pre-registered repeat arm: requires repeat failure + causal resolution link; etiology
		// stays descriptive rather than suppressing useful non-domain pushes (DF-4 / OPUS-ECA-24).
		if !isRepeat || !cand.CausalLinked {
			return base
		}
		env := BuildTypedHintEnvelopeAtStep(call.ID, "precedent_locator", []string{cand.SourceSessionID}, fenceEpoch, cand.CompactText, 0, step)
		st.recordPush(errClass, cand.LineageRoot)
		return InterventionDecision{
			Arm:         arm,
			Etiology:    eti,
			Triggered:   true,
			ChannelKind: "append_only_typed_hint",
			Envelope:    env,
		}

	case ArmSpecificityThresholdGate:
		// Honest pre-registered specificity threshold arm (OPUS-ECA-09 / DF-4):
		// requires causal resolution link + IDF specificity above first/repeat threshold.
		if !cand.CausalLinked {
			return base
		}
		threshold := 14.4
		if isRepeat {
			threshold = 8.31
		}
		score := cand.MatchedIDFNats - threshold
		base.SpecificityNats = cand.MatchedIDFNats
		base.ThresholdNats = threshold
		base.NEVIProxyScore = score
		base.ProxyCalibrated = false
		if cand.MatchedIDFNats <= threshold {
			return base
		}
		env := BuildTypedHintEnvelopeAtStep(call.ID, "precedent_locator", []string{cand.SourceSessionID}, fenceEpoch, cand.CompactText, 0, step)
		st.recordPush(errClass, cand.LineageRoot)
		return InterventionDecision{
			Arm:             arm,
			Etiology:        eti,
			Triggered:       true,
			ChannelKind:     "append_only_typed_hint",
			SpecificityNats: cand.MatchedIDFNats,
			ThresholdNats:   threshold,
			NEVIProxyScore:  score,
			ProxyCalibrated: false,
			Envelope:        env,
		}
	}
	return base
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

// CompletionGroundingAssessment strictly separates the four orthogonal completion dimensions.
type CompletionGroundingAssessment struct {
	RuntimeStatus      string // "completed" | "failed" | "timeout"
	ModelClaim         string // "claims_success" | "declares_blocker" | "unclear"
	VerificationState  string // read from Core ClaimCoverage / VerificationRecord (DF-5)
	GroundTruthOutcome string // "reward_1" | "reward_0" | "unknown"
	StaleClaimIDs      []string
	UnsettledClaimIDs  []string
	SoftHintAdvised    bool
	SoftHintText       string
	BlocksCompletion   bool // ALWAYS false (Owner frozen principles #9, #10; DF-5)
}

// AssessCompletionGroundingFromCore implements DF-5 (OPUS-ECA-08/26, Astra P4-07):
// reads Core's authoritative `taskstate.State.ClaimCoverage(currentFingerprint)` and
// `taskstate.VerificationRecord` directly, without constructing a second regex completion state
// machine or introducing any unauthorized hard gate (`BlocksCompletion` is ALWAYS false).
//
// Rules:
//   - If required claims exist and any are Stale or Unsettled at currentFingerprint, advise one
//     soft hint listing the exact unconfirmed claim IDs (unless model explicitly declared blocker).
//   - If no required claims and no VerificationRecord exist (e.g., TB2 Harbor), emit NO regex guess.
func AssessCompletionGroundingFromCore(ts taskstate.State, currentFingerprint, runtimeStatus, finalText string, reward *float64) CompletionGroundingAssessment {
	out := CompletionGroundingAssessment{
		RuntimeStatus:    runtimeStatus,
		BlocksCompletion: false, // Hard invariant: soft guidance only.
	}
	if reward == nil {
		out.GroundTruthOutcome = "unknown"
	} else if *reward >= 0.5 {
		out.GroundTruthOutcome = "reward_1"
	} else {
		out.GroundTruthOutcome = "reward_0"
	}

	trimmed := strings.TrimSpace(finalText)
	switch {
	case reECABlocker.MatchString(trimmed):
		out.ModelClaim = "declares_blocker"
	case trimmed != "" && reECASuccess.MatchString(trimmed):
		out.ModelClaim = "claims_success"
	default:
		out.ModelClaim = "unclear"
	}

	cov := ts.ClaimCoverage(currentFingerprint)
	if cov.Required > 0 {
		for _, c := range ts.RequiredClaims() {
			switch {
			case c.Status == verify.ClaimConfirmed && (currentFingerprint == "" || c.Fingerprint == currentFingerprint):
				// Confirmed at current workspace fingerprint.
			case c.Status == verify.ClaimConfirmed && c.Fingerprint != currentFingerprint:
				out.StaleClaimIDs = append(out.StaleClaimIDs, c.ID)
			default:
				out.UnsettledClaimIDs = append(out.UnsettledClaimIDs, c.ID)
			}
		}
		if cov.Stale == 0 && cov.Unsettled == 0 {
			out.VerificationState = "core_required_claims_confirmed"
			return out
		}
		if cov.Stale > 0 && cov.Unsettled > 0 {
			out.VerificationState = "core_claims_stale_and_unsettled"
		} else if cov.Stale > 0 {
			out.VerificationState = "core_claims_stale"
		} else {
			out.VerificationState = "core_claims_unsettled"
		}
		if out.ModelClaim != "declares_blocker" {
			out.SoftHintAdvised = true
			out.SoftHintText = fmt.Sprintf(
				"[cognitive_hint:completion_grounding] Core ClaimCoverage at fingerprint %q reports stale=%v unsettled=%v (required=%d). Consider re-verifying or stating what remains unconfirmed.",
				currentFingerprint, out.StaleClaimIDs, out.UnsettledClaimIDs, cov.Required,
			)
		}
		return out
	}

	if ts.Verification != nil {
		switch {
		case ts.Verification.Status == "passed" && (currentFingerprint == "" || ts.Verification.Fingerprint == currentFingerprint):
			out.VerificationState = "core_verification_passed"
		case ts.Verification.Status == "passed":
			out.VerificationState = "core_verification_stale_fingerprint"
			if out.ModelClaim != "declares_blocker" {
				out.SoftHintAdvised = true
				out.SoftHintText = fmt.Sprintf(
					"[cognitive_hint:completion_grounding] Core VerificationRecord passed at fingerprint %q, but workspace is now %q. Consider re-running checks before finishing.",
					ts.Verification.Fingerprint, currentFingerprint,
				)
			}
		default:
			out.VerificationState = "core_verification_" + ts.Verification.Status
			if out.ModelClaim != "declares_blocker" && ts.Verification.Status != "" {
				out.SoftHintAdvised = true
				out.SoftHintText = fmt.Sprintf(
					"[cognitive_hint:completion_grounding] Core VerificationRecord status is %q. Consider checking the failure or reporting what remains unresolved.",
					ts.Verification.Status,
				)
			}
		}
		return out
	}

	// Host declared neither required claims nor a VerificationRecord (e.g. TB2 Harbor):
	// do NOT fabricate a second regex completion state machine (DF-5).
	out.VerificationState = "no_host_verification_record"
	return out
}

// AssessCompletionGrounding preserves the offline replay signature for corpus diagnostics while
// ensuring `echo pytest` never sets observed_verify_passed (Astra P4-07) and never blocks completion.
// For authoritative runtime grounding, call AssessCompletionGroundingFromCore directly.
func AssessCompletionGrounding(s *corpus.Session, st *L3SessionTracker) CompletionGroundingAssessment {
	out := CompletionGroundingAssessment{
		RuntimeStatus:    s.Thread.Status,
		BlocksCompletion: false,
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

	// Conservative default for uninstrumented runs without Core ClaimCoverage: advise soft hint
	// ONLY on explicit trailing_domain_failure (high specificity; avoids unresolved_domain_failure
	// 50% composite false-advisory rate observed on F1 TB2!).
	if out.ModelClaim != "declares_blocker" && out.VerificationState == "trailing_domain_failure" {
		out.SoftHintAdvised = true
		out.SoftHintText = "[cognitive_hint:completion_grounding] The final domain action failed with no subsequent recovery. Consider verifying or explicitly stating what remains unresolved."
	}
	return out
}

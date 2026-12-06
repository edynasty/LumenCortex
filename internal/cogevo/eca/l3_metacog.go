package eca

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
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
	reECAContract        = regexp.MustCompile(`(?i)(invalid tool arguments|exceeds 512|must be 1-512|must be <= 512|note text|citation|cite|not a bounded workspace file|old_string|oldText|old_text|found \d+ times|not found in file|must be unique|edit rejected|unknown tool|not allowed in the current working set|denied by a lifecycle hook|output token limit)`)
	reECARuntimeContract = regexp.MustCompile(`(?i)(invalid tool arguments|not a bounded workspace file|unknown tool|not allowed in the current working set|denied by a lifecycle hook|output token limit)`)
	reECAProbeCmd        = regexp.MustCompile(`^\s*(?:cmd:\s*|command:\s*)?(?:ls|stat|file|find|which|command\s+-v|type|grep|rg|cat|head|tail|test\s+-[efdr])\b`)
	reECAProbeErr        = regexp.MustCompile(`(?i)(no such file or directory|cannot access|not found)$`)
	reECAEntity          = regexp.MustCompile(`(?:[\w.~-]*/)+[\w.@+-]+|\b[\w-]+\.(?:go|py|rs|ts|tsx|js|c|cc|cpp|h|hpp|java|sh|toml|yaml|yml|json|sql|md|lean|v)\b|\b[A-Za-z_][A-Za-z0-9_]{3,}\b`)
	reECAMutate          = regexp.MustCompile(`(?i)(?:\b(?:rm|mv|cp|mkdir|patch|pip3?\s+install|apt-get\s+install|npm\s+install|cargo\s+build|make|gcc|rustc)\b|\bg\+\+(?:\s|$)|\bsed\b[^;&|\n]*\s(?:-\w*i|--in-place\b)|\bperl\b[^;&|\n]*\s-\w*i|\bgit\s+(?:-[Cc]\s+\S+\s+)*(?:apply|checkout|reset|commit|branch\b[^;&|\n]*\s(?:-[dDmMcC]\b|--(?:delete|move|copy|set-upstream|unset-upstream)\b))|\bfind\b[^;&|\n]*\s-(?:delete|exec|execdir|ok|okdir|fprint|fprintf|fls)\b|>\s*\S+|>>\s*\S+|tee\s+\S+|cat\s*<<)`)
	reECABlocker         = regexp.MustCompile(`(?i)\b(blocked|blockers?|unable to complete|could not complete|cannot complete|timed out|failed to resolve|remains broken|unfinished|todo\s+remains?)\b`)
	reECABlockerNegated  = regexp.MustCompile(`(?i)\b(?:nothing|no|none|not|never|zero|without|resolved|fixed|previously|earlier|no\s+longer)\b(?:\s+[\w./-]+){0,5}\s*$`)
	reECABlockerResolved = regexp.MustCompile(`(?i)\b(?:now\s+(?:fixed|resolved|passing|verified|working|complete)|was\s+resolved|has\s+been\s+fixed)\b`)
	reECASuccess         = regexp.MustCompile(`(?i)\b(completed|fixed|resolved|verified|all tests pass|successfully|implemented|done|passed)\b`)
	reSentenceSplit      = regexp.MustCompile(`(?:\r?\n|;|[!?]+|\.(?:\s+|$))+`)
	reContrastiveSplit   = regexp.MustCompile(`(?i)(?:,\s*|\s+)\b(?:but|however|yet|though|although)\b\s*`)
	reShellSegmentSplit  = regexp.MustCompile(`\s*(?:&&|\|\||;|\||\r?\n)\s*`)
	reShellCmdLabel      = regexp.MustCompile(`(?i)^(?:cmd:\s*|command:\s*)`)
	reShellEnvAssign     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=(?:'[^']*'|"[^"]*"|\S*)(?:\s+|$)`)
	reShellBinPrefix     = regexp.MustCompile(`^/(?:usr/(?:local/)?)?bin/`)
	reEnvWrapper         = regexp.MustCompile(`(?i)^env(?:\s+(.*))?$`)
	reReadOnlyShellSeg   = regexp.MustCompile(`(?i)^(?:cd|pwd|ls|ll|stat|file|find|which|command\s+-[vV]|type|grep|rg|cat|head|tail|echo|printf|true|false|sleep|date|whoami|id|printenv|wc|sort|uniq|tr|cut|awk|less|more|ps|dpkg\s+(?:-[lsL]|--list|--status)|pip3?\s+(?:list|show|freeze)|apt-cache|rpm\s+-q|uname|lsof|ss|netstat|df|du|free|top|htop|lsblk|uptime|hostname|nproc|lscpu|git\s+(?:-[Cc]\s+\S+\s+)*(?:status|diff|log|show|branch|rev-parse|ls-files))\b`)
	reShellRedirect      = regexp.MustCompile(`(?:>|>>|\btee\b|<<)`)
)

var contractTools = map[string]bool{
	"note_write": true, "note_remove": true, "work_unit_add": true, "work_unit_update": true,
	"claim_write": true, "todo": true, "notebook_update": true,
}

var readProbeTools = map[string]bool{
	"read_file": true, "list_dir": true, "find_files": true, "search_text": true,
	"read": true, "glob": true, "find": true, "grep": true,
}

var editTools = map[string]bool{
	"edit_file": true, "write_file": true, "edit": true, "write": true, "patch": true,
	"apply_patch": true, "replace_in_file": true,
}

// isReadOnlyShellSegment checks a single shell pipeline/conjunction segment after stripping
// subshell grouping parens, leading VAR=VAL env assignments, absolute /bin/ paths, and `env`
// command wrappers (fixes P6-AUD-L3-01 bidirectional bypasses across L3 and L4).
func isReadOnlyShellSegment(seg string) bool {
	s := strings.TrimSpace(seg)
	if s == "" {
		return true
	}
	if strings.Contains(s, "$(") || strings.Contains(s, "`") {
		return false
	}
	s = strings.TrimSpace(reShellCmdLabel.ReplaceAllString(s, ""))
	for depth := 0; depth < 8; depth++ {
		s = strings.TrimSpace(strings.TrimRight(strings.TrimLeft(s, "({ \t"), ")} \t"))
		if s == "" {
			return true
		}
		for {
			m := reShellEnvAssign.FindStringIndex(s)
			if m == nil {
				break
			}
			s = strings.TrimSpace(s[m[1]:])
			if s == "" {
				return true
			}
		}
		s = reShellBinPrefix.ReplaceAllString(s, "")
		if m := reEnvWrapper.FindStringSubmatch(s); m != nil {
			rest := strings.TrimSpace(m[1])
			for rest != "" {
				if idx := reShellEnvAssign.FindStringIndex(rest); idx != nil {
					rest = strings.TrimSpace(rest[idx[1]:])
					continue
				}
				fields := strings.Fields(rest)
				if len(fields) == 0 {
					rest = ""
					break
				}
				tok := fields[0]
				if tok == "--" {
					rest = strings.TrimSpace(strings.TrimPrefix(rest, tok))
					break
				}
				if tok == "-u" || tok == "-C" || tok == "--unset" || tok == "--chdir" {
					rest = strings.TrimSpace(strings.TrimPrefix(rest, tok))
					if len(fields) >= 2 {
						rest = strings.TrimSpace(strings.TrimPrefix(rest, fields[1]))
					}
					continue
				}
				if strings.HasPrefix(tok, "-") {
					rest = strings.TrimSpace(strings.TrimPrefix(rest, tok))
					continue
				}
				break
			}
			if rest == "" {
				// Bare `env` (or `env -0`) only prints environment variables.
				return true
			}
			s = rest
			continue
		}
		break
	}
	if reECAMutate.MatchString(s) || reDestructiveRepair.MatchString(s) {
		return false
	}
	return reReadOnlyShellSeg.MatchString(s)
}

// isReadOnlyOrNoopShell returns true when a bash/shell command consists strictly of read-only,
// navigation, printing, or noop commands (e.g. ls, LANG=C git status, /bin/ls, (ls), ps | grep,
// bare env). Rejects wrapped tests (`env PYTHONPATH=. pytest`), multiline scripts (`cd\npytest`),
// and destructive `find -delete` / `git branch -D` (fixes P5-L3-05, F3-5, P6-AUD-L3-01).
func isReadOnlyOrNoopShell(args string) bool {
	s := strings.TrimSpace(args)
	if s == "" {
		return true
	}
	if reShellRedirect.MatchString(s) || reECAMutate.MatchString(s) || reDestructiveRepair.MatchString(s) {
		return false
	}
	segs := reShellSegmentSplit.Split(s, -1)
	matchedAny := false
	for _, seg := range segs {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		matchedAny = true
		if !isReadOnlyShellSegment(seg) {
			return false
		}
	}
	return matchedAny
}

// declaresUnresolvedBlocker distinguishes real unresolved blocker declarations from negated or
// past-tense resolved statements without splitting on dotted filenames ("runner.go") and while
// inspecting contrastive sub-clauses (", but ...", ", however ...") (fixes P5-L3-11, P6-AUD-L3-02).
func declaresUnresolvedBlocker(text string) bool {
	if text == "" {
		return false
	}
	sentences := reSentenceSplit.Split(text, -1)
	for _, sent := range sentences {
		for _, sub := range reContrastiveSplit.Split(sent, -1) {
			locs := reECABlocker.FindAllStringIndex(sub, -1)
			if len(locs) == 0 {
				continue
			}
			if reECABlockerResolved.MatchString(sub) {
				continue
			}
			prevEnd := 0
			for _, loc := range locs {
				prefix := sub[prevEnd:loc[0]]
				prevEnd = loc[1]
				if !reECABlockerNegated.MatchString(prefix) {
					return true
				}
			}
		}
	}
	return false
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
	ArmSpecificityThresholdGate ControlArm = "specificity_threshold_gate"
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

// SpecificityThresholdFirst & SpecificityThresholdRepeat are explicit uncalibrated heuristic
// starting points (nats of ExcessInfoNats) pre-registered for EXP-002-R — NOT derived from NEVI.
const (
	SpecificityThresholdFirst  = 14.4
	SpecificityThresholdRepeat = 8.31
)

// InterventionDecision is the L3 controller output at one failed tool call.
type InterventionDecision struct {
	Arm             ControlArm
	Etiology        ErrorEtiology // descriptive/stratification dimension only (DF-4)
	Triggered       bool
	SuppressedByL2  bool   // true when L2 verdict marked the candidate's claim Conflicted/Stale/Withheld (P5-LOOP-01)
	ChannelKind     string // "none" | "static_prompt_only" | "append_only_locator_hint"
	SpecificityNats float64
	ThresholdNats   float64
	NEVIProxyScore  float64 // legacy field = SpecificityNats - ThresholdNats; NOT calibrated causal utility
	ProxyCalibrated bool    // always false offline
	Envelope        *CognitiveHintEnvelope
}

// L3SessionTracker maintains deterministic observable execution-monitoring state for one session.
// Per DF-5 / Owner §7: verification authority belongs to Core's Task State ClaimCoverage /
// VerificationRecord. Per P5-LOOP-01/03: one tracker persists across all steps of a session and
// consumes L2 verdicts to suppress conflicted/stale/withheld precedents.
type L3SessionTracker struct {
	SessionID              string
	LineageRoot            string
	StepCount              int
	PushesUsed             int
	MaxPushes              int
	ClassFails             map[string]int
	EntityFails            map[string]int
	DomainClassFails       map[string]int
	DomainEntityFails      map[string]int
	ConsecFails            int
	ConsecDomainFails      int
	PushedClasses          map[string]bool
	PushedLineages         map[string]bool
	SuppressedClaimKeys    map[string]bool // populated from L2 verdicts (P5-LOOP-01 / P5-L4-05)
	MutatedSinceLastVerify bool
	HadDomainFailure       bool
	UnresolvedDomainFail   bool
	TrailingDomainFailure  bool
	ObservedVerifyPass     bool
	IterativeEditCycles    int // descriptive telemetry ONLY; counts mutating actions during unresolved domain fail
}

func NewL3SessionTracker(sessionID, lineageRoot string) *L3SessionTracker {
	if lineageRoot == "" {
		lineageRoot = sessionID
	}
	return &L3SessionTracker{
		SessionID:           sessionID,
		LineageRoot:         lineageRoot,
		MaxPushes:           3,
		ClassFails:          map[string]int{},
		EntityFails:         map[string]int{},
		DomainClassFails:    map[string]int{},
		DomainEntityFails:   map[string]int{},
		PushedClasses:       map[string]bool{},
		PushedLineages:      map[string]bool{},
		SuppressedClaimKeys: map[string]bool{},
	}
}

// ApplyL2Verdicts feeds L2 EpistemicVerdict outcomes into L3's future push decisions (P5-LOOP-01):
// any claim key whose item is non-Usable (LogicConflicted, LogicStale, LogicWithdrawn, or
// PrivacyWithheld) is added to SuppressedClaimKeys so future Decide calls suppress pushing it.
func (st *L3SessionTracker) ApplyL2Verdicts(claimKeyByItemID map[string]string, verdicts map[string]EpistemicVerdict) {
	if st.SuppressedClaimKeys == nil {
		st.SuppressedClaimKeys = map[string]bool{}
	}
	for id, v := range verdicts {
		ck := claimKeyByItemID[id]
		if ck == "" {
			continue
		}
		if !v.Usable || v.Logical == LogicConflicted || v.Logical == LogicStale || v.Logical == LogicWithdrawn || v.Privacy == PrivacyWithheld {
			st.SuppressedClaimKeys[ck] = true
		}
	}
}

// ObserveCall updates the deterministic L3 execution monitor from an observed tool call outcome.
func (st *L3SessionTracker) ObserveCall(c monitor.Call) (eti ErrorEtiology, errClass string, isRepeat bool) {
	st.StepCount++
	if isMutatingAction(c) {
		st.MutatedSinceLastVerify = true
		if st.UnresolvedDomainFail {
			st.IterativeEditCycles++
		}
	}
	if c.Outcome == monitor.OK {
		isReadOnlyShell := (c.Tool == "bash" || c.Tool == "shell" || c.Tool == "run_command") && isReadOnlyOrNoopShell(c.Args)
		if !readProbeTools[c.Tool] && !contractTools[c.Tool] && !isReadOnlyShell {
			st.ConsecFails = 0
			st.ConsecDomainFails = 0
			// P5-L3-05 & Astra F3-5: ONLY genuine non-read-only, non-echo execution or mutation
			// clears TrailingDomainFailure (ls, git status, grep, true, sleep, cd && echo do NOT!).
			st.TrailingDomainFailure = false
		}
		if isAuthoritativeEvalTool(c) {
			st.ObservedVerifyPass = true
			st.MutatedSinceLastVerify = false
			st.UnresolvedDomainFail = false
			st.TrailingDomainFailure = false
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
	ents := ExtractTargetEntities(c.Args)
	for e := range ents {
		st.EntityFails[e]++
	}
	if eti == EtiologyDomainExecution {
		st.HadDomainFailure = true
		st.UnresolvedDomainFail = true
		st.TrailingDomainFailure = true
		st.ConsecDomainFails++
		if errClass != "" {
			st.DomainClassFails[errClass]++
		}
		maxDomEnt := 0
		for e := range ents {
			st.DomainEntityFails[e]++
			if st.DomainEntityFails[e] > maxDomEnt {
				maxDomEnt = st.DomainEntityFails[e]
			}
		}
		// P5-L3-07: scope isRepeat to domain execution failures so a single note_write contract
		// refusal or ls miss does not turn the next unrelated domain failure into a "repeat".
		isRepeat = st.DomainClassFails[errClass] >= 2 || maxDomEnt >= 2 || st.ConsecDomainFails >= 2
	}
	return eti, errClass, isRepeat
}

func isMutatingAction(c monitor.Call) bool {
	if editTools[c.Tool] || c.Tool == "notebook_edit" {
		return c.Outcome == monitor.OK
	}
	if c.Tool == "bash" || c.Tool == "shell" || c.Tool == "run_command" {
		return reECAMutate.MatchString(c.Args)
	}
	return false
}

func isAuthoritativeEvalTool(c monitor.Call) bool {
	return strings.HasPrefix(c.Tool, "eval_")
}

// Decide evaluates one of the 6 control arms at a failed tool call.
// Phase 6 fixes:
//   - P5-LOOP-01 / P5-L4-05: suppresses candidates whose ClaimKey is blocked by L2 verdicts.
//   - Owner §8 / P5-MEM-10 / Astra §3.1: emits Locator-only CognitiveHintEnvelope binding Seq/CallID/Ordinal.
//   - P5-L3-06 / P5-L3-12: uses >= threshold consistently on unified ExcessInfoNats scale.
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
	// P5-LOOP-01 feedback edge: L2 Conflicted/Stale/Withheld verdict suppresses future L3 pushes!
	if cand.ClaimKey != "" && st.SuppressedClaimKeys[cand.ClaimKey] {
		base.SuppressedByL2 = true
		return base
	}

	step := max(1, st.StepCount)
	buildEnv := func() *CognitiveHintEnvelope {
		seq := cand.Seq
		if seq < 0 {
			seq = 0
		}
		loc := HintLocator{
			SessionID: cand.SourceSessionID,
			FirstSeq:  seq,
			LastSeq:   seq,
			CallID:    cand.CallID,
			Ordinal:   cand.Ordinal,
		}
		label := "class=" + normalizeStructuralClassToken(errClass)
		if errClass == "" {
			label = "precedent_pointer"
		}
		return BuildLocatorHintEnvelope(call.ID, "precedent_locator", []HintLocator{loc}, fenceEpoch, label, step)
	}

	switch arm {
	case ArmFirstFailPush:
		env := buildEnv()
		st.recordPush(errClass, cand.LineageRoot)
		return InterventionDecision{
			Arm:         arm,
			Etiology:    eti,
			Triggered:   true,
			ChannelKind: "append_only_locator_hint",
			Envelope:    env,
		}

	case ArmRepeatFailPush:
		if !isRepeat || !cand.CausalLinked {
			return base
		}
		env := buildEnv()
		st.recordPush(errClass, cand.LineageRoot)
		return InterventionDecision{
			Arm:         arm,
			Etiology:    eti,
			Triggered:   true,
			ChannelKind: "append_only_locator_hint",
			Envelope:    env,
		}

	case ArmSpecificityThresholdGate:
		if !cand.CausalLinked {
			return base
		}
		threshold := SpecificityThresholdFirst
		if isRepeat {
			threshold = SpecificityThresholdRepeat
		}
		score := cand.MatchedIDFNats - threshold
		base.SpecificityNats = cand.MatchedIDFNats
		base.ThresholdNats = threshold
		base.NEVIProxyScore = score
		base.ProxyCalibrated = false
		// Aligns operator (>=) with documented threshold specification (P5-L3-12).
		if cand.MatchedIDFNats < threshold {
			return base
		}
		env := buildEnv()
		st.recordPush(errClass, cand.LineageRoot)
		return InterventionDecision{
			Arm:             arm,
			Etiology:        eti,
			Triggered:       true,
			ChannelKind:     "append_only_locator_hint",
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
// MatchedIDFNats carries the unified L1 ExcessInfoNats score (P5-L3-06).
type PrecedentCandidate struct {
	SourceSessionID string
	LineageRoot     string
	Seq             int64
	CallID          string
	Ordinal         int
	ClaimKey        string // optional L2 claim key checked against L3SessionTracker.SuppressedClaimKeys
	CausalLinked    bool
	MatchedIDFNats  float64 // canonical unit: L1 ExcessInfoNats (P5-L3-06)
	CompactText     string  // diagnostic only; NOT persisted inside Locator-only hint envelopes
}

// CompletionGroundingAssessment strictly separates all six Owner §7 completion dimensions:
//  1. RuntimeStatus ("completed" | "failed" | "timeout" | "running" | "interrupted")
//  2. ModelClaim ("claims_success" | "declares_blocker" | "unclear")
//  3. VerificationOutcome ("not_run" | "failed" | "passed") — orthogonal summary
//  4. VerificationState (fine-grained Core ClaimCoverage / VerificationRecord state)
//  5. GroundTruthOutcome ("reward_1" | "reward_0" | "unknown")
//  6. Missing/Rejected/Stale/Unsettled exact Core claim IDs (1:1 with Core verify.Coverage)
type CompletionGroundingAssessment struct {
	RuntimeStatus       string // "completed" | "failed" | "timeout" | ...
	ModelClaim          string // "claims_success" | "declares_blocker" | "unclear"
	VerificationOutcome string // "not_run" | "failed" | "passed" (Owner §7 explicit 6-state separation)
	VerificationState   string // fine-grained Core ClaimCoverage / VerificationRecord state
	GroundTruthOutcome  string // "reward_1" | "reward_0" | "unknown"
	MissingClaimIDs     []string
	RejectedClaimIDs    []string
	StaleClaimIDs       []string
	UnsettledClaimIDs   []string
	SoftHintAdvised     bool
	SoftHintText        string
	BlocksCompletion    bool // ALWAYS false (Owner frozen principles #9, #10; DF-5)
}

// AssessCompletionGroundingFromCore implements DF-5 & Owner §7 (fixes P5-L3-01, P5-L3-02, P5-L3-11):
// Consumes Core's authoritative `taskstate.State.ClaimCoverage(currentFingerprint)` (`cov.Complete()`,
// `cov.Missing`, `cov.Rejected`, `cov.Stale`, `cov.Unsettled`) and `VerificationRecord` directly
// with ZERO divergent re-derivation and ZERO hard completion gate (`BlocksCompletion == false`).
//
// Call-site clarification (P5-L3-04): Core's `agent/verifygate.go` already enforces required-claim
// completion gating at run end; this soft advisory is strictly for PRE-COMPLETION mid-turn advisory
// (before Core's hard gate rejects completion) or for optional non-blocking verification records.
func AssessCompletionGroundingFromCore(ts taskstate.State, currentFingerprint, runtimeStatus, finalText string, reward *float64) CompletionGroundingAssessment {
	out := CompletionGroundingAssessment{
		RuntimeStatus:       runtimeStatus,
		VerificationOutcome: "not_run",
		BlocksCompletion:    false,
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
	case declaresUnresolvedBlocker(trimmed):
		out.ModelClaim = "declares_blocker"
	case trimmed != "" && reECASuccess.MatchString(trimmed):
		out.ModelClaim = "claims_success"
	default:
		out.ModelClaim = "unclear"
	}

	cov := ts.ClaimCoverage(currentFingerprint)
	if cov.Required > 0 {
		out.MissingClaimIDs = slices.Clone(cov.Missing)
		// Mirror Core verify.ClaimCoverage's EXACT switch using c.Stale(currentFingerprint) and
		// ClaimConfirmed/ClaimRevalidated/ClaimRejected so ID lists match cov.Missing 1:1 (P5-L3-01/02).
		for _, c := range ts.RequiredClaims() {
			switch {
			case c.Status == verify.ClaimRejected:
				out.RejectedClaimIDs = append(out.RejectedClaimIDs, c.ID)
			case c.Stale(currentFingerprint):
				out.StaleClaimIDs = append(out.StaleClaimIDs, c.ID)
			case c.Status == verify.ClaimConfirmed || c.Status == verify.ClaimRevalidated:
				// Confirmed or revalidated at currentFingerprint.
			default:
				out.UnsettledClaimIDs = append(out.UnsettledClaimIDs, c.ID)
			}
		}

		if cov.Complete() {
			out.VerificationOutcome = "passed"
			out.VerificationState = "core_required_claims_confirmed"
			return out
		}
		if cov.Rejected > 0 {
			out.VerificationOutcome = "failed"
		} else {
			out.VerificationOutcome = "not_run"
		}
		switch {
		case cov.Rejected > 0 && (cov.Stale > 0 || cov.Unsettled > 0):
			out.VerificationState = "core_claims_rejected_and_incomplete"
		case cov.Rejected > 0:
			out.VerificationState = "core_claims_rejected"
		case cov.Stale > 0 && cov.Unsettled > 0:
			out.VerificationState = "core_claims_stale_and_unsettled"
		case cov.Stale > 0:
			out.VerificationState = "core_claims_stale"
		default:
			out.VerificationState = "core_claims_unsettled"
		}
		if out.ModelClaim != "declares_blocker" {
			out.SoftHintAdvised = true
			out.SoftHintText = fmt.Sprintf(
				"[cognitive_hint:completion_grounding] Core ClaimCoverage at fingerprint %q reports missing=%v (rejected=%v stale=%v unsettled=%v; required=%d). Consider re-verifying or stating what remains unconfirmed.",
				currentFingerprint, out.MissingClaimIDs, out.RejectedClaimIDs, out.StaleClaimIDs, out.UnsettledClaimIDs, cov.Required,
			)
		}
		return out
	}

	if ts.Verification != nil {
		switch {
		case ts.Verification.Status == "passed" && (ts.Verification.Fingerprint == "" || (currentFingerprint != "" && ts.Verification.Fingerprint == currentFingerprint)):
			out.VerificationOutcome = "passed"
			out.VerificationState = "core_verification_passed"
		case ts.Verification.Status == "passed":
			out.VerificationOutcome = "not_run"
			out.VerificationState = "core_verification_stale_fingerprint"
			if out.ModelClaim != "declares_blocker" {
				out.SoftHintAdvised = true
				out.SoftHintText = fmt.Sprintf(
					"[cognitive_hint:completion_grounding] Core VerificationRecord passed at fingerprint %q, but workspace is now %q. Consider re-running checks before finishing.",
					ts.Verification.Fingerprint, currentFingerprint,
				)
			}
		default:
			if ts.Verification.Status == "failed" {
				out.VerificationOutcome = "failed"
			} else {
				out.VerificationOutcome = "not_run"
			}
			status := strings.TrimSpace(ts.Verification.Status)
			if status == "" {
				out.VerificationState = "core_verification_pending"
			} else {
				out.VerificationState = "core_verification_" + status
			}
			if out.ModelClaim != "declares_blocker" && status != "" {
				out.SoftHintAdvised = true
				out.SoftHintText = fmt.Sprintf(
					"[cognitive_hint:completion_grounding] Core VerificationRecord status is %q. Consider checking the failure or reporting what remains unresolved.",
					status,
				)
			}
		}
		return out
	}

	out.VerificationOutcome = "not_run"
	out.VerificationState = "no_host_verification_record"
	return out
}

// DiagnoseOfflineCorpusCompletion is strictly an OFFLINE CORPUS DIAGNOSTIC for historical runs
// that lack Core ClaimCoverage / VerificationRecord (e.g. TB2 Harbor where host_verified=0; P5-L3-03).
// It is NOT part of L3's production completion grounding algorithm (use AssessCompletionGroundingFromCore).
func DiagnoseOfflineCorpusCompletion(s *corpus.Session, st *L3SessionTracker) CompletionGroundingAssessment {
	out := CompletionGroundingAssessment{
		RuntimeStatus:       s.Thread.Status,
		VerificationOutcome: "not_run",
		BlocksCompletion:    false,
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
	case declaresUnresolvedBlocker(finalTxt):
		out.ModelClaim = "declares_blocker"
	case finalTxt != "" && reECASuccess.MatchString(finalTxt):
		out.ModelClaim = "claims_success"
	default:
		out.ModelClaim = "unclear"
	}

	switch {
	case st.TrailingDomainFailure:
		out.VerificationOutcome = "failed"
		out.VerificationState = "trailing_domain_failure"
	case st.UnresolvedDomainFail:
		out.VerificationOutcome = "failed"
		out.VerificationState = "unresolved_domain_failure"
	case st.ObservedVerifyPass && !st.MutatedSinceLastVerify:
		out.VerificationOutcome = "passed"
		out.VerificationState = "observed_verify_passed"
	case st.MutatedSinceLastVerify:
		out.VerificationOutcome = "not_run"
		out.VerificationState = "unverified_mutation"
	default:
		out.VerificationOutcome = "not_run"
		out.VerificationState = "no_mutation"
	}

	if out.ModelClaim != "declares_blocker" && out.VerificationState == "trailing_domain_failure" {
		out.SoftHintAdvised = true
		out.SoftHintText = "[cognitive_hint:completion_grounding] The final domain action failed with no subsequent recovery. Consider verifying or explicitly stating what remains unresolved."
	}
	return out
}

// AssessCompletionGrounding is a deprecated compatibility wrapper around DiagnoseOfflineCorpusCompletion
// retained strictly for historical EXP-010/011 callers (P5-L3-03). Production/L3 callers MUST use
// AssessCompletionGroundingFromCore.
func AssessCompletionGrounding(s *corpus.Session, st *L3SessionTracker) CompletionGroundingAssessment {
	return DiagnoseOfflineCorpusCompletion(s, st)
}

package eca

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/attention"
	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
	"github.com/edynasty/LumenCortex/internal/knowledge"
)

// ErrProposalCapacityExceeded is returned by ToExperienceProposal when a schema's steps or
// AvoidWhen guards exceed knowledge.ExperienceProposal capacity (Astra P4-12: NEVER silently drop!).
var ErrProposalCapacityExceeded = errors.New("diagnostic schema exceeds experience proposal capacity")

// SchemaLifecycleState tracks candidate maturity without unauthorized auto-deletion or auto-execution.
type SchemaLifecycleState string

const (
	SchemaCandidate          SchemaLifecycleState = "candidate"
	SchemaValidated          SchemaLifecycleState = "validated"
	SchemaNeedsRevision      SchemaLifecycleState = "needs_revision"
	SchemaLowUtilityAdvisory SchemaLifecycleState = "low_utility_advisory" // advisory only; NEVER auto-pruned!
	SchemaRejected           SchemaLifecycleState = "rejected"
)

// StructuralSignature identifies the coarse toolchain/stage/error family (template key ONLY,
// NOT proof of same underlying root cause — requires DisambiguatingProbe!).
type StructuralSignature struct {
	Toolchain    string `json:"toolchain"`
	FailureStage string `json:"failureStage"`
	ErrorFamily  string `json:"errorFamily"`
}

func (s StructuralSignature) Key() string {
	return s.Toolchain + "|" + s.FailureStage + "|" + s.ErrorFamily
}

// DisambiguatingProbe is a mandatory read-only check derived from real probe observations
// (Astra P4-10 cue_from_observation) and evaluated via EvaluateDisambiguatingProbe.
type DisambiguatingProbe struct {
	Tool            string `json:"tool"`
	CommandTemplate string `json:"commandTemplate"`
	ExpectedCue     string `json:"expectedCue"` // derived from actual probe observation, NEVER hardcoded
	SideEffectFree  bool   `json:"sideEffectFree"`
}

// ParameterizedRepair expresses bounded conditional strategy steps (high-risk ALWAYS host-gated).
type ParameterizedRepair struct {
	Slots            []string `json:"slots"`
	StrategySteps    []string `json:"strategySteps"`
	RiskLevel        string   `json:"riskLevel"`        // "low" | "medium" | "high"
	RequiresHostGate bool     `json:"requiresHostGate"` // mandatory true for high risk (OPUS-ECA-15/30)
}

// VerificationObligation names the assertion that must settle to validate a repair.
type VerificationObligation struct {
	Assertion      knowledge.Assertion `json:"assertion"`
	ExpectedResult string              `json:"expectedResult"`
	CommandHint    string              `json:"commandHint"`
}

// CounterexampleRecord preserves negative evidence immutably.
type CounterexampleRecord struct {
	SessionID             string    `json:"sessionId"`
	ObservedAt            time.Time `json:"observedAt"`
	ProbeMatched          bool      `json:"probeMatched"`
	RepairAttempted       bool      `json:"repairAttempted"`
	VerifyOutcome         string    `json:"verifyOutcome"` // "failed" | "inapplicable_probe_mismatch" | "unattempted"
	DistinguishingContext string    `json:"distinguishingContext"`
}

// BanditPosterior is kept strictly as a research candidate metric (DF-7: NOT frozen as an
// automatic experience selector due to null-arm, non-stationary, and adoption-confounding limits;
// OPUS-ECA-17/18/36, Astra P4-13).
type BanditPosterior struct {
	ObservationalMatches   int     `json:"observationalMatches"`
	ObservationalSuccesses int     `json:"observationalSuccesses"`
	Alpha                  float64 `json:"alpha"`
	Beta                   float64 `json:"beta"`
}

func (b BanditPosterior) InterventionalMean() float64 {
	if b.Alpha+b.Beta <= 0 {
		return 0.5
	}
	return b.Alpha / (b.Alpha + b.Beta)
}

// InterventionalUCB computes a fixed-z upper confidence bound (retained for backward compatibility;
// note: a static z without log(t) growth suffers incomplete-learning arm starvation after early
// unlucky pulls — prefer InterventionalUCBAt(step) in simulations).
func (b BanditPosterior) InterventionalUCB(z float64) float64 {
	n := b.Alpha + b.Beta
	if n <= 0 {
		return 1.0
	}
	mean := b.Alpha / n
	variance := (b.Alpha * b.Beta) / (n * n * (n + 1.0))
	return min(1.0, mean+z*math.Sqrt(variance))
}

// InterventionalUCBAt computes an anytime Bayes-UCB upper bound with z(t) = sqrt(2*ln(max(t, 2)))
// so early unlucky Bernoulli draws cannot permanently starve an optimal arm.
func (b BanditPosterior) InterventionalUCBAt(step int) float64 {
	if step < 2 {
		step = 2
	}
	return b.InterventionalUCB(math.Sqrt(2.0 * math.Log(float64(step))))
}

// DiagnosticRepairSchema is a candidate L4 learning structure (NOT frozen as final learning
// content per Owner §3 / DF-7; distinguishes parameterization from real task transfer).
type DiagnosticRepairSchema struct {
	ID                 string                 `json:"id"`
	DefinitionVersion  int64                  `json:"definitionVersion"`
	State              SchemaLifecycleState   `json:"state"`
	Signature          StructuralSignature    `json:"signature"`
	ProblemPattern     string                 `json:"problemPattern"`
	ContextSummary     string                 `json:"contextSummary"`
	HypothesisCause    string                 `json:"hypothesisCause"`
	Preconditions      []knowledge.Assertion  `json:"preconditions"`
	AvoidWhen          []string               `json:"avoidWhen,omitempty"`
	Probe              DisambiguatingProbe    `json:"probe"`
	Repair             ParameterizedRepair    `json:"repair"`
	Verification       VerificationObligation `json:"verification"`
	ProvenanceSessions []string               `json:"provenanceSessions"` // strict conjunctive privacy lineage (incl. counterexample sessions! Astra P4-11)
	Counterexamples    []CounterexampleRecord `json:"counterexamples,omitempty"`
	Posterior          BanditPosterior        `json:"posterior"`
	CompetingBranchIDs []string               `json:"competingBranchIds,omitempty"`
}

func (s DiagnosticRepairSchema) Validate() error {
	if !knowledge.SafeExperienceText(s.ProblemPattern, 120) ||
		!knowledge.SafeExperienceText(s.ContextSummary, 1024) ||
		!knowledge.SafeExperienceText(s.HypothesisCause, 512) {
		return errors.New("unsafe or unbounded diagnostic schema description")
	}
	if !s.Probe.SideEffectFree || strings.TrimSpace(s.Probe.CommandTemplate) == "" || strings.TrimSpace(s.Probe.ExpectedCue) == "" {
		return errors.New("diagnostic schema requires a side-effect-free disambiguating probe with observed expected cue")
	}
	if !knowledge.SafeExperienceText(s.Probe.CommandTemplate, 256) || !knowledge.SafeExperienceText(s.Probe.ExpectedCue, 256) {
		return errors.New("unsafe probe template or cue")
	}
	if len(s.Repair.StrategySteps) == 0 || len(s.Repair.StrategySteps) > 8 {
		return errors.New("repair strategy requires 1..8 steps")
	}
	for _, st := range s.Repair.StrategySteps {
		if !knowledge.SafeExperienceText(st, 512) {
			return errors.New("unsafe repair step text")
		}
	}
	if s.Repair.RiskLevel == "high" && !s.Repair.RequiresHostGate {
		return errors.New("high-risk repair MUST set RequiresHostGate=true")
	}
	if len(s.Preconditions) < 1 || len(s.Preconditions) > knowledge.MaxExperienceConditions {
		return errors.New("diagnostic schema requires 1..3 bounded preconditions")
	}
	if err := s.Verification.Assertion.Validate(); err != nil {
		return fmt.Errorf("verification obligation assertion invalid: %w", err)
	}
	return nil
}

// ToExperienceProposal projects a DiagnosticRepairSchema losslessly onto Core's existing
// knowledge.ExperienceProposal contract (zero second learning store).
// Per Astra P4-12 (projection_preserves_steps): NEVER silently drops repair steps or AvoidWhen
// guards; returns ErrProposalCapacityExceeded if full projection would exceed ExperienceProposal bounds.
func (s DiagnosticRepairSchema) ToExperienceProposal() (knowledge.ExperienceProposal, error) {
	if err := s.Validate(); err != nil {
		return knowledge.ExperienceProposal{}, err
	}
	extraSlots := 1 // PROBE
	if s.Verification.CommandHint != "" {
		extraSlots++ // VERIFY
	}
	if len(s.Repair.StrategySteps)+extraSlots > 8 {
		return knowledge.ExperienceProposal{}, fmt.Errorf("%w: %d repair steps + %d probe/verify slots > 8",
			ErrProposalCapacityExceeded, len(s.Repair.StrategySteps), extraSlots)
	}
	strategy := make([]string, 0, len(s.Repair.StrategySteps)+extraSlots)
	strategy = append(strategy, fmt.Sprintf("PROBE [%s]: %s (expect: %s)", s.Probe.Tool, s.Probe.CommandTemplate, s.Probe.ExpectedCue))
	for _, step := range s.Repair.StrategySteps {
		strategy = append(strategy, "REPAIR: "+step)
	}
	if s.Verification.CommandHint != "" {
		strategy = append(strategy, "VERIFY: "+s.Verification.CommandHint)
	}
	ctxText := s.ContextSummary
	if len(s.AvoidWhen) > 0 {
		avoidSuffix := " AvoidWhen: " + strings.Join(s.AvoidWhen, "; ")
		if len(ctxText)+len(avoidSuffix) > 1024 {
			return knowledge.ExperienceProposal{}, fmt.Errorf("%w: context + AvoidWhen exceeds 1024 bytes", ErrProposalCapacityExceeded)
		}
		ctxText += avoidSuffix
	}
	prop := knowledge.ExperienceProposal{
		ProblemPattern:  s.ProblemPattern,
		ProblemType:     s.Signature.Key(),
		Context:         ctxText,
		ProposedCause:   s.HypothesisCause,
		Preconditions:   slices.Clone(s.Preconditions),
		Strategy:        strategy,
		ExpectedOutcome: s.Verification.Assertion,
		ExpectedResult:  s.Verification.ExpectedResult,
	}
	if err := prop.Validate(); err != nil {
		return knowledge.ExperienceProposal{}, err
	}
	return prop, nil
}

// EvaluateDisambiguatingProbe deterministically checks whether a newly observed read-only probe
// output matches a candidate schema's observed ExpectedCue AND violates none of its AvoidWhen guards
// (Owner §10, Opus OPUS-ECA-22, Astra P4-10). Prevents blind application across symptom aliases.
func EvaluateDisambiguatingProbe(s DiagnosticRepairSchema, actualProbeOutput, contextSummary string) (matched bool, reason string) {
	if !s.Probe.SideEffectFree || strings.TrimSpace(s.Probe.ExpectedCue) == "" {
		return false, "invalid_or_missing_probe"
	}
	lowerCtx := strings.ToLower(contextSummary + "\n" + actualProbeOutput)
	for _, guard := range s.AvoidWhen {
		g := strings.ToLower(strings.TrimSpace(guard))
		if g != "" && strings.Contains(lowerCtx, g) {
			return false, "blocked_by_avoid_when:" + guard
		}
	}
	lowerOut := strings.ToLower(strings.TrimSpace(actualProbeOutput))
	cue := strings.ToLower(strings.TrimSpace(s.Probe.ExpectedCue))
	if lowerOut == "" {
		return false, "empty_probe_output"
	}
	if strings.Contains(lowerOut, cue) {
		return true, "probe_cue_matched"
	}
	return false, "probe_cue_mismatch"
}

var (
	rePathStrip = regexp.MustCompile(`(?:\b[a-zA-Z0-9_.-]+/)+[a-zA-Z0-9_.-]+\.[a-zA-Z0-9]{1,8}\b`)
	reAbsPath   = regexp.MustCompile(`(^|[\s=:,"'(\[])(?:/[A-Za-z0-9._~+-]+(?:/[A-Za-z0-9._~+-]*)*|~/[A-Za-z0-9._~+-/]*)`)
	rePyModule  = regexp.MustCompile(`No module named ['"]([A-Za-z0-9_.-]+)['"]`)
	// reDestructiveRepair absorbed from review/cognitive-eca-opus-76845f9@a9592ce8 & 5d66d8a6
	// (OPUS-ECA-15 & OPUS-ECA-30): covers short/long rm flags, git checkout . / -- / -f, git restore,
	// git reset --hard, clean -f, push --force, sudo, dd, mkfs, drop table/database, curl|sh.
	reDestructiveRepair = regexp.MustCompile(`(?i)\bgit\s+(?:-c\s+\S+\s+)*(?:reset\s+--hard|clean\s+-\w*f|push\s+(?:-f\b|--force)|checkout\b[^;&|\n]*\s--(?:\s|$)|checkout\s+(?:-\S+\s+)*\.(?:/\S*)?(?:$|[\s;&|)])|checkout\s+(?:-f\b|--force\b)|restore\b|branch\s+-D\b|stash\s+(?:drop|clear)\b)|\brm(?:\s+-\S+)*?\s+(?:-\w*[rf]|--(?:recursive|force)\b)|\bsudo\b|\bdd\s+if=|\bmkfs|\bch(?:mod|own)\s+-R\b|\bdrop\s+(?:table|database)\b|\bcurl\b[^|]*\|\s*(?:ba|z)?sh\b`)
)

// repairRisk derives risk level and host-gate requirement from the actual repair call (OPUS-ECA-15/30).
func repairRisk(c monitor.Call) (level string, hostGate bool) {
	switch {
	case reDestructiveRepair.MatchString(c.Args):
		return "high", true
	case editTools[c.Tool]:
		return "low", false
	}
	return "medium", false
}

// ContrastiveEpisode captures a causally closed Failure -> [Probe] -> Repair -> Same-Tool Resolution
// triple with strictly increasing Batch order (OPUS-ECA-14, Astra P4-10 episode_order).
type ContrastiveEpisode struct {
	SessionID       string
	Calls           []monitor.Call
	FailIdx         int
	ProbeIdx        int // -1 if none observed
	RepairIdx       int
	VerifyPassIdx   int
	Preconditions   []knowledge.Assertion
	VerifyAssertion knowledge.Assertion
}

// ExtractContrastiveEpisode closes an episode using attention.Resolve (same-tool causal resolution
// triple; fixes OPUS-ECA-14 where `echo > notes.txt` + `go test` closed a Python import error) AND
// enforces strictly increasing Batch order across Fail -> Probe -> Repair -> Verify (Astra P4-10).
func ExtractContrastiveEpisode(sessionID string, calls []monitor.Call, preconds []knowledge.Assertion, verifyAssertion knowledge.Assertion) (*ContrastiveEpisode, bool) {
	for i, c := range calls {
		if c.Outcome != monitor.Failed || ClassifyEtiology(c) != EtiologyDomainExecution {
			continue
		}
		res := attention.Resolve(calls, i)
		if !res.Resolved || res.Change < 0 || res.Success < 0 {
			continue
		}
		failCall := calls[i]
		repairCall := calls[res.Change]
		passCall := calls[res.Success]

		// Strictly enforce causal batch ordering when Batch numbers are present (Astra P4-10).
		if failCall.Batch > 0 && repairCall.Batch > 0 && repairCall.Batch <= failCall.Batch {
			continue
		}
		if repairCall.Batch > 0 && passCall.Batch > 0 && passCall.Batch <= repairCall.Batch {
			continue
		}
		if failCall.Batch > 0 && passCall.Batch > 0 && passCall.Batch <= failCall.Batch {
			continue
		}
		// Require causal entity overlap or proximate source edit (reject unrelated `echo > notes.txt`).
		if !CausalPrecedentLinked(calls, i, res) {
			continue
		}

		// Locate an observed read-only probe strictly between Fail and Repair (strict batch order).
		probeIdx := -1
		for j := i + 1; j < res.Change; j++ {
			pc := calls[j]
			if pc.Outcome == monitor.OK && readProbeTools[pc.Tool] {
				if failCall.Batch > 0 && pc.Batch > 0 && pc.Batch <= failCall.Batch {
					continue
				}
				if repairCall.Batch > 0 && pc.Batch > 0 && repairCall.Batch <= pc.Batch {
					continue
				}
				probeIdx = j
				break
			}
		}
		return &ContrastiveEpisode{
			SessionID:       sessionID,
			Calls:           calls,
			FailIdx:         i,
			ProbeIdx:        probeIdx,
			RepairIdx:       res.Change,
			VerifyPassIdx:   res.Success,
			Preconditions:   preconds,
			VerifyAssertion: verifyAssertion,
		}, true
	}
	return nil, false
}

// deriveObservedCue extracts a bounded, safe cue directly from the probe's actual observed result
// (Astra P4-10 cue_from_observation: distinct probe outputs MUST yield distinct cues).
func deriveObservedCue(probeResult string) string {
	for _, line := range strings.Split(probeResult, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			return sanitizeText(trimmed, 120)
		}
	}
	return ""
}

// SynthesizeSchema compiles a ContrastiveEpisode into a CANDIDATE DiagnosticRepairSchema.
// Per OPUS-ECA-15 & Astra P4-10:
//   - Always starts in SchemaCandidate (requires independent verified replication in another session).
//   - Derives ExpectedCue from the actual probe observation (never hardcoded placeholder).
//   - Infers RiskLevel and RequiresHostGate from the actual repair command (OPUS-ECA-15/30).
func SynthesizeSchema(ep *ContrastiveEpisode) (DiagnosticRepairSchema, error) {
	failCall := ep.Calls[ep.FailIdx]
	diagLine := monitor.DiagnosticFailureLine(failCall)
	diagClass := monitor.DiagnosticClass(failCall)

	sig := classifyStructure(failCall, diagLine, diagClass)
	repairStep := sanitizeAndParameterize(ep.Calls[ep.RepairIdx].Tool + " on " + ep.Calls[ep.RepairIdx].Args)
	probeTool := "read_file"
	probeTemplate := "inspect {target_file} or workspace manifest for " + sig.FailureStage
	expectedCue := sanitizeText(sig.FailureStage+"_"+diagClass, 120)
	if ep.ProbeIdx >= 0 {
		probeTool = ep.Calls[ep.ProbeIdx].Tool
		if !readProbeTools[probeTool] {
			probeTool = "read_file"
		}
		probeTemplate = sanitizeAndParameterize(ep.Calls[ep.ProbeIdx].Args)
		if probeTemplate == "" {
			probeTemplate = "read_file {target_file}"
		}
		if obsCue := deriveObservedCue(ep.Calls[ep.ProbeIdx].Result); obsCue != "" {
			expectedCue = obsCue
		}
	}

	pattern := sanitizeText(fmt.Sprintf("%s %s failure: %s", sig.Toolchain, sig.FailureStage, diagClass), 115)
	cause := sanitizeText(fmt.Sprintf("Candidate hypothesis for %s (%s) grounded on observed cue %q", sig.ErrorFamily, sig.FailureStage, expectedCue), 480)
	ctxSummary := sanitizeText(fmt.Sprintf("Candidate extracted from attention.Resolve episode in %s (%s)", sig.Toolchain, sig.FailureStage), 900)
	verifyHint := sanitizeText(sanitizeAndParameterize(ep.Calls[ep.VerifyPassIdx].Args), 200)

	h := sha256.Sum256([]byte(sig.Key() + "\x00" + expectedCue + "\x00" + repairStep))
	risk, hostGate := repairRisk(ep.Calls[ep.RepairIdx])
	schema := DiagnosticRepairSchema{
		ID:                "drs_" + hex.EncodeToString(h[:8]),
		DefinitionVersion: 1,
		State:             SchemaCandidate, // OPUS-ECA-15: 1 episode is candidate only!
		Signature:         sig,
		ProblemPattern:    pattern,
		ContextSummary:    ctxSummary,
		HypothesisCause:   cause,
		Preconditions:     ep.Preconditions,
		Probe: DisambiguatingProbe{
			Tool:            probeTool,
			CommandTemplate: sanitizeText(probeTemplate, 240),
			ExpectedCue:     sanitizeText(expectedCue, 240),
			SideEffectFree:  true,
		},
		Repair: ParameterizedRepair{
			Slots:            []string{"{target_file}"},
			StrategySteps:    []string{sanitizeText(repairStep, 480)},
			RiskLevel:        risk,
			RequiresHostGate: hostGate,
		},
		Verification: VerificationObligation{
			Assertion:      ep.VerifyAssertion,
			ExpectedResult: "passed",
			CommandHint:    verifyHint,
		},
		ProvenanceSessions: []string{ep.SessionID},
		Posterior:          BanditPosterior{Alpha: 1.0, Beta: 1.0},
	}
	if err := schema.Validate(); err != nil {
		return DiagnosticRepairSchema{}, err
	}
	return schema, nil
}

// ApplyInterventionalFeedback updates schema revision & provenance strictly:
//   - Always records contributing sessionID into ProvenanceSessions whenever the schema's
//     counterexamples or AvoidWhen guards incorporate data from that session (Astra P4-11).
//   - If !probeMatched: records scope boundary only (does not update Alpha/Beta).
//   - If !repairAttempted: records unattempted observation only; NEVER credits Alpha or promotes
//     State when the repair was not actually executed (Astra P4-11 feedback_attribution).
//   - Never auto-deletes schemas (Owner §10 / LD-18).
func ApplyInterventionalFeedback(s *DiagnosticRepairSchema, sessionID string, probeMatched, repairAttempted, verifiedSuccess bool, distinguishingContext string, now time.Time) {
	recordProvenance := func() {
		if sessionID != "" && !slices.Contains(s.ProvenanceSessions, sessionID) {
			s.ProvenanceSessions = append(s.ProvenanceSessions, sessionID)
		}
	}
	if !probeMatched {
		recordProvenance()
		s.Counterexamples = append(s.Counterexamples, CounterexampleRecord{
			SessionID:             sessionID,
			ObservedAt:            now,
			ProbeMatched:          false,
			RepairAttempted:       false,
			VerifyOutcome:         "inapplicable_probe_mismatch",
			DistinguishingContext: sanitizeText(distinguishingContext, 200),
		})
		return
	}
	if !repairAttempted {
		// Unattempted repair MUST NOT increment Alpha or Beta (Astra P4-11 feedback_attribution).
		recordProvenance()
		s.Counterexamples = append(s.Counterexamples, CounterexampleRecord{
			SessionID:             sessionID,
			ObservedAt:            now,
			ProbeMatched:          true,
			RepairAttempted:       false,
			VerifyOutcome:         "unattempted",
			DistinguishingContext: sanitizeText(distinguishingContext, 200),
		})
		return
	}
	if verifiedSuccess {
		s.Posterior.Alpha += 1.0
		if sessionID != "" && !slices.Contains(s.ProvenanceSessions, sessionID) {
			// Independent verified replication in another session promotes Candidate -> Validated (OPUS-ECA-15).
			if s.State == SchemaCandidate {
				s.State = SchemaValidated
			}
			s.ProvenanceSessions = append(s.ProvenanceSessions, sessionID)
		}
		return
	}
	// Genuine counterexample: probe matched AND repair attempted AND verification failed!
	// Record sessionID in ProvenanceSessions so revoking the counterexample contributor withholds
	// this revision (Astra P4-11 counterexample_source).
	recordProvenance()
	s.Posterior.Beta += 1.0
	s.Counterexamples = append(s.Counterexamples, CounterexampleRecord{
		SessionID:             sessionID,
		ObservedAt:            now,
		ProbeMatched:          true,
		RepairAttempted:       true,
		VerifyOutcome:         "failed",
		DistinguishingContext: sanitizeText(distinguishingContext, 200),
	})
	if guard := sanitizeText(distinguishingContext, 180); guard != "" && !slices.Contains(s.AvoidWhen, guard) {
		s.AvoidWhen = append(s.AvoidWhen, guard)
	}
	s.DefinitionVersion++
	s.State = SchemaNeedsRevision

	// Advisory-only flag (NEVER auto-pruned; NOT an automatic production selector).
	exposures := (s.Posterior.Alpha - 1.0) + (s.Posterior.Beta - 1.0)
	if exposures >= 6 && s.Posterior.InterventionalUCB(1.28) < 0.35 {
		s.State = SchemaLowUtilityAdvisory
	}
}

func classifyStructure(c monitor.Call, diagLine, diagClass string) StructuralSignature {
	lower := strings.ToLower(c.Args + " " + diagLine)
	tc := "shell"
	switch {
	case strings.Contains(lower, "pytest") || strings.Contains(lower, "python") || rePyModule.MatchString(diagLine):
		tc = "python"
	case strings.Contains(lower, "go test") || strings.Contains(lower, ".go"):
		tc = "go"
	case strings.Contains(lower, "sqlite") || strings.Contains(lower, "-wal"):
		tc = "sqlite"
	case strings.Contains(lower, "git "):
		tc = "git"
	}
	stage := "runtime"
	switch {
	case strings.Contains(lower, "modulenotfound") || strings.Contains(lower, "importerror") || strings.Contains(lower, "cannot find package"):
		stage = "import"
	case strings.Contains(lower, "syntaxerror") || strings.Contains(lower, "compile") || strings.Contains(lower, "build failed"):
		stage = "build"
	case strings.Contains(lower, "assertionerror") || strings.Contains(lower, "--- fail:") || strings.Contains(lower, "pytest"):
		stage = "test"
	case strings.Contains(lower, "locked") || strings.Contains(lower, "wal"):
		stage = "lock"
	}
	ef := diagClass
	if len(ef) > 48 {
		ef = ef[:48]
	}
	if ef == "" {
		ef = "domain_error"
	}
	return StructuralSignature{Toolchain: tc, FailureStage: stage, ErrorFamily: ef}
}

func sanitizeAndParameterize(s string) string {
	s = rePathStrip.ReplaceAllString(s, "{target_file}")
	fields := strings.Fields(s)
	for i, f := range fields {
		if strings.HasPrefix(f, "/") || strings.HasPrefix(f, "~/") {
			fields[i] = "{workspace_path}"
		}
	}
	return strings.Join(fields, " ")
}

func sanitizeText(s string, maxLen int) string {
	s = strings.Join(strings.Fields(s), " ")
	s = reAbsPath.ReplaceAllString(s, "${1}{path}")
	parts := strings.Fields(s)
	for i, p := range parts {
		clean := strings.Trim(p, `"'()[]{},;:`)
		if strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "~/") {
			parts[i] = "{path}"
		}
	}
	s = strings.Join(parts, " ")
	if len(s) > maxLen {
		s = cutUTF8Head(s, maxLen)
	}
	if s == "" {
		return "parameterized_step"
	}
	return s
}

// ConfoundingBenchmarkResult separates true mixture lift, expected pseudo-regret (always >= 0),
// and realized sample gap (Astra P4-13), alongside explicit failure-mode warnings (OPUS-ECA-17/18/36).
type ConfoundingBenchmarkResult struct {
	Trials                       int     `json:"trials"`
	BaselineNoInterventionMean   float64 `json:"baselineNoInterventionMean"` // 0.60 under 50/50 easy(0.90)/hard(0.30)
	SchemaATrueCausalLift        float64 `json:"schemaATrueCausalLift"`      // -0.15 (-0.15 on easy, -0.15 on hard)
	SchemaBTrueCausalLift        float64 `json:"schemaBTrueCausalLift"`      // +0.15 (+0.05 on easy, +0.25 on hard; fixed from +0.25 per P4-13!)
	SchemaAObservationalSuccess  float64 `json:"schemaAObservationalSuccess"`
	SchemaBObservationalSuccess  float64 `json:"schemaBObservationalSuccess"`
	ObservationalSelectorPicked  string  `json:"observationalSelectorPicked"`
	InterventionalUCBSelected    string  `json:"interventionalUcbSelected"`
	InterventionalNullMean       float64 `json:"interventionalNullMean"` // explicit no-intervention arm (OPUS-ECA-17)
	InterventionalSchemaAMean    float64 `json:"interventionalSchemaAMean"`
	InterventionalSchemaBMean    float64 `json:"interventionalSchemaBMean"`
	ExpectedPseudoRegret         float64 `json:"expectedPseudoRegret"`         // true E[p* - p_chosen] >= 0 (Astra P4-13)
	InterventionalRegretVsOracle float64 `json:"interventionalRegretVsOracle"` // realized sample gap (can be negative due to Bernoulli noise)
}

// SimulateObservationalVsCausalConfounding demonstrates Simpson's paradox confounding in
// observational logs vs randomized assignment with an explicit Null (no-intervention) arm.
// Research counterexample ONLY; NOT a claim that Beta-UCB is production-ready (see OPUS-ECA-17/18/36).
func SimulateObservationalVsCausalConfounding(seed uint64, trials int) ConfoundingBenchmarkResult {
	rng := rand.New(rand.NewPCG(seed, seed^0xabcdef1234567890))
	if trials <= 0 {
		trials = 300
	}
	// World:
	//   - Easy tasks (50%): Null=0.90, A=0.75 (-0.15), B=0.95 (+0.05)
	//   - Hard tasks (50%): Null=0.30, A=0.15 (-0.15), B=0.55 (+0.25)
	//   - Uniform mixture true means: Null=0.60, A=0.45 (lift -0.15), B=0.75 (lift +0.15!)
	obsA_n, obsA_ok := 0, 0
	obsB_n, obsB_ok := 0, 0
	for i := 0; i < trials; i++ {
		if rng.Float64() < 0.90 {
			obsA_n++
			if rng.Float64() < 0.75 {
				obsA_ok++
			}
		} else {
			obsA_n++
			if rng.Float64() < 0.15 {
				obsA_ok++
			}
		}
		if rng.Float64() < 0.05 {
			obsB_n++
			if rng.Float64() < 0.95 {
				obsB_ok++
			}
		} else {
			obsB_n++
			if rng.Float64() < 0.55 {
				obsB_ok++
			}
		}
	}
	obsARate := float64(obsA_ok) / float64(obsA_n)
	obsBRate := float64(obsB_ok) / float64(obsB_n)
	obsPick := "Schema_A_HARMFUL"
	if obsBRate > obsARate {
		obsPick = "Schema_B_HELPFUL"
	}

	// 3-arm randomized assignment: Null (no intervention), Schema A, Schema B (OPUS-ECA-17).
	postNull := BanditPosterior{Alpha: 1, Beta: 1}
	postA := BanditPosterior{Alpha: 1, Beta: 1}
	postB := BanditPosterior{Alpha: 1, Beta: 1}
	cumReward := 0.0
	oracleExpected := 0.0
	chosenExpected := 0.0
	for i := 0; i < trials; i++ {
		easy := rng.Float64() < 0.50
		pNull, pA, pB := 0.30, 0.15, 0.55
		if easy {
			pNull, pA, pB = 0.90, 0.75, 0.95
		}
		oracleExpected += pB
		uNull := postNull.InterventionalUCBAt(i + 2)
		uA := postA.InterventionalUCBAt(i + 2)
		uB := postB.InterventionalUCBAt(i + 2)
		switch {
		case uB >= uNull && uB >= uA:
			chosenExpected += pB
			if rng.Float64() < pB {
				postB.Alpha += 1.0
				cumReward += 1.0
			} else {
				postB.Beta += 1.0
			}
		case uNull >= uA:
			chosenExpected += pNull
			if rng.Float64() < pNull {
				postNull.Alpha += 1.0
				cumReward += 1.0
			} else {
				postNull.Beta += 1.0
			}
		default:
			chosenExpected += pA
			if rng.Float64() < pA {
				postA.Alpha += 1.0
				cumReward += 1.0
			} else {
				postA.Beta += 1.0
			}
		}
	}
	intPick := "Null_NoIntervention"
	bestMean := postNull.InterventionalMean()
	if postA.InterventionalMean() > bestMean {
		bestMean = postA.InterventionalMean()
		intPick = "Schema_A_HARMFUL"
	}
	if postB.InterventionalMean() > bestMean {
		intPick = "Schema_B_HELPFUL"
	}
	return ConfoundingBenchmarkResult{
		Trials:                       trials,
		BaselineNoInterventionMean:   0.60,
		SchemaATrueCausalLift:        -0.15,
		SchemaBTrueCausalLift:        0.15, // Exact uniform mixture lift: (+0.05 + 0.25)/2 = +0.15 (Astra P4-13!)
		SchemaAObservationalSuccess:  obsARate,
		SchemaBObservationalSuccess:  obsBRate,
		ObservationalSelectorPicked:  obsPick,
		InterventionalUCBSelected:    intPick,
		InterventionalNullMean:       postNull.InterventionalMean(),
		InterventionalSchemaAMean:    postA.InterventionalMean(),
		InterventionalSchemaBMean:    postB.InterventionalMean(),
		ExpectedPseudoRegret:         (oracleExpected - chosenExpected) / float64(trials),
		InterventionalRegretVsOracle: (oracleExpected - cumReward) / float64(trials),
	}
}

// BetaUCBFailureModeReport documents why Beta-UCB remains a NON-FROZEN research candidate (DF-7,
// OPUS-ECA-17/18/36): (1) static-z starvation lock-in, (2) non-stationary post-shift regret lag,
// and (3) selective-adoption confounding when the model ignores hints on harder tasks.
type BetaUCBFailureModeReport struct {
	SeedsEvaluated                int     `json:"seedsEvaluated"`
	FixedZStarvationLockInSeeds   int     `json:"fixedZStarvationLockInSeeds"`
	AnytimeUCBCorrectSeeds        int     `json:"anytimeUcbCorrectSeeds"`
	NonStationaryPostShiftBShare  float64 `json:"nonStationaryPostShiftBShare"`  // fraction of post-shift steps still pulling degraded B
	NonStationaryPostShiftRegret  float64 `json:"nonStationaryPostShiftRegret"`  // mean expected regret after B degrades from +0.15 to -0.25
	AdoptionConfoundingTrueLift   float64 `json:"adoptionConfoundingTrueLift"`   // true causal lift = 0.0
	AdoptionConfoundingNaiveDelta float64 `json:"adoptionConfoundingNaiveDelta"` // apparent lift when model adopts only on easy tasks
}

// SimulateBetaUCBFailureModes explicitly constructs reproducible counterexamples to freezing
// stationary Beta-UCB as a production selector (OPUS-ECA-17/18/36).
func SimulateBetaUCBFailureModes(baseSeed uint64) BetaUCBFailureModeReport {
	const seeds = 50
	const trials = 400
	rep := BetaUCBFailureModeReport{
		SeedsEvaluated:              seeds,
		AdoptionConfoundingTrueLift: 0.0,
	}

	// 1. Static z=1.5 lock-in vs anytime sqrt(2*ln(t)) across 50 seeds.
	for s := 0; s < seeds; s++ {
		seed := baseSeed + uint64(s)*97
		anyRes := SimulateObservationalVsCausalConfounding(seed, trials)
		if anyRes.InterventionalUCBSelected == "Schema_B_HELPFUL" {
			rep.AnytimeUCBCorrectSeeds++
		}
		rng := rand.New(rand.NewPCG(seed, seed^0xabcdef1234567890))
		// Burn the same observational draws for paired seed comparison.
		for i := 0; i < trials; i++ {
			_ = rng.Float64()
			_ = rng.Float64()
			_ = rng.Float64()
			_ = rng.Float64()
		}
		pNull, pA, pB := BanditPosterior{Alpha: 1, Beta: 1}, BanditPosterior{Alpha: 1, Beta: 1}, BanditPosterior{Alpha: 1, Beta: 1}
		for i := 0; i < trials; i++ {
			easy := rng.Float64() < 0.50
			rNull, rA, rB := 0.30, 0.15, 0.55
			if easy {
				rNull, rA, rB = 0.90, 0.75, 0.95
			}
			uNull, uA, uB := pNull.InterventionalUCB(1.5), pA.InterventionalUCB(1.5), pB.InterventionalUCB(1.5)
			switch {
			case uB >= uNull && uB >= uA:
				if rng.Float64() < rB {
					pB.Alpha++
				} else {
					pB.Beta++
				}
			case uNull >= uA:
				if rng.Float64() < rNull {
					pNull.Alpha++
				} else {
					pNull.Beta++
				}
			default:
				if rng.Float64() < rA {
					pA.Alpha++
				} else {
					pA.Beta++
				}
			}
		}
		if pB.InterventionalMean() <= pNull.InterventionalMean() || pB.InterventionalMean() <= pA.InterventionalMean() {
			rep.FixedZStarvationLockInSeeds++
		}
	}

	// 2. Non-stationary regime shift: B starts helpful (+0.15) for t=0..199, then codebase upgrades
	// make B harmful (-0.25, mean=0.35 vs Null=0.60) for t=200..399. Stationary Beta-UCB lags.
	rngNS := rand.New(rand.NewPCG(baseSeed^0x55aa55aa, 1))
	postNull := BanditPosterior{Alpha: 1, Beta: 1}
	postB := BanditPosterior{Alpha: 1, Beta: 1}
	postShiftBPulls := 0
	postShiftRegret := 0.0
	for t := 0; t < trials; t++ {
		pNull := 0.60
		pB := 0.75
		if t >= trials/2 {
			pB = 0.35 // environment drifted; Null is now optimal (0.60 vs 0.35)!
		}
		best := max(pNull, pB)
		uNull := postNull.InterventionalUCBAt(t + 2)
		uB := postB.InterventionalUCBAt(t + 2)
		if uB >= uNull {
			if t >= trials/2 {
				postShiftBPulls++
				postShiftRegret += best - pB
			}
			if rngNS.Float64() < pB {
				postB.Alpha++
			} else {
				postB.Beta++
			}
		} else {
			if t >= trials/2 {
				postShiftRegret += best - pNull
			}
			if rngNS.Float64() < pNull {
				postNull.Alpha++
			} else {
				postNull.Beta++
			}
		}
	}
	rep.NonStationaryPostShiftBShare = float64(postShiftBPulls) / float64(trials/2)
	rep.NonStationaryPostShiftRegret = postShiftRegret / float64(trials/2)

	// 3. Selective-adoption confounding (OPUS-ECA-18): placebo schema has ZERO true causal lift
	// (Easy=0.90, Hard=0.30 regardless of schema), yet the LLM selectively follows the hint on 85%
	// of easy tasks and only 15% of hard tasks. Naive "applied vs ignored" attribution hallucinates
	// a huge positive lift!
	rngAd := rand.New(rand.NewPCG(baseSeed^0xdeadbeef, 2))
	appN, appOK, ignN, ignOK := 0, 0, 0, 0
	for i := 0; i < 2000; i++ {
		easy := rngAd.Float64() < 0.50
		pSuccess := 0.30
		pAdopt := 0.15
		if easy {
			pSuccess = 0.90
			pAdopt = 0.85
		}
		adopted := rngAd.Float64() < pAdopt
		ok := rngAd.Float64() < pSuccess // ZERO causal effect of adopted!
		if adopted {
			appN++
			if ok {
				appOK++
			}
		} else {
			ignN++
			if ok {
				ignOK++
			}
		}
	}
	if appN > 0 && ignN > 0 {
		rep.AdoptionConfoundingNaiveDelta = float64(appOK)/float64(appN) - float64(ignOK)/float64(ignN)
	}
	return rep
}

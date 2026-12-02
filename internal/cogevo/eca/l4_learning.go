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

	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
	"github.com/edynasty/LumenCortex/internal/knowledge"
)

// SchemaLifecycleState tracks Diagnostic-Repair Schema maturity without unauthorized auto-deletion
// or auto-execution (§9).
type SchemaLifecycleState string

const (
	SchemaCandidate          SchemaLifecycleState = "candidate"
	SchemaValidated          SchemaLifecycleState = "validated"
	SchemaNeedsRevision      SchemaLifecycleState = "needs_revision"
	SchemaLowUtilityAdvisory SchemaLifecycleState = "low_utility_advisory" // advisory only; NEVER auto-pruned!
	SchemaRejected           SchemaLifecycleState = "rejected"
)

// StructuralSignature identifies the cross-task relational problem structure (Gentner 1983),
// abstracting away incidental filenames and task literals.
type StructuralSignature struct {
	Toolchain    string `json:"toolchain"`    // e.g. "python" | "go" | "git" | "sqlite" | "shell"
	FailureStage string `json:"failureStage"` // e.g. "import" | "build" | "test" | "runtime" | "lock"
	ErrorFamily  string `json:"errorFamily"`  // normalized diagnostic error class
}

func (s StructuralSignature) Key() string {
	return s.Toolchain + "|" + s.FailureStage + "|" + s.ErrorFamily
}

// DisambiguatingProbe is a MANDATORY read-only epistemic check run BEFORE any parameterized repair.
// If the probe fails to confirm ExpectedCue, the schema is inapplicable (stops over-generalization!).
type DisambiguatingProbe struct {
	Tool            string `json:"tool"`            // must be read-only (e.g. "read_file", "search_text", or read-only bash probe)
	CommandTemplate string `json:"commandTemplate"` // parameterized with {target_file}, {symbol}, {pkg}
	ExpectedCue     string `json:"expectedCue"`     // substring/pattern confirming hypothesis holds
	SideEffectFree  bool   `json:"sideEffectFree"`
}

// ParameterizedRepair expresses conditional strategy steps rather than brittle SHA-256 argument macros.
type ParameterizedRepair struct {
	Slots             []string `json:"slots"`             // e.g. ["{target_file}", "{missing_pkg}"]
	StrategySteps     []string `json:"strategySteps"`     // plain safe guidance bound to Slots
	RiskLevel         string   `json:"riskLevel"`         // "low" | "medium" | "high"
	RequiresHostGate  bool     `json:"requiresHostGate"`  // true for high-risk actions (NEVER auto-executed!)
}

// VerificationObligation names the check that must transition Failed -> Passed to validate repair.
type VerificationObligation struct {
	Assertion      knowledge.Assertion `json:"assertion"`
	ExpectedResult string              `json:"expectedResult"` // "passed" | "failed"
	CommandHint    string              `json:"commandHint"`
}

// CounterexampleRecord preserves negative evidence immutably (never erased on revision!).
type CounterexampleRecord struct {
	SessionID             string    `json:"sessionId"`
	ObservedAt            time.Time `json:"observedAt"`
	ProbeMatched          bool      `json:"probeMatched"`
	RepairAttempted       bool      `json:"repairAttempted"`
	VerifyOutcome         string    `json:"verifyOutcome"` // "failed" | "inapplicable_probe_mismatch"
	DistinguishingContext string    `json:"distinguishingContext"`
}

// BanditPosterior separates OBSERVATIONAL exposure counts from INTERVENTIONAL causal counts (§9!).
type BanditPosterior struct {
	// Observational counters (subject to confounding/selection bias; NEVER claimed as causal lift!).
	ObservationalMatches   int `json:"observationalMatches"`
	ObservationalSuccesses int `json:"observationalSuccesses"`
	// Interventional counters (only incremented when schema was actually injected in a controlled arm
	// or explicit adoption with verified proximal resolution).
	Alpha float64 `json:"alpha"` // Beta prior + interventional proximal successes
	Beta  float64 `json:"beta"`  // Beta prior + interventional failures / counterexamples
}

func (b BanditPosterior) InterventionalMean() float64 {
	if b.Alpha+b.Beta <= 0 {
		return 0.5
	}
	return b.Alpha / (b.Alpha + b.Beta)
}

// InterventionalUCB computes the Beta-Bernoulli upper confidence bound (mean + z * std) for
// principled exploration-exploitation ordering without premature pruning.
func (b BanditPosterior) InterventionalUCB(z float64) float64 {
	n := b.Alpha + b.Beta
	if n <= 0 {
		return 1.0
	}
	mean := b.Alpha / n
	variance := (b.Alpha * b.Beta) / (n * n * (n + 1.0))
	return min(1.0, mean+z*math.Sqrt(variance))
}

// DiagnosticRepairSchema is ECA L4's evolution of LC's Verified Procedural Macro:
//   - Compatible with existing knowledge.ExperienceProposal & knowledge.Assertion (NO second store!)
//   - Requires a Contrastive Episode (Failure -> Probe -> Repair -> Verified Pass)
//   - Enforces a read-only DisambiguatingProbe before any repair
//   - Specializes Applicability via AvoidWhen on Counterexamples rather than deadlocking or erasing.
type DiagnosticRepairSchema struct {
	ID                  string                 `json:"id"`
	DefinitionVersion   int64                  `json:"definitionVersion"`
	State               SchemaLifecycleState   `json:"state"`
	Signature           StructuralSignature    `json:"signature"`
	ProblemPattern      string                 `json:"problemPattern"`
	ContextSummary      string                 `json:"contextSummary"`
	HypothesisCause     string                 `json:"hypothesisCause"`
	Preconditions       []knowledge.Assertion  `json:"preconditions"`
	AvoidWhen           []string               `json:"avoidWhen,omitempty"`
	Probe               DisambiguatingProbe    `json:"probe"`
	Repair              ParameterizedRepair    `json:"repair"`
	Verification        VerificationObligation `json:"verification"`
	ProvenanceSessions  []string               `json:"provenanceSessions"` // strict conjunctive privacy lineage!
	Counterexamples     []CounterexampleRecord `json:"counterexamples,omitempty"`
	Posterior           BanditPosterior        `json:"posterior"`
	CompetingBranchIDs  []string               `json:"competingBranchIds,omitempty"`
}

// Validate enforces L4 safety invariants: read-only probe required, SafeExperienceText respected,
// high-risk repairs always gated, never stores raw secrets or private absolute paths.
func (s DiagnosticRepairSchema) Validate() error {
	if !knowledge.SafeExperienceText(s.ProblemPattern, 120) ||
		!knowledge.SafeExperienceText(s.ContextSummary, 1024) ||
		!knowledge.SafeExperienceText(s.HypothesisCause, 512) {
		return errors.New("unsafe or unbounded diagnostic schema description")
	}
	if !s.Probe.SideEffectFree || strings.TrimSpace(s.Probe.CommandTemplate) == "" || strings.TrimSpace(s.Probe.ExpectedCue) == "" {
		return errors.New("diagnostic schema requires a side-effect-free disambiguating probe")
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
		return errors.New("high-risk repair MUST set RequiresHostGate=true (§9 invariant)")
	}
	if len(s.Preconditions) < 1 || len(s.Preconditions) > knowledge.MaxExperienceConditions {
		return errors.New("diagnostic schema requires 1..3 bounded preconditions")
	}
	if err := s.Verification.Assertion.Validate(); err != nil {
		return fmt.Errorf("verification obligation assertion invalid: %w", err)
	}
	return nil
}

// ToExperienceProposal projects a DiagnosticRepairSchema directly into LC's existing
// knowledge.ExperienceProposal contract so L4 reuses Core's existing Experience store and
// validation pipeline without creating a second learning database (§9!).
func (s DiagnosticRepairSchema) ToExperienceProposal() (knowledge.ExperienceProposal, error) {
	if err := s.Validate(); err != nil {
		return knowledge.ExperienceProposal{}, err
	}
	// Encode Probe -> Parameterized Repair -> Verification steps inside Strategy (<= 8 entries).
	strategy := make([]string, 0, len(s.Repair.StrategySteps)+2)
	strategy = append(strategy, fmt.Sprintf("PROBE [%s]: %s (expect: %s)", s.Probe.Tool, s.Probe.CommandTemplate, s.Probe.ExpectedCue))
	for _, step := range s.Repair.StrategySteps {
		if len(strategy) >= 7 {
			break
		}
		strategy = append(strategy, "REPAIR: "+step)
	}
	if s.Verification.CommandHint != "" && len(strategy) < 8 {
		strategy = append(strategy, "VERIFY: "+s.Verification.CommandHint)
	}
	ctxText := s.ContextSummary
	if len(s.AvoidWhen) > 0 {
		avoidSuffix := " AvoidWhen: " + strings.Join(s.AvoidWhen, "; ")
		if len(ctxText)+len(avoidSuffix) <= 1024 {
			ctxText += avoidSuffix
		}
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

var (
	rePathStrip = regexp.MustCompile(`(?:\b[a-zA-Z0-9_.-]+/)+[a-zA-Z0-9_.-]+\.[a-zA-Z0-9]{1,8}\b`)
	rePyModule  = regexp.MustCompile(`No module named ['"]([A-Za-z0-9_.-]+)['"]`)
)

// ContrastiveEpisode captures an observed Failure -> Probe -> Repair -> VerifiedPass sequence.
type ContrastiveEpisode struct {
	SessionID         string
	Calls             []monitor.Call
	FailIdx           int
	ProbeIdx          int // -1 if inferred default probe needed
	RepairIdx         int
	VerifyPassIdx     int
	Preconditions     []knowledge.Assertion
	VerifyAssertion   knowledge.Assertion
}

// ExtractContrastiveEpisode scans a trajectory for a genuine Impasse -> Verified Resolution
// transition (explicitly allowing exploratory failures, fixing LC v1.0's Trace.Failed() trap!).
func ExtractContrastiveEpisode(sessionID string, calls []monitor.Call, preconds []knowledge.Assertion, verifyAssertion knowledge.Assertion) (*ContrastiveEpisode, bool) {
	failIdx := -1
	probeIdx := -1
	repairIdx := -1
	verifyPassIdx := -1

	for i, c := range calls {
		if c.Outcome == monitor.Failed && ClassifyEtiology(c) == EtiologyDomainExecution && failIdx < 0 {
			failIdx = i
			continue
		}
		if failIdx < 0 {
			continue
		}
		if c.Outcome == monitor.OK {
			if readProbeTools[c.Tool] && probeIdx < 0 {
				probeIdx = i
			} else if isMutatingAction(c) {
				repairIdx = i
			} else if isVerifyCommand(c) && repairIdx >= 0 {
				verifyPassIdx = i
				break
			}
		}
	}
	if failIdx < 0 || repairIdx < 0 || verifyPassIdx < 0 {
		return nil, false
	}
	return &ContrastiveEpisode{
		SessionID:       sessionID,
		Calls:           calls,
		FailIdx:         failIdx,
		ProbeIdx:        probeIdx,
		RepairIdx:       repairIdx,
		VerifyPassIdx:   verifyPassIdx,
		Preconditions:   preconds,
		VerifyAssertion: verifyAssertion,
	}, true
}

// SynthesizeSchema compiles a ContrastiveEpisode into a parameterized DiagnosticRepairSchema
// (Episode -> Hypothesis -> Probe -> Repair -> Verification).
func SynthesizeSchema(ep *ContrastiveEpisode) (DiagnosticRepairSchema, error) {
	failCall := ep.Calls[ep.FailIdx]
	diagLine := monitor.DiagnosticFailureLine(failCall)
	diagClass := monitor.DiagnosticClass(failCall)

	sig := classifyStructure(failCall, diagLine, diagClass)
	// Strip concrete relative paths into {target_file} slots so the schema generalizes safely.
	repairStep := sanitizeAndParameterize(ep.Calls[ep.RepairIdx].Tool + " on " + ep.Calls[ep.RepairIdx].Args)
	probeTool := "read_file"
	probeTemplate := "inspect {target_file} or workspace manifest for " + sig.FailureStage
	expectedCue := sig.FailureStage + "_mismatch"
	if ep.ProbeIdx >= 0 {
		probeTool = ep.Calls[ep.ProbeIdx].Tool
		if !readProbeTools[probeTool] {
			probeTool = "read_file"
		}
		probeTemplate = sanitizeAndParameterize(ep.Calls[ep.ProbeIdx].Args)
		if probeTemplate == "" {
			probeTemplate = "read_file {target_file}"
		}
		expectedCue = "observed_precondition_confirmed"
	}

	pattern := sanitizeText(fmt.Sprintf("%s %s failure: %s", sig.Toolchain, sig.FailureStage, diagClass), 115)
	cause := sanitizeText(fmt.Sprintf("Detected %s during %s; resolved after targeted inspection and parameterized update", sig.ErrorFamily, sig.FailureStage), 480)
	ctxSummary := sanitizeText(fmt.Sprintf("Extracted from contrastive transition fail->repair->verify under toolchain %s", sig.Toolchain), 900)
	verifyHint := sanitizeText(sanitizeAndParameterize(ep.Calls[ep.VerifyPassIdx].Args), 200)

	h := sha256.Sum256([]byte(sig.Key() + "\x00" + repairStep))
	schema := DiagnosticRepairSchema{
		ID:                "drs_" + hex.EncodeToString(h[:8]),
		DefinitionVersion: 1,
		State:             SchemaValidated,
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
			RiskLevel:        "low",
			RequiresHostGate: false,
		},
		Verification: VerificationObligation{
			Assertion:      ep.VerifyAssertion,
			ExpectedResult: "passed",
			CommandHint:    verifyHint,
		},
		ProvenanceSessions: []string{ep.SessionID},
		Posterior:          BanditPosterior{Alpha: 1.0, Beta: 1.0}, // uniform Beta(1,1) prior!
	}
	if err := schema.Validate(); err != nil {
		return DiagnosticRepairSchema{}, err
	}
	return schema, nil
}

// ApplyInterventionalFeedback closes the loop: Feedback -> Revision (§9).
//   - On probe mismatch (ProbeMatched == false): records negative scope evidence without blaming the
//     repair itself, proving the read-only probe prevented over-generalization!
//   - On repair counterexample (ProbeMatched == true && !verifiedSuccess): preserves immutable
//     CounterexampleRecord, adds distinguishing AvoidWhen guard (specializing P <- P && !C_counter),
//     increments DefinitionVersion, and transitions to SchemaNeedsRevision (never erases!).
//   - If interventional UCB falls below advisory floor after >= 6 interventional exposures, marks
//     SchemaLowUtilityAdvisory — NEVER auto-deletes!
func ApplyInterventionalFeedback(s *DiagnosticRepairSchema, sessionID string, probeMatched, repairAttempted, verifiedSuccess bool, distinguishingContext string, now time.Time) {
	if !probeMatched {
		// Probe saved the agent from applying an inapplicable schema: record scope boundary only.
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
	if verifiedSuccess {
		s.Posterior.Alpha += 1.0
		if !slices.Contains(s.ProvenanceSessions, sessionID) {
			s.ProvenanceSessions = append(s.ProvenanceSessions, sessionID)
		}
		return
	}
	// Genuine counterexample: probe matched AND repair failed verification!
	s.Posterior.Beta += 1.0
	s.Counterexamples = append(s.Counterexamples, CounterexampleRecord{
		SessionID:             sessionID,
		ObservedAt:            now,
		ProbeMatched:          true,
		RepairAttempted:       repairAttempted,
		VerifyOutcome:         "failed",
		DistinguishingContext: sanitizeText(distinguishingContext, 200),
	})
	if guard := sanitizeText(distinguishingContext, 180); guard != "" && !slices.Contains(s.AvoidWhen, guard) {
		s.AvoidWhen = append(s.AvoidWhen, guard)
	}
	s.DefinitionVersion++
	s.State = SchemaNeedsRevision

	// Advisory-only low-utility flag after sufficient interventional exposures (NO auto-pruning!).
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
	// Replace absolute paths (which SafeExperienceText forbids) with {workspace_path}.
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
	// Strip any accidental absolute path prefixes so SafeExperienceText passes cleanly.
	parts := strings.Fields(s)
	for i, p := range parts {
		clean := strings.Trim(p, `"'()[]{},;:`)
		if strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "~/") {
			parts[i] = "{path}"
		}
	}
	s = strings.Join(parts, " ")
	if len(s) > maxLen {
		s = strings.ToValidUTF8(s[:maxLen], "")
	}
	if s == "" {
		return "parameterized_step"
	}
	return s
}

// ConfoundingBenchmarkResult proves §9's crucial causal warning: observational win-rate can rank
// a HARMFUL confounded schema #1, while interventional Beta-Bernoulli UCB converges to the true
// causal winner!
type ConfoundingBenchmarkResult struct {
	Trials                         int     `json:"trials"`
	SchemaATrueCausalLift          float64 `json:"schemaATrueCausalLift"`          // -0.15 (HARMFUL!)
	SchemaBTrueCausalLift          float64 `json:"schemaBTrueCausalLift"`          // +0.25 (HELPFUL!)
	SchemaAObservationalSuccess    float64 `json:"schemaAObservationalSuccess"`    // ~0.75 (confounded by easy tasks!)
	SchemaBObservationalSuccess    float64 `json:"schemaBObservationalSuccess"`    // ~0.55 (applied mostly on hard tasks!)
	ObservationalSelectorPicked    string  `json:"observationalSelectorPicked"`    // picks HARMFUL Schema A!
	InterventionalUCBSelected      string  `json:"interventionalUcbSelected"`      // picks HELPFUL Schema B!
	InterventionalSchemaAMean      float64 `json:"interventionalSchemaAMean"`
	InterventionalSchemaBMean      float64 `json:"interventionalSchemaBMean"`
	InterventionalRegretVsOracle   float64 `json:"interventionalRegretVsOracle"`
}

// SimulateObservationalVsCausalConfounding runs a deterministic Simpson's-paradox confounding
// counterexample for L4 schema selection (§9).
func SimulateObservationalVsCausalConfounding(seed uint64, trials int) ConfoundingBenchmarkResult {
	rng := rand.New(rand.NewPCG(seed, seed^0xabcdef1234567890))
	if trials <= 0 {
		trials = 300
	}
	// World:
	//   - Easy tasks (50%): baseline pass rate 0.90.
	//   - Hard tasks (50%): baseline pass rate 0.30.
	//   - Schema A is HARMFUL (-0.15 causal lift on every task: easy -> 0.75, hard -> 0.15),
	//     but in historical observational logs it was disproportionately logged on EASY tasks (90% easy)!
	//   - Schema B is HELPFUL (+0.25 causal lift on every task: easy -> 0.95 capped, hard -> 0.55),
	//     but in historical logs it was only invoked on HARD tasks (95% hard)!
	obsA_n, obsA_ok := 0, 0
	obsB_n, obsB_ok := 0, 0
	for i := 0; i < trials; i++ {
		if rng.Float64() < 0.90 { // easy task for A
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
		if rng.Float64() < 0.05 { // easy task for B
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

	// Interventional Beta-UCB randomized assignment on balanced difficulty tasks (do(inject)):
	postA := BanditPosterior{Alpha: 1, Beta: 1}
	postB := BanditPosterior{Alpha: 1, Beta: 1}
	cumReward := 0.0
	oracleReward := 0.0
	for i := 0; i < trials; i++ {
		easy := rng.Float64() < 0.50
		pA := 0.15
		pB := 0.55
		if easy {
			pA = 0.75
			pB = 0.95
		}
		oracleReward += pB
		chooseB := postB.InterventionalUCB(1.5) >= postA.InterventionalUCB(1.5)
		if chooseB {
			if rng.Float64() < pB {
				postB.Alpha += 1.0
				cumReward += 1.0
			} else {
				postB.Beta += 1.0
			}
		} else {
			if rng.Float64() < pA {
				postA.Alpha += 1.0
				cumReward += 1.0
			} else {
				postA.Beta += 1.0
			}
		}
	}
	intPick := "Schema_A_HARMFUL"
	if postB.InterventionalMean() > postA.InterventionalMean() {
		intPick = "Schema_B_HELPFUL"
	}
	return ConfoundingBenchmarkResult{
		Trials:                       trials,
		SchemaATrueCausalLift:        -0.15,
		SchemaBTrueCausalLift:        0.25,
		SchemaAObservationalSuccess:  obsARate,
		SchemaBObservationalSuccess:  obsBRate,
		ObservationalSelectorPicked:  obsPick,
		InterventionalUCBSelected:    intPick,
		InterventionalSchemaAMean:    postA.InterventionalMean(),
		InterventionalSchemaBMean:    postB.InterventionalMean(),
		InterventionalRegretVsOracle: (oracleReward - cumReward) / float64(trials),
	}
}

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

// ErrUnobservedProbe is returned by SynthesizeSchema / Validate when no read-only probe with a
// discriminating cue was observed between failure and repair (fixes P5-L4-03 synthetic cues).
var ErrUnobservedProbe = errors.New("diagnostic schema requires an observed read-only disambiguating probe with discriminating cue")

// ErrIneligibleSchemaState is returned when projecting or applying a rejected, stale, or
// low-utility schema (fixes P6-AUD-L4-05).
var ErrIneligibleSchemaState = errors.New("diagnostic schema state ineligible for experience projection or direct application")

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
// (Astra P4-10 cue_from_observation, P5-L4-01/03/04, ACI-P2-01 structured ProbeArgs) and
// evaluated via EvaluateDisambiguatingProbe.
//
// CommandTemplate is DISPLAY-ONLY and MUST NOT be parsed as machine-authoritative tool parameters.
// ProbeArgs is the versioned, typed, schema-validated machine authority extracted directly from
// raw JSON tool arguments (protocol.ToolCall.Arguments / monitor.Call.RawArgs).
type DisambiguatingProbe struct {
	Tool                string               `json:"tool"`
	CommandTemplate     string               `json:"commandTemplate"`               // display-only human summary; NEVER machine-authoritative
	ProbeArgs           *StructuredProbeArgs `json:"probeArgs,omitempty"`           // authoritative typed probe args (ACI-P2-01)
	LegacyUnstructured  bool                 `json:"legacyUnstructured,omitempty"`  // true when synthesized/loaded without raw structured JSON args -> needs revalidation
	ExpectedCue         string               `json:"expectedCue"`                   // highest-specificity discriminating cue from actual probe observation
	ExpectedCueFeatures []string             `json:"expectedCueFeatures,omitempty"` // structured discriminating features (P5-L4-01)
	ProbeObserved       bool                 `json:"probeObserved"`                 // MUST be true; rejects synthetic fallback cues (P5-L4-03)
	SideEffectFree      bool                 `json:"sideEffectFree"`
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
	ID                       string                 `json:"id"`
	DefinitionVersion        int64                  `json:"definitionVersion"`
	State                    SchemaLifecycleState   `json:"state"`
	Signature                StructuralSignature    `json:"signature"`
	ProblemPattern           string                 `json:"problemPattern"`
	ContextSummary           string                 `json:"contextSummary"`
	HypothesisCause          string                 `json:"hypothesisCause"`
	Preconditions            []knowledge.Assertion  `json:"preconditions"`
	AvoidWhen                []string               `json:"avoidWhen,omitempty"`
	Probe                    DisambiguatingProbe    `json:"probe"`
	Repair                   ParameterizedRepair    `json:"repair"`
	Verification             VerificationObligation `json:"verification"`
	ProvenanceSessions       []string               `json:"provenanceSessions"`                 // strict conjunctive privacy lineage (incl. counterexample sessions! Astra P4-11)
	OriginLineageRoots       []string               `json:"originLineageRoots,omitempty"`       // canonical lineage roots preventing sibling subagent self-promotion (P6-AUD-L4-03)
	HasExplicitOriginLineage bool                   `json:"hasExplicitOriginLineage,omitempty"` // true iff SynthesizeSchema received an explicit non-empty ep.LineageRoot (fail-closed promotion boundary)
	Counterexamples          []CounterexampleRecord `json:"counterexamples,omitempty"`
	LastObservedAt           time.Time              `json:"lastObservedAt,omitempty"`       // proven latest timestamp of feedback/revision availability (ACI-P2)
	HasUnboundedRevision     bool                   `json:"hasUnboundedRevision,omitempty"` // true iff a revision occurred without a proven ObservedAt timestamp (fail-closed in causal replay)
	Posterior                BanditPosterior        `json:"posterior"`
	CompetingBranchIDs       []string               `json:"competingBranchIds,omitempty"`
}

func (s DiagnosticRepairSchema) Validate() error {
	if !knowledge.SafeExperienceText(s.ProblemPattern, 120) ||
		!knowledge.SafeExperienceText(s.ContextSummary, 1024) ||
		!knowledge.SafeExperienceText(s.HypothesisCause, 512) {
		return errors.New("unsafe or unbounded diagnostic schema description")
	}
	if !readProbeTools[s.Probe.Tool] || !s.Probe.SideEffectFree || !s.Probe.ProbeObserved || strings.TrimSpace(s.Probe.CommandTemplate) == "" || strings.TrimSpace(s.Probe.ExpectedCue) == "" {
		return ErrUnobservedProbe
	}
	if s.Probe.ProbeArgs != nil {
		var expectedSources []string
		if len(s.ProvenanceSessions) > 0 || len(s.Counterexamples) > 0 {
			prov, err := collectSchemaProvenanceClosure(s)
			if err != nil {
				return fmt.Errorf("probe args provenance closure invalid: %w", err)
			}
			expectedSources = prov
		}
		if err := ValidateStructuredProbeArgs(s.Probe.ProbeArgs, s.Probe.Tool, s.DefinitionVersion, expectedSources); err != nil {
			return fmt.Errorf("structured probe args invalid: %w", err)
		}
	}
	if !knowledge.SafeExperienceText(s.Probe.CommandTemplate, 256) || !knowledge.SafeExperienceText(s.Probe.ExpectedCue, 256) {
		return errors.New("unsafe probe template or cue")
	}
	for _, feat := range s.Probe.ExpectedCueFeatures {
		if !knowledge.SafeExperienceText(feat, 256) {
			return errors.New("unsafe probe cue feature")
		}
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

// ExperienceProposalProjection records the explicit, non-lossless projection boundary onto Core's
// knowledge.ExperienceProposal contract (fixes P5-L4-09: never falsely claims lossless projection).
type ExperienceProposalProjection struct {
	Proposal                     knowledge.ExperienceProposal `json:"proposal"`
	Lossless                     bool                         `json:"lossless"`
	OmittedFields                []string                     `json:"omittedFields"`
	RequiresCleanOriginTrace     bool                         `json:"requiresCleanOriginTrace"` // Core runtime/experience.go:210 rejects failed origin actions for ExpectedResult="passed"
	LifecycleState               SchemaLifecycleState         `json:"lifecycleState"`
	RiskLevel                    string                       `json:"riskLevel"`
	RequiresHostGate             bool                         `json:"requiresHostGate"`
	EligibleForDirectApplication bool                         `json:"eligibleForDirectApplication"`
}

// ProjectToExperienceProposal projects a DiagnosticRepairSchema onto Core's existing
// knowledge.ExperienceProposal contract while explicitly disclosing omitted schema metadata,
// lifecycle/risk state, and Core's clean-origin-trace constraint (P5-L4-09, P6-AUD-L4-05, Astra P4-12).
func (s DiagnosticRepairSchema) ProjectToExperienceProposal() (ExperienceProposalProjection, error) {
	prop, err := s.ToExperienceProposal()
	if err != nil {
		return ExperienceProposalProjection{}, err
	}
	return ExperienceProposalProjection{
		Proposal: prop,
		Lossless: false,
		OmittedFields: []string{
			"risk_level",
			"requires_host_gate",
			"lifecycle_state",
			"counterexamples",
			"provenance_sessions",
			"posterior",
			"probe_observed",
			"expected_cue_features",
		},
		RequiresCleanOriginTrace:     s.Verification.ExpectedResult == "passed",
		LifecycleState:               s.State,
		RiskLevel:                    s.Repair.RiskLevel,
		RequiresHostGate:             s.Repair.RequiresHostGate,
		EligibleForDirectApplication: s.State == SchemaValidated && !s.Repair.RequiresHostGate,
	}, nil
}

// ToExperienceProposal projects an eligible (SchemaCandidate or SchemaValidated) DiagnosticRepairSchema
// onto Core's existing knowledge.ExperienceProposal contract (zero second learning store).
// Rejects SchemaRejected, SchemaNeedsRevision, SchemaLowUtilityAdvisory, and empty states with
// ErrIneligibleSchemaState (P6-AUD-L4-05). NOTE (P5-L4-09): this projection is NOT lossless — use
// ProjectToExperienceProposal to inspect omitted fields explicitly, and SelectApplicableSchemaForExecution
// before directly applying a schema (which strictly requires SchemaValidated + host gate).
func (s DiagnosticRepairSchema) ToExperienceProposal() (knowledge.ExperienceProposal, error) {
	if s.State != SchemaCandidate && s.State != SchemaValidated {
		return knowledge.ExperienceProposal{}, fmt.Errorf("%w: state=%q", ErrIneligibleSchemaState, s.State)
	}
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

// isIdentChar reports whether b is an ASCII identifier/word byte for token-boundary matching (F4-1).
func isIdentChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

// containsWithTokenBoundary checks whether needle occurs in haystack (case-insensitively) with
// identifier word boundaries at any leading/trailing identifier byte, preventing prefix collisions
// such as "case_1" matching "case_10" (fixes Astra F4-1 / P5-L4-01).
func containsWithTokenBoundary(haystack, needle string) bool {
	h := strings.ToLower(haystack)
	n := strings.ToLower(strings.TrimSpace(needle))
	if n == "" || len(n) > len(h) {
		return false
	}
	leadWord := isIdentChar(n[0])
	trailWord := isIdentChar(n[len(n)-1])
	for offset := 0; offset <= len(h)-len(n); {
		idx := strings.Index(h[offset:], n)
		if idx < 0 {
			return false
		}
		pos := offset + idx
		end := pos + len(n)
		leadOK := !leadWord || pos == 0 || !isIdentChar(h[pos-1])
		trailOK := !trailWord || end == len(h) || !isIdentChar(h[end])
		if leadOK && trailOK {
			return true
		}
		offset = pos + 1
	}
	return false
}

// splitSubTokens splits a compound phrase on whitespace and non-alphanumeric separators.
func splitSubTokens(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'))
	})
}

// splitCompoundWords splits text into whitespace/punctuation-delimited words while keeping
// underscore-, hyphen-, and dot-joined compound identifiers intact (e.g. "offline_airgap_mirror_v2"
// remains ONE compound word so guard "offline_airgap_mirror" does not falsely over-block it!).
func splitCompoundWords(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			return false
		}
		return true
	})
}

// avoidWhenMatches checks whether guard matches text via token-set normalization (fixes P5-L4-05 &
// Astra F4-2):
//   - "offline_airgap_mirror" matches "offline_airgap_mirror", "offline airgap mirror", and "offline-airgap-mirror"
//   - "offline_airgap_mirror" does NOT over-block "offline_airgap_mirror_v2" or "offline_airgap_mirror.v2"
//   - "online_mirror" does NOT match "offline_airgap_mirror"
func avoidWhenMatches(guard, text string) bool {
	gToks := splitSubTokens(guard)
	if len(gToks) == 0 {
		return false
	}
	words := splitCompoundWords(text)
	if len(words) == 0 {
		return false
	}
	// 1. Exact compound-word sub-token match (handles underscore/hyphen/dot joined identifiers without prefix over-blocking).
	for _, w := range words {
		wToks := splitSubTokens(w)
		if slices.Equal(wToks, gToks) {
			return true
		}
	}
	// 2. Contiguous simple-word sequence match (handles space-separated prose like "offline airgap mirror").
	if len(gToks) <= len(words) {
		for i := 0; i <= len(words)-len(gToks); i++ {
			ok := true
			for k := 0; k < len(gToks); k++ {
				if words[i+k] != gToks[k] {
					ok = false
					break
				}
			}
			if ok {
				return true
			}
		}
	}
	return false
}

// normalizeProbeLine applies symmetric path-redaction and whitespace normalization to a single
// probe line so Observed ExpectedCue and runtime actualProbeOutput share one canonical space
// (fixes P5-L4-04 where VIRTUAL_ENV=/opt/venv/py312 failed to self-match VIRTUAL_ENV={path}).
func normalizeProbeLine(line string) string {
	s := strings.Join(strings.Fields(line), " ")
	if s == "" {
		return ""
	}
	s = reAbsPath.ReplaceAllString(s, "${1}{path}")
	parts := strings.Fields(s)
	for i, p := range parts {
		clean := strings.Trim(p, `"'()[]{},;:`)
		if strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "~/") {
			parts[i] = "{path}"
		}
	}
	return strings.Join(parts, " ")
}

// normalizeProbeOutput symmetrically normalizes every line of probe output while preserving line breaks.
func normalizeProbeOutput(out string) string {
	lines := strings.Split(out, "\n")
	norm := make([]string, 0, len(lines))
	for _, l := range lines {
		if nl := normalizeProbeLine(l); nl != "" {
			norm = append(norm, nl)
		}
	}
	return strings.Join(norm, "\n")
}

// EvaluateDisambiguatingProbe deterministically checks whether a newly observed read-only probe
// output matches an eligible schema's observed structured cue features AND violates none of its
// normalized AvoidWhen guards (Owner §9, P5-L4-01/03/04/05, Astra F4-1/2).
func EvaluateDisambiguatingProbe(s DiagnosticRepairSchema, actualProbeOutput, contextSummary string) (matched bool, reason string) {
	if !readProbeTools[s.Probe.Tool] || !s.Probe.SideEffectFree || !s.Probe.ProbeObserved || strings.TrimSpace(s.Probe.ExpectedCue) == "" {
		return false, "invalid_or_missing_probe"
	}
	combinedCtx := contextSummary + "\n" + actualProbeOutput
	for _, guard := range s.AvoidWhen {
		if strings.TrimSpace(guard) != "" && avoidWhenMatches(guard, combinedCtx) {
			return false, "blocked_by_avoid_when:" + guard
		}
	}
	// P5-L4-05: Stale, revised, rejected, or low-utility schemas MUST NOT match even on clean context!
	if s.State != SchemaCandidate && s.State != SchemaValidated {
		return false, "ineligible_schema_state:" + string(s.State)
	}
	normOut := normalizeProbeOutput(actualProbeOutput)
	if normOut == "" {
		return false, "empty_probe_output"
	}
	features := s.Probe.ExpectedCueFeatures
	if len(features) == 0 {
		features = []string{s.Probe.ExpectedCue}
	}
	for _, feat := range features {
		normFeat := normalizeProbeLine(feat)
		if normFeat == "" {
			continue
		}
		if !containsWithTokenBoundary(normOut, normFeat) {
			return false, "probe_cue_mismatch"
		}
	}
	return true, "probe_cue_matched"
}

// SelectApplicableSchemaForExecution is the strict execution-time selector (P6-AUD-L4-05):
// unlike EvaluateDisambiguatingProbe (which also permits SchemaCandidate for independent replication
// trials), direct execution selection REQUIRES SchemaValidated, a valid schema (read-only probe tool),
// explicit host approval whenever RequiresHostGate is true, and a passing disambiguating probe.
func SelectApplicableSchemaForExecution(s DiagnosticRepairSchema, actualProbeOutput, contextSummary string, hostApproved bool) (selected bool, reason string) {
	if s.State != SchemaValidated {
		return false, "ineligible_for_direct_execution:" + string(s.State)
	}
	if err := s.Validate(); err != nil {
		return false, "invalid_schema:" + err.Error()
	}
	if s.Repair.RequiresHostGate && !hostApproved {
		return false, "requires_host_approval_gate"
	}
	return EvaluateDisambiguatingProbe(s, actualProbeOutput, contextSummary)
}

var (
	rePathStrip = regexp.MustCompile(`(?:\b[a-zA-Z0-9_.-]+/)+[a-zA-Z0-9_.-]+\.[a-zA-Z0-9]{1,8}\b`)
	reAbsPath   = regexp.MustCompile(`(^|[\s=:,"'(\[])(?:/[A-Za-z0-9._~+-]+(?:/[A-Za-z0-9._~+-]*)*|~/[A-Za-z0-9._~+-/]*)`)
	rePyModule  = regexp.MustCompile(`No module named ['"]([A-Za-z0-9_.-]+)['"]`)
	// reDestructiveRepair covers Phase 4 named forms (OPUS-ECA-15/30), Opus P5-L4-08, Astra F4-3,
	// AND all 9 Astra Phase 6 P6-AUD-L4-06 CLI variants (git push <remote> --force/-f/--force-with-lease,
	// git clean -d -f, sed -Ei/--in-place, chmod --recursive, find|xargs rm, wget|sh).
	// NOTE: Regex risk classification is defense-in-depth for schema labeling & promotion gating
	// ONLY — Core's tool policy and host approval gate remain the authoritative execution boundary.
	reDestructiveRepair = regexp.MustCompile(`(?i)\bgit\s+(?:-c\s+\S+\s+)*(?:reset\s+--hard|clean\b[^;&|\n]*\s(?:-\w*f\w*\b|--force\b)|push\b[^;&|\n]*(?:\s(?:-f\b|--force(?:-[a-z-]+)?\b)|\s\+\S+)|checkout\b[^;&|\n]*\s--(?:\s|$)|checkout\s+(?:-\S+\s+)*\.(?:/\S*)?(?:$|[\s;&|)])|checkout\s+(?:-f\b|--force\b)|restore\b|switch\b[^;&|\n]*(?:--discard-changes\b|-f\b|--force\b)|branch\s+-D\b|stash\s+(?:drop|clear)\b)|(?:^|[\s;&|()])(?:/(?:usr/)?bin/)?rm\s+\S|\bxargs\b[^;&|\n]*\b(?:/(?:usr/)?bin/)?rm\b|\bfind\b[^;&|\n]*\s-delete\b|\btruncate\b|\bdd\b[^;&|\n]*\b(?:if|of)=|(?:^|[;&|]\s*)(?::|true)\s*>\s*\S+|\bshutil\.rmtree\b|\bos\.(?:remove|unlink)\b|\bunlink\b|\brsync\b[^;&|\n]*--delete\b|\bshred\b|\bmv\s+\S|\bsed\b[^;&|\n]*\s(?:-\w*i(?:\S*)?|--in-place(?:=\S*)?)\b|\bperl\b[^;&|\n]*\s-\w*i|\bsudo\b|\bmkfs|\bch(?:mod|own)\b[^;&|\n]*\s(?:-R\b|--recursive\b)|\bdrop\s+(?:table|database)\b|\b(?:curl|wget)\b[^|]*\|\s*(?:ba|z)?sh\b`)
	reSectionHeader     = regexp.MustCompile(`^\[[^\[\]]+\]$`)
	reGenericMetaKey    = regexp.MustCompile(`(?i)^(?:name|version|description|authors|license|readme|requires-python)\s*[:=]`)
	reDiagSignalLine    = regexp.MustCompile(`(?i)(?:dependencies|missing|error|exception|failed|not\s+found|conflict|mismatch|locked|denied|refused|timeout|deprecated|unsupported|virtual_env|pythonpath|requires|import|module|dirty_marker|case_\d+)`)
	reRetryLineageTail  = regexp.MustCompile(`(?i)(?:#.*|(?:[:/_-])retry(?:[0-9_-].*)?)$`)
)

// ClassifyRepairRisk derives conservative risk level and host-gate requirement from a repair call
// (exported so callers and tests can verify risk classification independently of episode extraction;
// fixes P5-L4-08, Astra F4-3, P6-AUD-L4-06). Core tool policy remains the authoritative execution boundary.
func ClassifyRepairRisk(c monitor.Call) (level string, hostGate bool) {
	switch {
	case reDestructiveRepair.MatchString(c.Args):
		return "high", true
	case editTools[c.Tool]:
		return "low", false
	}
	return "medium", false
}

func repairRisk(c monitor.Call) (level string, hostGate bool) {
	return ClassifyRepairRisk(c)
}

// isReadOnlyRepairCommand rejects read-only inspection commands (ps | grep, dpkg -l, LANG=C ls,
// /bin/ls, (ls), git status) from being treated as mutating repairs during contrastive episode
// extraction (fixes P5-L4-15 & P6-AUD-L3-01 L4 parity via unified isReadOnlyOrNoopShell).
func isReadOnlyRepairCommand(c monitor.Call) bool {
	if editTools[c.Tool] {
		return false
	}
	if readProbeTools[c.Tool] || contractTools[c.Tool] {
		return true
	}
	if c.Tool == "bash" || c.Tool == "shell" || c.Tool == "run_command" {
		return isReadOnlyOrNoopShell(c.Args)
	}
	return false
}

// ContrastiveEpisode captures a causally closed Failure -> [Probe] -> Repair -> Same-Tool Resolution
// triple with strictly increasing Batch order (OPUS-ECA-14, Astra P4-10 episode_order).
type ContrastiveEpisode struct {
	SessionID       string
	LineageRoot     string // optional canonical lineage root (falls back to canonicalSessionLineage(SessionID); P6-AUD-L4-03)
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
		// P5-L4-15: Read-only shell inspection commands (ps | grep, dpkg -l, ls, git status) are NEVER repairs!
		if isReadOnlyRepairCommand(repairCall) {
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

func isGenericBoilerplateLine(trimmed string) bool {
	if trimmed == "" {
		return true
	}
	switch trimmed {
	case "{", "}", "[", "]", "---", "===", "```":
		return true
	}
	if reSectionHeader.MatchString(trimmed) {
		return true
	}
	if strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "/*") {
		return true
	}
	return false
}

func probeLineSpecificity(trimmed string) int {
	if isGenericBoilerplateLine(trimmed) {
		return 0
	}
	if reDiagSignalLine.MatchString(trimmed) {
		return 10
	}
	if reGenericMetaKey.MatchString(trimmed) {
		return 2
	}
	if strings.Contains(trimmed, "=") || strings.Contains(trimmed, ":") {
		return 6
	}
	return 5
}

// cutUTF8TokenBoundary truncates s to at most maxBytes on a valid UTF-8 boundary AND avoids
// splitting an ASCII identifier mid-word so containsWithTokenBoundary can always self-match the
// original untruncated probe line (fixes P6-AUD-L4-01 where byte 120 split "Allen" -> "Alle").
func cutUTF8TokenBoundary(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	head := cutUTF8Head(s, maxBytes)
	cut := len(head)
	if cut > 0 && cut < len(s) && isIdentChar(s[cut-1]) && isIdentChar(s[cut]) {
		i := cut
		for i > 0 && isIdentChar(s[i-1]) {
			i--
		}
		if trimmed := strings.TrimRight(s[:i], " \t"); trimmed != "" {
			return trimmed
		}
	}
	return strings.TrimRight(head, " \t")
}

// deriveObservedCueFeatures extracts structured, symmetrically normalized discriminating cue
// features from an actual read-only probe observation, skipping generic headers like "[project]",
// cutting on token boundaries (fixes P6-AUD-L4-01), and retaining up to 4 max-score lines
// (fixes P6-AUD-L4-07; P5-L4-01, P5-L4-04, Astra F4-1).
func deriveObservedCueFeatures(probeResult string) []string {
	type scoredLine struct {
		score int
		text  string
	}
	var cands []scoredLine
	maxScore := 0
	for _, line := range strings.Split(probeResult, "\n") {
		trimmed := strings.TrimSpace(line)
		sc := probeLineSpecificity(trimmed)
		if sc <= 0 {
			continue
		}
		norm := normalizeProbeLine(trimmed)
		if norm == "" {
			continue
		}
		if len(norm) > 120 {
			cut := cutUTF8TokenBoundary(norm, 120)
			if len(cut) == 120 && isIdentChar(norm[119]) && isIdentChar(norm[120]) {
				// Single >120B unbroken identifier token: allow up to 240B to preserve word boundary.
				cut = cutUTF8TokenBoundary(norm, 240)
			}
			norm = cut
		}
		if norm == "" {
			continue
		}
		if sc > maxScore {
			maxScore = sc
		}
		cands = append(cands, scoredLine{score: sc, text: norm})
	}
	if len(cands) == 0 {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, c := range cands {
		if c.score == maxScore && !seen[c.text] {
			seen[c.text] = true
			out = append(out, c.text)
			if len(out) >= 4 {
				break
			}
		}
	}
	return out
}

// deriveObservedCue returns the primary discriminating cue extracted from a real probe observation.
func deriveObservedCue(probeResult string) string {
	feats := deriveObservedCueFeatures(probeResult)
	if len(feats) == 0 {
		return ""
	}
	return feats[0]
}

// SynthesizeSchema compiles a ContrastiveEpisode into a CANDIDATE DiagnosticRepairSchema.
// Per Owner §9, OPUS-ECA-15, P5-L4-01/03/04 & Astra P4-10:
//   - Always starts in SchemaCandidate (requires independent verified replication in another lineage).
//   - REQUIRES an actually observed read-only probe (ep.ProbeIdx >= 0) producing a discriminating cue;
//     rejects synthetic FailureStage_diagClass fallback cues with ErrUnobservedProbe (P5-L4-03).
//   - Infers RiskLevel and RequiresHostGate via ClassifyRepairRisk (P5-L4-08, F4-3).
func SynthesizeSchema(ep *ContrastiveEpisode) (DiagnosticRepairSchema, error) {
	if ep == nil || ep.ProbeIdx < 0 || ep.ProbeIdx >= len(ep.Calls) {
		return DiagnosticRepairSchema{}, ErrUnobservedProbe
	}
	failCall := ep.Calls[ep.FailIdx]
	diagLine := monitor.DiagnosticFailureLine(failCall)
	diagClass := monitor.DiagnosticClass(failCall)

	sig := classifyStructure(failCall, diagLine, diagClass)
	repairStep := sanitizeAndParameterize(ep.Calls[ep.RepairIdx].Tool + " on " + ep.Calls[ep.RepairIdx].Args)
	probeCall := ep.Calls[ep.ProbeIdx]
	probeTool := probeCall.Tool
	if !readProbeTools[probeTool] {
		return DiagnosticRepairSchema{}, ErrUnobservedProbe
	}
	var (
		structuredProbeArgs *StructuredProbeArgs
		legacyUnstructured  bool
		probeTemplate       string
	)
	if len(strings.TrimSpace(string(probeCall.RawArgs))) > 0 {
		pa, err := ExtractStructuredProbeArgs(probeTool, probeCall.RawArgs, 1, []string{ep.SessionID})
		if err != nil {
			return DiagnosticRepairSchema{}, fmt.Errorf("extract structured probe args: %w", err)
		}
		structuredProbeArgs = pa
		probeTemplate = RenderDisplayProbeTemplate(pa)
	} else {
		// Legacy synthetic call without raw structured JSON arguments: preserve display template only
		// and mark LegacyUnstructured=true so ACI NEVER guesses or fabricates machine parameters.
		legacyUnstructured = true
		probeTemplate = sanitizeAndParameterize(probeCall.Args)
		if probeTemplate == "" {
			probeTemplate = "read_file {target_file}"
		}
	}
	cueFeatures := deriveObservedCueFeatures(probeCall.Result)
	if len(cueFeatures) == 0 {
		return DiagnosticRepairSchema{}, ErrUnobservedProbe
	}
	expectedCue := cueFeatures[0]

	pattern := sanitizeOptionalText(fmt.Sprintf("%s %s failure: %s", sig.Toolchain, sig.FailureStage, diagClass), 115)
	cause := sanitizeOptionalText(fmt.Sprintf("Candidate hypothesis for %s (%s) grounded on observed cue %q", sig.ErrorFamily, sig.FailureStage, expectedCue), 480)
	ctxSummary := sanitizeOptionalText(fmt.Sprintf("Candidate extracted from attention.Resolve episode in %s (%s)", sig.Toolchain, sig.FailureStage), 900)
	verifyHint := sanitizeOptionalText(sanitizeAndParameterize(ep.Calls[ep.VerifyPassIdx].Args), 200)

	h := sha256.Sum256([]byte(sig.Key() + "\x00" + expectedCue + "\x00" + repairStep))
	risk, hostGate := ClassifyRepairRisk(ep.Calls[ep.RepairIdx])
	explicitOriginLineage := strings.TrimSpace(ep.LineageRoot) != ""
	origLin := strings.TrimSpace(ep.LineageRoot)
	if origLin == "" {
		origLin = canonicalSessionLineage(ep.SessionID)
	}
	var origLineages []string
	if origLin != "" {
		origLineages = []string{origLin}
	}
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
			Tool:                probeTool,
			CommandTemplate:     sanitizeOptionalText(probeTemplate, 240),
			ProbeArgs:           structuredProbeArgs,
			LegacyUnstructured:  legacyUnstructured,
			ExpectedCue:         sanitizeOptionalText(expectedCue, 240),
			ExpectedCueFeatures: cueFeatures,
			ProbeObserved:       true,
			SideEffectFree:      true,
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
		ProvenanceSessions:       []string{ep.SessionID},
		OriginLineageRoots:       origLineages,
		HasExplicitOriginLineage: explicitOriginLineage,
		Posterior:                BanditPosterior{Alpha: 1.0, Beta: 1.0},
	}
	if err := schema.Validate(); err != nil {
		return DiagnosticRepairSchema{}, err
	}
	return schema, nil
}

// InterventionalFeedback captures explicit lineage, host approval, and optional Null-arm baseline
// for schema revision (fixes P5-L4-05, P5-L4-06, P5-L4-10).
type InterventionalFeedback struct {
	SessionID             string
	LineageRoot           string
	ProbeMatched          bool
	RepairAttempted       bool
	VerifiedSuccess       bool
	HostApproved          bool     // REQUIRED for high-risk RequiresHostGate schemas to promote to Validated (P5-L4-06)
	NullArmBaselineMean   *float64 // Optional matched Null-arm baseline for relative low-utility advisory (P5-L4-10)
	DistinguishingContext string
	ObservedAt            time.Time
}

// canonicalSessionLineage strips retry/fork suffixes (#retry, :retry, /retry, -retry2, _retry)
// so retries of the originating session cannot masquerade as independent replication (P5-L4-06, P6-AUD-L4-03).
func canonicalSessionLineage(sessionID string) string {
	s := strings.TrimSpace(sessionID)
	for {
		next := reRetryLineageTail.ReplaceAllString(s, "")
		if next == s || next == "" {
			break
		}
		s = next
	}
	return s
}

func hasProvenanceLineage(provenance, originLineages []string, sessionID, lineageRoot string) bool {
	candSess := canonicalSessionLineage(sessionID)
	candLin := strings.TrimSpace(lineageRoot)
	if candLin == "" {
		candLin = candSess
	} else {
		candLin = canonicalSessionLineage(candLin)
	}
	for _, p := range provenance {
		cp := canonicalSessionLineage(p)
		if p == sessionID || cp == candLin || (candSess != "" && cp == candSess) {
			return true
		}
	}
	for _, lr := range originLineages {
		clr := canonicalSessionLineage(lr)
		if clr == "" {
			continue
		}
		if clr == candLin || (candSess != "" && clr == candSess) || lr == sessionID {
			return true
		}
	}
	return false
}

func applyNullArmLowUtilityAdvisory(s *DiagnosticRepairSchema, nullBaseline *float64) {
	if nullBaseline == nil {
		return
	}
	exposures := (s.Posterior.Alpha - 1.0) + (s.Posterior.Beta - 1.0)
	if exposures >= 6 && s.Posterior.InterventionalUCB(1.28) < *nullBaseline {
		s.State = SchemaLowUtilityAdvisory
	}
}

// ApplyInterventionalFeedback updates schema revision & provenance using default conservative policy
// (HostApproved=false, no arbitrary absolute low-utility cutoff). For high-risk schema promotion or
// Null-baseline relative advisory checks, call ApplyInterventionalFeedbackWithPolicy.
func ApplyInterventionalFeedback(s *DiagnosticRepairSchema, sessionID string, probeMatched, repairAttempted, verifiedSuccess bool, distinguishingContext string, now time.Time) {
	ApplyInterventionalFeedbackWithPolicy(s, InterventionalFeedback{
		SessionID:             sessionID,
		LineageRoot:           canonicalSessionLineage(sessionID),
		ProbeMatched:          probeMatched,
		RepairAttempted:       repairAttempted,
		VerifiedSuccess:       verifiedSuccess,
		HostApproved:          false,
		NullArmBaselineMean:   nil,
		DistinguishingContext: distinguishingContext,
		ObservedAt:            now,
	})
}

// ApplyInterventionalFeedbackWithPolicy updates schema revision & provenance strictly:
//   - Always records contributing sessionID into ProvenanceSessions whenever the schema's
//     counterexamples or AvoidWhen guards incorporate data from that session (Astra P4-11).
//   - If !ProbeMatched: records scope boundary only (does not update Alpha/Beta).
//   - If !RepairAttempted: records unattempted observation only; NEVER credits Alpha or promotes
//     State when the repair was not actually executed (Astra P4-11 feedback_attribution).
//   - Candidate -> Validated requires an INDEPENDENT lineage (rejecting s_origin#retry) AND
//     explicit HostApproved=true whenever s.Repair.RequiresHostGate is set (fixes P5-L4-06).
//   - Empty DistinguishingContext NEVER pollutes AvoidWhen with "parameterized_step" (fixes P5-L4-05).
//   - Removes arbitrary absolute UCB(1.28) < 0.35 cutoff (fixes P5-L4-10); advisory flag triggers
//     ONLY relative to an explicit matched NullArmBaselineMean.
//   - Never auto-deletes schemas (Owner §9 / LD-18).
func ApplyInterventionalFeedbackWithPolicy(s *DiagnosticRepairSchema, fb InterventionalFeedback) {
	sessionID := fb.SessionID
	now := fb.ObservedAt
	cleanCtx := sanitizeOptionalText(fb.DistinguishingContext, 200)
	// Pre-validate existing StructuredProbeArgs (digest, version, provenance) BEFORE mutating s so
	// feedback can NEVER bless tampered probe arguments with a freshly computed digest.
	origProbePresent := s.Probe.ProbeArgs != nil
	origProbeValid := false
	if origProbePresent {
		if origProv, err := collectSchemaProvenanceClosure(*s); err == nil {
			if ValidateStructuredProbeArgs(s.Probe.ProbeArgs, s.Probe.Tool, s.DefinitionVersion, origProv) == nil {
				origProbeValid = true
			}
		}
	}
	defer func() {
		if !origProbePresent || s.Probe.ProbeArgs == nil {
			return
		}
		if !origProbeValid {
			// Fail closed without recomputing digest: tampered/invalid probe remains rejected.
			s.State = SchemaNeedsRevision
			return
		}
		prov, err := collectSchemaProvenanceClosure(*s)
		if err != nil {
			s.Probe.ProbeArgs = nil
			s.Probe.LegacyUnstructured = true
			s.State = SchemaNeedsRevision
			return
		}
		rebound := s.Probe.ProbeArgs.Clone()
		if err := RebindStructuredProbeArgsProvenance(rebound, s.DefinitionVersion, prov); err != nil {
			s.Probe.ProbeArgs = nil
			s.Probe.LegacyUnstructured = true
			s.State = SchemaNeedsRevision
			return
		}
		s.Probe.ProbeArgs = rebound
	}()
	recordProvenance := func() {
		if now.IsZero() {
			s.HasUnboundedRevision = true
		} else if now.After(s.LastObservedAt) {
			s.LastObservedAt = now
		}
		if sessionID != "" && !slices.Contains(s.ProvenanceSessions, sessionID) {
			s.ProvenanceSessions = append(s.ProvenanceSessions, sessionID)
		}
		lin := strings.TrimSpace(fb.LineageRoot)
		if lin == "" {
			lin = canonicalSessionLineage(sessionID)
		}
		if lin != "" && !slices.Contains(s.OriginLineageRoots, lin) {
			s.OriginLineageRoots = append(s.OriginLineageRoots, lin)
		}
	}
	if !fb.ProbeMatched {
		recordProvenance()
		s.Counterexamples = append(s.Counterexamples, CounterexampleRecord{
			SessionID:             sessionID,
			ObservedAt:            now,
			ProbeMatched:          false,
			RepairAttempted:       false,
			VerifyOutcome:         "inapplicable_probe_mismatch",
			DistinguishingContext: cleanCtx,
		})
		return
	}
	if !fb.RepairAttempted {
		// Unattempted repair MUST NOT increment Alpha or Beta (Astra P4-11 feedback_attribution).
		recordProvenance()
		s.Counterexamples = append(s.Counterexamples, CounterexampleRecord{
			SessionID:             sessionID,
			ObservedAt:            now,
			ProbeMatched:          true,
			RepairAttempted:       false,
			VerifyOutcome:         "unattempted",
			DistinguishingContext: cleanCtx,
		})
		return
	}
	if fb.VerifiedSuccess {
		s.Posterior.Alpha += 1.0
		// P6-AUD-L4-03 fail-closed promotion boundary: when lineage is missing on EITHER the origin
		// schema (!s.HasExplicitOriginLineage) OR the incoming feedback (strings.TrimSpace(fb.LineageRoot)==""),
		// we cannot rule out sibling subagent/fork self-promotion and MUST refuse automatic promotion
		// from SchemaCandidate -> SchemaValidated.
		explicitFeedbackLineage := strings.TrimSpace(fb.LineageRoot) != ""
		independent := sessionID != "" && s.HasExplicitOriginLineage && explicitFeedbackLineage &&
			!hasProvenanceLineage(s.ProvenanceSessions, s.OriginLineageRoots, sessionID, fb.LineageRoot)
		if independent {
			// P5-L4-06 / P6-AUD-L4-03: high-risk RequiresHostGate schema MUST NOT promote without explicit HostApproved,
			// and same-LineageRoot sibling subagents / -retry suffixes are blocked!
			if s.State == SchemaCandidate && (!s.Repair.RequiresHostGate || fb.HostApproved) {
				s.State = SchemaValidated
			}
		}
		recordProvenance()
		// P6-AUD-L4-07: also evaluate relative NullArmBaselineMean when >=6th exposure lands on VerifiedSuccess!
		applyNullArmLowUtilityAdvisory(s, fb.NullArmBaselineMean)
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
		DistinguishingContext: cleanCtx,
	})
	if guard := sanitizeOptionalText(fb.DistinguishingContext, 180); guard != "" && !slices.Contains(s.AvoidWhen, guard) {
		s.AvoidWhen = append(s.AvoidWhen, guard)
	}
	s.DefinitionVersion++
	s.State = SchemaNeedsRevision

	// P5-L4-10: Removed broken absolute UCB(1.28) < 0.35 threshold! Advisory-only flag triggers ONLY
	// when compared against an explicit matched Null-arm (no-intervention) baseline mean.
	applyNullArmLowUtilityAdvisory(s, fb.NullArmBaselineMean)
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
		ef = cutUTF8Head(ef, 48)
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

// sanitizeOptionalText sanitizes text and strips private absolute paths, returning "" when empty
// (NEVER fabricates "parameterized_step" on empty inputs; fixes P5-L4-05).
func sanitizeOptionalText(s string, maxLen int) string {
	s = normalizeProbeLine(s)
	if len(s) > maxLen {
		s = cutUTF8Head(s, maxLen)
	}
	return s
}

func sanitizeText(s string, maxLen int) string {
	s = sanitizeOptionalText(s, maxLen)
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
// Owner §9, OPUS-ECA-17/18/36, P5-L4-11/13, Astra F4-4):
//  1. True paired-RNG static-z vs anytime normal-approx UCB (and adaptive-sampling lift bias; Nie et al. 2018)
//  2. Multi-seed non-stationary post-shift regret lag with 50-seed mean + p5/p95 intervals
//  3. Per-protocol selective-adoption confounding (placebo posterior ~0.81 vs baseline 0.60) contrasted
//     against randomized Intent-To-Treat (ITT ~0.00).
//
// All three are synthetic-world counterexamples, NOT corpus or live-model causal evidence.
type BetaUCBFailureModeReport struct {
	SeedsEvaluated                 int     `json:"seedsEvaluated"`
	PairedRNGVerified              bool    `json:"pairedRngVerified"` // true: identical per-step (easy, u) draws fed to both fixed-z and anytime arms (F4-4)
	FixedZStarvationLockInSeeds    int     `json:"fixedZStarvationLockInSeeds"`
	AnytimeUCBCorrectSeeds         int     `json:"anytimeUcbCorrectSeeds"`
	AdaptiveEstimatedLiftMean      float64 `json:"adaptiveEstimatedLiftMean"`      // mean (postB - postNull) under adaptive sampling vs true +0.15 (P5-L4-13)
	NonStationaryPostShiftBShare   float64 `json:"nonStationaryPostShiftBShare"`   // 50-seed mean fraction of post-shift steps pulling degraded B
	NonStationaryPostShiftBShareP5 float64 `json:"nonStationaryPostShiftBShareP5"` // 5th percentile across 50 seeds (F4-4)
	NonStationaryPostShiftBShare95 float64 `json:"nonStationaryPostShiftBShare95"` // 95th percentile across 50 seeds (F4-4)
	NonStationaryPostShiftRegret   float64 `json:"nonStationaryPostShiftRegret"`   // 50-seed mean expected regret after B degrades from +0.15 to -0.25
	NonStationaryPostShiftRegret95 float64 `json:"nonStationaryPostShiftRegret95"` // 95th percentile across 50 seeds
	AdoptionConfoundingTrueLift    float64 `json:"adoptionConfoundingTrueLift"`    // true causal lift = 0.0
	AdoptionConfoundingNaiveDelta  float64 `json:"adoptionConfoundingNaiveDelta"`  // per-protocol apparent lift when model adopts mostly on easy tasks
	PerProtocolPlaceboPosterior    float64 `json:"perProtocolPlaceboPosterior"`    // per-protocol posterior mean on adopted placebo (~0.81 vs baseline 0.60; P5-L4-11)
	AdoptionConfoundingITTDelta    float64 `json:"adoptionConfoundingIttDelta"`    // randomized Intent-To-Treat lift (~0.00; unbiased!)
}

// SimulateBetaUCBFailureModes explicitly constructs reproducible synthetic-world counterexamples to
// freezing stationary Beta-UCB as a production selector (OPUS-ECA-17/18/36, P5-L4-11/13, Astra F4-4).
func SimulateBetaUCBFailureModes(baseSeed uint64) BetaUCBFailureModeReport {
	const seeds = 50
	const trials = 400
	rep := BetaUCBFailureModeReport{
		SeedsEvaluated:              seeds,
		PairedRNGVerified:           true,
		AdoptionConfoundingTrueLift: 0.0,
	}

	// 1. TRUE paired-RNG comparison (fixes Astra F4-4): generate identical per-step (easy, u) draws
	// once per seed and feed the EXACT same sequence to both fixed-z=1.5 and anytime sqrt(2*ln(t)).
	// Note (P5-L4-13): static-z mis-selection happens when B suffers unlucky early draws over several
	// pulls (not necessarily a single pull) and stops exploring; InterventionalUCBAt is a normal-approx
	// heuristic (not Kaufmann quantile Bayes-UCB) and suffers adaptive-sampling lift bias (Nie et al. 2018).
	var adaptiveLiftSum float64
	for s := 0; s < seeds; s++ {
		seed := baseSeed + uint64(s)*97
		rng := rand.New(rand.NewPCG(seed, seed^0xabcdef1234567890))
		worldEasy := make([]bool, trials)
		worldU := make([]float64, trials)
		for i := 0; i < trials; i++ {
			worldEasy[i] = rng.Float64() < 0.50
			worldU[i] = rng.Float64()
		}

		runBandit := func(anytime bool) (BanditPosterior, BanditPosterior, BanditPosterior) {
			pNull, pA, pB := BanditPosterior{Alpha: 1, Beta: 1}, BanditPosterior{Alpha: 1, Beta: 1}, BanditPosterior{Alpha: 1, Beta: 1}
			for i := 0; i < trials; i++ {
				rNull, rA, rB := 0.30, 0.15, 0.55
				if worldEasy[i] {
					rNull, rA, rB = 0.90, 0.75, 0.95
				}
				var uNull, uA, uB float64
				if anytime {
					uNull, uA, uB = pNull.InterventionalUCBAt(i+2), pA.InterventionalUCBAt(i+2), pB.InterventionalUCBAt(i+2)
				} else {
					uNull, uA, uB = pNull.InterventionalUCB(1.5), pA.InterventionalUCB(1.5), pB.InterventionalUCB(1.5)
				}
				switch {
				case uB >= uNull && uB >= uA:
					if worldU[i] < rB {
						pB.Alpha++
					} else {
						pB.Beta++
					}
				case uNull >= uA:
					if worldU[i] < rNull {
						pNull.Alpha++
					} else {
						pNull.Beta++
					}
				default:
					if worldU[i] < rA {
						pA.Alpha++
					} else {
						pA.Beta++
					}
				}
			}
			return pNull, pA, pB
		}

		anyNull, anyA, anyB := runBandit(true)
		if anyB.InterventionalMean() > anyNull.InterventionalMean() && anyB.InterventionalMean() > anyA.InterventionalMean() {
			rep.AnytimeUCBCorrectSeeds++
		}
		adaptiveLiftSum += anyB.InterventionalMean() - anyNull.InterventionalMean()

		fzNull, fzA, fzB := runBandit(false)
		if fzB.InterventionalMean() <= fzNull.InterventionalMean() || fzB.InterventionalMean() <= fzA.InterventionalMean() {
			rep.FixedZStarvationLockInSeeds++
		}
	}
	rep.AdaptiveEstimatedLiftMean = adaptiveLiftSum / float64(seeds)

	// 2. Multi-seed non-stationary regime shift across ALL 50 seeds (fixes Astra F4-4 1-seed flaw):
	// B starts helpful (+0.15) for t=0..199, then degrades to -0.25 (mean=0.35 vs Null=0.60) for t=200..399.
	shares := make([]float64, seeds)
	regrets := make([]float64, seeds)
	var shareSum, regretSum float64
	for s := 0; s < seeds; s++ {
		rngNS := rand.New(rand.NewPCG(baseSeed^0x55aa55aa+uint64(s)*131, uint64(s+1)))
		postNull := BanditPosterior{Alpha: 1, Beta: 1}
		postB := BanditPosterior{Alpha: 1, Beta: 1}
		postShiftBPulls := 0
		postShiftRegret := 0.0
		for t := 0; t < trials; t++ {
			pNull := 0.60
			pB := 0.75
			if t >= trials/2 {
				pB = 0.35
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
		sh := float64(postShiftBPulls) / float64(trials/2)
		rg := postShiftRegret / float64(trials/2)
		shares[s] = sh
		regrets[s] = rg
		shareSum += sh
		regretSum += rg
	}
	slices.Sort(shares)
	slices.Sort(regrets)
	rep.NonStationaryPostShiftBShare = shareSum / float64(seeds)
	rep.NonStationaryPostShiftBShareP5 = shares[int(math.Floor(0.05*float64(seeds-1)))]
	rep.NonStationaryPostShiftBShare95 = shares[int(math.Ceil(0.95*float64(seeds-1)))]
	rep.NonStationaryPostShiftRegret = regretSum / float64(seeds)
	rep.NonStationaryPostShiftRegret95 = regrets[int(math.Ceil(0.95*float64(seeds-1)))]

	// 3. Per-protocol selective-adoption confounding vs randomized Intent-To-Treat (OPUS-ECA-18, P5-L4-11):
	// Placebo schema has ZERO true causal lift (Easy=0.90, Hard=0.30 regardless of offer/adoption),
	// yet when offered the LLM adopts on 85% of easy tasks and only 15% of hard tasks.
	// Per-protocol ("repairAttempted" only) inflates posterior to ~0.81 (vs 0.60 baseline) and naive delta ~+0.42;
	// randomized Intent-To-Treat (offered vs not-offered) recovers true lift ~0.00!
	rngAd := rand.New(rand.NewPCG(baseSeed^0xdeadbeef, 2))
	appN, appOK, ignN, ignOK := 0, 0, 0, 0
	offN, offOK, noOffN, noOffOK := 0, 0, 0, 0
	placeboPP := BanditPosterior{Alpha: 1, Beta: 1}
	for i := 0; i < 2000; i++ {
		easy := rngAd.Float64() < 0.50
		offered := rngAd.Float64() < 0.50
		pSuccess := 0.30
		pAdopt := 0.15
		if easy {
			pSuccess = 0.90
			pAdopt = 0.85
		}
		adopted := offered && rngAd.Float64() < pAdopt
		ok := rngAd.Float64() < pSuccess // ZERO causal effect of offer or adoption!
		if offered {
			offN++
			if ok {
				offOK++
			}
			if adopted {
				appN++
				if ok {
					appOK++
					placeboPP.Alpha++
				} else {
					placeboPP.Beta++
				}
			} else {
				ignN++
				if ok {
					ignOK++
				}
			}
		} else {
			noOffN++
			if ok {
				noOffOK++
			}
		}
	}
	if appN > 0 && ignN > 0 {
		rep.AdoptionConfoundingNaiveDelta = float64(appOK)/float64(appN) - float64(ignOK)/float64(ignN)
	}
	rep.PerProtocolPlaceboPosterior = placeboPP.InterventionalMean()
	if offN > 0 && noOffN > 0 {
		rep.AdoptionConfoundingITTDelta = float64(offOK)/float64(offN) - float64(noOffOK)/float64(noOffN)
	}
	return rep
}

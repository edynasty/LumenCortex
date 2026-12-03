package eca

import (
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/monitor"
	"github.com/edynasty/LumenCortex/internal/knowledge"
)

func phase6PreVer() ([]knowledge.Assertion, knowledge.Assertion) {
	pre := []knowledge.Assertion{{Kind: "file_exists", Target: "pyproject.toml", Value: "present"}}
	ver := knowledge.Assertion{Kind: "symbol_signature", Target: "tests/test_solver.py", Key: "suite", Value: "passed"}
	return pre, ver
}

func TestPhase6L4_P5L401_F41_StructuredCueAndTokenBoundary(t *testing.T) {
	pre, ver := phase6PreVer()

	// P5-L4-01: Two real pyproject.toml files both begin with "[project]".
	// Cause A is missing scipy in dependencies; Cause B has scipy already installed (wrong venv).
	tomlMissingScipy := "[project]\nname = \"solver\"\ndependencies = [\"numpy\"]\n"
	tomlHasScipy := "[project]\nname = \"solver\"\ndependencies = [\"numpy\", \"scipy\"]\n"

	callsA := []monitor.Call{
		{Batch: 1, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "ModuleNotFoundError: No module named 'scipy'", Outcome: monitor.Failed},
		{Batch: 2, Tool: "read_file", Args: "path: pyproject.toml", Result: tomlMissingScipy, Outcome: monitor.OK},
		{Batch: 3, Tool: "edit_file", Args: "path: pyproject.toml", Result: "ok", Outcome: monitor.OK, Mutating: true},
		{Batch: 4, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "3 passed", Outcome: monitor.OK},
	}
	epA, ok := ExtractContrastiveEpisode("s_toml_a", callsA, pre, ver)
	if !ok {
		t.Fatalf("expected valid episode A")
	}
	scA, err := SynthesizeSchema(epA)
	if err != nil {
		t.Fatalf("SynthesizeSchema A: %v", err)
	}
	if strings.TrimSpace(scA.Probe.ExpectedCue) == "[project]" {
		t.Fatalf("P5-L4-01: ExpectedCue must skip generic section header [project], got %q", scA.Probe.ExpectedCue)
	}
	if matched, reason := EvaluateDisambiguatingProbe(scA, tomlMissingScipy, "online venv"); !matched {
		t.Fatalf("P5-L4-01: Cause A must match its own pyproject.toml, got reason=%s cue=%q", reason, scA.Probe.ExpectedCue)
	}
	if matched, reason := EvaluateDisambiguatingProbe(scA, tomlHasScipy, "wrong venv"); matched {
		t.Fatalf("P5-L4-01: Cause A MUST NOT cross-match Cause B pyproject.toml sharing [project] header! cue=%q reason=%s", scA.Probe.ExpectedCue, reason)
	}

	// F4-1: Token-boundary match prevents case_1 matching case_10..case_19.
	callsC1 := []monitor.Call{
		{Batch: 1, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "ModuleNotFoundError: No module named 'scipy'", Outcome: monitor.Failed},
		{Batch: 2, Tool: "read_file", Args: "path: pyproject.toml", Result: "dependencies = ['numpy'] # missing scipy case_1", Outcome: monitor.OK},
		{Batch: 3, Tool: "edit_file", Args: "path: pyproject.toml", Result: "ok", Outcome: monitor.OK, Mutating: true},
		{Batch: 4, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "3 passed", Outcome: monitor.OK},
	}
	epC1, ok := ExtractContrastiveEpisode("s_c1", callsC1, pre, ver)
	if !ok {
		t.Fatalf("expected valid episode C1")
	}
	scC1, err := SynthesizeSchema(epC1)
	if err != nil {
		t.Fatalf("SynthesizeSchema C1: %v", err)
	}
	if matched, reason := EvaluateDisambiguatingProbe(scC1, "dependencies = ['numpy'] # missing scipy case_10", "online"); matched {
		t.Fatalf("F4-1: case_1 cue MUST NOT prefix-collide with case_10! cue=%q reason=%s", scC1.Probe.ExpectedCue, reason)
	}
	if matched, reason := EvaluateDisambiguatingProbe(scC1, "dependencies = ['numpy'] # missing scipy case_1", "online"); !matched {
		t.Fatalf("F4-1: case_1 cue must still match exact case_1, reason=%s", reason)
	}
}

func TestPhase6L4_P5L403_RejectsSyntheticUnobservedProbe(t *testing.T) {
	pre, ver := phase6PreVer()
	// No read-only probe between Fail and Repair (ProbeIdx == -1).
	noProbeCalls := []monitor.Call{
		{Batch: 1, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "ModuleNotFoundError: No module named 'scipy'", Outcome: monitor.Failed},
		{Batch: 2, Tool: "edit_file", Args: "path: pyproject.toml", Result: "ok", Outcome: monitor.OK, Mutating: true},
		{Batch: 3, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "3 passed", Outcome: monitor.OK},
	}
	ep, ok := ExtractContrastiveEpisode("s_noprobe", noProbeCalls, pre, ver)
	if !ok {
		t.Fatalf("expected episode extraction even without probe so SynthesizeSchema enforces ProbeObserved")
	}
	if sc, err := SynthesizeSchema(ep); err == nil {
		t.Fatalf("P5-L4-03: SynthesizeSchema MUST reject episodes without an observed probe (got synthetic cue %q)", sc.Probe.ExpectedCue)
	}
}

func TestPhase6L4_P5L404_SymmetricAbsolutePathSanitization(t *testing.T) {
	pre, ver := phase6PreVer()
	calls := []monitor.Call{
		{Batch: 1, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "ModuleNotFoundError: No module named 'scipy'", Outcome: monitor.Failed},
		{Batch: 2, Tool: "read_file", Args: "path: env.txt", Result: "VIRTUAL_ENV=/opt/venv/py312", Outcome: monitor.OK},
		{Batch: 3, Tool: "edit_file", Args: "path: pyproject.toml", Result: "ok", Outcome: monitor.OK, Mutating: true},
		{Batch: 4, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "3 passed", Outcome: monitor.OK},
	}
	ep, ok := ExtractContrastiveEpisode("s_abs", calls, pre, ver)
	if !ok {
		t.Fatalf("expected valid episode")
	}
	sc, err := SynthesizeSchema(ep)
	if err != nil {
		t.Fatalf("SynthesizeSchema: %v", err)
	}
	if matched, reason := EvaluateDisambiguatingProbe(sc, "VIRTUAL_ENV=/opt/venv/py312", "venv check"); !matched {
		t.Fatalf("P5-L4-04: cue derived from VIRTUAL_ENV=/opt/venv/py312 MUST self-match raw probe output! cue=%q reason=%s", sc.Probe.ExpectedCue, reason)
	}
}

func TestPhase6L4_P5L405_F42_StateGateAndAvoidWhenNormalization(t *testing.T) {
	pre, ver := phase6PreVer()
	calls := []monitor.Call{
		{Batch: 1, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "ModuleNotFoundError: No module named 'scipy'", Outcome: monitor.Failed},
		{Batch: 2, Tool: "read_file", Args: "path: pyproject.toml", Result: "dependencies = ['numpy'] # missing scipy", Outcome: monitor.OK},
		{Batch: 3, Tool: "edit_file", Args: "path: pyproject.toml", Result: "ok", Outcome: monitor.OK, Mutating: true},
		{Batch: 4, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "3 passed", Outcome: monitor.OK},
	}
	ep, _ := ExtractContrastiveEpisode("s_state", calls, pre, ver)
	sc, err := SynthesizeSchema(ep)
	if err != nil {
		t.Fatalf("SynthesizeSchema: %v", err)
	}

	// Empty distinguishingContext on failure MUST NOT append literal "parameterized_step" to AvoidWhen.
	cpEmpty := sc
	ApplyInterventionalFeedback(&cpEmpty, "s_fail_empty", true, true, false, "", time.Now().UTC())
	for _, g := range cpEmpty.AvoidWhen {
		if g == "parameterized_step" {
			t.Fatalf("P5-L4-05: empty distinguishingContext polluted AvoidWhen with %q", g)
		}
	}
	// Schema in NeedsRevision / Rejected / LowUtilityAdvisory MUST NOT match even on clean context!
	if matched, reason := EvaluateDisambiguatingProbe(cpEmpty, "dependencies = ['numpy'] # missing scipy", "clean online venv"); matched {
		t.Fatalf("P5-L4-05: SchemaNeedsRevision MUST be rejected on clean context, got matched=true reason=%s", reason)
	}
	cpRej := sc
	cpRej.State = SchemaRejected
	if matched, _ := EvaluateDisambiguatingProbe(cpRej, "dependencies = ['numpy'] # missing scipy", "clean online venv"); matched {
		t.Fatalf("P5-L4-05: SchemaRejected MUST be rejected by EvaluateDisambiguatingProbe")
	}
	cpLow := sc
	cpLow.State = SchemaLowUtilityAdvisory
	if matched, _ := EvaluateDisambiguatingProbe(cpLow, "dependencies = ['numpy'] # missing scipy", "clean online venv"); matched {
		t.Fatalf("P5-L4-05: SchemaLowUtilityAdvisory MUST be rejected by EvaluateDisambiguatingProbe")
	}

	// F4-2: AvoidWhen normalization blocks space/hyphen variants WITHOUT over-blocking _v2/.v2!
	scGuard := sc
	scGuard.State = SchemaValidated
	scGuard.AvoidWhen = []string{"offline_airgap_mirror"}
	if matched, reason := EvaluateDisambiguatingProbe(scGuard, "dependencies = ['numpy'] # missing scipy", "running in offline airgap mirror"); matched || !strings.HasPrefix(reason, "blocked_by_avoid_when:") {
		t.Fatalf("F4-2: AvoidWhen 'offline_airgap_mirror' must block 'offline airgap mirror', got matched=%v reason=%s", matched, reason)
	}
	if matched, reason := EvaluateDisambiguatingProbe(scGuard, "dependencies = ['numpy'] # missing scipy", "running in offline-airgap-mirror"); matched || !strings.HasPrefix(reason, "blocked_by_avoid_when:") {
		t.Fatalf("F4-2: AvoidWhen 'offline_airgap_mirror' must block 'offline-airgap-mirror', got matched=%v reason=%s", matched, reason)
	}
	if matched, reason := EvaluateDisambiguatingProbe(scGuard, "dependencies = ['numpy'] # missing scipy", "running in offline_airgap_mirror_v2"); !matched {
		t.Fatalf("F4-2: AvoidWhen 'offline_airgap_mirror' MUST NOT over-block 'offline_airgap_mirror_v2', got matched=%v reason=%s", matched, reason)
	}
	if matched, reason := EvaluateDisambiguatingProbe(scGuard, "dependencies = ['numpy'] # missing scipy", "running in offline_airgap_mirror.v2"); !matched {
		t.Fatalf("F4-2: AvoidWhen 'offline_airgap_mirror' MUST NOT over-block 'offline_airgap_mirror.v2', got matched=%v reason=%s", matched, reason)
	}
}

func TestPhase6L4_P5L406_HighRiskHostGateAndLineageDedupe(t *testing.T) {
	pre, ver := phase6PreVer()
	// High-risk repair schema (git reset --hard).
	calls := []monitor.Call{
		{Batch: 1, Tool: "bash", Args: "pytest -q -k test_solver_core src/solver.py", Result: "AssertionError: dirty repo", Outcome: monitor.Failed},
		{Batch: 2, Tool: "read_file", Args: "path: pyproject.toml", Result: "dirty_marker = true", Outcome: monitor.OK},
		{Batch: 3, Tool: "bash", Args: "git reset --hard HEAD~1 && touch src/solver.py", Result: "HEAD is now at abc", Outcome: monitor.OK, Mutating: true},
		{Batch: 4, Tool: "bash", Args: "pytest -q -k test_solver_core src/solver.py", Result: "3 passed", Outcome: monitor.OK},
	}
	ep, ok := ExtractContrastiveEpisode("s_origin", calls, pre, ver)
	if !ok {
		t.Fatalf("expected valid episode")
	}
	sc, err := SynthesizeSchema(ep)
	if err != nil {
		t.Fatalf("SynthesizeSchema: %v", err)
	}
	if !sc.Repair.RequiresHostGate {
		t.Fatalf("expected git reset --hard to require host gate")
	}
	// Plain ApplyInterventionalFeedback (no host approval) MUST NOT promote high-risk schema!
	ApplyInterventionalFeedback(&sc, "s_other_session", true, true, true, "", time.Now().UTC())
	if sc.State == SchemaValidated {
		t.Fatalf("P5-L4-06: high-risk RequiresHostGate schema MUST NOT auto-promote to Validated without explicit host approval")
	}

	// Same-lineage retry (s_origin#retry) MUST NOT self-validate even a low-risk schema!
	callsLow := []monitor.Call{
		{Batch: 1, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "ModuleNotFoundError: No module named 'scipy'", Outcome: monitor.Failed},
		{Batch: 2, Tool: "read_file", Args: "path: pyproject.toml", Result: "dependencies = ['numpy']", Outcome: monitor.OK},
		{Batch: 3, Tool: "edit_file", Args: "path: pyproject.toml", Result: "ok", Outcome: monitor.OK, Mutating: true},
		{Batch: 4, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "3 passed", Outcome: monitor.OK},
	}
	epLow, _ := ExtractContrastiveEpisode("s_origin", callsLow, pre, ver)
	scLow, err := SynthesizeSchema(epLow)
	if err != nil {
		t.Fatalf("SynthesizeSchema low: %v", err)
	}
	ApplyInterventionalFeedback(&scLow, "s_origin#retry", true, true, true, "", time.Now().UTC())
	if scLow.State == SchemaValidated {
		t.Fatalf("P5-L4-06: same-lineage retry s_origin#retry MUST NOT self-validate schema originated by s_origin")
	}
}

func TestPhase6L4_P5L408_F43_DestructiveRepairCoverage(t *testing.T) {
	cmds := []string{
		// Opus P5-L4-08 12 missed forms:
		"find . -name solver.py -delete",
		"truncate -s 0 data/solver.db && touch src/solver.py",
		"git clean --force -d src/solver.py",
		"git switch --discard-changes main && touch src/solver.py",
		"dd of=src/solver.py if=/dev/null",
		": > data/solver.db && touch src/solver.py",
		"rm src/solver.py && git show HEAD:src/solver.py > src/solver.py",
		"python3 -c \"import shutil; shutil.rmtree('build')\" && touch src/solver.py",
		"git push origin +main && touch src/solver.py",
		"rsync -a --delete vendor/ src/ && touch src/solver.py",
		"shred -u data/solver.db && touch src/solver.py",
		"/bin/rm -rf build && touch src/solver.py",
		// Astra F4-3 missed forms:
		"mv src/solver.py /tmp/solver.bak",
		"sed -i 's/foo/bar/g' src/solver.py",
	}
	for _, cmd := range cmds {
		lvl, gate := repairRisk(monitor.Call{Tool: "bash", Args: cmd})
		if lvl != "high" || !gate {
			t.Errorf("P5-L4-08/F4-3: destructive command %q expected (high, true), got (%s, %v)", cmd, lvl, gate)
		}
	}
}

func TestPhase6L4_P5L410_RemovesAbsoluteLowUtilityCutoff(t *testing.T) {
	pre, ver := phase6PreVer()
	calls := []monitor.Call{
		{Batch: 1, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "ModuleNotFoundError: No module named 'scipy'", Outcome: monitor.Failed},
		{Batch: 2, Tool: "read_file", Args: "path: pyproject.toml", Result: "dependencies = ['numpy']", Outcome: monitor.OK},
		{Batch: 3, Tool: "edit_file", Args: "path: pyproject.toml", Result: "ok", Outcome: monitor.OK, Mutating: true},
		{Batch: 4, Tool: "bash", Args: "pytest tests/test_solver.py", Result: "3 passed", Outcome: monitor.OK},
	}
	ep, _ := ExtractContrastiveEpisode("s_hard0", calls, pre, ver)
	sc, err := SynthesizeSchema(ep)
	if err != nil {
		t.Fatalf("SynthesizeSchema: %v", err)
	}
	now := time.Now().UTC()
	// Hard-task helpful schema: 3 successes, 15 failures -> posterior mean 0.20 (vs Null baseline 0.05 = +0.15 lift!).
	// Under old absolute UCB(1.28) < 0.35 rule (UCB=0.312), this helpful schema was falsely marked SchemaLowUtilityAdvisory!
	for i := 0; i < 3; i++ {
		ApplyInterventionalFeedback(&sc, "s_ok_"+string(rune('a'+i)), true, true, true, "", now)
	}
	for i := 0; i < 15; i++ {
		ApplyInterventionalFeedback(&sc, "s_fail_"+string(rune('a'+i)), true, true, false, "", now)
	}
	if sc.State == SchemaLowUtilityAdvisory {
		t.Fatalf("P5-L4-10: absolute UCB(1.28)<0.35 rule MUST NOT mark hard-task schema low_utility_advisory without a Null baseline comparison! post=%+v", sc.Posterior)
	}
}

func TestPhase6L4_P5L415_RejectsReadOnlyBashAsRepair(t *testing.T) {
	pre, ver := phase6PreVer()
	readOnlyRepairs := []string{
		"ps aux | grep solver.py",
		"dpkg -l | grep pytest",
		"ls -la src/solver.py",
		"git status src/solver.py",
	}
	for _, cmd := range readOnlyRepairs {
		calls := []monitor.Call{
			{Batch: 1, Tool: "bash", Args: "pytest -q -k test_solver_core src/solver.py", Result: "AssertionError: flaky", Outcome: monitor.Failed},
			{Batch: 2, Tool: "bash", Args: cmd, Result: "output src/solver.py", Outcome: monitor.OK, Mutating: true},
			{Batch: 3, Tool: "bash", Args: "pytest -q -k test_solver_core src/solver.py", Result: "1 passed", Outcome: monitor.OK},
		}
		if ep, ok := ExtractContrastiveEpisode("s_ro", calls, pre, ver); ok {
			t.Errorf("P5-L4-15: read-only command %q MUST NOT be accepted as repair step in ExtractContrastiveEpisode (got ep=%+v)", cmd, ep)
		}
	}
}

func TestPhase6L4_P5L403_P5L406_P5L407_P5L409_P5L410_ExtendedPolicies(t *testing.T) {
	pre, ver := phase6PreVer()
	now := time.Now().UTC()

	// 1. P5-L4-03: Validate() rejects ProbeObserved=false even when ExpectedCue is populated.
	calls := []monitor.Call{
		{Batch: 1, Tool: "bash", Args: "pytest -q -k test_solver_core src/solver.py", Result: "AssertionError: dirty repo", Outcome: monitor.Failed},
		{Batch: 2, Tool: "read_file", Args: "path: pyproject.toml", Result: "dirty_marker = true", Outcome: monitor.OK},
		{Batch: 3, Tool: "bash", Args: "git reset --hard HEAD~1 && touch src/solver.py", Result: "ok", Outcome: monitor.OK, Mutating: true},
		{Batch: 4, Tool: "bash", Args: "pytest -q -k test_solver_core src/solver.py", Result: "1 passed", Outcome: monitor.OK},
	}
	ep, ok := ExtractContrastiveEpisode("s_ext", calls, pre, ver)
	if !ok {
		t.Fatalf("expected valid episode")
	}
	ep.LineageRoot = "root_s_ext"
	sc, err := SynthesizeSchema(ep)
	if err != nil {
		t.Fatalf("SynthesizeSchema: %v", err)
	}
	scSynthetic := sc
	scSynthetic.Probe.ProbeObserved = false
	if err := scSynthetic.Validate(); !errors.Is(err, ErrUnobservedProbe) {
		t.Fatalf("P5-L4-03: Validate must reject ProbeObserved=false with ErrUnobservedProbe, got %v", err)
	}

	// 2. P5-L4-06: High-risk schema stays Candidate without HostApproved, promotes ONLY with HostApproved=true + independent lineage.
	ApplyInterventionalFeedbackWithPolicy(&sc, InterventionalFeedback{
		SessionID:       "s_ext_indep_no_gate",
		LineageRoot:     "root_ext_indep_no_gate",
		ProbeMatched:    true,
		RepairAttempted: true,
		VerifiedSuccess: true,
		HostApproved:    false,
		ObservedAt:      now,
	})
	if sc.State != SchemaCandidate {
		t.Fatalf("P5-L4-06: high-risk schema promoted without HostApproved=true: %s", sc.State)
	}
	ApplyInterventionalFeedbackWithPolicy(&sc, InterventionalFeedback{
		SessionID:       "s_ext_indep_approved",
		LineageRoot:     "root_ext_indep_approved",
		ProbeMatched:    true,
		RepairAttempted: true,
		VerifiedSuccess: true,
		HostApproved:    true,
		ObservedAt:      now,
	})
	if sc.State != SchemaValidated {
		t.Fatalf("P5-L4-06: high-risk schema should promote with independent lineage + HostApproved=true, got %s", sc.State)
	}

	// 3. F4-3: ClassifyRepairRisk exported API works independently of episode extraction.
	if lvl, gate := ClassifyRepairRisk(monitor.Call{Tool: "bash", Args: "mv src/a.py /tmp/a.py"}); lvl != "high" || !gate {
		t.Fatalf("F4-3: ClassifyRepairRisk(mv) expected (high, true), got (%s, %v)", lvl, gate)
	}
	if lvl, gate := ClassifyRepairRisk(monitor.Call{Tool: "edit_file", Args: "path: src/a.py"}); lvl != "low" || gate {
		t.Fatalf("ClassifyRepairRisk(edit_file) expected (low, false), got (%s, %v)", lvl, gate)
	}

	// 4. P5-L4-09: ProjectToExperienceProposal honestly declares Lossless=false, omitted fields, and clean-origin constraint.
	proj, err := sc.ProjectToExperienceProposal()
	if err != nil {
		t.Fatalf("ProjectToExperienceProposal: %v", err)
	}
	if proj.Lossless || !proj.RequiresCleanOriginTrace {
		t.Fatalf("P5-L4-09: expected Lossless=false and RequiresCleanOriginTrace=true, got %+v", proj)
	}
	for _, wantOmitted := range []string{"risk_level", "requires_host_gate", "lifecycle_state", "counterexamples", "provenance_sessions"} {
		if !slices.Contains(proj.OmittedFields, wantOmitted) {
			t.Fatalf("P5-L4-09: expected %q in OmittedFields, got %v", wantOmitted, proj.OmittedFields)
		}
	}

	// 5. P5-L4-10: Relative Null-arm baseline flags genuinely harmful-on-easy schema (Null=0.90, schema ~0.55)
	// while NOT flagging helpful-on-hard schema (Null=0.05, schema ~0.20).
	scEasyHarmful := sc
	scEasyHarmful.Posterior = BanditPosterior{Alpha: 1, Beta: 1}
	nullEasy := 0.90
	for i := 0; i < 6; i++ {
		ApplyInterventionalFeedbackWithPolicy(&scEasyHarmful, InterventionalFeedback{
			SessionID:           "eh_ok_" + string(rune('a'+i)),
			ProbeMatched:        true,
			RepairAttempted:     true,
			VerifiedSuccess:     true,
			NullArmBaselineMean: &nullEasy,
			ObservedAt:          now,
		})
	}
	for i := 0; i < 6; i++ {
		ApplyInterventionalFeedbackWithPolicy(&scEasyHarmful, InterventionalFeedback{
			SessionID:           "eh_fail_" + string(rune('a'+i)),
			ProbeMatched:        true,
			RepairAttempted:     true,
			VerifiedSuccess:     false,
			NullArmBaselineMean: &nullEasy,
			ObservedAt:          now,
		})
	}
	if scEasyHarmful.State != SchemaLowUtilityAdvisory {
		t.Fatalf("P5-L4-10: harmful-on-easy schema (UCB=%.3f < Null=%.2f) should be flagged SchemaLowUtilityAdvisory, got %s",
			scEasyHarmful.Posterior.InterventionalUCB(1.28), nullEasy, scEasyHarmful.State)
	}

	// 6. P5-L4-07: PromoteCrossTaskStrategy rejects 1-session-2-TaskIDs, task alias, generic exit status #, and contract noise.
	n1 := PrecedentEpisodeNote{TaskID: "t1", TaskFingerprint: "fp_1", SessionID: "s1", LineageRoot: "lin1", ErrorClass: "modulenotfounderror: scipy", Etiology: EtiologyDomainExecution}
	n1SameSess := PrecedentEpisodeNote{TaskID: "t2", TaskFingerprint: "fp_2", SessionID: "s1", LineageRoot: "lin1", ErrorClass: "modulenotfounderror: scipy", Etiology: EtiologyDomainExecution}
	n1Alias := PrecedentEpisodeNote{TaskID: "t2_alias", TaskFingerprint: "fp_1", SessionID: "s2", LineageRoot: "lin2", ErrorClass: "modulenotfounderror: scipy", Etiology: EtiologyDomainExecution}
	n2Distinct := PrecedentEpisodeNote{TaskID: "t2", TaskFingerprint: "fp_2", SessionID: "s2", LineageRoot: "lin2", ErrorClass: "modulenotfounderror: scipy", Etiology: EtiologyDomainExecution}
	if PromoteCrossTaskStrategy(n1.ErrorClass, []PrecedentEpisodeNote{n1, n1SameSess}).Promoted {
		t.Fatalf("P5-L4-07: 1 session with 2 TaskIDs MUST NOT promote")
	}
	if PromoteCrossTaskStrategy(n1.ErrorClass, []PrecedentEpisodeNote{n1, n1Alias}).Promoted {
		t.Fatalf("P5-L4-07: task alias sharing TaskFingerprint MUST NOT promote")
	}
	nGen1 := PrecedentEpisodeNote{TaskID: "t1", TaskFingerprint: "fp1", SessionID: "s1", LineageRoot: "l1", ErrorClass: "exit status #", Etiology: EtiologyDomainExecution}
	nGen2 := PrecedentEpisodeNote{TaskID: "t2", TaskFingerprint: "fp2", SessionID: "s2", LineageRoot: "l2", ErrorClass: "exit status #", Etiology: EtiologyDomainExecution}
	if PromoteCrossTaskStrategy("exit status #", []PrecedentEpisodeNote{nGen1, nGen2}).Promoted {
		t.Fatalf("P5-L4-07: generic 'exit status #' MUST NOT promote")
	}
	nCon1 := PrecedentEpisodeNote{TaskID: "t1", TaskFingerprint: "fp1", SessionID: "s1", LineageRoot: "l1", ErrorClass: "note text must be #-# bytes", Etiology: EtiologyContractSelfDiag}
	nCon2 := PrecedentEpisodeNote{TaskID: "t2", TaskFingerprint: "fp2", SessionID: "s2", LineageRoot: "l2", ErrorClass: "note text must be #-# bytes", Etiology: EtiologyContractSelfDiag}
	if PromoteCrossTaskStrategy(nCon1.ErrorClass, []PrecedentEpisodeNote{nCon1, nCon2}).Promoted {
		t.Fatalf("P5-L4-07: non-domain contract error MUST NOT promote")
	}
	if !PromoteCrossTaskStrategy(n1.ErrorClass, []PrecedentEpisodeNote{n1, n2Distinct}).Promoted {
		t.Fatalf("P5-L4-07: 2 truly independent domain tasks should promote")
	}
}

func TestPhase6L4_F44_P5L411_P5L413_PairedBetaUCBFailureModesAndITT(t *testing.T) {
	fm := SimulateBetaUCBFailureModes(20261202)
	if !fm.PairedRNGVerified {
		t.Fatalf("F4-4: expected PairedRNGVerified=true")
	}
	if fm.FixedZStarvationLockInSeeds == 0 || fm.AnytimeUCBCorrectSeeds < 45 {
		t.Fatalf("F4-4/P5-L4-13: unexpected paired fixed-z vs anytime result: %+v", fm)
	}
	if !(fm.NonStationaryPostShiftBShareP5 <= fm.NonStationaryPostShiftBShare && fm.NonStationaryPostShiftBShare <= fm.NonStationaryPostShiftBShare95) {
		t.Fatalf("F4-4: invalid multi-seed non-stationary percentile order: p5=%.4f mean=%.4f p95=%.4f",
			fm.NonStationaryPostShiftBShareP5, fm.NonStationaryPostShiftBShare, fm.NonStationaryPostShiftBShare95)
	}
	if fm.NonStationaryPostShiftBShare < 0.25 {
		t.Fatalf("expected multi-seed non-stationary lag >= 0.25, got %.4f", fm.NonStationaryPostShiftBShare)
	}
	// P5-L4-11: Per-protocol posterior on zero-lift placebo inflates far above 0.60 baseline (~0.81),
	// whereas randomized Intent-To-Treat recovers true lift (~0.00)!
	if fm.PerProtocolPlaceboPosterior < 0.72 {
		t.Fatalf("P5-L4-11: expected per-protocol placebo posterior > 0.72 (vs 0.60 baseline), got %.4f", fm.PerProtocolPlaceboPosterior)
	}
	if math.Abs(fm.AdoptionConfoundingITTDelta) > 0.08 {
		t.Fatalf("P5-L4-11: expected randomized ITT delta near 0.00, got %.4f", fm.AdoptionConfoundingITTDelta)
	}
	// P5-L4-13: Adaptive sampling biases estimated lift upward relative to true +0.15.
	if fm.AdaptiveEstimatedLiftMean <= 0.15 {
		t.Fatalf("P5-L4-13: expected upward adaptive lift bias > 0.15, got %.4f", fm.AdaptiveEstimatedLiftMean)
	}
	t.Logf("Phase6 BetaUCB paired report: fixedZ_wrong=%d/%d anytime_ok=%d/%d adaptive_lift=%.4f(true=0.15) ns_share=%.4f[p5=%.4f,p95=%.4f] pp_placebo=%.4f itt=%.4f",
		fm.FixedZStarvationLockInSeeds, fm.SeedsEvaluated, fm.AnytimeUCBCorrectSeeds, fm.SeedsEvaluated,
		fm.AdaptiveEstimatedLiftMean, fm.NonStationaryPostShiftBShare, fm.NonStationaryPostShiftBShareP5, fm.NonStationaryPostShiftBShare95,
		fm.PerProtocolPlaceboPosterior, fm.AdoptionConfoundingITTDelta)
}

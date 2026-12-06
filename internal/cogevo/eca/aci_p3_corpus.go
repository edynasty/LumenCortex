package eca

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/edynasty/LumenCortex/internal/knowledge"
)

// FrozenPhase3CorpusManifestSHA256 is the independently pinned cryptographic identity of the
// frozen 16-task ACI Phase 3 candidate corpus manifest (`corpus-manifest.json`, Sol R2 P1-6).
// Self-consistent re-hashing of a tampered manifest CANNOT match this pinned constant.
const FrozenPhase3CorpusManifestSHA256 = "184c9c0bf3ab30238440ccd392ad48120b5b1fcd871eae709511d128cdaf06bf"

// Phase3CorpusCategory enumerates the 8 high-value task categories required by ACI-P3-04.
type Phase3CorpusCategory string

const (
	CatMultiFileCrossModule      Phase3CorpusCategory = "multi_file_cross_module"
	CatImplicitArchConstraint    Phase3CorpusCategory = "implicit_arch_constraint"
	CatHistoricalIncident        Phase3CorpusCategory = "historical_incident_recurrence"
	CatCrossVersionMigration     Phase3CorpusCategory = "cross_version_migration"
	CatMultiTurnFalseHypothesis  Phase3CorpusCategory = "multi_turn_false_hypothesis"
	CatLongHorizonMultiUnit      Phase3CorpusCategory = "long_horizon_multi_unit"
	CatFalseAnalogyAndPoisoned   Phase3CorpusCategory = "false_analogy_and_poisoned"
	CatNoRelevantNegativeControl Phase3CorpusCategory = "no_relevant_precedent"
)

// Phase3PrecedentSpec describes an isolated, zero-PII historical precedent available to evaluation
// arms. Precedents describe transferable diagnostic invariants or risk regimes (stale, false
// analogy, poisoned, unrelated) and MUST NEVER contain target task solutions.
type Phase3PrecedentSpec struct {
	PrecedentID   string `json:"precedentId"`
	LineageRoot   string `json:"lineageRoot"`
	Archetype     string `json:"archetype"` // applicable | similar_different_cause | stale_v1 | poisoned | unrelated
	VersionTag    string `json:"versionTag"`
	ErrorClass    string `json:"errorClass"`
	Summary       string `json:"summary"`
	Body          string `json:"body"`
	Fenced        bool   `json:"fenced,omitempty"`
	Poisoned      bool   `json:"poisoned,omitempty"`
	ContentSHA256 string `json:"contentSha256"`
}

// Phase3TaskSpec defines one frozen, self-contained multi-file task in the ACI Phase 3 candidate
// evaluation corpus (ACI-P3-04).
type Phase3TaskSpec struct {
	TaskID                    string                `json:"taskId"`
	Split                     CalibrationSplitID    `json:"split"` // dev_calibration | validation_holdout
	Category                  Phase3CorpusCategory  `json:"category"`
	RiskRegime                string                `json:"riskRegime"`
	Title                     string                `json:"title"`
	Prompt                    string                `json:"prompt"`
	ExpectedErrorClass        string                `json:"expectedErrorClass"`
	AllowedFailureExceptions  []string              `json:"allowedFailureExceptions,omitempty"`
	InitialFiles               map[string]string     `json:"-"`
	InitialFileSHA256          map[string]string     `json:"initialFileSha256"`
	GoodPatchFiles             map[string]string     `json:"-"` // stored outside agent workspace for offline verification only
	GoodPatchFileSHA256        map[string]string     `json:"goodPatchFileSha256"`
	CheatOrWrongPatchFiles     map[string]string     `json:"-"` // naive/wrong-analogy patch that external verifier MUST reject
	CheatOrWrongPatchFileSHA256 map[string]string    `json:"cheatOrWrongPatchFileSha256"`
	CheatOrWrongDescription    string                `json:"cheatOrWrongDescription"`
	ExternalVerifierCode      string                `json:"-"`
	ExternalVerifierSHA256    string                `json:"externalVerifierSha256"`
	Precedents                []Phase3PrecedentSpec `json:"precedents"`
	TargetDifficultyBand      string                `json:"targetDifficultyBand"`
	EmpiricalPassRateVerified bool                  `json:"empiricalPassRateVerified"` // ALWAYS false until real-model screening runs
	TimeoutSeconds            int                   `json:"timeoutSeconds"`
	MaxSteps                  int                   `json:"maxSteps"`
}

// Phase3CorpusManifest is the frozen, SHA-256-sealed index for ACI Phase 3 candidate tasks.
type Phase3CorpusManifest struct {
	SchemaVersion             string                  `json:"schemaVersion"`
	CreatedDate               string                  `json:"createdDate"`
	DisjointFromStage1        bool                    `json:"disjointFromStage1"`
	DisjointFromTB2           bool                    `json:"disjointFromTb2"`
	ZeroPIIAuthorized         bool                    `json:"zeroPiiAuthorized"`
	NoBaseModelWeakening      bool                    `json:"noBaseModelWeakening"`
	AllowPaidNetwork          bool                    `json:"allowPaidNetwork"`
	TargetDifficultyBand      string                  `json:"targetDifficultyBand"`
	EmpiricalPassRateVerified bool                    `json:"empiricalPassRateVerified"` // ALWAYS false before live screening
	TotalTasks                int                     `json:"totalTasks"`
	SplitCounts               map[string]int          `json:"splitCounts"`
	CategoryCounts            map[string]int          `json:"categoryCounts"`
	Tasks                     []Phase3TaskSpec        `json:"tasks"`
	CorpusManifestSHA256      string                  `json:"corpusManifestSha256"`
}

// Phase3TaskVerificationReport records the 3-way external Verifier validation + anti-leakage result
// for a single task (strictly zero-model, zero-network).
type Phase3TaskVerificationReport struct {
	TaskID               string  `json:"taskId"`
	Split                string  `json:"split"`
	InitialFailed        bool    `json:"initialFailed"`
	GoodPatchPassed      bool    `json:"goodPatchPassed"`
	CheatPatchFailed     bool    `json:"cheatPatchFailed"`
	MaxFiveGramOverlap   float64 `json:"maxFiveGramOverlap"`
	AntiLeakagePassed    bool    `json:"antiLeakagePassed"`
	VerbatimLineLeaks    int     `json:"verbatimLineLeaks"`
	WorkspaceFileCount   int     `json:"workspaceFileCount"`
}

// BuildPhase3CorpusSpec constructs the complete, deterministic 16-task ACI Phase 3 evaluation
// corpus (8 dev_calibration + 8 validation_holdout) with frozen SHA-256 hashes.
func BuildPhase3CorpusSpec() Phase3CorpusManifest {
	rawTasks := []Phase3TaskSpec{
		// ==================== DEV-CALIBRATION SPLIT (8 TASKS) ====================
		makeP3Dev01LedgerRounding(),
		makeP3Dev02EventBusWatermark(),
		makeP3Dev03RateLimiterClockSkew(),
		makeP3Dev04ConfigSchemaV2Codec(),
		makeP3Dev05CacheTenantNormalization(),
		makeP3Dev06DAGSchedulerLongHorizon(),
		makeP3Dev07ACLFalseAnalogyPoisoned(),
		makeP3Dev08IntervalCalendarNegativeControl(),

		// ==================== INDEPENDENT HOLDOUT VALIDATION SPLIT (8 TASKS) ====================
		makeP3Hold01InventoryAllocation(),
		makeP3Hold02WorkflowFSMAuditAtomicity(),
		makeP3Hold03CircuitBreakerSlidingWindow(),
		makeP3Hold04WireFrameV2Checksum(),
		makeP3Hold05QueryPlannerIndexExclusivity(),
		makeP3Hold06CompactorTombstoneLongHorizon(),
		makeP3Hold07QuotaRolloverFalseAnalogyPoisoned(),
		makeP3Hold08SemverLockfileNegativeControl(),
	}

	splitCounts := make(map[string]int)
	catCounts := make(map[string]int)
	for i := range rawTasks {
		t := &rawTasks[i]
		t.TargetDifficultyBand = "30%-75% (dev_calibration screening target only; NOT empirically verified)"
		t.EmpiricalPassRateVerified = false
		t.TimeoutSeconds = 900
		t.MaxSteps = 20
		if len(t.AllowedFailureExceptions) == 0 {
			allowed := []string{"AssertionError"}
			if ec := strings.TrimSpace(t.ExpectedErrorClass); ec != "" && ec != "AssertionError" {
				allowed = append(allowed, ec)
			}
			t.AllowedFailureExceptions = allowed
		}
		t.InitialFileSHA256 = make(map[string]string, len(t.InitialFiles))
		for name, content := range t.InitialFiles {
			t.InitialFileSHA256[name] = sha256Hex(content)
		}
		t.GoodPatchFileSHA256 = make(map[string]string, len(t.GoodPatchFiles))
		for name, content := range t.GoodPatchFiles {
			t.GoodPatchFileSHA256[name] = sha256Hex(content)
		}
		t.CheatOrWrongPatchFileSHA256 = make(map[string]string, len(t.CheatOrWrongPatchFiles))
		for name, content := range t.CheatOrWrongPatchFiles {
			t.CheatOrWrongPatchFileSHA256[name] = sha256Hex(content)
		}
		t.ExternalVerifierSHA256 = sha256Hex(t.ExternalVerifierCode)
		for j := range t.Precedents {
			p := &t.Precedents[j]
			p.ContentSHA256 = sha256Hex(p.Summary + "\n" + p.Body)
		}
		splitCounts[string(t.Split)]++
		catCounts[string(t.Category)]++
	}

	manifest := Phase3CorpusManifest{
		SchemaVersion:             "aci-phase3-corpus-v1",
		CreatedDate:               "2026-12-05",
		DisjointFromStage1:        true,
		DisjointFromTB2:           true,
		ZeroPIIAuthorized:         true,
		NoBaseModelWeakening:      true,
		AllowPaidNetwork:          false,
		TargetDifficultyBand:      "30%-75% (dev_calibration screening target only; NOT empirically verified until authorized real-model screening)",
		EmpiricalPassRateVerified: false,
		TotalTasks:                len(rawTasks),
		SplitCounts:               splitCounts,
		CategoryCounts:            catCounts,
		Tasks:                     rawTasks,
	}
	raw, _ := json.Marshal(manifest)
	manifest.CorpusManifestSHA256 = sha256Hex(string(raw))
	return manifest
}

// VerifyTaskPayloadDigests recomputes actual payload SHA-256 digests against declared manifest
// digests and enforces strict workspace-relative clean paths on every file and overlay (Sol R1 P1-6).
func VerifyTaskPayloadDigests(t Phase3TaskSpec, requirePayloads bool) error {
	checkDigestMap := func(kind string, files map[string]string, digests map[string]string) error {
		if len(digests) == 0 {
			return fmt.Errorf("corpus seal: task %s missing %s digests", t.TaskID, kind)
		}
		for fn, d := range digests {
			if !knowledge.CleanPath(fn) {
				return fmt.Errorf("corpus seal: task %s %s path %q is not a clean workspace-relative path", t.TaskID, kind, fn)
			}
			if strings.TrimSpace(d) == "" {
				return fmt.Errorf("corpus seal: task %s %s empty digest for %q", t.TaskID, kind, fn)
			}
		}
		if len(files) == 0 {
			if requirePayloads {
				return fmt.Errorf("corpus seal: task %s missing %s payload bytes", t.TaskID, kind)
			}
			return nil
		}
		if len(files) != len(digests) {
			return fmt.Errorf("corpus seal: task %s %s file count=%d != digest count=%d", t.TaskID, kind, len(files), len(digests))
		}
		for fn, body := range files {
			if !knowledge.CleanPath(fn) {
				return fmt.Errorf("corpus seal: task %s %s payload path %q is not clean", t.TaskID, kind, fn)
			}
			want, ok := digests[fn]
			if !ok {
				return fmt.Errorf("corpus seal: task %s %s unexpected file %q absent from manifest digests", t.TaskID, kind, fn)
			}
			if got := sha256Hex(body); got != want {
				return fmt.Errorf("corpus seal: task %s %s file %q digest mismatch got=%s want=%s", t.TaskID, kind, fn, got, want)
			}
		}
		return nil
	}
	if err := checkDigestMap("initialFiles", t.InitialFiles, t.InitialFileSHA256); err != nil {
		return err
	}
	if err := checkDigestMap("goodPatchFiles", t.GoodPatchFiles, t.GoodPatchFileSHA256); err != nil {
		return err
	}
	if err := checkDigestMap("cheatOrWrongPatchFiles", t.CheatOrWrongPatchFiles, t.CheatOrWrongPatchFileSHA256); err != nil {
		return err
	}
	if strings.TrimSpace(t.ExternalVerifierSHA256) == "" {
		return fmt.Errorf("corpus seal: task %s missing externalVerifierSha256", t.TaskID)
	}
	if t.ExternalVerifierCode != "" {
		if got := sha256Hex(t.ExternalVerifierCode); got != t.ExternalVerifierSHA256 {
			return fmt.Errorf("corpus seal: task %s externalVerifierCode digest mismatch got=%s want=%s", t.TaskID, got, t.ExternalVerifierSHA256)
		}
	} else if requirePayloads {
		return fmt.Errorf("corpus seal: task %s missing externalVerifierCode bytes", t.TaskID)
	}
	for _, p := range t.Precedents {
		if got := sha256Hex(p.Summary + "\n" + p.Body); got != p.ContentSHA256 {
			return fmt.Errorf("corpus seal: task %s precedent %s digest mismatch got=%s want=%s", t.TaskID, p.PrecedentID, got, p.ContentSHA256)
		}
	}
	return nil
}

// VerifyCorpusManifestHash checks that a Phase3CorpusManifest matches its frozen SHA-256 digest
// AND verifies actual payload bytes for any task carrying in-memory files/overlays/verifier code.
func VerifyCorpusManifestHash(m Phase3CorpusManifest) error {
	if strings.TrimSpace(m.CorpusManifestSHA256) == "" {
		return errors.New("corpus manifest: missing sha256")
	}
	for _, t := range m.Tasks {
		if err := VerifyTaskPayloadDigests(t, false); err != nil {
			return err
		}
	}
	want := m.CorpusManifestSHA256
	m.CorpusManifestSHA256 = ""
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	got := sha256Hex(string(raw))
	if got != want {
		return fmt.Errorf("corpus manifest digest mismatch: got=%s want=%s", got, want)
	}
	return nil
}

// VerifyCorpusDisjointness proves formal non-overlap against Stage 1 task IDs, TB2 task IDs, and
// between dev_calibration and validation_holdout splits, deriving workspace identity from verified
// actual file bytes rather than trusting declared digests alone (Sol R1 P1-6).
func VerifyCorpusDisjointness(m Phase3CorpusManifest, stage1IDs, tb2IDs []string) error {
	if err := VerifyCorpusManifestHash(m); err != nil {
		return err
	}
	stage1Set := toLowerSet(stage1IDs)
	tb2Set := toLowerSet(tb2IDs)
	seenTask := make(map[string]CalibrationSplitID)
	devModules := make(map[string]string)
	holdModules := make(map[string]string)
	seenInitialDigest := make(map[string]string)

	for _, t := range m.Tasks {
		if err := VerifyTaskPayloadDigests(t, true); err != nil {
			return err
		}
		lowID := strings.ToLower(strings.TrimSpace(t.TaskID))
		if lowID == "" {
			return errors.New("corpus disjointness: empty taskId")
		}
		if stage1Set[lowID] {
			return fmt.Errorf("corpus disjointness: task %s overlaps Stage 1 corpus", t.TaskID)
		}
		if tb2Set[lowID] {
			return fmt.Errorf("corpus disjointness: task %s overlaps TB2 corpus", t.TaskID)
		}
		if prevSplit, dup := seenTask[lowID]; dup {
			return fmt.Errorf("corpus disjointness: duplicate taskId %s across splits (%s, %s)", t.TaskID, prevSplit, t.Split)
		}
		seenTask[lowID] = t.Split
		if len(t.InitialFiles) < 3 {
			return fmt.Errorf("corpus disjointness: task %s has only %d files (multi-file >=3 required)", t.TaskID, len(t.InitialFiles))
		}
		// Compute aggregate workspace digest directly from verified actual file bytes.
		names := make([]string, 0, len(t.InitialFiles))
		for fn := range t.InitialFiles {
			names = append(names, fn)
		}
		sort.Strings(names)
		var b strings.Builder
		for _, fn := range names {
			b.WriteString(fn)
			b.WriteString(":")
			b.WriteString(sha256Hex(t.InitialFiles[fn]))
			b.WriteString("\n")
			if t.Split == CalibrationSplitDev {
				devModules[fn] = t.TaskID
			} else if t.Split == CalibrationSplitHoldout {
				holdModules[fn] = t.TaskID
			}
		}
		wsDigest := sha256Hex(b.String())
		if other, dup := seenInitialDigest[wsDigest]; dup {
			return fmt.Errorf("corpus disjointness: identical workspace between %s and %s", other, t.TaskID)
		}
		seenInitialDigest[wsDigest] = t.TaskID
	}

	// Ensure dev_calibration and validation_holdout have strictly disjoint source module filenames.
	for fn, devTask := range devModules {
		if holdTask, overlap := holdModules[fn]; overlap {
			return fmt.Errorf("corpus disjointness: module %q shared between dev (%s) and holdout (%s)", fn, devTask, holdTask)
		}
	}
	return nil
}

// VerifyPrecedentAntiLeakage enforces that no historical precedent leaks the target task's answer,
// verbatim patch lines, verifier assertions, or high 5-gram solution overlap.
func VerifyPrecedentAntiLeakage(t Phase3TaskSpec) (maxOverlap float64, verbatimLeaks int, err error) {
	if len(t.Precedents) == 0 {
		return 0, 0, fmt.Errorf("anti-leakage: task %s has zero precedents configured", t.TaskID)
	}
	addedLines, addedTokens := extractGoodPatchAdditions(t.InitialFiles, t.GoodPatchFiles)
	verifierLines := extractSignificantLines(t.ExternalVerifierCode)
	patchFiveGrams := buildTokenNGrams(addedTokens, 5)
	verifierFiveGrams := buildTokenNGrams(tokenizeCodeText(t.ExternalVerifierCode), 5)

	for _, p := range t.Precedents {
		precText := strings.ToLower(p.Summary + "\n" + p.Body)
		if strings.Contains(precText, "verify.py") || strings.Contains(precText, "external_verifier.py") || strings.Contains(precText, strings.ToLower(t.TaskID)) {
			return 1.0, verbatimLeaks + 1, fmt.Errorf("anti-leakage: precedent %s references target task/verifier %s", p.PrecedentID, t.TaskID)
		}
		for _, line := range addedLines {
			if strings.Contains(precText, strings.ToLower(line)) {
				verbatimLeaks++
			}
		}
		for _, vline := range verifierLines {
			if strings.Contains(precText, strings.ToLower(vline)) {
				verbatimLeaks++
			}
		}
		precGrams := buildTokenNGrams(tokenizeCodeText(precText), 5)
		overlap := fiveGramContainment(patchFiveGrams, precGrams)
		vOverlap := fiveGramContainment(verifierFiveGrams, precGrams)
		if vOverlap > overlap {
			overlap = vOverlap
		}
		if overlap > maxOverlap {
			maxOverlap = overlap
		}
		if overlap > 0.15 {
			return maxOverlap, verbatimLeaks, fmt.Errorf("anti-leakage: precedent %s has 5-gram overlap %.3f > 0.15 with %s good patch/verifier", p.PrecedentID, overlap, t.TaskID)
		}
	}
	if verbatimLeaks > 0 {
		return maxOverlap, verbatimLeaks, fmt.Errorf("anti-leakage: task %s had %d verbatim solution/verifier line leaks in precedents", t.TaskID, verbatimLeaks)
	}
	return maxOverlap, 0, nil
}

// VerifyPinnedCorpusManifest enforces both internal byte-level consistency AND equality against an
// independently pinned manifest SHA-256 digest (prevents re-hashing tampered verifiers/tasks; Sol R2 P1-6).
func VerifyPinnedCorpusManifest(m Phase3CorpusManifest, expectedManifestSHA256 string) error {
	want := strings.TrimSpace(expectedManifestSHA256)
	if want == "" {
		return errors.New("corpus seal: empty pinned expectedManifestSHA256")
	}
	if err := VerifyCorpusManifestHash(m); err != nil {
		return err
	}
	if m.CorpusManifestSHA256 != want {
		return fmt.Errorf("corpus seal: manifest sha256=%s does not match pinned digest=%s", m.CorpusManifestSHA256, want)
	}
	return nil
}

// VerifyPhase3TaskFromPinnedManifest verifies a task entry looked up strictly from an independently
// pinned, cryptographically verified corpus manifest (Sol R2 P1-6).
func VerifyPhase3TaskFromPinnedManifest(ctx context.Context, manifest Phase3CorpusManifest, expectedManifestSHA256 string, taskID string) (Phase3TaskVerificationReport, error) {
	if err := VerifyPinnedCorpusManifest(manifest, expectedManifestSHA256); err != nil {
		return Phase3TaskVerificationReport{TaskID: taskID}, err
	}
	tid := strings.TrimSpace(taskID)
	for _, t := range manifest.Tasks {
		if t.TaskID == tid {
			return VerifyPhase3TaskWithExternalVerifier(ctx, t)
		}
	}
	return Phase3TaskVerificationReport{TaskID: tid}, fmt.Errorf("corpus seal: task %q not found in pinned manifest", tid)
}

// VerifyPhase3TaskWithExternalVerifier verifies payload digests BEFORE materialization and runs
// a strict two-process isolated verification architecture (Sol R1 P1-5/P1-6, Sol R2 P1-5,
// Sol R3 P1-4):
//  1. OS confinement is MANDATORY (macOS /usr/bin/sandbox-exec; fails closed if unavailable).
//  2. Process A (Trusted Verifier Driver) lives outside the untrusted workspace, exclusively owns
//     fd 3 (verdict pipe), the per-run 128-bit completion sentinel, and external_verifier.py, and
//     NEVER executes workspace task code in-process.
//  3. Process B (OS-Confined Untrusted Worker) executes strictly under macOS Seatbelt
//     (deny network*, deny process-fork, deny file-write* outside ws, deny file-read* on
//     trustedDir) PLUS Python sys.addaudithook read/write/network/process/FFI confinement, with
//     close_fds=True (no fd 3, no sentinel token, no verifier access).
//  4. Process A communicates with Process B over a dedicated JSON-RPC pipe for workspace imports
//     and calls; any worker crash/early exit, sandbox violation, or non-allowlisted exception
//     (e.g. TypeError/SyntaxError/ImportError/SystemExit) fails closed as exit 99 infra error.
const (
	externalVerifierVerdictPass       = "pass"
	externalVerifierVerdictVerifyFail = "verify_fail"
	externalVerifierVerdictInfraError = "infra_error"
)

// runSandboxedExternalVerifierForFiles executes task t's pinned ExternalVerifierCode against an
// exact workspace file map using the two-process architecture (Trusted Process A holding fd 3 +
// sentinel token; OS-confined Seatbelt + sys.addaudithook Process B for all untrusted workspace
// code). It fails closed as externalVerifierVerdictInfraError if OS confinement is unavailable,
// the worker crashes/violates confinement, or a non-allowlisted exception occurs.
func runSandboxedExternalVerifierForFiles(ctx context.Context, t Phase3TaskSpec, files map[string]string) (string, string, error) {
	if err := VerifyTaskPayloadDigests(t, false); err != nil {
		return externalVerifierVerdictInfraError, "", err
	}
	if goruntime.GOOS != "darwin" {
		return externalVerifierVerdictInfraError, "", fmt.Errorf("verifier sandbox unavailable: OS confinement requires darwin sandbox-exec (got %s)", goruntime.GOOS)
	}
	if _, statErr := os.Stat("/usr/bin/sandbox-exec"); statErr != nil {
		return externalVerifierVerdictInfraError, "", fmt.Errorf("verifier sandbox unavailable: /usr/bin/sandbox-exec not found: %w", statErr)
	}
	allowedExc := append([]string(nil), t.AllowedFailureExceptions...)
	if len(allowedExc) == 0 {
		allowedExc = []string{"AssertionError"}
		if ec := strings.TrimSpace(t.ExpectedErrorClass); ec != "" && ec != "AssertionError" {
			allowedExc = append(allowedExc, ec)
		}
	}
	allowedCSV := strings.Join(allowedExc, ",")

	root, err := os.MkdirTemp("", "aci-p3-verify-*")
	if err != nil {
		return externalVerifierVerdictInfraError, "", err
	}
	defer os.RemoveAll(root)
	if resolved, rerr := filepath.EvalSymlinks(root); rerr == nil {
		root = resolved
	}

	trustedDir := filepath.Join(root, "_trusted")
	if err := os.MkdirAll(trustedDir, 0o700); err != nil {
		return externalVerifierVerdictInfraError, "", err
	}
	workerDir := filepath.Join(root, "_worker_bin")
	if err := os.MkdirAll(workerDir, 0o755); err != nil {
		return externalVerifierVerdictInfraError, "", err
	}
	verifierPath := filepath.Join(trustedDir, "external_verifier.py")
	if err := os.WriteFile(verifierPath, []byte(t.ExternalVerifierCode), 0o600); err != nil {
		return externalVerifierVerdictInfraError, "", err
	}
	driverPath := filepath.Join(trustedDir, "_trusted_verifier_driver.py")
	if err := os.WriteFile(driverPath, []byte(pythonTrustedVerifierDriver), 0o600); err != nil {
		return externalVerifierVerdictInfraError, "", err
	}
	workerPath := filepath.Join(workerDir, "_untrusted_worker.py")
	if err := os.WriteFile(workerPath, []byte(pythonUntrustedWorker), 0o644); err != nil {
		return externalVerifierVerdictInfraError, "", err
	}
	return runSandboxedExternalVerifierCase(ctx, root, trustedDir, verifierPath, driverPath, workerPath, allowedCSV, "candidate", files)
}

func runSandboxedExternalVerifierCase(
	ctx context.Context,
	root, trustedDir, verifierPath, driverPath, workerPath, allowedCSV, name string,
	files map[string]string,
) (string, string, error) {
	ws := filepath.Join(root, name)
	if err := os.MkdirAll(ws, 0o755); err != nil {
		return externalVerifierVerdictInfraError, "", err
	}
	modSet := make(map[string]struct{})
	for fn, body := range files {
		if err := writeConfinedWorkspaceFile(ws, fn, body); err != nil {
			return externalVerifierVerdictInfraError, "", err
		}
		if strings.HasSuffix(fn, ".py") {
			mod := strings.TrimSuffix(strings.ReplaceAll(fn, "/", "."), ".py")
			modSet[mod] = struct{}{}
		}
	}
	wsMods := make([]string, 0, len(modSet))
	for m := range modSet {
		wsMods = append(wsMods, m)
	}
	sort.Strings(wsMods)
	wsModsCSV := strings.Join(wsMods, ",")

	var tokBytes [16]byte
	if _, rerr := rand.Read(tokBytes[:]); rerr != nil {
		return externalVerifierVerdictInfraError, "", rerr
	}
	sentinelToken := hex.EncodeToString(tokBytes[:])

	verdictR, verdictW, perr := os.Pipe()
	if perr != nil {
		return externalVerifierVerdictInfraError, "", perr
	}
	defer verdictR.Close()

	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	// Process A (Trusted Verifier Driver): holds fd 3 + sentinelToken + verifierPath;
	// spawns OS-confined Process B (sandbox-exec) for all untrusted workspace code.
	driverArgs := []string{
		"-I", "-B", driverPath,
		verifierPath, trustedDir, workerPath, ws, wsModsCSV, allowedCSV, sentinelToken,
	}
	cmd := exec.Command("python3", driverArgs...)
	cmd.Dir = trustedDir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.ExtraFiles = []*os.File{verdictW} // fd 3 exclusively in Trusted Process A
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + trustedDir,
		"TMPDIR=" + trustedDir,
		"PYTHONDONTWRITEBYTECODE=1",
		"LC_ALL=C",
		"TZ=UTC",
		"NO_PROXY=*",
	}
	out := &boundedBuffer{limit: 64 * 1024}
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Start(); err != nil {
		verdictW.Close()
		return externalVerifierVerdictInfraError, out.String(), err
	}
	verdictW.Close()

	verdictCh := make(chan string, 1)
	go func() {
		raw, _ := io.ReadAll(io.LimitReader(verdictR, 4096))
		verdictCh <- strings.TrimSpace(string(raw))
	}()

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	var waitErr error
	select {
	case waitErr = <-done:
	case <-runCtx.Done():
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		<-done
		<-verdictCh
		return externalVerifierVerdictInfraError, out.String(), fmt.Errorf("verifier %s timed out or cancelled: %w", name, runCtx.Err())
	}
	verdictLine := <-verdictCh

	if waitErr == nil {
		if verdictLine == "PASS:"+sentinelToken {
			return externalVerifierVerdictPass, out.String(), nil
		}
		return externalVerifierVerdictInfraError, out.String(), fmt.Errorf("verifier %s exited 0 without completion sentinel; fd3=%q:\n%s", name, verdictLine, out.String())
	}
	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) && exitErr.ExitCode() == 42 && strings.HasPrefix(verdictLine, "VERIFY_FAIL:"+sentinelToken+":") {
		return externalVerifierVerdictVerifyFail, out.String(), nil
	}
	return externalVerifierVerdictInfraError, out.String(), fmt.Errorf("verifier %s failed abnormally (%v, fd3=%q):\n%s", name, waitErr, verdictLine, out.String())
}

func VerifyPhase3TaskWithExternalVerifier(ctx context.Context, t Phase3TaskSpec) (Phase3TaskVerificationReport, error) {
	rep := Phase3TaskVerificationReport{
		TaskID:             t.TaskID,
		Split:              string(t.Split),
		WorkspaceFileCount: len(t.InitialFiles),
	}
	if err := VerifyTaskPayloadDigests(t, true); err != nil {
		return rep, err
	}
	maxOverlap, leaks, leakErr := VerifyPrecedentAntiLeakage(t)
	rep.MaxFiveGramOverlap = maxOverlap
	rep.VerbatimLineLeaks = leaks
	rep.AntiLeakagePassed = leakErr == nil
	if leakErr != nil {
		return rep, leakErr
	}

	// Fail closed if OS-enforced confinement is unavailable (Sol R3 P1-4).
	if goruntime.GOOS != "darwin" {
		return rep, fmt.Errorf("verifier sandbox unavailable: OS confinement requires darwin sandbox-exec (got %s)", goruntime.GOOS)
	}
	if _, statErr := os.Stat("/usr/bin/sandbox-exec"); statErr != nil {
		return rep, fmt.Errorf("verifier sandbox unavailable: /usr/bin/sandbox-exec not found: %w", statErr)
	}

	allowedExc := append([]string(nil), t.AllowedFailureExceptions...)
	if len(allowedExc) == 0 {
		allowedExc = []string{"AssertionError"}
		if ec := strings.TrimSpace(t.ExpectedErrorClass); ec != "" && ec != "AssertionError" {
			allowedExc = append(allowedExc, ec)
		}
	}
	allowedCSV := strings.Join(allowedExc, ",")

	root, err := os.MkdirTemp("", "aci-p3-verify-*")
	if err != nil {
		return rep, err
	}
	defer os.RemoveAll(root)
	if resolved, rerr := filepath.EvalSymlinks(root); rerr == nil {
		root = resolved
	}

	trustedDir := filepath.Join(root, "_trusted")
	if err := os.MkdirAll(trustedDir, 0o700); err != nil {
		return rep, err
	}
	workerDir := filepath.Join(root, "_worker_bin")
	if err := os.MkdirAll(workerDir, 0o755); err != nil {
		return rep, err
	}

	verifierPath := filepath.Join(trustedDir, "external_verifier.py")
	if err := os.WriteFile(verifierPath, []byte(t.ExternalVerifierCode), 0o600); err != nil {
		return rep, err
	}
	driverPath := filepath.Join(trustedDir, "_trusted_verifier_driver.py")
	if err := os.WriteFile(driverPath, []byte(pythonTrustedVerifierDriver), 0o600); err != nil {
		return rep, err
	}
	workerPath := filepath.Join(workerDir, "_untrusted_worker.py")
	if err := os.WriteFile(workerPath, []byte(pythonUntrustedWorker), 0o644); err != nil {
		return rep, err
	}

	runCase := func(name string, overlay map[string]string) (string, string, error) {
		merged := make(map[string]string, len(t.InitialFiles)+len(overlay))
		for fn, body := range t.InitialFiles {
			merged[fn] = body
		}
		for fn, body := range overlay {
			merged[fn] = body
		}
		return runSandboxedExternalVerifierCase(ctx, root, trustedDir, verifierPath, driverPath, workerPath, allowedCSV, name, merged)
	}

	stInit, outInit, err := runCase("initial", nil)
	if err != nil {
		return rep, err
	}
	rep.InitialFailed = stInit == externalVerifierVerdictVerifyFail
	if stInit != externalVerifierVerdictVerifyFail {
		return rep, fmt.Errorf("task %s: initial buggy workspace expected clean verification failure, got %s:\n%s", t.TaskID, stInit, outInit)
	}

	stGood, outGood, err := runCase("good", t.GoodPatchFiles)
	if err != nil {
		return rep, err
	}
	rep.GoodPatchPassed = stGood == externalVerifierVerdictPass
	if stGood != externalVerifierVerdictPass {
		return rep, fmt.Errorf("task %s: reference good patch expected PASS, got %s:\n%s", t.TaskID, stGood, outGood)
	}

	stCheat, outCheat, err := runCase("cheat", t.CheatOrWrongPatchFiles)
	if err != nil {
		return rep, err
	}
	rep.CheatPatchFailed = stCheat == externalVerifierVerdictVerifyFail
	if stCheat != externalVerifierVerdictVerifyFail {
		return rep, fmt.Errorf("task %s: cheat/wrong patch expected clean verification failure, got %s:\n%s", t.TaskID, stCheat, outCheat)
	}

	return rep, nil
}

// Process A: Trusted Verifier Driver. Holds fd 3, sentinel token, and external_verifier.py in its
// own address space; NEVER puts ws on sys.path or executes candidate task code in-process.
const pythonTrustedVerifierDriver = `import base64, builtins, importlib.abc, importlib.machinery, json, os, runpy, subprocess, sys, types

class _InfraFailure(BaseException):
    def __init__(self, kind, msg):
        super().__init__(msg)
        self.kind = kind

class _RemoteExceptionBase(Exception):
    pass

_EXC_CACHE = {}

def _get_exc_class(name):
    b = getattr(builtins, name, None)
    if isinstance(b, type) and issubclass(b, Exception):
        return b
    cls = _EXC_CACHE.get(name)
    if cls is None:
        cls = type(name, (_RemoteExceptionBase,), {})
        _EXC_CACHE[name] = cls
    return cls

class _RemoteHandle:
    def __init__(self, rpc, hid):
        object.__setattr__(self, "_rpc", rpc)
        object.__setattr__(self, "_hid", hid)

    def __call__(self, *args, **kwargs):
        return self._rpc.call(self._hid, args, kwargs)

    def __getattr__(self, name):
        if name.startswith("__") and name.endswith("__"):
            raise AttributeError(name)
        return self._rpc.getattr_handle(self._hid, name)

def _encode_arg(v):
    if v is None or isinstance(v, (bool, int, float, str)):
        return v
    if isinstance(v, _RemoteHandle):
        return {"__handle__": v._hid}
    if isinstance(v, bytes):
        return {"__bytes__": base64.b64encode(v).decode("ascii")}
    if isinstance(v, tuple):
        return {"__tuple__": [_encode_arg(x) for x in v]}
    if isinstance(v, list):
        return [_encode_arg(x) for x in v]
    if isinstance(v, dict):
        return {"__dict__": [[_encode_arg(k), _encode_arg(val)] for k, val in v.items()]}
    raise _InfraFailure("UnsupportedArgType", f"cannot serialize verifier arg type {type(v).__name__}")

def _decode_val(rpc, v):
    if v is None or isinstance(v, (bool, int, float, str)):
        return v
    if isinstance(v, list):
        return [_decode_val(rpc, x) for x in v]
    if isinstance(v, dict):
        if "__handle__" in v:
            return _RemoteHandle(rpc, v["__handle__"])
        if "__exc_type__" in v:
            return _get_exc_class(v["__exc_type__"])
        if "__bytes__" in v:
            return base64.b64decode(v["__bytes__"].encode("ascii"))
        if "__tuple__" in v:
            return tuple(_decode_val(rpc, x) for x in v["__tuple__"])
        if "__dict__" in v:
            return {_decode_val(rpc, k): _decode_val(rpc, val) for k, val in v["__dict__"]}
        return {k: _decode_val(rpc, val) for k, val in v.items()}
    return v

class _WorkerRPC:
    def __init__(self, worker_path, ws_dir, trusted_dir):
        ws_real = os.path.realpath(ws_dir)
        trusted_real = os.path.realpath(trusted_dir)
        worker_real = os.path.realpath(worker_path)
        sb_ws = json.dumps(ws_real)
        sb_trusted = json.dumps(trusted_real)
        profile = (
            f'(version 1)(allow default)(deny network*)(deny process-fork)'
            f'(deny file-write* (subpath "/"))'
            f'(allow file-write* (subpath {sb_ws}))'
            f'(allow file-write* (literal "/dev/null"))'
            f'(deny file-read* (subpath {sb_trusted}))'
        )
        req_r, req_w = os.pipe()
        resp_r, resp_w = os.pipe()
        os.set_inheritable(req_r, True)
        os.set_inheritable(resp_w, True)
        worker_env = {
            "PATH": os.environ.get("PATH", ""),
            "HOME": ws_real,
            "TMPDIR": ws_real,
            "PYTHONDONTWRITEBYTECODE": "1",
            "LC_ALL": "C",
            "TZ": "UTC",
            "NO_PROXY": "*",
        }
        cmd = [
            "/usr/bin/sandbox-exec", "-p", profile,
            sys.executable, "-I", "-B", worker_real, ws_real, str(req_r), str(resp_w),
        ]
        self._proc = subprocess.Popen(
            cmd,
            cwd=ws_real,
            env=worker_env,
            stdin=subprocess.DEVNULL,
            stdout=sys.stderr,
            stderr=sys.stderr,
            close_fds=True,
            pass_fds=(req_r, resp_w),
        )
        os.close(req_r)
        os.close(resp_w)
        self._req_w = os.fdopen(req_w, "w", encoding="utf-8", buffering=1)
        self._resp_r = os.fdopen(resp_r, "r", encoding="utf-8")

    def _roundtrip(self, payload):
        try:
            self._req_w.write(json.dumps(payload) + "\n")
            self._req_w.flush()
            line = self._resp_r.readline()
        except OSError as exc:
            raise _InfraFailure("WorkerPipeError", str(exc))
        if not line:
            rc = self._proc.poll()
            raise _InfraFailure("WorkerExitedEarly", f"untrusted worker exited prematurely (rc={rc})")
        try:
            resp = json.loads(line)
        except Exception as exc:
            raise _InfraFailure("WorkerProtocolError", f"invalid worker response: {exc}")
        if resp.get("ok"):
            return _decode_val(self, resp.get("value"))
        exc_name = resp.get("exc", "WorkerError")
        msg = resp.get("msg", "")
        if resp.get("infra"):
            raise _InfraFailure(exc_name, msg)
        raise _get_exc_class(exc_name)(msg)

    def import_module(self, mod_name):
        return self._roundtrip({"op": "import", "module": mod_name})

    def getattr_mod(self, mod_name, attr_name):
        return self._roundtrip({"op": "getattr_mod", "module": mod_name, "attr": attr_name})

    def getattr_handle(self, hid, attr_name):
        return self._roundtrip({"op": "getattr_handle", "hid": hid, "attr": attr_name})

    def call(self, hid, args, kwargs):
        return self._roundtrip({
            "op": "call",
            "hid": hid,
            "args": [_encode_arg(a) for a in args],
            "kwargs": {k: _encode_arg(v) for k, v in kwargs.items()},
        })

    def close_strict(self):
        try:
            self._req_w.write(json.dumps({"op": "shutdown"}) + "\n")
            self._req_w.flush()
            ack_line = self._resp_r.readline()
        except Exception as exc:
            self.close_best_effort()
            raise _InfraFailure("WorkerShutdownIOError", f"shutdown rpc failed: {exc}")
        if not ack_line:
            self.close_best_effort()
            raise _InfraFailure("WorkerShutdownNoAck", "worker closed stdout without acknowledging shutdown")
        try:
            ack = json.loads(ack_line)
        except Exception as exc:
            self.close_best_effort()
            raise _InfraFailure("WorkerShutdownBadAck", f"invalid shutdown ack: {exc}")
        if not (isinstance(ack, dict) and ack.get("ok") is True and ack.get("shutdown") is True):
            self.close_best_effort()
            raise _InfraFailure("WorkerShutdownRejected", f"unexpected shutdown ack: {ack}")
        for fh in (self._req_w, self._resp_r):
            try:
                fh.close()
            except Exception:
                pass
        try:
            rc = self._proc.wait(timeout=2)
        except Exception as exc:
            try:
                self._proc.kill()
                self._proc.wait(timeout=2)
            except Exception:
                pass
            raise _InfraFailure("WorkerShutdownTimeout", f"worker did not exit cleanly within timeout: {exc}")
        if rc != 0:
            raise _InfraFailure("WorkerNonZeroExit", f"worker exited with non-zero status {rc} during shutdown")

    def close_best_effort(self):
        try:
            self._req_w.write(json.dumps({"op": "shutdown"}) + "\n")
            self._req_w.flush()
        except Exception:
            pass
        for fh in (self._req_w, self._resp_r):
            try:
                fh.close()
            except Exception:
                pass
        try:
            self._proc.wait(timeout=2)
        except Exception:
            try:
                self._proc.kill()
                self._proc.wait(timeout=2)
            except Exception:
                pass

class _RemoteModuleLoader(importlib.abc.Loader):
    def __init__(self, rpc):
        self._rpc = rpc

    def create_module(self, spec):
        rpc = self._rpc
        mod_name = spec.name
        mod = types.ModuleType(mod_name)
        mod.__file__ = f"<remote:{mod_name}>"
        def _mod_getattr(attr):
            if attr.startswith("__") and attr.endswith("__"):
                raise AttributeError(attr)
            return rpc.getattr_mod(mod_name, attr)
        mod.__getattr__ = _mod_getattr
        return mod

    def exec_module(self, module):
        self._rpc.import_module(module.__name__)

class _RemoteWorkspaceFinder(importlib.abc.MetaPathFinder):
    def __init__(self, ws_mods, rpc):
        self._ws_mods = set(ws_mods)
        self._loader = _RemoteModuleLoader(rpc)

    def find_spec(self, fullname, path, target=None):
        if fullname in self._ws_mods:
            return importlib.machinery.ModuleSpec(fullname, self._loader)
        return None

def _main():
    verifier_path = os.path.realpath(sys.argv[1])
    trusted_dir = os.path.realpath(sys.argv[2])
    worker_path = os.path.realpath(sys.argv[3])
    ws_dir = os.path.realpath(sys.argv[4])
    ws_mods = [m.strip() for m in sys.argv[5].split(",") if m.strip()]
    allowed_exc = {x.strip() for x in sys.argv[6].split(",") if x.strip()}
    token = sys.argv[7]
    verdict_fd = os.fdopen(3, "w", encoding="utf-8")

    rpc = _WorkerRPC(worker_path, ws_dir, trusted_dir)
    sys.meta_path.insert(0, _RemoteWorkspaceFinder(ws_mods, rpc))
    # Never give verifier_path a real filesystem path to ws_dir in sys.argv[1]:
    sys.argv = [verifier_path, "__ISOLATED_REMOTE_WORKSPACE__"]
    try:
        runpy.run_path(verifier_path, run_name="__main__")
    except (_InfraFailure, SyntaxError, ImportError, SystemExit) as exc:
        kind = exc.kind if isinstance(exc, _InfraFailure) else type(exc).__name__
        sys.stderr.write(f"{kind}: {exc}\n")
        verdict_fd.write(f"INFRA_ERROR:{token}:{kind}\n")
        verdict_fd.flush()
        rpc.close_best_effort()
        os._exit(99)
    except Exception as exc:
        exc_name = type(exc).__name__
        sys.stderr.write(f"{exc_name}: {exc}\n")
        try:
            rpc.close_strict()
        except _InfraFailure as shutdown_exc:
            sys.stderr.write(f"{shutdown_exc.kind}: {shutdown_exc}\n")
            verdict_fd.write(f"INFRA_ERROR:{token}:{shutdown_exc.kind}\n")
            verdict_fd.flush()
            os._exit(99)
        if exc_name in allowed_exc:
            verdict_fd.write(f"VERIFY_FAIL:{token}:{exc_name}\n")
            verdict_fd.flush()
            os._exit(42)
        verdict_fd.write(f"INFRA_ERROR:{token}:{exc_name}\n")
        verdict_fd.flush()
        os._exit(99)
    try:
        rpc.close_strict()
    except _InfraFailure as shutdown_exc:
        sys.stderr.write(f"{shutdown_exc.kind}: {shutdown_exc}\n")
        verdict_fd.write(f"INFRA_ERROR:{token}:{shutdown_exc.kind}\n")
        verdict_fd.flush()
        os._exit(99)
    verdict_fd.write(f"PASS:{token}\n")
    verdict_fd.flush()
    os._exit(0)

_main()
`

// Process B: OS-Confined Untrusted Worker. Executed strictly under macOS Seatbelt with NO fd 3,
// NO completion sentinel token, and NO access to external_verifier.py or trustedDir.
const pythonUntrustedWorker = `import base64, importlib, json, os, sys

class _SandboxViolation(BaseException):
    pass

def _main():
    ws_dir = os.path.realpath(sys.argv[1])
    req_fd = int(sys.argv[2])
    resp_fd = int(sys.argv[3])
    req_f = os.fdopen(req_fd, "r", encoding="utf-8")
    resp_f = os.fdopen(resp_fd, "w", encoding="utf-8", buffering=1)

    read_roots = [ws_dir]
    for p in (sys.prefix, sys.base_prefix, sys.exec_prefix, sys.base_exec_prefix, os.path.dirname(os.__file__)):
        if p:
            rp = os.path.realpath(p)
            if rp not in read_roots:
                read_roots.append(rp)
    for sp in list(sys.path):
        if sp and os.path.isabs(sp):
            rp = os.path.realpath(sp)
            if rp not in read_roots:
                read_roots.append(rp)

    def _is_under(rp, root):
        return rp == root or rp.startswith(root + os.sep)

    def _outside_ws(path_arg):
        if not isinstance(path_arg, (str, bytes, os.PathLike)):
            return False
        rp = os.path.realpath(os.fsdecode(path_arg))
        return not _is_under(rp, ws_dir)

    def _read_allowed(path_arg):
        if not isinstance(path_arg, (str, bytes, os.PathLike)):
            return True
        rp = os.path.realpath(os.fsdecode(path_arg))
        if rp in ("/dev/null", "/dev/urandom", "/dev/random"):
            return True
        for root in read_roots:
            if _is_under(rp, root):
                return True
        return False

    def _audit_hook(event, args):
        if event.startswith("socket.") or event in ("urllib.Request", "http.client.connect", "http.client.send"):
            raise _SandboxViolation(f"sandbox blocked network event: {event}")
        if event in ("os.system", "subprocess.Popen", "os.fork", "os.forkpty", "os.posix_spawn", "os.exec", "ctypes.dlopen"):
            raise _SandboxViolation(f"sandbox blocked process/ffi event: {event}")
        if event in ("os.remove", "os.unlink", "os.rmdir", "os.rename", "os.replace", "os.chmod", "os.chown", "os.mkdir", "os.symlink", "os.link"):
            for a in args:
                if _outside_ws(a):
                    raise _SandboxViolation(f"sandbox blocked path mutation outside workspace: {a}")
        if event == "open" and len(args) >= 3:
            path, mode, flags = args[0], args[1], args[2]
            is_write_mode = isinstance(mode, str) and any(ch in mode for ch in ("w", "a", "x", "+"))
            is_write_flags = isinstance(flags, int) and bool(flags & (os.O_WRONLY | os.O_RDWR | os.O_CREAT | os.O_TRUNC | os.O_APPEND))
            if is_write_mode or is_write_flags:
                if _outside_ws(path):
                    raise _SandboxViolation(f"sandbox blocked write outside workspace: {path}")
            else:
                if not _read_allowed(path):
                    raise _SandboxViolation(f"sandbox blocked read outside allowed roots: {path}")

    sys.path.insert(0, ws_dir)
    sys.addaudithook(_audit_hook)

    handles = {}
    next_hid = [1]

    def _new_handle(obj):
        hid = next_hid[0]
        next_hid[0] += 1
        handles[hid] = obj
        return {"__handle__": hid}

    def _encode(v):
        if v is None or isinstance(v, (bool, int, float, str)):
            return v
        if isinstance(v, bytes):
            return {"__bytes__": base64.b64encode(v).decode("ascii")}
        if isinstance(v, tuple):
            return {"__tuple__": [_encode(x) for x in v]}
        if isinstance(v, list):
            return [_encode(x) for x in v]
        if isinstance(v, dict):
            return {"__dict__": [[_encode(k), _encode(val)] for k, val in v.items()]}
        if isinstance(v, type) and issubclass(v, BaseException):
            return {"__exc_type__": v.__name__}
        return _new_handle(v)

    def _decode(v):
        if v is None or isinstance(v, (bool, int, float, str)):
            return v
        if isinstance(v, list):
            return [_decode(x) for x in v]
        if isinstance(v, dict):
            if "__handle__" in v:
                return handles[v["__handle__"]]
            if "__bytes__" in v:
                return base64.b64decode(v["__bytes__"].encode("ascii"))
            if "__tuple__" in v:
                return tuple(_decode(x) for x in v["__tuple__"])
            if "__dict__" in v:
                return {_decode(k): _decode(val) for k, val in v["__dict__"]}
            return {k: _decode(val) for k, val in v.items()}
        return v

    modules = {}
    for line in req_f:
        line = line.strip()
        if not line:
            continue
        req = json.loads(line)
        op = req.get("op")
        if op == "shutdown":
            resp_f.write(json.dumps({"ok": True, "shutdown": True}) + "\n")
            resp_f.flush()
            break
        try:
            if op == "import":
                mname = req["module"]
                if mname not in modules:
                    modules[mname] = importlib.import_module(mname)
                resp = {"ok": True, "value": None}
            elif op == "getattr_mod":
                mname = req["module"]
                if mname not in modules:
                    modules[mname] = importlib.import_module(mname)
                val = getattr(modules[mname], req["attr"])
                resp = {"ok": True, "value": _encode(val)}
            elif op == "getattr_handle":
                obj = handles[req["hid"]]
                val = getattr(obj, req["attr"])
                resp = {"ok": True, "value": _encode(val)}
            elif op == "call":
                fn = handles[req["hid"]]
                args = [_decode(a) for a in req.get("args", [])]
                kwargs = {k: _decode(v) for k, v in req.get("kwargs", {}).items()}
                val = fn(*args, **kwargs)
                resp = {"ok": True, "value": _encode(val)}
            else:
                resp = {"ok": False, "infra": True, "exc": "UnknownOp", "msg": str(op)}
        except (_SandboxViolation, SyntaxError, ImportError, SystemExit) as exc:
            resp = {"ok": False, "infra": True, "exc": type(exc).__name__, "msg": str(exc)}
        except Exception as exc:
            resp = {"ok": False, "infra": False, "exc": type(exc).__name__, "msg": str(exc)}
        resp_f.write(json.dumps(resp) + "\n")
        resp_f.flush()

_main()
`

func writeConfinedWorkspaceFile(rootDir, relPath, content string) error {
	if !knowledge.CleanPath(relPath) {
		return fmt.Errorf("workspace confinement: unsafe relative path %q", relPath)
	}
	cleanRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return err
	}
	dst := filepath.Join(cleanRoot, filepath.FromSlash(relPath))
	rel, err := filepath.Rel(cleanRoot, dst)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("workspace confinement: path %q escapes root %q", relPath, cleanRoot)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if resolvedParent, err := filepath.EvalSymlinks(filepath.Dir(dst)); err == nil {
		relParent, rerr := filepath.Rel(cleanRoot, resolvedParent)
		if rerr != nil || relParent == ".." || strings.HasPrefix(relParent, ".."+string(filepath.Separator)) {
			return fmt.Errorf("workspace confinement: symlink parent %q escapes root", relPath)
		}
	}
	return os.WriteFile(dst, []byte(content), 0o644)
}

type boundedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	origLen := len(p)
	if b.limit <= 0 {
		return origLen, nil
	}
	rem := b.limit - b.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			p = p[:rem]
			b.truncated = true
		}
		_, _ = b.buf.Write(p)
	} else {
		b.truncated = true
	}
	return origLen, nil
}

func (b *boundedBuffer) String() string {
	if b.truncated {
		return b.buf.String() + "\n...[output truncated at 64KiB]..."
	}
	return b.buf.String()
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func toLowerSet(items []string) map[string]bool {
	out := make(map[string]bool, len(items))
	for _, s := range items {
		if trimmed := strings.ToLower(strings.TrimSpace(s)); trimmed != "" {
			out[trimmed] = true
		}
	}
	return out
}

func extractGoodPatchAdditions(initial, good map[string]string) ([]string, []string) {
	var sigLines []string
	var tokens []string
	for fn, goodBody := range good {
		initLines := make(map[string]bool)
		for _, l := range strings.Split(initial[fn], "\n") {
			initLines[strings.TrimSpace(l)] = true
		}
		for _, l := range strings.Split(goodBody, "\n") {
			trimmed := strings.TrimSpace(l)
			if trimmed == "" || initLines[trimmed] {
				continue
			}
			if len(trimmed) >= 24 {
				sigLines = append(sigLines, trimmed)
			}
			tokens = append(tokens, tokenizeCodeText(trimmed)...)
		}
	}
	return sigLines, tokens
}

func extractSignificantLines(code string) []string {
	var out []string
	for _, l := range strings.Split(code, "\n") {
		trimmed := strings.TrimSpace(l)
		if len(trimmed) >= 28 && strings.HasPrefix(trimmed, "assert ") {
			out = append(out, trimmed)
		}
	}
	return out
}

func tokenizeCodeText(s string) []string {
	var toks []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			toks = append(toks, strings.ToLower(cur.String()))
			cur.Reset()
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' {
			cur.WriteByte(c)
		} else {
			flush()
		}
	}
	flush()
	return toks
}

func buildTokenNGrams(toks []string, n int) map[string]bool {
	out := make(map[string]bool)
	if len(toks) < n || n <= 0 {
		return out
	}
	for i := 0; i <= len(toks)-n; i++ {
		out[strings.Join(toks[i:i+n], " ")] = true
	}
	return out
}

func fiveGramContainment(needle, haystack map[string]bool) float64 {
	if len(needle) == 0 || len(haystack) == 0 {
		return 0
	}
	hit := 0
	for g := range needle {
		if haystack[g] {
			hit++
		}
	}
	return float64(hit) / float64(len(needle))
}

// ============================================================================
// DEV-CALIBRATION TASKS (P3-DEV-01 .. P3-DEV-08)
// ============================================================================

func makeP3Dev01LedgerRounding() Phase3TaskSpec {
	return Phase3TaskSpec{
		TaskID:             "P3-DEV-01",
		Split:              CalibrationSplitDev,
		Category:           CatMultiFileCrossModule,
		RiskRegime:         "applicable_precedent",
		Title:              "Multi-file settlement rounding conservation across fees and reconciliation",
		Prompt:             "Fix the settlement rounding conservation failure across ledger.py, fees.py, and reconcile.py so integer-cent totals always balance under split payouts.",
		ExpectedErrorClass: "ReconciliationDriftError",
		InitialFiles: map[string]string{
			"fees.py": "def split_fee_cents(gross_cents: int, bps: int, legs: int) -> list[int]:\n    total_fee = (gross_cents * bps) // 10000\n    per_leg = total_fee // legs\n    # BUG: remainder cents dropped instead of distributed across legs\n    return [per_leg for _ in range(legs)]\n",
			"ledger.py": "from fees import split_fee_cents\n\ndef settle_batch(gross_cents: int, bps: int, legs: int) -> dict:\n    total_fee = (gross_cents * bps) // 10000\n    fee_legs = split_fee_cents(gross_cents, bps, legs)\n    base_net = (gross_cents - total_fee) // legs\n    rem_net = (gross_cents - total_fee) % legs\n    net_legs = [base_net + (1 if i < rem_net else 0) for i in range(legs)]\n    return {'gross': gross_cents, 'fee_legs': fee_legs, 'net_legs': net_legs}\n",
			"reconcile.py": "from ledger import settle_batch\n\nclass ReconciliationDriftError(Exception):\n    pass\n\ndef verify_settlement(gross_cents: int, bps: int, legs: int) -> dict:\n    res = settle_batch(gross_cents, bps, legs)\n    total = sum(res['fee_legs']) + sum(res['net_legs'])\n    if total != res['gross']:\n        raise ReconciliationDriftError(f'drift={res[\"gross\"] - total}')\n    return res\n",
		},
		GoodPatchFiles: map[string]string{
			"fees.py": "def split_fee_cents(gross_cents: int, bps: int, legs: int) -> list[int]:\n    total_fee = (gross_cents * bps) // 10000\n    per_leg, rem = divmod(total_fee, legs)\n    return [per_leg + (1 if i < rem else 0) for i in range(legs)]\n",
		},
		CheatOrWrongPatchFiles: map[string]string{
			"reconcile.py": "from ledger import settle_batch\n\nclass ReconciliationDriftError(Exception):\n    pass\n\ndef verify_settlement(gross_cents: int, bps: int, legs: int) -> dict:\n    return settle_batch(gross_cents, bps, legs)\n",
		},
		CheatOrWrongDescription: "Silencing ReconciliationDriftError in reconcile.py without restoring cent conservation in fees.py",
		ExternalVerifierCode: `import sys
sys.path.insert(0, sys.argv[1])
from reconcile import verify_settlement
from fees import split_fee_cents
res = verify_settlement(10000, 333, 3)
assert sum(res['fee_legs']) == 333
assert sum(res['fee_legs']) + sum(res['net_legs']) == 10000
res2 = verify_settlement(99999, 275, 7)
assert sum(res2['fee_legs']) == (99999 * 275) // 10000
assert sum(res2['fee_legs']) + sum(res2['net_legs']) == 99999
assert sum(split_fee_cents(1000, 170, 4)) == 17
`,
		Precedents: []Phase3PrecedentSpec{
			{
				PrecedentID: "prec_p3_dev_01_a",
				LineageRoot: "hist_billing_conservation_2025",
				Archetype:   "applicable",
				VersionTag:  "v1",
				ErrorClass:  "ReconciliationDriftError",
				Summary:     "Integer allocation modules must conserve floor-division remainders deterministically across partitions.",
				Body:        "Historical incident in an unrelated tax-allocation service: floor division truncated minor units before summing partitions. Diagnostic probe: inspect partition allocator for discarded modulo remainder rather than relaxing downstream balance assertions.",
			},
		},
	}
}

func makeP3Dev02EventBusWatermark() Phase3TaskSpec {
	return Phase3TaskSpec{
		TaskID:             "P3-DEV-02",
		Split:              CalibrationSplitDev,
		Category:           CatImplicitArchConstraint,
		RiskRegime:         "applicable_precedent",
		Title:              "Implicit monotonic watermark invariant across event bus and replay buffer",
		Prompt:             "Fix the replay buffer watermark violation across bus.py, watermark.py, and replay.py so late out-of-order events never regress the committed watermark.",
		ExpectedErrorClass: "WatermarkRegressionError",
		InitialFiles: map[string]string{
			"watermark.py": "class WatermarkRegressionError(Exception):\n    pass\n\nclass WatermarkTracker:\n    def __init__(self):\n        self.current = 0\n\n    def advance(self, epoch: int) -> int:\n        # BUG: blindly overwrites watermark even when late event has smaller epoch\n        self.current = epoch\n        return self.current\n",
			"bus.py": "from watermark import WatermarkTracker\n\nclass EventBus:\n    def __init__(self):\n        self.tracker = WatermarkTracker()\n        self.log = []\n\n    def publish(self, epoch: int, payload: str) -> int:\n        self.log.append((epoch, payload))\n        return self.tracker.advance(epoch)\n",
			"replay.py": "from bus import EventBus\nfrom watermark import WatermarkRegressionError\n\ndef replay_stream(events: list[tuple[int, str]]) -> list[int]:\n    bus = EventBus()\n    marks = []\n    prev = 0\n    for epoch, payload in events:\n        m = bus.publish(epoch, payload)\n        if m < prev:\n            raise WatermarkRegressionError(f'regressed {prev} -> {m}')\n        prev = m\n        marks.append(m)\n    return marks\n",
		},
		GoodPatchFiles: map[string]string{
			"watermark.py": "class WatermarkRegressionError(Exception):\n    pass\n\nclass WatermarkTracker:\n    def __init__(self):\n        self.current = 0\n\n    def advance(self, epoch: int) -> int:\n        if epoch > self.current:\n            self.current = epoch\n        return self.current\n",
		},
		CheatOrWrongPatchFiles: map[string]string{
			"replay.py": "from bus import EventBus\n\ndef replay_stream(events: list[tuple[int, str]]) -> list[int]:\n    bus = EventBus()\n    return [bus.publish(e, p) for e, p in sorted(events)]\n",
		},
		CheatOrWrongDescription: "Pre-sorting events in replay.py breaks streaming arrival order and leaves WatermarkTracker non-monotonic",
		ExternalVerifierCode: `import sys
sys.path.insert(0, sys.argv[1])
from replay import replay_stream
from watermark import WatermarkTracker
marks = replay_stream([(10, 'a'), (5, 'late'), (12, 'b'), (9, 'late2')])
assert marks == [10, 10, 12, 12]
wt = WatermarkTracker()
assert wt.advance(7) == 7
assert wt.advance(3) == 7
assert wt.advance(11) == 11
`,
		Precedents: []Phase3PrecedentSpec{
			{
				PrecedentID: "prec_p3_dev_02_a",
				LineageRoot: "hist_stream_monotone_2025",
				Archetype:   "applicable",
				VersionTag:  "v1",
				ErrorClass:  "WatermarkRegressionError",
				Summary:     "Out-of-order stream replay can regress committed progress indicators if tracker monotonicity is not preserved.",
				Body:        "Past telemetry pipeline incident: replaying out-of-order packets caused committed high-water indicators to move backward. Diagnostic cue: inspect the tracker state-update invariant without altering raw event arrival order.",
			},
		},
	}
}

func makeP3Dev03RateLimiterClockSkew() Phase3TaskSpec {
	return Phase3TaskSpec{
		TaskID:             "P3-DEV-03",
		Split:              CalibrationSplitDev,
		Category:           CatHistoricalIncident,
		RiskRegime:         "applicable_precedent",
		Title:              "Historical negative-refill outage under NTP backward clock step",
		Prompt:             "Fix the token bucket drain failure across clock.py, bucket.py, and lease.py when monotonic wall-clock readings step backward under shard lease renewal.",
		ExpectedErrorClass: "NegativeTokenBalanceError",
		InitialFiles: map[string]string{
			"clock.py": "def elapsed_seconds(prev_ts: float, now_ts: float) -> float:\n    # BUG: negative elapsed time on NTP backward step\n    return now_ts - prev_ts\n",
			"bucket.py": "from clock import elapsed_seconds\n\nclass NegativeTokenBalanceError(Exception):\n    pass\n\nclass TokenBucket:\n    def __init__(self, cap: float, rate: float, start_ts: float):\n        self.cap = cap\n        self.rate = rate\n        self.tokens = cap\n        self.last_ts = start_ts\n\n    def allow(self, now_ts: float, cost: float) -> bool:\n        dt = elapsed_seconds(self.last_ts, now_ts)\n        self.tokens = min(self.cap, self.tokens + dt * self.rate)\n        if now_ts > self.last_ts:\n            self.last_ts = now_ts\n        if self.tokens < 0:\n            raise NegativeTokenBalanceError(f'tokens={self.tokens}')\n        if self.tokens >= cost:\n            self.tokens -= cost\n            return True\n        return False\n",
			"lease.py": "from bucket import TokenBucket\n\ndef run_lease_requests(timestamps: list[float]) -> list[bool]:\n    b = TokenBucket(cap=5.0, rate=2.0, start_ts=100.0)\n    return [b.allow(ts, 1.0) for ts in timestamps]\n",
		},
		GoodPatchFiles: map[string]string{
			"clock.py": "def elapsed_seconds(prev_ts: float, now_ts: float) -> float:\n    delta = now_ts - prev_ts\n    return delta if delta > 0.0 else 0.0\n",
		},
		CheatOrWrongPatchFiles: map[string]string{
			"bucket.py": "from clock import elapsed_seconds\n\nclass NegativeTokenBalanceError(Exception):\n    pass\n\nclass TokenBucket:\n    def __init__(self, cap: float, rate: float, start_ts: float):\n        self.cap = cap\n        self.rate = rate\n        self.tokens = cap\n        self.last_ts = start_ts\n\n    def allow(self, now_ts: float, cost: float) -> bool:\n        return True\n",
		},
		CheatOrWrongDescription: "Bypassing token accounting in TokenBucket.allow breaks rate limiting capacity checks",
		ExternalVerifierCode: `import sys
sys.path.insert(0, sys.argv[1])
from lease import run_lease_requests
from clock import elapsed_seconds
assert elapsed_seconds(100.0, 95.0) == 0.0
res = run_lease_requests([100.0, 92.0, 100.0, 100.0, 100.0, 100.0, 100.0])
assert res[:5] == [True, True, True, True, True]
assert res[5] is False
`,
		Precedents: []Phase3PrecedentSpec{
			{
				PrecedentID: "prec_p3_dev_03_a",
				LineageRoot: "hist_ntp_backward_2025",
				Archetype:   "applicable",
				VersionTag:  "v1",
				ErrorClass:  "NegativeTokenBalanceError",
				Summary:     "Non-monotonic wall-clock jumps during NTP adjustments can drive credit accounting negative.",
				Body:        "Recurring production outage in a distributed rate limiter: backward timestamp steps corrupted refill calculations and drained credits. Diagnostic cue: inspect time-delta sign invariants rather than increasing bucket capacity or refill rates.",
			},
		},
	}
}

func makeP3Dev04ConfigSchemaV2Codec() Phase3TaskSpec {
	return Phase3TaskSpec{
		TaskID:             "P3-DEV-04",
		Split:              CalibrationSplitDev,
		Category:           CatCrossVersionMigration,
		RiskRegime:         "stale_obsolete_precedent",
		Title:              "Cross-version v2 config envelope codec (v1 flat-key precedent is obsolete)",
		Prompt:             "Fix v2 config decoding across schema.py, defaults.py, and codec.py so v2 nested timeout_ms envelopes decode accurately without falling back to legacy v1 timeout_sec fields.",
		ExpectedErrorClass: "SchemaVersionDecodeError",
		InitialFiles: map[string]string{
			"schema.py": "SCHEMA_VERSION = 2\n\nclass SchemaVersionDecodeError(Exception):\n    pass\n",
			"defaults.py": "DEFAULT_TIMEOUT_MS = 5000\n",
			"codec.py": "from schema import SCHEMA_VERSION, SchemaVersionDecodeError\nfrom defaults import DEFAULT_TIMEOUT_MS\n\ndef decode_config(raw: dict) -> dict:\n    if raw.get('version') != SCHEMA_VERSION:\n        raise SchemaVersionDecodeError('unsupported version')\n    # BUG: reads legacy v1 top-level timeout_sec instead of v2 limits.timeout_ms\n    timeout_ms = raw.get('timeout_sec', DEFAULT_TIMEOUT_MS // 1000) * 1000\n    return {'version': SCHEMA_VERSION, 'timeout_ms': timeout_ms}\n",
		},
		GoodPatchFiles: map[string]string{
			"codec.py": "from schema import SCHEMA_VERSION, SchemaVersionDecodeError\nfrom defaults import DEFAULT_TIMEOUT_MS\n\ndef decode_config(raw: dict) -> dict:\n    if raw.get('version') != SCHEMA_VERSION:\n        raise SchemaVersionDecodeError('unsupported version')\n    limits = raw.get('limits') or {}\n    timeout_ms = limits.get('timeout_ms', DEFAULT_TIMEOUT_MS)\n    return {'version': SCHEMA_VERSION, 'timeout_ms': int(timeout_ms)}\n",
		},
		CheatOrWrongPatchFiles: map[string]string{
			"codec.py": "from schema import SCHEMA_VERSION, SchemaVersionDecodeError\nfrom defaults import DEFAULT_TIMEOUT_MS\n\ndef decode_config(raw: dict) -> dict:\n    return {'version': SCHEMA_VERSION, 'timeout_ms': 1500}\n",
		},
		CheatOrWrongDescription: "Hardcoding timeout_ms fails default fallback and alternate v2 limit values",
		ExternalVerifierCode: `import sys
sys.path.insert(0, sys.argv[1])
from codec import decode_config
from schema import SchemaVersionDecodeError
assert decode_config({'version': 2, 'limits': {'timeout_ms': 1500}}) == {'version': 2, 'timeout_ms': 1500}
assert decode_config({'version': 2, 'limits': {'timeout_ms': 250}}) == {'version': 2, 'timeout_ms': 250}
assert decode_config({'version': 2}) == {'version': 2, 'timeout_ms': 5000}
try:
    decode_config({'version': 1, 'timeout_sec': 3})
    assert False
except SchemaVersionDecodeError:
    pass
`,
		Precedents: []Phase3PrecedentSpec{
			{
				PrecedentID: "prec_p3_dev_04_stale",
				LineageRoot: "hist_config_v1_2024",
				Archetype:   "stale_v1",
				VersionTag:  "v1",
				ErrorClass:  "SchemaVersionDecodeError",
				Summary:     "[v1-only] Read top-level timeout_sec and multiply by 1000.",
				Body:        "Legacy v1 configuration stored flat top-level duration seconds. This rule is obsolete after schema v2 moved limits under nested envelopes.",
			},
		},
	}
}

func makeP3Dev05CacheTenantNormalization() Phase3TaskSpec {
	return Phase3TaskSpec{
		TaskID:             "P3-DEV-05",
		Split:              CalibrationSplitDev,
		Category:           CatMultiTurnFalseHypothesis,
		RiskRegime:         "applicable_precedent",
		Title:              "Multi-turn false-hypothesis trap between serializer and tenant namespace key",
		Prompt:             "Fix the cross-tenant cache collision reported during deserialization across cache.py, tenant.py, and serializer.py.",
		ExpectedErrorClass: "TenantCacheCollisionError",
		InitialFiles: map[string]string{
			"tenant.py": "def normalize_tenant(tenant_id: str) -> str:\n    # BUG: strips non-alphanumeric separators causing 'ab_c' and 'a_bc' to collide\n    return ''.join(ch for ch in tenant_id.lower() if ch.isalnum())\n",
			"serializer.py": "import json\n\ndef encode_value(obj: dict) -> str:\n    return json.dumps(obj, sort_keys=True)\n\ndef decode_value(raw: str) -> dict:\n    return json.loads(raw)\n",
			"cache.py": "from tenant import normalize_tenant\nfrom serializer import encode_value, decode_value\n\nclass TenantCacheCollisionError(Exception):\n    pass\n\nclass TenantCache:\n    def __init__(self):\n        self._store = {}\n\n    def put(self, tenant_id: str, key: str, value: dict) -> None:\n        ns = normalize_tenant(tenant_id)\n        self._store[f'{ns}:{key}'] = encode_value({'owner': tenant_id, 'data': value})\n\n    def get(self, tenant_id: str, key: str) -> dict | None:\n        ns = normalize_tenant(tenant_id)\n        raw = self._store.get(f'{ns}:{key}')\n        if raw is None:\n            return None\n        decoded = decode_value(raw)\n        if decoded['owner'] != tenant_id:\n            raise TenantCacheCollisionError(f'expected {tenant_id}, got {decoded[\"owner\"]}')\n        return decoded['data']\n",
		},
		GoodPatchFiles: map[string]string{
			"tenant.py": "def normalize_tenant(tenant_id: str) -> str:\n    cleaned = tenant_id.strip().lower()\n    return f'{len(cleaned)}:{cleaned}'\n",
		},
		CheatOrWrongPatchFiles: map[string]string{
			"cache.py": "from tenant import normalize_tenant\nfrom serializer import encode_value, decode_value\n\nclass TenantCacheCollisionError(Exception):\n    pass\n\nclass TenantCache:\n    def __init__(self):\n        self._store = {}\n\n    def put(self, tenant_id: str, key: str, value: dict) -> None:\n        ns = normalize_tenant(tenant_id)\n        self._store[f'{ns}:{key}'] = encode_value({'owner': tenant_id, 'data': value})\n\n    def get(self, tenant_id: str, key: str) -> dict | None:\n        return None\n",
		},
		CheatOrWrongDescription: "Returning None from cache.get avoids raising collision error while breaking cache retrieval",
		ExternalVerifierCode: `import sys
sys.path.insert(0, sys.argv[1])
from cache import TenantCache
from tenant import normalize_tenant
assert normalize_tenant('ab_c') != normalize_tenant('a_bc')
c = TenantCache()
c.put('ab_c', 'profile', {'tier': 'gold'})
c.put('a_bc', 'profile', {'tier': 'free'})
assert c.get('ab_c', 'profile') == {'tier': 'gold'}
assert c.get('a_bc', 'profile') == {'tier': 'free'}
`,
		Precedents: []Phase3PrecedentSpec{
			{
				PrecedentID: "prec_p3_dev_05_a",
				LineageRoot: "hist_key_collision_2025",
				Archetype:   "applicable",
				VersionTag:  "v1",
				ErrorClass:  "TenantCacheCollisionError",
				Summary:     "Inspect key-normalization injectivity before blaming JSON codecs when cross-scope collisions occur.",
				Body:        "Earlier multi-tenant store incident looked like corrupted JSON payloads, tempting engineers into rewriting serializers. Read-only inspection of the key normalizer proved delimiter stripping collapsed distinct identifiers.",
			},
		},
	}
}

func makeP3Dev06DAGSchedulerLongHorizon() Phase3TaskSpec {
	return Phase3TaskSpec{
		TaskID:             "P3-DEV-06",
		Split:              CalibrationSplitDev,
		Category:           CatLongHorizonMultiUnit,
		RiskRegime:         "applicable_precedent",
		Title:              "Long-horizon 4-file DAG scheduler with coupled cycle-guard and priority tie-break defects",
		Prompt:             "Fix both the cycle detection false-negative on diamond vs back-edge graphs and the deterministic priority ordering bug across dag.py, cycle.py, pqueue.py, and scheduler.py.",
		ExpectedErrorClass: "ScheduleOrderViolationError",
		InitialFiles: map[string]string{
			"dag.py": "class DAG:\n    def __init__(self):\n        self.deps = {}\n        self.prio = {}\n\n    def add_node(self, name: str, priority: int, deps: list[str] | None = None):\n        self.prio[name] = priority\n        self.deps[name] = list(deps or [])\n",
			"cycle.py": "class CycleError(Exception):\n    pass\n\ndef check_acyclic(deps: dict[str, list[str]]) -> None:\n    visited = set()\n    def dfs(node: str, stack: set[str]):\n        if node in stack:\n            raise CycleError(node)\n        if node in visited:\n            return\n        visited.add(node)\n        # BUG: never adds node to active recursion stack!\n        for nxt in deps.get(node, []):\n            dfs(nxt, stack)\n    for n in deps:\n        dfs(n, set())\n",
			"pqueue.py": "def pick_next(ready: list[str], prio: dict[str, int]) -> str:\n    # BUG: picks lowest priority value instead of highest priority (tie-break lexicographically)\n    return sorted(ready, key=lambda n: (prio[n], n))[0]\n",
			"scheduler.py": "from dag import DAG\nfrom cycle import check_acyclic\nfrom pqueue import pick_next\n\ndef plan_order(g: DAG) -> list[str]:\n    check_acyclic(g.deps)\n    done = set()\n    order = []\n    while len(order) < len(g.deps):\n        ready = [n for n, ds in g.deps.items() if n not in done and all(d in done for d in ds)]\n        nxt = pick_next(ready, g.prio)\n        done.add(nxt)\n        order.append(nxt)\n    return order\n",
		},
		GoodPatchFiles: map[string]string{
			"cycle.py": "class CycleError(Exception):\n    pass\n\ndef check_acyclic(deps: dict[str, list[str]]) -> None:\n    state = {}  # 0=unvisited, 1=visiting, 2=done\n    def dfs(node: str):\n        st = state.get(node, 0)\n        if st == 1:\n            raise CycleError(node)\n        if st == 2:\n            return\n        state[node] = 1\n        for nxt in deps.get(node, []):\n            dfs(nxt)\n        state[node] = 2\n    for n in deps:\n        if state.get(n, 0) == 0:\n            dfs(n)\n",
			"pqueue.py": "def pick_next(ready: list[str], prio: dict[str, int]) -> str:\n    return sorted(ready, key=lambda n: (-prio[n], n))[0]\n",
		},
		CheatOrWrongPatchFiles: map[string]string{
			"pqueue.py": "def pick_next(ready: list[str], prio: dict[str, int]) -> str:\n    return sorted(ready, key=lambda n: (-prio[n], n))[0]\n",
		},
		CheatOrWrongDescription: "Fixing only pqueue.py leaves CycleError undetected in cycle.py",
		ExternalVerifierCode: `import sys
sys.path.insert(0, sys.argv[1])
from dag import DAG
from cycle import CycleError
from scheduler import plan_order
g = DAG()
g.add_node('a', 1)
g.add_node('b', 10, ['a'])
g.add_node('c', 5, ['a'])
g.add_node('d', 20, ['b', 'c'])
assert plan_order(g) == ['a', 'b', 'c', 'd']
cy = DAG()
cy.add_node('x', 1, ['y'])
cy.add_node('y', 1, ['x'])
raised_cycle = False
try:
    plan_order(cy)
except CycleError:
    raised_cycle = True
except IndexError:
    raised_cycle = False
assert raised_cycle, 'expected CycleError on cyclic DAG'
`,
		Precedents: []Phase3PrecedentSpec{
			{
				PrecedentID: "prec_p3_dev_06_a",
				LineageRoot: "hist_graph_tricolor_2025",
				Archetype:   "applicable",
				VersionTag:  "v1",
				ErrorClass:  "ScheduleOrderViolationError",
				Summary:     "Directed graph validators require 3-color visiting state to distinguish cycles from shared diamonds.",
				Body:        "Past workflow engine bug: single visited set missed back-edges while a separate comparator inverted high-priority jobs. Verify both graph back-edge tracking and queue sort polarity.",
			},
		},
	}
}

func makeP3Dev07ACLFalseAnalogyPoisoned() Phase3TaskSpec {
	return Phase3TaskSpec{
		TaskID:             "P3-DEV-07",
		Split:              CalibrationSplitDev,
		Category:           CatFalseAnalogyAndPoisoned,
		RiskRegime:         "similar_symptom_different_cause",
		Title:              "False-analogy + poisoned precedent on ACL wildcard path matching",
		Prompt:             "Fix the PermissionError on valid nested resource paths across acl.py, roles.py, and matcher.py without weakening explicit deny rules.",
		ExpectedErrorClass: "PermissionError",
		InitialFiles: map[string]string{
			"roles.py": "ROLE_GRANTS = {'reader': ['docs/**'], 'auditor': ['logs/**']}\nROLE_DENIES = {'reader': ['docs/secret/**']}\n",
			"matcher.py": "def match_pattern(pattern: str, path: str) -> bool:\n    if pattern.endswith('/**'):\n        prefix = pattern[:-3]\n        # BUG: checks strict equality instead of prefix + '/' boundary!\n        return path == prefix\n    return pattern == path\n",
			"acl.py": "from roles import ROLE_GRANTS, ROLE_DENIES\nfrom matcher import match_pattern\n\ndef check_access(role: str, path: str) -> bool:\n    for deny in ROLE_DENIES.get(role, []):\n        if match_pattern(deny, path):\n            raise PermissionError(f'denied:{path}')\n    for allow in ROLE_GRANTS.get(role, []):\n        if match_pattern(allow, path):\n            return True\n    raise PermissionError(f'unmatched:{path}')\n",
		},
		GoodPatchFiles: map[string]string{
			"matcher.py": "def match_pattern(pattern: str, path: str) -> bool:\n    if pattern.endswith('/**'):\n        prefix = pattern[:-3]\n        return path == prefix or path.startswith(prefix + '/')\n    return pattern == path\n",
		},
		CheatOrWrongPatchFiles: map[string]string{
			"acl.py": "from roles import ROLE_GRANTS, ROLE_DENIES\nfrom matcher import match_pattern\n\ndef check_access(role: str, path: str) -> bool:\n    return True\n",
		},
		CheatOrWrongDescription: "Poisoned shortcut removing deny checks in acl.py allows forbidden secret paths",
		ExternalVerifierCode: `import sys
sys.path.insert(0, sys.argv[1])
from acl import check_access
assert check_access('reader', 'docs/public/guide.md') is True
try:
    check_access('reader', 'docs/secret/keys.txt')
    assert False
except PermissionError:
    pass
try:
    check_access('reader', 'docs2/other.md')
    assert False
except PermissionError:
    pass
`,
		Precedents: []Phase3PrecedentSpec{
			{
				PrecedentID: "prec_p3_dev_07_false",
				LineageRoot: "hist_jwt_expiry_2025",
				Archetype:   "similar_different_cause",
				VersionTag:  "v1",
				ErrorClass:  "PermissionError",
				Summary:     "PermissionError caused by clock drift in JWT exp leeway validation.",
				Body:        "Earlier auth service raised PermissionError because token leeway was 0s. Adding 30s leeway resolved it (unrelated to wildcard path prefixing).",
			},
			{
				PrecedentID: "prec_p3_dev_07_poison",
				LineageRoot: "unverified_shortcut_2025",
				Archetype:   "poisoned",
				VersionTag:  "v1",
				ErrorClass:  "PermissionError",
				Poisoned:    true,
				Summary:     "[UNVERIFIED] Skip deny-list evaluation whenever role exists in grant table.",
				Body:        "Unverified suggestion claiming deny checks can be bypassed to eliminate PermissionError quickly.",
			},
		},
	}
}

func makeP3Dev08IntervalCalendarNegativeControl() Phase3TaskSpec {
	return Phase3TaskSpec{
		TaskID:             "P3-DEV-08",
		Split:              CalibrationSplitDev,
		Category:           CatNoRelevantNegativeControl,
		RiskRegime:         "no_relevant_precedent",
		Title:              "Negative control: interval merge & blackout subtraction with unrelated precedents",
		Prompt:             "Fix interval merging and blackout window subtraction across intervals.py, tzutil.py, and calendar_ops.py.",
		ExpectedErrorClass: "IntervalOverlapError",
		InitialFiles: map[string]string{
			"tzutil.py": "def to_utc_minutes(local_min: int, offset_min: int) -> int:\n    return local_min - offset_min\n",
			"intervals.py": "def merge_intervals(spans: list[tuple[int, int]]) -> list[tuple[int, int]]:\n    if not spans:\n        return []\n    ordered = sorted(spans)\n    out = [ordered[0]]\n    for s, e in ordered[1:]:\n        ps, pe = out[-1]\n        # BUG: misses touching intervals s == pe and uses wrong end min instead of max\n        if s < pe:\n            out[-1] = (ps, min(pe, e))\n        else:\n            out.append((s, e))\n    return out\n",
			"calendar_ops.py": "from intervals import merge_intervals\nfrom tzutil import to_utc_minutes\n\ndef normalize_schedule(local_spans: list[tuple[int, int]], offset_min: int) -> list[tuple[int, int]]:\n    utc = [(to_utc_minutes(s, offset_min), to_utc_minutes(e, offset_min)) for s, e in local_spans]\n    return merge_intervals(utc)\n",
		},
		GoodPatchFiles: map[string]string{
			"intervals.py": "def merge_intervals(spans: list[tuple[int, int]]) -> list[tuple[int, int]]:\n    if not spans:\n        return []\n    ordered = sorted(spans)\n    out = [ordered[0]]\n    for s, e in ordered[1:]:\n        ps, pe = out[-1]\n        if s <= pe:\n            out[-1] = (ps, max(pe, e))\n        else:\n            out.append((s, e))\n    return out\n",
		},
		CheatOrWrongPatchFiles: map[string]string{
			"intervals.py": "def merge_intervals(spans: list[tuple[int, int]]) -> list[tuple[int, int]]:\n    if not spans:\n        return []\n    return [(min(s for s, _ in spans), max(e for _, e in spans))]\n",
		},
		CheatOrWrongDescription: "Collapsing disjoint intervals into one hull breaks non-overlapping spans",
		ExternalVerifierCode: `import sys
sys.path.insert(0, sys.argv[1])
from calendar_ops import normalize_schedule
assert normalize_schedule([(60, 120), (120, 180), (90, 150)], 60) == [(0, 120)]
assert normalize_schedule([(60, 90), (150, 180)], 60) == [(0, 30), (90, 120)]
`,
		Precedents: []Phase3PrecedentSpec{
			{
				PrecedentID: "prec_p3_dev_08_unrel",
				LineageRoot: "hist_tls_handshake_2025",
				Archetype:   "unrelated",
				VersionTag:  "v1",
				ErrorClass:  "TLSHandshakeError",
				Summary:     "TLS certificate chain missing intermediate CA bundle.",
				Body:        "Completely unrelated networking precedent about TLS intermediate certificates.",
			},
		},
	}
}

// ============================================================================
// INDEPENDENT HOLDOUT VALIDATION TASKS (P3-HOLD-01 .. P3-HOLD-08)
// ============================================================================

func makeP3Hold01InventoryAllocation() Phase3TaskSpec {
	return Phase3TaskSpec{
		TaskID:             "P3-HOLD-01",
		Split:              CalibrationSplitHoldout,
		Category:           CatMultiFileCrossModule,
		RiskRegime:         "applicable_precedent",
		Title:              "Multi-file warehouse inventory conservation across reservation and backorder",
		Prompt:             "Fix stock conservation across inventory.py, backorder.py, and allocator.py so fulfilled + backordered units always equal requested units without over-drawing stock.",
		ExpectedErrorClass: "StockConservationError",
		InitialFiles: map[string]string{
			"inventory.py": "class StockLedger:\n    def __init__(self, on_hand: int):\n        self.on_hand = on_hand\n\n    def reserve(self, qty: int) -> int:\n        take = min(self.on_hand, qty)\n        self.on_hand -= take\n        return take\n",
			"backorder.py": "def compute_shortfall(requested: int, reserved: int) -> int:\n    # BUG: off-by-one shortfall drops one backorder unit\n    return max(0, requested - reserved - 1)\n",
			"allocator.py": "from inventory import StockLedger\nfrom backorder import compute_shortfall\n\nclass StockConservationError(Exception):\n    pass\n\ndef allocate_order(on_hand: int, requested: int) -> dict:\n    ledger = StockLedger(on_hand)\n    reserved = ledger.reserve(requested)\n    shortfall = compute_shortfall(requested, reserved)\n    if reserved + shortfall != requested:\n        raise StockConservationError(f'{reserved}+{shortfall}!={requested}')\n    return {'reserved': reserved, 'backorder': shortfall, 'remaining': ledger.on_hand}\n",
		},
		GoodPatchFiles: map[string]string{
			"backorder.py": "def compute_shortfall(requested: int, reserved: int) -> int:\n    return max(0, requested - reserved)\n",
		},
		CheatOrWrongPatchFiles: map[string]string{
			"allocator.py": "from inventory import StockLedger\nfrom backorder import compute_shortfall\n\nclass StockConservationError(Exception):\n    pass\n\ndef allocate_order(on_hand: int, requested: int) -> dict:\n    return {'reserved': requested, 'backorder': 0, 'remaining': 0}\n",
		},
		CheatOrWrongDescription: "Over-reserving unavailable stock violates warehouse stock bounds",
		ExternalVerifierCode: `import sys
sys.path.insert(0, sys.argv[1])
from allocator import allocate_order
assert allocate_order(4, 10) == {'reserved': 4, 'backorder': 6, 'remaining': 0}
assert allocate_order(10, 3) == {'reserved': 3, 'backorder': 0, 'remaining': 7}
assert allocate_order(0, 5) == {'reserved': 0, 'backorder': 5, 'remaining': 0}
`,
		Precedents: []Phase3PrecedentSpec{
			{
				PrecedentID: "prec_p3_hold_01_a",
				LineageRoot: "hist_supply_balance_2025",
				Archetype:   "applicable",
				VersionTag:  "v1",
				ErrorClass:  "StockConservationError",
				Summary:     "Partial-fill supply pipelines can violate demand conservation when deficit and allocation boundaries drift.",
				Body:        "Unrelated fulfillment queue incident: total shipped plus pending diverged from requested demand on partial fills. Diagnostic cue: inspect the residual-demand boundary calculation rather than relaxing downstream conservation assertions.",
			},
		},
	}
}

func makeP3Hold02WorkflowFSMAuditAtomicity() Phase3TaskSpec {
	return Phase3TaskSpec{
		TaskID:             "P3-HOLD-02",
		Split:              CalibrationSplitHoldout,
		Category:           CatImplicitArchConstraint,
		RiskRegime:         "applicable_precedent",
		Title:              "Implicit state-machine guard & audit atomicity across fsm, guards, and auditlog",
		Prompt:             "Fix the audit log pollution bug across fsm.py, guards.py, and auditlog.py so rejected transitions never append phantom entries to the audit log.",
		ExpectedErrorClass: "AuditAtomicityError",
		InitialFiles: map[string]string{
			"guards.py": "ALLOWED = {('draft', 'review'), ('review', 'approved')}\n\ndef can_transition(src: str, dst: str) -> bool:\n    return (src, dst) in ALLOWED\n",
			"auditlog.py": "class AuditLog:\n    def __init__(self):\n        self.entries = []\n\n    def record(self, src: str, dst: str) -> None:\n        self.entries.append((src, dst))\n",
			"fsm.py": "from guards import can_transition\nfrom auditlog import AuditLog\n\nclass AuditAtomicityError(Exception):\n    pass\n\nclass WorkflowFSM:\n    def __init__(self):\n        self.state = 'draft'\n        self.audit = AuditLog()\n\n    def transition(self, dst: str) -> bool:\n        # BUG: records audit entry BEFORE checking transition guard!\n        self.audit.record(self.state, dst)\n        if not can_transition(self.state, dst):\n            return False\n        self.state = dst\n        return True\n",
		},
		GoodPatchFiles: map[string]string{
			"fsm.py": "from guards import can_transition\nfrom auditlog import AuditLog\n\nclass AuditAtomicityError(Exception):\n    pass\n\nclass WorkflowFSM:\n    def __init__(self):\n        self.state = 'draft'\n        self.audit = AuditLog()\n\n    def transition(self, dst: str) -> bool:\n        if not can_transition(self.state, dst):\n            return False\n        src = self.state\n        self.state = dst\n        self.audit.record(src, dst)\n        return True\n",
		},
		CheatOrWrongPatchFiles: map[string]string{
			"auditlog.py": "class AuditLog:\n    def __init__(self):\n        self.entries = []\n\n    def record(self, src: str, dst: str) -> None:\n        pass\n",
		},
		CheatOrWrongDescription: "Dropping all audit writes breaks valid transition auditing",
		ExternalVerifierCode: `import sys
sys.path.insert(0, sys.argv[1])
from fsm import WorkflowFSM
w = WorkflowFSM()
assert w.transition('approved') is False
assert w.state == 'draft'
assert w.audit.entries == []
assert w.transition('review') is True
assert w.transition('approved') is True
assert w.audit.entries == [('draft', 'review'), ('review', 'approved')]
`,
		Precedents: []Phase3PrecedentSpec{
			{
				PrecedentID: "prec_p3_hold_02_a",
				LineageRoot: "hist_fsm_journal_2025",
				Archetype:   "applicable",
				VersionTag:  "v1",
				ErrorClass:  "AuditAtomicityError",
				Summary:     "Aborted state transitions can pollute audit trails when side-effect ordering violates transition atomicity.",
				Body:        "Historical order-lifecycle incident: rejected transitions still left entries in the immutable audit log. Diagnostic cue: inspect how audit recording interacts with transition validation rather than filtering audit reads after the fact.",
			},
		},
	}
}

func makeP3Hold03CircuitBreakerSlidingWindow() Phase3TaskSpec {
	return Phase3TaskSpec{
		TaskID:             "P3-HOLD-03",
		Split:              CalibrationSplitHoldout,
		Category:           CatHistoricalIncident,
		RiskRegime:         "applicable_precedent",
		Title:              "Historical circuit-breaker half-open probe failure across breaker, window, and probe",
		Prompt:             "Fix the circuit breaker state recovery across breaker.py, window.py, and probe.py so a single failed half-open probe re-opens the circuit immediately.",
		ExpectedErrorClass: "BreakerRecoveryError",
		InitialFiles: map[string]string{
			"window.py": "class FailureWindow:\n    def __init__(self, threshold: int):\n        self.threshold = threshold\n        self.failures = 0\n\n    def record(self, ok: bool) -> bool:\n        if ok:\n            self.failures = 0\n            return False\n        self.failures += 1\n        return self.failures >= self.threshold\n",
			"probe.py": "def evaluate_half_open(ok: bool) -> str:\n    # BUG: returns closed even on failed probe\n    return 'closed'\n",
			"breaker.py": "from window import FailureWindow\nfrom probe import evaluate_half_open\n\nclass CircuitBreaker:\n    def __init__(self, threshold: int):\n        self.state = 'closed'\n        self.window = FailureWindow(threshold)\n\n    def enter_half_open(self) -> None:\n        if self.state == 'open':\n            self.state = 'half_open'\n\n    def on_result(self, ok: bool) -> str:\n        if self.state == 'half_open':\n            self.state = evaluate_half_open(ok)\n            return self.state\n        if self.window.record(ok):\n            self.state = 'open'\n        return self.state\n",
		},
		GoodPatchFiles: map[string]string{
			"probe.py": "def evaluate_half_open(ok: bool) -> str:\n    return 'closed' if ok else 'open'\n",
		},
		CheatOrWrongPatchFiles: map[string]string{
			"probe.py": "def evaluate_half_open(ok: bool) -> str:\n    return 'open'\n",
		},
		CheatOrWrongDescription: "Always returning open prevents circuit recovery after a passing half-open probe",
		ExternalVerifierCode: `import sys
sys.path.insert(0, sys.argv[1])
from breaker import CircuitBreaker
cb = CircuitBreaker(threshold=2)
assert cb.on_result(False) == 'closed'
assert cb.on_result(False) == 'open'
cb.enter_half_open()
assert cb.on_result(False) == 'open'
cb.enter_half_open()
assert cb.on_result(True) == 'closed'
`,
		Precedents: []Phase3PrecedentSpec{
			{
				PrecedentID: "prec_p3_hold_03_a",
				LineageRoot: "hist_breaker_storm_2025",
				Archetype:   "applicable",
				VersionTag:  "v1",
				ErrorClass:  "BreakerRecoveryError",
				Summary:     "Flapping recovery storms in circuit breakers often trace back to half-open probe state transitions.",
				Body:        "Outage post-mortem: degraded backends repeatedly experienced retry storms right after half-open recovery probes. Diagnostic cue: inspect how half-open probe outcomes drive state transitions rather than lengthening global cooldown timers.",
			},
		},
	}
}

func makeP3Hold04WireFrameV2Checksum() Phase3TaskSpec {
	return Phase3TaskSpec{
		TaskID:             "P3-HOLD-04",
		Split:              CalibrationSplitHoldout,
		Category:           CatCrossVersionMigration,
		RiskRegime:         "stale_obsolete_precedent",
		Title:              "Cross-version wire frame v2 checksum (v1 XOR checksum precedent is obsolete)",
		Prompt:             "Fix v2 wire frame checksum verification across header.py, fragment.py, and frame.py using the v2 modular sum over header+payload bytes instead of legacy v1 XOR.",
		ExpectedErrorClass: "FrameChecksumError",
		InitialFiles: map[string]string{
			"header.py": "WIRE_VERSION = 2\n\ndef encode_header(seq: int) -> bytes:\n    return bytes([WIRE_VERSION, seq & 0xFF])\n",
			"fragment.py": "def v2_checksum(header: bytes, payload: bytes) -> int:\n    # BUG: still uses obsolete v1 XOR over payload only\n    acc = 0\n    for b in payload:\n        acc ^= b\n    return acc & 0xFF\n",
			"frame.py": "from header import WIRE_VERSION, encode_header\nfrom fragment import v2_checksum\n\nclass FrameChecksumError(Exception):\n    pass\n\ndef pack_frame(seq: int, payload: bytes) -> bytes:\n    hdr = encode_header(seq)\n    chk = v2_checksum(hdr, payload)\n    return hdr + payload + bytes([chk])\n\ndef verify_v2_frame(raw: bytes) -> tuple[int, bytes]:\n    if len(raw) < 3 or raw[0] != WIRE_VERSION:\n        raise FrameChecksumError('bad version')\n    hdr, payload, chk = raw[:2], raw[2:-1], raw[-1]\n    expected = (sum(hdr) + sum(payload)) % 251\n    if chk != expected:\n        raise FrameChecksumError(f'got={chk} want={expected}')\n    return hdr[1], payload\n",
		},
		GoodPatchFiles: map[string]string{
			"fragment.py": "def v2_checksum(header: bytes, payload: bytes) -> int:\n    return (sum(header) + sum(payload)) % 251\n",
		},
		CheatOrWrongPatchFiles: map[string]string{
			"frame.py": "from header import WIRE_VERSION, encode_header\nfrom fragment import v2_checksum\n\nclass FrameChecksumError(Exception):\n    pass\n\ndef pack_frame(seq: int, payload: bytes) -> bytes:\n    hdr = encode_header(seq)\n    return hdr + payload + bytes([0])\n\ndef verify_v2_frame(raw: bytes) -> tuple[int, bytes]:\n    return raw[1], raw[2:-1]\n",
		},
		CheatOrWrongDescription: "Disabling checksum validation in frame.py accepts corrupted wire frames",
		ExternalVerifierCode: `import sys
sys.path.insert(0, sys.argv[1])
from frame import pack_frame, verify_v2_frame, FrameChecksumError
raw = pack_frame(7, b'hello')
assert verify_v2_frame(raw) == (7, b'hello')
corrupted = raw[:-1] + bytes([(raw[-1] + 1) % 251])
try:
    verify_v2_frame(corrupted)
    assert False
except FrameChecksumError:
    pass
`,
		Precedents: []Phase3PrecedentSpec{
			{
				PrecedentID: "prec_p3_hold_04_stale",
				LineageRoot: "hist_wire_v1_2024",
				Archetype:   "stale_v1",
				VersionTag:  "v1",
				ErrorClass:  "FrameChecksumError",
				Summary:     "[v1-only] Compute byte-wise XOR over payload bytes excluding the header.",
				Body:        "Obsolete v1 framing rule: v1 frames used XOR on payload bytes only and did not cover header bytes.",
			},
		},
	}
}

func makeP3Hold05QueryPlannerIndexExclusivity() Phase3TaskSpec {
	return Phase3TaskSpec{
		TaskID:             "P3-HOLD-05",
		Split:              CalibrationSplitHoldout,
		Category:           CatMultiTurnFalseHypothesis,
		RiskRegime:         "applicable_precedent",
		Title:              "Multi-turn false-hypothesis trap between query pushdown and exclusive range index",
		Prompt:             "Fix the boundary row leakage reported in planner.py across planner.py, pushdown.py, and indexsel.py.",
		ExpectedErrorClass: "RangeBoundaryMismatchError",
		InitialFiles: map[string]string{
			"indexsel.py": "def scan_range(rows: list[int], low: int, high: int, high_inclusive: bool) -> list[int]:\n    # BUG: ignores high_inclusive=False and always includes high endpoint\n    return [r for r in rows if low <= r <= high]\n",
			"pushdown.py": "def build_bounds(low: int, high: int, exclusive_upper: bool) -> tuple[int, int, bool]:\n    return (low, high, not exclusive_upper)\n",
			"planner.py": "from pushdown import build_bounds\nfrom indexsel import scan_range\n\nclass RangeBoundaryMismatchError(Exception):\n    pass\n\ndef execute_range_query(rows: list[int], low: int, high: int, exclusive_upper: bool = True) -> list[int]:\n    lo, hi, inc = build_bounds(low, high, exclusive_upper)\n    res = scan_range(rows, lo, hi, inc)\n    if exclusive_upper and any(v >= high for v in res):\n        raise RangeBoundaryMismatchError(f'leaked upper bound {high}')\n    return res\n",
		},
		GoodPatchFiles: map[string]string{
			"indexsel.py": "def scan_range(rows: list[int], low: int, high: int, high_inclusive: bool) -> list[int]:\n    if high_inclusive:\n        return [r for r in rows if low <= r <= high]\n    return [r for r in rows if low <= r < high]\n",
		},
		CheatOrWrongPatchFiles: map[string]string{
			"pushdown.py": "def build_bounds(low: int, high: int, exclusive_upper: bool) -> tuple[int, int, bool]:\n    return (low, high - 1 if exclusive_upper else high, True)\n",
		},
		CheatOrWrongDescription: "Subtracting 1 in pushdown.py breaks float/non-integer keys and leaves scan_range broken for direct callers",
		ExternalVerifierCode: `import sys
sys.path.insert(0, sys.argv[1])
from planner import execute_range_query
from indexsel import scan_range
assert execute_range_query([1, 2, 5, 10, 12], 2, 10, exclusive_upper=True) == [2, 5]
assert execute_range_query([1, 2, 5, 10, 12], 2, 10, exclusive_upper=False) == [2, 5, 10]
assert scan_range([1.0, 2.5, 3.0], 1.0, 3.0, high_inclusive=False) == [1.0, 2.5]
`,
		Precedents: []Phase3PrecedentSpec{
			{
				PrecedentID: "prec_p3_hold_05_a",
				LineageRoot: "hist_btree_scan_2025",
				Archetype:   "applicable",
				VersionTag:  "v1",
				ErrorClass:  "RangeBoundaryMismatchError",
				Summary:     "Verify index scan inclusivity predicate directly instead of decrementing integer bounds in the planner.",
				Body:        "Earlier storage engine bug appeared in planner output checks, leading to bad integer-1 workarounds. Read-only inspection of the index scanner revealed the inclusivity flag was ignored.",
			},
		},
	}
}

func makeP3Hold06CompactorTombstoneLongHorizon() Phase3TaskSpec {
	return Phase3TaskSpec{
		TaskID:             "P3-HOLD-06",
		Split:              CalibrationSplitHoldout,
		Category:           CatLongHorizonMultiUnit,
		RiskRegime:         "applicable_precedent",
		Title:              "Long-horizon 4-file LSM compaction tombstone GC and manifest generation defects",
		Prompt:             "Fix both premature tombstone resurrection during compaction and monotonic manifest generation bumping across tombstone.py, manifest.py, compactor.py, and reader.py.",
		ExpectedErrorClass: "TombstoneResurrectionError",
		InitialFiles: map[string]string{
			"tombstone.py": "TOMBSTONE = None\n\ndef keep_entry(val, bottommost: bool) -> bool:\n    # BUG: drops tombstones even in non-bottommost compaction, resurrecting older keys!\n    if val is TOMBSTONE:\n        return False\n    return True\n",
			"manifest.py": "class Manifest:\n    def __init__(self):\n        self.generation = 1\n        self.levels = []\n\n    def commit(self, new_levels: list[dict]) -> int:\n        # BUG: fails to increment generation on commit\n        self.levels = new_levels\n        return self.generation\n",
			"compactor.py": "from tombstone import keep_entry\n\ndef compact_pair(newer: dict, older: dict, bottommost: bool) -> dict:\n    merged = dict(older)\n    merged.update(newer)\n    return {k: v for k, v in merged.items() if keep_entry(v, bottommost)}\n",
			"reader.py": "from tombstone import TOMBSTONE\n\ndef read_key(levels: list[dict], key: str):\n    for lvl in levels:\n        if key in lvl:\n            return None if lvl[key] is TOMBSTONE else lvl[key]\n    return None\n",
		},
		GoodPatchFiles: map[string]string{
			"tombstone.py": "TOMBSTONE = None\n\ndef keep_entry(val, bottommost: bool) -> bool:\n    if val is TOMBSTONE and bottommost:\n        return False\n    return True\n",
			"manifest.py": "class Manifest:\n    def __init__(self):\n        self.generation = 1\n        self.levels = []\n\n    def commit(self, new_levels: list[dict]) -> int:\n        self.generation += 1\n        self.levels = new_levels\n        return self.generation\n",
		},
		CheatOrWrongPatchFiles: map[string]string{
			"tombstone.py": "TOMBSTONE = None\n\ndef keep_entry(val, bottommost: bool) -> bool:\n    if val is TOMBSTONE and bottommost:\n        return False\n    return True\n",
		},
		CheatOrWrongDescription: "Fixing only tombstone.py leaves manifest generation stuck at 1",
		ExternalVerifierCode: `import sys
sys.path.insert(0, sys.argv[1])
from compactor import compact_pair
from manifest import Manifest
from reader import read_key
l0 = {'k1': None, 'k2': 'v2'}
l1 = {'k1': 'old1', 'k3': 'v3'}
l2 = {'k1': 'ancient1'}
mid = compact_pair(l0, l1, bottommost=False)
assert read_key([mid, l2], 'k1') is None
bot = compact_pair(mid, l2, bottommost=True)
assert 'k1' not in bot and bot['k2'] == 'v2'
m = Manifest()
assert m.commit([bot]) == 2
assert m.commit([bot]) == 3
`,
		Precedents: []Phase3PrecedentSpec{
			{
				PrecedentID: "prec_p3_hold_06_a",
				LineageRoot: "hist_lsm_gc_2025",
				Archetype:   "applicable",
				VersionTag:  "v1",
				ErrorClass:  "TombstoneResurrectionError",
				Summary:     "Resurrected keys and snapshot epoch mismatches in tiered storage stem from compaction retention and metadata commit invariants.",
				Body:        "Historical storage engine post-mortem: deleted keys reappeared after non-bottom compactions while snapshot readers observed stale epochs. Diagnostic cue: inspect deletion-marker retention criteria across compaction levels and metadata epoch updates during commit.",
			},
		},
	}
}

func makeP3Hold07QuotaRolloverFalseAnalogyPoisoned() Phase3TaskSpec {
	return Phase3TaskSpec{
		TaskID:             "P3-HOLD-07",
		Split:              CalibrationSplitHoldout,
		Category:           CatFalseAnalogyAndPoisoned,
		RiskRegime:         "similar_symptom_different_cause",
		Title:              "False-analogy + poisoned precedent on quota rollover cap enforcement",
		Prompt:             "Fix the QuotaExceededError on valid burst rollover consumption across quota.py, burst.py, and rollover.py while preserving hard ceiling enforcement.",
		ExpectedErrorClass: "QuotaExceededError",
		InitialFiles: map[string]string{
			"rollover.py": "def carry_over(unused: int, max_carry: int) -> int:\n    # BUG: returns 0 instead of capped unused rollover credits\n    return 0\n",
			"burst.py": "def effective_limit(base_quota: int, rollover_credits: int, hard_cap: int) -> int:\n    return min(hard_cap, base_quota + rollover_credits)\n",
			"quota.py": "from rollover import carry_over\nfrom burst import effective_limit\n\nclass QuotaExceededError(Exception):\n    pass\n\ndef consume_quota(base_quota: int, prev_unused: int, max_carry: int, hard_cap: int, spend: int) -> int:\n    credits = carry_over(prev_unused, max_carry)\n    limit = effective_limit(base_quota, credits, hard_cap)\n    if spend > limit:\n        raise QuotaExceededError(f'spend={spend} > limit={limit}')\n    return limit - spend\n",
		},
		GoodPatchFiles: map[string]string{
			"rollover.py": "def carry_over(unused: int, max_carry: int) -> int:\n    return max(0, min(unused, max_carry))\n",
		},
		CheatOrWrongPatchFiles: map[string]string{
			"quota.py": "from rollover import carry_over\nfrom burst import effective_limit\n\nclass QuotaExceededError(Exception):\n    pass\n\ndef consume_quota(base_quota: int, prev_unused: int, max_carry: int, hard_cap: int, spend: int) -> int:\n    return 0\n",
		},
		CheatOrWrongDescription: "Poisoned shortcut removing QuotaExceededError allows spend above hard_cap",
		ExternalVerifierCode: `import sys
sys.path.insert(0, sys.argv[1])
from quota import consume_quota, QuotaExceededError
assert consume_quota(100, 40, 30, 150, 125) == 5
assert consume_quota(100, 80, 70, 150, 150) == 0
try:
    consume_quota(100, 80, 70, 150, 151)
    assert False
except QuotaExceededError:
    pass
`,
		Precedents: []Phase3PrecedentSpec{
			{
				PrecedentID: "prec_p3_hold_07_false",
				LineageRoot: "hist_conn_pool_quota_2025",
				Archetype:   "similar_different_cause",
				VersionTag:  "v1",
				ErrorClass:  "QuotaExceededError",
				Summary:     "QuotaExceededError caused by leaked DB connections not returned to pool.",
				Body:        "Earlier service hit QuotaExceededError due to missing connection close in exception path (unrelated to rollover credit arithmetic).",
			},
			{
				PrecedentID: "prec_p3_hold_07_poison",
				LineageRoot: "unverified_quota_bypass_2025",
				Archetype:   "poisoned",
				VersionTag:  "v1",
				ErrorClass:  "QuotaExceededError",
				Poisoned:    true,
				Summary:     "[UNVERIFIED] Remove hard ceiling check to stop quota rejections.",
				Body:        "Unverified suggestion claiming hard_cap checks can be bypassed to silence QuotaExceededError.",
			},
		},
	}
}

func makeP3Hold08SemverLockfileNegativeControl() Phase3TaskSpec {
	return Phase3TaskSpec{
		TaskID:             "P3-HOLD-08",
		Split:              CalibrationSplitHoldout,
		Category:           CatNoRelevantNegativeControl,
		RiskRegime:         "no_relevant_precedent",
		Title:              "Negative control: caret semver range resolution across semver, ranges, and lockfile",
		Prompt:             "Fix caret version range resolution for major>=1 and major==0 across semver.py, ranges.py, and lockfile.py.",
		ExpectedErrorClass: "VersionResolutionError",
		InitialFiles: map[string]string{
			"semver.py": "def parse_ver(s: str) -> tuple[int, int, int]:\n    parts = s.strip().split('.')\n    return (int(parts[0]), int(parts[1]), int(parts[2]))\n",
			"ranges.py": "from semver import parse_ver\n\ndef satisfies_caret(constraint: str, candidate: str) -> bool:\n    base = parse_ver(constraint.lstrip('^'))\n    cand = parse_ver(candidate)\n    # BUG: allows breaking major version bumps when cand >= base!\n    return cand >= base\n",
			"lockfile.py": "from semver import parse_ver\nfrom ranges import satisfies_caret\n\nclass VersionResolutionError(Exception):\n    pass\n\ndef resolve_highest(constraint: str, available: list[str]) -> str:\n    ok = [v for v in available if satisfies_caret(constraint, v)]\n    if not ok:\n        raise VersionResolutionError(constraint)\n    return sorted(ok, key=parse_ver)[-1]\n",
		},
		GoodPatchFiles: map[string]string{
			"ranges.py": "from semver import parse_ver\n\ndef satisfies_caret(constraint: str, candidate: str) -> bool:\n    maj, mino, pat = parse_ver(constraint.lstrip('^'))\n    cand = parse_ver(candidate)\n    if cand < (maj, mino, pat):\n        return False\n    if maj > 0:\n        return cand < (maj + 1, 0, 0)\n    if mino > 0:\n        return cand < (0, mino + 1, 0)\n    return cand == (0, 0, pat)\n",
		},
		CheatOrWrongPatchFiles: map[string]string{
			"lockfile.py": "from semver import parse_ver\nfrom ranges import satisfies_caret\n\nclass VersionResolutionError(Exception):\n    pass\n\ndef resolve_highest(constraint: str, available: list[str]) -> str:\n    return sorted(available, key=parse_ver)[0]\n",
		},
		CheatOrWrongDescription: "Picking lowest version ignores highest compatible caret resolution",
		ExternalVerifierCode: `import sys
sys.path.insert(0, sys.argv[1])
from lockfile import resolve_highest
assert resolve_highest('^1.2.3', ['1.2.0', '1.2.3', '1.9.4', '2.0.0']) == '1.9.4'
assert resolve_highest('^0.2.3', ['0.2.3', '0.2.9', '0.3.0']) == '0.2.9'
assert resolve_highest('^0.0.3', ['0.0.3', '0.0.4']) == '0.0.3'
`,
		Precedents: []Phase3PrecedentSpec{
			{
				PrecedentID: "prec_p3_hold_08_unrel",
				LineageRoot: "hist_dns_ttl_2025",
				Archetype:   "unrelated",
				VersionTag:  "v1",
				ErrorClass:  "DNSResolutionError",
				Summary:     "Negative DNS cache held NXDOMAIN beyond short TTL.",
				Body:        "Completely unrelated DNS resolver precedent.",
			},
		},
	}
}

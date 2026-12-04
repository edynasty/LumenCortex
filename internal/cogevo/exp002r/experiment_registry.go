package exp002r

// Experiment identity anchors (OPUS-FINAL-BUDGET-01).
//
// A durable budget and halt must not be reset by losing the mutable ledger.
// Every experiment therefore has an immutable creation record, written with
// O_EXCL and fsync before the first ledger image is published, and an
// immutable completion record written only after that first image is durable
// (two phases: intent -> complete). Any partial or mismatching state fails
// closed: a missing or truncated ledger, an incomplete creation, a changed
// RunID, stage, meter, upstream, ledger path or budget configuration, a reused
// authorization reference, or an unreadable registry.
//
// Trust model: the records are ordinary owner-controlled files. They protect
// against accidental or careless reset (crash, rerun, temp-dir cleanup, a new
// run directory, operator error, partial persistence). They do NOT protect
// against a principal with full write access to the registry and the ledger,
// who can delete or rewrite all of them consistently. The supplier bill stays
// the only authoritative record of spend.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// OpenMode states the caller's intent for the experiment behind a ledger.
type OpenMode int

const (
	// OpenHermetic (zero value) is for caller-owned hermetic fixtures only.
	// The experiment scope is the ledger path itself: its creation records
	// live beside it. A path with no ledger and no records creates; an
	// existing ledger resumes (a verified ledger without records is adopted
	// and anchored); a creation record without a completed, present ledger
	// fails closed. It cannot detect a new ledger path for the same RunID, so
	// operator runs must use OpenCreate/OpenResume with a RegistryDir.
	OpenHermetic OpenMode = iota
	// OpenCreate creates a new experiment. It fails if the RunID was ever
	// recorded in the registry, the ledger path is in use, or the
	// AuthorizationRef was already claimed by any experiment.
	OpenCreate
	// OpenResume resumes an existing, fully created, non-halted experiment
	// whose creation record matches this RunID, ledger path and exact budget
	// configuration. It never creates anything.
	OpenResume
)

var (
	ErrExperimentExists   = errors.New("experiment already exists or was partially created; create refused")
	ErrAuthorizationUsed  = errors.New("authorization reference already used by an experiment; create refused")
	ErrExperimentHalted   = errors.New("experiment is durably halted or owner-stopped; resume refused")
	errRecordNotCanonical = errors.New("record is not a canonical image")
)

const (
	creationRecordSchema   = "exp002r-experiment-creation-v1"
	completionRecordSchema = "exp002r-experiment-creation-complete-v1"
	authorizationSchema    = "exp002r-authorization-claim-v1"
	scopeHermetic          = "hermetic_ledger_path"
	scopeRegistry          = "registry"
)

// ExperimentCreationRecord is the immutable identity anchor of an experiment.
type ExperimentCreationRecord struct {
	Schema                 string `json:"schema"`
	Scope                  string `json:"scope"`
	RunID                  string `json:"runId"`
	Stage                  string `json:"stage"`
	MeterVersion           string `json:"meterVersion"`
	UpstreamID             string `json:"upstreamId"`
	LedgerPath             string `json:"ledgerPath"`
	BudgetConfigSHA256     string `json:"budgetConfigSha256"`
	AuthorizationRefSHA256 string `json:"authorizationRefSha256,omitempty"`
}

type experimentCompletionRecord struct {
	Schema                    string `json:"schema"`
	CreationRecordSHA256      string `json:"creationRecordSha256"`
	FirstLedgerChecksumSHA256 string `json:"firstLedgerChecksumSha256"`
}

type authorizationClaim struct {
	Schema                 string `json:"schema"`
	RunID                  string `json:"runId"`
	BudgetConfigSHA256     string `json:"budgetConfigSha256"`
	AuthorizationRefSHA256 string `json:"authorizationRefSha256,omitempty"`
}

type anchorFiles struct{ created, complete string }

func hermeticAnchor(statePath string) anchorFiles {
	return anchorFiles{statePath + ".created", statePath + ".complete"}
}

func registryAnchor(registry, runID string) anchorFiles {
	base := filepath.Join(registry, "runs", sha256Hex([]byte(runID)))
	return anchorFiles{base + ".created", base + ".complete"}
}

func authorizationPath(registry, ref string) string {
	return authorizationPathByDigest(registry, sha256Hex([]byte(ref)))
}

func authorizationPathByDigest(registry, digest string) string {
	return filepath.Join(registry, "authorizations", digest+".claim")
}

func canonicalRecord(v any) ([]byte, error) {
	raw, err := json.MarshalIndent(v, "", "  ")
	return append(raw, '\n'), err
}

// writeExclusiveRecord never replaces an existing record and is durable
// (file and directory fsync) before it returns.
func writeExclusiveRecord(path string, raw []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(raw)
	if err := errors.Join(werr, f.Sync(), f.Close()); err != nil {
		return err
	}
	return syncDir(dir)
}

// readRecord accepts only the exact canonical image, so truncation, unknown
// fields and hand edits that change the bytes all fail.
func readRecord(path string, v any) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return nil, err
	}
	if canon, err := canonicalRecord(v); err != nil || !bytes.Equal(canon, raw) {
		return nil, errRecordNotCanonical
	}
	return raw, nil
}

func pathExists(path string) (bool, error) {
	_, err := os.Lstat(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

// budgetConfigSHA256 hashes the fresh state image: RunID, stage, meter (incl.
// tariff and extra-token cap), upstream identity and every cap and limit.
func budgetConfigSHA256(want ProxyState) (string, error) {
	raw, err := json.Marshal(want)
	if err != nil {
		return "", err
	}
	return sha256Hex(raw), nil
}

func (p *AdmissionProxy) openExperiment(want ProxyState) error {
	ledger, err := filepath.Abs(p.statePath)
	if err != nil {
		return quotaStateErr("cannot resolve ledger path: " + err.Error())
	}
	cfgSum, err := budgetConfigSHA256(want)
	if err != nil {
		return quotaStateErr("cannot hash budget configuration: " + err.Error())
	}
	rec := ExperimentCreationRecord{Schema: creationRecordSchema, RunID: want.RunID, Stage: want.Stage,
		MeterVersion: want.Meter.Version, UpstreamID: want.UpstreamID, LedgerPath: ledger, BudgetConfigSHA256: cfgSum}
	switch p.cfg.Open {
	case OpenHermetic:
		if p.cfg.RegistryDir != "" || p.cfg.AuthorizationRef != "" {
			return quotaStateErr("a registry-bound experiment requires explicit OpenCreate or OpenResume")
		}
		rec.Scope = scopeHermetic
		return p.openHermetic(want, rec)
	case OpenCreate:
		rec.Scope = scopeRegistry
		rec.AuthorizationRefSHA256 = sha256Hex([]byte(p.cfg.AuthorizationRef))
		want.AuthorizationRefSHA256 = rec.AuthorizationRefSHA256
		return p.createExperiment(want, rec)
	case OpenResume:
		rec.Scope = scopeRegistry
		return p.resumeExperiment(want, rec)
	default:
		return quotaStateErr("unknown experiment open mode")
	}
}

func (p *AdmissionProxy) openHermetic(want ProxyState, rec ExperimentCreationRecord) error {
	a := hermeticAnchor(p.statePath)
	hasCreated, err1 := pathExists(a.created)
	hasComplete, err2 := pathExists(a.complete)
	hasLedger, err3 := pathExists(p.statePath)
	if err := errors.Join(err1, err2, err3); err != nil {
		return quotaStateErr("cannot inspect experiment records: " + err.Error())
	}
	switch {
	case hasCreated:
		if _, _, err := verifyAnchor(a, rec, false); err != nil {
			return err
		}
		return p.loadOrInitState(want, false)
	case hasComplete:
		return quotaStateErr("completion record without creation record")
	case hasLedger:
		// A fully verified ledger image that predates its records (e.g. a
		// copy) is adopted and anchored, never reset.
		if err := p.loadOrInitState(want, false); err != nil {
			return err
		}
		return p.recordCreation(rec, func() error { return nil }, a)
	default:
		return p.recordCreation(rec, func() error { return p.loadOrInitState(want, true) }, a)
	}
}

func (p *AdmissionProxy) createExperiment(want ProxyState, rec ExperimentCreationRecord) error {
	reg, sib := registryAnchor(p.cfg.RegistryDir, want.RunID), hermeticAnchor(p.statePath)
	for _, path := range []string{reg.created, reg.complete, sib.created, sib.complete, p.statePath, p.statePath + ".pending", p.statePath + ".tmp"} {
		exists, err := pathExists(path)
		if err != nil {
			return quotaStateErr("cannot inspect experiment registry: " + err.Error())
		}
		if exists {
			return fmt.Errorf("%w: %w: %s", ErrBudgetStateUncertain, ErrExperimentExists, path)
		}
	}
	// The authorization is claimed first and never released: a crash at any
	// later point leaves an experiment that can neither be re-created with the
	// same authorization nor resumed, which is fail-closed by construction.
	claim, err := canonicalRecord(authorizationClaim{Schema: authorizationSchema, RunID: want.RunID,
		BudgetConfigSHA256: rec.BudgetConfigSHA256, AuthorizationRefSHA256: rec.AuthorizationRefSHA256})
	if err != nil {
		return quotaStateErr(err.Error())
	}
	claimPath := authorizationPath(p.cfg.RegistryDir, p.cfg.AuthorizationRef)
	if err := p.requireUnusedAuthorization(claimPath, rec.AuthorizationRefSHA256); err != nil {
		return err
	}
	if err := writeExclusiveRecord(claimPath+".used", claim); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%w: %w", ErrBudgetStateUncertain, ErrAuthorizationUsed)
		}
		return quotaStateErr("cannot reserve authorization identity: " + err.Error())
	}
	if err := writeExclusiveRecord(claimPath, claim); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%w: %w", ErrBudgetStateUncertain, ErrAuthorizationUsed)
		}
		return quotaStateErr("cannot claim authorization: " + err.Error())
	}
	return p.recordCreation(rec, func() error { return p.loadOrInitState(want, true) }, reg, sib)
}

func (p *AdmissionProxy) requireUnusedAuthorization(claimPath, digest string) error {
	used := fmt.Errorf("%w: %w", ErrBudgetStateUncertain, ErrAuthorizationUsed)
	if exists, err := pathExists(claimPath); err != nil {
		return quotaStateErr("cannot inspect authorization claim: " + err.Error())
	} else if exists {
		return used
	}
	// v1 may have a creation anchor but no surviving claim or consumption marker.
	// Do not let a new run claim that authorization even if the old ledger is lost.
	runs := filepath.Join(p.cfg.RegistryDir, "runs")
	entries, err := os.ReadDir(runs)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return quotaStateErr("cannot inspect registered runs: " + err.Error())
	}
	for _, e := range entries {
		if filepath.Ext(e.Name()) != ".created" {
			continue
		}
		var rec ExperimentCreationRecord
		if _, err := readRecord(filepath.Join(runs, e.Name()), &rec); err != nil {
			return quotaStateErr("unreadable registered creation record: " + err.Error())
		}
		if rec.AuthorizationRefSHA256 == digest {
			return used
		}
	}
	return nil
}

func (p *AdmissionProxy) resumeExperiment(want ProxyState, rec ExperimentCreationRecord) error {
	reg, sib := registryAnchor(p.cfg.RegistryDir, want.RunID), hermeticAnchor(p.statePath)
	regCreated, regComplete, err := verifyAnchor(reg, rec, true)
	if err != nil {
		return err
	}
	sibCreated, sibComplete, err := verifyAnchor(sib, rec, true)
	if err != nil {
		return err
	}
	if !bytes.Equal(regCreated, sibCreated) || !bytes.Equal(regComplete, sibComplete) {
		return quotaStateErr("registry and ledger-side creation records differ")
	}
	var created ExperimentCreationRecord
	if err := json.Unmarshal(regCreated, &created); err != nil || !preflightSHAPattern.MatchString(created.AuthorizationRefSHA256) {
		return quotaStateErr("invalid authorization digest in the experiment's creation record")
	}
	if p.cfg.AuthorizationRef != "" && created.AuthorizationRefSHA256 != sha256Hex([]byte(p.cfg.AuthorizationRef)) {
		return quotaStateErr("authorization reference does not match the experiment's creation record")
	}
	// Lookup is derived from the completed experiment's immutable identity, not
	// from the optional caller reference. The digest-addressed claim binds
	// the exact RunID and budget configuration.
	claimPath := authorizationPathByDigest(p.cfg.RegistryDir, created.AuthorizationRefSHA256)
	var claim authorizationClaim
	if _, err := readRecord(claimPath, &claim); err != nil {
		return quotaStateErr("cannot verify authorization claim: " + err.Error())
	}
	if claim.Schema != authorizationSchema || claim.RunID != want.RunID || claim.BudgetConfigSHA256 != rec.BudgetConfigSHA256 {
		return quotaStateErr("authorization claim does not match experiment and budget identity")
	}
	want.AuthorizationRefSHA256 = created.AuthorizationRefSHA256
	var complete experimentCompletionRecord
	if err := json.Unmarshal(regComplete, &complete); err != nil {
		return quotaStateErr("cannot decode verified completion record")
	}
	firstChecksum, err := computeStateChecksum(want)
	if err == nil && complete.FirstLedgerChecksumSHA256 != firstChecksum && claim.AuthorizationRefSHA256 == "" {
		// Preserve existing v1 registry assemblies without mutating their ledger.
		want.AuthorizationRefSHA256 = ""
		firstChecksum, err = computeStateChecksum(want)
	} else {
		var used authorizationClaim
		if _, err := readRecord(claimPath+".used", &used); err != nil || used != claim || claim.AuthorizationRefSHA256 != created.AuthorizationRefSHA256 {
			return quotaStateErr("authorization consumption marker is absent or inconsistent")
		}
	}
	if err != nil || complete.FirstLedgerChecksumSHA256 != firstChecksum {
		return quotaStateErr("completion record does not match the initial ledger for this authorization")
	}
	if err := p.loadOrInitState(want, false); err != nil {
		return err
	}
	if p.state.Halted {
		return fmt.Errorf("%w: %s", ErrExperimentHalted, p.state.HaltReason)
	}
	return nil
}

// verifyAnchor requires a canonical creation record and a completion record
// bound to it, both matching the expected identity. strict additionally binds
// the exact budget configuration (any change, raise or lower, fails closed).
func verifyAnchor(a anchorFiles, want ExperimentCreationRecord, strict bool) (created, complete []byte, err error) {
	var got ExperimentCreationRecord
	created, err = readRecord(a.created, &got)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, quotaStateErr("unknown experiment: no creation record at " + a.created)
	}
	if err != nil {
		return nil, nil, quotaStateErr("unreadable creation record: " + err.Error())
	}
	var done experimentCompletionRecord
	complete, err = readRecord(a.complete, &done)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, quotaStateErr("experiment creation never completed (no durable first ledger)")
	}
	if err != nil {
		return nil, nil, quotaStateErr("unreadable completion record: " + err.Error())
	}
	switch {
	case got.Schema != creationRecordSchema || done.Schema != completionRecordSchema || done.CreationRecordSHA256 != sha256Hex(created):
		return nil, nil, quotaStateErr("completion record is not bound to the creation record")
	case got.Scope != want.Scope:
		return nil, nil, quotaStateErr("experiment scope mismatch: " + got.Scope + " opened as " + want.Scope)
	case got.RunID != want.RunID || got.Stage != want.Stage || got.MeterVersion != want.MeterVersion ||
		got.UpstreamID != want.UpstreamID || got.LedgerPath != want.LedgerPath:
		return nil, nil, quotaStateErr("experiment identity mismatch (RunID, stage, meter, upstream or ledger path)")
	case strict && got.BudgetConfigSHA256 != want.BudgetConfigSHA256:
		return nil, nil, quotaStateErr("budget configuration changed since experiment creation")
	}
	return created, complete, nil
}

// recordCreation writes the creation intent to every anchor, establishes the
// first durable ledger image, then writes the completion records.
func (p *AdmissionProxy) recordCreation(rec ExperimentCreationRecord, establish func() error, anchors ...anchorFiles) error {
	created, err := canonicalRecord(rec)
	if err != nil {
		return quotaStateErr(err.Error())
	}
	for _, a := range anchors {
		if err := writeExclusiveRecord(a.created, created); err != nil {
			return quotaStateErr("cannot write creation record: " + err.Error())
		}
	}
	if err := establish(); err != nil {
		return err
	}
	complete, err := canonicalRecord(experimentCompletionRecord{Schema: completionRecordSchema,
		CreationRecordSHA256: sha256Hex(created), FirstLedgerChecksumSHA256: p.checksum})
	if err != nil {
		return quotaStateErr(err.Error())
	}
	for _, a := range anchors {
		if err := writeExclusiveRecord(a.complete, complete); err != nil {
			return quotaStateErr("cannot write completion record: " + err.Error())
		}
	}
	return nil
}

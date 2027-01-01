package dispatch

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/bot"
)

// Candidate is the immutable native contract. None of these fields are decoded
// into the legacy order, nor inferred from the contents of a reply.
type Candidate struct {
	Mode                      string           `json:"mode"`
	BaseOID                   string           `json:"baseOid"`
	TargetBranch              string           `json:"targetBranch"`
	GuardChecks               []PinnedCheck    `json:"guardChecks,omitempty"`
	AcceptanceChecks          []PinnedCheck    `json:"acceptanceChecks,omitempty"`
	AllowedChecks             []PinnedCheck    `json:"allowedChecks,omitempty"`
	RequiredKeys              []string         `json:"requiredKeys,omitempty"`
	ReadDeps                  []string         `json:"readDeps,omitempty"`
	Tools                     []string         `json:"tools,omitempty"`
	ProtectedPaths            []string         `json:"protectedPaths,omitempty"`
	AllowProtectedEditPaths   []string         `json:"allowProtectedEditPaths,omitempty"`
	PinnedContracts           []PathPin        `json:"pinnedContracts,omitempty"`
	IgnoredDecisions          []IgnoreDecision `json:"ignoredDecisions,omitempty"`
	AllowPrePassingAcceptance bool             `json:"allowPrePassingAcceptance,omitempty"`
}
type PinnedCheck struct {
	ID            string               `json:"id"`
	SpecDigest    string               `json:"specDigest"`
	ApprovalEpoch int64                `json:"approvalEpoch"`
	ReadOnlyDeps  []config.ReadOnlyDep `json:"readOnlyDeps,omitempty"`
}
type PathPin struct {
	Path    string `json:"path"`
	BlobOID string `json:"blobOid"`
}
type IgnoreDecision struct {
	Path    string `json:"path"`
	Include bool   `json:"include"`
}

// BaselineAcceptance is an observation of the approved business checks on H0,
// not a verification certificate. Only Prepare supplies it; the order digest
// covers both the observation and the identity of the predicate it measured.
type BaselineAcceptance struct {
	Status         string `json:"status"`
	BaseOID        string `json:"baseOid"`
	CheckSetDigest string `json:"checkSetDigest"`
	ApprovalEpoch  int64  `json:"approvalEpoch"`
}

const (
	BaselineGreen    = "green"
	BaselineNotGreen = "not_green"
	BaselineUnknown  = "unknown"
)

func (c *Candidate) BaselineKey() *BaselineAcceptance {
	if c == nil || c.Mode != "checks" || len(c.AcceptanceChecks) == 0 {
		return nil
	}
	return &BaselineAcceptance{Status: BaselineUnknown, BaseOID: c.BaseOID,
		CheckSetDigest: CheckSetDigest(c.AcceptanceChecks), ApprovalEpoch: c.AcceptanceChecks[0].ApprovalEpoch}
}

func (p Spec) NoBusinessAcceptanceCriterion() bool {
	return p.Candidate != nil && p.Candidate.Mode == "checks" && len(p.Candidate.AcceptanceChecks) == 0
}

// A missing or stale measurement is never evidence that H0 failed a check.
func (p Spec) BaselineReview() *BaselineAcceptance {
	key := p.Candidate.BaselineKey()
	b := p.BaselineAcceptance
	if key != nil && b != nil && b.BaseOID == key.BaseOID && b.CheckSetDigest == key.CheckSetDigest && b.ApprovalEpoch == key.ApprovalEpoch && (b.Status == BaselineGreen || b.Status == BaselineNotGreen) {
		key.Status = b.Status
	}
	return key
}

type VerificationCertificate struct {
	SubjectOID     string `json:"subjectOid"`
	TreeOID        string `json:"treeOid"`
	BaseOID        string `json:"baseOid"`
	CheckSetDigest string `json:"checkSetDigest"`
	ApprovalEpoch  int64  `json:"approvalEpoch"`
	PassedBitmap   uint32 `json:"passedBitmap"`
	VerificationID string `json:"verificationId"`
	EvidenceDigest string `json:"evidenceDigest"`
}

var oidRE = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
var verificationIDRE = regexp.MustCompile(`^[a-f0-9]{32}$`)

func ValidOID(s string) bool { return oidRE.MatchString(s) }
func versionedDigest(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	h := sha256.New()
	h.Write([]byte("v2:"))
	h.Write(raw)
	return fmt.Sprintf("sha256:%x", h.Sum(nil))
}
func canonicalSet(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := slices.Clone(in)
	slices.Sort(out)
	return slices.Compact(out)
}
func sortedChecks(checks []PinnedCheck) []PinnedCheck {
	if len(checks) == 0 {
		return nil
	}
	out := slices.Clone(checks)
	slices.SortFunc(out, func(a, b PinnedCheck) int { return strings.Compare(a.ID, b.ID) })
	return out
}
func CanonicalSpec(s Spec) Spec {
	if s.Candidate == nil {
		return s
	}
	c := *s.Candidate
	s.Paths = canonicalSet(s.Paths)
	c.Tools = canonicalSet(c.Tools)
	c.ReadDeps = canonicalSet(c.ReadDeps)
	c.ProtectedPaths = canonicalSet(c.ProtectedPaths)
	c.AllowProtectedEditPaths = canonicalSet(c.AllowProtectedEditPaths)
	c.RequiredKeys = canonicalSet(c.RequiredKeys)
	c.GuardChecks = sortedChecks(c.GuardChecks)
	c.AcceptanceChecks = sortedChecks(c.AcceptanceChecks)
	c.AllowedChecks = sortedChecks(c.AllowedChecks)
	c.PinnedContracts = slices.Clone(c.PinnedContracts)
	slices.SortFunc(c.PinnedContracts, func(a, b PathPin) int { return strings.Compare(a.Path, b.Path) })
	c.IgnoredDecisions = slices.Clone(c.IgnoredDecisions)
	slices.SortFunc(c.IgnoredDecisions, func(a, b IgnoreDecision) int { return strings.Compare(a.Path, b.Path) })
	s.Candidate = &c
	return s
}
func CheckSetDigest(checks []PinnedCheck) string { return versionedDigest(sortedChecks(checks)) }
func Mask(n int) uint32 {
	if n <= 0 || n > 32 {
		return 0
	}
	return uint32((uint64(1) << n) - 1)
}
func (c *VerificationCertificate) AllPassed(n int) bool {
	return c != nil && n > 0 && n <= 32 && c.PassedBitmap == Mask(n)
}
func (c *VerificationCertificate) Matches(base string, checks []PinnedCheck) bool {
	return c != nil && len(checks) > 0 && len(checks) <= 32 && ValidOID(base) && c.BaseOID == base && ValidOID(c.SubjectOID) && ValidOID(c.TreeOID) && len(c.SubjectOID) == len(base) && len(c.TreeOID) == len(base) && c.CheckSetDigest == CheckSetDigest(checks) && c.ApprovalEpoch > 0 && c.ApprovalEpoch == checks[0].ApprovalEpoch && c.PassedBitmap & ^Mask(len(checks)) == 0 && verificationIDRE.MatchString(c.VerificationID) && digestPattern.MatchString(c.EvidenceDigest)
}
func validPath(p string) bool {
	return fs.ValidPath(p) && !strings.ContainsAny(p, "\\:\n\r\x00") && len(p) <= 512 && bot.SafeText(p) && !strings.Contains("/"+strings.ToLower(p)+"/", "/.git/")
}
func InScope(p string, roots []string) bool {
	return validPath(p) && slices.ContainsFunc(roots, func(r string) bool { return r == "." || r == p || strings.HasPrefix(p, r+"/") })
}
func (c *Candidate) Protected(p string) bool {
	if !validPath(p) || p == "." {
		return true
	}
	name := strings.ToLower(p)
	for part := range strings.SplitSeq(name, "/") {
		if part == ".lumencortex" || part == ".git" {
			return true
		}
	}
	if InScope(p, c.ProtectedPaths) || slices.ContainsFunc(c.PinnedContracts, func(x PathPin) bool { return strings.EqualFold(x.Path, p) }) {
		return true
	}
	if slices.Contains(c.AllowProtectedEditPaths, p) {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if part == ".github" || part == "scripts" {
			return true
		}
	}
	base := path.Base(name)
	switch base {
	case ".gitattributes", "pnpm-lock.yaml", "makefile", "gnumakefile", "justfile", "taskfile.yml", "package.json", "pnpm-workspace.yaml", "go.mod", "go.sum", "cargo.toml", "pyproject.toml":
		return true
	}
	return strings.HasPrefix(base, "vitest.config.") || strings.HasPrefix(base, "vite.config.")
}
func (c *Candidate) Valid(final string) bool {
	if c == nil || !ValidOID(c.BaseOID) || !strings.HasPrefix(c.TargetBranch, "refs/heads/") || !validPath(c.TargetBranch) || strings.ContainsAny(c.TargetBranch, " ~^?*[") || strings.Contains(c.TargetBranch, "..") || strings.Contains(c.TargetBranch, "@{") || len(c.RequiredKeys) > 32 {
		return false
	}
	for _, set := range [][]string{c.ReadDeps, c.ProtectedPaths, c.AllowProtectedEditPaths} {
		if len(set) > 256 {
			return false
		}
		for _, p := range set {
			if !validPath(p) {
				return false
			}
		}
	}
	if len(c.Tools) > 8 || len(c.PinnedContracts) > 256 || len(c.IgnoredDecisions) > 256 {
		return false
	}
	for _, tool := range c.Tools {
		switch tool {
		case "run_pinned_checks":
			if c.Mode != "checks" {
				return false
			}
		case "list_dir", "read_file", "search_text", "find_files", "write_file", "replace_in_file", "edit_lines", "report_contract_drift":
		default:
			return false
		}
	}
	seen := map[string]bool{}
	for _, pin := range c.PinnedContracts {
		if seen[pin.Path] || !validPath(pin.Path) || !ValidOID(pin.BlobOID) || len(pin.BlobOID) != len(c.BaseOID) {
			return false
		}
		seen[pin.Path] = true
	}
	for _, d := range c.IgnoredDecisions {
		if seen[d.Path] || !validPath(d.Path) || d.Path == "." {
			return false
		}
		seen[d.Path] = true
	}
	for _, p := range c.AllowProtectedEditPaths {
		if c.Protected(p) {
			return false
		}
	}
	switch c.Mode {
	case "checks":
		if final != "" || len(c.RequiredKeys) != 0 || len(c.GuardChecks) == 0 || len(c.AllowedChecks) == 0 {
			return false
		}
	case "report_keys", "final_sha256":
		if len(c.GuardChecks)+len(c.AcceptanceChecks)+len(c.AllowedChecks) > 0 || c.AllowPrePassingAcceptance {
			return false
		}
		if c.Mode == "final_sha256" {
			return digestPattern.MatchString(final) && len(c.RequiredKeys) == 0
		}
		for _, k := range c.RequiredKeys {
			if !idPattern.MatchString(k) {
				return false
			}
		}
		return final == "" && len(c.RequiredKeys) > 0 && len(canonicalSet(c.RequiredKeys)) == len(c.RequiredKeys)
	default:
		return false
	}
	allowed := map[string]PinnedCheck{}
	for group, set := range [][]PinnedCheck{c.AllowedChecks, c.GuardChecks, c.AcceptanceChecks} {
		if len(set) > 32 {
			return false
		}
		used := map[string]bool{}
		for _, p := range set {
			if used[p.ID] || !idPattern.MatchString(p.ID) || !digestPattern.MatchString(p.SpecDigest) || p.ApprovalEpoch <= 0 || p.ApprovalEpoch != c.AllowedChecks[0].ApprovalEpoch || len(p.ReadOnlyDeps) > 32 {
				return false
			}
			used[p.ID] = true
			for _, dep := range p.ReadOnlyDeps {
				if !validPath(dep.Mount) || dep.Mount == "." || !digestPattern.MatchString(dep.ArtifactDigest) || !digestPattern.MatchString(dep.ToolchainDigest) {
					return false
				}
			}
			if group == 0 {
				allowed[p.ID] = p
			} else if a := allowed[p.ID]; a.SpecDigest != p.SpecDigest || !slices.Equal(a.ReadOnlyDeps, p.ReadOnlyDeps) {
				return false
			}
		}
	}
	return true
}

// The Owner can narrow tool and file scope on each order; the Goal's terminal
// predicate, baseline, authority ceiling and pre-passing opt-in are fixed.
func (c *Candidate) MatchesGoal(g *Candidate) bool {
	if c == nil || g == nil || c.Mode != g.Mode || c.BaseOID != g.BaseOID || c.TargetBranch != g.TargetBranch || c.AllowPrePassingAcceptance != g.AllowPrePassingAcceptance || !slices.Equal(canonicalSet(c.RequiredKeys), canonicalSet(g.RequiredKeys)) || CheckSetDigest(c.AcceptanceChecks) != CheckSetDigest(g.AcceptanceChecks) || CheckSetDigest(c.AllowedChecks) != CheckSetDigest(g.AllowedChecks) {
		return false
	}
	for _, p := range g.GuardChecks {
		if !slices.ContainsFunc(c.GuardChecks, func(x PinnedCheck) bool {
			return x.ID == p.ID && x.SpecDigest == p.SpecDigest && x.ApprovalEpoch == p.ApprovalEpoch
		}) {
			return false
		}
	}
	for _, p := range g.ProtectedPaths {
		if !InScope(p, c.ProtectedPaths) {
			return false
		}
	}
	for _, pin := range g.PinnedContracts {
		if !slices.Contains(c.PinnedContracts, pin) {
			return false
		}
	}
	for _, p := range c.AllowProtectedEditPaths {
		if !slices.Contains(g.AllowProtectedEditPaths, p) {
			return false
		}
	}
	return true
}
func (p Spec) validAcceptance() bool {
	if p.EnvelopeID != "" || p.WorkUnitID != "" || p.ContractRev != 0 {
		if p.SpecVersion != 2 || !idPattern.MatchString(p.EnvelopeID) || !idPattern.MatchString(p.WorkUnitID) || p.ContractRev <= 0 {
			return false
		}
	}
	if p.Harness == OMP && p.SpecVersion == 2 {
		if p.EnvelopeID == "" || p.Delivery || p.DeliveryPolicy != "" || p.BaselineAcceptance != nil || !p.Candidate.Valid(p.FinalSHA256) || p.Candidate.Mode != "final_sha256" || len(p.Candidate.Tools) != 0 || p.Limits.VerifyMS != 0 {
			return false
		}
		for _, path := range p.Paths {
			if !validPath(path) || p.Candidate.Protected(path) {
				return false
			}
		}
		return true
	}
	if p.SpecVersion == 0 {
		return !p.Delivery && p.Candidate == nil && p.BaselineAcceptance == nil && p.Limits.VerifyMS == 0 && digestPattern.MatchString(p.FinalSHA256)
	}
	if p.SpecVersion != 2 || p.Harness != Native || !p.Candidate.Valid(p.FinalSHA256) {
		return false
	}
	for _, name := range p.Paths {
		if !validPath(name) {
			return false
		}
	}
	if p.Limits.Tools == 0 && len(p.Candidate.Tools) > 0 {
		return false
	}
	if p.Candidate.Mode == "checks" {
		return p.Limits.VerifyMS > 0 && p.Limits.VerifyMS <= 86400000
	}
	return !p.Delivery && p.Limits.VerifyMS == 0 && len(p.Paths) == 0
}

// Version returns the storage discriminator. Legacy in-memory orders keep the
// original absent field so their canonical JSON is byte-for-byte unchanged.
func (p Spec) Version() int {
	if p.SpecVersion == 0 {
		return 1
	}
	return p.SpecVersion
}
func (p Spec) AcceptanceMode() string {
	if p.Candidate != nil {
		return p.Candidate.Mode
	}
	return "final_sha256"
}
func (p Spec) Accepts(e Evidence) bool {
	c := p.Candidate
	if c == nil || e.Drift != nil || !e.Verified || e.VerifyMSUsed < 0 || e.VerifyMSUsed > p.Limits.VerifyMS {
		return false
	}
	switch c.Mode {
	case "final_sha256":
		return e.FinalSHA256 == p.FinalSHA256 && e.FinalSHA256 != "" && e.Certificate == nil && e.AcceptanceCertificate == nil && e.MatchedKeyBitmap == 0
	case "report_keys":
		return len(c.RequiredKeys) > 0 && e.MatchedKeyBitmap == Mask(len(c.RequiredKeys)) && e.Certificate == nil && e.AcceptanceCertificate == nil
	case "checks":
		g, a := e.Certificate, e.AcceptanceCertificate
		if e.MatchedKeyBitmap != 0 || !g.Matches(c.BaseOID, c.GuardChecks) || !g.AllPassed(len(c.GuardChecks)) {
			return false
		}
		if len(c.AcceptanceChecks) == 0 {
			return a == nil
		}
		return a.Matches(c.BaseOID, c.AcceptanceChecks) && a.SubjectOID == g.SubjectOID && a.TreeOID == g.TreeOID && a.VerificationID != g.VerificationID
	}
	return false
}
func (c *Candidate) AcceptsGoal(e Evidence, baseline *BaselineAcceptance) bool {
	switch c.Mode {
	case "checks":
		a := e.AcceptanceCertificate
		if !a.Matches(c.BaseOID, c.AcceptanceChecks) || !a.AllPassed(len(c.AcceptanceChecks)) {
			return false
		}
		// Matches already bound this certificate to the Goal. Require the
		// exact same baseline predicate, not merely a negative status bit.
		return c.AllowPrePassingAcceptance || (baseline != nil && baseline.Status == BaselineNotGreen &&
			baseline.BaseOID == a.BaseOID && baseline.CheckSetDigest == a.CheckSetDigest && baseline.ApprovalEpoch == a.ApprovalEpoch)
	case "report_keys":
		return e.MatchedKeyBitmap == Mask(len(c.RequiredKeys))
	}
	return false
}

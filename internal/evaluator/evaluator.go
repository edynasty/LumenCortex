// Package evaluator decides configured checks (design §4.7, invariant I8). A check is a test or build
// command run by the runtime in the session's workspace, or a JSON Schema validated in process. Its
// result is stored with the fingerprint of the workspace it was decided at and the approval it ran
// under (ADR-0017), and only a passed result produced by the runtime or accepted by a person, at the
// current fingerprint, for the approved definition and approval epoch, satisfies the check. A model
// never produces a result, and a check whose definition the host has not approved is never run here.
package evaluator

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/session"
)

// Result statuses, kinds and provenances.
const (
	StatusPassed = "passed"
	StatusFailed = "failed"
	StatusError  = "error"
	// StatusSpecUnapproved is the verdict of a check whose definition the host has not approved
	// (ADR-0017). Nothing ran and nothing is stored for it.
	StatusSpecUnapproved = "spec_unapproved"

	KindTest   = "test"
	KindBuild  = "build"
	KindSchema = "schema"
	// KindSemantic is a host check that decides the semantic level: it runs like a test or build
	// command, but its result never satisfies execution alone and its failure blocks semantic
	// acceptance (spec §24-25). It is still a host-approved definition the agent cannot change.
	KindSemantic = "semantic"

	ProvenanceRuntime = "runtime"
	// ProvenanceHumanPrefix starts the provenance of a person's acceptance, "human:<id>".
	ProvenanceHumanPrefix = "human:"

	ArtifactLog  = "log"
	ArtifactDiff = "diff"
)

// Spec is one configured check. Work units and the completion gate refer to checks by ID; neither can
// define a command.
type Spec struct {
	ReadOnlyDeps []config.ReadOnlyDep `json:"readOnlyDeps,omitempty"`
	ID           string               `json:"id"`
	Kind         string               `json:"kind"`
	Command      string               `json:"command,omitempty"`
	Schema       string               `json:"schema,omitempty"`
	Files        []string             `json:"files,omitempty"`
	Timeout      time.Duration        `json:"timeout"`
	Required     bool                 `json:"required"`
	// Source is the configuration file the check came from: global, or workspace (present only when
	// the workspace is trusted; config drops an untrusted workspace's checks).
	Source string `json:"source"`
	// Inputs are the workspace files the definition depends on, with their content digests, read in the
	// configuration scope (ResolveInputs). They are part of the digest: an approval covers them.
	Inputs []Input `json:"inputs,omitempty"`
	// FilesDeclared reports that the definition named Files at all, which the digest covers: a semantic
	// check must declare the expected-truth files it reads (possibly none, "files": []), and adding
	// that declaration is a definition change, not a no-op. It is set by Specs from the configuration.
	FilesDeclared bool `json:"filesDeclared,omitempty"`
	// ApprovalEpoch is the host approval this definition runs under (ADR-0017): the epoch of the
	// approved check set it belongs to, 0 when the set or this definition is not approved. It is set
	// by the runtime, never read from configuration, and is not part of the definition's digest.
	ApprovalEpoch int64 `json:"approvalEpoch,omitempty"`
}

// specCanon is the canonical form a definition's digest covers: every field that changes what the
// check runs or whether it is required, in a fixed order, and the content of its inputs.
type specCanon struct {
	ReadOnlyDeps  []config.ReadOnlyDep `json:"readOnlyDeps,omitempty"`
	ID            string               `json:"id"`
	Kind          string               `json:"kind"`
	Command       string               `json:"command"`
	Schema        string               `json:"schema"`
	Files         []string             `json:"files"`
	TimeoutMS     int64                `json:"timeoutMs"`
	Required      bool                 `json:"required"`
	Source        string               `json:"source"`
	Inputs        []Input              `json:"inputs,omitempty"`
	FilesDeclared bool                 `json:"filesDeclared,omitempty"`
}

func canon(s Spec) specCanon {
	files := s.Files
	if files == nil {
		files = []string{}
	}
	return specCanon{ReadOnlyDeps: s.ReadOnlyDeps, ID: s.ID, Kind: s.Kind, Command: s.Command, Schema: s.Schema, Files: files,
		TimeoutMS: s.Timeout.Milliseconds(), Required: s.Required, Source: s.Source, Inputs: s.Inputs,
		FilesDeclared: s.FilesDeclared}
}

func digest(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		// Strings, string slices, integers and booleans always marshal.
		panic(err)
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// SpecDigest is the digest of one check definition (ADR-0017): "sha256:<hex>" of the canonical JSON
// of its id, kind, command, schema, files, timeout, required flag and source, and of its inputs' paths
// and content digests when it has any (CHECKS-002). A definition without inputs digests as before.
func SpecDigest(s Spec) string { return digest(canon(s)) }

// SetDigest is the digest of a whole effective check set: the canonical definitions sorted by id. The
// empty set has a digest too, so emptying a set is a change like any other.
func SetDigest(specs []Spec) string {
	out := make([]specCanon, 0, len(specs))
	for _, s := range specs {
		out = append(out, canon(s))
	}
	slices.SortFunc(out, func(a, b specCanon) int { return strings.Compare(a.ID, b.ID) })
	return digest(out)
}

// Specs converts the effective configuration's checks, sorted by ID.
func Specs(checks map[string]config.Check) []Spec {
	out := make([]Spec, 0, len(checks))
	for id, c := range checks {
		timeout := c.TimeoutSeconds
		if timeout <= 0 {
			timeout = config.DefaultCheckTimeout
		}
		out = append(out, Spec{
			ID: id, ReadOnlyDeps: slices.Clone(c.ReadOnlyDeps), Kind: c.Kind, Command: c.Command, Schema: c.Schema, Files: slices.Clone(c.Files),
			// "files": [] is a declaration ("the command carries its own expectation"); an absent
			// files key is not. slices.Clone keeps nil for absent.
			FilesDeclared: c.Files != nil,
			Timeout:       time.Duration(timeout) * time.Second, Required: c.IsRequired(), Source: c.Source,
		})
	}
	slices.SortFunc(out, func(a, b Spec) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// Env is the workspace state a result is valid for. Head is "" outside git, and then there is no
// fingerprint. DirtyHash is the content digest of what the run changed in git's view: the diff and
// the untracked, non-ignored files ("" for a clean tree). IgnoredHash is the content digest of the
// files git ignores there, or of the whole tree outside git: a claim confirmation is about workspace
// content, and a deliverable under an ignored path is content. WorktreeID is "local" or the session's
// worktree path.
type Env struct {
	Head        string `json:"head"`
	DirtyHash   string `json:"dirtyHash"`
	IgnoredHash string `json:"ignoredHash,omitempty"`
	WorktreeID  string `json:"worktreeId"`
	// Truncated reports that the workspace holds more content than a fingerprint hashes. The
	// environment then has no claim fingerprint at all: a partial hash, or a stat summary, would let a
	// same-size, same-mtime rewrite pass as unchanged, so a confirmation is refused instead of being
	// decided on evidence nobody read.
	Truncated bool `json:"truncated,omitempty"`
}

// String is the workspace state a claim confirmation is tied to. It covers the ignored content too:
// a confirmation that survived a change to the deliverable it is about would be evidence of nothing.
func (e Env) String() string {
	if e.Truncated {
		return ""
	}
	return e.Head + "+" + e.DirtyHash + "+" + e.IgnoredHash + "@" + e.WorktreeID
}

// sameScope reports that two environments are the same check scope: the same commit and the same
// git-visible content. A check's own ignored output (a build artifact, a report it generates) does not
// move it, so a check that writes ignored files still closes its episode.
func (e Env) sameScope(other Env) bool {
	return e.Head == other.Head && e.DirtyHash == other.DirtyHash && e.WorktreeID == other.WorktreeID
}

// fingerprintVersion names the fingerprint algorithm. Changing what a fingerprint covers changes
// every result's identity, so it is part of the fingerprint: a stored result from another version is
// not reused under this one.
const fingerprintVersion = "2"

// Fingerprint is what a result of spec is valid for: the environment plus the check's definition and
// the content of its inputs, so editing a check or the script and oracle it runs invalidates its old
// results. Outside git, and in a workspace too large to hash, it is "" and no stored result is reused.
func Fingerprint(env Env, spec Spec) string {
	if env.Head == "" || env.Truncated {
		return ""
	}
	parts := append([]string{fingerprintVersion, spec.Kind, spec.Command, spec.Schema}, spec.Files...)
	for _, in := range spec.Inputs {
		parts = append(parts, in.Path, in.Digest)
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return env.String() + "#" + hex.EncodeToString(sum[:8])
}

// Episode statuses (ADR-0017): every runtime result belongs to the check episode that decided it. The
// rows of an episode are written open, one per check, and closed together once the whole group has run
// and the workspace and the check definitions were read again: closed when nothing changed,
// scope_changed when the workspace did, spec_unapproved when a definition or its approval did,
// interrupted when the decision stopped. Only a closed episode's result can satisfy a check; an open
// row (a crash) or a row with no episode (written before episodes) never does.
const (
	EpisodeOpen           = session.EpisodeOpen
	EpisodeClosed         = session.EpisodeClosed
	EpisodeScopeChanged   = session.EpisodeScopeChanged
	EpisodeSpecUnapproved = session.EpisodeSpecUnapproved
	EpisodeInterrupted    = session.EpisodeInterrupted
)

// Result is one decided or accepted check. SpecDigest and ApprovalEpoch are the approved definition it
// was decided or accepted under; a result stored before approvals existed has neither. EpisodeID and
// EpisodeStatus are the episode it belongs to; PreFingerprint and PostFingerprint are the fingerprints
// of the check before the episode's first check ran and after its last one did. A person's acceptance
// is an episode of its own, closed at the fingerprint the person saw.
// OpaqueFingerprint deterministically projects a raw fingerprint into a path-free token for
// read-only WP8 surfaces. The raw value is never recoverable from the projection, and equality
// is stable across projections of the same value.
func OpaqueFingerprint(value string) string {
	if value == "" {
		return ""
	}
	d := sha256.Sum256([]byte("lc.check.fingerprint.v1\x00" + value))
	return "sha256:" + hex.EncodeToString(d[:])
}

type Result struct {
	Seq             int64     `json:"seq,omitempty"`
	WorkUnitID      string    `json:"workUnitId,omitempty"`
	Check           string    `json:"check"`
	Kind            string    `json:"kind"`
	Status          string    `json:"status"`
	Provenance      string    `json:"provenance"`
	Fingerprint     string    `json:"fingerprint"`
	SpecDigest      string    `json:"specDigest,omitempty"`
	ApprovalEpoch   int64     `json:"approvalEpoch,omitempty"`
	EpisodeID       string    `json:"episodeId,omitempty"`
	EpisodeStatus   string    `json:"episodeStatus,omitempty"`
	PreFingerprint  string    `json:"preFingerprint,omitempty"`
	PostFingerprint string    `json:"postFingerprint,omitempty"`
	Artifacts       []string  `json:"artifacts"`
	At              time.Time `json:"at"`
	// ExitCode is the observed shell exit in this run only. It is never stored or inferred from status.
	ExitCode *int `json:"-"`
}

// Approved reports whether spec runs under a host approval.
func Approved(spec Spec) bool {
	if spec.ApprovalEpoch <= 0 {
		return false
	}
	// A semantic check decides content correctness by expected truth. Which files that truth lives in
	// is the host's statement, never the runtime's inference from a command line: without the
	// declaration the check cannot decide the semantic level, whatever the command does. An explicit
	// "files": [] says the command carries its own expectation.
	return spec.Kind != KindSemantic || spec.DeclaresOracle()
}

// DeclaresOracle reports that a semantic definition named the files it reads as expected truth,
// including the explicit empty list of a self-contained command.
func (s Spec) DeclaresOracle() bool { return s.Files != nil }

// ErrOracleUndeclared reports a semantic check that did not declare the files it decides by.
var ErrOracleUndeclared = errors.New("semantic check does not declare the files it reads as expected truth; declare them in files, or \"files\": [] when the command carries its own expectation")

// Satisfies is the one rule by which a stored result of spec counts (I8, ADR-0017), for the completion
// gate, the evidence rule, a work unit and a person's acceptance alike: a passed result for the
// current, non-empty fingerprint, decided under spec's current approval (the same definition digest
// and approval epoch), in a closed episode whose fingerprint did not move while it ran. A person's
// acceptance (human:<id>) counts on that alone. A runtime pass counts only within the run that decided
// it (inRun: the run registered the episode and no side-effect tool completed since it closed); across
// runs a check is decided again, never taken from an earlier run's pass. An unapproved spec is never
// satisfied, and any other provenance, an llm:* one included, never satisfies.
func Satisfies(r Result, current string, spec Spec, inRun bool) bool {
	if current == "" || r.Status != StatusPassed || r.Fingerprint != current || !Approved(spec) {
		return false
	}
	if r.ApprovalEpoch != spec.ApprovalEpoch || r.SpecDigest != SpecDigest(spec) {
		return false
	}
	if r.EpisodeID == "" || r.EpisodeStatus != EpisodeClosed || r.PreFingerprint != current || r.PostFingerprint != current {
		return false
	}
	switch {
	case IsHuman(r.Provenance):
		return true
	case r.Provenance == ProvenanceRuntime:
		return inRun
	}
	return false
}

// IsHuman reports a person's provenance, "human:<id>" with a non-empty id.
func IsHuman(provenance string) bool {
	return strings.HasPrefix(provenance, ProvenanceHumanPrefix) && len(provenance) > len(ProvenanceHumanPrefix)
}

// CheckVerdict decides one check. stored is the newest closed result for the check with provenance
// runtime or human:* at fingerprint current under spec's approval (nil when none; always nil outside
// git), and inRun whether this run may reuse it (see Satisfies). A satisfying stored result is reused,
// so a person's acceptance holds until the fingerprint or the approval changes. Otherwise run executes
// the check now and its fresh runtime result decides, with or without a fingerprint; whether that
// result counts also depends on its episode closing, which the caller decides. An unapproved spec is
// not run: its verdict is spec_unapproved. An error from run (the caller's cancellation) decides
// nothing.
func CheckVerdict(stored *Result, current string, spec Spec, inRun bool, run func() (Result, error)) (Result, bool, error) {
	if !Approved(spec) {
		return Result{Check: spec.ID, Kind: spec.Kind, Status: StatusSpecUnapproved, Provenance: ProvenanceRuntime,
			Fingerprint: current, Artifacts: []string{}}, false, nil
	}
	if stored != nil && Satisfies(*stored, current, spec, inRun) {
		return *stored, true, nil
	}
	fresh, err := run()
	if err != nil {
		return Result{}, false, err
	}
	return fresh, fresh.Status == StatusPassed && fresh.Provenance == ProvenanceRuntime, nil
}

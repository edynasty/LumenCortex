package repository

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// An inspection witness is the bounded, sealed record of one side effect before its tool ran. A files witness holds the
// relative path, existence, mode and git blob id of each named target. A workspace witness holds the branch, HEAD, and
// digests of the index, tracked content, untracked and ignored files, without retaining their filenames. Neither stores
// contents, arguments or commands. Observation recomputes the same facts and classifies the difference; it never grants
// execution and never attributes a change to a process.

const (
	InspectionVersion     = 1
	MaxInspectionTargets  = 32
	MaxInspectionEntries  = 512
	MaxInspectionFileBody = 4 << 20
	MaxInspectionTotal    = 16 << 20
	MaxInspectionWitness  = 16 << 10
	MaxInspectionList     = 512 << 10
	tierFiles             = "files"
	tierWorkspace         = "workspace"
)

// Observations and decisions of ObserveInspection. Decisions are advisory: none writes a session status.
const (
	ObsUnchanged    = "unchanged"
	ObsChanged      = "changed"
	ObsMissing      = "missing"
	ObsDrifted      = "drifted"
	ObsUnverifiable = "unverifiable"

	DecInspect = "needs_inspection"
	DecRepair  = "needs_repair"
	DecDrifted = "drifted"
)

// observedFile is the state of one relative path: absent, or its permission bits and git blob id.
type observedFile struct {
	exists bool
	mode   uint32
	blob   string
}

// witnessFile is one named target of a files witness. Blob is the git blob id, BlobAbsent for a missing target.
type witnessFile struct {
	Path   string `json:"path"`
	Exists bool   `json:"exists"`
	Mode   uint32 `json:"mode,omitempty"`
	Blob   string `json:"blob,omitempty"`
}

// familyDigest is the count and digest of one workspace family. Its paths are not retained.
type familyDigest struct {
	Count  int    `json:"count"`
	Digest string `json:"digest"`
}

type witnessRoot struct {
	Dev uint64 `json:"dev"`
	Ino uint64 `json:"ino"`
}

// inspectionWitness is the sealed body. Seal is "sha256:" plus the digest of the same body with Seal empty.
type inspectionWitness struct {
	Version     int           `json:"version"`
	Tier        string        `json:"tier"`
	ExecutionID string        `json:"executionId"`
	PreRef      string        `json:"preRef"`
	Root        witnessRoot   `json:"root"`
	Targets     []witnessFile `json:"targets,omitempty"`
	Branch      string        `json:"branch,omitempty"`
	Head        string        `json:"head,omitempty"`
	Index       *familyDigest `json:"index,omitempty"`
	Tracked     *familyDigest `json:"tracked,omitempty"`
	Untracked   *familyDigest `json:"untracked,omitempty"`
	Ignored     *familyDigest `json:"ignored,omitempty"`
	Seal        string        `json:"seal,omitempty"`
}

// inspectionRefusal names why a read could not be trusted. Its code is a fixed word, never a path.
type inspectionRefusal string

func (r inspectionRefusal) Error() string { return "inspection refused: " + string(r) }

func refuse(code string) error { return inspectionRefusal(code) }

func refusalCode(err error) string {
	var r inspectionRefusal
	if errors.As(err, &r) {
		return string(r)
	}
	return "read_error"
}

// inspectionRel accepts only a clean, slash-separated, workspace-relative path with no internal-state component, compared
// case-insensitively so a case-folding volume cannot reach .git or .lumencortex under another spelling.
func inspectionRel(p string) (string, bool) {
	if p == "" || path.IsAbs(p) || strings.Contains(p, `\`) {
		return "", false
	}
	clean := path.Clean(p)
	if clean != p || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", false
	}
	for _, part := range strings.Split(clean, "/") {
		if part == "" || strings.EqualFold(part, ".git") || strings.EqualFold(part, ".lumencortex") {
			return "", false
		}
	}
	return clean, true
}

func sealOf(w inspectionWitness) (string, error) {
	w.Seal = ""
	return digestOf(w)
}

func digestOf(w inspectionWitness) (string, error) {
	raw, err := json.Marshal(w)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// workspaceRoot is the resolved workspace and its identity; a witness is trusted only under the same root.
func (s *Service) workspaceRoot() (string, witnessRoot, error) {
	root, err := filepath.EvalSymlinks(s.workspace)
	if err != nil {
		return "", witnessRoot{}, refuse("root")
	}
	dev, ino, err := rootIdentity(root)
	if err != nil {
		return "", witnessRoot{}, refuse("root")
	}
	return root, witnessRoot{Dev: dev, Ino: ino}, nil
}

// readFiles reads the state of each relative path under the confined root, in input order.
func (s *Service) readFiles(ctx context.Context, root string, id witnessRoot, rels []string, budget *int64) ([]witnessFile, error) {
	out := make([]witnessFile, 0, len(rels))
	for _, rel := range rels {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if s.inStateDir(root, rel) {
			return nil, refuse("state_dir")
		}
		obs, err := readObservedFile(root, id, rel, budget)
		if err != nil {
			return nil, err
		}
		f := witnessFile{Path: rel, Exists: obs.exists, Mode: obs.mode, Blob: BlobAbsent}
		if obs.exists {
			f.Blob = obs.blob
		}
		out = append(out, f)
	}
	return out, nil
}

// aggregate folds the sorted state of a family of files into a digest and count, without retaining the paths.
func aggregate(files []witnessFile) familyDigest {
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	h := sha256.New()
	for _, f := range files {
		fmt.Fprintf(h, "%s\x00%t\x00%d\x00%s\n", f.Path, f.Exists, f.Mode, f.Blob)
	}
	return familyDigest{Count: len(files), Digest: hex.EncodeToString(h.Sum(nil))}
}

// inspectionGitArgs prefixes a fixed git command: no optional locks, no replace objects, no fsmonitor, no hooks, and the caller's own arguments only.
func inspectionGitArgs(args ...string) []string {
	return append([]string{
		"--no-optional-locks",
		"--no-replace-objects",
		"-c", "core.useReplaceRefs=false",
		"-c", "core.fsmonitor=false",
		"-c", "core.hooksPath=/dev/null",
		"-c", "core.quotePath=false",
	}, args...)
}

// inspectionGitEnv disables optional locks and lazy fetches for every inspection command.
var inspectionGitEnv = []string{"GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1"}

func (s *Service) gitOutput(ctx context.Context, args ...string) ([]byte, error) {
	raw, truncated, err := runBoundedExactEnv(ctx, s.workspace, MaxInspectionList, noReplaceGitEnv(inspectionGitEnv...), snapshotGit(), inspectionGitArgs(args...)...)
	if err != nil {
		return nil, refuse("git")
	}
	if truncated {
		return nil, refuse("list_truncated")
	}
	return raw, nil
}

// gitPaths lists the NUL-separated paths of a plumbing command, refusing forbidden or too many entries.
func (s *Service) gitPaths(ctx context.Context, args ...string) ([]string, error) {
	raw, err := s.gitOutput(ctx, args...)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, p := range strings.Split(string(raw), "\x00") {
		if p == "" {
			continue
		}
		rel, ok := inspectionRel(p)
		if !ok {
			return nil, refuse("forbidden_path")
		}
		out = append(out, rel)
	}
	if len(out) > MaxInspectionEntries {
		return nil, refuse("too_many_entries")
	}
	return out, nil
}

// workspaceState is what a workspace witness records, computed only by fixed git plumbing and confined reads.
type workspaceState struct {
	branch, head                   string
	index, tracked, untracked, ign familyDigest
}

func (s *Service) workspaceState(ctx context.Context, root string, id witnessRoot, budget *int64) (workspaceState, error) {
	var st workspaceState
	head, err := s.gitOutput(ctx, "rev-parse", "--verify", "-q", "HEAD")
	if err != nil {
		return st, refuse("head")
	}
	st.head = strings.TrimSpace(string(head))
	if st.head == "" {
		return st, refuse("head")
	}
	ref, err := s.gitOutput(ctx, "symbolic-ref", "-q", "HEAD")
	if err != nil {
		return st, refuse("branch")
	}
	st.branch = strings.TrimSpace(string(ref))
	if !strings.HasPrefix(st.branch, "refs/heads/") {
		return st, refuse("branch")
	}
	index, err := s.gitOutput(ctx, "ls-files", "-z", "--stage")
	if err != nil {
		return st, err
	}
	h := sha256.Sum256(index)
	st.index = familyDigest{Digest: hex.EncodeToString(h[:])}
	var rels []string
	for _, rec := range strings.Split(string(index), "\x00") {
		if rec == "" {
			continue
		}
		meta, p, ok := strings.Cut(rec, "\t")
		if !ok {
			return st, refuse("index")
		}
		fields := strings.Fields(meta)
		if len(fields) != 3 || fields[2] != "0" {
			return st, refuse("index_conflict")
		}
		rel, ok := inspectionRel(p)
		if !ok {
			return st, refuse("forbidden_path")
		}
		rels = append(rels, rel)
	}
	if len(rels) > MaxInspectionEntries {
		return st, refuse("too_many_entries")
	}
	st.index.Count = len(rels)
	tracked, err := s.readFiles(ctx, root, id, rels, budget)
	if err != nil {
		return st, err
	}
	st.tracked = aggregate(tracked)
	untrackedPaths, err := s.gitPaths(ctx, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return st, err
	}
	untracked, err := s.readFiles(ctx, root, id, untrackedPaths, budget)
	if err != nil {
		return st, err
	}
	st.untracked = aggregate(untracked)
	ignoredPaths, err := s.gitPaths(ctx, "ls-files", "-z", "--others", "--ignored", "--exclude-standard")
	if err != nil {
		return st, err
	}
	ignored, err := s.readFiles(ctx, root, id, ignoredPaths, budget)
	if err != nil {
		return st, err
	}
	st.ign = aggregate(ignored)
	return st, nil
}

// CaptureInspection builds the witness of one effect at admission. The pre-ref selects the tier: a "files:" ref is witnessed
// by its named targets, a "ws:" ref by the workspace; each is authenticated against its own ref. It returns nil, and the
// admission stores no witness, unless every fact was read through the confined reader and matches the recorded state.
func (s *Service) CaptureInspection(ctx context.Context, executionID, preRef string, f FilesSnapshot, ws WorkspaceSnapshot) json.RawMessage {
	if strings.TrimSpace(executionID) == "" {
		return nil
	}
	var w inspectionWitness
	var err error
	switch {
	case strings.HasPrefix(preRef, "files:"):
		w, err = s.captureFiles(ctx, executionID, preRef, f)
	case strings.HasPrefix(preRef, "ws:"):
		w, err = s.captureWorkspace(ctx, executionID, preRef, ws)
	default:
		return nil
	}
	if err != nil {
		return nil
	}
	seal, err := sealOf(w)
	if err != nil {
		return nil
	}
	w.Seal = seal
	raw, err := json.Marshal(w)
	if err != nil || len(raw) > MaxInspectionWitness {
		return nil
	}
	return raw
}

func (s *Service) captureFiles(ctx context.Context, executionID, preRef string, f FilesSnapshot) (inspectionWitness, error) {
	if !f.Complete || len(f.Files) == 0 || len(f.Files) > MaxInspectionTargets || f.Ref() != preRef {
		return inspectionWitness{}, refuse("pre_ref")
	}
	root, id, err := s.workspaceRoot()
	if err != nil {
		return inspectionWitness{}, err
	}
	budget := int64(MaxInspectionTotal)
	rels := make([]string, 0, len(f.Files))
	for _, fs := range f.Files {
		rel, ok := inspectionRel(fs.Path)
		if !ok {
			return inspectionWitness{}, refuse("forbidden_path")
		}
		rels = append(rels, rel)
	}
	targets, err := s.readFiles(ctx, root, id, rels, &budget)
	if err != nil {
		return inspectionWitness{}, err
	}
	for i, fs := range f.Files {
		t := targets[i]
		if fs.Blob == BlobAbsent {
			if t.Exists {
				return inspectionWitness{}, refuse("pre_state")
			}
		} else if !t.Exists || t.Blob != fs.Blob {
			return inspectionWitness{}, refuse("pre_state")
		}
	}
	return inspectionWitness{Version: InspectionVersion, Tier: tierFiles, ExecutionID: executionID, PreRef: preRef, Root: id, Targets: targets}, nil
}

func (s *Service) captureWorkspace(ctx context.Context, executionID, preRef string, ws WorkspaceSnapshot) (inspectionWitness, error) {
	if !ws.OK || !ws.Complete || ws.Ref() != preRef {
		return inspectionWitness{}, refuse("pre_ref")
	}
	root, id, err := s.workspaceRoot()
	if err != nil {
		return inspectionWitness{}, err
	}
	budget := int64(MaxInspectionTotal)
	st, err := s.workspaceState(ctx, root, id, &budget)
	if err != nil {
		return inspectionWitness{}, err
	}
	if st.head != ws.Head || st.branch != "refs/heads/"+ws.branch || !ws.MatchesWorkspace(s) {
		return inspectionWitness{}, refuse("head_mismatch")
	}
	return workspaceWitness(executionID, preRef, id, st), nil
}

func workspaceWitness(executionID, preRef string, id witnessRoot, st workspaceState) inspectionWitness {
	index, tracked, untracked, ignored := st.index, st.tracked, st.untracked, st.ign
	return inspectionWitness{Version: InspectionVersion, Tier: tierWorkspace, ExecutionID: executionID, PreRef: preRef, Root: id,
		Branch: st.branch, Head: st.head, Index: &index, Tracked: &tracked, Untracked: &untracked, Ignored: &ignored}
}

// decodeWitness strictly parses a stored witness and checks it against the execution and pre-ref it must describe.
func decodeWitness(executionID, preRef string, raw json.RawMessage) (inspectionWitness, string) {
	if len(raw) == 0 || len(raw) > MaxInspectionWitness {
		return inspectionWitness{}, "missing_witness"
	}
	var w inspectionWitness
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if !json.Valid(raw) || dec.Decode(&w) != nil {
		return inspectionWitness{}, "malformed_witness"
	}
	if w.Version != InspectionVersion {
		return inspectionWitness{}, "unsupported_witness"
	}
	if w.ExecutionID != executionID || w.PreRef != preRef {
		return inspectionWitness{}, "witness_mismatch"
	}
	seal, err := sealOf(w)
	if err != nil || seal != w.Seal {
		return inspectionWitness{}, "seal_mismatch"
	}
	switch w.Tier {
	case tierFiles:
		if w.Branch != "" || w.Head != "" || w.Index != nil || w.Tracked != nil || w.Untracked != nil || w.Ignored != nil {
			return inspectionWitness{}, "malformed_witness"
		}
		files := make([]FileState, 0, len(w.Targets))
		for i, t := range w.Targets {
			if _, ok := inspectionRel(t.Path); !ok || (i > 0 && w.Targets[i-1].Path >= t.Path) ||
				(t.Exists && (len(t.Blob) != 40 || t.Mode > 0777)) || (!t.Exists && (t.Blob != BlobAbsent || t.Mode != 0)) {
				return inspectionWitness{}, "malformed_witness"
			}
			files = append(files, FileState{Path: t.Path, Blob: t.Blob})
		}
		if len(files) == 0 || len(files) > MaxInspectionTargets || (FilesSnapshot{Files: files, Complete: true}).Ref() != preRef {
			return inspectionWitness{}, "ref_mismatch"
		}
	case tierWorkspace:
		if len(w.Targets) != 0 || w.Branch == "" || w.Head == "" || w.Index == nil || w.Tracked == nil || w.Untracked == nil || w.Ignored == nil {
			return inspectionWitness{}, "malformed_witness"
		}
		d, ok := strings.CutPrefix(w.PreRef, "ws:"+w.Head+":sha256:")
		if _, err := hex.DecodeString(d); !ok || len(d) != 64 || err != nil {
			return inspectionWitness{}, "ref_mismatch"
		}
	default:
		return inspectionWitness{}, "unsupported_witness"
	}
	return w, ""
}

// observeState reads the facts a witness records, under the same root identity the witness was taken under.
func (s *Service) observeState(ctx context.Context, w inspectionWitness) (inspectionWitness, error) {
	root, id, err := s.workspaceRoot()
	if err != nil {
		return inspectionWitness{}, err
	}
	if id != w.Root {
		return inspectionWitness{}, refuse("root_mismatch")
	}
	budget := int64(MaxInspectionTotal)
	switch w.Tier {
	case tierFiles:
		rels := make([]string, 0, len(w.Targets))
		for _, t := range w.Targets {
			rels = append(rels, t.Path)
		}
		targets, err := s.readFiles(ctx, root, id, rels, &budget)
		if err != nil {
			return inspectionWitness{}, err
		}
		return inspectionWitness{Version: InspectionVersion, Tier: tierFiles, ExecutionID: w.ExecutionID, PreRef: w.PreRef, Root: id, Targets: targets}, nil
	default:
		st, err := s.workspaceState(ctx, root, id, &budget)
		if err != nil {
			return inspectionWitness{}, err
		}
		return workspaceWitness(w.ExecutionID, w.PreRef, id, st), nil
	}
}

// classify compares the recorded and the observed state. Targets are counted against their own set: some changed but not
// all is a partial change; every target changed is an unattributed change. A workspace difference names its family.
func classify(w, cur inspectionWitness) (string, string, string) {
	if w.Tier == tierFiles {
		changed, missing := 0, 0
		for i, t := range w.Targets {
			c := cur.Targets[i]
			if c.Exists != t.Exists || c.Blob != t.Blob || c.Mode != t.Mode {
				changed++
				if t.Exists && !c.Exists {
					missing++
				}
			}
		}
		switch {
		case changed == 0:
			return ObsUnchanged, DecInspect, "bounded_match"
		case missing > 0:
			return ObsMissing, DecRepair, "missing_target"
		case changed == len(w.Targets):
			return ObsChanged, DecDrifted, "unattributed_change"
		default:
			return ObsChanged, DecRepair, "partial_change"
		}
	}
	switch {
	case cur.Head != w.Head:
		return ObsDrifted, DecDrifted, "head_changed"
	case cur.Branch != w.Branch:
		return ObsDrifted, DecDrifted, "branch_changed"
	case *cur.Index != *w.Index:
		return ObsChanged, DecDrifted, "index_changed"
	case *cur.Tracked != *w.Tracked:
		return ObsChanged, DecDrifted, "worktree_change"
	case *cur.Untracked != *w.Untracked:
		return ObsChanged, DecDrifted, "untracked_change"
	case *cur.Ignored != *w.Ignored:
		return ObsChanged, DecDrifted, "ignored_change"
	default:
		return ObsUnchanged, DecInspect, "bounded_match"
	}
}

// ObserveInspection recomputes a witness's facts and classifies the difference. Two samples must agree before a difference
// is reported; an unstable pair is drifted. It never grants execution and attributes no process.
func (s *Service) ObserveInspection(ctx context.Context, executionID, preRef string, raw json.RawMessage) (observation, decision, reason, digest string) {
	w, code := decodeWitness(executionID, preRef, raw)
	if code != "" {
		return ObsUnverifiable, DecInspect, code, ""
	}
	first, err := s.observeState(ctx, w)
	if err != nil {
		return ObsUnverifiable, DecInspect, refusalCode(err), ""
	}
	second, err := s.observeState(ctx, w)
	if err != nil {
		return ObsUnverifiable, DecInspect, refusalCode(err), ""
	}
	d1, err := digestOf(first)
	if err != nil {
		return ObsUnverifiable, DecInspect, "read_error", ""
	}
	d2, err := digestOf(second)
	if err != nil {
		return ObsUnverifiable, DecInspect, "read_error", ""
	}
	if d1 != d2 {
		return ObsDrifted, DecDrifted, "inconsistent_observation", d2
	}
	obs, dec, reason := classify(w, first)
	return obs, dec, reason, d1
}

// inStateDir reports whether the path a relative name denotes lies at or under the excluded private state directory.
func (s *Service) inStateDir(root, rel string) bool {
	if s.stateDir == "" {
		return false
	}
	state := s.stateDir
	if resolved, err := filepath.EvalSymlinks(state); err == nil {
		state = resolved
	}
	abs := filepath.Join(root, filepath.FromSlash(rel))
	// A case-insensitive volume must not let an alternate spelling reach private state.
	abs, state = strings.ToLower(abs), strings.ToLower(state)
	return abs == state || strings.HasPrefix(abs, state+string(filepath.Separator))
}

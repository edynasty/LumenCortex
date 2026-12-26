package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/edynasty/LumenCortex/internal/safefs"
	"github.com/edynasty/LumenCortex/protocol"
)

// The workspace tool policy (Host API 1.1, HP-P1C C3) is Core's own record of the tool ids the user
// switched off. It is deny-only by construction: a policy can remove a tool from every run's catalog
// and can never add one, so it is safe to read from project content and never needs to be trusted to
// widen anything. Its authority is the fixed per-user policy root (or an explicit host
// RepoDir), independent of global and project database settings.
const (
	// ToolPolicyLegacyPath is the Desktop file Core imports once, relative to the workspace.
	ToolPolicyLegacyPath = ".lumencortex/tool-permissions.json"
	// MaxToolPolicyDisabledToolIDs bounds one policy's disabled ids (deduplicated).
	MaxToolPolicyDisabledToolIDs = 512
	// MaxToolPolicyNameBytes bounds one tool id.
	MaxToolPolicyNameBytes = 128
	// MaxToolPolicyLegacyBytes bounds the imported Desktop file.
	MaxToolPolicyLegacyBytes = 128 << 10
	// MaxToolPolicyFileBytes bounds the stored policy file.
	MaxToolPolicyFileBytes = 1 << 20

	toolPolicyFileName       = "tool-policy.json"
	toolPolicyMarkerFileName = "tool-policy.migration"
	toolPolicyVersion        = 1
)

// Tool policy outcomes a Host must distinguish. A read that cannot prove the policy fails closed
// (ErrToolPolicyUnavailable) instead of reporting "no tools disabled", which would widen authority.
var (
	ErrToolPolicyUnavailable   = errors.New("the workspace tool policy cannot be read")
	ErrToolPolicyInvalid       = errors.New("the workspace tool policy is not valid")
	ErrToolPolicyConflict      = errors.New("the workspace tool policy revision changed")
	ErrToolPolicySourceChanged = errors.New("the legacy tool permissions file changed after it was imported")
)

var toolPolicyIDPattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

// Local outcome strings a Host reports; they are part of the Host API 1.1 view, not Core's state.
const (
	ToolPolicySourceDefault = "default" // no policy recorded and no legacy file
	ToolPolicySourceLegacy  = "legacy"  // read from the Desktop file, not imported yet
	ToolPolicySourceCore    = "core"    // Core's own record
)

// ToolPolicy is the workspace's effective tool policy as Core reads it now.
type ToolPolicy struct {
	// Revision advances on every Core write. Zero means Core holds no record yet.
	Revision int64
	// DisabledToolIDs are the tools removed from every run, canonical and sorted.
	DisabledToolIDs []string
	// Source says where this policy came from (ToolPolicySource*).
	Source string
	// LegacyPath is the workspace-relative Desktop file this policy superseded, "" when none.
	LegacyPath string
	// LegacyDigest is the digest of that file when Core last recorded it, "" when none.
	LegacyDigest string
	// LegacyChanged reports the Desktop file no longer matches LegacyDigest. Mutations are refused
	// while it is true: a second writer is active, and silently adopting either version could lose
	// the user's denials.
	LegacyChanged bool
}

// toolPolicyFile is the on-disk record. Digest detects an external edit that does not recompute it.
type toolPolicyFile struct {
	Version         int      `json:"version"`
	Revision        int64    `json:"revision"`
	DisabledToolIDs []string `json:"disabledToolIds"`
	Source          string   `json:"source"`
	LegacyPath      string   `json:"legacyPath,omitempty"`
	LegacyDigest    string   `json:"legacyDigest,omitempty"`
	MigratedAt      string   `json:"migratedAt,omitempty"`
	CustomDigest    string   `json:"customDigest,omitempty"` // pre-upgrade custom record already carried
	Digest          string   `json:"digest"`
}

// toolPolicyMarker records that a stored policy superseded project content, so its deletion is
// detected and fails closed instead of silently re-importing a changed source.
type toolPolicyMarker struct {
	SourcePath   string `json:"sourcePath"`
	SourceDigest string `json:"sourceDigest"`
	Revision     int64  `json:"revision"`
	ImportedAt   string `json:"importedAt"`
}

// ToolPolicyCommit is a validated policy change prepared outside a Host's mutation guard and
// committed inside it. Its fields are Core's, so a caller can only commit what it prepared.
type ToolPolicyCommit struct {
	expected int64
	disabled []string
	legacy   string
	migrated bool
}

// toolPolicyMu serializes policy commits in this process: the revision compare-and-swap below is
// meaningful only when two commits cannot interleave. Policy writes are rare, so one lock is enough;
// a second Core process writing the same workspace is detected by the revision and digest checks,
// not prevented (P1C does not promise cross-process CAS).
var toolPolicyMu sync.Mutex

// WorkspaceToolPolicy lets a client preview the default workspace policy
// before the first turn without opening a database or importing legacy state.
func WorkspaceToolPolicy(ctx context.Context, workspace string) (ToolPolicy, error) {
	canonical, loc, err := locateState(ctx, Options{Workspace: workspace})
	if err != nil {
		return ToolPolicy{}, err
	}
	p, err := readToolPolicy(ctx, canonical, loc.policyDir)
	return p.ToolPolicy, err
}

// ToolPolicy reads the workspace's effective policy. It never writes: a Host that is not performing
// an authorized mutation must not change Core state, so an unimported Desktop file is reported as-is
// (deny-only, so reading it cannot widen authority) and imported later by UpdateToolPolicy.
func (e *Engine) ToolPolicy(ctx context.Context) (ToolPolicy, error) {
	p, err := readToolPolicy(ctx, e.projectID(), e.policyDir)
	return p.ToolPolicy, err
}

type effectiveToolPolicy struct {
	ToolPolicy
	customDigest string
}

func readToolPolicy(ctx context.Context, workspace string, location toolPolicyLocation) (effectiveToolPolicy, error) {
	if err := ctx.Err(); err != nil {
		return effectiveToolPolicy{}, err
	}
	legacy := filepath.Join(workspace, legacyDirName)
	stored, ok, err := location.stored()
	if err == nil && !ok && location.dir != legacy {
		// Honor pre-existing legacy denials until the first central commit.
		if err := checkStateEntry(legacy, true); err != nil {
			return effectiveToolPolicy{}, fmt.Errorf("%w: %v", ErrToolPolicyUnavailable, err)
		}
		stored, ok, err = readStoredToolPolicy(legacy)
	}
	if err != nil {
		return effectiveToolPolicy{}, err
	}
	if ok {
		changed, err := legacyPolicyChanged(workspace, stored.LegacyDigest)
		if err != nil {
			return effectiveToolPolicy{}, err
		}
		return effectiveToolPolicy{ToolPolicy: ToolPolicy{
			Revision: stored.Revision, DisabledToolIDs: stored.DisabledToolIDs, Source: stored.Source,
			LegacyPath: stored.LegacyPath, LegacyDigest: stored.LegacyDigest, LegacyChanged: changed,
		}, customDigest: stored.CustomDigest}, nil
	}
	ids, digest, exists, err := readLegacyToolPermissions(workspace)
	if err != nil {
		return effectiveToolPolicy{}, fmt.Errorf("%w: %v", ErrToolPolicyUnavailable, err)
	}
	if !exists {
		return effectiveToolPolicy{ToolPolicy: ToolPolicy{Source: ToolPolicySourceDefault}}, nil
	}
	return effectiveToolPolicy{ToolPolicy: ToolPolicy{DisabledToolIDs: ids, Source: ToolPolicySourceLegacy, LegacyPath: ToolPolicyLegacyPath, LegacyDigest: digest}}, nil
}

func readStoredToolPolicy(dir string) (toolPolicyFile, bool, error) {
	p, ok, err := readToolPolicyFile(dir)
	if err != nil || ok {
		return p, ok, err
	}
	marker, err := readToolPolicyMarker(dir)
	if err == nil && marker != nil {
		// An imported policy may not silently revert to a changed project file.
		err = fmt.Errorf("%w: the imported policy is missing", ErrToolPolicyUnavailable)
	}
	return toolPolicyFile{}, false, err
}

// UpdateToolPolicy is the one Core write path. Preparation (reading the current state and parsing
// project content) runs outside any Host guard; only CommitToolPolicy, the revision check and the
// atomic write, must be covered by it. A Host running the two steps separately gets the same result.
func (e *Engine) UpdateToolPolicy(ctx context.Context, expectedRevision int64, disabled []string) (ToolPolicy, error) {
	commit, err := e.PrepareToolPolicy(ctx, expectedRevision, disabled)
	if err != nil {
		return ToolPolicy{}, err
	}
	return e.CommitToolPolicy(ctx, commit)
}

// PrepareToolPolicy validates a policy change and reads the state it applies to. It writes nothing.
func (e *Engine) PrepareToolPolicy(ctx context.Context, expectedRevision int64, disabled []string) (*ToolPolicyCommit, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if expectedRevision < 0 {
		return nil, fmt.Errorf("%w: expectedRevision must not be negative", ErrToolPolicyInvalid)
	}
	ids, err := normalizeToolPolicyIDs(disabled)
	if err != nil {
		return nil, err
	}
	current, err := e.ToolPolicy(ctx)
	if err != nil {
		return nil, err
	}
	if current.LegacyChanged {
		return nil, ErrToolPolicySourceChanged
	}
	if current.Revision != expectedRevision {
		return nil, fmt.Errorf("%w: expected revision %d, current %d", ErrToolPolicyConflict, expectedRevision, current.Revision)
	}
	commit := &ToolPolicyCommit{expected: expectedRevision, disabled: ids, legacy: current.LegacyDigest, migrated: current.LegacyDigest != ""}
	return commit, nil
}

// CommitToolPolicy applies a prepared change. The revision compare-and-swap, the migration marker and
// the atomic policy write are the bounded irreversible step a Host guard must cover.
func (e *Engine) CommitToolPolicy(ctx context.Context, commit *ToolPolicyCommit) (ToolPolicy, error) {
	if commit == nil {
		return ToolPolicy{}, ErrToolPolicyInvalid
	}
	toolPolicyMu.Lock()
	defer toolPolicyMu.Unlock()
	if err := ctx.Err(); err != nil {
		return ToolPolicy{}, err
	}
	current, err := readToolPolicy(ctx, e.projectID(), e.policyDir)
	if err != nil {
		return ToolPolicy{}, err
	}
	if current.LegacyChanged || current.LegacyDigest != commit.legacy {
		return ToolPolicy{}, ErrToolPolicySourceChanged
	}
	revision := current.Revision
	if revision != commit.expected {
		return ToolPolicy{}, fmt.Errorf("%w: expected revision %d, current %d", ErrToolPolicyConflict, commit.expected, revision)
	}
	next := &toolPolicyFile{
		Version: toolPolicyVersion, Revision: revision + 1, DisabledToolIDs: commit.disabled,
		Source: ToolPolicySourceCore, CustomDigest: current.customDigest,
	}
	if commit.migrated {
		next.LegacyPath, next.LegacyDigest = ToolPolicyLegacyPath, commit.legacy
		next.MigratedAt = time.Now().UTC().Format(time.RFC3339)
		if err := writeToolPolicyMarker(e.policyDir.dir, &toolPolicyMarker{
			SourcePath: ToolPolicyLegacyPath, SourceDigest: commit.legacy, Revision: next.Revision,
			ImportedAt: next.MigratedAt,
		}); err != nil {
			return ToolPolicy{}, err
		}
	}
	if err := writeToolPolicyFile(e.policyDir.dir, next); err != nil {
		return ToolPolicy{}, err
	}
	return ToolPolicy{
		Revision: next.Revision, DisabledToolIDs: next.DisabledToolIDs, Source: next.Source,
		LegacyPath: next.LegacyPath, LegacyDigest: next.LegacyDigest,
	}, nil
}

// readToolPolicyFile reads Core's record without writing. A corrupt or externally edited record fails
// closed: it must never be reported as an empty policy.
func readToolPolicyFile(repoDir string) (toolPolicyFile, bool, error) {
	raw, err := safefs.ReadRegular(filepath.Join(repoDir, toolPolicyFileName), nil, MaxToolPolicyFileBytes)
	if errors.Is(err, os.ErrNotExist) {
		return toolPolicyFile{}, false, nil
	}
	if errors.Is(err, safefs.ErrLimit) {
		return toolPolicyFile{}, false, fmt.Errorf("%w: the stored policy exceeds its size limit", ErrToolPolicyUnavailable)
	}
	if err != nil {
		return toolPolicyFile{}, false, fmt.Errorf("%w: %v", ErrToolPolicyUnavailable, err)
	}
	var f toolPolicyFile
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return toolPolicyFile{}, false, fmt.Errorf("%w: the stored policy does not decode", ErrToolPolicyUnavailable)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return toolPolicyFile{}, false, fmt.Errorf("%w: the stored policy has trailing data", ErrToolPolicyUnavailable)
	}
	if f.Version != toolPolicyVersion || f.Revision < 1 || f.Digest != toolPolicyFileDigest(&f) {
		return toolPolicyFile{}, false, fmt.Errorf("%w: the stored policy is corrupt or was edited outside Core", ErrToolPolicyUnavailable)
	}
	ids, err := normalizeToolPolicyIDs(f.DisabledToolIDs)
	if err != nil || !slices.Equal(ids, f.DisabledToolIDs) {
		return toolPolicyFile{}, false, fmt.Errorf("%w: the stored policy holds invalid tool ids", ErrToolPolicyUnavailable)
	}
	if f.LegacyPath != "" && f.LegacyPath != ToolPolicyLegacyPath {
		return toolPolicyFile{}, false, fmt.Errorf("%w: the stored policy names an unknown source", ErrToolPolicyUnavailable)
	}
	return f, true, nil
}

func toolPolicyFileDigest(f *toolPolicyFile) string {
	body := *f
	body.Digest = ""
	raw, _ := json.Marshal(body)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func readToolPolicyMarker(repoDir string) (*toolPolicyMarker, error) {
	raw, err := safefs.ReadRegular(filepath.Join(repoDir, toolPolicyMarkerFileName), nil, MaxToolPolicyFileBytes)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrToolPolicyUnavailable, err)
	}
	var m toolPolicyMarker
	if err := json.Unmarshal(raw, &m); err != nil || m.SourcePath != ToolPolicyLegacyPath {
		return nil, fmt.Errorf("%w: the migration marker does not decode", ErrToolPolicyUnavailable)
	}
	return &m, nil
}

func writeToolPolicyFile(dir string, f *toolPolicyFile) error {
	f.Digest = toolPolicyFileDigest(f)
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return writeToolPolicyAtomic(filepath.Join(dir, toolPolicyFileName), append(raw, '\n'))
}

func writeToolPolicyMarker(dir string, m *toolPolicyMarker) error {
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return writeToolPolicyAtomic(filepath.Join(dir, toolPolicyMarkerFileName), append(raw, '\n'))
}

// legacyPolicyChanged reports whether the desktop file still matches what Core recorded. An absent
// file after an import is treated as a change: the evidence Core migrates from is gone.
func legacyPolicyChanged(workspace, recorded string) (bool, error) {
	_, digest, exists, err := readLegacyToolPermissions(workspace)
	if err != nil {
		return false, fmt.Errorf("%w: %v", ErrToolPolicyUnavailable, err)
	}
	if recorded == "" {
		return exists, nil
	}
	if !exists {
		return true, nil
	}
	return digest != recorded, nil
}

// readLegacyToolPermissions validates the Desktop file without writing anything: the workspace's
// canonical layout, a regular non-symlinked file, a bounded size, and the documented deny-only shape.
// workspace must be the canonical workspace the Engine's state is bound to (Engine.projectID), never
// the path the Engine was opened through: an alias would fail the resolved-path check below, and an
// alias retargeted after Open would name another workspace's file (HP1C-ACC-F01).
func readLegacyToolPermissions(workspace string) (ids []string, digest string, exists bool, err error) {
	if workspace == "" {
		return nil, "", false, errors.New("the workspace is unknown")
	}
	dir := filepath.Join(workspace, filepath.Dir(ToolPolicyLegacyPath))
	path := filepath.Join(workspace, ToolPolicyLegacyPath)
	dirInfo, err := os.Lstat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, "", false, nil
		}
		return nil, "", false, err
	}
	if !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 {
		return nil, "", false, fmt.Errorf("%s is not a plain directory", filepath.Dir(ToolPolicyLegacyPath))
	}
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, "", false, nil
		}
		return nil, "", false, err
	}
	if !info.Mode().IsRegular() {
		return nil, "", false, fmt.Errorf("%s is not a regular file", ToolPolicyLegacyPath)
	}
	if info.Size() > MaxToolPolicyLegacyBytes {
		return nil, "", false, fmt.Errorf("%s exceeds its size limit", ToolPolicyLegacyPath)
	}
	raw, err := safefs.ReadRegular(path, info, MaxToolPolicyLegacyBytes)
	if err != nil {
		return nil, "", false, err
	}
	// The file cannot have become a symlink or left the workspace between the checks above: the
	// resolved path must still be exactly the workspace's file.
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != path {
		return nil, "", false, fmt.Errorf("%s escapes the workspace", ToolPolicyLegacyPath)
	}
	var doc struct {
		Disabled []string `json:"disabled"`
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		return nil, "", false, fmt.Errorf("%s is not the documented deny-only shape", ToolPolicyLegacyPath)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, "", false, fmt.Errorf("%s has trailing data", ToolPolicyLegacyPath)
	}
	ids, err = normalizeToolPolicyIDs(doc.Disabled)
	if err != nil {
		return nil, "", false, err
	}
	sum := sha256.Sum256(raw)
	return ids, hex.EncodeToString(sum[:]), true, nil
}

// normalizeToolPolicyIDs validates, canonicalizes, deduplicates and sorts one policy's ids.
func normalizeToolPolicyIDs(ids []string) ([]string, error) {
	if len(ids) > MaxToolPolicyDisabledToolIDs {
		return nil, fmt.Errorf("%w: at most %d tools may be disabled", ErrToolPolicyInvalid, MaxToolPolicyDisabledToolIDs)
	}
	out := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		name := strings.TrimSpace(id)
		if name == "" {
			continue
		}
		if !toolPolicyIDPattern.MatchString(name) {
			return nil, fmt.Errorf("%w: %q is not a tool id", ErrToolPolicyInvalid, bounded(name))
		}
		name = protocol.CanonicalToolName(name)
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	slices.Sort(out)
	return out, nil
}

func bounded(s string) string {
	if len(s) > 32 {
		return s[:32] + "…"
	}
	return s
}

// writeToolPolicyAtomic writes one state file through a temporary name so a crash leaves either the
// old file or the new one.
func writeToolPolicyAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, ".tool-policy-*")
	if err != nil {
		return err
	}
	name := temp.Name()
	defer os.Remove(name)
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

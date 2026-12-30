package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/agyimport"
	"github.com/edynasty/LumenCortex/internal/opencodeimport"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/pluginapi"
)

const (
	maxHostImportBytes   = 64 << 20
	maxHostImportEntries = 8192
)

var (
	ErrHostImportChanged     = errors.New("import source changed")
	ErrHostImportDenied      = errors.New("import refused by hook")
	ErrHostImportUnsupported = errors.New("controlled import is unavailable")
)

type importFileStamp struct {
	Device, Inode           uint64
	Size, Modified, Changed int64
}

// HostImportEntry is a selection from a running source, never constructed from
// a client path. Identity locates the file; Revision also binds the source's
// session ID and the observed file identity. Neither is itself a wire handle.
type HostImportEntry struct {
	Identity, Revision string
	Title              string
	Children           int
	WorkspaceMatch     bool
	AlreadyImported    bool
	SourceChanged      bool

	engine           *Engine
	source, sourceID string
	root, rel        string
	generation       uint64
	stamp            importFileStamp
	composite        bool
}

type HostImportCatalog struct {
	Generation uint64
	Entries    []HostImportEntry
	Omitted    bool
}

// Reject noncanonical spellings before any Clean, Join or access to the
// filesystem. An API1 source can list absolute paths or paths under its root.
func validImportPath(path string) bool {
	if path == "" || len(path) > 4096 || !utf8.ValidString(path) || strings.ContainsAny(path, "\\:") {
		return false
	}
	for _, part := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if part == "" || part == "." || part == ".." || strings.TrimSpace(part) != part ||
			strings.EqualFold(part, ".git") || strings.EqualFold(part, ".lumencortex") {
			return false
		}
		for _, r := range part {
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
				return false
			}
		}
	}
	return true
}

func importRelative(root, path string) (string, bool) {
	if !validImportPath(path) {
		return "", false
	}
	if filepath.IsAbs(path) {
		return strings.CutPrefix(path, root+"/")
	}
	return path, len(root)+1+len(path) <= 4096
}

func checkedImportRoot(path string) (*safefs.Root, error) {
	if !filepath.IsAbs(path) || !validImportPath(path) {
		return nil, ErrImportSourceNotFound
	}
	root, err := openImportRoot(path)
	if err != nil && !errors.Is(err, ErrHostImportUnsupported) {
		return nil, ErrImportSourceNotFound
	}
	return root, err
}

// HostImportAvailable reports actual root availability without asking the
// converter to read any session or exposing the directory to a client.
func (e *Engine) HostImportAvailable(source string) bool {
	src, err := e.importSource(source)
	if err != nil {
		return false
	}
	root, err := checkedImportRoot(src.info.DefaultRoot)
	if err != nil {
		return false
	}
	root.Close()
	return true
}

func importFingerprint(value any) string {
	b, _ := json.Marshal(value)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Only the built-in OpenCode reader can select a record rather than a single
// transcript file. Pin its backing inode here, not the size or timestamp of
// unrelated sessions in the same database. Selected records are checked below.
func importStamp(root *safefs.Root, rel string, composite bool) (importFileStamp, error) {
	limit := int64(maxHostImportBytes)
	if composite {
		backing, ok := opencodeimport.BackingFile(rel)
		if !ok {
			return importFileStamp{}, ErrImportSourceNotFound
		}
		if backing != rel {
			limit = 64 << 30
		}
		rel = backing
	}
	f, _, err := root.OpenRegular(rel, limit)
	if err != nil {
		return importFileStamp{}, ErrImportSourceNotFound
	}
	defer f.Close()
	stamp, err := importFileIdentity(f, limit)
	if composite {
		stamp.Size, stamp.Modified, stamp.Changed = 0, 0, 0
	}
	return stamp, err
}

// HostImportEntries rebuilds a bounded, deterministic snapshot from API1
// metadata. Paging and entry authentication are per-facade Host concerns.
func (e *Engine) HostImportEntries(ctx context.Context, source string, all bool, query string) (HostImportCatalog, error) {
	var out HostImportCatalog
	gen, ok := e.HostImportGeneration(source)
	if !ok {
		return out, ErrImportSourceNotFound
	}
	src, err := e.importSource(source)
	if err != nil {
		return out, err
	}
	path := src.info.DefaultRoot
	root, err := checkedImportRoot(path)
	if err != nil {
		return out, err
	}
	defer root.Close()
	_, composite := src.source.(opencodeimport.Plugin)
	found, err := e.listImportSource(ctx, src, path)
	if err != nil {
		return out, err
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if len(found) > maxHostImportEntries {
		found = found[:maxHostImportEntries]
		out.Omitted = true
	}
	// The slice belongs to the source; never sort it in place.
	found = append([]pluginapi.ImportSourceSession(nil), found...)
	sort.Slice(found, func(i, j int) bool {
		a, b := found[i], found[j]
		if !a.UpdatedAt.Equal(b.UpdatedAt) {
			return a.UpdatedAt.After(b.UpdatedAt)
		}
		if a.ID != b.ID {
			return a.ID < b.ID
		}
		return a.Path < b.Path
	})
	out.Generation = gen
	query = strings.ToLower(strings.TrimSpace(query))
	seen := make(map[string]bool, len(found))
	for _, s := range found {
		if err := ctx.Err(); err != nil {
			return HostImportCatalog{}, err
		}
		rel, valid := importRelative(path, s.Path)
		if !valid || seen[rel] || s.Children < 0 || s.ID == "" || len(s.ID) > maxImportIDBytes ||
			!utf8.ValidString(s.ID) || strings.ContainsRune(s.ID, 0) {
			out.Omitted = true
			continue
		}
		seen[rel] = true
		match, include := e.matchImportSession(s, all, query)
		if !include {
			continue
		}
		stamp, err := importStamp(root, rel, composite)
		if err != nil {
			out.Omitted = true
			continue
		}
		entry := HostImportEntry{
			engine: e, source: source, sourceID: s.ID, root: path, rel: rel, stamp: stamp, generation: gen, composite: composite,
			Identity: importFingerprint([]string{path, rel}),
			Revision: importFingerprint([]any{s.ID, s.Title, s.Cwd, s.Children, s.UpdatedAt.UnixNano(), stamp}),
			Title:    s.Title, Children: s.Children, WorkspaceMatch: match,
		}
		ref, err := e.importRef(ctx, source, s.ID, stamp.Size, "")
		if err != nil {
			return HostImportCatalog{}, err
		}
		if ref != nil {
			if err := e.HostSessionAccess(ctx, ref.SessionID); err != nil {
				if !errors.Is(err, session.ErrFenced) {
					return HostImportCatalog{}, err
				}
				out.Omitted = true
				continue
			}
			entry.AlreadyImported, entry.SourceChanged = true, !composite && ref.SourceChanged
		}
		out.Entries = append(out.Entries, entry)
	}
	if current, ok := e.HostImportGeneration(source); !ok || current != gen {
		return HostImportCatalog{}, ErrImportSourceNotFound
	}
	return out, nil
}

// Hash only the selected regular file, from one descriptor, under both
// a stat limit and a streaming limit. Detect in-place changes during reads.
func importDigest(root *safefs.Root, rel string, stamp importFileStamp) (string, error) {
	f, _, err := root.OpenRegular(rel, maxHostImportBytes)
	if err != nil {
		return "", ErrImportSourceNotFound
	}
	defer f.Close()
	if before, err := importFileIdentity(f, maxHostImportBytes); err != nil || before != stamp {
		return "", ErrHostImportChanged
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, stamp.Size+1))
	if err != nil || n != stamp.Size {
		return "", ErrHostImportChanged
	}
	if after, err := importFileIdentity(f, maxHostImportBytes); err != nil || after != stamp {
		return "", ErrHostImportChanged
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// HostImportChanged checks equal-size edits for previously imported sessions
// on the requested page only. Listing a new source never reads its bodies here.
func (e *Engine) HostImportChanged(ctx context.Context, entry HostImportEntry) (bool, error) {
	if entry.engine != e {
		return false, ErrImportSourceNotFound
	}
	if !entry.AlreadyImported || entry.SourceChanged {
		return entry.SourceChanged, nil
	}
	root, err := checkedImportRoot(entry.root)
	if err != nil {
		return false, err
	}
	defer root.Close()
	digest, size, err := entry.content(ctx, root, entry.rel, entry.stamp)
	if err != nil {
		return false, err
	}
	ref, err := e.importRef(ctx, entry.source, entry.sourceID, size, digest)
	if err != nil {
		return false, err
	}
	if ref == nil {
		return false, ErrHostImportChanged
	}
	return ref.SourceChanged, nil
}

// HostImportPlan is an opaque, already converted tree. Only a commit request
// can prepare one; preview cannot run a hook or obtain a commit object.
type HostImportPlan struct {
	entry   HostImportEntry
	plan    importPlan
	files   map[string]importFileStamp
	records map[string]string
}

// Compare the bytes of this logical transcript, never the whole SQLite file or
// just the metadata JSON. An opaque handle cannot name a user-supplied path.
func (entry HostImportEntry) content(ctx context.Context, root *safefs.Root, rel string, stamp importFileStamp) (string, int64, error) {
	if !entry.composite {
		digest, err := importDigest(root, rel, stamp)
		return digest, stamp.Size, err
	}
	digest, size, err := opencodeimport.Snapshot(ctx, pluginapi.ImportLoadRequest{Root: entry.root, Path: filepath.Join(entry.root, rel)})
	if err != nil {
		return "", 0, err
	}
	if size < 0 || size > maxHostImportBytes {
		return "", 0, safefs.ErrLimit
	}
	return digest, size, nil
}

func (e *Engine) HostPreviewImport(ctx context.Context, entry HostImportEntry) (ImportPreview, error) {
	p, err := e.planHostImport(ctx, entry, "", false)
	if err != nil {
		return ImportPreview{}, err
	}
	return p.plan.preview, nil
}

// HostPrepareImport runs the veto hooks and the bounded source call outside
// the Host effect barrier. expectedSHA256 is the unprefixed native digest.
func (e *Engine) HostPrepareImport(ctx context.Context, entry HostImportEntry, expectedSHA256 string) (*HostImportPlan, error) {
	return e.planHostImport(ctx, entry, expectedSHA256, true)
}

func (e *Engine) planHostImport(ctx context.Context, entry HostImportEntry, expected string, commit bool) (*HostImportPlan, error) {
	if entry.engine != e {
		return nil, ErrImportSourceNotFound
	}
	p := &HostImportPlan{entry: entry, files: map[string]importFileStamp{entry.rel: entry.stamp}}
	if err := p.check(ctx); err != nil {
		return nil, err
	}
	path := filepath.Join(entry.root, entry.rel)
	if commit {
		if err := e.hooks.beforeSessionImport(ctx, pluginapi.BeforeSessionImportRequest{
			Source: entry.source, Workspace: e.workspace, Root: entry.root, Path: path,
		}); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, ErrHostImportDenied
		}
	}
	root, err := checkedImportRoot(entry.root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	digest, size, err := entry.content(ctx, root, entry.rel, entry.stamp)
	if err != nil {
		return nil, err
	}
	// AGY stores child transcripts independently of their parent. The preview
	// token covers the selected tree, while provenance keeps each file's hash.
	tree := entry.source == agyimport.SourceID
	if !tree && expected != "" && expected != digest {
		return nil, ErrHostImportChanged
	}
	// API1's trusted converter takes a path, not a reader. Bind its *one*
	// returned bundle to the controlled read and verify every child as well.
	p.plan, err = e.planImport(ctx, entry.source, entry.root, path, func(b *pluginapi.ImportBundle) error {
		rel, valid := importRelative(entry.root, b.Root.Path)
		if !valid || rel != entry.rel || b.Root.SourceID != entry.sourceID {
			return ErrImportSourceNotFound
		}
		if b.Root.SHA256 != digest || b.Root.Size != size {
			return ErrHostImportChanged
		}
		if entry.composite {
			p.records = map[string]string{rel: digest}
		}
		var children [][5]string
		remaining := int64(2*maxHostImportBytes) - size
		for _, child := range b.Children {
			if err := ctx.Err(); err != nil {
				return err
			}
			rel, valid := importRelative(entry.root, child.Path)
			if !valid {
				return ErrImportSourceNotFound
			}
			stamp, err := importStamp(root, rel, entry.composite)
			if err != nil {
				return err
			}
			if child.Size < 0 || child.Size > remaining {
				return safefs.ErrLimit
			}
			sha, n, err := entry.content(ctx, root, rel, stamp)
			if err != nil {
				return err
			}
			if child.SHA256 != sha || child.Size != n {
				return ErrHostImportChanged
			}
			remaining -= n
			if tree {
				children = append(children, [5]string{child.SourceID, child.Key, child.ParentKey, rel, sha})
			}
			if entry.composite {
				p.records[rel] = sha
			}
			p.files[rel] = stamp
		}
		if tree {
			digest = importFingerprint([]any{digest, children, b.ChildrenSkipped})
			if expected != "" && expected != digest {
				return ErrHostImportChanged
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := p.check(ctx); err != nil {
		return nil, err
	}
	if tree {
		p.plan.preview.SHA256 = digest
	}
	return p, nil
}

// Reopen from /, not an earlier directory handle: replacing any ancestor
// while the converter ran must not turn an old selection into a new one.
func (p *HostImportPlan) check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	e := p.entry.engine
	if gen, ok := e.HostImportGeneration(p.entry.source); !ok || gen != p.entry.generation {
		return ErrImportSourceNotFound
	}
	root, err := checkedImportRoot(p.entry.root)
	if err != nil {
		return err
	}
	defer root.Close()
	for rel, want := range p.files {
		stamp, err := importStamp(root, rel, p.entry.composite)
		if err != nil {
			return err
		}
		if stamp != want {
			return ErrHostImportChanged
		}
		if digest, ok := p.records[rel]; ok {
			current, _, err := p.entry.content(ctx, root, rel, stamp)
			if err != nil {
				return err
			}
			if current != digest {
				return ErrHostImportChanged
			}
		}
	}
	for _, item := range p.plan.items {
		if err := e.HostSessionAccess(ctx, item.Session.ID); err != nil {
			return err
		}
	}
	return nil
}

// Commit is the only effect, called inside the Host grant barrier. Recheck
// identities but never ask a plugin to load a second, potentially different tree.
func (p *HostImportPlan) Commit(ctx context.Context) (ImportResult, error) {
	if p == nil || p.entry.engine == nil || len(p.plan.items) == 0 {
		return ImportResult{}, ErrInvalidImportBundle
	}
	if err := p.check(ctx); err != nil {
		return ImportResult{}, err
	}
	return p.entry.engine.commitImportPlan(ctx, p.plan)
}

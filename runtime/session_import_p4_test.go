//go:build unix

package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/pluginapi"
	"golang.org/x/sys/unix"
)

// This API1 source deliberately separates its catalogue from its converter,
// so bad metadata and a change during conversion can be exercised directly.
type p4ImportTestSource struct {
	fakeSource
	root       string
	hooks      atomic.Int32
	onLoad     func() error
	beforeLoad func() error
}

func (s *p4ImportTestSource) Manifest() pluginapi.Manifest {
	return probeManifest(s.id, pluginapi.CapabilitySessionImport, pluginapi.CapabilityBeforeSessionImport)
}

func (s *p4ImportTestSource) ImportSource() pluginapi.ImportSourceInfo {
	return pluginapi.ImportSourceInfo{ID: s.source, Name: "Test source", Converter: 1, DefaultRoot: s.root}
}

func (s *p4ImportTestSource) Start(_ context.Context, h pluginapi.Host) error {
	return h.RegisterBeforeSessionImportHook(pluginapi.BeforeSessionImportHook{
		Policy: pluginapi.HookFailClosed,
		Handle: func(_ context.Context, r pluginapi.BeforeSessionImportRequest) error {
			s.hooks.Add(1)
			if r.Source != s.source || r.Root != s.root || r.Path != s.sessions[0].Path {
				return errors.New("unexpected selection")
			}
			if s.beforeLoad != nil {
				return s.beforeLoad()
			}
			return nil
		},
	})
}

func (s *p4ImportTestSource) LoadSession(ctx context.Context, r pluginapi.ImportLoadRequest) (*pluginapi.ImportBundle, error) {
	if s.onLoad != nil {
		if err := s.onLoad(); err != nil {
			return nil, err
		}
	}
	return s.fakeSource.LoadSession(ctx, r)
}

func p4SetImportBytes(t *testing.T, transcript *pluginapi.ImportTranscript, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(text))
	transcript.Path, transcript.Size, transcript.SHA256 = path, int64(len(text)), hex.EncodeToString(sum[:])
}

func p4NewImportTestSource(t *testing.T) (*Engine, *p4ImportTestSource) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PI_CODING_AGENT_DIR", root)
	b := validFakeBundle()
	p4SetImportBytes(t, &b.Root, filepath.Join(root, "top"), "synthetic root")
	p4SetImportBytes(t, &b.Children[0], filepath.Join(root, "child"), "synthetic child")
	s := &p4ImportTestSource{root: root, fakeSource: fakeSource{
		id: "p4-file-import", source: "p4-file", bundle: b,
		sessions: []pluginapi.ImportSourceSession{{ID: b.Root.SourceID, Path: b.Root.Path, Children: 1, Size: b.Root.Size}},
	}}
	return openImportEngineWithPlugins(t, s), s
}

func p4TestImportEntry(t *testing.T, e *Engine, src *p4ImportTestSource) HostImportEntry {
	t.Helper()
	c, err := e.HostImportEntries(context.Background(), src.source, true, "")
	if err != nil || len(c.Entries) != 1 || c.Omitted {
		t.Fatalf("registered selection: %d entries, omitted=%t, err=%v", len(c.Entries), c.Omitted, err)
	}
	return c.Entries[0]
}

func TestP4WP2SessionImportVerifiedPlan(t *testing.T) {
	ctx := context.Background()
	e, src := p4NewImportTestSource(t)
	b := src.bundle
	before, stats := treeDigest(t, src.root), e.EventStats()
	counts := func() [5]int {
		var n [5]int
		for i, table := range []string{"sessions", "session_messages", "session_relations", "runtime_events", "journal"} {
			n[i] = countRows(t, e, "SELECT count(*) FROM "+table)
		}
		return n
	}
	empty := counts()
	entry := p4TestImportEntry(t, e, src)
	preview, err := e.HostPreviewImport(ctx, entry)
	if err != nil || preview.SHA256 != b.Root.SHA256 || preview.Stats.Rows != 5 || len(preview.Children) != 1 || preview.Children[0].Rows != 2 {
		t.Fatalf("preview did not use Core conversion: %v", err)
	}
	if counts() != empty || e.EventStats() != stats || src.hooks.Load() != 0 || src.loads != 1 || treeDigest(t, src.root) != before {
		t.Fatal("enumeration/preview changed SQLite, events, hooks or the source")
	}
	plan, err := e.HostPrepareImport(ctx, entry, preview.SHA256)
	if err != nil || src.hooks.Load() != 1 || src.loads != 2 || counts() != empty {
		t.Fatalf("prepare did not run exactly one hook and one conversion without a write: %v", err)
	}
	// A reusable converter buffer must not be able to alter verified rows.
	b.Root.Messages[0].Content = "changed after return"
	b.Root.Messages[1].ToolCalls[0].Arguments[2] = 'X'
	result, err := plan.Commit(ctx)
	if err != nil || result.AlreadyImported || result.Sessions != 2 || src.loads != 2 || result.SessionID != preview.SessionID {
		t.Fatalf("commit did not consume the single verified plan: %v", err)
	}
	rows := transcriptRows(t, e, result.SessionID)
	if len(rows) != 5 || rows[0].Content != "hello" || string(rows[1].ToolCalls[0].Arguments) != `{"path":"/"}` {
		t.Fatal("committed rows differed from the validated plan")
	}
	if countRows(t, e, "SELECT count(*) FROM session_relations WHERE parent_session_id=? AND child_session_id=?", result.SessionID, preview.Children[0].SessionID) != 1 ||
		countRows(t, e, "SELECT count(*) FROM journal WHERE event='session.imported'") != 1 ||
		e.EventStats().Published != stats.Published+1 || before != treeDigest(t, src.root) {
		t.Fatal("imported tree, journal, event or source preservation mismatch")
	}
	if _, err := e.store.RevokeSession(ctx, result.SessionID, "withdrawn"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.HostPreviewImport(ctx, entry); !errors.Is(err, session.ErrFenced) {
		t.Fatalf("preview exposed a withdrawn session: %v", err)
	}
}

func TestP4WP2SessionImportConditionalAndAtomic(t *testing.T) {
	ctx := context.Background()
	e, src := p4NewImportTestSource(t)
	b := src.bundle
	entry := p4TestImportEntry(t, e, src)
	if _, err := e.HostPrepareImport(ctx, entry, strings.Repeat("0", 64)); !errors.Is(err, ErrHostImportChanged) {
		t.Fatalf("wrong expected SHA accepted: %v", err)
	}
	for _, test := range []struct {
		name   string
		change func()
		want   error
	}{
		{"root-digest", func() { b.Root.SHA256 = strings.Repeat("a", 64) }, ErrHostImportChanged},
		{"root-size", func() { b.Root.Size++ }, ErrHostImportChanged},
		{"root-id", func() { b.Root.SourceID = "other" }, ErrImportSourceNotFound},
		{"root-path", func() { b.Root.Path = b.Children[0].Path }, ErrImportSourceNotFound},
		{"child-digest", func() { b.Children[0].SHA256 = b.Root.SHA256 }, ErrHostImportChanged},
		{"child-escape", func() { b.Children[0].Path = "../other" }, ErrImportSourceNotFound},
		{"invalid-tree", func() { b.Children[0].ParentKey = "orphan" }, ErrInvalidImportBundle},
	} {
		t.Run(test.name, func(t *testing.T) {
			root, child := b.Root, b.Children[0]
			defer func() { b.Root, b.Children[0] = root, child }()
			test.change()
			if _, err := e.HostPrepareImport(ctx, entry, ""); !errors.Is(err, test.want) {
				t.Fatalf("unverified bundle: %v, want %v", err, test.want)
			}
		})
	}
	loaded := src.loads
	src.beforeLoad = func() error { return errors.New("denied") }
	if _, err := e.HostPrepareImport(ctx, entry, ""); !errors.Is(err, ErrHostImportDenied) || src.loads != loaded {
		t.Fatalf("veto did not precede conversion: %v", err)
	}
	src.beforeLoad = nil
	plan, err := e.HostPrepareImport(ctx, entry, b.Root.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	p4SetImportBytes(t, &b.Children[0], b.Children[0].Path, "a different child")
	if _, err := plan.Commit(ctx); !errors.Is(err, ErrHostImportChanged) {
		t.Fatalf("child changed after conversion: %v", err)
	}
	src.onLoad = func() error { return os.WriteFile(b.Root.Path, []byte("changed during conversion"), 0600) }
	if _, err := e.HostPrepareImport(ctx, entry, b.Root.SHA256); !errors.Is(err, ErrHostImportChanged) {
		t.Fatalf("source changed in converter: %v", err)
	}
	src.onLoad = nil
	if countRows(t, e, "SELECT count(*) FROM sessions") != 0 || countRows(t, e, "SELECT count(*) FROM session_messages") != 0 {
		t.Fatal("rejected imports left partial sessions")
	}
	// A child already in the database must roll back the newly inserted parent,
	// not produce a false alreadyImported for a root that does not exist.
	p4SetImportBytes(t, &b.Root, b.Root.Path, "new root")
	entry = p4TestImportEntry(t, e, src)
	plan, err = e.HostPrepareImport(ctx, entry, b.Root.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	child := plan.plan.items[1]
	child.Relation = nil
	if err := e.store.ImportSessions(ctx, []session.ImportedSession{child}); err != nil {
		t.Fatal(err)
	}
	if _, err := plan.Commit(ctx); !errors.Is(err, session.ErrSessionExists) {
		t.Fatalf("colliding child did not refuse the whole tree: %v", err)
	}
	if countRows(t, e, "SELECT count(*) FROM sessions") != 1 ||
		countRows(t, e, "SELECT count(*) FROM session_messages WHERE session_id=?", plan.plan.preview.SessionID) != 0 ||
		countRows(t, e, "SELECT count(*) FROM journal WHERE event='session.imported'") != 0 {
		t.Fatal("failed transaction leaked the parent or a success notification")
	}
}

func TestP4WP2SessionImportUnsafeSelections(t *testing.T) {
	ctx := context.Background()
	e, src := p4NewImportTestSource(t)
	base := src.root
	rootFile := src.bundle.Root.Path
	link := filepath.Join(base, "root-link")
	if err := os.Symlink(base, link); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{"", ".", "/", "relative", base + "/", base + "/.", base + "/../bad", link, link + "/nested"} {
		if r, err := checkedImportRoot(root); err == nil {
			r.Close()
			t.Fatal("accepted noncanonical, unbounded or symlinked import root")
		}
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("other file"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", "../top", ".", "a\\b", "C:/top", rootFile + "\x00", rootFile + "\n", base + "//top",
		base + "/./top", base + "/x/../top", base + "/.GiT/config", base + "/.LumenCortex/state", outside, base + "-other/top"} {
		if _, ok := importRelative(base, path); ok {
			t.Fatal("accepted an escape, protected or malformed entry")
		}
	}
	for _, kind := range []string{"fifo", "leaf-symlink", "inside-link", "ancestor-link", "directory", "oversize", "hardlink"} {
		t.Run(kind, func(t *testing.T) {
			dir := filepath.Join(base, kind)
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "top")
			p4SetImportBytes(t, &src.bundle.Root, path, "original")
			src.sessions[0].Path = path
			entry := p4TestImportEntry(t, e, src)
			if err := os.Rename(path, path+".old"); err != nil {
				t.Fatal(err)
			}
			var err error
			switch kind {
			case "fifo":
				err = unix.Mkfifo(path, 0600)
			case "leaf-symlink":
				err = os.Symlink(outside, path)
			case "inside-link":
				err = os.Symlink(rootFile, path)
			case "ancestor-link":
				if err = os.Rename(dir, dir+".old"); err == nil {
					err = os.Symlink(base, dir)
				}
			case "directory":
				err = os.Mkdir(path, 0700)
			case "oversize":
				if err = os.WriteFile(path, nil, 0600); err == nil {
					err = os.Truncate(path, maxHostImportBytes+1)
				}
			case "hardlink":
				err = os.Link(outside, path)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.HostPreviewImport(ctx, entry); !errors.Is(err, ErrImportSourceNotFound) {
				t.Fatalf("unsafe preview: %v", err)
			}
			if _, err := e.HostPrepareImport(ctx, entry, ""); !errors.Is(err, ErrImportSourceNotFound) {
				t.Fatalf("unsafe commit: %v", err)
			}
			c, err := e.HostImportEntries(ctx, src.source, true, "")
			if err != nil || !c.Omitted || len(c.Entries) != 0 || src.loads != 0 || src.hooks.Load() != 0 {
				t.Fatalf("unsafe selection issued or invoked plugin: %v", err)
			}
		})
	}
}

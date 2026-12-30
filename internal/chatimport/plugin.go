// Package chatimport reads local, file-backed chat histories. Session IDs are
// native to each application; Core namespaces them by the registered source.
package chatimport

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/safefs"
	"github.com/edynasty/LumenCortex/pluginapi"
)

type source string

const (
	Claude source = "claude"
	Codex  source = "codex"
	VSCode source = "vscode"

	maxBytes  = 64 << 20 // Same envelope as controlled Host imports.
	maxHeader = 128 << 10
	maxFiles  = 65536
)

var errInvalid = errors.New("not a supported top-level chat session")

func (s source) ImportSource() pluginapi.ImportSourceInfo {
	info := pluginapi.ImportSourceInfo{ID: string(s), Converter: 1}
	home, _ := os.UserHomeDir()
	switch s {
	case Claude:
		info.Name = "Claude Code"
		info.DefaultRoot = historyDir(home, "CLAUDE_CONFIG_DIR", ".claude", "projects")
	case Codex:
		info.Name = "Codex CLI"
		info.DefaultRoot = historyDir(home, "CODEX_HOME", ".codex", "sessions")
	case VSCode:
		info.Name = "VS Code Chat"
		if dir, err := os.UserConfigDir(); err == nil && filepath.IsAbs(dir) {
			info.DefaultRoot = filepath.Join(dir, "Code", "User")
		}
	}
	return info
}

func historyDir(home, env, app, subdir string) string {
	dir := os.Getenv(env)
	if dir == "" {
		dir = filepath.Join(home, app)
	}
	if !filepath.IsAbs(dir) {
		return ""
	}
	return filepath.Join(dir, subdir)
}

func (s source) Manifest() pluginapi.Manifest {
	info := s.ImportSource()
	return pluginapi.Manifest{
		ID: info.ID + "-import", Name: info.Name + " session import", Version: "1.0.0",
		Description: "Reads visible user and assistant messages from local " + info.Name + " sessions without modifying them.",
		Icon:        "import", APIVersion: pluginapi.APIVersion, Capabilities: []string{pluginapi.CapabilitySessionImport},
	}
}

func (source) Start(context.Context, pluginapi.Host) error { return nil }
func (source) Stop(context.Context) error                  { return nil }

func (s source) open(path string) (*safefs.Root, string, error) {
	if path == "" {
		path = s.ImportSource().DefaultRoot
		if path == "" {
			return nil, "", os.ErrNotExist
		}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, "", err
	}
	root, err := safefs.Open(abs)
	return root, abs, err
}

// The directory allowlist is shared by listing and direct CLI loads. Never
// walk all of VS Code's User tree, Claude subagents or arbitrary rollouts.
func (s source) directory(rel string) bool {
	parts := strings.Split(rel, "/")
	switch s {
	case Claude:
		return len(parts) == 1 && parts[0] != "." && parts[0] != "subagents"
	case Codex:
		if len(parts) > 3 {
			return false
		}
		for i, p := range parts {
			if len(p) != []int{4, 2, 2}[i] || strings.Trim(p, "0123456789") != "" {
				return false
			}
		}
		return true
	case VSCode:
		switch parts[0] {
		case "workspaceStorage":
			return len(parts) <= 2 || len(parts) == 3 && parts[2] == "chatSessions"
		case "globalStorage":
			return len(parts) == 1 || rel == "globalStorage/emptyWindowChatSessions"
		}
	}
	return false
}

func (s source) accepts(rel string) bool {
	if !filepath.IsLocal(rel) || filepath.Clean(rel) != rel || !utf8.ValidString(rel) || strings.ContainsAny(rel, "\\:\x00") {
		return false
	}
	for _, part := range strings.Split(rel, "/") {
		if strings.HasPrefix(part, ".") || strings.TrimSpace(part) != part || strings.IndexFunc(part, unicode.IsControl) >= 0 {
			return false
		}
	}
	dir, name := filepath.Dir(rel), filepath.Base(rel)
	if !s.directory(dir) {
		return false
	}
	switch s {
	case Claude:
		return strings.HasSuffix(name, ".jsonl") && !strings.HasPrefix(name, "agent-")
	case Codex:
		return strings.Count(dir, "/") == 2 && strings.HasPrefix(name, "rollout-") && strings.HasSuffix(name, ".jsonl")
	case VSCode:
		return (dir == "globalStorage/emptyWindowChatSessions" || strings.Count(dir, "/") == 2) &&
			(strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".jsonl"))
	}
	return false
}

func (s source) ListSessions(ctx context.Context, req pluginapi.ImportListRequest) ([]pluginapi.ImportSourceSession, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, base, err := s.open(req.Root)
	if errors.Is(err, os.ErrNotExist) {
		return []pluginapi.ImportSourceSession{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	byID := make(map[string]pluginapi.ImportSourceSession)
	remaining := maxFiles
	var walk func(string) error
	walk = func(dir string) error {
		entries, err := root.Entries(dir, remaining)
		if err != nil {
			if dir != "." && !errors.Is(err, safefs.ErrLimit) {
				return nil // Inaccessible or removed workspace.
			}
			return err
		}
		remaining -= len(entries)
		for _, e := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			if strings.HasPrefix(e.Name, ".") {
				continue
			}
			rel := filepath.Join(dir, e.Name)
			if e.IsDir() && s.directory(rel) {
				if err := walk(rel); err != nil {
					return err
				}
			} else if e.IsRegular() && s.accepts(rel) {
				item, err := s.header(ctx, root, base, rel)
				if err != nil {
					continue
				}
				prev, exists := byID[item.ID]
				if !exists || newer(item, prev) < 0 {
					byID[item.ID] = item
				}
			}
		}
		return ctx.Err()
	}
	if err := walk("."); err != nil {
		return nil, err
	}
	out := make([]pluginapi.ImportSourceSession, 0, len(byID))
	for _, item := range byID {
		out = append(out, item)
	}
	slices.SortFunc(out, newer)
	return out, nil
}

func newer(a, b pluginapi.ImportSourceSession) int {
	return cmp.Or(b.UpdatedAt.Compare(a.UpdatedAt), cmp.Compare(a.ID, b.ID), cmp.Compare(a.Path, b.Path))
}

func (s source) header(ctx context.Context, root *safefs.Root, base, rel string) (pluginapi.ImportSourceSession, error) {
	f, stat, err := root.OpenRegular(rel, maxBytes)
	if err != nil {
		return pluginapi.ImportSourceSession{}, err
	}
	defer f.Close()
	var b pluginapi.ImportBundle
	if s == VSCode {
		err = vsHeader(ctx, io.LimitReader(f, stat.Size()), &b.Root)
	} else {
		mode := cliCatalog
		if stat.Size() > maxHeader {
			mode = cliMetadata
		}
		err = s.readCLI(ctx, io.LimitReader(f, maxHeader), &b, mode)
	}
	t := &b.Root
	if err != nil || !ValidID(t.SourceID) {
		return pluginapi.ImportSourceSession{}, errInvalid
	}
	if s != Codex && strings.HasSuffix(rel, ".jsonl") && (s == VSCode || stat.Size() > maxHeader) {
		s.readTitleEdits(f, stat.Size(), t)
	}
	if t.FirstUser != "" {
		if after, err := f.Stat(); err != nil || after.Size() != stat.Size() || !after.ModTime().Equal(stat.ModTime()) {
			t.FirstUser = ""
		}
	}
	s.finish(root, rel, stat, t)
	return pluginapi.ImportSourceSession{
		Path: filepath.Join(base, rel), ID: t.SourceID, Cwd: t.Cwd, Title: t.Title,
		CreatedAt: t.CreatedAt, UpdatedAt: t.ModTime, Size: t.Size,
	}, nil
}

func (s source) LoadSession(ctx context.Context, req pluginapi.ImportLoadRequest) (*pluginapi.ImportBundle, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, base, err := s.open(req.Root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	rel := req.Path
	if filepath.IsAbs(rel) {
		var ok bool
		if rel, ok = strings.CutPrefix(rel, base+string(filepath.Separator)); !ok {
			return nil, errInvalid
		}
	}
	if !s.accepts(rel) {
		return nil, errInvalid
	}
	f, stat, err := root.OpenRegular(rel, maxBytes)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b := &pluginapi.ImportBundle{}
	h := sha256.New()
	limit := &io.LimitedReader{R: f, N: stat.Size() + 1}
	r := io.TeeReader(limit, h)
	if s == VSCode {
		err = readVS(ctx, r, b)
	} else {
		err = s.readCLI(ctx, r, b, cliTranscript)
	}
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	t := &b.Root
	if !ValidID(t.SourceID) || len(t.Messages) == 0 {
		return nil, errInvalid
	}
	if after, err := f.Stat(); err != nil || limit.N != 1 || after.Size() != stat.Size() || !after.ModTime().Equal(stat.ModTime()) {
		return nil, errors.New("chat session changed while reading")
	}
	s.finish(root, rel, stat, t)
	t.Path, t.SHA256 = filepath.Join(base, rel), hex.EncodeToString(h.Sum(nil))
	return b, nil
}

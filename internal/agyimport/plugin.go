// Package agyimport imports the local JSONL transcripts written by Antigravity.
// Conversation databases and legacy .pb files are opaque; never resume a session
// or run agy to reconstruct missing logs.
package agyimport

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/internal/chatimport"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"github.com/edynasty/LumenCortex/pluginapi"
)

const (
	SourceID    = "agy"
	maxSessions = 8192
	maxLog      = 64 << 20
)

// Plugin is the built-in, read-only Antigravity import source.
type Plugin struct{}

var _ pluginapi.SessionImportSource = Plugin{}

func (Plugin) Manifest() pluginapi.Manifest {
	return pluginapi.Manifest{
		ID: "agy-import", Name: "Antigravity session import", Version: "1.0.0",
		Description:  "Imports visible messages from local Antigravity CLI and app transcript logs.",
		Icon:         "import",
		APIVersion:   pluginapi.APIVersion,
		Capabilities: []string{pluginapi.CapabilitySessionImport},
	}
}

func (Plugin) Start(context.Context, pluginapi.Host) error { return nil }
func (Plugin) Stop(context.Context) error                  { return nil }

func (Plugin) ImportSource() pluginapi.ImportSourceInfo {
	info := pluginapi.ImportSourceInfo{ID: SourceID, Name: "Antigravity (agy)", Converter: 1}
	if home, err := os.UserHomeDir(); err == nil {
		info.DefaultRoot = filepath.Join(home, ".gemini")
	}
	return info
}

type conversation struct {
	pluginapi.ImportSourceSession
	rel, parent, agent string
	running, killed    bool
	children           []*conversation
}

func catalog(ctx context.Context, dir string, root *safefs.Root) ([]*conversation, error) {
	byID := make(map[string]*conversation)
	// A custom root can be a single Antigravity data directory. Never scan
	// unrelated Gemini CLI projects or the user's interactive prompt history.
	for _, surface := range []string{"antigravity-cli", "antigravity", "antigravity-ide", ""} {
		brain := filepath.Join(surface, "brain")
		entries, err := root.Entries(brain, maxSessions)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		meta, err := summaries(ctx, dir, root, surface)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			id := entry.Name
			m := meta[id]
			if !entry.IsDir() || !chatimport.ValidID(id) || byID[id] != nil || (m.internal && m.parent == "") {
				continue
			}
			for _, file := range []string{"transcript_full.jsonl", "transcript.jsonl"} {
				rel := filepath.Join(brain, id, ".system_generated", "logs", file)
				f, stat, err := root.OpenRegular(rel, maxLog)
				if err != nil {
					continue
				}
				f.Close()
				if stat.Size() == 0 {
					continue
				}
				s := &conversation{rel: rel, parent: m.parent, agent: m.agent, running: m.running, killed: m.killed}
				s.Path, s.ID = filepath.Join(dir, rel), id
				s.Title, s.Cwd = cmp.Or(chatimport.Title(m.title), "Antigravity · "+id), m.cwd
				s.UpdatedAt, s.Size = stat.ModTime().UTC(), stat.Size()
				byID[id] = s
				break
			}
		}
	}
	var out []*conversation
	for _, s := range byID {
		if s.parent == "" {
			out = append(out, s)
		} else if parent := byID[s.parent]; parent != nil {
			parent.children = append(parent.children, s)
			parent.Children++
		}
	}
	slices.SortFunc(out, func(a, b *conversation) int {
		return cmp.Or(b.UpdatedAt.Compare(a.UpdatedAt), strings.Compare(a.ID, b.ID))
	})
	return out, nil
}

func (p Plugin) open(ctx context.Context, dir string) (*safefs.Root, []*conversation, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	dir = cmp.Or(dir, p.ImportSource().DefaultRoot)
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return nil, nil, errors.New("invalid Antigravity root")
	}
	root, err := safefs.Open(dir)
	if err != nil {
		return nil, nil, err
	}
	items, err := catalog(ctx, dir, root)
	if err != nil {
		root.Close()
		return nil, nil, err
	}
	return root, items, nil
}

func (p Plugin) ListSessions(ctx context.Context, req pluginapi.ImportListRequest) ([]pluginapi.ImportSourceSession, error) {
	root, items, err := p.open(ctx, req.Root)
	if errors.Is(err, os.ErrNotExist) {
		return []pluginapi.ImportSourceSession{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	out := make([]pluginapi.ImportSourceSession, len(items))
	for i, s := range items {
		out[i] = s.ImportSourceSession
	}
	return out, ctx.Err()
}

func (p Plugin) LoadSession(ctx context.Context, req pluginapi.ImportLoadRequest) (*pluginapi.ImportBundle, error) {
	root, items, err := p.open(ctx, req.Root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	for _, s := range items {
		if s.Path == req.Path {
			return loadTree(ctx, root, s)
		}
	}
	return nil, errors.New("not a top-level Antigravity transcript in this root")
}

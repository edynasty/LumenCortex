// Package opencodeimport reads OpenCode's SQLite and legacy split JSON stores.
package opencodeimport

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/edynasty/LumenCortex/internal/chatimport"
	"github.com/edynasty/LumenCortex/internal/importsqlite"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"github.com/edynasty/LumenCortex/pluginapi"
)

const (
	SourceID    = "opencode"
	maxSessions = 8192
	maxRecords  = 65536
	maxBytes    = 64 << 20
	maxRecord   = 8 << 20
)

var errSelection = errors.New("invalid OpenCode session selection")

// Plugin reads only session metadata, messages and parts, never provider data.
type Plugin struct{}

var _ pluginapi.SessionImportSource = Plugin{}

func (Plugin) Manifest() pluginapi.Manifest {
	return pluginapi.Manifest{
		ID: "opencode-import", Name: "OpenCode session import", Version: "1.0.0",
		Description:  "Imports visible messages from local OpenCode SQLite and JSON storage.",
		Icon:         "import",
		APIVersion:   pluginapi.APIVersion,
		Capabilities: []string{pluginapi.CapabilitySessionImport},
	}
}

func (Plugin) Start(context.Context, pluginapi.Host) error { return nil }
func (Plugin) Stop(context.Context) error                  { return nil }

func databaseOverride() string {
	path := os.Getenv("OPENCODE_DB")
	if filepath.IsAbs(path) && filepath.Clean(path) == path && chatimport.ValidID(filepath.Base(path)) {
		return path
	}
	return ""
}

func (Plugin) ImportSource() pluginapi.ImportSourceInfo {
	return pluginapi.ImportSourceInfo{ID: SourceID, Name: "OpenCode", Converter: 1, DefaultRoot: sourceRoot("")}
}

func sourceRoot(dir string) string {
	if dir != "" {
		return dir
	}
	if override := databaseOverride(); override != "" {
		return filepath.Dir(override)
	}
	if data := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(data) {
		return filepath.Join(data, "opencode")
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".local/share/opencode")
	}
	return ""
}

// BackingFile maps only canonical catalog paths to physical files. The final
// segment of a database selection is a session key, never a client SQL query.
func BackingFile(rel string) (string, bool) {
	parts := strings.Split(rel, "/")
	for _, part := range parts {
		if !chatimport.ValidID(part) {
			return "", false
		}
	}
	if len(parts) == 2 && (parts[0] == "opencode.db" || parts[0] == filepath.Base(databaseOverride())) {
		return parts[0], true
	}
	if len(parts) == 4 && parts[0] == "storage" && parts[1] == "session" {
		if id, ok := strings.CutSuffix(parts[3], ".json"); ok && chatimport.ValidID(id) {
			return rel, true
		}
	}
	return "", false
}

type header struct {
	ID, Title, Directory, ParentID string
	Time                           struct{ Created, Updated int64 }
	Revert                         struct{ MessageID, PartID string }
	rel                            string
	v2                             bool
	children                       []*header
}

func (h *header) summary(dir string) pluginapi.ImportSourceSession {
	s := pluginapi.ImportSourceSession{
		Path: filepath.Join(dir, h.rel), ID: h.ID, Children: len(h.children),
		Title: cmp.Or(chatimport.Title(h.Title), "OpenCode · "+h.ID),
	}
	if filepath.IsAbs(h.Directory) && len(h.Directory) <= 4096 && strings.IndexFunc(h.Directory, unicode.IsControl) < 0 {
		s.Cwd = h.Directory
	}
	if h.Time.Created > 0 {
		s.CreatedAt = time.UnixMilli(h.Time.Created).UTC()
	}
	if h.Time.Updated > 0 {
		s.UpdatedAt = time.UnixMilli(h.Time.Updated).UTC()
	} else {
		s.UpdatedAt = s.CreatedAt
	}
	return s
}

type catalog struct {
	dir, db string
	root    *safefs.Root
	tx      *sql.Tx
	items   map[string]*header
}

// Keep one SQLite read transaction across metadata, messages and parts. A
// migrated session wins over its stale copy under storage/.
func withCatalog(ctx context.Context, dir string, visit func(*catalog) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return errSelection
	}
	root, err := safefs.Open(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	c := &catalog{dir: dir, db: "opencode.db", root: root, items: make(map[string]*header)}
	if override := databaseOverride(); override != "" && filepath.Dir(override) == dir {
		c.db = filepath.Base(override)
	}
	collect := func() error {
		if err := c.fileHeaders(ctx); err != nil {
			return err
		}
		for _, s := range c.items {
			if parent := c.items[s.ParentID]; parent != nil {
				parent.children = append(parent.children, s)
			}
		}
		return visit(c)
	}
	err = importsqlite.Read(ctx, root, dir, c.db, func(tx *sql.Tx) error {
		c.tx = tx
		if err := c.sqlHeaders(ctx); err != nil {
			return err
		}
		return collect()
	})
	if errors.Is(err, os.ErrNotExist) && c.tx == nil {
		return collect()
	}
	return err
}

func (Plugin) ListSessions(ctx context.Context, req pluginapi.ImportListRequest) ([]pluginapi.ImportSourceSession, error) {
	dir := sourceRoot(req.Root)
	out := []pluginapi.ImportSourceSession{}
	err := withCatalog(ctx, dir, func(c *catalog) error {
		for _, h := range c.items {
			if h.ParentID == "" {
				out = append(out, h.summary(dir))
			}
		}
		slices.SortFunc(out, func(a, b pluginapi.ImportSourceSession) int {
			return cmp.Or(b.UpdatedAt.Compare(a.UpdatedAt), strings.Compare(a.ID, b.ID))
		})
		return ctx.Err()
	})
	if errors.Is(err, os.ErrNotExist) {
		return []pluginapi.ImportSourceSession{}, nil
	}
	return out, err
}

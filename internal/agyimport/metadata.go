package agyimport

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/edynasty/LumenCortex/internal/importsqlite"
	"github.com/edynasty/LumenCortex/internal/safefs"
)

type summary struct {
	title, cwd, parent, agent string
	internal, running, killed bool
}

func workspace(uris []string) string {
	for _, raw := range uris {
		u, err := url.Parse(raw)
		if err == nil && u.Scheme == "file" && (u.Host == "" || u.Host == "localhost") && u.User == nil &&
			filepath.IsAbs(u.Path) && len(u.Path) <= 4096 && strings.IndexFunc(u.Path, unicode.IsControl) < 0 {
			return filepath.Clean(u.Path)
		}
	}
	return ""
}

// Only the picker metadata is read from this index, never full-text search,
// protobuf trajectories, project settings or the separate prompt history.
func summaries(ctx context.Context, dir string, root *safefs.Root, surface string) (map[string]summary, error) {
	out := make(map[string]summary)
	var cache struct {
		Conversations map[string]struct {
			Internal bool `json:"is_internal"`
			Summary  struct {
				Title, ParentConversationID, AgentName string
				WorkspaceURIs                          []string
			}
		}
	}
	// Older CLI versions only have this cache. The SQLite summary takes
	// precedence when both are present, particularly after a rename.
	if raw, err := root.ReadFile(filepath.Join(surface, "cache/conversation_metadata.json"), 8<<20); err == nil && json.Unmarshal(raw, &cache) == nil {
		for id, c := range cache.Conversations {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			m := c.Summary
			out[id] = summary{title: m.Title, cwd: workspace(m.WorkspaceURIs), parent: m.ParentConversationID, agent: m.AgentName, internal: c.Internal}
		}
	}
	err := importsqlite.Read(ctx, root, dir, filepath.Join(surface, "conversation_summaries.db"), func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT conversation_id, substr(title,1,1024), substr(workspace_uris,1,16384),
			coalesce(parent_conversation_id,''), substr(agent_name,1,128), status IN ('CASCADE_RUN_STATUS_RUNNING','CASCADE_RUN_STATUS_BUSY'), killed
			FROM conversation_summaries WHERE length(conversation_id) <= 512 AND length(coalesce(parent_conversation_id,'')) <= 512
			ORDER BY last_modified_time DESC LIMIT ?`, maxSessions)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, raw string
			var m summary
			if err := rows.Scan(&id, &m.title, &raw, &m.parent, &m.agent, &m.running, &m.killed); err != nil {
				return err
			}
			var uris []string
			if json.Unmarshal([]byte(raw), &uris) == nil {
				m.cwd = workspace(uris)
			}
			// The SQL summary has no visibility column. A newer title must not
			// turn a cache-marked internal conversation into a public root.
			m.internal = out[id].internal
			out[id] = m
		}
		return rows.Err()
	})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return out, nil
}

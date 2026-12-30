package opencodeimport

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/internal/chatimport"
	"github.com/edynasty/LumenCortex/internal/safefs"
)

// OpenCode's newer store uses session_v2 / session_message / session_part.
// Existing databases can still contain v1 sessions alongside migrated ones.
func (c *catalog) sqlHeaders(ctx context.Context) error {
	for _, table := range []string{"session_v2", "session"} {
		var exists, parent, revert bool
		err := c.tx.QueryRowContext(ctx, `SELECT count(*)>0, count(*) FILTER (WHERE name='parent_id')>0,
			count(*) FILTER (WHERE name='revert')>0 FROM pragma_table_info(?)`, table).Scan(&exists, &parent, &revert)
		if err != nil {
			return err
		}
		if !exists {
			continue
		}
		parentColumn, revertColumn := `''`, `'', ''`
		if parent {
			parentColumn = `substr(coalesce(parent_id,''),1,513)`
		}
		if revert {
			revertColumn = `substr(coalesce(json_extract(revert,'$.messageID'),''),1,513),substr(coalesce(json_extract(revert,'$.partID'),''),1,513)`
		}
		// All SQL identifiers here and in sqlRecords are fixed by the two
		// schemas above. Session ids are always bound as values.
		rows, err := c.tx.QueryContext(ctx, `SELECT id,substr(coalesce(title,''),1,1024),substr(directory,1,4097),
			time_created,time_updated,`+parentColumn+`,`+revertColumn+` FROM `+table+`
			WHERE length(id)<=512 ORDER BY time_updated DESC,id LIMIT ?`, maxSessions)
		if err != nil {
			return err
		}
		for rows.Next() {
			h := &header{v2: table == "session_v2"}
			if err := rows.Scan(&h.ID, &h.Title, &h.Directory, &h.Time.Created, &h.Time.Updated, &h.ParentID, &h.Revert.MessageID, &h.Revert.PartID); err != nil {
				rows.Close()
				return err
			}
			if chatimport.ValidID(h.ID) && c.items[h.ID] == nil {
				h.rel = c.db + "/" + h.ID
				c.items[h.ID] = h
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	return nil
}

// Stream each record once, in stable order. RawBytes are only live for the
// callback. Bound the SQLite projection before it crosses into Go.
func (c *catalog) sqlRecords(ctx context.Context, h *header, accept recordFunc) error {
	messages := `SELECT substr(id,1,513), '', '', CASE WHEN length(CAST(data AS BLOB))<=? THEN data END
		FROM message WHERE session_id=? ORDER BY time_created,id LIMIT ?`
	parts := `SELECT substr(message_id,1,513), substr(id,1,513), '', CASE WHEN length(CAST(data AS BLOB))<=? THEN data END
		FROM part WHERE session_id=? ORDER BY message_id,id LIMIT ?`
	if h.v2 {
		messages = `SELECT substr(id,1,513), '', type, CASE WHEN length(CAST(data AS BLOB))<=? THEN data END
			FROM session_message WHERE session_id=? AND type IN ('user','assistant') ORDER BY seq LIMIT ?`
		parts = `SELECT substr(message_id,1,513), substr(ordinal,1,513), type, CASE WHEN length(CAST(data AS BLOB))<=? THEN data END
			FROM session_part WHERE session_id=? AND type='text' ORDER BY message_id,ordinal LIMIT ?`
	}
	for _, query := range []string{messages, parts} {
		rows, err := c.tx.QueryContext(ctx, query, maxRecord, h.ID, maxRecords+1)
		if err != nil {
			return err
		}
		for rows.Next() {
			var msg, part, kind string
			var raw sql.RawBytes
			if err := rows.Scan(&msg, &part, &kind, &raw); err != nil {
				rows.Close()
				return err
			}
			if raw == nil {
				rows.Close()
				return safefs.ErrLimit
			}
			if err := accept(msg, part, kind, raw); err != nil {
				rows.Close()
				return err
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	return nil
}

func jsonIDs(root *safefs.Root, dir string, limit int) ([]string, error) {
	entries, err := root.Entries(dir, limit)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, entry := range entries {
		if id, ok := strings.CutSuffix(entry.Name, ".json"); ok && entry.IsRegular() && chatimport.ValidID(id) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids, nil
}

func (c *catalog) fileHeaders(ctx context.Context) error {
	projects, err := c.root.Entries("storage/session", maxSessions)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	remaining := maxSessions
	budget := int64(maxBytes)
	for _, project := range projects {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !project.IsDir() || !chatimport.ValidID(project.Name) {
			continue
		}
		dir := filepath.Join("storage/session", project.Name)
		ids, err := jsonIDs(c.root, dir, remaining)
		if err != nil {
			return err
		}
		remaining -= len(ids)
		for _, id := range ids {
			if err := ctx.Err(); err != nil {
				return err
			}
			if c.items[id] != nil {
				continue
			}
			h := &header{rel: filepath.Join(dir, id+".json")}
			data, err := c.root.ReadFile(h.rel, min(256<<10, budget))
			if err != nil {
				return err
			}
			budget -= int64(len(data))
			if json.Unmarshal(data, h) != nil || (h.ID != "" && h.ID != id) || len(h.ParentID) > 512 {
				continue
			}
			h.ID = id
			c.items[id] = h
		}
	}
	return nil
}

// Legacy storage is keyed by filenames. Never derive a path from the JSON's
// embedded ids; check those separately when projecting visible content.
func (c *catalog) fileRecords(ctx context.Context, h *header, accept recordFunc) error {
	dir := filepath.Join("storage/message", h.ID)
	messages, err := jsonIDs(c.root, dir, maxRecords)
	if err != nil {
		return err
	}
	for _, msg := range messages {
		if err := ctx.Err(); err != nil {
			return err
		}
		raw, err := c.root.ReadFile(filepath.Join(dir, msg+".json"), maxRecord)
		if err != nil {
			return err
		}
		if err := accept(msg, "", "", raw); err != nil {
			return err
		}
		partsDir := filepath.Join("storage/part", msg)
		parts, err := jsonIDs(c.root, partsDir, maxRecords)
		if err != nil {
			return err
		}
		for _, part := range parts {
			if err := ctx.Err(); err != nil {
				return err
			}
			raw, err := c.root.ReadFile(filepath.Join(partsDir, part+".json"), maxRecord)
			if err != nil {
				return err
			}
			if err := accept(msg, part, "", raw); err != nil {
				return err
			}
		}
	}
	return nil
}

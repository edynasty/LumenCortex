package acp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/diag"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// Use the same fenced snapshot for admission and the summary itself. A list
// key alone is not proof that the session is still readable.
func visibleSessions(ctx context.Context, e *lcx.Engine, ids []string) ([]lcx.SessionInfo, error) {
	var rows []lcx.SessionInfo
	_, err := e.ConfirmSessionMembership(ctx, ids, func(info lcx.SessionInfo) string {
		rows = append(rows, info)
		return info.ID
	})
	return rows, err
}

// A title is also shown outside the conversation. Mask before clipping: a
// credential at the truncation boundary might otherwise no longer match.
var privateTitleField = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:[a-z0-9_-]*(?:api[_-]?key|token|password|passwd|secret|credential|authorization|cookie)|reasoning(?:_content)?|thinking|scratchpad|chain[_-]?of[_-]?thought)["']?\s*[:=]|<(?:think|thinking|reasoning|scratchpad)>|-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)

func title(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	if privateTitleField.MatchString(line) {
		return diag.Redacted
	}
	line = diag.MaskEventText(line)
	for i := range line {
		if i >= 160 {
			return strings.TrimSpace(line[:i]) + "…"
		}
	}
	return strings.TrimSpace(line)
}

func sessionSummary(info lcx.SessionInfo) (string, string) {
	var meta struct{ UI struct{ Title string } }
	name := info.Goal
	if json.Unmarshal(info.Metadata, &meta) == nil && strings.TrimSpace(meta.UI.Title) != "" {
		name = meta.UI.Title
	}
	return title(name), info.UpdatedAt.UTC().Format(time.RFC3339Nano)
}

func (s *server) notifySessionInfo(ctx context.Context, e *lcx.Engine, id string) {
	rows, err := visibleSessions(ctx, e, []string{id})
	if err != nil || len(rows) == 0 {
		return // A revoked or unconfirmed row must not be disclosed.
	}
	name, updated := sessionSummary(rows[0])
	s.updateContext(ctx, id, map[string]any{"sessionUpdate": "session_info_update", "title": name, "updatedAt": updated})
}

type cursor struct{ Cwd, Updated, ID string }

func (s *server) list(ctx context.Context, id json.RawMessage, p params) *rpcError {
	var paths []string
	if p.Cwd != "" {
		w, problem := s.workspace(p.Cwd)
		if problem != nil {
			return problem
		}
		paths = []string{w.cwd}
	} else {
		// Without a filter only enumerate open stores. Never infer a root
		// from the process cwd or open a store for an unstarted probe.
		for _, path := range slices.Sorted(maps.Keys(s.workspaces)) {
			w := s.workspaces[path]
			w.mu.Lock()
			if w.engine != nil {
				paths = append(paths, path)
			}
			w.mu.Unlock()
		}
	}
	var after cursor
	if p.Cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(p.Cursor)
		if err != nil || json.Unmarshal(raw, &after) != nil || !slices.Contains(paths, after.Cwd) {
			return invalid("Invalid session list cursor")
		}
	}
	const count = 50 // ConfirmSessionMembership limit
	items := make([]map[string]string, 0, count)
	result := map[string]any{}
	var lastVisible cursor
list:
	for _, path := range paths {
		if path < after.Cwd {
			continue
		}
		e, problem := s.workspaces[path].open(ctx, s.factory)
		if problem != nil {
			return problem
		}
		for {
			page, err := e.ListSessionsKeyset(ctx, after.Updated, after.ID, count)
			if err != nil {
				return failed("Cannot list sessions")
			}
			if len(page) == 0 {
				break
			}
			ids := make([]string, len(page))
			for i, row := range page {
				ids[i] = row.Info.ID
			}
			visible, err := visibleSessions(ctx, e, ids)
			if err != nil {
				return failed("Cannot check session visibility")
			}
			for _, row := range page {
				after = cursor{path, row.UpdatedAtRaw, row.Info.ID}
				if len(visible) == 0 || visible[0].ID != row.Info.ID {
					continue
				}
				// A client can decode this cursor. It must never identify a
				// fenced row, even when the last raw page is entirely hidden.
				if len(items) == count {
					raw, _ := json.Marshal(lastVisible)
					result["nextCursor"] = base64.RawURLEncoding.EncodeToString(raw)
					break list
				}
				info := visible[0]
				visible = visible[1:]
				name, updated := sessionSummary(info)
				items = append(items, map[string]string{"cwd": path, "sessionId": info.ID, "title": name, "updatedAt": updated})
				lastVisible = after
			}
			if len(page) < count {
				break
			}
		}
		after = cursor{}
	}
	result["sessions"] = items
	s.reply(id, result, nil)
	return nil
}

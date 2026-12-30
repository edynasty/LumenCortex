package chatimport

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"io"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/safefs"
	"github.com/edynasty/LumenCortex/pluginapi"
)

// Decode only documented message containers. In particular, neither tool
// results nor the content of reasoning, compaction or summary records is text.
type cliRecord struct {
	Type, Timestamp, SessionID, Cwd, UUID, ParentUUID, CustomTitle string
	IsMeta, IsSidechain, IsCompactSummary, IsApiErrorMessage       bool
	IsHidden, IsSynthetic, IsTranscriptOnly                        bool
	Message, Payload                                               json.RawMessage
}

type cliPayload struct {
	Type, ID, Role, Model, Cwd, Message, Timestamp, Phase string
	Content, Source                                       json.RawMessage
	NumTurns                                              int `json:"num_turns"`
}

type cliRow struct {
	role, text, model string
	id, parent        string
	at                time.Time
	event             bool
}

func parseTime(raw string) time.Time {
	at, _ := time.Parse(time.RFC3339Nano, raw)
	return at.UTC()
}

// Some CLIs encode generated context in user-role input_text blocks. These
// must not become task instructions, including in old response-item-only logs.
func injected(text string) bool {
	text = strings.TrimSpace(text)
	for _, prefix := range []string{
		"# AGENTS.md instructions", "<environment_context>", "<user_instructions>", "<developer_instructions>",
		"<permissions instructions>", "<skills_instructions>", "<app-context>", "<turn_aborted>", "<collaboration_mode>",
		"<system-reminder>", "<local-command-", "<command-name>", "<command-message>", "<task-notification>",
		"<ide_opened_file>", "<ide_selection>", "<subagent_notification>", "<instructions>", "<INSTRUCTIONS>",
	} {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return false
}

func (s source) cliText(p *cliPayload, stats *pluginapi.ImportStats) string {
	var text string
	if len(p.Content) != 0 && p.Content[0] == '"' {
		if json.Unmarshal(p.Content, &text) != nil || p.Role == "user" && injected(text) {
			return ""
		}
		return text
	}
	var blocks []struct{ Type, Text string }
	if json.Unmarshal(p.Content, &blocks) != nil {
		return ""
	}
	var visible []string
	for _, b := range blocks {
		switch b.Type {
		case "thinking", "redacted_thinking", "reasoning":
			stats.ThinkingBlocks++
		case "text", "input_text", "output_text":
			if s == Claude && b.Type != "text" || p.Role == "user" && (b.Type == "output_text" || injected(b.Text)) ||
				p.Role == "assistant" && b.Type == "input_text" {
				continue
			}
			visible = append(visible, b.Text)
		}
	}
	return strings.Join(visible, "\n")
}

// A prefix cannot establish which prompts survived later edits or rollbacks.
// Only complete logs can supply a prompt-derived catalog title.
type cliReadMode uint8

const (
	cliMetadata cliReadMode = iota
	cliCatalog
	cliTranscript
)

func (s source) readCLI(ctx context.Context, r io.Reader, b *pluginapi.ImportBundle, mode cliReadMode) error {
	t := &b.Root
	var rows []cliRow
	scan := bufio.NewScanner(r)
	scan.Buffer(nil, 16<<20)
	var hasUserEvent bool
	for scan.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := bytes.TrimSpace(scan.Bytes())
		if len(line) == 0 {
			continue
		}
		var rec cliRecord
		if json.Unmarshal(line, &rec) != nil {
			t.Malformed++
			b.MaybeRunning = true
			continue
		}
		b.MaybeRunning = false
		row := cliRow{at: parseTime(rec.Timestamp)}
		var p cliPayload
		if s == Claude {
			if rec.IsSidechain {
				continue
			}
			if rec.Type == "custom-title" && rec.SessionID != "" && rec.SessionID == t.SourceID {
				t.Title = rec.CustomTitle
				continue
			}
			if rec.Type != "user" && rec.Type != "assistant" && rec.Type != "progress" && rec.Type != "system" {
				continue
			}
			if rec.SessionID == "" {
				continue
			}
			if t.SourceID != "" && t.SourceID != rec.SessionID {
				return errInvalid
			}
			t.SourceID = rec.SessionID
			t.Cwd = cmp.Or(t.Cwd, rec.Cwd)
			if mode == cliMetadata {
				t.CreatedAt = row.at
				return nil
			}
			row.id, row.parent = rec.UUID, rec.ParentUUID
			if !rec.IsMeta && !rec.IsCompactSummary && !rec.IsApiErrorMessage && !rec.IsHidden && !rec.IsSynthetic && !rec.IsTranscriptOnly &&
				(rec.Type == "user" || rec.Type == "assistant") && json.Unmarshal(rec.Message, &p) == nil && p.Role == rec.Type {
				row.role, row.text, row.model = p.Role, s.cliText(&p, &t.Stats), p.Model
			}
		} else {
			if json.Unmarshal(rec.Payload, &p) != nil {
				continue
			}
			switch rec.Type {
			case "session_meta":
				// Subagent rollouts are not independent top-level chats.
				var src struct{ Subagent json.RawMessage }
				_ = json.Unmarshal(p.Source, &src)
				if t.SourceID != "" || !ValidID(p.ID) || len(src.Subagent) != 0 || string(p.Source) == `"subagent"` {
					return errInvalid
				}
				t.SourceID, t.Cwd, t.CreatedAt = p.ID, p.Cwd, parseTime(cmp.Or(p.Timestamp, rec.Timestamp))
				if mode == cliMetadata {
					return nil
				}
				continue
			case "turn_context":
				t.Cwd, t.Model = cmp.Or(t.Cwd, p.Cwd), cmp.Or(p.Model, t.Model)
				continue
			case "event_msg":
				if p.Phase == "analysis" || rec.IsHidden || rec.IsMeta {
					t.Stats.HiddenMessages++
					continue
				}
				row.event, row.text = true, p.Message
				switch p.Type {
				case "user_message":
					row.role, hasUserEvent = "user", true
				case "agent_message":
					row.role = "assistant"
				case "thread_rolled_back":
					for p.NumTurns > 0 && len(rows) > 0 {
						last := rows[len(rows)-1]
						rows = rows[:len(rows)-1]
						if last.role == "user" && (!hasUserEvent || last.event) {
							p.NumTurns--
						}
					}
					continue
				default:
					continue
				}
			case "response_item":
				if p.Type == "reasoning" {
					t.Stats.ThinkingBlocks++
				}
				if p.Type != "message" || p.Role != "user" && p.Role != "assistant" || p.Phase == "analysis" || rec.IsHidden || rec.IsMeta {
					t.Stats.HiddenMessages++
					continue
				}
				row.role, row.text, row.model = p.Role, s.cliText(&p, &t.Stats), p.Model
			default:
				continue
			}
			if t.SourceID == "" {
				return errInvalid
			}
		}
		if t.CreatedAt.IsZero() {
			t.CreatedAt = row.at
		}
		row.text = strings.TrimSpace(row.text)
		if row.text == "" {
			t.Stats.HiddenMessages++
			if row.id == "" {
				continue
			}
		}
		if len(rows) >= 100000 {
			return safefs.ErrLimit
		}
		rows = append(rows, row)
	}
	if err := scan.Err(); err != nil {
		return err
	}
	if mode == cliCatalog && t.Malformed != 0 {
		return nil
	}
	if s == Claude {
		rows = activeBranch(rows, t)
	}
	var previous cliRow
	for _, row := range rows {
		// Codex mirrors messages in response_item and event_msg. User events
		// are authoritative: response items also include injected prompts.
		if row.text == "" || hasUserEvent && row.role == "user" && !row.event {
			continue
		}
		if mode == cliCatalog {
			if row.role == "user" {
				t.FirstUser = Clip(row.text, 512)
				return nil
			}
			continue
		}
		if row.event != previous.event && row.role == previous.role && row.text == previous.text {
			previous = cliRow{}
			continue
		}
		previous = row
		t.Model = cmp.Or(row.model, t.Model)
		AddMessage(t, row.role, row.text, row.at)
	}
	return nil
}

// Follow the final Claude turn's parent UUIDs rather than replaying abandoned
// edits. Older flat logs without parent links keep their original order.
func activeBranch(rows []cliRow, t *pluginapi.ImportTranscript) []cliRow {
	index := make(map[string]int, len(rows))
	linked, leaf := false, -1
	for i, row := range rows {
		if row.id == "" {
			continue
		}
		index[row.id] = i
		linked = linked || row.parent != ""
		if row.role != "" {
			leaf = i
		}
	}
	if linked && leaf >= 0 {
		keep := make(map[int]bool)
		for i := leaf; !keep[i]; {
			keep[i] = true
			parent, ok := index[rows[i].parent]
			if !ok {
				break
			}
			i = parent
		}
		out := rows[:0]
		for i, row := range rows {
			if keep[i] {
				out = append(out, row)
			} else if row.text != "" {
				t.OffBranch++
			}
		}
		return out
	}
	out := rows[:0]
	for i, row := range rows {
		if row.id == "" || index[row.id] == i {
			out = append(out, row)
		}
	}
	return out
}

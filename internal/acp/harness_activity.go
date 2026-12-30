package acp

import (
	"cmp"
	"strings"

	lcx "github.com/edynasty/LumenCortex/runtime"
)

// Core supplies only masked summaries, never raw tool arguments or output.
// Keep unfinished calls separate from transcript-backed native receipts: an
// external tool must never be replayed as evidence of a local execution.
type harnessTools map[string]struct{}

func (tools *harnessTools) project(a lcx.HarnessActivity, emit func(map[string]any)) {
	switch a.Kind {
	case "tool_call", "tool_call_update":
		u := map[string]any{"sessionUpdate": a.Kind, "toolCallId": a.ID}
		if a.Kind == "tool_call" {
			u["kind"], u["title"] = "other", cmp.Or(a.Title, "External tool")
		} else if a.Title != "" {
			u["title"] = a.Title
		}
		switch a.Status {
		case "completed", "failed":
			u["status"] = a.Status
			delete(*tools, a.ID)
		default:
			if a.Status == "pending" || a.Status == "in_progress" {
				u["status"] = a.Status
			} else if a.Kind == "tool_call" {
				u["status"] = "in_progress"
			}
			if *tools == nil {
				*tools = make(harnessTools)
			}
			// Match the adapter's bounded live tool summary set.
			if _, tracked := (*tools)[a.ID]; !tracked && len(*tools) == 256 {
				for id := range *tools {
					emit(toolUpdate(id, "failed", ""))
					delete(*tools, id)
					break
				}
			}
			(*tools)[a.ID] = struct{}{}
		}
		if a.Text != "" {
			u["content"] = []map[string]any{{"type": "content", "content": textBlock(a.Text)}}
		}
		emit(u)
	case "diff":
		// The adapter's bounded diff is display text, not full file contents.
		emit(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": a.ID, "kind": "edit",
			"content": []map[string]any{{"type": "content", "content": textBlock(a.Title + "\n" + a.Text)}}})
	case "plan":
		entries := []map[string]string{}
		for line := range strings.SplitSeq(a.Text, "\n") {
			status, content, ok := strings.Cut(strings.TrimPrefix(line, "["), "] ")
			if !ok || status != "completed" && status != "in_progress" && status != "pending" {
				status, content = "pending", line
			}
			if content != "" {
				entries = append(entries, map[string]string{"content": content, "priority": "medium", "status": status})
			}
		}
		emit(map[string]any{"sessionUpdate": "plan", "entries": entries})
	case "warning":
		emit(map[string]any{"sessionUpdate": "session_info_update", "_meta": map[string]any{"lumencortex/harnessWarning": a.Text}})
	}
}

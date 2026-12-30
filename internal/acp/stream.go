package acp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/protocol"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

type toolEvent struct {
	ID    string         `json:"toolCallId"`
	Args  map[string]any `json:"args"`
	Chunk string         `json:"chunk"`
	OK    *bool          `json:"ok"`
}

func (p *projection) stream(ctx context.Context, events <-chan lcx.Event, b *binding) error {
	prior := b.meter.cost
	var request struct {
		Model  config.ModelRef `json:"modelRef"`
		Tokens int64           `json:"windowTokens"`
	}
	var live <-chan liveUpdate
	if p.feed != nil {
		live = p.feed.updates
	}
	var pending liveUpdate
	var tools harnessTools
	var waiting bool
	for {
		if p.denied != nil {
			return p.denied
		}
		// The producer waits for an acknowledgement. Drain earlier tool
		// events before a new chunk; the next tool cannot overtake a commit.
		var event lcx.Event
		var ok bool
		if waiting {
			select {
			case event, ok = <-events:
			default:
				if pending.activity != nil {
					tools.project(*pending.activity, p.emit)
				} else if err := p.delta(ctx, pending.delta); err != nil {
					return err
				}
				pending, waiting = liveUpdate{}, false
				select {
				case p.feed.ack <- struct{}{}:
				case <-p.feed.cancelled:
				}
				continue
			}
		} else {
			select {
			case event, ok = <-events:
			case pending = <-live:
				waiting = true
				continue
			}
		}
		if !ok {
			break
		}
		if event.SessionID != p.id {
			continue
		}
		switch event.Type {
		case "llm.request":
			request.Model, request.Tokens = "", 0
			if json.Unmarshal(event.Data, &request) != nil {
				request.Tokens = 0
			}
		case "llm.complete":
			var complete struct {
				Model           config.ModelRef `json:"modelRef"`
				Usage           protocol.Usage  `json:"usage"`
				Spend           agent.Spend     `json:"spend"`
				SessionRequests int64           `json:"sessionRequests"`
			}
			if json.Unmarshal(event.Data, &complete) != nil || complete.Model == "" {
				continue
			}
			used := complete.Usage.PromptTokens
			if used <= 0 && request.Model == complete.Model {
				used = request.Tokens
			}
			request.Tokens = 0
			consistent := complete.SessionRequests == b.meter.baseline.Requests+int64(complete.Spend.ModelRequests)
			b.meter.cost = prior.settled(complete.Spend, consistent)
			if capacity := b.selection.contextSize(complete.Model); capacity > 0 && used > 0 {
				p.emit(b.usageUpdate(ctx, capacity, used))
			}
		case "tool.start", "tool.output", "tool.end":
			var tool toolEvent
			if json.Unmarshal(event.Data, &tool) != nil || tool.ID == "" {
				continue
			}
			// The loop commits the assistant before dispatch, and the result
			// before tool.end. Don't read past either boundary: the writer can
			// be several steps ahead of this consumer.
			if p.calls[tool.ID] == nil || event.Type == "tool.end" {
				if err := p.advance(ctx, &tool); err != nil {
					return err
				}
			}
			if event.Type == "tool.end" {
				// A failed commit can leave a started call without a tool row.
				// Close it without forwarding the event's internal storage error.
				if call := p.calls[tool.ID]; call != nil && call.started && tool.OK != nil && !*tool.OK {
					p.emit(toolUpdate(tool.ID, "failed", ""))
					delete(p.calls, tool.ID)
				}
			} else if p.start(tool.ID, tool.Args) && tool.Chunk != "" {
				p.emit(toolUpdate(tool.ID, "in_progress", tool.Chunk))
			}
		}
	}
	// A final answer has no tool event. Also recover any messages missed
	// because the bounded event queue overflowed or the payload was withheld.
	if err := p.advance(ctx, nil); err != nil {
		return err
	}
	if b.selection.external.id != "" && p.live.id != "" {
		// Cancellation can stop the synchronous callback before its reset.
		p.resetMessage()
	}
	for id := range tools {
		p.emit(toolUpdate(id, "failed", ""))
	}
	for id, call := range p.calls {
		if call.started {
			p.emit(toolUpdate(id, "failed", ""))
		}
	}
	return p.denied
}

func textBlock(text string) map[string]any {
	return map[string]any{"type": "text", "text": text}
}

func toolUpdate(id, status, text string) map[string]any {
	update := map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": id, "status": status}
	if text != "" {
		update["content"] = []map[string]any{{"type": "content", "content": textBlock(text)}}
	}
	if status != "in_progress" {
		update["rawOutput"] = text
	}
	return update
}

func toolCall(cwd, id, name string, args map[string]any) map[string]any {
	kind := "other"
	switch protocol.CanonicalToolName(name) {
	case "read_file", "list_dir", "read_output", "notebook_read", "lsp_hover", "lsp_document_symbols", "lsp_diagnostics",
		"debug_stack", "debug_variables", "list_subagents", "wait_subagent", "task_inspect":
		kind = "read"
	case "write_file", "replace_in_file", "apply_patch", "edit_lines", "edit_go", "lsp_rename", "notebook_update":
		kind = "edit"
	case protocol.ToolBash, "eval", "eval_create", "eval_control", "spawn_subagent", "resume_subagent",
		"debug_start", "debug_attach", "debug_set_breakpoint", "debug_continue", "debug_step", "debug_pause", "debug_evaluate", "debug_stop":
		kind = "execute"
	case "search_text", "find_files", "lsp_definition", "lsp_references", "lsp_workspace_symbols":
		kind = "search"
	default:
		if strings.HasPrefix(name, "mcp__") {
			kind = "execute"
		}
	}
	call := map[string]any{"sessionUpdate": "tool_call", "toolCallId": id, "title": name, "kind": kind, "status": "in_progress", "rawInput": args}
	var locations []map[string]any
	add := func(item map[string]any) {
		path, _ := item["path"].(string)
		if path == "" {
			return
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(cwd, path)
		}
		location := map[string]any{"path": filepath.Clean(path)}
		if n, ok := item["line"].(float64); ok && n > 0 && n == float64(uint32(n)) {
			location["line"] = uint32(n)
		}
		locations = append(locations, location)
	}
	add(args)
	for _, key := range []string{"files", "patches"} {
		items, _ := args[key].([]any)
		for _, item := range items {
			file, _ := item.(map[string]any)
			add(file)
		}
	}
	if len(locations) != 0 {
		call["locations"] = locations
	}
	return call
}

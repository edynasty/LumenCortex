package acpclient

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/diag"
)

const (
	maxDisplayText = 16 << 10
	maxToolItems   = 256
	truncated      = "… [truncated]"
)

func display(s string, limit int) string {
	return clip(diag.MaskSecrets(s), limit)
}

func clip(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	limit -= len(truncated)
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:max(0, limit)] + truncated
}

func validID(s string) bool {
	return len(s) <= 1024 && strings.TrimSpace(s) != "" && !strings.ContainsAny(s, "\x00\r\n") && diag.MaskSecrets(s) == s
}

func (o Option) accepts(value string) bool {
	return slices.ContainsFunc(o.Options, func(choice Choice) bool { return choice.Value == value })
}

func (t *transport) answer(ctx context.Context, id json.RawMessage, chosen string) error {
	outcome := map[string]string{"outcome": "cancelled"}
	if chosen != "" {
		outcome = map[string]string{"outcome": "selected", "optionId": chosen}
	}
	return t.send(ctx, map[string]any{"id": id, "result": map[string]any{"outcome": outcome}})
}

func (c *client) receive(ctx context.Context, f frame, pending *[]frame) error {
	if f.ID == nil {
		return c.update(f.Params)
	}
	if c.peer.Err() != nil || c.active.Load() <= 0 {
		return ErrProtocol
	}
	p, ok := c.permission(f.Params)
	if !ok || c.cb.Permission == nil {
		if c.dispatch != nil {
			return ErrProtocol
		}
		return c.answer(ctx, f.ID, "")
	}
	// Keep callbacks serial on the caller. A peer may send progress, exit or
	// prematurely end the prompt while the user is deciding. Drain only a
	// bounded backlog and revoke the question if it no longer has an owner.
	ask, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		var size int
		for _, item := range *pending {
			size += len(item.Params) + len(item.ID)
		}
		for {
			select {
			case <-done:
				return
			case <-ask.Done():
				return
			case <-c.peer.Done():
				cancel()
				return
			case item, ok := <-c.frames:
				size += len(item.Params) + len(item.ID)
				if !ok || item.Method == "" || len(*pending) >= maxToolItems || size > maxFrame {
					cancel()
					return
				}
				*pending = append(*pending, item)
			}
		}
	}()
	chosen := c.cb.Permission(ask, p)
	close(done)
	<-stopped
	if err := ctx.Err(); err != nil {
		return err
	}
	if ask.Err() != nil || c.peer.Err() != nil || c.active.Load() <= 0 {
		return ErrProtocol
	}
	if chosen != "" && !slices.ContainsFunc(p.Options, func(o PermissionOption) bool { return o.OptionID == chosen }) {
		return c.answer(ctx, f.ID, "")
	}
	if chosen == "" {
		control, stop := context.WithTimeout(ctx, stopGrace)
		defer stop()
		// A peer may exit immediately after reading this answer. Its shutdown
		// must not override the user's already accepted cancellation.
		_ = c.answer(control, f.ID, "")
		return context.Canceled
	}
	if c.dispatch != nil {
		if !slices.ContainsFunc(p.Options, func(o PermissionOption) bool {
			return o.OptionID == chosen && (o.Kind == "allow_once" || o.Kind == "reject_once")
		}) {
			return ErrProtocol
		}
		outcome := map[string]string{"outcome": "selected", "optionId": chosen}
		return c.sendObserved(ctx, map[string]any{"id": f.ID, "result": map[string]any{"outcome": outcome}}, c.dispatch, EffectPermission)
	}
	return c.answer(ctx, f.ID, chosen)
}

// Cache only bounded, public fields. Neither the raw invocation nor previous
// content/diffs are evidence of what the agent is currently asking to do.
type toolSummary struct {
	title, kind, locations string
}

type toolPatch struct {
	ToolCallID, Title, Kind string
	Locations, Content      json.RawMessage
}

func (c *client) summary(p toolPatch, initial bool) (toolSummary, error) {
	var s toolSummary
	if !initial {
		s = c.tools[p.ToolCallID]
	}
	if strings.TrimSpace(p.Title) != "" {
		s.title = strings.TrimSpace(display(p.Title, 1024))
	}
	if strings.TrimSpace(p.Kind) != "" {
		s.kind = strings.TrimSpace(display(p.Kind, 128))
	}
	if len(p.Locations) > 0 && string(p.Locations) != "null" {
		paths, more, err := prefixItems[struct{ Path string }](p.Locations, 32)
		if err != nil {
			return toolSummary{}, err
		}
		var b strings.Builder
		for _, path := range paths {
			appendLine(&b, display(path.Path, 1024))
		}
		if more {
			appendLine(&b, truncated)
		}
		s.locations = clip(b.String(), 4096)
	}
	return s, nil
}

func (c *client) permission(params json.RawMessage) (Permission, bool) {
	var request struct {
		SessionID string
		ToolCall  *struct {
			toolPatch
			RawInput json.RawMessage
		}
		Options json.RawMessage
	}
	if json.Unmarshal(params, &request) != nil || request.SessionID != c.info.SessionID || request.ToolCall == nil {
		return Permission{}, false
	}
	call := request.ToolCall
	if call.ToolCallID != "" && !validID(call.ToolCallID) {
		return Permission{}, false
	}
	s, err := c.summary(call.toolPatch, false)
	if err != nil {
		return Permission{}, false
	}
	parts, more, err := prefixItems[toolContent](call.Content, maxToolItems)
	if err != nil {
		return Permission{}, false
	}
	var title strings.Builder
	appendLine(&title, s.title)
	if s.kind != s.title {
		appendLine(&title, s.kind)
	}
	appendLine(&title, s.locations)
	for _, part := range parts {
		if title.Len() >= maxDisplayText {
			more = true
			break
		}
		if part.Type == "diff" {
			appendLine(&title, display(part.Path, 1024))
			appendLine(&title, part.diff())
		} else if text := part.text(); text != "" {
			appendLine(&title, display(text, maxDisplayText))
		}
	}
	if more {
		appendLine(&title, truncated)
	}
	description := strings.TrimSpace(title.String())
	if description == "" {
		if call.ToolCallID == "" && (len(call.RawInput) == 0 || string(call.RawInput) == "null") {
			return Permission{}, false
		}
		description = "External tool request (details unavailable)"
		if call.ToolCallID != "" {
			description += "\n" + display(call.ToolCallID, 256)
		}
	}
	options, more, err := prefixItems[PermissionOption](request.Options, maxOptions)
	if err != nil || more {
		return Permission{}, false
	}
	p := Permission{ID: rand.Text(), ToolCallID: call.ToolCallID, Title: display(description, maxDisplayText)}
	for i, o := range options {
		if !validID(o.OptionID) || slices.ContainsFunc(options[:i], func(other PermissionOption) bool { return o.OptionID == other.OptionID }) {
			return Permission{}, false
		}
		switch o.Kind {
		case "allow_once", "reject_once", "allow_always", "reject_always":
			o.Name = display(cmp.Or(strings.TrimSpace(o.Name), o.Kind), 256)
			p.Options = append(p.Options, o)
		}
	}
	return p, len(p.Options) != 0
}

// The enclosing frame has already been validated. Stop decoding before an
// unbounded list can allocate one object per display item.
func prefixItems[T any](raw json.RawMessage, limit int) ([]T, bool, error) {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil, false, nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if token, _ := d.Token(); token != json.Delim('[') {
		return nil, false, ErrProtocol
	}
	var items []T
	for d.More() {
		if len(items) == limit {
			return items, true, nil
		}
		var item T
		if d.Decode(&item) != nil {
			return nil, false, ErrProtocol
		}
		items = append(items, item)
	}
	return items, false, nil
}

func appendLine(b *strings.Builder, text string) {
	if text == "" {
		return
	}
	if b.Len() > 0 {
		b.WriteByte('\n')
	}
	b.WriteString(text)
}

type textBlock struct{ Type, Text string }

type toolContent struct {
	Type, Path, OldText, NewText string
	Content                      textBlock
}

func (item toolContent) text() string {
	if item.Type == "content" && item.Content.Type == "text" {
		return item.Content.Text
	}
	return ""
}

func (item toolContent) diff() string {
	oldText, newText := display(item.OldText, maxDisplayText), display(item.NewText, maxDisplayText)
	return clip("- "+strings.ReplaceAll(oldText, "\n", "\n- ")+"\n+ "+strings.ReplaceAll(newText, "\n", "\n+ "), maxDisplayText)
}

// A parked transport retains only decoded control state, never replay text,
// thought, tool metadata or raw params. Bound both bytes and tiny pushes.
type stateChange struct {
	SessionUpdate                 string
	CurrentModeID, CurrentModelID string
	ConfigOptions                 catalog
}

type statePush struct {
	SessionID string
	Update    stateChange
}

func (t *transport) queueState(params json.RawMessage) bool {
	var push statePush
	if json.Unmarshal(params, &push) != nil || !validID(push.SessionID) || strings.TrimSpace(push.Update.SessionUpdate) == "" {
		return false
	}
	switch push.Update.SessionUpdate {
	case "config_option_update", "current_mode_update", "current_model_update":
	default:
		return true
	}
	t.stateMu.Lock()
	defer t.stateMu.Unlock()
	if t.stateSessionID != "" && push.SessionID != t.stateSessionID {
		return true
	}
	if len(t.states) >= maxToolItems || t.stateBytes+len(params) > maxFrame {
		return false
	}
	t.stateBytes += len(params)
	t.states = append(t.states, push)
	return true
}

// Only the serial owner drains the queue. Keep both sides of a setter
// response in one bounded batch, including any buffered idle updates.
func (c *client) takePending() ([]statePush, int) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c.stateSessionID = c.info.SessionID
	states, boundary := c.states, c.setterBoundary
	c.states, c.stateBytes, c.setterBoundary = nil, 0, 0
	return states, boundary
}

func (c *client) applyPending(setter string) (bool, error) {
	states, _ := c.takePending()
	return c.applyStates(states, setter)
}

// A report counts even if the peer reasserted the old value.
func (c *client) applyStates(states []statePush, setter string) (reported bool, err error) {
	if c.stateErr != nil {
		return false, c.stateErr
	}
	for _, push := range states {
		if push.SessionID != c.info.SessionID {
			continue
		}
		u := push.Update
		switch u.SessionUpdate {
		case "config_option_update":
			reported = reported || setter != "" && hasKind(u.ConfigOptions, setter)
		case "current_mode_update":
			reported = reported || setter == "mode"
		case "current_model_update":
			reported = reported || setter == "model"
		}
		if err := c.applyState(u); err != nil {
			c.stateErr = err
			return false, err
		}
	}
	return reported, nil
}

func (c *client) applyState(u stateChange) error {
	switch u.SessionUpdate {
	case "config_option_update":
		if u.ConfigOptions == nil {
			return ErrProtocol
		}
		return c.replaceOptions(u.ConfigOptions)
	case "current_mode_update":
		return c.current("mode", u.CurrentModeID)
	case "current_model_update":
		return c.current("model", u.CurrentModelID)
	}
	return ErrProtocol
}

func (c *client) update(params json.RawMessage) error {
	var notification struct {
		SessionID string
		Update    struct {
			toolPatch
			stateChange
			Status  string
			Entries json.RawMessage
		}
	}
	if json.Unmarshal(params, &notification) != nil || notification.SessionID == "" {
		return ErrProtocol
	}
	if notification.SessionID != c.info.SessionID {
		return nil
	}
	u := notification.Update
	switch u.SessionUpdate {
	case "":
		return ErrProtocol
	case "agent_message_chunk", "agent_thought_chunk":
		var block textBlock
		if json.Unmarshal(u.Content, &block) != nil || block.Type == "" {
			return ErrProtocol
		}
		if block.Type == "text" {
			emit := c.cb.Text
			if u.SessionUpdate == "agent_thought_chunk" {
				emit = c.cb.Thought
			} else if c.harness == "omp" && ompConnectWarning(block.Text) {
				if c.cb.Activity != nil {
					c.cb.Activity(Activity{Kind: "warning", Text: display(block.Text, maxDisplayText)})
				}
				return nil
			}
			if emit != nil {
				emit(block.Text)
			}
		}
	case "config_option_update", "current_mode_update", "current_model_update":
		if err := c.applyState(u.stateChange); err != nil {
			return err
		}
		if c.cb.Config != nil {
			c.cb.Config(c.info.ConfigOptions)
		}
	case "tool_call", "tool_call_update":
		if !validID(u.ToolCallID) {
			return ErrProtocol
		}
		s, err := c.summary(u.toolPatch, u.SessionUpdate == "tool_call")
		if err != nil {
			return err
		}
		if c.tools == nil {
			c.tools = make(map[string]toolSummary)
		}
		if _, exists := c.tools[u.ToolCallID]; !exists && len(c.tools) >= maxToolItems {
			for id := range c.tools {
				delete(c.tools, id)
				break
			}
		}
		c.tools[u.ToolCallID] = s
		if c.cb.Activity == nil {
			return nil
		}
		parts, more, err := prefixItems[toolContent](u.Content, maxToolItems)
		if err != nil {
			return err
		}
		a := Activity{ID: u.ToolCallID, Kind: u.SessionUpdate, Title: cmp.Or(s.title, s.kind), Status: display(u.Status, 64)}
		var text strings.Builder
		for _, part := range parts {
			if text.Len() >= maxDisplayText {
				more = true
				break
			}
			if msg := part.text(); msg != "" {
				appendLine(&text, display(msg, maxDisplayText))
			}
		}
		if more {
			appendLine(&text, truncated)
		}
		a.Text = display(text.String(), maxDisplayText)
		c.cb.Activity(a)
		for _, part := range parts {
			if part.Type == "diff" {
				c.cb.Activity(Activity{ID: a.ID, Kind: "diff", Title: display(part.Path, 1024), Status: a.Status, Text: part.diff()})
			}
		}
	case "plan":
		if c.cb.Activity == nil {
			return nil
		}
		entries, more, err := prefixItems[struct{ Content, Status string }](u.Entries, maxToolItems)
		if err != nil {
			return err
		}
		var plan strings.Builder
		for _, e := range entries {
			if plan.Len() >= maxDisplayText {
				more = true
				break
			}
			appendLine(&plan, "["+display(e.Status, 64)+"] "+display(e.Content, maxDisplayText))
		}
		if more {
			appendLine(&plan, truncated)
		}
		c.cb.Activity(Activity{Kind: "plan", Text: display(plan.String(), maxDisplayText)})
	}
	return nil
}

func ompConnectWarning(text string) bool {
	rest, ok := strings.CutPrefix(strings.TrimSpace(text), `MCP server "`)
	if !ok {
		return false
	}
	name, tail, ok := strings.Cut(rest, `" failed to connect`)
	return ok && name != "" && !strings.ContainsAny(name, "\"\r\n") && (tail == "" || strings.HasPrefix(tail, ":"))
}

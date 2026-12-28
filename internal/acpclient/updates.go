package acpclient

import (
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
	maxOptions     = 64
	maxChoices     = 1024
	maxDisplayText = 16 << 10
)

func display(s string, limit int) string {
	s = diag.MaskSecrets(s)
	if len(s) <= limit {
		return s
	}
	for !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit] + "…"
}

func validID(s string) bool {
	return len(s) <= 1024 && strings.TrimSpace(s) != "" && !strings.ContainsAny(s, "\x00\r\n") && diag.MaskSecrets(s) == s
}

func (o Option) accepts(value string) bool {
	return slices.ContainsFunc(o.Options, func(choice Choice) bool { return choice.Value == value })
}

type catalog []Option

// ACP select options may be flat or grouped. Drop metadata and descriptions;
// never reinterpret a future type as a selectable string.
func (cat *catalog) UnmarshalJSON(data []byte) error {
	var raw []struct {
		ID, Name, Category, Type string
		CurrentValue, Options    json.RawMessage
	}
	if len(data) > 512<<10 || json.Unmarshal(data, &raw) != nil || len(raw) > maxOptions {
		return ErrProtocol
	}
	result := make(catalog, 0, len(raw))
	choices := 0
	for _, item := range raw {
		if item.Type != "select" {
			continue
		}
		if !validID(item.ID) || slices.ContainsFunc(result, func(o Option) bool { return o.ID == item.ID }) {
			return ErrProtocol
		}
		o := Option{ID: item.ID, Name: display(cmp.Or(item.Name, item.ID), 256), Category: display(item.Category, 128)}
		var groups []struct {
			Choice
			Options []Choice
		}
		if json.Unmarshal(item.Options, &groups) != nil || json.Unmarshal(item.CurrentValue, &o.CurrentValue) != nil ||
			o.CurrentValue != "" && !validID(o.CurrentValue) {
			return ErrProtocol
		}
		for _, g := range groups {
			if g.Options == nil {
				o.Options = append(o.Options, g.Choice)
			} else {
				o.Options = append(o.Options, g.Options...)
			}
		}
		choices += len(o.Options)
		if choices > maxChoices {
			return ErrProtocol
		}
		for i, choice := range o.Options {
			if !validID(choice.Value) {
				return ErrProtocol
			}
			o.Options[i].Name = display(cmp.Or(choice.Name, choice.Value), 256)
		}
		result = append(result, o)
	}
	*cat = result
	return nil
}

func (c *client) receive(ctx context.Context, f frame, prompting bool) error {
	if f.ID == nil {
		// session/load replays history on this same stream. It must not be
		// displayed, accumulated or fed back as part of this turn.
		if prompting && f.Method == "session/update" {
			return c.update(f.Params)
		}
		return nil
	}
	if f.ID[0] != '"' && f.ID[0] != '-' && (f.ID[0] < '0' || f.ID[0] > '9') {
		return ErrProtocol
	}
	if f.Method != "session/request_permission" {
		// Includes every fs/* and terminal/* callback. No local side effects.
		return c.send(ctx, map[string]any{"id": f.ID, "error": map[string]any{"code": -32601, "message": "Method not found"}})
	}
	outcome := map[string]string{"outcome": "cancelled"}
	if prompting && c.cb.Permission != nil {
		if permission, ok := c.permission(f.Params); ok && c.peer.Err() == nil {
			chosen := c.cb.Permission(c.peer, permission)
			if c.peer.Err() == nil && slices.ContainsFunc(permission.Options, func(o PermissionOption) bool { return o.OptionID == chosen }) {
				outcome = map[string]string{"outcome": "selected", "optionId": chosen}
			}
		}
	}
	return c.send(ctx, map[string]any{"id": f.ID, "result": map[string]any{"outcome": outcome}})
}

func (c *client) permission(params json.RawMessage) (Permission, bool) {
	var request struct {
		SessionID string
		ToolCall  struct {
			Title     string
			Content   []toolContent
			Locations []struct{ Path string }
		}
		Options []PermissionOption
	}
	if len(params) > 512<<10 || json.Unmarshal(params, &request) != nil || request.SessionID != c.info.SessionID || len(request.Options) > maxOptions {
		return Permission{}, false
	}
	// The external agent owns execution. Show only its public description,
	// paths and display content, never rawInput/rawOutput or opaque metadata.
	call := request.ToolCall
	var title strings.Builder
	title.WriteString(call.Title)
	for _, loc := range call.Locations {
		title.WriteString("\n" + loc.Path)
	}
	for _, item := range call.Content {
		if text := item.text(); text != "" {
			title.WriteString("\n" + text)
		} else if item.Type == "diff" {
			title.WriteString("\n" + item.Path + "\n" + item.diff())
		}
	}
	description := strings.TrimSpace(title.String())
	if description == "" || display(description, maxDisplayText) != description {
		return Permission{}, false // don't authorize an obscured request
	}
	p := Permission{ID: rand.Text(), Title: description}
	for i, o := range request.Options {
		if !validID(o.OptionID) || slices.ContainsFunc(request.Options[:i], func(other PermissionOption) bool { return o.OptionID == other.OptionID }) {
			return Permission{}, false
		}
		if o.Kind == "allow_once" || o.Kind == "reject_once" {
			if !validID(o.Name) {
				return Permission{}, false
			}
			p.Options = append(p.Options, o)
		}
	}
	return p, len(p.Options) != 0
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
	return "- " + strings.ReplaceAll(item.OldText, "\n", "\n- ") + "\n+ " + strings.ReplaceAll(item.NewText, "\n", "\n+ ")
}

func (c *client) update(params json.RawMessage) error {
	var notification struct {
		SessionID string
		Update    json.RawMessage
	}
	if json.Unmarshal(params, &notification) != nil || notification.SessionID == "" {
		return ErrProtocol
	}
	if notification.SessionID != c.info.SessionID {
		return nil
	}
	var u struct {
		SessionUpdate, ToolCallID, Title, Status string
		Content                                  json.RawMessage
		ConfigOptions                            catalog
		Entries                                  []struct{ Content, Status string }
	}
	if json.Unmarshal(notification.Update, &u) != nil || u.SessionUpdate == "" {
		return ErrProtocol
	}
	switch u.SessionUpdate {
	case "agent_message_chunk", "agent_thought_chunk":
		var block textBlock
		if json.Unmarshal(u.Content, &block) != nil || block.Type == "" {
			return ErrProtocol
		}
		if block.Type == "text" {
			emit := c.cb.Text
			if u.SessionUpdate == "agent_thought_chunk" {
				emit = c.cb.Thought
			}
			if emit != nil {
				emit(block.Text)
			}
		}
	case "config_option_update":
		if u.ConfigOptions == nil {
			return ErrProtocol
		}
		c.info.ConfigOptions = u.ConfigOptions
		if c.cb.Config != nil {
			c.cb.Config(u.ConfigOptions)
		}
	case "tool_call", "tool_call_update":
		if !validID(u.ToolCallID) {
			return ErrProtocol
		}
		var parts []toolContent
		if u.Content != nil && (json.Unmarshal(u.Content, &parts) != nil || len(parts) > 256) {
			return ErrProtocol
		}
		if c.cb.Activity == nil {
			return nil
		}
		a := Activity{ID: u.ToolCallID, Kind: u.SessionUpdate, Title: display(u.Title, 1024), Status: display(u.Status, 64)}
		var text strings.Builder
		for _, part := range parts {
			if msg := part.text(); msg != "" && text.Len() < maxDisplayText {
				if text.Len() > 0 {
					text.WriteByte('\n')
				}
				text.WriteString(msg)
			}
		}
		a.Text = display(text.String(), maxDisplayText)
		c.cb.Activity(a)
		for _, part := range parts {
			if part.Type == "diff" {
				c.cb.Activity(Activity{ID: a.ID, Kind: "diff", Title: display(part.Path, 1024), Status: a.Status, Text: display(part.diff(), maxDisplayText)})
			}
		}
	case "plan":
		if c.cb.Activity == nil {
			return nil
		}
		var plan strings.Builder
		for _, e := range u.Entries {
			if plan.Len() > 0 {
				plan.WriteByte('\n')
			}
			plan.WriteString("[" + e.Status + "] " + e.Content)
			if plan.Len() >= maxDisplayText {
				break
			}
		}
		c.cb.Activity(Activity{Kind: "plan", Text: display(plan.String(), maxDisplayText)})
	}
	return nil
}

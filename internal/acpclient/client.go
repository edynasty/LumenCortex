// Package acpclient runs one external Agent Client Protocol v1 turn or setup probe.
package acpclient

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
)

// Peer error bodies and process diagnostics must not cross the runtime boundary.
var (
	ErrMissing  = errors.New("external harness executable unavailable")
	ErrAuth     = errors.New("external harness authentication required")
	ErrSetup    = errors.New("external harness setup required")
	ErrProtocol = errors.New("external harness protocol failure")
)

type Launch struct {
	Harness, Path, Dir string
	Args, Env          []string
	MCPServers         []map[string]any
}

type Setting struct {
	ID    string `json:"id"`
	Value string `json:"value"`
}

type Choice struct {
	Value string `json:"value"`
	Name  string `json:"name"`
}

type Option struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Category     string   `json:"category,omitempty"`
	CurrentValue string   `json:"currentValue"`
	Options      []Choice `json:"options"`
}

type PermissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

type Permission struct {
	ID      string             `json:"id"`
	Title   string             `json:"title"`
	Options []PermissionOption `json:"options"`
}

type Activity struct {
	ID     string `json:"id,omitempty"`
	Kind   string `json:"kind"`
	Title  string `json:"title,omitempty"`
	Status string `json:"status,omitempty"`
	Text   string `json:"text,omitempty"`
}

type Info struct {
	SessionID     string
	Version       string
	ConfigOptions []Option
}

// Callbacks run serially on the caller. Permission must return on context
// cancellation, including when the peer exits before the user answers.
type Callbacks struct {
	Ready      func(Info) error
	Text       func(string)
	Thought    func(string)
	Activity   func(Activity)
	Config     func([]Option)
	Permission func(context.Context, Permission) string
}

type client struct {
	*transport
	info   Info
	cb     Callbacks
	nextID int
}

// Run opens a fresh, contained process even on continuation. A nil prompt is
// strictly discovery/configuration; never retry a prompt or replace a lost ID.
func Run(ctx context.Context, launch Launch, remoteID string, settings []Setting, prompt []map[string]any, cb Callbacks) (info Info, err error) {
	if err := ctx.Err(); err != nil {
		return Info{}, err
	}
	if prompt != nil && len(prompt) == 0 || len(settings) > maxOptions {
		return Info{}, ErrProtocol
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Hour)
	defer cancel()
	t, err := start(ctx, launch)
	if err != nil {
		return Info{}, err
	}
	c := client{transport: t, cb: cb}
	defer func() {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		if c.info.SessionID != "" && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
			control, stop := context.WithTimeout(context.Background(), stopGrace)
			_ = c.send(control, map[string]any{"method": "session/cancel", "params": map[string]string{"sessionId": c.info.SessionID}})
			stop()
		}
		if t.close() != nil && err == nil {
			err = ErrProtocol
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
	}()

	setup, stop := context.WithTimeout(ctx, 30*time.Second)
	err = c.open(setup, launch, remoteID, settings, prompt)
	stop()
	if err != nil {
		return c.info, err
	}
	if cb.Ready != nil {
		if err := cb.Ready(c.info); err != nil {
			return c.info, err
		}
	}
	if prompt == nil {
		return c.info, nil
	}
	var result struct{ StopReason string }
	err = c.call(ctx, "session/prompt", map[string]any{"sessionId": c.info.SessionID, "prompt": prompt}, &result)
	if err == nil && result.StopReason != "end_turn" {
		err = ErrProtocol
	}
	return c.info, err
}

type capabilities struct {
	LoadSession        bool
	MCPCapabilities    struct{ HTTP, SSE bool }
	PromptCapabilities struct{ EmbeddedContext, Image, Audio bool }
}

func (caps capabilities) supports(servers, prompt []map[string]any) bool {
	for _, server := range servers {
		switch server["type"] {
		case nil, "stdio":
		case "http":
			if !caps.MCPCapabilities.HTTP {
				return false
			}
		case "sse":
			if !caps.MCPCapabilities.SSE {
				return false
			}
		default:
			return false
		}
	}
	for _, block := range prompt {
		switch block["type"] {
		case "text", "resource_link":
		case "resource":
			if !caps.PromptCapabilities.EmbeddedContext {
				return false
			}
		case "image":
			if !caps.PromptCapabilities.Image {
				return false
			}
		case "audio":
			if !caps.PromptCapabilities.Audio {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (c *client) open(ctx context.Context, launch Launch, remoteID string, settings []Setting, prompt []map[string]any) error {
	var init struct {
		ProtocolVersion   int
		AgentInfo         struct{ Name, Version string }
		AgentCapabilities capabilities
	}
	if err := c.call(ctx, "initialize", map[string]any{
		"protocolVersion": 1, "clientCapabilities": struct{}{},
	}, &init); err != nil {
		return err
	}
	if init.ProtocolVersion != 1 || remoteID != "" && !init.AgentCapabilities.LoadSession {
		return ErrProtocol
	}
	c.info.Version = display(init.AgentInfo.Version, 128)
	if !init.AgentCapabilities.supports(launch.MCPServers, prompt) {
		return ErrSetup
	}
	servers := launch.MCPServers
	if servers == nil {
		servers = []map[string]any{}
	}
	params := map[string]any{"cwd": launch.Dir, "mcpServers": servers}
	method := "session/new"
	if remoteID != "" {
		method, params["sessionId"] = "session/load", remoteID
		c.info.SessionID = remoteID
	}
	var session struct {
		SessionID     string
		ConfigOptions catalog
	}
	if err := c.call(ctx, method, params, &session); err != nil {
		return err
	}
	if remoteID != "" {
		if session.SessionID != "" && session.SessionID != remoteID {
			return ErrProtocol
		}
		session.SessionID = remoteID
	}
	if !validID(session.SessionID) {
		return ErrProtocol
	}
	c.info.SessionID, c.info.ConfigOptions = session.SessionID, session.ConfigOptions
	if err := c.configure(ctx, settings); err != nil {
		return err
	}
	// authMethods advertises possibilities, not login state. An unconfigured
	// OMP can initialize and create a session with only mode and thinking.
	var model, thinking, mode bool
	for _, o := range c.info.ConfigOptions {
		switch {
		case o.ID == "model" || o.Category == "model":
			if !o.accepts(o.CurrentValue) {
				return ErrSetup
			}
			model = true
		case o.ID == "thinking":
			thinking = true
		case o.ID == "mode":
			mode = true
		}
	}
	if !model && (strings.EqualFold(init.AgentInfo.Name, "omp") || launch.Harness == "omp" && mode && thinking) {
		return ErrSetup
	}
	return ctx.Err()
}

func (c *client) configure(ctx context.Context, settings []Setting) error {
	for i, s := range settings {
		if slices.ContainsFunc(settings[:i], func(prior Setting) bool { return s.ID == prior.ID }) ||
			!slices.ContainsFunc(c.info.ConfigOptions, func(o Option) bool { return o.ID == s.ID && o.accepts(s.Value) }) {
			return ErrSetup
		}
		var result struct{ ConfigOptions catalog }
		if err := c.call(ctx, "session/set_config_option", map[string]string{
			"sessionId": c.info.SessionID, "configId": s.ID, "value": s.Value,
		}, &result); err != nil {
			return err
		}
		// A model change can replace the available effort values. Validate
		// each subsequent choice against the new catalog, never a probe cache.
		c.info.ConfigOptions = result.ConfigOptions
	}
	for _, s := range settings {
		if !slices.ContainsFunc(c.info.ConfigOptions, func(o Option) bool {
			return o.ID == s.ID && o.CurrentValue == s.Value && o.accepts(s.Value)
		}) {
			return ErrSetup
		}
	}
	return nil
}

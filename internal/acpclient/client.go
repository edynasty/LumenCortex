// Package acpclient drives a single, serial Agent Client Protocol v1 session over stdio.
package acpclient

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/edynasty/LumenCortex/config"
)

// Peer error bodies and process diagnostics must not cross the runtime boundary.
var (
	ErrMissing           = errors.New("external harness executable unavailable")
	ErrAuth              = errors.New("external harness authentication required")
	ErrSetup             = errors.New("external harness setup required")
	ErrProtocol          = errors.New("external harness protocol failure")
	ErrOutputLimit       = errors.New("external agent reached its token or turn request limit")
	ErrRefusal           = errors.New("external agent refused the request")
	ErrResumeUnsupported = errors.New("external agent cannot restore a closed session; start a new conversation")
)

type Launch struct {
	Harness, Path, Dir string
	Args, Env          []string
	MCPServers         []map[string]any
	AuthMethod         string
	spec               config.Harness // private registry revision, never copied into a public response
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
	// Dispatch metadata stays in the adapter, never in a public catalog or storage.
	setter  string
	boolean bool
}

type PermissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

type Permission struct {
	ToolCallID string             `json:"-"` // link an upstream ACP tool patch, not the authorization nonce
	ID         string             `json:"id"`
	Title      string             `json:"title"`
	Options    []PermissionOption `json:"options"`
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
	info       Info
	cb         Callbacks
	nextID     int
	harness    string
	caps       capabilities
	legacy     []Option
	stateErr   error // a failed parked transition invalidates subsequent inspections and turns
	tools      map[string]toolSummary
	dispatch   *DispatchObserver // only a one-shot, never a parked peer
	stopReason string
}

// Session has exactly one owner at a time. It may be parked between turns,
// but never retains the caller's context, approval callback or output buffers.
type Session struct{ c client }

// Open starts the transport outside the caller's cancellation tree so that a
// per-turn deadline cannot kill a parked process or preempt session/cancel.
func Open(ctx context.Context, launch Launch, remoteID string) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	t, err := start(context.Background(), launch)
	if err != nil {
		return nil, err
	}
	s := &Session{c: client{transport: t, harness: launch.Harness}}
	setup, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	if err := s.c.open(setup, launch, remoteID); err != nil {
		s.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	return s, nil
}

func (s *Session) Close() error          { return s.c.close() }
func (s *Session) Done() <-chan struct{} { return s.c.peer.Done() }
func (s *Session) Alive() bool           { return s.c.peer.Err() == nil && !s.c.process.RootExited() }

// Info returns the applied snapshot without consuming later idle updates.
func (s *Session) Info() Info { return s.c.info }

// Inspect applies queued updates while the session is parked, without sending
// an RPC. A failed transition cannot be cleared by inspecting the peer again.
func (s *Session) Inspect() (Info, error) {
	if _, err := s.c.applyPending(""); err != nil {
		return Info{}, err
	}
	return s.Info(), nil
}

// Restorable reports the immutable initialization handshake, not peer liveness.
// Pool owners can inspect it without sending an RPC or waiting on the reader.
func (s *Session) Restorable() bool { return s.c.caps.restoreMethod() != "" }

// Run is the short-lived discovery path. A nil prompt never sends a turn.
func Run(ctx context.Context, launch Launch, remoteID string, settings []Setting, prompt []map[string]any, cb Callbacks) (Info, error) {
	s, err := Open(ctx, launch, remoteID)
	if err != nil {
		return Info{}, err
	}
	err = s.Turn(ctx, nil, settings, prompt, cb)
	if closeErr := s.Close(); err == nil {
		err = closeErr
	}
	return s.Info(), err
}

// Turn restores confirmed settings before accepting any user input. The caller
// must discard the session on error: a prompt with unknown outcome is never retried.
func (s *Session) Turn(ctx context.Context, saved, settings []Setting, prompt []map[string]any, cb Callbacks) (err error) {
	c := &s.c
	if prompt != nil && len(prompt) == 0 {
		return ErrProtocol
	}
	ctx, stop := context.WithTimeout(ctx, 2*time.Hour)
	defer stop()
	defer func() {
		c.cb, c.tools = Callbacks{}, nil
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			control, cancel := context.WithTimeout(context.Background(), stopGrace)
			_ = c.send(control, map[string]any{"method": "session/cancel", "params": map[string]string{"sessionId": c.info.SessionID}})
			cancel()
		}
	}()
	// Runtime labels embedded text with the relative file path. Preserve that
	// context for text-only peers without advertising unsupported resources.
	if !c.caps.PromptCapabilities.EmbeddedContext {
		copied := false
		for i, block := range prompt {
			if block["type"] != "resource" {
				continue
			}
			r, _ := block["resource"].(map[string]any)
			text, ok := r["text"].(string)
			if !ok {
				return ErrSetup
			}
			if !copied {
				prompt = slices.Clone(prompt)
				copied = true
			}
			prompt[i] = map[string]any{"type": "text", "text": text}
		}
	}
	if !c.caps.supports(nil, prompt) {
		return ErrSetup
	}
	setup, cancel := context.WithTimeout(ctx, 30*time.Second)
	err = c.configure(setup, saved, settings)
	cancel()
	if err != nil {
		return err
	}
	if cb.Ready != nil {
		if err := cb.Ready(c.info); err != nil {
			return err
		}
	}
	if prompt == nil {
		return ctx.Err()
	}
	c.cb = cb
	var result struct{ StopReason string }
	if err := c.call(ctx, "session/prompt", map[string]any{"sessionId": c.info.SessionID, "prompt": prompt}, &result); err != nil {
		return err
	}
	c.stopReason = result.StopReason
	switch result.StopReason {
	case "end_turn":
		return nil
	case "cancelled":
		return context.Canceled
	case "max_tokens", "max_turn_requests":
		return ErrOutputLimit
	case "refusal":
		return ErrRefusal
	default:
		return ErrProtocol
	}
}

type capabilities struct {
	LoadSession         bool
	SessionCapabilities struct{ Resume json.RawMessage }
	MCPCapabilities     struct{ HTTP, SSE bool }
	PromptCapabilities  struct{ EmbeddedContext, Image, Audio bool }
}

func (caps capabilities) restoreMethod() string {
	resume := caps.SessionCapabilities.Resume
	switch {
	case len(resume) > 0 && (resume[0] == '{' || string(resume) == "true"):
		return "session/resume"
	case caps.LoadSession:
		return "session/load"
	default:
		return ""
	}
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

func (c *client) open(ctx context.Context, launch Launch, remoteID string) error {
	var init struct {
		ProtocolVersion   int
		AgentInfo         struct{ Name, Version string }
		AgentCapabilities capabilities
		AuthMethods       []struct{ ID string }
	}
	if err := c.call(ctx, "initialize", map[string]any{
		"protocolVersion": 1, "clientCapabilities": struct{}{},
	}, &init); err != nil {
		return err
	}
	if init.ProtocolVersion != 1 {
		return ErrProtocol
	}
	c.caps = init.AgentCapabilities
	c.info.Version = display(init.AgentInfo.Version, 128)
	if !c.caps.supports(launch.MCPServers, nil) {
		return ErrSetup
	}
	// Merely advertising authMethods says nothing about the user's login state.
	if method := launch.AuthMethod; method != "" {
		if !slices.ContainsFunc(init.AuthMethods, func(m struct{ ID string }) bool { return m.ID == method }) {
			return ErrAuth
		}
		if err := c.call(ctx, "authenticate", map[string]string{"methodId": method}, &struct{}{}); err != nil {
			return err
		}
	}
	servers := launch.MCPServers
	if servers == nil {
		servers = []map[string]any{}
	}
	params := map[string]any{"cwd": launch.Dir, "mcpServers": servers}
	method := "session/new"
	if remoteID != "" {
		if !validID(remoteID) {
			return ErrSetup
		}
		method = c.caps.restoreMethod()
		if method == "" {
			return ErrResumeUnsupported
		}
		params["sessionId"] = remoteID
		c.info.SessionID = remoteID
	}
	var session sessionResult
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
	c.info.SessionID = session.SessionID
	if err := c.setCatalog(session); err != nil {
		return err
	}
	// A new session's ID and all legacy menus may first appear in the
	// response. Apply the stream over that baseline, in wire order.
	if _, err := c.applyPending(""); err != nil {
		return err
	}
	// Only OMP is known to return a catalog with mode/effort but no model
	// when its account has not been initialized. Other v1 agents need no model menu.
	if launch.Harness == "omp" {
		model, mode, thinking := false, false, false
		for _, o := range c.info.ConfigOptions {
			switch optionKind(o) {
			case "model":
				if !o.accepts(o.CurrentValue) {
					return ErrSetup
				}
				model = true
			case "mode":
				mode = true
			case "thought_level":
				thinking = true
			}
		}
		if !model && (mode && thinking || init.AgentInfo.Name == "omp") {
			return ErrSetup
		}
	}
	return ctx.Err()
}

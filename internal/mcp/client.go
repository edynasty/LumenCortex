package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/shell"
)

var (
	ErrClosed             = errors.New("mcp client is closed")
	ErrTooManyPending     = errors.New("mcp pending request limit exceeded")
	ErrMessageTooLarge    = errors.New("mcp message exceeds runtime limit")
	ErrToolResultTooLarge = errors.New("mcp tool result exceeds runtime limit")
)

// closeGrace bounds how long Close waits for a server to exit on its own after its stdin closes: a
// server that stops what it started (playwright-mcp closes its Chromium) does so on exit, and only a
// server that does not is signalled.
const closeGrace = 2 * time.Second

type clientOptions struct {
	onToolsListChanged func()
	execution          config.Execution
}

type Client struct {
	cfg         Config
	secrets     credentials
	cmd         *exec.Cmd
	process     *shell.ManagedProcess
	processDone chan struct{}
	cleanupErr  error
	stdin       io.WriteCloser
	stdout      *bufio.Reader
	lifetime    context.Context
	cancel      context.CancelFunc

	onToolsListChanged func()

	writeGate chan struct{}
	pendingMu sync.Mutex
	pending   map[int64]chan response
	nextID    atomic.Int64

	toolsMu sync.RWMutex
	tools   []Tool

	statusMu        sync.RWMutex
	lastError       string
	protocolVersion string

	closed    atomic.Bool
	closeOnce sync.Once
	done      chan struct{}
}

func Start(ctx context.Context, cfg Config) (*Client, error) {
	return startClient(ctx, cfg, clientOptions{})
}

func startClient(ctx context.Context, cfg Config, opts clientOptions) (*Client, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.ID) == "" {
		return nil, errors.New("mcp server id is required")
	}
	if cfg.transport() != TransportStdio {
		return nil, fmt.Errorf("mcp server %q: the stdio client cannot start the %s transport", cfg.ID, cfg.transport())
	}
	if strings.TrimSpace(cfg.Command) == "" {
		return nil, errors.New("mcp command is required")
	}
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	if cfg.ProtocolMode == "" {
		cfg.ProtocolMode = ModeLegacy
	}
	if cfg.ProtocolMode != ModeLegacy && cfg.ProtocolMode != ModeModern {
		return nil, errors.New("unsupported mcp protocol mode")
	}
	workspace := cfg.Workspace
	if workspace == "" {
		workspace = "."
	}
	workspace, err := filepath.Abs(workspace)
	if err != nil {
		return nil, err
	}
	cfg.Workspace = workspace

	execution := opts.execution
	if cfg.clientOwned {
		execution = config.Execution{}
	}
	path, err := execution.LookPath(cfg.Command)
	if err != nil {
		return nil, fmt.Errorf("mcp server %s: command %q is not available: %w", cfg.ID, cfg.Command, err)
	}
	var secrets credentials
	env, err := resolvedEnv(cfg, &secrets, execution)
	if err != nil {
		return nil, err
	}

	procCtx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(procCtx, path, cfg.Args...)
	cmd.Dir = workspace
	cmd.Env = env
	stdinReader, stdin, err := os.Pipe()
	if err != nil {
		cancel()
		return nil, err
	}
	cmd.Stdin = stdinReader
	// Own stdout outside exec.Cmd: Wait must not close it before readLoop
	// consumes the server's final response. Tree cleanup guarantees EOF.
	stdoutPipe, stdoutWriter, err := os.Pipe()
	if err != nil {
		_ = stdinReader.Close()
		_ = stdin.Close()
		cancel()
		return nil, err
	}
	cmd.Stdout = stdoutWriter
	// Leave stderr on the null device: server diagnostics may include credentials.
	cmd.WaitDelay = closeGrace
	process, err := shell.StartManaged(cmd)
	_ = stdinReader.Close()
	_ = stdoutWriter.Close()
	if err != nil {
		_ = stdin.Close()
		_ = stdoutPipe.Close()
		cancel()
		return nil, err
	}

	client := &Client{
		cfg:                cfg,
		secrets:            secrets,
		cmd:                cmd,
		process:            process,
		processDone:        make(chan struct{}),
		stdin:              stdin,
		stdout:             bufio.NewReaderSize(stdoutPipe, 64<<10),
		lifetime:           procCtx,
		cancel:             cancel,
		onToolsListChanged: opts.onToolsListChanged,
		writeGate:          make(chan struct{}, 1),
		pending:            make(map[int64]chan response),
		done:               make(chan struct{}),
	}
	go client.readLoop()
	go func() {
		err := process.Wait()
		if errors.Is(err, shell.ErrCleanup) {
			client.cleanupErr = err
			client.setLastError(err.Error())
		}
		select {
		case <-client.done:
		case <-time.After(closeGrace):
			// A process-group-only platform cannot follow a detached writer.
		}
		_ = stdoutPipe.Close()
		close(client.processDone)
	}()
	stop := context.AfterFunc(ctx, func() { _ = client.stdin.Close() })
	defer stop()

	if err := client.negotiate(ctx); err != nil {
		return nil, errors.Join(err, client.Close())
	}
	tools, err := client.ListTools(ctx)
	if err != nil {
		return nil, errors.Join(err, client.Close())
	}
	client.toolsMu.Lock()
	client.tools = tools
	client.toolsMu.Unlock()
	return client, nil
}

func (c *Client) negotiate(ctx context.Context) error {
	if c.cfg.ProtocolMode == ModeModern {
		var discover map[string]any
		if err := c.Request(ctx, "server/discover", map[string]any{}, &discover); err != nil {
			return fmt.Errorf("mcp modern discover: %w", err)
		}
		c.statusMu.Lock()
		c.protocolVersion = ProtocolModern
		c.statusMu.Unlock()
		return nil
	}

	var result struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	err := c.request(ctx, "initialize", map[string]any{
		"protocolVersion": ProtocolLegacy,
		"capabilities": map[string]any{
			"roots": map[string]any{"listChanged": false},
		},
		"clientInfo": map[string]any{"name": "LumenCortex", "version": "0.1.0"},
	}, &result, true)
	if err != nil {
		return fmt.Errorf("mcp initialize: %w", err)
	}
	if result.ProtocolVersion == "" {
		result.ProtocolVersion = ProtocolLegacy
	}
	c.statusMu.Lock()
	c.protocolVersion = result.ProtocolVersion
	c.statusMu.Unlock()
	return c.notify(ctx, "notifications/initialized", map[string]any{})
}

func (c *Client) Request(ctx context.Context, method string, params map[string]any, result any) error {
	return c.request(ctx, method, params, result, false)
}

func (c *Client) request(ctx context.Context, method string, params map[string]any, result any, skipModernMeta bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.closed.Load() {
		return ErrClosed
	}
	id := c.nextID.Add(1)
	ch := make(chan response, 1)

	c.pendingMu.Lock()
	if len(c.pending) >= MaxPendingRequests {
		c.pendingMu.Unlock()
		return ErrTooManyPending
	}
	c.pending[id] = ch
	c.pendingMu.Unlock()

	if !skipModernMeta && c.cfg.ProtocolMode == ModeModern {
		params = c.withModernMeta(params)
	}
	if params == nil {
		params = map[string]any{}
	}
	if err := c.write(ctx, map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	}); err != nil {
		c.removePending(id)
		return err
	}

	select {
	case res := <-ch:
		if res.err != nil {
			if dst, ok := result.(*CallToolResult); ok && res.boundID != "" {
				dst.boundID = res.boundID
			}
			return res.err
		}
		return c.cfg.decodeResult(res.result, res.extra, result)
	case <-ctx.Done():
		if c.removePending(id) {
			// Cancellation is best effort, bounded independently of the expired call.
			control, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_ = c.notify(control, "notifications/cancelled", map[string]any{
				"requestId": id,
				"reason":    ctx.Err().Error(),
			})
		}
		return ctx.Err()
	case <-c.done:
		c.removePending(id)
		return ErrClosed
	}
}

func (c *Client) Notify(method string, params map[string]any) error {
	ctx, cancel := context.WithTimeout(context.Background(), DefaultCatalogTimeout)
	defer cancel()
	return c.notify(ctx, method, params)
}

func (c *Client) notify(ctx context.Context, method string, params map[string]any) error {
	if c.closed.Load() {
		return ErrClosed
	}
	if c.cfg.ProtocolMode == ModeModern {
		params = c.withModernMeta(params)
	}
	return c.write(ctx, map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
	})
}

func (c *Client) ListTools(ctx context.Context) ([]Tool, error) {
	var all []Tool
	cursor := ""
	for page := 0; page < MaxToolPages; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var result struct {
			Tools      []Tool `json:"tools"`
			NextCursor string `json:"nextCursor,omitempty"`
		}
		if err := c.Request(ctx, "tools/list", params, &result); err != nil {
			return nil, err
		}
		for _, tool := range result.Tools {
			if len(all) >= MaxTools {
				return all, nil
			}
			if tool.InputSchema == nil {
				tool.InputSchema = map[string]any{"type": "object"}
			}
			all = append(all, tool)
		}
		if result.NextCursor == "" {
			return all, nil
		}
		cursor = result.NextCursor
	}
	return all, nil
}

func (c *Client) CallTool(ctx context.Context, name string, arguments map[string]any) (CallToolResult, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return CallToolResult{}, errors.New("mcp tool name is required")
	}
	var result CallToolResult
	if err := c.Request(ctx, "tools/call", map[string]any{
		"name":      name,
		"arguments": arguments,
	}, &result); err != nil {
		return CallToolResult{boundID: result.boundID}, err
	}
	return result, nil
}

func (c *Client) Tools() []Tool {
	c.toolsMu.RLock()
	defer c.toolsMu.RUnlock()
	out := make([]Tool, len(c.tools))
	copy(out, c.tools)
	return out
}

func (c *Client) RefreshTools(ctx context.Context) ([]Tool, error) {
	tools, err := c.ListTools(ctx)
	if err != nil {
		return nil, err
	}
	c.toolsMu.Lock()
	c.tools = tools
	c.toolsMu.Unlock()
	return tools, nil
}

func (c *Client) Status() Status {
	c.pendingMu.Lock()
	pending := len(c.pending)
	c.pendingMu.Unlock()
	c.toolsMu.RLock()
	toolCount := len(c.tools)
	c.toolsMu.RUnlock()
	c.statusMu.RLock()
	lastError := c.lastError
	version := c.protocolVersion
	c.statusMu.RUnlock()
	status := Status{
		ID:              c.cfg.ID,
		Name:            c.cfg.Name,
		Command:         c.cfg.Command,
		Transport:       TransportStdio,
		Workspace:       c.cfg.Workspace,
		ProtocolMode:    c.cfg.ProtocolMode,
		ProtocolVersion: version,
		Running:         !c.closed.Load(),
		PendingRequests: pending,
		Tools:           toolCount,
		LastError:       lastError,
	}
	if c.cmd != nil && c.cmd.Process != nil {
		status.PID = c.cmd.Process.Pid
	}
	return status
}

func (c *Client) Close() error {
	return c.close(context.Background())
}

func (c *Client) close(ctx context.Context) error {
	c.closeOnce.Do(func() {
		c.closed.Store(true)
		_ = c.stdin.Close()
		if c.cmd != nil {
			// A server that stops what it started does it on exit, which stdin EOF begins: give it
			// closeGrace to end before its group is killed, so a browser it owns is closed rather than
			// signalled.
			select {
			case <-c.done:
			case <-ctx.Done():
			case <-time.After(closeGrace):
			}
		}
		c.cancel()
		if c.process != nil {
			_ = c.process.Kill()
			<-c.processDone
		}
		c.failAllPending(ErrClosed)
	})
	return c.cleanupErr
}

// killGroup stops only this server's owned containment.
func (c *Client) killGroup() {
	if c.process != nil {
		_ = c.process.Kill()
	}
}

func (c *Client) withModernMeta(params map[string]any) map[string]any {
	return withModernMeta(params)
}

// withModernMeta adds the stateless protocol metadata the modern mode requires.
func withModernMeta(params map[string]any) map[string]any {
	out := make(map[string]any, len(params)+1)
	for key, value := range params {
		out[key] = value
	}
	out["_meta"] = map[string]any{
		"io.modelcontextprotocol/protocolVersion": ProtocolModern,
		"io.modelcontextprotocol/clientInfo": map[string]any{
			"name":    "LumenCortex",
			"version": "0.1.0",
		},
		"io.modelcontextprotocol/clientCapabilities": map[string]any{
			"roots": map[string]any{},
		},
	}
	return out
}

func (c *Client) readLoop() {
	defer c.cancel()
	defer close(c.done)
	defer c.closed.Store(true)
	// The server is gone (it exited, crashed or was killed): whatever it left in its process group is
	// not this client's to leak, so the group is killed here and not only on Close.
	defer c.killGroup()
	for {
		raw, err := readJSONLine(c.stdout, maxReplyBytes)
		if err != nil {
			if !c.closed.Load() && !errors.Is(err, io.EOF) {
				c.setLastError(err.Error())
			}
			c.failAllPending(err)
			return
		}
		if len(bytes.TrimSpace(raw)) == 0 {
			continue
		}
		var msg envelope
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}
		if !msg.withinLimit(len(raw)) {
			c.failAllPending(ErrMessageTooLarge)
			return
		}
		if msg.Method != "" {
			if len(msg.ID) > 0 && string(msg.ID) != "null" {
				c.handleServerRequest(msg)
			} else {
				c.handleServerNotification(msg)
			}
			continue
		}
		if len(msg.ID) == 0 {
			continue
		}
		id, err := parseID(msg.ID)
		if err != nil {
			continue
		}
		c.pendingMu.Lock()
		ch, ok := c.pending[id]
		if ok {
			delete(c.pending, id)
		}
		c.pendingMu.Unlock()
		if !ok {
			continue
		}
		if err := c.secrets.check(msg); err != nil {
			ch <- response{err: err, boundID: c.secrets.teardownID(c.cfg.Session, msg)}
		} else if msg.Error != nil {
			ch <- response{err: msg.Error}
		} else {
			ch <- response{result: msg.Result, extra: msg.extra}
		}
	}
}

func (c *Client) handleServerNotification(msg envelope) {
	if msg.Method != "notifications/tools/list_changed" && msg.Method != "tools/list_changed" {
		return
	}
	if c.onToolsListChanged != nil && !c.closed.Load() {
		c.onToolsListChanged()
	}
}

func (c *Client) handleServerRequest(msg envelope) {
	var id any
	if json.Unmarshal(msg.ID, &id) != nil {
		return
	}
	var result any
	var rpcErr *rpcError
	switch msg.Method {
	case "ping":
		result = map[string]any{}
	case "roots/list":
		result = map[string]any{
			"roots": []map[string]any{{
				"uri":  fileURI(c.cfg.Workspace),
				"name": filepath.Base(c.cfg.Workspace),
			}},
		}
	default:
		rpcErr = &rpcError{Code: -32601, Message: "client request not supported by LumenCortex"}
	}
	payload := map[string]any{"jsonrpc": "2.0", "id": id}
	if rpcErr != nil {
		payload["error"] = rpcErr
	} else {
		payload["result"] = result
	}
	ctx, cancel := context.WithTimeout(context.Background(), DefaultCatalogTimeout)
	defer cancel()
	_ = c.write(ctx, payload)
}

func (c *Client) write(ctx context.Context, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(raw) > MaxMessageBytes {
		return ErrMessageTooLarge
	}
	select {
	case c.writeGate <- struct{}{}:
		defer func() { <-c.writeGate }()
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		return ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.closed.Load() {
		return ErrClosed
	}
	// Interrupt only the active writer. A partially written frame makes this
	// connection unusable; a cancellation waiting for the gate does not.
	stop := context.AfterFunc(ctx, func() {
		c.cancel()
		_ = c.stdin.Close()
	})
	_, err = c.stdin.Write(append(raw, '\n'))
	if !stop() {
		c.closed.Store(true)
		return ctx.Err()
	}
	return err
}

func readJSONLine(reader *bufio.Reader, limit int) ([]byte, error) {
	var out bytes.Buffer
	for {
		part, isPrefix, err := reader.ReadLine()
		if err != nil {
			return nil, err
		}
		if out.Len()+len(part) > limit {
			return nil, ErrMessageTooLarge
		}
		_, _ = out.Write(part)
		if !isPrefix {
			return out.Bytes(), nil
		}
	}
}

func parseID(raw json.RawMessage) (int64, error) {
	var id int64
	if json.Unmarshal(raw, &id) == nil {
		return id, nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return 0, err
	}
	return strconv.ParseInt(text, 10, 64)
}

func (c *Client) removePending(id int64) bool {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	if _, ok := c.pending[id]; !ok {
		return false
	}
	delete(c.pending, id)
	return true
}

func (c *Client) failAllPending(err error) {
	c.pendingMu.Lock()
	pending := c.pending
	c.pending = make(map[int64]chan response)
	c.pendingMu.Unlock()
	for _, ch := range pending {
		select {
		case ch <- response{err: err}:
		default:
		}
	}
}

// Trusted files inherit the runtime environment and resolve references at spawn.
// Client-supplied processes get only a minimal launch environment plus their
// approved literals, not the host's provider keys or other arbitrary variables.
func resolvedEnv(cfg Config, sensitive *credentials, execution config.Execution) ([]string, error) {
	var out []string
	if cfg.clientOwned {
		out = make([]string, 0, len(cfg.Env)+8)
		for _, name := range []string{"HOME", "PATH", "USER", "LOGNAME", "SHELL", "LANG", "TERM", "TMPDIR", "SYSTEMROOT", "USERPROFILE", "TEMP", "TMP", "PATHEXT"} {
			if value, ok := os.LookupEnv(name); ok {
				out = append(out, name+"="+value)
			}
		}
	} else {
		out = os.Environ()
	}
	names := make([]string, 0, len(cfg.Env))
	for name := range cfg.Env {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		value := cfg.Env[name]
		if cfg.clientOwned {
			sensitive.addEnv(name, value)
		} else {
			var err error
			if secret, ok := config.SecretName(value); ok {
				value, err = resolveMCPSecret(secret)
				if err == nil {
					sensitive.add(value)
				}
			} else {
				value, err = expandEnvValues(value, sensitive)
			}
			if err != nil {
				return nil, err
			}
			// A trusted server can also receive a literal key, not only an
			// env reference. Do not mistake unrelated mode settings for secrets.
			if credentialName(name) {
				sensitive.addHeader(value)
			}
		}
		out = append(out, name+"="+value)
	}
	// Keep the server's own settings (including resolved credentials) more
	// specific than global defaults. Sanitize its final PATH as well.
	if len(cfg.Env) > 0 && len(execution.Env) > 0 {
		execution.Env = serverDefaults(execution.Env, cfg.Env, runtime.GOOS == "windows")
	}
	return execution.ChildEnv(out), nil
}

// Use the same key identity as Execution.ChildEnv without modifying the
// shared defaults or duplicating resolved credentials in the override map.
func serverDefaults(defaults, server map[string]string, fold bool) map[string]string {
	out := maps.Clone(defaults)
	for name := range server {
		if !fold {
			delete(out, name)
			continue
		}
		for key := range out {
			if strings.EqualFold(key, name) {
				delete(out, key)
			}
		}
	}
	return out
}

func (c *Client) setLastError(value string) {
	c.statusMu.Lock()
	c.lastError = value
	c.statusMu.Unlock()
}

func fileURI(path string) string {
	abs, _ := filepath.Abs(path)
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}).String()
}

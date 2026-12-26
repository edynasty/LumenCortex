package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// HTTPClient speaks Streamable HTTP (reply on the POST) or legacy SSE
// (replies on a persistent GET). A stateful server's Mcp-Session-Id is echoed
// on later requests.
//
// The client never retries a request on its own: a tool call has a caller-supplied deadline, and a
// silent retry could run a side-effecting tool twice.
type HTTPClient struct {
	cfg      Config
	endpoint *url.URL
	socket   string
	client   *http.Client

	sessionMu sync.Mutex
	sessionID string

	statusMu        sync.RWMutex
	lastError       string
	protocolVersion string

	nextID atomic.Int64

	toolsMu sync.RWMutex
	tools   []Tool

	onToolsListChanged func()

	// The connection outlives the start context. Close interrupts both the
	// reader and every admitted POST before joining their owners.
	lifetime  context.Context
	stop      context.CancelCauseFunc
	closeOnce sync.Once
	requests  sync.RWMutex
	stream    *sseStream

	secretsMu sync.RWMutex
	secrets   credentials
}

// startHTTPClient connects to a Streamable HTTP endpoint and performs the MCP handshake. ctx bounds
// the handshake only; later requests carry their own deadline.
func startHTTPClient(ctx context.Context, cfg Config) (*HTTPClient, error) {
	return startHTTPClientWithOptions(ctx, cfg, clientOptions{})
}

func startHTTPClientWithOptions(ctx context.Context, cfg Config, opts clientOptions) (*HTTPClient, error) {
	if cfg.transport() != TransportHTTP && cfg.transport() != TransportSSE {
		return nil, fmt.Errorf("mcp server %q: the http client cannot start the %s transport", cfg.ID, cfg.transport())
	}
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	if cfg.ProtocolMode == "" {
		cfg.ProtocolMode = ModeLegacy
	}
	secrets := credentials{http: true}
	rawURL, err := expandEnvValues(cfg.URL, &secrets)
	if err != nil {
		return nil, fmt.Errorf("mcp server %q: %w", cfg.ID, err)
	}
	endpoint, socket, err := parseEndpoint(rawURL)
	if err == nil && (endpoint.User != nil || endpoint.Hostname() == "" || (socket != "" && cfg.transport() == TransportSSE)) {
		err = errors.New("invalid expanded endpoint")
	}
	if err != nil {
		if cfg.clientOwned {
			return nil, errors.New("mcp client server has an invalid endpoint")
		}
		if rawURL != cfg.URL {
			// The parser quotes the URL and the part it rejects (a userinfo, a port), which here carry an
			// expanded {env:NAME} value: the error names the configured URL and withholds the reason.
			return nil, fmt.Errorf("mcp server %q: url %q is not a valid endpoint once its {env:} references are expanded", cfg.ID, displayEndpoint(cfg))
		}
		return nil, fmt.Errorf("mcp server %q: invalid endpoint", cfg.ID)
	}
	if cfg.clientOwned {
		secrets.add(cfg.URL)
	}
	if err := secrets.addEndpointQuery(endpoint); err != nil {
		return nil, err
	}
	client := &HTTPClient{cfg: cfg, endpoint: endpoint, socket: socket, onToolsListChanged: opts.onToolsListChanged}
	client.lifetime, client.stop = context.WithCancelCause(context.Background())
	client.secrets = secrets
	client.client = &http.Client{
		Transport: client.transport(),
		// The request context is the only deadline; a global client timeout would cut a long tool call
		// that its own configuration allows.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	if cfg.transport() == TransportSSE {
		if err := client.openStream(ctx); err != nil {
			_ = client.Close()
			return nil, err
		}
	}
	if err := client.negotiate(ctx); err != nil {
		_ = client.Close()
		return nil, err
	}
	tools, err := client.ListTools(ctx)
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	client.toolsMu.Lock()
	client.tools = tools
	client.toolsMu.Unlock()
	return client, nil
}

// parseEndpoint turns a configured URL into the HTTP endpoint and, for unix://, the socket path. A
// Unix socket endpoint is served at path /mcp with Host localhost, the form CodeBridge's local daemon
// accepts.
func parseEndpoint(raw string) (*url.URL, string, error) {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "unix://") {
		path := strings.TrimPrefix(raw, "unix://")
		if path == "" || !strings.HasPrefix(path, "/") {
			return nil, "", errors.New("a unix url must be unix:///absolute/path")
		}
		return &url.URL{Scheme: "http", Host: "localhost", Path: "/mcp"}, path, nil
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return nil, "", err
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, "", errors.New("url must be http, https or unix")
	}
	if parsed.Host == "" {
		return nil, "", errors.New("url must name a host")
	}
	return parsed, "", nil
}

func (c *HTTPClient) transport() http.RoundTripper {
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.MaxIdleConnsPerHost = 2
	base.IdleConnTimeout = 90 * time.Second
	if c.socket != "" {
		socket := c.socket
		base.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, "unix", socket)
		}
	}
	return base
}

func (c *HTTPClient) negotiate(ctx context.Context) error {
	if c.cfg.ProtocolMode == ModeModern {
		var discover map[string]any
		if err := c.Request(ctx, "server/discover", map[string]any{}, &discover); err != nil {
			return fmt.Errorf("mcp modern discover: %w", err)
		}
		c.setProtocolVersion(ProtocolModern)
		return nil
	}
	var result struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	headers, err := c.post(ctx, map[string]any{
		"jsonrpc": "2.0",
		"id":      c.nextID.Add(1),
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": ProtocolLegacy,
			"capabilities": map[string]any{
				"roots": map[string]any{"listChanged": false},
			},
			"clientInfo": map[string]any{"name": "LumenCortex", "version": "0.1.0"},
		},
	}, &result)
	if err != nil {
		return fmt.Errorf("mcp initialize: %w", err)
	}
	if id := headers.Get("Mcp-Session-Id"); id != "" {
		c.sessionMu.Lock()
		c.sessionID = id
		c.sessionMu.Unlock()
	}
	if result.ProtocolVersion == "" {
		result.ProtocolVersion = ProtocolLegacy
	}
	c.setProtocolVersion(result.ProtocolVersion)
	return c.notify(ctx, "notifications/initialized", map[string]any{})
}

func (c *HTTPClient) setProtocolVersion(version string) {
	c.statusMu.Lock()
	c.protocolVersion = version
	c.statusMu.Unlock()
}

func (c *HTTPClient) Request(ctx context.Context, method string, params map[string]any, result any) error {
	params = c.requestParams(params)
	_, err := c.post(ctx, map[string]any{
		"jsonrpc": "2.0",
		"id":      c.nextID.Add(1),
		"method":  method,
		"params":  params,
	}, result)
	return err
}

func (c *HTTPClient) Notify(method string, params map[string]any) error {
	return c.notify(context.Background(), method, params)
}

func (c *HTTPClient) notify(ctx context.Context, method string, params map[string]any) error {
	// A notification has no response to wait for. It is sent under a short bound so a server that
	// never answers cannot hold a run.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, err := c.post(ctx, map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  c.requestParams(params),
	}, nil)
	return err
}

func (c *HTTPClient) requestParams(params map[string]any) map[string]any {
	if c.cfg.ProtocolMode == ModeModern {
		return withModernMeta(params)
	}
	if params == nil {
		return map[string]any{}
	}
	return params
}

// post sends one JSON-RPC message and decodes the response into result when result is not nil. A
// notification gets a body of no interest: the call returns as soon as the server answered.
func (c *HTTPClient) post(ctx context.Context, payload map[string]any, result any) (headers http.Header, err error) {
	c.requests.RLock()
	defer c.requests.RUnlock()
	if cause := context.Cause(c.lifetime); cause != nil {
		return nil, cause
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	requestCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(c.lifetime, cancel)
	defer func() {
		stop()
		cancel()
		if ctx.Err() != nil {
			err = ctx.Err()
		} else if err != nil {
			if cause := context.Cause(c.lifetime); cause != nil {
				err = cause
			}
			c.setLastError(err.Error())
		}
	}()
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxMessageBytes {
		return nil, ErrMessageTooLarge
	}
	id, expectsReply := payload["id"].(int64)
	var pending <-chan envelope
	if c.stream != nil && expectsReply {
		// The GET may receive the answer before the POST receives its 202.
		pending, err = c.stream.register(id)
		if err != nil {
			return nil, err
		}
	}
	resp, err := c.send(requestCtx, http.MethodPost, bytes.NewReader(raw))
	if err != nil {
		if pending != nil {
			c.stream.take(id)
		}
		return nil, err
	}
	if !expectsReply {
		resp.Body.Close()
		return resp.Header, nil
	}
	// The transport session is opaque connection state, not tool data. Guard
	// even the initialize reply before decoding its protocol version or error.
	if payload["method"] == "initialize" {
		if session := resp.Header.Get("Mcp-Session-Id"); session != "" {
			c.secretsMu.Lock()
			c.secrets.add(session)
			c.secretsMu.Unlock()
		}
	}
	var reply envelope
	if pending != nil {
		resp.Body.Close()
		select {
		case reply = <-pending:
		case <-requestCtx.Done():
			// Only the owner that beats the GET reader to the pending entry
			// can cancel. The accepted POST no longer carries caller cancellation.
			if c.stream.take(id) != nil && ctx.Err() != nil && c.lifetime.Err() == nil && payload["method"] != "initialize" {
				_ = c.sendStreamControl(map[string]any{
					"jsonrpc": "2.0", "method": "notifications/cancelled",
					"params": c.requestParams(map[string]any{"requestId": id, "reason": ctx.Err().Error()}),
				})
			}
			return nil, requestCtx.Err()
		}
	} else {
		defer resp.Body.Close()
		reply, err = c.readHTTPMessage(resp, id)
		if err != nil {
			return nil, err
		}
	}
	c.secretsMu.RLock()
	err = c.secrets.check(reply)
	if dst, ok := result.(*CallToolResult); ok && err != nil {
		dst.boundID = c.secrets.teardownID(c.cfg.Session, reply)
	}
	c.secretsMu.RUnlock()
	if err != nil {
		return nil, err
	}
	if reply.Error != nil {
		return nil, reply.Error
	}
	return resp.Header, c.cfg.decodeResult(reply.Result, reply.extra, result)
}

func (c *HTTPClient) send(ctx context.Context, method string, body io.Reader) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, method, c.endpoint.String(), body)
	if err != nil {
		return nil, errors.New("invalid mcp http endpoint")
	}
	if method == http.MethodGet {
		request.Header.Set("Accept", "text/event-stream")
	} else {
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Accept", "application/json, text/event-stream")
	}
	c.sessionMu.Lock()
	if c.sessionID != "" {
		request.Header.Set("Mcp-Session-Id", c.sessionID)
	}
	c.sessionMu.Unlock()
	c.statusMu.RLock()
	if c.protocolVersion != "" {
		request.Header.Set("MCP-Protocol-Version", c.protocolVersion)
	}
	c.statusMu.RUnlock()
	if err := c.applyHeaders(request); err != nil {
		return nil, err
	}
	resp, err := c.client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// net/http errors can contain an expanded URL, a server-supplied
		// endpoint or arbitrary remote header text. Keep only the safe
		// configured endpoint and the lifecycle-relevant error class.
		failure := errors.New("request failed")
		if isTransportFailure(err) {
			failure = ErrClosed
		}
		return nil, fmt.Errorf("mcp http %s %s: %w", c.cfg.ID, displayEndpoint(c.cfg), failure)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		resp.Body.Close()
		return nil, fmt.Errorf("mcp http %s: %d", c.cfg.ID, resp.StatusCode)
	}
	return resp, nil
}

// Query parameter names are provider-defined. Keep both forms: a server may
// echo the wire value or the value after form decoding. This runs before the
// first POST, also for the endpoint supplied by a legacy SSE server.
func (values *credentials) addEndpointQuery(endpoint *url.URL) error {
	if endpoint.RawQuery == "" {
		return nil
	}
	// An untrusted endpoint event must not make each reply scan an
	// unbounded number of distinct credentials.
	if strings.Count(endpoint.RawQuery, "&") >= 128 {
		return errors.New("too many mcp endpoint query parameters")
	}
	for pair := range strings.SplitSeq(endpoint.RawQuery, "&") {
		key, raw, ok := strings.Cut(pair, "=")
		if !ok {
			raw = pair
		}
		name, _ := url.QueryUnescape(key)
		values.addEnv(name, raw)
		if decoded, err := url.QueryUnescape(raw); err == nil && decoded != raw {
			values.addEnv(name, decoded)
		}
	}
	return nil
}

// Preserve diagnosable references, never literal credentials. Work on the
// template, not a parsed URL: even an invalid expanded port needs a safe error.
func displayEndpoint(cfg Config) string {
	if cfg.clientOwned {
		return ""
	}
	raw, _, _ := strings.Cut(cfg.URL, "#")
	base, query, _ := strings.Cut(raw, "?")
	if _, rest, ok := strings.Cut(base, "://"); ok {
		authority, _, _ := strings.Cut(rest, "/")
		if i := strings.LastIndexByte(authority, '@'); i >= 0 {
			_, password, _ := strings.Cut(authority[:i], ":")
			if password == "" || envReference.FindString(password) != password {
				return ""
			}
		}
	}
	if query != "" {
		for pair := range strings.SplitSeq(query, "&") {
			_, value, _ := strings.Cut(pair, "=")
			if value == "" || envReference.FindString(value) != value {
				return base
			}
		}
	}
	return raw
}

func (c *HTTPClient) applyHeaders(request *http.Request) error {
	if len(c.cfg.Headers) == 0 {
		return nil
	}
	// Resolve per request. Retain the previous tokens for this connection:
	// an SSE peer can reflect a GET credential after the POST token rotates.
	c.secretsMu.Lock()
	defer c.secretsMu.Unlock()
	for name, value := range c.cfg.Headers {
		resolved, err := resolveHeaderValues(value, &c.secrets)
		if err != nil {
			return err
		}
		c.secrets.addHeader(resolved)
		request.Header.Set(name, resolved)
	}
	return nil
}

func (c *HTTPClient) handleServerNotification(msg envelope) {
	if msg.Method != "notifications/tools/list_changed" && msg.Method != "tools/list_changed" {
		return
	}
	if c.onToolsListChanged != nil && c.lifetime.Err() == nil {
		c.onToolsListChanged()
	}
}

func (c *HTTPClient) readHTTPMessage(resp *http.Response, expected int64) (envelope, error) {
	if isEventStream(resp) {
		reader := newEventReader(resp.Body)
		for {
			id, reply, err := c.nextReply(reader)
			if err != nil || id == expected {
				return reply, err
			}
		}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxReplyBytes+1))
	if err != nil {
		return envelope{}, fmt.Errorf("mcp http response interrupted: %w", ErrClosed)
	}
	if len(raw) > maxReplyBytes {
		return envelope{}, ErrMessageTooLarge
	}
	var reply envelope
	if json.Unmarshal(raw, &reply) != nil || reply.Method != "" || (reply.Result == nil && reply.Error == nil) {
		return envelope{}, errors.New("invalid mcp http response")
	}
	if !reply.withinLimit(len(raw)) {
		return envelope{}, ErrMessageTooLarge
	}
	if id, err := parseID(reply.ID); err != nil || id != expected {
		return envelope{}, errors.New("mcp http response id mismatch")
	}
	return reply, nil
}

func (c *HTTPClient) ListTools(ctx context.Context) ([]Tool, error) {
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

func (c *HTTPClient) CallTool(ctx context.Context, name string, arguments map[string]any) (CallToolResult, error) {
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

func (c *HTTPClient) Tools() []Tool {
	c.toolsMu.RLock()
	defer c.toolsMu.RUnlock()
	out := make([]Tool, len(c.tools))
	copy(out, c.tools)
	return out
}

func (c *HTTPClient) RefreshTools(ctx context.Context) ([]Tool, error) {
	tools, err := c.ListTools(ctx)
	if err != nil {
		return nil, err
	}
	c.toolsMu.Lock()
	c.tools = tools
	c.toolsMu.Unlock()
	return tools, nil
}

func (c *HTTPClient) Status() Status {
	c.toolsMu.RLock()
	toolCount := len(c.tools)
	c.toolsMu.RUnlock()
	c.statusMu.RLock()
	lastError := c.lastError
	version := c.protocolVersion
	c.statusMu.RUnlock()
	return Status{
		ID:              c.cfg.ID,
		Name:            c.cfg.Name,
		URL:             displayEndpoint(c.cfg),
		Transport:       c.cfg.transport(),
		Workspace:       c.cfg.Workspace,
		ProtocolMode:    c.cfg.ProtocolMode,
		ProtocolVersion: version,
		Running:         c.lifetime.Err() == nil,
		PendingRequests: c.stream.pendingCount(),
		Tools:           toolCount,
		LastError:       lastError,
	}
}

func (c *HTTPClient) Close() error {
	c.closeOnce.Do(func() {
		c.stop(ErrClosed)
		if c.stream != nil {
			<-c.stream.done
		}
		c.requests.Lock()
		c.client.CloseIdleConnections()
		c.requests.Unlock()
	})
	return nil
}

func (c *HTTPClient) setLastError(value string) {
	c.statusMu.Lock()
	c.lastError = value
	c.statusMu.Unlock()
}

// clearLastError records that a call succeeded, so a server that recovered stops reporting its old
// failure.
func (c *HTTPClient) clearLastError() {
	c.statusMu.Lock()
	c.lastError = ""
	c.statusMu.Unlock()
}

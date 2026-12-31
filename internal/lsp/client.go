package lsp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/edynasty/LumenCortex/internal/resource"
)

var (
	ErrClosed           = errors.New("lsp client is closed")
	ErrTooManyPending   = errors.New("lsp pending request limit exceeded")
	ErrMessageTooLarge  = errors.New("lsp message exceeds runtime limit")
	ErrDocumentTooLarge = errors.New("lsp document exceeds runtime limit")
)

const (
	// maxPublicationURIs bounds distinct document URIs with retained publications per client.
	maxPublicationURIs = 256
	// maxPublicationBytes bounds the instance-wide retained publication evidence: encoded item
	// content approximated by message/source/code bytes plus per-entry and per-URI overhead.
	maxPublicationBytes = 16 << 20
)

// publicationCost approximates the retained bytes of one publication for budget accounting.
func publicationCost(uri string, p Publication) int {
	n := len(uri) + 64
	for _, d := range p.Items {
		n += len(d.Message) + len(d.Source) + len(d.Code) + 96
	}
	return n
}

type Client struct {
	cfg     Config
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	stdout  *bufio.Reader
	cancel  context.CancelFunc
	untrack func()

	writeGate chan struct{}
	pendingMu sync.Mutex
	pending   map[int64]chan response
	nextID    atomic.Int64

	diagMu      sync.RWMutex
	diagnostics map[string][]Diagnostic
	// diagUpdates is closed and replaced whenever a diagnostics notification arrives, so a waiting
	// Diagnostics call wakes on the update instead of polling.
	diagUpdates chan struct{}

	docGate   chan struct{}
	documents map[string]documentState

	pubMu        sync.Mutex
	publications map[string][]Publication
	pubSeq       uint64

	statusMu  sync.RWMutex
	lastError string
	closed    atomic.Bool
	closing   atomic.Bool
	closeOnce sync.Once
	closeErr  error
	done      chan struct{}
}

// startupCleanupError distinguishes failure to reap an owned client from an
// ordinary initialize error (which by itself says nothing about cleanup).
type startupCleanupError struct{ error }

func Start(ctx context.Context, cfg Config) (*Client, error) {
	if strings.TrimSpace(cfg.Command) == "" {
		return nil, errors.New("lsp command is required")
	}
	if strings.TrimSpace(cfg.Workspace) == "" {
		return nil, errors.New("lsp workspace is required")
	}
	workspace, err := filepath.Abs(cfg.Workspace)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(workspace); err != nil {
		return nil, err
	}
	cfg.Workspace = workspace
	path, err := cfg.Execution.LookPath(cfg.Command)
	if err != nil {
		return nil, err
	}

	procCtx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(procCtx, path, cfg.Args...)
	cmd.Dir = workspace
	cmd.Env = cfg.Execution.ChildEnv(cmd.Environ())
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stderr := &stderrSignal{}
	cmd.Stderr = stderr
	// A server that leaves a grandchild holding its pipes must not make Close wait forever.
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}

	c := &Client{
		cfg:          cfg,
		cmd:          cmd,
		untrack:      resource.TrackChild(cmd),
		stdin:        stdin,
		stdout:       bufio.NewReaderSize(stdoutPipe, 64<<10),
		cancel:       cancel,
		writeGate:    make(chan struct{}, 1),
		docGate:      make(chan struct{}, 1),
		pending:      make(map[int64]chan response),
		diagnostics:  make(map[string][]Diagnostic),
		diagUpdates:  make(chan struct{}),
		documents:    make(map[string]documentState),
		publications: make(map[string][]Publication),
		done:         make(chan struct{}),
	}
	go c.readLoop(stderr)

	initTimeout := cfg.StartTimeout
	if initTimeout <= 0 {
		initTimeout = DefaultStartTimeout
	}
	initCtx, initCancel := context.WithTimeout(ctx, initTimeout)
	defer initCancel()
	// A blocked initialize/initialized write must not keep Manager.Close
	// waiting for a start whose timeout has already elapsed.
	stop := context.AfterFunc(initCtx, func() { _ = c.stdin.Close() })
	defer stop()
	var initializeResult json.RawMessage
	if err := c.Request(initCtx, "initialize", c.initializeParams(), &initializeResult); err != nil {
		if cleanupErr := c.Close(); cleanupErr != nil {
			err = errors.Join(err, &startupCleanupError{cleanupErr})
		}
		return nil, fmt.Errorf("lsp initialize: %w", err)
	}
	if err := c.notify(initCtx, "initialized", map[string]any{}, false); err != nil {
		if cleanupErr := c.Close(); cleanupErr != nil {
			err = errors.Join(err, &startupCleanupError{cleanupErr})
		}
		return nil, err
	}
	return c, nil
}

func (c *Client) initializeParams() map[string]any {
	rootURI := fileURI(c.cfg.Workspace)
	return map[string]any{
		"processId":        os.Getpid(),
		"rootUri":          rootURI,
		"workspaceFolders": []map[string]any{{"uri": rootURI, "name": filepath.Base(c.cfg.Workspace)}},
		"capabilities": map[string]any{
			"textDocument": map[string]any{
				"hover":              map[string]any{},
				"definition":         map[string]any{},
				"references":         map[string]any{},
				"documentSymbol":     map[string]any{},
				"rename":             map[string]any{},
				"publishDiagnostics": map[string]any{},
				"synchronization":    map[string]any{"didSave": true},
			},
			"workspace": map[string]any{
				"symbol":           map[string]any{},
				"workspaceFolders": true,
			},
		},
	}
}

func (c *Client) Request(ctx context.Context, method string, params any, result any) error {
	return c.request(ctx, method, params, result, false)
}

func (c *Client) request(ctx context.Context, method string, params any, result any, allowClosing bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.closed.Load() || (c.closing.Load() && !allowClosing) {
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

	if err := c.writeMessage(ctx, map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	}, allowClosing); err != nil {
		c.removePending(id)
		return err
	}

	select {
	case res := <-ch:
		if res.err != nil {
			return res.err
		}
		if result != nil && len(res.result) > 0 && string(res.result) != "null" {
			if err := json.Unmarshal(res.result, result); err != nil {
				return err
			}
		}
		return nil
	case <-ctx.Done():
		if c.removePending(id) {
			control, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_ = c.notify(control, "$/cancelRequest", map[string]any{"id": id}, false)
		}
		return ctx.Err()
	case <-c.done:
		c.removePending(id)
		return ErrClosed
	}
}

func (c *Client) Notify(method string, params any) error {
	ctx, cancel := context.WithTimeout(context.Background(), DefaultRequestTimeout)
	defer cancel()
	return c.notify(ctx, method, params, false)
}

func (c *Client) notify(ctx context.Context, method string, params any, allowClosing bool) error {
	if c.closed.Load() || (c.closing.Load() && !allowClosing) {
		return ErrClosed
	}
	return c.writeMessage(ctx, map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
	}, allowClosing)
}

func (c *Client) writeMessage(ctx context.Context, value any, allowClosing bool) error {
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
	if c.closed.Load() || (c.closing.Load() && !allowClosing) {
		return ErrClosed
	}
	// Never append another request after an interrupted Content-Length frame.
	// A caller still queued above must not interrupt another caller's frame.
	stop := context.AfterFunc(ctx, func() {
		c.cancel()
		_ = c.stdin.Close()
	})
	if _, err = fmt.Fprintf(c.stdin, "Content-Length: %d\r\n\r\n", len(raw)); err == nil {
		_, err = c.stdin.Write(raw)
	}
	if !stop() {
		c.closed.Store(true)
		return ctx.Err()
	}
	return err
}

func (c *Client) readLoop(stderr *stderrSignal) {
	var endErr error
	for {
		raw, err := readFrame(c.stdout)
		if err != nil {
			if !c.closed.Load() && !errors.Is(err, io.EOF) {
				c.setLastError(err.Error())
			}
			endErr = err
			break
		}
		var msg envelope
		if err := json.Unmarshal(raw, &msg); err != nil {
			c.setLastError(err.Error())
			continue
		}
		if msg.Method != "" {
			if len(msg.ID) > 0 && string(msg.ID) != "null" {
				c.handleServerRequest(msg)
			} else {
				c.handleNotification(msg)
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
		if msg.Error != nil {
			ch <- response{err: msg.Error}
		} else {
			ch <- response{result: msg.Result}
		}
	}
	if stderr.hasOutput() && c.LastError() == "" {
		c.setLastError("language server exited with stderr output (contents withheld)")
	}
	// Done closes before the pending requests fail, so a caller that sees a request fail with the
	// end of the output can already tell the server is gone (Manager.call maps that to ErrUnavailable).
	close(c.done)
	c.failAllPending(endErr)
}

func (c *Client) handleNotification(msg envelope) {
	switch msg.Method {
	case "textDocument/publishDiagnostics":
		var params PublishDiagnosticsParams
		if err := json.Unmarshal(msg.Params, &params); err != nil || params.Diagnostics == nil || params.URI == "" {
			return
		}
		preTruncationCount := len(params.Diagnostics)
		if len(params.Diagnostics) > MaxDiagnostics {
			params.Diagnostics = params.Diagnostics[:MaxDiagnostics]
		}
		c.diagMu.Lock()
		c.diagnostics[params.URI] = append([]Diagnostic(nil), params.Diagnostics...)
		close(c.diagUpdates)
		c.diagUpdates = make(chan struct{})
		c.diagMu.Unlock()
		pub := Publication{Items: append([]Diagnostic(nil), params.Diagnostics...), At: time.Now(), TotalCount: preTruncationCount}
		if params.Version != nil {
			pub.Version = *params.Version
			pub.HasVersion = true
		}
		c.pubMu.Lock()
		c.pubSeq++
		pub.Sequence = c.pubSeq
		log := append(c.publications[params.URI], pub)
		if len(log) > maxPublicationLog {
			log = log[len(log)-maxPublicationLog:]
		}
		c.publications[params.URI] = log
		c.evictPublicationsLocked()
		c.pubMu.Unlock()
	case "window/logMessage", "window/showMessage":
		var payload struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(msg.Params, &payload) == nil && strings.TrimSpace(payload.Message) != "" {
			c.setLastError("")
		}
	}
}

func (c *Client) handleServerRequest(msg envelope) {
	var id any
	if err := json.Unmarshal(msg.ID, &id); err != nil {
		return
	}
	var result any
	var rpcErr *RPCError
	switch msg.Method {
	case "client/registerCapability", "client/unregisterCapability", "window/workDoneProgress/create":
		result = nil
	case "workspace/configuration":
		var params struct {
			Items []json.RawMessage `json:"items"`
		}
		_ = json.Unmarshal(msg.Params, &params)
		result = make([]any, len(params.Items))
	case "workspace/workspaceFolders":
		uri := fileURI(c.cfg.Workspace)
		result = []map[string]any{{"uri": uri, "name": filepath.Base(c.cfg.Workspace)}}
	default:
		rpcErr = &RPCError{Code: -32601, Message: "method not supported by LumenCortex client"}
	}
	payload := map[string]any{"jsonrpc": "2.0", "id": id}
	if rpcErr != nil {
		payload["error"] = rpcErr
	} else {
		payload["result"] = result
	}
	ctx, cancel := context.WithTimeout(context.Background(), DefaultRequestTimeout)
	defer cancel()
	_ = c.writeMessage(ctx, payload, true)
}

func (c *Client) Status() Status {
	c.pendingMu.Lock()
	pending := len(c.pending)
	c.pendingMu.Unlock()
	c.diagMu.RLock()
	diagnostics := 0
	for _, items := range c.diagnostics {
		diagnostics += len(items)
	}
	c.diagMu.RUnlock()
	c.statusMu.RLock()
	lastError := c.lastError
	c.statusMu.RUnlock()

	status := Status{
		Running:         !c.closed.Load(),
		Name:            c.cfg.Name,
		Command:         c.cfg.Command,
		PendingRequests: pending,
		Diagnostics:     diagnostics,
		LastError:       lastError,
	}
	if c.cmd != nil && c.cmd.Process != nil {
		status.PID = c.cmd.Process.Pid
	}
	return status
}

func (c *Client) Diagnostics(ctx context.Context, path string) ([]Diagnostic, error) {
	doc, err := c.syncDocument(ctx, path)
	if err != nil {
		return nil, err
	}
	// The server pushes diagnostics as it computes them; this waits for the push, bounded by a short
	// timer so a server that publishes none does not hold the call.
	deadline := time.NewTimer(350 * time.Millisecond)
	defer deadline.Stop()
	for {
		c.diagMu.RLock()
		items, ok := c.diagnostics[doc.uri]
		out := append([]Diagnostic(nil), items...)
		updates := c.diagUpdates
		c.diagMu.RUnlock()
		if ok {
			return out, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-c.done:
			return nil, ErrClosed
		case <-deadline.C:
			return []Diagnostic{}, nil
		case <-updates:
		}
	}
}

// Done is closed when the server's output ends: the server exited or the client was closed. A
// Manager watches it to notice a crash.
func (c *Client) Done() <-chan struct{} { return c.done }

func (c *Client) Close() error {
	return c.close(context.Background())
}

func (c *Client) close(ctx context.Context) error {
	c.closeOnce.Do(func() {
		if !c.closed.Load() {
			c.closing.Store(true)
			grace, cancel := context.WithTimeout(ctx, time.Second)
			// Shutdown and exit write to stdin. Close the pipe at the deadline to
			// unblock any write if the server stopped reading.
			stop := context.AfterFunc(grace, func() {
				_ = c.stdin.Close()
				c.cancel()
			})
			var ignored json.RawMessage
			_ = c.request(grace, "shutdown", nil, &ignored, true)
			_ = c.notify(grace, "exit", nil, true)
			stop()
			cancel()
			c.closed.Store(true)
		}
		_ = c.stdin.Close()
		// The process is killed through the command context; a server that already exited on the
		// exit notification reports its own exit status, which is not an error here.
		c.cancel()
		if c.cmd != nil {
			// Wait reports the process's own exit status, and the kill this call just caused as the
			// command context's error: neither is a failure of the close.
			c.closeErr = c.cmd.Wait()
			if c.untrack != nil {
				c.untrack()
			}
			var exit *exec.ExitError
			if errors.As(c.closeErr, &exit) || errors.Is(c.closeErr, context.Canceled) {
				c.closeErr = nil
			}
		}
		c.failAllPending(ErrClosed)
	})
	return c.closeErr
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

func (c *Client) setLastError(value string) {
	c.statusMu.Lock()
	c.lastError = value
	c.statusMu.Unlock()
}

func (c *Client) LastError() string {
	c.statusMu.RLock()
	defer c.statusMu.RUnlock()
	return c.lastError
}

func parseID(raw json.RawMessage) (int64, error) {
	var id int64
	if err := json.Unmarshal(raw, &id); err == nil {
		return id, nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return 0, err
	}
	return strconv.ParseInt(text, 10, 64)
}

func readFrame(reader *bufio.Reader) ([]byte, error) {
	contentLength := -1
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(key), "Content-Length") {
			n, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil {
				return nil, errors.New("lsp frame has invalid Content-Length")
			}
			contentLength = n
		}
	}
	if contentLength < 0 {
		return nil, errors.New("lsp frame missing Content-Length")
	}
	if contentLength > MaxMessageBytes {
		return nil, ErrMessageTooLarge
	}
	raw := make([]byte, contentLength)
	_, err := io.ReadFull(reader, raw)
	return raw, err
}

func fileURI(path string) string {
	abs, _ := filepath.Abs(path)
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}).String()
}

// A crash is reported through status, runtime events and retry errors. Drain
// stderr without retaining arbitrary environment values or source fragments.
type stderrSignal struct {
	mu   sync.Mutex
	seen bool
}

func (b *stderrSignal) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seen = b.seen || len(bytes.TrimSpace(p)) != 0
	return len(p), nil
}

func (b *stderrSignal) hasOutput() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.seen
}

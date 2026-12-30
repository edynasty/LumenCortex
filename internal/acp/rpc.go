// Package acp serves Agent Client Protocol v1 over newline-delimited JSON-RPC.
package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"sync"
	"time"

	lcx "github.com/edynasty/LumenCortex/runtime"
)

// Four 10 MiB images need up to 54 MiB after base64, plus text and framing.
const maxFrameBytes = 64 << 20

type frame struct {
	Version    string          `json:"jsonrpc"`
	ID         json.RawMessage `json:"id"`
	Method     string          `json:"method"`
	Params     json.RawMessage `json:"params"`
	Result     json.RawMessage `json:"result"`
	Error      json.RawMessage `json:"error"`
	parseError bool
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func invalid(message string) *rpcError { return &rpcError{-32602, message} }
func failed(message string) *rpcError  { return &rpcError{-32603, message} }

// Only the dispatcher owns sessions and workspaces. All producers hand frames
// to one encoder. No Engine cleanup depends on a client draining its pipe.
type connection struct {
	out       chan map[string]any
	closed    <-chan struct{}
	pendingMu sync.Mutex
	nextID    uint64
	pending   map[string]chan json.RawMessage
}

func (c *connection) send(msg map[string]any) {
	c.sendContext(context.Background(), msg)
}

func (c *connection) sendContext(ctx context.Context, msg map[string]any) {
	if ctx.Err() != nil {
		return
	}
	msg["jsonrpc"] = "2.0"
	select {
	case c.out <- msg:
	case <-c.closed:
	case <-ctx.Done():
	}
}

// An inherited stdout pipe need not support deadlines. Give a connected client
// time to consume the cancellation response, but let the process exit even if
// the sole writer is stuck in a blocking system call. Never queue unbounded data.
func (c *connection) write(out io.Writer) error {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	for msg := range c.out {
		if err := enc.Encode(msg); err != nil {
			return err
		}
	}
	return nil
}

func (c *connection) reply(id json.RawMessage, result any, problem *rpcError) {
	if problem != nil {
		c.send(map[string]any{"id": id, "error": problem})
	} else {
		c.send(map[string]any{"id": id, "result": result})
	}
}

func (c *connection) update(id string, update map[string]any) {
	c.updateContext(context.Background(), id, update)
}

func (c *connection) updateContext(ctx context.Context, id string, update map[string]any) {
	c.sendContext(ctx, map[string]any{"method": "session/update", "params": map[string]any{"sessionId": id, "update": update}})
}

func (c *connection) request(ctx context.Context, method string, params map[string]any) json.RawMessage {
	c.pendingMu.Lock()
	c.nextID++
	id := "lcx-" + strconv.FormatUint(c.nextID, 10)
	reply := make(chan json.RawMessage, 1)
	c.pending[id] = reply
	c.pendingMu.Unlock()
	defer func() { c.pendingMu.Lock(); delete(c.pending, id); c.pendingMu.Unlock() }()
	c.sendContext(ctx, map[string]any{"method": method, "id": id, "params": params})
	select {
	case <-ctx.Done():
		return nil
	case result := <-reply:
		return result
	}
}

func (c *connection) receive(f frame) {
	var id string
	if json.Unmarshal(f.ID, &id) != nil {
		return
	}
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	if reply := c.pending[id]; reply != nil {
		delete(c.pending, id)
		if f.Error != nil {
			f.Result = nil
		}
		reply <- f.Result
	}
}

// Serve owns the input stream. A blocked stdin read must not delay SIGTERM,
// and an EOF must cancel runs even when the dispatcher is waiting on storage.
func Serve(parent context.Context, in io.ReadCloser, out, diagnostics io.Writer, factory lcx.ProviderFactory) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	defer in.Close()
	writing, stopWriting := context.WithCancel(context.Background())
	defer stopWriting()
	stopGrace := context.AfterFunc(ctx, func() { time.AfterFunc(500*time.Millisecond, stopWriting) })
	defer stopGrace()
	c := &connection{out: make(chan map[string]any), closed: writing.Done(), pending: make(map[string]chan json.RawMessage)}
	written := make(chan error, 1)
	go func() {
		written <- c.write(out)
		stopWriting()
		cancel()
	}()
	s := server{connection: c, factory: factory, diagnostics: &diagnosticWriter{out: diagnostics},
		sessions: make(map[string]*binding), workspaces: make(map[string]*workspace), catalogReady: make(chan catalogRefresh)}
	frames := make(chan frame)
	readErr := make(chan error, 1)
	go func() {
		scanner := bufio.NewScanner(in)
		scanner.Buffer(make([]byte, 64<<10), maxFrameBytes)
		for scanner.Scan() {
			var f frame
			if err := json.Unmarshal(scanner.Bytes(), &f); err != nil {
				var syntax *json.SyntaxError
				f = frame{parseError: errors.As(err, &syntax)}
			}
			select {
			case frames <- f:
			case <-ctx.Done():
				return
			}
		}
		readErr <- scanner.Err()
		cancel()
	}()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case f := <-frames:
			s.handle(ctx, f)
		case batch := <-s.catalogReady:
			s.catalogChanged(ctx, batch)
		}
	}
	closeErr := s.close()
	close(c.out)
	<-c.closed
	select {
	case err := <-readErr:
		closeErr = errors.Join(closeErr, err)
	default:
	}
	select {
	case err := <-written:
		return errors.Join(err, closeErr)
	default:
		return closeErr
	}
}

func (s *server) handle(ctx context.Context, f frame) {
	if f.parseError {
		s.reply(nil, nil, &rpcError{-32700, "Parse error"})
		return
	}
	if f.Version == "2.0" && f.Method == "" && (f.Result != nil || f.Error != nil) {
		s.receive(f)
		return
	}
	if f.Version != "2.0" || f.Method == "" || f.Result != nil || f.Error != nil || !validID(f.ID) {
		s.reply(nil, nil, &rpcError{-32600, "Invalid Request"})
		return
	}
	if f.ID == nil && f.Method != "session/cancel" {
		return
	}
	if problem := s.dispatch(ctx, f); problem != nil && f.ID != nil {
		s.reply(f.ID, nil, problem)
	}
}

// The decoder has already validated the JSON token. Echo numbers verbatim,
// including IDs larger than IEEE-754's exact integer range.
func validID(id json.RawMessage) bool {
	return len(id) == 0 || id[0] == '"' || id[0] == '-' || id[0] >= '0' && id[0] <= '9'
}

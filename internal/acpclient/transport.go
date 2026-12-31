package acpclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/resource"
	"github.com/edynasty/LumenCortex/internal/shell"
)

const (
	maxFrame   = 64 << 20
	stopGrace  = 250 * time.Millisecond
	termGrace  = 1500 * time.Millisecond
	drainLimit = 4 * time.Second
	// Negative phases never allow a reverse permission request. Setters may
	// still notify us of changes to other controls, especially the mode.
	phaseSetup  = -1
	phaseConfig = -2
	phasePrompt = 1
)

type frame struct {
	JSONRPC string
	ID      json.RawMessage
	Method  string
	Params  json.RawMessage
	Result  json.RawMessage
	Error   json.RawMessage
}

type writeRequest struct {
	data    []byte
	done    chan error
	active  int64
	ctx     context.Context
	effect  string
	observe *DispatchObserver
}

type transport struct {
	process    *shell.ManagedProcess
	exited     chan struct{}
	waitErr    error
	exit       shell.ProcessExit
	forced     bool
	frames     chan frame
	writes     chan writeRequest
	stopWriter chan struct{}
	writerDone chan struct{}
	readerDone chan struct{}
	peer       context.Context
	disconnect context.CancelFunc
	// Positive while prompting, negative during setup, zero while idle. The
	// reader ends each exchange at the response, before delivering it.
	active atomic.Int64
	// Non-prompt pushes have no guaranteed caller (the session may be
	// parked). Only the serial owner applies them or invokes callbacks.
	stateMu        sync.Mutex
	states         []statePush
	stateBytes     int
	setterBoundary int // number of queued pushes preceding the setter response
	stateSessionID string
	readingIdle    bool
}

func start(ctx context.Context, launch Launch) (*transport, error) {
	if !filepath.IsAbs(launch.Path) {
		return nil, ErrMissing
	}
	// On Linux the admission gate, not the target executable, may be the
	// process actually started by exec. Diagnose a missing target up front.
	if _, err := exec.LookPath(launch.Path); err != nil {
		return nil, ErrMissing
	}
	if Nested() || NativeExecutable(launch.Path) || !filepath.IsAbs(launch.Dir) {
		return nil, ErrSetup
	}
	// The owner sends session/cancel before forced teardown. CommandContext
	// must not independently kill the peer as soon as the caller cancels.
	cmd := exec.CommandContext(context.WithoutCancel(ctx), launch.Path, launch.Args...)
	cmd.Dir, cmd.Env, cmd.WaitDelay = launch.Dir, launch.Env, stopGrace
	// Direct transports (including sandbox wrappers) do not necessarily pass
	// through Resolve. Override any inherited sentinel, never inherit os.Environ.
	if len(cmd.Env) == 0 || cmd.Env[len(cmd.Env)-1] != depthKey+"=1" {
		cmd.Env = append(cmd.Env[:len(cmd.Env):len(cmd.Env)], depthKey+"=1")
	}
	// Own both pipes independently of Wait. It can reap the process group
	// immediately, even when a descendant holds stdout or a write is blocked.
	in, stdin, err := os.Pipe()
	if err != nil {
		return nil, ErrProtocol
	}
	defer in.Close()
	stdout, out, err := os.Pipe()
	if err != nil {
		stdin.Close()
		return nil, ErrProtocol
	}
	defer out.Close()
	cmd.Stdin, cmd.Stdout = in, out // nil stderr goes to the null device
	process, err := shell.StartManaged(cmd)
	if err != nil {
		stdin.Close()
		stdout.Close()
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
			return nil, ErrMissing
		}
		return nil, ErrProtocol
	}
	peer, disconnect := context.WithCancel(ctx)
	t := &transport{
		process: process, exited: make(chan struct{}), peer: peer, disconnect: disconnect,
		frames: make(chan frame), writes: make(chan writeRequest),
		stopWriter: make(chan struct{}), writerDone: make(chan struct{}), readerDone: make(chan struct{}),
	}
	output := &peerOutput{pipe: stdout}
	go t.read(output)
	go t.write(stdin)
	untrack := resource.TrackChild(cmd)
	go func() {
		t.exit, t.waitErr = process.WaitOutcome()
		untrack()
		stdin.Close()               // interrupt a write even if a detached reader kept its end
		output.drain(t.peer.Done()) // reader EOF or explicit owner cancellation
		close(t.exited)
	}()
	return t, nil
}

func (t *transport) close() error {
	return t.closeWithin(stopGrace)
}

func (t *transport) closeWithin(grace time.Duration) error {
	t.disconnect()
	close(t.stopWriter) // close stdin first; a blocked write cannot delay escalation
	select {
	case <-t.exited:
	case <-time.After(grace):
		t.forced = true
		_ = t.process.Terminate()
		select {
		case <-t.exited:
		case <-time.After(termGrace):
			_ = t.process.Kill()
			<-t.exited
		}
	}
	<-t.readerDone
	<-t.writerDone
	if errors.Is(t.waitErr, shell.ErrCleanup) {
		return ErrProtocol
	}
	return nil
}

// A peer can exit while a large tool update is still being decoded. Its
// end_turn may still be in the kernel pipe. Give queued frames time to drain,
// but bound even a detached writer trickling bytes without a newline.
type peerOutput struct {
	pipe     *os.File
	sequence atomic.Uint64 // odd during Read; each physical read has a distinct value
}

func (o *peerOutput) Read(dst []byte) (int, error) {
	o.sequence.Add(1)
	n, err := o.pipe.Read(dst)
	o.sequence.Add(1)
	return n, err
}

func (o *peerOutput) drain(done <-chan struct{}) {
	defer o.pipe.Close()
	before := o.sequence.Load()
	ticker := time.NewTicker(stopGrace)
	defer ticker.Stop()
	deadline := time.NewTimer(drainLimit)
	defer deadline.Stop()
	for {
		select {
		case <-done:
			return
		case <-deadline.C:
			return
		case <-ticker.C:
			after := o.sequence.Load()
			if after == before && after&1 != 0 {
				return
			}
			before = after
		}
	}
}

func (t *transport) read(stdout *peerOutput) {
	defer close(t.readerDone)
	defer t.disconnect() // interrupt an approval on peer EOF
	defer close(t.frames)
	r := bufio.NewReaderSize(stdout, 32<<10)
	var reply frame
	var promptReply bool
	// A failure in buffered idle traffic retires the peer, not the answer
	// already received. Setup and setter replies must still fail closed.
	defer func() {
		if promptReply {
			select {
			case t.frames <- reply:
			case <-t.peer.Done():
			}
		}
	}()
	idleBytes := 0
	for t.peer.Err() == nil {
		if reply.Result != nil || reply.Error != nil {
			// Process complete notifications already buffered behind a response
			// before the owner verifies settings or begins another exchange.
			buffered, _ := r.Peek(idleBytes)
			if bytes.IndexByte(buffered, '\n') < 0 {
				if idleBytes != 0 {
					t.stateMu.Lock()
					t.readingIdle = true // a partial frame cannot be classified yet
					t.stateMu.Unlock()
				}
				select {
				case t.frames <- reply:
				case <-t.peer.Done():
					return
				}
				reply, promptReply = frame{}, false
			}
		}
		if _, err := r.Peek(1); err != nil {
			return
		}
		active := t.active.Load()
		if active == 0 || idleBytes > 0 {
			t.stateMu.Lock()
			active = t.active.Load()
			if idleBytes > 0 {
				active = 0 // already buffered behind the preceding response
			}
			t.readingIdle = active == 0
			t.stateMu.Unlock()
		}
		line, size, err := readFrame(r, active == phasePrompt)
		if err != nil {
			return
		}
		idleBytes = max(0, idleBytes-size)
		var f frame
		if !utf8.Valid(line) || json.Unmarshal(line, &f) != nil || f.JSONRPC != "2.0" {
			return
		}
		if bytes.Equal(f.ID, []byte("null")) {
			f.ID = nil
		}
		if f.Method != "" {
			if f.Result != nil || f.Error != nil {
				return
			}
			if f.ID == nil && f.Method == "session/update" && active != phasePrompt && !t.queueState(f.Params) {
				return
			}
			if active == 0 {
				t.stateMu.Lock()
				t.readingIdle = idleBytes != 0
				t.stateMu.Unlock()
			}
			if f.ID == nil {
				if active != phasePrompt || f.Method != "session/update" {
					continue
				}
			} else {
				if f.ID[0] != '"' && f.ID[0] != '-' && (f.ID[0] < '0' || f.ID[0] > '9') {
					return
				}
				if active <= 0 || f.Method != "session/request_permission" {
					// Idle peers have no caller to drain reverse requests. Never
					// carry an old permission across the next prompt boundary.
					if t.decline(f) != nil {
						return
					}
					continue
				}
			}
		} else {
			if active == 0 || f.Params != nil || (f.Error != nil) == (f.Result != nil) {
				return
			}
			if active == phaseConfig {
				t.stateMu.Lock()
				t.setterBoundary = len(t.states)
				t.stateMu.Unlock()
			}
			t.active.Store(0)
			idleBytes = r.Buffered()
			if idleBytes != 0 {
				reply, promptReply = f, active == phasePrompt
				continue
			}
		}
		select {
		case t.frames <- f:
		case <-t.peer.Done():
			return
		}
	}
}

// Keep the common case in the reader's buffer. For fragmented non-prompt
// frames, project the envelope and state fields while validating skipped
// history in place. Neither method nor sessionUpdate has to come first.
func readFrame(r *bufio.Reader, prompting bool) ([]byte, int, error) {
	p := frameReader{r: r}
	if !p.readChunk() {
		return nil, p.size, ErrProtocol
	}
	if !p.more {
		return p.chunk, p.size, nil
	}
	var line []byte
	if !prompting {
		p.space()
		line, ok := p.project(nil, 0)
		p.space()
		if !ok || !p.take('\n') {
			return nil, p.size, ErrProtocol
		}
		return append(line, '\n'), p.size, nil
	}
	for {
		line = append(line, p.chunk...)
		if !p.more {
			return line, p.size, nil
		}
		if !p.readChunk() {
			return nil, p.size, ErrProtocol
		}
	}
}

// json.Decoder.Token buffers a whole string, which can itself be many MiB.
// Validate discarded values directly in the reader's fragments instead.
type frameReader struct {
	r     *bufio.Reader
	chunk []byte
	size  int
	more  bool
	// While copying a selected value, keep its current fragment until the
	// next ReadSlice invalidates the buffer. Skipped values need no copy.
	fragment, captured []byte
	limit              int
}

func (p *frameReader) readChunk() bool {
	if p.fragment != nil {
		if len(p.captured)+len(p.fragment) > p.limit {
			p.more = false
			return false
		}
		p.captured = append(p.captured, p.fragment...)
	}
	chunk, err := p.r.ReadSlice('\n')
	p.size += len(chunk)
	p.more = err == bufio.ErrBufferFull
	if p.size > maxFrame || err != nil && !p.more {
		p.more = false
		return false
	}
	p.chunk = chunk
	if p.fragment != nil {
		p.fragment = chunk
	}
	return true
}

func (p *frameReader) peek() byte {
	if len(p.chunk) == 0 && (!p.more || !p.readChunk()) {
		return 0 // neither NUL nor a line break is legal inside a replay value
	}
	return p.chunk[0]
}

func (p *frameReader) take(b byte) bool {
	if p.peek() != b {
		return false
	}
	p.chunk = p.chunk[1:]
	return true
}

func (p *frameReader) space() {
	for p.take(' ') || p.take('\t') || p.take('\r') {
	}
}

func (p *frameReader) skipValue(depth int) bool {
	switch b := p.peek(); b {
	case '{', '[':
		if depth >= 10000 { // encoding/json nesting limit, including the envelope
			return false
		}
		end := byte(']')
		if b == '{' {
			end = '}'
		}
		p.chunk = p.chunk[1:]
		p.space()
		if p.take(end) {
			return true
		}
		for {
			if b == '{' {
				if !p.skipString() {
					return false
				}
				p.space()
				if !p.take(':') {
					return false
				}
				p.space()
			}
			if !p.skipValue(depth + 1) {
				return false
			}
			p.space()
			if !p.take(',') {
				return p.take(end)
			}
			p.space()
		}
	case '"':
		return p.skipString()
	case 't':
		return p.literal("true")
	case 'f':
		return p.literal("false")
	case 'n':
		return p.literal("null")
	default:
		p.take('-')
		if !p.take('0') && !p.digits() {
			return false
		}
		if p.take('.') && !p.digits() {
			return false
		}
		if p.take('e') || p.take('E') {
			if !p.take('+') {
				p.take('-')
			}
			return p.digits()
		}
		return true
	}
}

func (p *frameReader) literal(s string) bool {
	for i := range s {
		if !p.take(s[i]) {
			return false
		}
	}
	return true
}

func (p *frameReader) digits() bool {
	anyDigit := false
	for b := p.peek(); b >= '0' && b <= '9'; b = p.peek() {
		anyDigit = true
		p.chunk = p.chunk[1:]
	}
	return anyDigit
}

func (p *frameReader) skipString() bool {
	if !p.take('"') {
		return false
	}
	for {
		b := p.peek()
		if b < ' ' {
			return false
		}
		p.chunk = p.chunk[1:]
		switch {
		case b == '"':
			return true
		case b == '\\':
			if p.take('u') {
				for range 4 {
					if strings.IndexByte("0123456789abcdefABCDEF", p.peek()) < 0 {
						return false
					}
					p.chunk = p.chunk[1:]
				}
			} else {
				if strings.IndexByte(`"\/bfnrt`, p.peek()) < 0 {
					return false
				}
				p.chunk = p.chunk[1:]
			}
		case b >= utf8.RuneSelf:
			// A rune can straddle two fragments. Reject invalid encodings,
			// but accept the actual UTF-8 encoding of the replacement rune.
			buf := [utf8.UTFMax]byte{b}
			n := 1
			for !utf8.FullRune(buf[:n]) {
				if p.peek() < utf8.RuneSelf {
					return false
				}
				buf[n] = p.chunk[0]
				n++
				p.chunk = p.chunk[1:]
			}
			if !utf8.Valid(buf[:n]) {
				return false
			}
		}
	}
}

func (p *frameReader) copyValue(dst []byte, depth, limit int) ([]byte, bool) {
	p.captured, p.fragment, p.limit = dst, p.chunk, len(dst)+limit
	if !p.skipValue(depth) {
		return nil, false
	}
	tail := p.fragment[:len(p.fragment)-len(p.chunk)]
	if len(p.captured)+len(tail) > p.limit {
		return nil, false
	}
	dst = append(p.captured, tail...)
	p.captured, p.fragment = nil, nil
	return dst, true
}

// Only descend into envelope.params.update. A nested tool or history payload
// cannot masquerade as a configuration change by using the same field names.
func (p *frameReader) project(dst []byte, depth int) ([]byte, bool) {
	if !p.take('{') {
		return append(dst, '{', '}'), depth != 0 && p.skipValue(depth)
	}
	dst = append(dst, '{')
	p.space()
	if p.take('}') {
		return append(dst, '}'), true
	}
	for {
		if p.peek() != '"' {
			return nil, false
		}
		start := len(dst)
		if dst[start-1] != '{' {
			dst = append(dst, ',')
		}
		keyStart := len(dst)
		var ok bool
		dst, ok = p.copyValue(dst, depth+1, maxFrame)
		var key string
		if !ok || json.Unmarshal(dst[keyStart:], &key) != nil {
			return nil, false
		}
		p.space()
		if !p.take(':') {
			return nil, false
		}
		p.space()
		dst = append(dst, ':')
		switch {
		case depth == 0 && key == "params", depth == 1 && key == "update":
			dst, ok = p.project(dst, depth+1)
		case depth == 0, depth == 1 && key == "sessionId", depth == 2 && (key == "sessionUpdate" || key == "currentModeId" || key == "currentModelId"):
			dst, ok = p.copyValue(dst, depth+1, maxFrame)
		case depth == 2 && key == "configOptions":
			dst, ok = p.copyValue(dst, depth+1, maxCatalogBytes)
		default:
			dst, ok = dst[:start], p.skipValue(depth+1)
		}
		if !ok {
			return nil, false
		}
		p.space()
		if !p.take(',') {
			return append(dst, '}'), p.take('}')
		}
		p.space()
	}
}

func (t *transport) decline(f frame) error {
	ctx, cancel := context.WithTimeout(t.peer, stopGrace)
	defer cancel()
	if f.Method == "session/request_permission" {
		return t.answer(ctx, f.ID, "")
	}
	// Includes every fs/* and terminal/* callback. No local side effects.
	return t.send(ctx, map[string]any{"id": f.ID, "error": map[string]any{"code": -32601, "message": "Method not found"}})
}

func (t *transport) write(stdin *os.File) {
	defer close(t.writerDone)
	defer stdin.Close()
	for {
		select {
		case <-t.stopWriter:
			return
		case req := <-t.writes:
			if req.observe != nil {
				// This is the sole writer. Persist outside stateMu; a delayed
				// callback must not suppress a revocation or a catalog push.
				req.done <- req.observe.Issue(req.ctx, req.effect, func() error {
					return t.writeFrame(stdin, req)
				})
			} else {
				req.done <- t.writeFrame(stdin, req)
			}
		}
	}
}

func (t *transport) writeFrame(stdin *os.File, req writeRequest) error {
	if err := req.ctx.Err(); err != nil {
		return err
	}
	if req.observe != nil && (t.peer.Err() != nil || req.effect == EffectPermission && t.active.Load() != phasePrompt) {
		return ErrProtocol
	}
	if req.active == phasePrompt {
		// Recheck AFTER issuing was recorded. Pending state invalidates both
		// interactive Ready and the final dispatch authorization snapshot.
		t.stateMu.Lock()
		pending := t.readingIdle || len(t.states) != 0
		if !pending {
			t.active.Store(phasePrompt)
		}
		t.stateMu.Unlock()
		if pending {
			return ErrSetup
		}
	} else if req.active != 0 {
		t.active.Store(req.active)
	}
	if n, err := stdin.Write(req.data); err != nil || n != len(req.data) {
		return ErrProtocol // possibly partial: never retry
	}
	return nil
}

// A pipe write may not support deadlines. A single writer prevents a cancel
// from splitting an in-flight frame. Both enqueue and acknowledgement are bounded.
func (t *transport) send(ctx context.Context, msg map[string]any) error {
	return t.sendObserved(ctx, msg, nil, "")
}

func (t *transport) sendObserved(ctx context.Context, msg map[string]any, observe *DispatchObserver, effect string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	msg["jsonrpc"] = "2.0"
	data, err := json.Marshal(msg)
	if err != nil || len(data) >= maxFrame {
		return ErrProtocol
	}
	req := writeRequest{data: append(data, '\n'), done: make(chan error, 1), ctx: ctx, observe: observe, effect: effect}
	// Activate only at write time: a delayed notification during prompt
	// encoding still belongs to the preceding idle period. Callback IDs are
	// raw JSON, not the local integer request namespace.
	if _, ok := msg["id"].(int); ok {
		switch msg["method"] {
		case "session/prompt":
			req.active = phasePrompt
		case "session/set_model", "session/set_mode", "session/set_config_option":
			req.active = phaseConfig
		default:
			req.active = phaseSetup
		}
	}
	peerGone := t.peer.Done()
	if msg["method"] == "session/cancel" {
		peerGone = nil // use the independent control deadline after cancellation
	}
	select {
	case t.writes <- req:
	case <-peerGone:
		return ErrProtocol
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-peerGone:
		return ErrProtocol
	case err := <-req.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Only one client request is outstanding. Interleaved server requests have
// their own ID namespace; preserve their literal ID, including large numbers.
func (c *client) call(ctx context.Context, method string, params, dst any) error {
	c.nextID++
	var observe *DispatchObserver
	var effect string
	switch method {
	case "session/new":
		observe, effect = c.dispatch, EffectSession
	case "session/prompt":
		observe, effect = c.dispatch, EffectPrompt
	}
	if err := c.sendObserved(ctx, map[string]any{"id": c.nextID, "method": method, "params": params}, observe, effect); err != nil {
		return err
	}
	id := strconv.Itoa(c.nextID)
	var pending []frame
	for {
		var f frame
		if len(pending) > 0 {
			f, pending = pending[0], pending[1:]
		} else {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case next, ok := <-c.frames:
				if !ok {
					return ErrProtocol
				}
				f = next
			}
		}
		if f.Method != "" {
			if err := c.receive(ctx, f, &pending); err != nil {
				return err
			}
			continue
		}
		if string(f.ID) != id {
			return ErrProtocol
		}
		if f.Error != nil {
			return rpcFailure(method, f.Error)
		}
		if bytes.Equal(f.Result, []byte("null")) {
			switch method {
			case "session/set_mode", "session/set_model", "authenticate":
				return ctx.Err()
			}
		}
		if f.Result[0] != '{' || json.Unmarshal(f.Result, dst) != nil {
			return ErrProtocol
		}
		return ctx.Err()
	}
}

// Classify locally; never propagate a peer's diagnostic text, tokens or data.
func rpcFailure(method string, raw json.RawMessage) error {
	var problem struct {
		Code    int
		Message string
	}
	if json.Unmarshal(raw, &problem) != nil || raw[0] != '{' {
		return ErrProtocol
	}
	if method == "authenticate" || problem.Code == -32000 || problem.Code == 401 || problem.Code == 403 {
		return ErrAuth
	}
	if problem.Code == -32601 && (method == "session/resume" || method == "session/load") {
		return ErrResumeUnsupported
	}
	message := strings.ReplaceAll(strings.ToLower(problem.Message), "_", " ")
	for _, marker := range []string{
		"authentication required", "authentication failed", "authentication error", "auth required",
		"unauthenticated", "unauthorized", "not authenticated", "not logged in", "not signed in",
		"login required", "login is required", "please login", "please log in", "please sign in",
		"invalid api key", "missing api key", "invalid token", "expired token", "token expired",
	} {
		if strings.Contains(message, marker) {
			return ErrAuth
		}
	}
	return ErrProtocol
}

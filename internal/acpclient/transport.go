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
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/shell"
)

const (
	maxFrame  = 64 << 20
	stopGrace = 250 * time.Millisecond
	termGrace = 1500 * time.Millisecond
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
	data   []byte
	done   chan error
	active int64
}

type transport struct {
	process    *shell.ManagedProcess
	exited     chan struct{}
	waitErr    error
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
	if !filepath.IsAbs(launch.Dir) {
		return nil, ErrSetup
	}
	// The owner sends session/cancel before forced teardown. CommandContext
	// must not independently kill the peer as soon as the caller cancels.
	cmd := exec.CommandContext(context.WithoutCancel(ctx), launch.Path, launch.Args...)
	cmd.Dir, cmd.Env, cmd.WaitDelay = launch.Dir, launch.Env, stopGrace
	if cmd.Env == nil {
		cmd.Env = []string{} // never inherit the daemon's environment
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
	go func() {
		t.waitErr = process.Wait()
		stdin.Close() // interrupt a write even if a detached reader kept its end
		output.drain(t.readerDone)
		close(t.exited)
	}()
	return t, nil
}

func (t *transport) close() error {
	t.disconnect()
	close(t.stopWriter) // close stdin first; a blocked write cannot delay escalation
	select {
	case <-t.exited:
	case <-time.After(stopGrace):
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
// end_turn may still be in the kernel pipe. Only interrupt a physical read
// that has remained blocked since group exit (a detached writer kept its FD),
// never put a time limit on decoding or handing frames to the turn owner.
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
	for {
		select {
		case <-done:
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
	idleBytes := 0
	for t.peer.Err() == nil {
		if _, err := r.Peek(1); err != nil {
			return
		}
		active := t.active.Load()
		if idleBytes > 0 {
			active = 0 // already buffered behind the preceding response
		}
		line, size, err := readFrame(r, active == phasePrompt || active == phaseConfig)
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
			if f.ID == nil {
				if (active != phasePrompt && active != phaseConfig) || f.Method != "session/update" {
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
			t.active.Store(0)
			idleBytes = r.Buffered()
		}
		select {
		case t.frames <- f:
		case <-t.peer.Done():
			return
		}
	}
}

// Keep the common case in the reader's buffer. During load, history can be
// many MiB per update. Skip only the top-level params value, never a suffix:
// method, id, result or error can follow the payload in any order.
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
		if start := paramsStart(p.chunk); start >= 0 {
			line = append(line, p.chunk[:start]...)
			p.chunk = p.chunk[start:]
			if !p.skipValue(1) {
				return nil, p.size, ErrProtocol
			}
			line = append(line, '{', '}')
		}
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
}

func (p *frameReader) readChunk() bool {
	chunk, err := p.r.ReadSlice('\n')
	p.size += len(chunk)
	p.more = err == bufio.ErrBufferFull
	if p.size > maxFrame || err != nil && !p.more {
		p.more = false
		return false
	}
	p.chunk = chunk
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

// Inspect the first fragment only. If the envelope is unusual or inconclusive,
// fall back to ordinary bounded decoding rather than guessing at its meaning.
func paramsStart(chunk []byte) int {
	d := json.NewDecoder(bytes.NewReader(chunk))
	if tok, _ := d.Token(); tok != json.Delim('{') {
		return -1
	}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			break
		}
		if key == "params" {
			tok, _ := d.Token()
			if tok == json.Delim('{') || tok == json.Delim('[') {
				return int(d.InputOffset()) - 1
			}
			break
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			break
		}
	}
	return -1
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
			if req.active != 0 {
				t.active.Store(req.active)
			}
			_, err := stdin.Write(req.data)
			req.done <- err
		}
	}
}

// A pipe write may not support deadlines. A single writer prevents a cancel
// from splitting an in-flight frame. Both enqueue and acknowledgement are bounded.
func (t *transport) send(ctx context.Context, msg map[string]any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	msg["jsonrpc"] = "2.0"
	data, err := json.Marshal(msg)
	if err != nil || len(data) >= maxFrame {
		return ErrProtocol
	}
	req := writeRequest{data: append(data, '\n'), done: make(chan error, 1)}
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
		if err != nil {
			return ErrProtocol
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Only one client request is outstanding. Interleaved server requests have
// their own ID namespace; preserve their literal ID, including large numbers.
func (c *client) call(ctx context.Context, method string, params, dst any) error {
	c.nextID++
	if err := c.send(ctx, map[string]any{"id": c.nextID, "method": method, "params": params}); err != nil {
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

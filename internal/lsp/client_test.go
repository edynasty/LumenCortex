package lsp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestHelperLSPServer(t *testing.T) {
	if os.Getenv("LCX_LSP_HELPER") != "1" {
		return
	}
	reader := bufio.NewReader(os.Stdin)
	writer := bufio.NewWriter(os.Stdout)
	write := func(value any) {
		raw, _ := json.Marshal(value)
		_, _ = fmt.Fprintf(writer, "Content-Length: %d\r\n\r\n", len(raw))
		_, _ = writer.Write(raw)
		_ = writer.Flush()
	}
	for {
		raw, err := readFrame(reader)
		if err != nil {
			os.Exit(0)
		}
		var msg envelope
		if json.Unmarshal(raw, &msg) != nil {
			continue
		}
		if msg.Method == "exit" {
			os.Exit(0)
		}
		if msg.Method == "textDocument/didOpen" {
			var params struct {
				TextDocument struct {
					URI string `json:"uri"`
				} `json:"textDocument"`
			}
			_ = json.Unmarshal(msg.Params, &params)
			write(map[string]any{
				"jsonrpc": "2.0",
				"method":  "textDocument/publishDiagnostics",
				"params": map[string]any{
					"uri": params.TextDocument.URI,
					"diagnostics": []map[string]any{{
						"range": map[string]any{
							"start": map[string]any{"line": 0, "character": 0},
							"end":   map[string]any{"line": 0, "character": 4},
						},
						"severity": 2,
						"source":   "helper",
						"message":  "helper diagnostic",
					}},
				},
			})
			continue
		}
		if len(msg.ID) == 0 {
			continue
		}
		var id any
		_ = json.Unmarshal(msg.ID, &id)
		var result any
		switch msg.Method {
		case "initialize":
			result = map[string]any{"capabilities": map[string]any{"hoverProvider": true}}
		case "shutdown":
			result = nil
		case "textDocument/hover":
			result = map[string]any{"contents": map[string]any{"kind": "plaintext", "value": "hover-ok"}}
		case "textDocument/definition":
			result = []any{}
		case "textDocument/references":
			result = []any{}
		case "textDocument/documentSymbol":
			result = []any{map[string]any{"name": "main", "kind": 12}}
		case "workspace/symbol":
			result = []any{map[string]any{"name": "main", "kind": 12}}
		case "textDocument/rename":
			result = map[string]any{"changes": map[string]any{}}
		case "slow":
			time.Sleep(2 * time.Second)
			result = map[string]any{"late": true}
		default:
			result = nil
		}
		write(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
}

func TestClientManagedProcessAndLanguageFeatures(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "main.go")
	if err := os.WriteFile(path, []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LCX_LSP_HELPER", "1")

	client, err := Start(context.Background(), Config{
		Name:       "helper",
		Command:    os.Args[0],
		Args:       []string{"-test.run=TestHelperLSPServer"},
		LanguageID: "go",
		Workspace:  root,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	hover, err := client.Hover(context.Background(), "main.go", 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(hover), "hover-ok") {
		t.Fatalf("hover=%s", hover)
	}

	symbols, err := client.DocumentSymbols(context.Background(), "main.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(symbols), "main") {
		t.Fatalf("symbols=%s", symbols)
	}

	rename, err := client.Rename(context.Background(), "main.go", 1, 5, "renamed")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rename), "changes") {
		t.Fatalf("rename=%s", rename)
	}

	deadline := time.Now().Add(time.Second)
	var diagnostics []Diagnostic
	for len(diagnostics) == 0 && time.Now().Before(deadline) {
		diagnostics, err = client.Diagnostics(context.Background(), "main.go")
		if err != nil {
			t.Fatal(err)
		}
		if len(diagnostics) == 0 {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if len(diagnostics) != 1 || diagnostics[0].Message != "helper diagnostic" {
		t.Fatalf("diagnostics=%#v", diagnostics)
	}

	status := client.Status()
	if !status.Running || status.PID == 0 || status.PendingRequests != 0 {
		t.Fatalf("status=%#v", status)
	}
}

func TestClientRequestCancellationRemovesPendingRequest(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LCX_LSP_HELPER", "1")
	client, err := Start(context.Background(), Config{
		Command:   os.Args[0],
		Args:      []string{"-test.run=TestHelperLSPServer"},
		Workspace: root,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	var result json.RawMessage
	err = client.Request(ctx, "slow", map[string]any{}, &result)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err=%v", err)
	}
	if got := client.Status().PendingRequests; got != 0 {
		t.Fatalf("pending=%d", got)
	}
}

type documentSink struct{ io.Writer }

func (documentSink) Close() error { return nil }

func newDocumentTestClient(root string, wire io.Writer) *Client {
	return &Client{
		cfg:       Config{Workspace: root},
		stdin:     documentSink{wire},
		writeGate: make(chan struct{}, 1),
		docGate:   make(chan struct{}, 1),
		documents: make(map[string]documentState),
	}
}

func BenchmarkSyncUnchangedDocument2MiB(b *testing.B) {
	c := newDocumentTestClient("", io.Discard)
	ctx := b.Context()
	path := filepath.Join(b.TempDir(), "main.go")
	raw := bytes.Repeat([]byte{'x'}, 2<<20)
	if _, _, err := c.syncResolvedDocument(ctx, path, raw); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(raw)))
	for b.Loop() {
		if _, version, err := c.syncResolvedDocument(ctx, path, raw); err != nil || version != 1 {
			b.Fatalf("unchanged sync: version=%d err=%v", version, err)
		}
	}
	// Inline map value only; excludes any referenced data and map overhead.
	b.ReportMetric(float64(reflect.TypeFor[documentState]().Size()), "inline-B/doc")
}

func TestToolDocumentVersionAdvancesOnlyAfterSuccessfulSync(t *testing.T) {
	root := t.TempDir()
	var wire bytes.Buffer
	c := newDocumentTestClient(root, &wire)
	// Valid-size document, too large once the control characters are JSON escaped.
	oversized := strings.Repeat("\x01", MaxMessageBytes/6+1)
	for version := 0; version <= 1; version++ {
		path := writeWorkspaceFile(t, root, "main.go", oversized)
		for range 2 {
			if _, err := c.syncDocument(t.Context(), path); !errors.Is(err, ErrMessageTooLarge) {
				t.Fatalf("unsent version %d accepted on sync: %v", version+1, err)
			}
			if got, ok := c.DocumentVersion(path); got != version || ok != (version > 0) {
				t.Fatalf("failed sync advanced version to %d (known=%v)", got, ok)
			}
		}
		content := fmt.Sprintf("package v%d\n", version+1)
		writeWorkspaceFile(t, root, "main.go", content)
		if _, err := c.syncDocument(t.Context(), path); err != nil {
			t.Fatal(err)
		}
		wire.Reset()
		if _, got, err := c.SyncDocumentBytes(path, []byte(content)); err != nil || got != version+1 {
			t.Fatalf("host sees version %d, want %d: %v", got, version+1, err)
		}
		if wire.Len() != 0 {
			t.Fatal("host re-sent identical tool document")
		}
	}
	if _, _, err := c.SyncDocumentBytes("main.go", make([]byte, MaxDocumentBytes+1)); !errors.Is(err, ErrDocumentTooLarge) {
		t.Fatalf("oversized sync: %v", err)
	}
	// The host reverts to the first content; the tool then restores the equal-length disk text.
	// Neither change may reuse a prior version and its diagnostics.
	if _, got, err := c.SyncDocumentBytes("main.go", []byte("package v1\n")); err != nil || got != 3 {
		t.Fatalf("host revert: version=%d err=%v", got, err)
	}
	if _, err := c.syncDocument(t.Context(), "main.go"); err != nil {
		t.Fatal(err)
	}
	if got, ok := c.DocumentVersion("main.go"); !ok || got != 4 {
		t.Fatalf("tool restore: version=%d known=%v", got, ok)
	}
}

func TestSyncDocumentConcurrentCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newDocumentTestClient("", io.Discard)
		// Stall didOpen while it owns docGate. A canceled waiter must not disturb
		// the write or leave a version behind for the next identical sync.
		c.writeGate <- struct{}{}
		open := func() {
			if _, v, err := c.syncResolvedDocument(t.Context(), "/main.go", []byte("a")); err != nil || v != 1 {
				t.Errorf("open: version=%d err=%v", v, err)
			}
		}
		go open()
		synctest.Wait()
		ctx, cancel := context.WithCancel(t.Context())
		returned := make(chan error, 1)
		go func() {
			_, _, err := c.syncResolvedDocument(ctx, "/main.go", []byte("b"))
			returned <- err
		}()
		go open()
		synctest.Wait()
		cancel()
		if err := <-returned; !errors.Is(err, context.Canceled) {
			t.Fatalf("queued sync: %v", err)
		}
		<-c.writeGate
		synctest.Wait()
	})
}

func TestToolDocumentCancellationInterruptsBlockedSync(t *testing.T) {
	root := t.TempDir()
	path := writeWorkspaceFile(t, root, "main.go", "package main\n")
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	life, stop := context.WithCancel(t.Context())
	defer stop()
	c := &Client{cfg: Config{Workspace: root}, stdin: writer, cancel: stop, writeGate: make(chan struct{}, 1), docGate: make(chan struct{}, 1), documents: make(map[string]documentState)}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	returned := make(chan error, 1)
	go func() { _, err := c.Hover(ctx, path, 0, 0); returned <- err }()
	if _, err := reader.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-returned:
		if !errors.Is(err, context.Canceled) || life.Err() == nil || c.Status().Running {
			t.Fatal("interrupted frame did not retire the language server")
		}
		if _, ok := c.DocumentVersion(path); ok {
			t.Fatal("interrupted didOpen established a document version")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled hover remained blocked in didOpen")
	}
}

func TestLanguageServerExitWithholdsStderrAndInvalidHeader(t *testing.T) {
	const marker = "test-private-server-output"
	for _, input := range []string{"", "Content-Length: " + marker + "\r\n\r\n"} {
		c := &Client{stdout: bufio.NewReader(strings.NewReader(input)), done: make(chan struct{})}
		stderr := &stderrSignal{}
		_, _ = io.WriteString(stderr, marker)
		c.readLoop(stderr)
		if got := c.Status().LastError; got == "" || strings.Contains(got, marker) {
			t.Fatal("server crash lost its diagnostic or disclosed raw server output")
		}
	}
}

func TestReadFrameRejectsOversizedMessage(t *testing.T) {
	reader := bufio.NewReader(strings.NewReader(fmt.Sprintf("Content-Length: %d\r\n\r\n", MaxMessageBytes+1)))
	if _, err := readFrame(reader); !errors.Is(err, ErrMessageTooLarge) {
		t.Fatalf("err=%v", err)
	}
}

// A request failed by the end of the server's output returns only after Done is closed, so a caller
// (Manager.call) that checks Done on a request error always sees the server as stopped. The test
// holds the stderr buffer's lock, which the read loop takes after the output ends: in the old order the
// pending request was failed first and returned while Done was still open.
func TestClientRequestFailedByServerExitSeesDone(t *testing.T) {
	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	stderr := &stderrSignal{}
	c := &Client{
		writeGate:   make(chan struct{}, 1),
		docGate:     make(chan struct{}, 1),
		stdin:       stdinW,
		stdout:      bufio.NewReader(stdoutR),
		cancel:      func() {},
		pending:     make(map[int64]chan response),
		diagnostics: make(map[string][]Diagnostic),
		diagUpdates: make(chan struct{}),
		documents:   make(map[string]documentState),
		done:        make(chan struct{}),
	}
	go c.readLoop(stderr)
	sent := make(chan struct{})
	go func() {
		// Read the request frame so the write completes; the server then exits without answering.
		if _, err := readFrame(bufio.NewReader(stdinR)); err == nil {
			close(sent)
		}
	}()
	returned := make(chan error, 1)
	go func() { returned <- c.Request(context.Background(), "hover", map[string]any{}, nil) }()
	select {
	case <-sent:
	case <-time.After(5 * time.Second):
		t.Fatal("request not sent")
	}
	stderr.mu.Lock()
	_ = stdoutW.Close()
	var err error
	select {
	case err = <-returned:
		stderr.mu.Unlock()
	case <-time.After(200 * time.Millisecond):
		stderr.mu.Unlock()
		err = <-returned
	}
	if err == nil {
		t.Fatal("request succeeded without a response")
	}
	select {
	case <-c.Done():
	default:
		t.Fatalf("request returned %v before Done was closed", err)
	}
}

package runtime

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// Both pipe barriers precede any reply to the consuming caller. Kill only this test's child.
const noticeFIEnv = "LCX_TEST_NOTICE_FI"

type fiReader struct {
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  *bufio.Reader
	diag bytes.Buffer
}

func fiStart(t *testing.T, workspace, parent, id, mode string) *fiReader {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNoticeProcessFaultBoundaries$")
	cmd.Env = append(os.Environ(), noticeFIEnv+"="+mode, "LCX_NOTICE_WS="+workspace, "LCX_NOTICE_PARENT="+parent, "LCX_NOTICE_ID="+id)
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	p := &fiReader{cmd: cmd, in: input, out: bufio.NewReader(out)}
	cmd.Stderr = &p.diag
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
		_ = input.Close()
	})
	return p
}
func (p *fiReader) line(t *testing.T) string {
	t.Helper()
	s, err := p.out.ReadString('\n')
	if err != nil {
		t.Fatalf("notice worker pipe: %v (%q)", err, s)
	}
	return strings.TrimSpace(s)
}
func (p *fiReader) send(t *testing.T) {
	t.Helper()
	if _, err := io.WriteString(p.in, "G"); err != nil {
		t.Fatal(err)
	}
}
func fiGate(t *testing.T) {
	t.Helper()
	var b [1]byte
	if _, err := io.ReadFull(os.Stdin, b[:]); err != nil || b[0] != 'G' {
		t.Fatalf("worker gate %q: %v", b, err)
	}
}
func noticeFIWorker(t *testing.T, mode string) {
	ctx := context.Background()
	e := openEngineAt(t, os.Getenv("LCX_NOTICE_WS"))
	parent, id := os.Getenv("LCX_NOTICE_PARENT"), os.Getenv("LCX_NOTICE_ID")
	fmt.Println("ready")
	fiGate(t)
	switch mode {
	case "delivered":
		row, _, err := e.store.BeginRun(ctx, parent, session.RunStart{RunID: "fi-before-admit"})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := e.store.AppendTaskNotices(ctx, session.RunOwner{SessionID: parent, RunID: row.CurrentRunID, Epoch: row.RunEpoch}); err != nil {
			t.Fatal(err)
		}
		fmt.Println("delivery-committed")
		fiGate(t)
		t.Fatal("request admission barrier escaped")
	case "read", "read-no-reply":
		v, err := e.InspectTaskResult(ctx, parent, id)
		if err != nil {
			t.Fatal(err)
		}
		if mode == "read-no-reply" {
			fmt.Println("disposition-committed")
			fiGate(t)
			t.Fatal("client received a reply past the crash barrier")
		}
		if err := json.NewEncoder(os.Stdout).Encode(v); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("unknown test worker mode")
	}
}
func TestNoticeProcessFaultBoundaries(t *testing.T) {
	if mode := os.Getenv(noticeFIEnv); mode != "" {
		noticeFIWorker(t, mode)
		return
	}
	for _, tc := range []struct{ name, mode, kind string }{{"V02_after_delivery_before_admission", "delivered", RelationSubagent}, {"V03_after_read_before_reply", "read-no-reply", RelationExecution}, {"V04_concurrent_consumers", "read", RelationSubagent}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			ws := t.TempDir()
			e := openEngineAt(t, ws)
			parent := newTestSession(t, e, "parent").ID
			child := newTestSession(t, e, "child").ID
			if err := e.store.AddRelation(ctx, session.Relation{ParentSessionID: parent, ChildSessionID: child, Kind: tc.kind}); err != nil {
				t.Fatal(err)
			}
			status, final := "completed", "immutable first result"
			if err := e.store.Update(ctx, child, session.Patch{Status: &status, Final: &final}); err != nil {
				t.Fatal(err)
			}
			marks, err := e.store.TaskNotifications(ctx, parent)
			if err != nil || len(marks) != 1 {
				t.Fatalf("seed marks %+v: %v", marks, err)
			}
			id := marks[0].NotificationID
			// Any redundant read write fails visibly in either process, even if it sets the same JSON.
			seedSQL(t, e, []any{`CREATE TRIGGER fi_no_repeat_disposition BEFORE UPDATE OF json ON task_state_inbox WHEN OLD.json->>'$.disposition'='read' AND NEW.json->>'$.disposition'='read' AND OLD.json=NEW.json BEGIN SELECT RAISE(ABORT,'duplicate disposition write'); END`})
			if err := e.Close(); err != nil {
				t.Fatal(err)
			}
			n := 1
			if tc.mode == "read" {
				n = 2
			}
			ps := make([]*fiReader, n)
			for i := range ps {
				ps[i] = fiStart(t, ws, parent, id, tc.mode)
				if msg := ps[i].line(t); msg != "ready" {
					t.Fatalf("worker not ready: %s", msg)
				}
			}
			for _, p := range ps {
				p.send(t)
			}
			for _, p := range ps {
				msg := p.line(t)
				if tc.mode == "read" {
					var reply struct {
						ID    string `json:"notificationId"`
						Final string `json:"final"`
					}
					if err := json.Unmarshal([]byte(msg), &reply); err != nil || reply.ID != id || reply.Final != final {
						t.Fatalf("read reply %q: %v", msg, err)
					}
					if err := p.cmd.Wait(); err != nil {
						t.Fatalf("reader %v: %s", err, p.diag.String())
					}
					continue
				}
				want := "disposition-committed"
				if tc.mode == "delivered" {
					want = "delivery-committed"
				}
				if msg != want {
					t.Fatalf("wrong fault point: %s", msg)
				}
				if err := p.cmd.Process.Kill(); err != nil {
					t.Fatal(err)
				}
				var exit *exec.ExitError
				if err := p.cmd.Wait(); !errors.As(err, &exit) {
					t.Fatalf("worker survived kill: %v", err)
				}
			}
			e = openEngineAt(t, ws)
			marks, err = e.store.TaskNotifications(ctx, parent)
			if err != nil || len(marks) != 1 || marks[0].NotificationID != id || marks[0].AckRequestID != "" {
				t.Fatalf("reopen marks %+v: %v", marks, err)
			}
			if req, err := e.store.LastMainRequest(ctx, parent); err != nil || req != nil {
				t.Fatalf("worker or reopen admitted a request: %+v %v", req, err)
			}
			if tc.mode == "delivered" {
				if marks[0].Attempts != 1 || marks[0].Disposition != "" {
					t.Fatalf("pre-admission cut %+v", marks)
				}
			} else {
				if marks[0].Disposition != "read" || marks[0].Attempts != 0 {
					t.Fatalf("lost read %+v", marks)
				}
				v, err := e.InspectTaskResult(ctx, parent, id)
				if err != nil || v["notificationId"] != id || v["final"] != final {
					t.Fatalf("idempotent pull %+v: %v", v, err)
				}
			}
			if tc.mode == "read" {
				return
			}
			provider := &recordingProvider{final: "noted"}
			if _, err := e.RunAgent(ctx, parent, AgentOptions{Interactive: true, MaxSteps: 1, ModelRef: bindRef(e, "b1", provider)}); err != nil {
				t.Fatal(err)
			}
			if len(provider.requests) != 1 {
				t.Fatalf("explicit parent turn sent %d requests", len(provider.requests))
			}
			marks, err = e.store.TaskNotifications(ctx, parent)
			if err != nil || len(marks) != 1 || marks[0].NotificationID != id {
				t.Fatalf("marks %+v: %v", marks, err)
			}
			seen := false
			for _, m := range provider.requests[0].Messages {
				if m.Origin == protocol.OriginRuntimeNotice && strings.Contains(m.Content, id) {
					seen = true
				}
			}
			if tc.mode == "delivered" {
				if !seen || marks[0].Attempts != 2 || marks[0].AckRequestID == "" || marks[0].Disposition != "" {
					t.Fatalf("redelivery %+v seen=%t", marks, seen)
				}
				env, err := e.store.Request(ctx, marks[0].AckRequestID)
				if err != nil || env.State != session.RequestAnswered {
					t.Fatalf("missing actual envelope %+v %v", env, err)
				}
			} else if seen || marks[0].Attempts != 0 || marks[0].AckRequestID != "" {
				t.Fatalf("consumed result pushed as unread on first parent turn: %+v seen=%t", marks, seen)
			}
		})
	}
}

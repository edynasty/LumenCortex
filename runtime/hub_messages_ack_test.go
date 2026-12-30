package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestWorkerSendMessageCallIdentity(t *testing.T) {
	useGlobalConfig(t, withConcurrency(8, 4))
	e := openTestEngine(t)
	root, child := workerAndRoot(t, e, &finalProvider{})
	ctx := t.Context()
	set, err := toolset.New(toolset.Options{Workspace: t.TempDir(), Policy: toolset.PolicyReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	if err := set.BindWorkerMessages(runMessenger{engine: e, life: ctx, root: root, sender: child}); err != nil {
		t.Fatal(err)
	}
	const name = "worker_send_message"
	specs := set.Specs([]string{name})
	if len(specs) != 1 || !slices.Equal(specs[0].Parameters["required"].([]string), []string{"recipient_id", "body"}) {
		t.Fatalf("unexpected message schema: %+v", specs)
	}
	type receipt struct {
		ID  string
		Seq int64
	}
	send := func(ctx context.Context, args map[string]any) receipt {
		t.Helper()
		out, err := set.Execute(ctx, name, args, nil)
		var r receipt
		if err != nil || !out.OK || json.Unmarshal([]byte(out.Content), &r) != nil || r.Seq <= 0 || strings.Contains(out.Content, "coordinate") {
			t.Fatalf("bad send receipt: %+v %v", out, err)
		}
		return r
	}
	valid := regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)
	seen := map[string]bool{}
	for _, call := range []string{"short-1", "invalid/字符 ?", strings.Repeat("z", 2048), strings.Repeat("z", 2048) + "a"} {
		callCtx := protocol.WithToolCallID(ctx, call)
		args := map[string]any{"recipient_id": root, "body": "coordinate"}
		first := send(callCtx, args)
		if again := send(callCtx, args); first != again || !valid.MatchString(first.ID) || seen[first.ID] {
			t.Fatalf("identity collision or unstable retry: %+v, %+v", first, again)
		}
		seen[first.ID] = true
		args["body"] = "different"
		if _, err := set.Execute(callCtx, name, args, nil); !errors.Is(err, session.ErrExists) {
			t.Fatalf("changed retry: %v", err)
		}
	}
	args := map[string]any{"recipient_id": root, "body": "coordinate"}
	for _, request := range []string{"request-one", "request-two"} {
		// The same provider ID becomes legal again after window eviction.
		callCtx := toolset.WithWorkerMessageRequest(protocol.WithToolCallID(ctx, "short-1"), request)
		r := send(callCtx, args)
		if seen[r.ID] || send(callCtx, args) != r {
			t.Fatal("an independent answered request collided with an earlier send")
		}
		seen[r.ID] = true
	}
	for _, missing := range []context.Context{ctx, protocol.WithToolCallID(ctx, ""), protocol.WithToolCallID(ctx, " \t")} {
		if _, err := set.Execute(missing, name, args, nil); err == nil || !strings.Contains(err.Error(), "message_id") {
			t.Fatalf("missing identity: %v", err)
		}
	}
	args["message_id"] = "explicit:1"
	first := send(ctx, args)
	other := protocol.WithToolCallID(ctx, "other")
	if first.ID != "explicit:1" || send(other, args) != first {
		t.Fatal("an explicit ID must override the tool call")
	}
	for _, invalid := range []any{"", nil, "invalid/id", strings.Repeat("x", 129)} {
		args["message_id"] = invalid
		if _, err := set.Execute(other, name, args, nil); !errors.Is(err, session.ErrInvalid) {
			t.Fatalf("invalid explicit ID replaced: %v", err)
		}
	}
	delete(args, "message_id")
	args["MESSAGE_ID"] = "explicit:1"
	if send(other, args) != first {
		t.Fatal("case-folded explicit ID was replaced")
	}
	args["MESSAGE_ID"] = nil
	if _, err := set.Execute(other, name, args, nil); !errors.Is(err, session.ErrInvalid) {
		t.Fatalf("case-folded null was treated as omission: %v", err)
	}
	delete(args, "MESSAGE_ID")
	args["recipient_id"] = newParentSession(t, e, &finalProvider{})
	if _, err := set.Execute(other, name, args, nil); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("foreign recipient: %v", err)
	}
	page, err := e.WorkerMessages(ctx, root, root, 0, 10, false)
	if err != nil || len(page.Messages) != len(seen)+1 {
		t.Fatalf("unexpected stored sends: %d (%v)", len(page.Messages), err)
	}
}

// inboxReadingProvider answers the first request with a worker_inbox call and stops on every later one.
type inboxReadingProvider struct {
	mu   sync.Mutex
	reqs [][]protocol.Message
}

func (*inboxReadingProvider) Model() string { return "inbox-reading" }

func (p *inboxReadingProvider) Complete(_ context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.mu.Lock()
	p.reqs = append(p.reqs, req.Messages)
	n := len(p.reqs)
	p.mu.Unlock()
	if n == 1 {
		return protocol.ProviderResponse{Message: protocol.Message{ToolCalls: []protocol.ToolCall{
			{ID: "inbox1", Name: "worker_inbox", Arguments: json.RawMessage(`{}`)},
		}}, FinishReason: "tool_calls"}, nil
	}
	return protocol.ProviderResponse{Message: protocol.Message{Content: "done"}, FinishReason: "stop"}, nil
}

func (p *inboxReadingProvider) requests() [][]protocol.Message {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([][]protocol.Message(nil), p.reqs...)
}

// TestPushedMessageReadWithInboxIsAckedAndNotRedelivered pins the acknowledgement of an explicit read: a
// message pushed into the request window that the recipient then reads with worker_inbox is acked, its
// read is recorded, and the next run does not write it again.
func TestPushedMessageReadWithInboxIsAckedAndNotRedelivered(t *testing.T) {
	useGlobalConfig(t, withConcurrency(8, 4))
	e := openTestEngine(t)
	sup, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	defer sup.Close()
	p := &inboxReadingProvider{}
	root, worker := workerAndRoot(t, e, p)
	ctx := context.Background()
	if _, err := e.SendWorkerMessage(ctx, root, root, worker, "m1", "PUSHED-AND-READ"); err != nil {
		t.Fatal(err)
	}
	if _, err := sup.Start(ctx, worker, AgentOptions{Policy: "read-only", Interactive: true, MaxSteps: 3}); err != nil {
		t.Fatal(err)
	}
	waitInactive(t, sup, worker)
	reqs := p.requests()
	if len(reqs) < 2 || !strings.Contains(rendered(reqs[0]), "PUSHED-AND-READ") {
		t.Fatalf("the message was not pushed into the first request (%d requests)", len(reqs))
	}
	read := false
	for _, row := range reqs[1] {
		if row.Role == "tool" && row.ToolCallID == "inbox1" && strings.Contains(row.Content, "PUSHED-AND-READ") {
			read = true
		}
	}
	if !read {
		t.Fatal("worker_inbox did not return the message")
	}
	page, err := e.store.ReadWorkerMessages(ctx, root, worker, 0, 10, false)
	if err != nil || len(page.Messages) != 1 {
		t.Fatalf("read %+v %v", page, err)
	}
	if m := page.Messages[0]; m.Delivery != session.WorkerMessageAcked || m.AckedAt == nil || m.ReceivedAt == nil {
		t.Errorf("after push and an inbox read: delivery=%s ackedAt=%v receivedAt=%v", m.Delivery, m.AckedAt, m.ReceivedAt)
	}
	if _, err := sup.Start(ctx, worker, AgentOptions{Policy: "read-only", Interactive: true, MaxSteps: 1}); err != nil {
		t.Fatal(err)
	}
	waitInactive(t, sup, worker)
	reqs = p.requests()
	if len(reqs) < 3 {
		t.Fatalf("the second run made no request (%d requests)", len(reqs))
	}
	// The second run's request carries the session's transcript, which holds the first run's aside and
	// inbox result; a redelivery would add another copy and count another attempt.
	if before, after := strings.Count(rendered(reqs[1]), "PUSHED-AND-READ"), strings.Count(rendered(reqs[2]), "PUSHED-AND-READ"); after != before {
		t.Errorf("the next run's request carries the message %d times, the transcript before it %d", after, before)
	}
	page, err = e.store.ReadWorkerMessages(ctx, root, worker, 0, 10, false)
	if err != nil || len(page.Messages) != 1 {
		t.Fatalf("read %+v %v", page, err)
	}
	if m := page.Messages[0]; m.Attempts != 1 || m.Delivery != session.WorkerMessageAcked {
		t.Errorf("a message the recipient read with worker_inbox was delivered again: attempts=%d delivery=%s", m.Attempts, m.Delivery)
	}
}

// TestPushedMessageIsNotRecordedAsRead pins the meaning of receivedAt: a push into the request window is
// a delivery, not the recipient's explicit read.
func TestPushedMessageIsNotRecordedAsRead(t *testing.T) {
	useGlobalConfig(t, withConcurrency(8, 4))
	e := openTestEngine(t)
	sup, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	defer sup.Close()
	root, worker := workerAndRoot(t, e, &finalProvider{})
	ctx := context.Background()
	if _, err := e.SendWorkerMessage(ctx, root, root, worker, "m1", "PUSHED-ONLY"); err != nil {
		t.Fatal(err)
	}
	if _, err := sup.Start(ctx, worker, AgentOptions{Policy: "read-only", Interactive: true, MaxSteps: 1}); err != nil {
		t.Fatal(err)
	}
	waitInactive(t, sup, worker)
	page, err := e.store.ReadWorkerMessages(ctx, root, worker, 0, 10, false)
	if err != nil || len(page.Messages) != 1 {
		t.Fatalf("read %+v %v", page, err)
	}
	if m := page.Messages[0]; m.Delivery != session.WorkerMessageDelivered || m.ReceivedAt != nil || m.AckedAt != nil {
		t.Errorf("after a push only: delivery=%s receivedAt=%v ackedAt=%v", m.Delivery, m.ReceivedAt, m.AckedAt)
	}
}

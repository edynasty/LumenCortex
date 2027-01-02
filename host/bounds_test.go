package host_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

// HP-G22: a message page is bounded. A row over MaxMessageContentBytes keeps only its size; a page of
// large rows ends within MaxPageBytes with HasMore; paging still visits every row exactly once.
func TestMessagePagesAreBoundedAndNeverSkipARow(t *testing.T) {
	big := strings.Repeat("b", hostapi.MaxMessageContentBytes+1024)
	large := strings.Repeat("l", 900<<10)
	p := &scripted{fn: func(_ context.Context, n int64, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		text := large
		if n == 1 {
			text = big
		}
		return protocol.ProviderResponse{Message: protocol.Message{Content: text}, FinishReason: "stop"}, nil
	}}
	h := newHarness(t, p, harnessOptions{})
	ctx := context.Background()
	s := h.session("bounds")
	for i := 0; i < 6; i++ {
		h.settle(must[hostapi.CommandReceipt](t)(h.start(s.SessionID, "cmd-b"+string(rune('0'+i)))))
	}
	core, err := h.engine.MessagePage(ctx, s.SessionID, -1, 200)
	if err != nil {
		t.Fatal(err)
	}
	if core.HasMore {
		t.Fatal("fixture: Core's transcript does not fit one Core page")
	}

	first := must[hostapi.MessagePage](t)(h.client.Messages(ctx, hostapi.MessagesRequest{Scope: h.client.Session(s.SessionID), Limit: hostapi.MaxPageItems}))
	encoded, err := json.Marshal(first.Messages)
	if err != nil {
		t.Fatal(err)
	}
	if len(encoded) > hostapi.MaxPageBytes {
		t.Fatalf("page holds %d bytes of messages, bound %d", len(encoded), hostapi.MaxPageBytes)
	}
	if !first.HasMore || first.NextBefore < 1 {
		t.Fatalf("a page cut by size does not say so: hasMore=%v nextBefore=%d", first.HasMore, first.NextBefore)
	}

	seen := map[int64]hostapi.MessageView{}
	before := int64(0)
	for pages := 0; ; pages++ {
		page := must[hostapi.MessagePage](t)(h.client.Messages(ctx, hostapi.MessagesRequest{Scope: h.client.Session(s.SessionID), Before: before, Limit: hostapi.MaxPageItems}))
		for _, m := range page.Messages {
			if _, dup := seen[m.Seq]; dup {
				t.Fatalf("row %d returned twice", m.Seq)
			}
			seen[m.Seq] = m
		}
		if !page.HasMore {
			break
		}
		if pages > 100 {
			t.Fatal("paging does not terminate")
		}
		before = page.NextBefore
	}
	if len(seen) != len(core.Messages) {
		t.Fatalf("paged %d rows, Core holds %d", len(seen), len(core.Messages))
	}
	omitted := 0
	for _, m := range core.Messages {
		v := seen[m.Seq]
		if v.ContentBytes != len(m.JSON) {
			t.Fatalf("row %d: contentBytes %d, Core %d", m.Seq, v.ContentBytes, len(m.JSON))
		}
		if len(m.JSON) > hostapi.MaxMessageContentBytes {
			omitted++
			if !v.ContentOmitted || len(v.Content) != 0 {
				t.Fatalf("row %d over the content bound was sent (%d bytes)", m.Seq, len(v.Content))
			}
		} else if v.ContentOmitted || string(v.Content) != string(m.JSON) {
			t.Fatalf("row %d within the bound differs from Core", m.Seq)
		}
	}
	if omitted != 1 {
		t.Fatalf("fixture: %d rows over the content bound, want 1", omitted)
	}
}

// HP-G07: a second Engine on the same workspace writes without this adapter's bus. The host's
// authoritative reads still converge on its durable state: the session is listed and readable, and its
// history through the host is exactly what that Engine committed.
func TestAnotherEnginesWritesConvergeThroughAuthoritativeReads(t *testing.T) {
	h := newHarness(t, answer("from b"), harnessOptions{})
	ctx := context.Background()
	b, err := runtime.Open(runtime.Options{Workspace: h.workspace, ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) { return answer("from b"), nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	sb, err := runtime.NewRunSupervisor(b)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sb.Close)
	handle, err := b.NewSession(ctx, runtime.SessionOptions{Goal: "written by b"})
	if err != nil {
		t.Fatal(err)
	}
	stopped, unsubscribe, err := b.SubscribeRuntimeEventsFiltered(ctx, handle.ID, "run.stopped", 4)
	if err != nil {
		t.Fatal(err)
	}
	defer unsubscribe()
	_, runID, err := sb.StartRun(ctx, handle.ID, runtime.AgentOptions{Policy: "read-only"})
	if err != nil {
		t.Fatal(err)
	}
	waitCtx, cancelWait := context.WithTimeout(ctx, 20*time.Second)
	defer cancelWait()
	for {
		select {
		case ev, ok := <-stopped:
			if !ok {
				t.Fatal("b's event stream closed before run.stopped")
			}
			if ev.Type == "run.stopped" && ev.RunID == runID {
				goto runStopped
			}
		case <-waitCtx.Done():
			id, _ := b.RunIdentity(ctx, handle.ID)
			t.Fatalf("b's run did not stop: %+v", id)
		}
	}
runStopped:
	if id, err := b.RunIdentity(ctx, handle.ID); err != nil || id.Status != "completed" {
		t.Fatalf("b's final identity: %+v err=%v", id, err)
	}

	v := must[hostapi.SessionView](t)(h.client.GetSession(ctx, handle.ID))
	if v.Status != hostapi.SessionCompleted || v.Goal != "written by b" {
		t.Fatalf("host view of b's session: %+v", v)
	}
	listed := false
	list := must[hostapi.SessionPage](t)(h.client.ListSessions(ctx, hostapi.ListSessionsRequest{Scope: h.client.Workspace(), Limit: hostapi.MaxPageItems}))
	for _, s := range list.Sessions {
		listed = listed || s.SessionID == handle.ID
	}
	if !listed {
		t.Fatal("b's session is not listed through the host")
	}
	committed, err := b.QueryRuntimeEvents(ctx, runtime.RuntimeEventQuery{SessionID: handle.ID, Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	page := must[hostapi.EventPage](t)(h.client.QueryEvents(ctx, hostapi.QueryEventsRequest{Scope: h.client.Session(handle.ID), Limit: hostapi.MaxPageItems}))
	if len(committed.Events) == 0 || len(page.Events) != len(committed.Events) {
		t.Fatalf("host history %d events, b committed %d", len(page.Events), len(committed.Events))
	}
	for i, ev := range committed.Events {
		if page.Events[i].ID != ev.ID {
			t.Fatalf("event %d: host %s, b %s", i, page.Events[i].ID, ev.ID)
		}
	}
}

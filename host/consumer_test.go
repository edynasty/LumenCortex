package host_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

func TestConsumerRowsStartContinueAndPatch(t *testing.T) {
	ctx := context.Background()
	p := &scripted{fn: func(_ context.Context, n int64, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		text := "first reply"
		if n == 2 {
			text = "second reply"
		}
		return protocol.ProviderResponse{Message: protocol.Message{Content: text}, FinishReason: "stop", Usage: protocol.Usage{TotalTokens: 5}}, nil
	}}
	h := newHarness(t, p, harnessOptions{})
	s := h.session("not an assistant reply")
	row, err := h.client.GetSessionRow(ctx, s.SessionID)
	if err != nil || row.Session.Status != hostapi.SessionCreated || row.Usage != nil || row.Provider != "" || row.Runtime == nil || row.Runtime.Kind != "local" {
		t.Fatalf("created session: %+v, %v", row, err)
	}
	delegation, title, pinned := "propose", "new title", true
	if _, err := h.engine.UpdateSessionUI(ctx, s.SessionID, runtime.SessionUIPatch{Delegation: &delegation}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.client.PatchPresentation(ctx, hostapi.UpdateSessionUIRequest{Scope: h.client.Session(s.SessionID), Title: &title, Pinned: &pinned}); err != nil {
		t.Fatal(err)
	}
	for i, cmd := range []string{"start", "continue"} {
		r, err := h.client.StartIntent(ctx, hostapi.StartIntentRequest{Scope: h.client.Session(s.SessionID), CommandID: cmd, Mode: hostapi.ModeInteractive, Input: "next turn", RequiredCapabilities: []string{hostapi.CapStartRefusals}})
		if err != nil {
			t.Fatal(err)
		}
		r = h.settle(r)
		if r.Outcome != hostapi.OutcomeSucceeded || r.RunID == "" || r.EffectiveIntent == nil || r.EffectiveIntent.Delegation != "none" {
			t.Fatalf("%s: %+v", cmd, r)
		}
		row, err := h.client.GetSessionRow(ctx, r.SessionID)
		wantReply := []string{"first reply", "second reply"}[i]
		if err != nil || row.Session.Status != hostapi.SessionCompleted || row.Provider != "test" || row.Model != "m0" || row.Session.Final == nil || *row.Session.Final != wantReply || row.Session.Title != title || !row.Session.Pinned || row.Delegation != "propose" || row.Usage == nil || row.Usage.Requests == nil || row.Usage.TotalTokens == nil || *row.Usage.TotalTokens <= 0 {
			t.Fatalf("%s row: %+v, %v", cmd, row, err)
		}
		page, err := h.client.ListSessionRows(ctx, hostapi.ListSessionsRequest{Scope: h.client.Workspace()})
		if err != nil || len(page.Sessions) != 1 || page.Sessions[0].Session.SessionID != r.SessionID || page.Sessions[0].Provider != row.Provider || page.Sessions[0].Session.Title != title {
			t.Fatalf("%s list: %+v, %v", cmd, page, err)
		}
	}
	if p.calls.Load() != 2 {
		t.Fatalf("provider calls=%d; expected only Start and Continue", p.calls.Load())
	}
}

func TestConsumerRepeatedStepsAreAdviceNotAnInterruption(t *testing.T) {
	p := &scripted{fn: func(_ context.Context, n int64, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 4 {
			if last := req.Messages[len(req.Messages)-1]; last.Origin != protocol.OriginRepeatedSteps || !strings.Contains(last.Content, "different approach") {
				t.Errorf("missing advice before the next request: %+v", last)
			}
			return protocol.ProviderResponse{Message: protocol.Message{Content: "inspection complete"}, FinishReason: "stop"}, nil
		}
		call := protocol.ToolCall{ID: string(rune('a' + n)), Name: "list_dir", Arguments: json.RawMessage(`{"path":"."}`)}
		return protocol.ProviderResponse{Message: protocol.Message{ToolCalls: []protocol.ToolCall{call}}, FinishReason: "tool_calls"}, nil
	}}
	h := newHarness(t, p, harnessOptions{trusted: true})
	s := h.session("inspect the directory")
	scope := h.client.Session(s.SessionID)
	r, err := h.client.StartIntent(t.Context(), hostapi.StartIntentRequest{Scope: scope, CommandID: "inspect", Mode: hostapi.ModeInteractive})
	if err != nil {
		t.Fatal(err)
	}
	h.settle(r)
	row, err := h.client.GetSessionRow(t.Context(), s.SessionID)
	if err != nil || row.Session.Status != hostapi.SessionCompleted || row.Cause != nil || row.Session.Final == nil || *row.Session.Final != "inspection complete" || p.calls.Load() != 4 {
		t.Fatalf("turn: %+v cause=%+v requests=%d err=%v", row.Session, row.Cause, p.calls.Load(), err)
	}
	page, err := h.client.MessageViews(t.Context(), hostapi.MessageViewsRequest{Scope: scope})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range page.Messages {
		if m.Origin == protocol.OriginRepeatedSteps {
			if m.Kind != hostapi.MessageKindRuntimeNotice || m.Text != "" || m.Omitted != "not_public_text" {
				t.Fatalf("advice must project as a marker, not user text: %+v", m)
			}
			return
		}
	}
	t.Fatal("missing repetition notice in the thread")
}

func TestConsumerPresentationArchiveAndGrants(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p, started, release := blocking()
	h := newHarness(t, p, harnessOptions{})
	s := h.session("active presentation")
	r, err := h.start(s.SessionID, "blocking")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	archived, title := true, "replacement"
	req := hostapi.UpdateSessionUIRequest{Scope: h.client.Session(s.SessionID), Archived: &archived, Title: &title}
	if _, err := h.client.PatchPresentation(ctx, req); codeOf(t, err) != hostapi.CodeRunHeld {
		t.Fatalf("archive during run: %v", err)
	}
	row, err := h.client.GetSessionRow(ctx, s.SessionID)
	if err != nil || row.Session.Archived || row.Session.Title != "" {
		t.Fatalf("refused patch wrote data: %+v %v", row, err)
	}
	close(release)
	h.settle(r)
	h.server.SetGrants([]string{hostapi.CapSessionsRead})
	if _, err := h.client.PatchPresentation(ctx, req); codeOf(t, err) != hostapi.CodePermissionDenied {
		t.Fatalf("revoked write: %v", err)
	}
	h.server.SetGrants([]string{hostapi.CapSessionsWrite})
	if _, err := h.client.GetSessionRow(ctx, s.SessionID); codeOf(t, err) != hostapi.CodePermissionDenied {
		t.Fatalf("revoked read: %v", err)
	}
	raw, _ := json.Marshal(map[string]any{"scope": req.Scope, "title": title, "delegation": "isolated"})
	if _, err := h.server.Call(ctx, hostapi.MethodPatchPresentation, raw); codeOf(t, err) != hostapi.CodeInvalidArgument {
		t.Fatalf("delegation field not refused: %v", err)
	}
	ack, err := h.client.PatchPresentation(ctx, req)
	if err != nil || ack.SessionID != s.SessionID {
		t.Fatalf("idle archive: %+v %v", ack, err)
	}
	h.server.SetGrants(nil)
	row, err = h.client.GetSessionRow(ctx, s.SessionID)
	if err != nil || !row.Session.Archived || row.Session.Title != title || row.Delegation != "none" {
		t.Fatalf("archive readback: %+v %v", row, err)
	}
}

func TestConsumerRowRedactsStoredDetailsAndKeepsUsageUnknown(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, nil, harnessOptions{})
	s := h.session("stored row")
	db, err := session.Open(h.engine.StateInfo().Path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cause := json.RawMessage(`{"kind":"provider:auth","at":"2026-12-02T00:00:00Z","message":"secret-marker"}`)
	usage := json.RawMessage(`{"requests":1,"promptTokens":0,"completionTokens":0,"totalTokens":0,"inputUsage":{"completeInputs":0,"completeOutputs":1},"unknown":"secret-marker"}`)
	if err := db.Update(ctx, s.SessionID, session.Patch{Error: &cause, Usage: &usage}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetCoreMetadataKey(ctx, s.SessionID, session.MetadataKeyRuntime, json.RawMessage(`{"kind":"worktree","path":"/checkout-marker/path","branch":"feature/typed","private":"secret-marker"}`)); err != nil {
		t.Fatal(err)
	}
	row, err := h.client.GetSessionRow(ctx, s.SessionID)
	if err != nil || row.Cause == nil || row.Cause.Kind != "provider:auth" || row.Cause.At == nil || row.Cause.At.Format(time.RFC3339) != "2026-12-02T00:00:00Z" || row.Runtime == nil || row.Runtime.Kind != "worktree" || row.Runtime.Branch != "feature/typed" || row.Usage == nil || row.Usage.PromptTokens != nil || row.Usage.TotalTokens != nil || row.Usage.CompletionTokens == nil || *row.Usage.CompletionTokens != 0 {
		t.Fatalf("stored row: %+v %v", row, err)
	}
	foreign := hostapi.Scope{WorkspaceID: "elsewhere", SessionID: s.SessionID}
	if _, err := h.client.ListSessionRows(ctx, hostapi.ListSessionsRequest{Scope: foreign}); codeOf(t, err) != hostapi.CodeNotFound {
		t.Fatalf("foreign list scope: %v", err)
	}
	raw, _ := json.Marshal(row)
	for _, forbidden := range []string{"checkout-marker", "secret-marker", `"metadata"`, `"message"`, `"path"`} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("projection leaked %s", forbidden)
		}
	}
	if err := db.SetCoreMetadataKey(ctx, s.SessionID, session.MetadataKeySubagent, json.RawMessage(`{"parentSessionId":"parent","mode":"execution"}`)); err != nil {
		t.Fatal(err)
	}
	if err := db.SetHostMetadataKey(ctx, s.SessionID, "ui", json.RawMessage(`{"delegation":"isolated"}`)); err != nil {
		t.Fatal(err)
	}
	row, err = h.client.GetSessionRow(ctx, s.SessionID)
	if err != nil || row.Delegation != "none" || row.ParentID != "parent" || row.ChildMode != "execution" {
		t.Fatalf("child projection: %+v %v", row, err)
	}
	// Independent input/output observations do not certify a total zero for either request.
	usage = json.RawMessage(`{"requests":2,"promptTokens":0,"completionTokens":0,"totalTokens":0,"inputUsage":{"completeInputs":1,"completeOutputs":1}}`)
	if err := db.Update(ctx, s.SessionID, session.Patch{Usage: &usage}); err != nil {
		t.Fatal(err)
	}
	row, err = h.client.GetSessionRow(ctx, s.SessionID)
	if err != nil || row.Usage == nil || row.Usage.PromptTokens == nil || row.Usage.CompletionTokens == nil || row.Usage.TotalTokens != nil {
		t.Fatalf("partial usage: %+v %v", row.Usage, err)
	}
}

func TestConsumerStartRefusalsPreserveLegacyAndExactReceipt(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, nil, harnessOptions{})
	s := h.session("refusals")
	for _, version := range []string{"1.0", "1.1"} {
		raw, _ := json.Marshal(hostapi.HandshakeRequest{HostAPI: version})
		out, err := h.newTransport(t).Call(ctx, hostapi.MethodHandshake, raw)
		var hs hostapi.HandshakeResponse
		if err != nil || json.Unmarshal(out, &hs) != nil || hs.HostAPI != "1.1" || strings.Contains(string(out), hostapi.CapStartRefusals) {
			t.Fatalf("old handshake %s: %s %v", version, out, err)
		}
	}
	for _, c := range []struct {
		id, model, agent, effort string
		reason                   hostapi.StartRefusalReason
	}{
		{id: "model", model: "test/private-marker", reason: hostapi.StartUnknownModel},
		{id: "no-tools", model: "test/no-tools", reason: hostapi.StartModelWithoutTools},
		{id: "agent", agent: "private-marker", reason: hostapi.StartUnknownAgent},
		{id: "use", agent: "explore", reason: hostapi.StartAgentIneligible},
		{id: "effort", effort: "private-marker", reason: hostapi.StartInvalidEffort},
	} {
		req := hostapi.StartIntentRequest{Scope: h.client.Session(s.SessionID), CommandID: c.id, Mode: hostapi.ModeInteractive, ModelRef: c.model, AgentID: c.agent, Effort: c.effort}
		_, err := h.client.StartIntent(ctx, req)
		legacy, ok := hostapi.AsError(err)
		if !ok || legacy.Code != hostapi.CodeInvalidArgument || len(legacy.Details) != 0 {
			t.Fatalf("legacy %s: %v", c.id, err)
		}
		req.CommandID += "-details"
		req.RequiredCapabilities = []string{hostapi.CapStartRefusals}
		_, err = h.client.StartIntent(ctx, req)
		detailed, ok := hostapi.AsError(err)
		var details hostapi.StartRefusalDetails
		if !ok || detailed.Code != legacy.Code || detailed.Message != legacy.Message || detailed.Retry != legacy.Retry || json.Unmarshal(detailed.Details, &details) != nil || details.Reason != c.reason || strings.Contains(string(detailed.Details), "private-marker") {
			t.Fatalf("detailed %s: %+v, %+v", c.id, detailed, details)
		}
		_, err = h.client.StartIntent(ctx, req)
		repeated, ok := hostapi.AsError(err)
		if !ok || repeated.Code != detailed.Code || repeated.Retry != detailed.Retry || string(repeated.Details) != string(detailed.Details) {
			t.Fatalf("same command lost original refusal: %v", err)
		}
		req.RequiredCapabilities = nil
		if _, err := h.client.StartIntent(ctx, req); codeOf(t, err) != hostapi.CodeIdempotencyConflict {
			t.Fatalf("changed command reused receipt identity: %v", err)
		}
		r, err := h.client.CommandReceipt(ctx, hostapi.ReceiptRequest{Scope: req.Scope, CommandID: req.CommandID})
		if err != nil || r.Phase != hostapi.PhaseRejected || r.RunID != "" || r.Error == nil || r.Error.Code != detailed.Code || r.Error.Retry != detailed.Retry || len(r.Error.Details) != 0 {
			t.Fatalf("receipt %s: %+v %v", c.id, r, err)
		}
	}
	h.server.SetGrants([]string{hostapi.CapExecutionIntent})
	_, err := h.client.StartIntent(ctx, hostapi.StartIntentRequest{Scope: h.client.Session(s.SessionID), CommandID: "refusal-grant-revoked", Mode: hostapi.ModeInteractive, RequiredCapabilities: []string{hostapi.CapStartRefusals}})
	if codeOf(t, err) != hostapi.CodeNotSupported {
		t.Fatalf("revoked optional capability: %v", err)
	}
	id, err := h.engine.RunIdentity(ctx, s.SessionID)
	if err != nil || id.Epoch != 0 || h.provider.calls.Load() != 0 {
		t.Fatalf("refused Start admitted: %+v %v", id, err)
	}
}

func TestConsumerRowsPageByteLimitKeepsNextRow(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, nil, harnessOptions{})
	db, err := session.Open(h.engine.StateInfo().Path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Two rows individually fit but not together after JSON escaping.
	for i, id := range []string{"old", "new"} {
		if err := db.Create(ctx, session.Session{ID: id, Status: "created", Goal: strings.Repeat("<", 400000), UpdatedAt: time.Unix(int64(i+1), 0).UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	req := hostapi.ListSessionsRequest{Scope: h.client.Workspace()}
	p, err := h.client.ListSessionRows(ctx, req)
	if err != nil || len(p.Sessions) != 1 || p.Sessions[0].Session.SessionID != "new" || p.NextPageToken == "" {
		t.Fatalf("first page rows=%d next=%q err=%v", len(p.Sessions), p.NextPageToken, err)
	}
	req.PageToken = p.NextPageToken
	p, err = h.client.ListSessionRows(ctx, req)
	if err != nil || len(p.Sessions) != 1 || p.Sessions[0].Session.SessionID != "old" || p.NextPageToken != "" {
		t.Fatalf("next page rows=%d next=%q err=%v", len(p.Sessions), p.NextPageToken, err)
	}
}

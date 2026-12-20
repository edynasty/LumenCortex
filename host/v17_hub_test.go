package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/commandeffect"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

func hubV17Session(t *testing.T, f *p4Fixture) hostapi.Scope {
	t.Helper()
	s := f.scope()
	handle, err := f.engine.NewSession(context.Background(), runtime.SessionOptions{Goal: "Hub control"})
	if err != nil {
		t.Fatal(err)
	}
	s.SessionID = handle.ID
	return s
}

func hubV17Call(t *testing.T, f *p4Fixture, id string, req hostapi.HubControlRequest) hostapi.HubCommandOutcomeView {
	t.Helper()
	raw, err := v17Call(t, f, hostapi.MethodHubControl, id, req)
	var out hostapi.HubCommandOutcomeView
	if err != nil || json.Unmarshal(raw, &out) != nil || out.CommandID != id || out.Verb != req.Verb || out.ExpectedRevision != req.ExpectedRevision {
		t.Fatalf("%s: %s %v", id, raw, err)
	}
	return out
}

func TestV17HubTaskAndWorker(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, args := range [][]string{{"init", "-q"}, {"add", "main.go"}, {"-c", "user.name=Hub Test", "-c", "user.email=hub@example.invalid", "commit", "-qm", "base"}} {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = f.ws
		if data, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git: %v %s", err, data)
		}
	}
	root := hubV17Session(t, f)
	cfg := hostapi.HubConfigureRequest{Scope: root, AttachmentID: f.attachment, Specs: []hostapi.HubTaskSpec{{ID: "first", Goal: "inspect main.go"}, {ID: "second", Goal: "verify changes", DependsOn: []string{"first"}}}}
	raw, err := v17Call(t, f, hostapi.MethodHubConfigure, "configure", cfg)
	var configured hostapi.HubConfigureView
	if err != nil || json.Unmarshal(raw, &configured) != nil || !configured.Configured {
		t.Fatalf("configure: %s %v", raw, err)
	}
	if _, err := v17Call(t, f, hostapi.MethodHubConfigure, "overwrite", cfg); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("reseed: %v", err)
	}
	graph, err := f.facade.supervisor.Hub(ctx, root.SessionID)
	if err != nil || len(graph.Tasks) != 2 || graph.Tasks[0].ID != "first" || graph.Tasks[1].State != "pending" {
		t.Fatalf("graph: %+v %v", graph.Tasks, err)
	}
	start := hostapi.TaskProposedStartRequest{Scope: root, AttachmentID: f.attachment, TaskID: graph.Tasks[1].TaskID}
	if _, err := v17Call(t, f, hostapi.MethodTaskProposedStart, "blocked", start); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("unmet dependency: %v", err)
	}
	start.TaskID = "missing"
	if _, err := v17Call(t, f, hostapi.MethodTaskProposedStart, "unknown", start); hostapi.CodeOf(err) != hostapi.CodeNotFound {
		t.Fatalf("unknown proposal: %v", err)
	}
	start.TaskID = graph.Tasks[0].TaskID
	raw, err = v17Call(t, f, hostapi.MethodTaskProposedStart, "launch", start)
	var child hostapi.ExecutionTaskView
	if err != nil || json.Unmarshal(raw, &child) != nil || child.SessionID == "" || child.ParentSessionID != root.SessionID || child.TaskID != start.TaskID || child.Base == "" || child.Runtime.Kind != runtime.RuntimeWorktree || bytes.Contains(raw, []byte(f.ws)) {
		t.Fatalf("launch: %s %v", raw, err)
	}
	if _, err := v17Call(t, f, hostapi.MethodTaskProposedStart, "already-started", start); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("started twice: %v", err)
	}
	childScope := root
	childScope.SessionID = child.SessionID
	before, err := f.engine.RunIdentity(ctx, child.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"start", "retry"} {
		out := hubV17Call(t, f, "child-"+verb, hostapi.HubControlRequest{Scope: childScope, AttachmentID: f.attachment, Verb: verb})
		if out.Status != runtime.HubRejected || out.Code != "child_requires_parent" {
			t.Fatalf("HB-D08 before HB-D14: %+v", out)
		}
	}
	after, err := f.engine.RunIdentity(ctx, child.SessionID)
	if err != nil || after.Epoch != before.Epoch || after.RunID != before.RunID {
		t.Fatalf("direct child control started a run: %v", err)
	}
	send := hostapi.HubMessagesSendRequest{Scope: root, AttachmentID: f.attachment, Recipient: child.SessionID, ID: "message-1", Body: "worker-message-private-sentinel"}
	raw, err = v17Call(t, f, hostapi.MethodHubMessagesSend, "send", send)
	var sent hostapi.HubMessagesSendView
	if err != nil || json.Unmarshal(raw, &sent) != nil || sent.Message.SenderID != root.SessionID || sent.Message.RecipientID != child.SessionID || sent.Message.Seq == 0 || sent.Message.Body != send.Body {
		t.Fatalf("message: %v", err)
	}
	raw, err = v17Call(t, f, hostapi.MethodHubMessagesSend, "send", send)
	var replay hostapi.HubMessagesSendView
	if err != nil || json.Unmarshal(raw, &replay) != nil || replay.Message.Seq != sent.Message.Seq || bytes.Contains(raw, []byte(send.Body)) {
		t.Fatalf("message replay: %v", err)
	}
	rec, err := f.engine.GetHostReceipt(ctx, f.ns, "send", f.cc("").ClientID, root.WorkspaceID)
	if err != nil || strings.Contains(rec.ResultJSON, send.Body) || strings.Contains(rec.ErrorJSON, send.Body) {
		t.Fatalf("message receipt: %v", err)
	}
	send.Body = "different body"
	if _, err := v17Call(t, f, hostapi.MethodHubMessagesSend, "reuse-message", send); hostapi.CodeOf(err) != hostapi.CodeIdempotencyConflict {
		t.Fatalf("message collision: %v", err)
	}
	send.Recipient = hubV17Session(t, f).SessionID
	if _, err := v17Call(t, f, hostapi.MethodHubMessagesSend, "outside-tree", send); hostapi.CodeOf(err) != hostapi.CodeNotFound {
		t.Fatalf("outside recipient: %v", err)
	}
	page, err := f.engine.WorkerMessages(ctx, root.SessionID, root.SessionID, 0, 10, false)
	if err != nil || len(page.Messages) != 1 || page.Messages[0].Seq != sent.Message.Seq || page.Messages[0].SenderID != root.SessionID {
		t.Fatalf("worker timeline: %v", err)
	}
}

func TestV17HubControl(t *testing.T) {
	provider := &blockingRunProvider{started: make(chan struct{}, 1)}
	f := newP4FixtureOptions(t, true, func(o *runtime.Options) {
		o.ProviderFactory = func(config.ResolvedModel) (protocol.Provider, error) { return provider, nil }
	})
	root := hubV17Session(t, f)
	req := hostapi.HubControlRequest{Scope: root, AttachmentID: f.attachment, Verb: "retry"}
	if got := hubV17Call(t, f, "retry", req); got.Code != "retry_in_thread" || got.Status != runtime.HubRejected {
		t.Fatalf("HB-D14: %+v", got)
	}
	req.Verb = "cancel"
	if got := hubV17Call(t, f, "inactive", req); got.Code != "run_inactive" || got.Status != runtime.HubRejected {
		t.Fatalf("inactive: %+v", got)
	}
	req.Verb, req.ExpectedRevision = "attach", 1
	if got := hubV17Call(t, f, "stale", req); got.Code != "stale_revision" {
		t.Fatalf("stale: %+v", got)
	}
	req.ExpectedRevision = 0
	if got := hubV17Call(t, f, "observe", req); got.Status != runtime.HubAccepted || got.Agent.SessionID != root.SessionID {
		t.Fatalf("observe: %+v", got)
	}
	// A native retry can precede the IPC receipt, e.g. after journal recovery.
	id := nativeHubCommandID(&callEnv{WorkspaceFacade: f.facade, cc: f.cc("native-duplicate")})
	tracked, reserved := commandeffect.Track(context.Background())
	if _, err := f.facade.supervisor.Command(tracked, runtime.HubCommand{SessionID: root.SessionID, CommandID: id, Verb: req.Verb}); err != nil || !reserved.Load() {
		t.Fatalf("native journal reservation: %v", err)
	}
	if got := hubV17Call(t, f, "native-duplicate", req); got.Status != runtime.HubDuplicate || got.Code != "duplicate" || !got.Duplicate {
		t.Fatalf("native duplicate: %+v", got)
	}
	other := f.cc("native-duplicate")
	other.CommandMeta.CommandNamespace = "other-namespace"
	if nativeHubCommandID(&callEnv{WorkspaceFacade: f.facade, cc: other}) == id {
		t.Fatal("native Hub journal aliases unrelated IPC namespaces")
	}
	req.Verb, req.Args = "start", &hostapi.HubControlArgs{Input: "start-private-sentinel", Policy: hostapi.PolicyReadOnly, MaxSteps: 2}
	started := hubV17Call(t, f, "start", req)
	if started.Status != runtime.HubAccepted || started.Agent.RunID == "" || !started.Agent.Active {
		t.Fatalf("start: %+v", started)
	}
	select {
	case <-provider.started:
	case <-time.After(10 * time.Second):
		t.Fatal("detached run never reached provider")
	}
	snap, err := f.engine.AgentDebugSnapshot(context.Background(), root.SessionID)
	if err != nil || !f.facade.supervisor.Active(root.SessionID) {
		t.Fatalf("run did not outlive start: %v", err)
	}
	req.ExpectedRevision, req.RunID = snap.Revision, started.Agent.RunID
	if got := hubV17Call(t, f, "held", req); got.Code != "run_held" {
		t.Fatalf("held: %+v", got)
	}
	req.Verb, req.Args, req.RunID = "cancel", nil, "wrong-run"
	if got := hubV17Call(t, f, "wrong-run", req); got.Code != "stale_revision" || !f.facade.supervisor.Active(root.SessionID) {
		t.Fatalf("run fence: %+v", got)
	}
	req.RunID = started.Agent.RunID
	if got := hubV17Call(t, f, "cancel", req); got.Status != runtime.HubAccepted {
		t.Fatalf("cancel: %+v", got)
	}
}

func TestV17HubValidation(t *testing.T) {
	f := newP4Fixture(t, true)
	s := hubV17Session(t, f)
	for _, req := range []hostapi.HubControlRequest{
		{Verb: "start", Args: &hostapi.HubControlArgs{Policy: hostapi.PolicyFull}},
		{Verb: "handoff", Args: &hostapi.HubControlArgs{Policy: hostapi.PolicyWorkspace}},
		{Verb: "handoff", Args: &hostapi.HubControlArgs{Mode: "task_transfer"}},
		{Verb: "steer", Args: &hostapi.HubControlArgs{Text: strings.Repeat("a", 4097)}},
		{Verb: "step", Args: &hostapi.HubControlArgs{Unit: "invalid"}},
		{Verb: "retry", Args: &hostapi.HubControlArgs{MaxSteps: 4}},
	} {
		req.Scope, req.AttachmentID = s, f.attachment
		if _, err := v17Call(t, f, hostapi.MethodHubControl, "bad-"+req.Verb, req); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
			t.Fatalf("%s: %v", req.Verb, err)
		}
	}
	bad := hostapi.HubConfigureRequest{Scope: s, AttachmentID: f.attachment, Specs: []hostapi.HubTaskSpec{{ID: "a", Goal: "one", DependsOn: []string{"b"}}, {ID: "b", Goal: "two", DependsOn: []string{"a"}}}}
	if _, err := v17Call(t, f, hostapi.MethodHubConfigure, "cyclic", bad); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("cyclic DAG: %v", err)
	}
	cc := f.cc("amplify")
	cc.HostAPIMinor, cc.IntentAuthority.Policy = 7, hostapi.PolicyReadOnly
	req := hostapi.HubControlRequest{Scope: s, AttachmentID: f.attachment, Verb: "start", Args: &hostapi.HubControlArgs{Policy: hostapi.PolicyWorkspace}}
	if _, err := f.facade.Call(context.Background(), cc, hostapi.MethodHubControl, p4MustJSON(t, req)); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Fatalf("policy amplification: %v", err)
	}
	if id, err := f.engine.RunIdentity(context.Background(), s.SessionID); err != nil || id.Epoch != 0 {
		t.Fatalf("refusals started a run: %v", err)
	}
}

func TestV17HubJournalOutcomes(t *testing.T) {
	unrecorded := errors.Join(runtime.ErrHubCommandUnrecorded, errors.New("private-store-sentinel"))
	for _, tc := range []struct {
		status, code string
		cause        error
	}{
		{runtime.HubPending, "pending", runtime.ErrHubCommandPending},
		{runtime.HubAccepted, "unrecorded", unrecorded},
		{runtime.HubRejected, "stale_revision", errors.Join(runtime.ErrHubStaleRevision, unrecorded)},
		{runtime.HubRejected, "worktree_owned", runtime.ErrHubWorktreeOwned},
		{runtime.HubRejected, "invalid", runtime.ErrHubCommandInvalid},
		{runtime.HubRejected, "rejected", runtime.ErrHubRejected},
	} {
		out, err := hubV17Outcome(hostapi.HubCommandOutcomeView{}, runtime.HubCommandResult{Status: tc.status, Error: "private-store-sentinel", Agent: runtime.HubAgent{Revision: 9}}, tc.cause)
		if err != nil || out.Status != tc.status || out.Code != tc.code || out.Revision != 9 || strings.Contains(out.Error, "private-store-sentinel") {
			t.Fatalf("%s: %+v %v", tc.code, out, err)
		}
	}
	for _, cause := range []error{context.Canceled, runtime.ErrRunSupervisorClosed} {
		if _, err := hubV17Outcome(hostapi.HubCommandOutcomeView{}, runtime.HubCommandResult{Status: runtime.HubRejected}, errors.Join(cause, unrecorded)); !errors.Is(err, cause) {
			t.Fatalf("lost non-refusal: %v", err)
		}
	}
}

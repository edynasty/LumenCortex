package host

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

type r2ReceiptContinuity struct{ *d10ReceiptContinuity }

func (d *r2ReceiptContinuity) ReadWorkspaceProof(ctx context.Context, info WorkspaceContinuityInfo) bool {
	status, _, err := d.Verify(ctx, info)
	return err == nil && (status == session.HostNamespaceActive || status == session.HostNamespaceRetired)
}

// Exercise only the intended, authorized recovery path with synthetic stale
// ownership and injected post-native Host errors. No model or network use.
func TestP3CR2PinnedAuthorityAcrossPostEffectErrors(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	home := t.TempDir()
	ws := t.TempDir()
	if canonical, err := filepath.EvalSymlinks(ws); err == nil {
		ws = canonical
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("LCX_COGNITION", "0")
	for _, name := range []string{"LCX_MODEL", "LCX_ENDPOINT", "LCX_BASE_URL", "LCX_API_KEY", "LCX_REASONING_FORMAT"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	dir := filepath.Join(home, "config", "lumencortex")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	doc := `{"trustedWorkspaces":[` + strconv.Quote(ws) + `],"model":"test/parent","agents":{"explore":{"models":[{"model":"test/child"}]}},"providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"parent":{"modelID":"synthetic-parent"},"child":{"modelID":"synthetic-child"}}}}}`
	if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}

	parentFinish := make(chan struct{})
	capacityProbe := make(chan struct{})
	capacityStarted := make(chan struct{}, 2)
	capacityRelease := make(chan struct{})
	childCalls := make(chan struct{}, 16)
	spawned := false
	parentProvider := d10ReceiptProvider(func(ctx context.Context, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		select {
		case <-capacityProbe:
			capacityStarted <- struct{}{}
			select {
			case <-capacityRelease:
				return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "fixture slot released"}, FinishReason: "stop"}, nil
			case <-ctx.Done():
				return protocol.ProviderResponse{}, ctx.Err()
			}
		default:
		}
		if !spawned {
			spawned = true
			return protocol.ProviderResponse{
				Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{
					ID: "synthetic-spawn", Name: "spawn_subagent", Arguments: json.RawMessage(`{"goal":"report a fixture observation"}`),
				}}}, FinishReason: "tool_calls",
			}, nil
		}
		select {
		case <-parentFinish:
			return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "parent settled"}, FinishReason: "stop"}, nil
		case <-ctx.Done():
			return protocol.ProviderResponse{}, ctx.Err()
		}
	})
	childProvider := d10ReceiptProvider(func(context.Context, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		select {
		case childCalls <- struct{}{}:
		default:
			return protocol.ProviderResponse{}, errors.New("fixture dispatched too many child requests")
		}
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "fixture observed"}, FinishReason: "stop"}, nil
	})
	eng, err := runtime.Open(runtime.Options{Workspace: ws, RepoDir: t.TempDir(), DeferScheduler: true, Budget: runtime.Budget{MaxAgents: 2}, ProviderFactory: func(m config.ResolvedModel) (protocol.Provider, error) {
		switch m.Ref {
		case "test/parent":
			return parentProvider, nil
		case "test/child":
			return childProvider, nil
		default:
			return nil, errors.New("unexpected fixture route")
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	supervisor, err := runtime.NewRunSupervisor(eng)
	if err != nil {
		t.Fatal(err)
	}
	defer supervisor.Close()
	f, err := NewWorkspaceFacade(FacadeConfig{Engine: eng, Supervisor: supervisor})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	parent, err := eng.NewSession(ctx, runtime.SessionOptions{Goal: "seed the read-only child"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := supervisor.Start(ctx, parent.ID, runtime.AgentOptions{Policy: "read-only", MaxSteps: 4}); err != nil {
		t.Fatal(err)
	}
	waitTick := func() {
		t.Helper()
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(2 * time.Millisecond):
		}
	}
	var childID string
	for childID == "" {
		nodes, err := supervisor.SubagentTree(ctx, parent.ID)
		if err != nil || len(nodes) > 1 {
			t.Fatalf("expected one synthetic child: %+v err=%v", nodes, err)
		}
		if len(nodes) == 1 && nodes[0].Status == "completed" && !supervisor.Active(nodes[0].SessionID) {
			childID = nodes[0].SessionID
		} else {
			waitTick()
		}
	}
	close(parentFinish)
	for supervisor.Active(parent.ID) {
		waitTick()
	}
	if len(childCalls) != 1 {
		t.Fatalf("initial child made %d synthetic requests", len(childCalls))
	}
	peer, err := session.Open(eng.StateInfo().Path)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	db := openRawSQLite(t, eng.StateInfo().Path)
	// Seed only the already-abandoned owner state after the real first
	// launch. Keep its immutable contract, epoch and answered envelope.
	if _, err := db.ExecContext(ctx, `UPDATE sessions SET status='running', final=NULL WHERE id=? AND status='completed'`, childID); err != nil {
		t.Fatal(err)
	}
	if _, err := peer.ReconcileNativeChild(ctx, parent.ID, childID); err != nil {
		t.Fatal(err)
	}
	before, err := eng.NativeChildSubject(ctx, parent.ID, childID)
	if err != nil || before.Status != "interrupted" || before.RunEpoch != 1 {
		t.Fatalf("first synthetic stale owner: %+v %v", before, err)
	}
	// Each fault uses the real SQLite recovery debit and advances the
	// generation. Reconcile the inactive owner without spawning workers.
	for i := range session.DefaultChildFaultRecoveries {
		n := strconv.Itoa(i)
		cmd := session.ChildRecoveryCommand{
			CommandID: "ordinary-fault-" + n, ParentID: parent.ID, ChildID: childID,
			RunID: before.RunID, Epoch: before.RunEpoch, Action: session.ChildResume,
		}
		hctx := session.WithHostRecovery(ctx, cmd)
		a, _, err := peer.AdmitChildRecovery(hctx, cmd, "abandoned-run-"+n)
		if err != nil {
			t.Fatal(err)
		}
		row, _, err := peer.BeginRun(hctx, childID, session.RunStart{RunID: a.RunID, Admission: &a, Recovery: &cmd})
		if err != nil || row.RunEpoch != before.RunEpoch+1 {
			t.Fatalf("fault %d failed to advance: %+v %v", i, row, err)
		}
		result, found, err := peer.ChildCommandResult(hctx, cmd)
		if err != nil || !found || !result.FaultDebit || result.Epoch != row.RunEpoch {
			t.Fatalf("fault %d lacked a real debit: %+v %t %v", i, result, found, err)
		}
		if _, err := peer.ReconcileNativeChild(ctx, parent.ID, childID); err != nil {
			t.Fatal(err)
		}
		before, err = eng.NativeChildSubject(ctx, parent.ID, childID)
		if err != nil || before.Status != "interrupted" {
			t.Fatalf("fault %d stale-owner proof: %+v %v", i, before, err)
		}
	}

	workspace := f.WorkspaceID()
	ccStore := &r2ReceiptContinuity{&d10ReceiptContinuity{
		workspace: workspace, store: eng.HostReceiptStoreID(), incarnation: eng.StateInfo().DBIncarnation,
		ns: make(map[string]*d10ReceiptNamespace),
	}}
	newNS := func(owner string) string {
		t.Helper()
		n, err := eng.EnsureActiveHostNamespace(ctx, owner, workspace)
		if err != nil {
			t.Fatal(err)
		}
		ccStore.ns[n.Namespace] = &d10ReceiptNamespace{owner: owner, status: session.HostNamespaceActive}
		return n.Namespace
	}
	gate := NewGrantGate(hostapi.SupportedCapabilities(), nil)
	call := func(owner, ns, id, method string, req any) ([]byte, *hostapi.CommandReceipt, error) {
		t.Helper()
		cc := &CallContext{
			ClientID: owner, Principal: Principal{Name: owner}, Gate: gate,
			HostAPIMinor: 5, TransportKind: hostapi.TransportDaemon, WireProtocol: hostapi.WireProtocolVersion,
			HandshakeNamespace: ns, WorkspaceContinuity: ccStore, StrictGrantErrors: true,
		}
		if id != "" {
			cc.CommandMeta = &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: id}
		}
		var out []byte
		var receipt *hostapi.CommandReceipt
		err := f.CallWithReceiptWriter(ctx, cc, method, mustJSON(t, req), func(b json.RawMessage, r *hostapi.CommandReceipt) error {
			out = append([]byte(nil), b...)
			receipt = r
			return nil
		})
		return out, receipt, err
	}
	old := newNS("owner")
	scope := hostapi.Scope{WorkspaceID: workspace, SessionID: childID}
	recover := hostapi.RecoveryChildRecoverRequest{
		Scope: scope, ParentID: parent.ID, RunID: before.RunID, RunEpoch: strconv.FormatInt(before.RunEpoch, 10),
		SubjectRevision: before.Revision, Action: "resume",
	}
	authorize := hostapi.RecoveryChildAuthorizeRequest{
		Scope: scope, ParentID: parent.ID, RunID: before.RunID, RunEpoch: recover.RunEpoch,
		SubjectRevision: before.Revision, Action: "resume",
	}

	authBody := mustJSON(t, authorize)
	var explicit map[string]any
	if err := json.Unmarshal(authBody, &explicit); err != nil {
		t.Fatal(err)
	}
	explicit["confirmWorktreeDigest"] = ""
	faults := map[string]int{}
	f.testPostEffectHook = func(method string) error {
		if method == hostapi.MethodRecoveryChildAuthorize || method == hostapi.MethodRecoveryChildRecover {
			faults[method]++
			return errors.New("synthetic post-native Host outcome fault")
		}
		return nil
	}
	if out, _, err := call("owner", old, "grant", hostapi.MethodRecoveryChildAuthorize, explicit); hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown || len(out) != 0 || faults[hostapi.MethodRecoveryChildAuthorize] != 1 {
		t.Fatalf("H1 ambiguous result: %s %v faults=%v", out, err, faults)
	}
	h1 := hostapi.RecoveryCommandRef{CommandNamespace: old, CommandID: "grant"}
	decision := func(ref hostapi.RecoveryCommandRef) hostapi.RecoveryChildDecisionResult {
		t.Helper()
		b, _, err := call("owner", old, "", hostapi.MethodRecoveryChildDecision, hostapi.RecoveryChildDecisionRequest{Scope: scope, ParentID: parent.ID, Command: ref})
		var result hostapi.RecoveryChildDecisionResult
		if err != nil || json.Unmarshal(b, &result) != nil || result.State != "proven" {
			t.Fatalf("decision %v: %s %v", ref, b, err)
		}
		return result
	}
	if g := decision(h1).Grant; g == nil || g.State != "recorded" || g.Authorization != h1 {
		t.Fatalf("H1 must be queryable as its recorded grant: %+v", g)
	}
	h1row, err := eng.GetHostReceipt(ctx, old, "grant", "owner", workspace)
	if err != nil || h1row.Disposition != session.HostDispositionOutcomeUnknown {
		t.Fatalf("H1 must retain unknown disposition before acknowledgement: %+v %v", h1row, err)
	}
	if a, err := eng.AcknowledgeHostReceiptOutcomeUnknown(ctx, old, "grant", "owner", workspace); err != nil || !a.Acknowledged {
		t.Fatalf("H1 acknowledgement: %+v %v", a, err)
	}
	if err := peer.PatchSessionUI(ctx, childID, json.RawMessage(`{"title":"metadata-only change"}`)); err != nil {
		t.Fatal(err)
	}
	if again, err := eng.NativeChildSubject(ctx, parent.ID, childID); err != nil || again.Revision != before.Revision {
		t.Fatalf("metadata change perturbed subject: before=%+v after=%+v err=%v", before, again, err)
	}
	recover.Authorization = &h1
	// Occupy exactly the two configured normal agent slots with in-process,
	// channel-blocked fixtures. This is a bounded admission check, not a load test.
	var holders []string
	func() {
		defer close(capacityRelease)
		close(capacityProbe)
		for range 2 {
			h, err := eng.NewSession(ctx, runtime.SessionOptions{Goal: "one synthetic capacity slot"})
			if err != nil {
				t.Fatal(err)
			}
			holders = append(holders, h.ID)
			if _, err := supervisor.Start(ctx, h.ID, runtime.AgentOptions{Policy: "read-only", MaxSteps: 2}); err != nil {
				t.Fatal(err)
			}
			select {
			case <-capacityStarted:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
		if out, _, err := call("owner", old, "at-capacity", hostapi.MethodRecoveryChildRecover, recover); hostapi.CodeOf(err) != hostapi.CodeCapacityExceeded || len(out) != 0 {
			t.Fatalf("expected true pre-effect capacity refusal: %s %v", out, err)
		}
		row, err := eng.GetHostReceipt(ctx, old, "at-capacity", "owner", workspace)
		if err != nil || row.Phase != session.HostReceiptRejected || row.Disposition != "" || durableToPublicReceipt(row).Error.Code != hostapi.CodeCapacityExceeded {
			t.Fatalf("capacity refusal must persist as rejected, not unknown: %+v %v", row, err)
		}
		raw, _, lookupErr := call("owner", old, "", hostapi.MethodCommandReceipt, hostapi.ReceiptRequest{Scope: scope, CommandNamespace: old, CommandID: "at-capacity"})
		var visible hostapi.CommandReceipt
		if lookupErr != nil || json.Unmarshal(raw, &visible) != nil || visible.Phase != hostapi.PhaseRejected || visible.CommandID != "at-capacity" || visible.Error == nil || visible.Error.Code != hostapi.CodeCapacityExceeded || len(visible.Error.Details) != 0 {
			t.Fatalf("authorized receipt lookup did not preserve the specific refusal without private details: %+v %v", visible, lookupErr)
		}
		if again, err := eng.NativeChildSubject(ctx, parent.ID, childID); err != nil || again.Revision != before.Revision || again.RunID != before.RunID || again.RunEpoch != before.RunEpoch || supervisor.Active(childID) || len(childCalls) != 1 || faults[hostapi.MethodRecoveryChildRecover] != 0 {
			t.Fatalf("capacity refusal touched the recovery subject: before=%+v after=%+v err=%v", before, again, err)
		}
	}()
	for _, id := range holders {
		for supervisor.Active(id) {
			waitTick()
		}
	}
	if out, _, err := call("owner", old, "at-capacity", hostapi.MethodRecoveryChildRecover, recover); hostapi.CodeOf(err) != hostapi.CodeCapacityExceeded || len(out) != 0 {
		t.Fatalf("same refused intent lost its durable disposition after the slots were released: %s %v", out, err)
	}
	if out, _, err := call("owner", old, "resume", hostapi.MethodRecoveryChildRecover, recover); hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown || len(out) != 0 || faults[hostapi.MethodRecoveryChildRecover] != 1 {
		t.Fatalf("H2 ambiguous result: %s %v faults=%v", out, err, faults)
	}
	h2 := hostapi.RecoveryCommandRef{CommandNamespace: old, CommandID: "resume"}
	v := decision(h2)
	if r := v.Recovery; r == nil || r.Stage != "admitted" || r.Action != "resume" || r.ResultSessionID != childID || r.ResultEpoch != strconv.FormatInt(before.RunEpoch+1, 10) || !r.FaultDebit {
		t.Fatalf("H2 must reconcile to real resume exactly once: %+v", r)
	}
	h2row, err := eng.GetHostReceipt(ctx, old, "resume", "owner", workspace)
	pin, pinned := p3Binding(h2row)
	if err != nil || h2row.Disposition != session.HostDispositionOutcomeUnknown || !pinned ||
		pin.Native != session.NativeCommandID(h1row, eng.StateInfo().DBIncarnation) ||
		pin.Native == session.NativeCommandID(h2row, eng.StateInfo().DBIncarnation) {
		t.Fatalf("H2 durable correlation does not use actual native H1: binding=%+v disposition=%q err=%v", pin, h2row.Disposition, err)
	}
	if out, _, err := call("owner", old, "resume", hostapi.MethodRecoveryChildRecover, recover); hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown || len(out) != 0 || faults[hostapi.MethodRecoveryChildRecover] != 1 {
		t.Fatalf("uncertain replay must retain no-second-effect fence: %s %v faults=%v", out, err, faults)
	}
	for supervisor.Active(childID) {
		waitTick()
	}
	if len(childCalls) != 2 {
		t.Fatalf("unexpected synthetic executions: %d", len(childCalls))
	}
}

func TestP3CR2RecoveryCapacityClassificationIsNarrow(t *testing.T) {
	err := hostapi.NewError(hostapi.CodeCapacityExceeded, "")
	if !p3RecoverCapacityRefusal(context.Background(), hostapi.MethodRecoveryChildRecover, err) ||
		p3RecoverCapacityRefusal(context.Background(), hostapi.MethodRecoveryChildAuthorize, err) ||
		p3RecoverCapacityRefusal(context.Background(), hostapi.MethodRecoveryChildRecover, context.DeadlineExceeded) {
		t.Fatal("capacity classification escaped its proven recovery scope")
	}
}

type r3ChildFixture struct {
	ws              string
	eng             *runtime.Engine
	supervisor      *runtime.RunSupervisor
	f               *WorkspaceFacade
	peer            *session.Store
	db              *sql.DB
	parentID        string
	childID         string
	workspace       string
	ccStore         *r2ReceiptContinuity
	capacityProbe   chan struct{}
	capacityStarted chan struct{}
	capacityRelease atomic.Pointer[chan struct{}]
	childCalls      chan struct{}
}

func (fx *r3ChildFixture) setCapacityRelease(ch chan struct{}) {
	fx.capacityRelease.Store(&ch)
}

func newR3ChildFixture(t *testing.T, maxAgents int) *r3ChildFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	home := t.TempDir()
	ws := t.TempDir()
	if canonical, err := filepath.EvalSymlinks(ws); err == nil {
		ws = canonical
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("LCX_COGNITION", "0")
	for _, name := range []string{"LCX_MODEL", "LCX_ENDPOINT", "LCX_BASE_URL", "LCX_API_KEY", "LCX_REASONING_FORMAT"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	dir := filepath.Join(home, "config", "lumencortex")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	doc := `{"trustedWorkspaces":[` + strconv.Quote(ws) + `],"model":"test/parent","agents":{"explore":{"models":[{"model":"test/child"}]}},"providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"parent":{"modelID":"synthetic-parent"},"child":{"modelID":"synthetic-child"}}}}}`
	if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}

	parentFinish := make(chan struct{})
	capacityProbe := make(chan struct{})
	capacityStarted := make(chan struct{}, maxAgents+2)
	childCalls := make(chan struct{}, 16)
	fx := &r3ChildFixture{
		ws:              ws,
		capacityProbe:   capacityProbe,
		capacityStarted: capacityStarted,
		childCalls:      childCalls,
	}
	fx.setCapacityRelease(make(chan struct{}))
	spawned := false
	parentProvider := d10ReceiptProvider(func(ctx context.Context, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		select {
		case <-capacityProbe:
			rel := *fx.capacityRelease.Load()
			capacityStarted <- struct{}{}
			select {
			case <-rel:
				return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "fixture slot released"}, FinishReason: "stop"}, nil
			case <-ctx.Done():
				return protocol.ProviderResponse{}, ctx.Err()
			}
		default:
		}
		if !spawned {
			spawned = true
			return protocol.ProviderResponse{
				Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{
					ID: "synthetic-spawn", Name: "spawn_subagent", Arguments: json.RawMessage(`{"goal":"report a fixture observation"}`),
				}}}, FinishReason: "tool_calls",
			}, nil
		}
		select {
		case <-parentFinish:
			return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "parent settled"}, FinishReason: "stop"}, nil
		case <-ctx.Done():
			return protocol.ProviderResponse{}, ctx.Err()
		}
	})
	childProvider := d10ReceiptProvider(func(context.Context, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		select {
		case childCalls <- struct{}{}:
		default:
			return protocol.ProviderResponse{}, errors.New("fixture dispatched too many child requests")
		}
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "fixture observed"}, FinishReason: "stop"}, nil
	})
	eng, err := runtime.Open(runtime.Options{Workspace: ws, RepoDir: t.TempDir(), DeferScheduler: true, Budget: runtime.Budget{MaxAgents: maxAgents}, ProviderFactory: func(m config.ResolvedModel) (protocol.Provider, error) {
		switch m.Ref {
		case "test/parent":
			return parentProvider, nil
		case "test/child":
			return childProvider, nil
		default:
			return nil, errors.New("unexpected fixture route")
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	supervisor, err := runtime.NewRunSupervisor(eng)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { supervisor.Close() })
	f, err := NewWorkspaceFacade(FacadeConfig{Engine: eng, Supervisor: supervisor})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })

	parent, err := eng.NewSession(ctx, runtime.SessionOptions{Goal: "seed the read-only child"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := supervisor.Start(ctx, parent.ID, runtime.AgentOptions{Policy: "read-only", MaxSteps: 4}); err != nil {
		t.Fatal(err)
	}
	waitTick := func() {
		t.Helper()
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(2 * time.Millisecond):
		}
	}
	var childID string
	for childID == "" {
		nodes, err := supervisor.SubagentTree(ctx, parent.ID)
		if err != nil || len(nodes) > 1 {
			t.Fatalf("expected one synthetic child: %+v err=%v", nodes, err)
		}
		if len(nodes) == 1 && nodes[0].Status == "completed" && !supervisor.Active(nodes[0].SessionID) {
			childID = nodes[0].SessionID
		} else {
			waitTick()
		}
	}
	close(parentFinish)
	for supervisor.Active(parent.ID) {
		waitTick()
	}
	peer, err := session.Open(eng.StateInfo().Path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Close() })
	db := openRawSQLite(t, eng.StateInfo().Path)
	workspace := f.WorkspaceID()
	ccStore := &r2ReceiptContinuity{&d10ReceiptContinuity{
		workspace: workspace, store: eng.HostReceiptStoreID(), incarnation: eng.StateInfo().DBIncarnation,
		ns: make(map[string]*d10ReceiptNamespace),
	}}
	fx.eng = eng
	fx.supervisor = supervisor
	fx.f = f
	fx.peer = peer
	fx.db = db
	fx.parentID = parent.ID
	fx.childID = childID
	fx.workspace = workspace
	fx.ccStore = ccStore
	return fx
}

func (fx *r3ChildFixture) newNS(t *testing.T, ctx context.Context, owner string) string {
	t.Helper()
	n, err := fx.eng.EnsureActiveHostNamespace(ctx, owner, fx.workspace)
	if err != nil {
		t.Fatal(err)
	}
	fx.ccStore.ns[n.Namespace] = &d10ReceiptNamespace{owner: owner, status: session.HostNamespaceActive}
	return n.Namespace
}

func (fx *r3ChildFixture) call(t *testing.T, ctx context.Context, gate *GrantGate, minor int, owner, ns, id, method string, req any) ([]byte, *hostapi.CommandReceipt, error) {
	t.Helper()
	cc := &CallContext{
		ClientID: owner, Principal: Principal{Name: owner}, Gate: gate,
		HostAPIMinor: minor, TransportKind: hostapi.TransportDaemon, WireProtocol: hostapi.WireProtocolVersion,
		HandshakeNamespace: ns, WorkspaceContinuity: fx.ccStore, StrictGrantErrors: true,
	}
	if id != "" {
		cc.CommandMeta = &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: id}
	}
	var out []byte
	var receipt *hostapi.CommandReceipt
	err := fx.f.CallWithReceiptWriter(ctx, cc, method, mustJSON(t, req), func(b json.RawMessage, r *hostapi.CommandReceipt) error {
		out = append([]byte(nil), b...)
		receipt = r
		return nil
	})
	return out, receipt, err
}

// SUBWP1-NEON-06: ChildRestart and ChildReexplore must never mutate SQLite
// (neither reconcileRecoveryOwner nor ReserveChildSuccessor) on capacity refusal
// or ineligible stale-running state, and must never leak capacity slots.
func TestP3CR3CapacityRefusalZeroMutationAndNoSlotLeak(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	fx := newR3ChildFixture(t, 2)
	waitTick := func() {
		t.Helper()
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(2 * time.Millisecond):
		}
	}

	// Put the child into stale-running state WITHOUT reconciling it first.
	if _, err := fx.db.ExecContext(ctx, `UPDATE sessions SET status='running', final=NULL WHERE id=? AND status='completed'`, fx.childID); err != nil {
		t.Fatal(err)
	}
	type dbSnapshot struct {
		status        string
		errorJSON     string
		finalText     string
		msgCount      int
		originCount   int
		sessionCount  int
		recoveryCount int
		revision      string
	}
	snap := func(t *testing.T) dbSnapshot {
		t.Helper()
		var s dbSnapshot
		var errJSON, final sql.NullString
		if err := fx.db.QueryRowContext(ctx, `SELECT status, error_json, final FROM sessions WHERE id=?`, fx.childID).Scan(&s.status, &errJSON, &final); err != nil {
			t.Fatal(err)
		}
		s.errorJSON = errJSON.String
		s.finalText = final.String
		if err := fx.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM session_messages WHERE session_id=?`, fx.childID).Scan(&s.msgCount); err != nil {
			t.Fatal(err)
		}
		if err := fx.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM derived_origins WHERE session_id=?`, fx.childID).Scan(&s.originCount); err != nil {
			t.Fatal(err)
		}
		if err := fx.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sessions`).Scan(&s.sessionCount); err != nil {
			t.Fatal(err)
		}
		if err := fx.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM child_recovery_commands WHERE child_id=?`, fx.childID).Scan(&s.recoveryCount); err != nil {
			t.Fatal(err)
		}
		sub, err := fx.eng.NativeChildSubject(ctx, fx.parentID, fx.childID)
		if err != nil {
			t.Fatal(err)
		}
		s.revision = sub.Revision
		return s
	}

	staleSub, err := fx.eng.NativeChildSubject(ctx, fx.parentID, fx.childID)
	if err != nil || staleSub.Status != "running" {
		t.Fatalf("expected stale-running subject: %+v %v", staleSub, err)
	}
	beforeStale := snap(t)

	gate := NewGrantGate(hostapi.SupportedCapabilities(), nil)
	ns := fx.newNS(t, ctx, "owner")
	scope := hostapi.Scope{WorkspaceID: fx.workspace, SessionID: fx.childID}
	makeReq := func(sub session.NativeChildSubject, action string) hostapi.RecoveryChildRecoverRequest {
		return hostapi.RecoveryChildRecoverRequest{
			Scope:           scope,
			ParentID:        fx.parentID,
			RunID:           sub.RunID,
			RunEpoch:        strconv.FormatInt(sub.RunEpoch, 10),
			SubjectRevision: sub.Revision,
			Action:          action,
		}
	}

	// 1. At capacity on stale-running child: restart and re-explore must return
	// CodeCapacityExceeded, settle phase='rejected', and cause ZERO DB mutation.
	holdSlots := func(n int) func() {
		release := make(chan struct{})
		fx.setCapacityRelease(release)
		select {
		case <-fx.capacityProbe:
		default:
			close(fx.capacityProbe)
		}
		var holders []string
		for range n {
			h, err := fx.eng.NewSession(ctx, runtime.SessionOptions{Goal: "capacity slot holder"})
			if err != nil {
				t.Fatal(err)
			}
			holders = append(holders, h.ID)
			if _, err := fx.supervisor.Start(ctx, h.ID, runtime.AgentOptions{Policy: "read-only", MaxSteps: 2}); err != nil {
				t.Fatal(err)
			}
			select {
			case <-fx.capacityStarted:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
		return func() {
			close(release)
			for _, id := range holders {
				for fx.supervisor.Active(id) {
					waitTick()
				}
			}
		}
	}

	releaseTwo := holdSlots(2)
	beforeAtCap := snap(t)
	if beforeAtCap.status != beforeStale.status || beforeAtCap.errorJSON != beforeStale.errorJSON || beforeAtCap.finalText != beforeStale.finalText || beforeAtCap.msgCount != beforeStale.msgCount || beforeAtCap.originCount != beforeStale.originCount || beforeAtCap.recoveryCount != beforeStale.recoveryCount || beforeAtCap.revision != beforeStale.revision {
		t.Fatalf("slot holders unexpectedly altered child state: before=%+v atCap=%+v", beforeStale, beforeAtCap)
	}
	for _, action := range []string{"restart", "re-explore"} {
		cmdID := "stale-cap-" + action
		out, _, err := fx.call(t, ctx, gate, 5, "owner", ns, cmdID, hostapi.MethodRecoveryChildRecover, makeReq(staleSub, action))
		if hostapi.CodeOf(err) != hostapi.CodeCapacityExceeded || len(out) != 0 {
			t.Fatalf("stale-running %s at capacity: out=%s err=%v", action, out, err)
		}
		row, rerr := fx.eng.GetHostReceipt(ctx, ns, cmdID, "owner", fx.workspace)
		if rerr != nil || row.Phase != session.HostReceiptRejected || row.Disposition != "" || durableToPublicReceipt(row).Error.Code != hostapi.CodeCapacityExceeded {
			t.Fatalf("stale-running %s receipt: %+v %v", action, row, rerr)
		}
		if got := snap(t); got != beforeAtCap {
			t.Fatalf("stale-running %s at capacity mutated SQLite: before=%+v after=%+v", action, beforeAtCap, got)
		}
	}
	releaseTwo()

	// 2. With free capacity on stale-running child: restart and re-explore must
	// refuse with CodePreconditionFailed, zero DB mutation, and zero slot leak.
	beforeIneligible := snap(t)
	for _, action := range []string{"restart", "re-explore"} {
		cmdID := "stale-ineligible-" + action
		out, _, err := fx.call(t, ctx, gate, 5, "owner", ns, cmdID, hostapi.MethodRecoveryChildRecover, makeReq(staleSub, action))
		if hostapi.CodeOf(err) != hostapi.CodePreconditionFailed || len(out) != 0 {
			t.Fatalf("stale-running %s with free capacity: out=%s err=%v", action, out, err)
		}
		if got := snap(t); got != beforeIneligible {
			t.Fatalf("stale-running %s ineligible refusal mutated SQLite: before=%+v after=%+v", action, beforeIneligible, got)
		}
	}

	// 3. Reconcile and resume the stale child to completed, then test completed
	// child at capacity (zero DB mutation) and under 1-free-slot ceiling (proving
	// 0 leaked capacity slots across all prior refusals).
	if _, err := fx.peer.ReconcileNativeChild(ctx, fx.parentID, fx.childID); err != nil {
		t.Fatal(err)
	}
	interruptedSub, err := fx.eng.NativeChildSubject(ctx, fx.parentID, fx.childID)
	if err != nil || interruptedSub.Status != "interrupted" {
		t.Fatalf("expected interrupted subject: %+v %v", interruptedSub, err)
	}
	if _, _, err := fx.call(t, ctx, gate, 5, "owner", ns, "resume-to-completed", hostapi.MethodRecoveryChildRecover, makeReq(interruptedSub, "resume")); err != nil {
		t.Fatalf("resume stale child: %v", err)
	}
	for fx.supervisor.Active(fx.childID) {
		waitTick()
	}
	completedSub, err := fx.eng.NativeChildSubject(ctx, fx.parentID, fx.childID)
	if err != nil || completedSub.Status != "completed" {
		t.Fatalf("expected completed subject: %+v %v", completedSub, err)
	}
	beforeCompleted := snap(t)

	releaseTwo = holdSlots(2)
	beforeCompletedAtCap := snap(t)
	if beforeCompletedAtCap.status != beforeCompleted.status || beforeCompletedAtCap.revision != beforeCompleted.revision {
		t.Fatalf("slot holders unexpectedly altered completed child state: before=%+v atCap=%+v", beforeCompleted, beforeCompletedAtCap)
	}
	for _, action := range []string{"restart", "re-explore"} {
		cmdID := "completed-cap-" + action
		out, _, err := fx.call(t, ctx, gate, 5, "owner", ns, cmdID, hostapi.MethodRecoveryChildRecover, makeReq(completedSub, action))
		if hostapi.CodeOf(err) != hostapi.CodeCapacityExceeded || len(out) != 0 {
			t.Fatalf("completed %s at capacity: out=%s err=%v", action, out, err)
		}
		row, rerr := fx.eng.GetHostReceipt(ctx, ns, cmdID, "owner", fx.workspace)
		if rerr != nil || row.Phase != session.HostReceiptRejected || row.Disposition != "" || durableToPublicReceipt(row).Error.Code != hostapi.CodeCapacityExceeded {
			t.Fatalf("completed %s receipt: %+v %v", action, row, rerr)
		}
		if got := snap(t); got != beforeCompletedAtCap {
			t.Fatalf("completed %s at capacity mutated SQLite: before=%+v after=%+v", action, beforeCompletedAtCap, got)
		}
	}
	releaseTwo()

	// Occupy 1 of 2 slots so only 1 slot remains free; any leaked slot from
	// earlier refusals would cause these legitimate successor launches to fail.
	releaseOne := holdSlots(1)
	defer releaseOne()
	for _, action := range []string{"re-explore", "restart"} {
		sub, err := fx.eng.NativeChildSubject(ctx, fx.parentID, fx.childID)
		if err != nil {
			t.Fatal(err)
		}
		out, _, err := fx.call(t, ctx, gate, 5, "owner", ns, "ok-"+action, hostapi.MethodRecoveryChildRecover, makeReq(sub, action))
		var res hostapi.RecoveryChildRecoverResult
		if err != nil || json.Unmarshal(out, &res) != nil || res.Result.Stage != "admitted" || res.Result.ResultSessionID == "" || res.Result.ResultSessionID == fx.childID {
			t.Fatalf("completed %s with 1 free slot failed (possible slot leak): out=%s err=%v", action, out, err)
		}
		for fx.supervisor.Active(res.Result.ResultSessionID) {
			waitTick()
		}
	}
}

// SUBWP1-NEON-15: durableLookupReceipt must enforce recovery.child.* version,
// conjunctive grant, binding, and fence gates BEFORE req.Scope.SessionID
// comparison (no session-ID existence oracle) and strip Error.Details on
// rejected D-10 receipts.
func TestP3CR3ReceiptLookupAntiOraclePrecedenceAndRedaction(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	fx := newR3ChildFixture(t, 2)
	waitTick := func() {
		t.Helper()
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(2 * time.Millisecond):
		}
	}

	sub, err := fx.eng.NativeChildSubject(ctx, fx.parentID, fx.childID)
	if err != nil || sub.Status != "completed" {
		t.Fatalf("subject: %+v %v", sub, err)
	}
	fullGate := NewGrantGate(hostapi.SupportedCapabilities(), nil)
	ns := fx.newNS(t, ctx, "owner")
	scope := hostapi.Scope{WorkspaceID: fx.workspace, SessionID: fx.childID}

	// Produce a real rejected D-10 receipt (at capacity) with durable p3Binding.
	release := make(chan struct{})
	fx.setCapacityRelease(release)
	close(fx.capacityProbe)
	var holders []string
	for range 2 {
		h, err := fx.eng.NewSession(ctx, runtime.SessionOptions{Goal: "slot holder"})
		if err != nil {
			t.Fatal(err)
		}
		holders = append(holders, h.ID)
		if _, err := fx.supervisor.Start(ctx, h.ID, runtime.AgentOptions{Policy: "read-only", MaxSteps: 2}); err != nil {
			t.Fatal(err)
		}
		select {
		case <-fx.capacityStarted:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	req := hostapi.RecoveryChildRecoverRequest{
		Scope:           scope,
		ParentID:        fx.parentID,
		RunID:           sub.RunID,
		RunEpoch:        strconv.FormatInt(sub.RunEpoch, 10),
		SubjectRevision: sub.Revision,
		Action:          "re-explore",
	}
	if _, _, err := fx.call(t, ctx, fullGate, 5, "owner", ns, "d10-rejected", hostapi.MethodRecoveryChildRecover, req); hostapi.CodeOf(err) != hostapi.CodeCapacityExceeded {
		t.Fatalf("expected capacity refusal: %v", err)
	}
	close(release)
	for _, id := range holders {
		for fx.supervisor.Active(id) {
			waitTick()
		}
	}

	// Attach non-empty structured Error.Details to the rejected D-10 receipt in SQLite
	// to prove command.receipt redacts Error.Details while keeping PhaseRejected and Code.
	detailedErr := hostapi.NewError(hostapi.CodePreconditionFailed, "worktree check").WithDetails(map[string]any{
		"reason":         "worktree_confirmation_required",
		"currentDigest":  "sha256:" + strings.Repeat("a", 64),
		"missingWitness": true,
	})
	if _, err := fx.db.ExecContext(ctx, `UPDATE host_command_receipts SET error_json=? WHERE namespace=? AND command_id=?`, encodeSanitizedError(detailedErr), ns, "d10-rejected"); err != nil {
		t.Fatal(err)
	}

	lookup := func(gate *GrantGate, minor int, cmdID, sid string) ([]byte, error) {
		out, _, err := fx.call(t, ctx, gate, minor, "owner", ns, "", hostapi.MethodCommandReceipt, hostapi.ReceiptRequest{
			Scope:            hostapi.Scope{WorkspaceID: fx.workspace, SessionID: sid},
			CommandNamespace: ns,
			CommandID:        cmdID,
		})
		return out, err
	}

	// 1. HostAPIMinor < 5 anti-oracle: real vs fake SessionID must both return CodeNotSupported.
	for _, sid := range []string{fx.childID, "sess_nonexistent_oracle_probe"} {
		if _, err := lookup(fullGate, 4, "d10-rejected", sid); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
			t.Fatalf("v1.4 lookup sid=%q: want CodeNotSupported, got %v", sid, err)
		}
	}

	// 2. Missing conjunctive capability anti-oracle: real vs fake SessionID must both return CodePermissionDenied.
	var withoutExec []string
	for _, capName := range hostapi.SupportedCapabilities() {
		if capName != hostapi.CapExecutionIntent {
			withoutExec = append(withoutExec, capName)
		}
	}
	missingCapGate := NewGrantGate(withoutExec, nil)
	for _, sid := range []string{fx.childID, "sess_nonexistent_oracle_probe"} {
		if _, err := lookup(missingCapGate, 5, "d10-rejected", sid); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
			t.Fatalf("missing CapExecutionIntent lookup sid=%q: want CodePermissionDenied, got %v", sid, err)
		}
	}

	// 3. Authorized lookup redacts Error.Details on rejected D-10 receipt.
	raw, err := lookup(fullGate, 5, "d10-rejected", fx.childID)
	var visible hostapi.CommandReceipt
	if err != nil || json.Unmarshal(raw, &visible) != nil || visible.Phase != hostapi.PhaseRejected || visible.Error == nil || visible.Error.Code != hostapi.CodePreconditionFailed || len(visible.Error.Details) != 0 {
		t.Fatalf("authorized rejected D-10 lookup failed to redact details: raw=%s visible=%+v err=%v", raw, visible, err)
	}

	// 4. Authorized lookup with mismatched SessionID returns CodeNotFound (p3Hidden).
	if _, err := lookup(fullGate, 5, "d10-rejected", "sess_wrong_session"); hostapi.CodeOf(err) != hostapi.CodeNotFound {
		t.Fatalf("authorized mismatch sid: want CodeNotFound, got %v", err)
	}

	// 5. Unbound (!bound, empty result_json) recovery.child.* receipt returns CodeNotFound.
	if _, err := fx.db.ExecContext(ctx, `INSERT INTO host_command_receipts
		(namespace, command_id, principal_id, workspace_id, method, intent_digest, phase, outcome, session_id, run_id, run_epoch, result_json, error_json, disposition, created_at, updated_at)
		SELECT namespace, 'd10-unbound', principal_id, workspace_id, method, intent_digest, phase, outcome, session_id, run_id, run_epoch, '', error_json, disposition, created_at, updated_at
		FROM host_command_receipts WHERE namespace=? AND command_id='d10-rejected'`, ns); err != nil {
		t.Fatal(err)
	}
	for _, sid := range []string{fx.childID, "sess_nonexistent_oracle_probe"} {
		if _, err := lookup(fullGate, 5, "d10-unbound", sid); hostapi.CodeOf(err) != hostapi.CodeNotFound {
			t.Fatalf("unbound D-10 lookup sid=%q: want CodeNotFound, got %v", sid, err)
		}
	}

	// 6. Simultaneous mid-flight grant revocation + fenced parent: revocation (CodePermissionDenied)
	// must win over fence (CodeNotFound) for both real and fake SessionIDs inside durableLookupReceipt.
	if _, err := fx.peer.RevokeSession(ctx, fx.parentID, "r3-receipt-fence"); err != nil {
		t.Fatal(err)
	}
	for _, sid := range []string{fx.childID, "sess_nonexistent_oracle_probe"} {
		revokedGate := NewGrantGate(hostapi.SupportedCapabilities(), nil)
		cc := &CallContext{
			ClientID: "owner", Principal: Principal{Name: "owner"}, Gate: revokedGate,
			HostAPIMinor: 5, TransportKind: hostapi.TransportDaemon, WireProtocol: hostapi.WireProtocolVersion,
			HandshakeNamespace: ns, WorkspaceContinuity: fx.ccStore, StrictGrantErrors: true,
			ObservedGeneration: func(uint64) { revokedGate.SetGrants([]string{}) },
		}
		err := fx.f.CallWithReceiptWriter(ctx, cc, hostapi.MethodCommandReceipt, mustJSON(t, hostapi.ReceiptRequest{
			Scope:            hostapi.Scope{WorkspaceID: fx.workspace, SessionID: sid},
			CommandNamespace: ns,
			CommandID:        "d10-rejected",
		}), func(json.RawMessage, *hostapi.CommandReceipt) error { return nil })
		if hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
			t.Fatalf("revoked+fenced lookup sid=%q: want CodePermissionDenied, got %v", sid, err)
		}
	}
	// With valid grant on fenced parent, both real and fake SessionIDs return CodeNotFound.
	for _, sid := range []string{fx.childID, "sess_nonexistent_oracle_probe"} {
		if _, err := lookup(fullGate, 5, "d10-rejected", sid); hostapi.CodeOf(err) != hostapi.CodeNotFound {
			t.Fatalf("authorized+fenced lookup sid=%q: want CodeNotFound, got %v", sid, err)
		}
	}
}

// SUBWP1-NEON-20: Corrupt hub_commands records and DB errors in Host D-10 paths
// (recovery.child.effects, recovery.child.decision, recovery.child.inspect) must
// return CodeInternal instead of CodeInvalidArgument or {state:"unknown"}.
func TestP3CR3HostCorruptHubCommandsReturnInternal(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	fx := newR3ChildFixture(t, 2)

	// Seed an interrupted child with an admitted-then-unknown execution.
	if _, err := fx.db.ExecContext(ctx, `UPDATE sessions SET status='running', final=NULL WHERE id=? AND status='completed'`, fx.childID); err != nil {
		t.Fatal(err)
	}
	var runID string
	var runEpoch int64
	if err := fx.db.QueryRowContext(ctx, `SELECT current_run_id, run_epoch FROM sessions WHERE id=?`, fx.childID).Scan(&runID, &runEpoch); err != nil {
		t.Fatal(err)
	}
	var reqID string
	if err := fx.db.QueryRowContext(ctx, `SELECT request_id FROM request_envelopes WHERE session_id=? ORDER BY rowid DESC LIMIT 1`, fx.childID).Scan(&reqID); err != nil {
		t.Fatal(err)
	}
	if err := fx.peer.AdmitExecution(ctx, session.ExecutionAdmission{
		ExecutionID:    "exec-r3-corrupt",
		SessionID:      fx.childID,
		RunID:          runID,
		RequestID:      reqID,
		ToolCallID:     "tc-r3-corrupt",
		ToolName:       "write",
		ArgsDigest:     "sha256:" + strings.Repeat("b", 64),
		PreUnavailable: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.peer.ReconcileNativeChild(ctx, fx.parentID, fx.childID); err != nil {
		t.Fatal(err)
	}
	sub, err := fx.eng.NativeChildSubject(ctx, fx.parentID, fx.childID)
	if err != nil || sub.Status != "interrupted" {
		t.Fatalf("interrupted subject: %+v %v", sub, err)
	}

	gate := NewGrantGate(hostapi.SupportedCapabilities(), nil)
	ns := fx.newNS(t, ctx, "owner")
	scope := hostapi.Scope{WorkspaceID: fx.workspace, SessionID: fx.childID}
	incarnation := fx.eng.StateInfo().DBIncarnation

	// 1. Run one valid inspect command so we have a real bound inspect receipt.
	inspectReq := hostapi.RecoveryChildInspectRequest{
		Scope:           scope,
		ParentID:        fx.parentID,
		RunID:           sub.RunID,
		RunEpoch:        strconv.FormatInt(sub.RunEpoch, 10),
		SubjectRevision: sub.Revision,
		ExecutionID:     "exec-r3-corrupt",
	}
	if out, _, err := fx.call(t, ctx, gate, 5, "owner", ns, "inspect-valid", hostapi.MethodRecoveryChildInspect, inspectReq); err != nil {
		t.Fatalf("valid inspect failed: out=%s err=%v", out, err)
	}
	validRec, err := fx.eng.GetHostReceipt(ctx, ns, "inspect-valid", "owner", fx.workspace)
	if err != nil {
		t.Fatal(err)
	}

	// 2. Control: genuine missing hub_commands row (ErrNotFound) still returns {state:"unknown"}, nil.
	if _, err := fx.db.ExecContext(ctx, `INSERT INTO host_command_receipts
		(namespace, command_id, principal_id, workspace_id, method, intent_digest, phase, outcome, session_id, run_id, run_epoch, result_json, error_json, disposition, created_at, updated_at)
		SELECT namespace, 'inspect-missing', principal_id, workspace_id, method, intent_digest, phase, outcome, session_id, run_id, run_epoch, result_json, error_json, disposition, created_at, updated_at
		FROM host_command_receipts WHERE namespace=? AND command_id='inspect-valid'`, ns); err != nil {
		t.Fatal(err)
	}
	raw, _, err := fx.call(t, ctx, gate, 5, "owner", ns, "", hostapi.MethodRecoveryChildDecision, hostapi.RecoveryChildDecisionRequest{
		Scope:    scope,
		ParentID: fx.parentID,
		Command:  hostapi.RecoveryCommandRef{CommandNamespace: ns, CommandID: "inspect-missing"},
	})
	var dec hostapi.RecoveryChildDecisionResult
	if err != nil || json.Unmarshal(raw, &dec) != nil || dec.State != "unknown" {
		t.Fatalf("genuine missing inspection must return state=unknown: raw=%s dec=%+v err=%v", raw, dec, err)
	}

	// 3. Corrupt hub_commands row bound to a recovery.child.inspect receipt:
	// recovery.child.decision must return CodeInternal (never state=unknown).
	if _, err := fx.db.ExecContext(ctx, `INSERT INTO host_command_receipts
		(namespace, command_id, principal_id, workspace_id, method, intent_digest, phase, outcome, session_id, run_id, run_epoch, result_json, error_json, disposition, created_at, updated_at)
		SELECT namespace, 'inspect-corrupt-dec', principal_id, workspace_id, method, intent_digest, phase, outcome, session_id, run_id, run_epoch, result_json, error_json, disposition, created_at, updated_at
		FROM host_command_receipts WHERE namespace=? AND command_id='inspect-valid'`, ns); err != nil {
		t.Fatal(err)
	}
	corruptRec, err := fx.eng.GetHostReceipt(ctx, ns, "inspect-corrupt-dec", "owner", fx.workspace)
	if err != nil {
		t.Fatal(err)
	}
	corruptNative := session.NativeCommandID(corruptRec, incarnation)
	if _, err := fx.db.ExecContext(ctx, `INSERT INTO hub_commands
		(command_id, session_id, run_id, verb, result, created_at)
		VALUES (?, ?, ?, 'effect.inspect', ?, '2026-12-17T00:00:00Z')`,
		corruptNative, fx.childID, sub.RunID,
		`{"recordId":"insp-corrupt","commandId":"`+corruptNative+`","kind":"inspection","parentId":"wrong-parent","childId":"`+fx.childID+`","runId":"`+sub.RunID+`","runEpoch":`+strconv.FormatInt(sub.RunEpoch, 10)+`,"executionId":"exec-r3-corrupt","evidenceDigest":"bad-digest","observation":"recorded","createdAt":"2026-12-17T00:00:00Z"}`,
	); err != nil {
		t.Fatal(err)
	}
	if out, _, err := fx.call(t, ctx, gate, 5, "owner", ns, "", hostapi.MethodRecoveryChildDecision, hostapi.RecoveryChildDecisionRequest{
		Scope:    scope,
		ParentID: fx.parentID,
		Command:  hostapi.RecoveryCommandRef{CommandNamespace: ns, CommandID: "inspect-corrupt-dec"},
	}); hostapi.CodeOf(err) != hostapi.CodeInternal || len(out) != 0 {
		t.Fatalf("decision on corrupt hub_commands row: want CodeInternal, got out=%s err=%v", out, err)
	}

	// 4. recovery.child.effects must return CodeInternal when hub_commands contains
	// a corrupt inspection record for the execution.
	subAfterCorrupt, err := fx.eng.NativeChildSubject(ctx, fx.parentID, fx.childID)
	if err != nil {
		t.Fatal(err)
	}
	if out, _, err := fx.call(t, ctx, gate, 5, "owner", ns, "", hostapi.MethodRecoveryChildEffects, hostapi.RecoveryChildEffectsRequest{
		Scope:           scope,
		ParentID:        fx.parentID,
		RunID:           subAfterCorrupt.RunID,
		RunEpoch:        strconv.FormatInt(subAfterCorrupt.RunEpoch, 10),
		SubjectRevision: subAfterCorrupt.Revision,
	}); hostapi.CodeOf(err) != hostapi.CodeInternal || len(out) != 0 {
		t.Fatalf("effects on corrupt hub_commands row: want CodeInternal, got out=%s err=%v", out, err)
	}

	// 5. recovery.child.inspect colliding with a corrupt hub_commands row at its
	// derived NativeCommandID must preserve ErrStoredInspectionCorrupt (CodeInternal)
	// rather than misclassifying it as pre-effect ErrInvalid (CodeInvalidArgument/rejected).
	// On the durable mutation path, post-in-progress CodeInternal fails closed as
	// CodeOutcomeUnknown (disposition='outcome_unknown', never phase='rejected'),
	// and subsequent recovery.child.decision / recovery.child.inspections return CodeInternal.
	collideReq := hostapi.RecoveryChildInspectRequest{
		Scope:           scope,
		ParentID:        fx.parentID,
		RunID:           subAfterCorrupt.RunID,
		RunEpoch:        strconv.FormatInt(subAfterCorrupt.RunEpoch, 10),
		SubjectRevision: subAfterCorrupt.Revision,
		ExecutionID:     "exec-r3-corrupt",
	}
	collideCaps := p3Conjunction(hostapi.MethodRecoveryChildInspect)
	slices.Sort(collideCaps)
	collideCaps = slices.Compact(collideCaps)
	collideRec := validRec
	collideRec.CommandID = "inspect-corrupt-collide"
	collideRec.IntentDigest = canonicalIntentDigest(hostapi.MethodRecoveryChildInspect, mustJSON(t, collideReq), collideCaps)
	collideNative := session.NativeCommandID(collideRec, incarnation)
	if _, err := fx.db.ExecContext(ctx, `INSERT INTO hub_commands
		(command_id, session_id, run_id, verb, result, created_at)
		VALUES (?, ?, ?, 'effect.inspect', '{"evidenceDigest":""}', '2026-12-17T00:00:01Z')`,
		collideNative, fx.childID, sub.RunID,
	); err != nil {
		t.Fatal(err)
	}
	if out, _, err := fx.call(t, ctx, gate, 5, "owner", ns, "inspect-corrupt-collide", hostapi.MethodRecoveryChildInspect, collideReq); hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown || len(out) != 0 {
		t.Fatalf("inspect colliding with corrupt hub_commands row: want fail-closed CodeOutcomeUnknown (never CodeInvalidArgument), got out=%s err=%v", out, err)
	}
	collideRow, err := fx.eng.GetHostReceipt(ctx, ns, "inspect-corrupt-collide", "owner", fx.workspace)
	if err != nil || collideRow.Phase == session.HostReceiptRejected || collideRow.Disposition != session.HostDispositionOutcomeUnknown {
		t.Fatalf("corrupt inspect collision must not settle as rejected: row=%+v err=%v", collideRow, err)
	}
	if out, _, err := fx.call(t, ctx, gate, 5, "owner", ns, "", hostapi.MethodRecoveryChildDecision, hostapi.RecoveryChildDecisionRequest{
		Scope:    scope,
		ParentID: fx.parentID,
		Command:  hostapi.RecoveryCommandRef{CommandNamespace: ns, CommandID: "inspect-corrupt-collide"},
	}); hostapi.CodeOf(err) != hostapi.CodeInternal || len(out) != 0 {
		t.Fatalf("decision on collided corrupt hub_commands row: want CodeInternal, got out=%s err=%v", out, err)
	}
	if out, _, err := fx.call(t, ctx, gate, 5, "owner", ns, "", hostapi.MethodRecoveryChildInspections, hostapi.RecoveryChildInspectionsRequest{
		Scope:           scope,
		ParentID:        fx.parentID,
		RunID:           subAfterCorrupt.RunID,
		RunEpoch:        strconv.FormatInt(subAfterCorrupt.RunEpoch, 10),
		SubjectRevision: subAfterCorrupt.Revision,
	}); hostapi.CodeOf(err) != hostapi.CodeInternal || len(out) != 0 {
		t.Fatalf("inspections list on corrupt hub_commands row: want CodeInternal, got out=%s err=%v", out, err)
	}

	// 6. recovery.child.decision for authorize and recover must propagate DB errors
	// as CodeInternal instead of swallowing them into {state:"unknown"}.
	sub2, err := fx.eng.NativeChildSubject(ctx, fx.parentID, fx.childID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := fx.call(t, ctx, gate, 5, "owner", ns, "abandon-db-err", hostapi.MethodRecoveryChildRecover, hostapi.RecoveryChildRecoverRequest{
		Scope:           scope,
		ParentID:        fx.parentID,
		RunID:           sub2.RunID,
		RunEpoch:        strconv.FormatInt(sub2.RunEpoch, 10),
		SubjectRevision: sub2.Revision,
		Action:          "abandon",
	}); err != nil {
		t.Fatalf("seed abandon receipt: %v", err)
	}
	if _, err := fx.db.ExecContext(ctx, `INSERT INTO host_command_receipts
		(namespace, command_id, principal_id, workspace_id, method, intent_digest, phase, outcome, session_id, run_id, run_epoch, result_json, error_json, disposition, created_at, updated_at)
		SELECT namespace, 'auth-db-err', principal_id, workspace_id, ?, intent_digest, phase, outcome, session_id, run_id, run_epoch, result_json, error_json, disposition, created_at, updated_at
		FROM host_command_receipts WHERE namespace=? AND command_id='abandon-db-err'`, hostapi.MethodRecoveryChildAuthorize, ns); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.db.ExecContext(ctx, `DROP TABLE child_recovery_grants`); err != nil {
		t.Fatal(err)
	}
	if out, _, err := fx.call(t, ctx, gate, 5, "owner", ns, "", hostapi.MethodRecoveryChildDecision, hostapi.RecoveryChildDecisionRequest{
		Scope:    scope,
		ParentID: fx.parentID,
		Command:  hostapi.RecoveryCommandRef{CommandNamespace: ns, CommandID: "auth-db-err"},
	}); hostapi.CodeOf(err) != hostapi.CodeInternal || len(out) != 0 {
		t.Fatalf("authorize decision on DB error: want CodeInternal, got out=%s err=%v", out, err)
	}
	if _, err := fx.db.ExecContext(ctx, `DROP TABLE child_recovery_commands`); err != nil {
		t.Fatal(err)
	}
	if out, _, err := fx.call(t, ctx, gate, 5, "owner", ns, "", hostapi.MethodRecoveryChildDecision, hostapi.RecoveryChildDecisionRequest{
		Scope:    scope,
		ParentID: fx.parentID,
		Command:  hostapi.RecoveryCommandRef{CommandNamespace: ns, CommandID: "abandon-db-err"},
	}); hostapi.CodeOf(err) != hostapi.CodeInternal || len(out) != 0 {
		t.Fatalf("recover decision on DB error: want CodeInternal, got out=%s err=%v", out, err)
	}
}

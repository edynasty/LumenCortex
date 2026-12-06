//go:build darwin || linux

package daemon

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

func strPtr(s string) *string { return &s }
func boolPtr(b bool) *bool    { return &b }

func TestP3WP2MultiClientConvergenceAndUnifiedResourceRevisions(t *testing.T) {
	d, base, cliA := newTestDaemonWithConfig(t, nil)
	cliB := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var dialer net.Dialer
				return dialer.DialContext(ctx, "unix", d.Endpoint().SocketPath)
			},
			Proxy: nil,
		},
		Timeout: 10 * time.Second,
	}

	tokA := registerAdminClient(t, d, "client-a")
	tokB := registerAdminClient(t, d, "client-b")

	hsA, herr, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cliA, tokA, hostapi.MethodHandshake, hostapi.HandshakeRequest{
		ClientName: "client-a", ClientVersion: "1.0", HostAPI: hostapi.APIVersion,
	}, nil)
	if herr != nil {
		t.Fatalf("client-a handshake: %+v", herr)
	}
	hsB, herr, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cliB, tokB, hostapi.MethodHandshake, hostapi.HandshakeRequest{
		ClientName: "client-b", ClientVersion: "1.0", HostAPI: hostapi.APIVersion,
	}, nil)
	if herr != nil {
		t.Fatalf("client-b handshake: %+v", herr)
	}

	wsDir := makeWorkspaceDir(t, base, "ws-conv")
	openA, herr, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cliA, tokA, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: wsDir},
		&hostapi.IPCCommandMeta{CommandID: "open-a", CommandNamespace: hsA.CommandNamespace})
	if herr != nil {
		t.Fatalf("open-a: %+v", herr)
	}
	openB, herr, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cliB, tokB, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: wsDir},
		&hostapi.IPCCommandMeta{CommandID: "open-b", CommandNamespace: hsB.CommandNamespace})
	if herr != nil {
		t.Fatalf("open-b: %+v", herr)
	}
	wsID := openA.Workspace.WorkspaceID
	if openA.Workspace.ResourceRevision == "" || !strings.HasPrefix(openA.Workspace.ResourceRevision, "r1:") {
		t.Fatalf("expected opaque r1: workspace resourceRevision, got %q", openA.Workspace.ResourceRevision)
	}
	if openA.Workspace.ResourceRevision != openB.Workspace.ResourceRevision {
		t.Fatalf("workspace resourceRevision diverged between clients: %q vs %q", openA.Workspace.ResourceRevision, openB.Workspace.ResourceRevision)
	}

	descB, herr, _ := callDaemonRPC[hostapi.WorkspaceView](t, cliB, tokB, hostapi.MethodDescribeWorkspace,
		hostapi.DescribeWorkspaceRequest{Scope: hostapi.Scope{WorkspaceID: wsID}}, nil)
	if herr != nil || descB.ResourceRevision != openA.Workspace.ResourceRevision {
		t.Fatalf("workspace.describe revision mismatch: desc=%+v open=%q err=%+v", descB, openA.Workspace.ResourceRevision, herr)
	}

	// Client A creates a session.
	sessA, herr, _ := callDaemonRPC[hostapi.SessionView](t, cliA, tokA, hostapi.MethodCreateSession,
		hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Goal: "converge-me"},
		&hostapi.IPCCommandMeta{CommandID: "create-s1", CommandNamespace: hsA.CommandNamespace})
	if herr != nil {
		t.Fatalf("create session: %+v", herr)
	}
	if !strings.HasPrefix(sessA.ResourceRevision, "r1:") {
		t.Fatalf("expected r1: session resourceRevision, got %q", sessA.ResourceRevision)
	}

	// Build two independent hostclient.Reconciler instances (one per IPC client) backed by real IPC reads.
	makeClientReconciler := func(cli *http.Client, tok string) (*hostclient.Reconciler, *sync.Map) {
		applied := &sync.Map{}
		rec := hostclient.NewReconciler(
			func(_ context.Context, key hostclient.ResourceKey) (hostclient.RefreshResult, error) {
				switch key.Kind {
				case hostclient.ResourceWorkspace:
					v, he, _ := callDaemonRPC[hostapi.WorkspaceView](t, cli, tok, hostapi.MethodDescribeWorkspace,
						hostapi.DescribeWorkspaceRequest{Scope: hostapi.Scope{WorkspaceID: key.WorkspaceID}}, nil)
					if he != nil {
						return hostclient.RefreshResult{}, he
					}
					return hostclient.RefreshResult{ResourceRevision: v.ResourceRevision, Payload: v}, nil
				case hostclient.ResourceSession:
					v, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodGetSession,
						hostapi.GetSessionRequest{Scope: hostapi.Scope{WorkspaceID: key.WorkspaceID, SessionID: key.ID}}, nil)
					if he != nil {
						return hostclient.RefreshResult{}, he
					}
					return hostclient.RefreshResult{ResourceRevision: v.ResourceRevision, Payload: v}, nil
				case hostclient.ResourceRun:
					v, he, _ := callDaemonRPC[hostapi.RunView](t, cli, tok, hostapi.MethodGetExecution,
						hostapi.GetExecutionRequest{Scope: hostapi.Scope{WorkspaceID: key.WorkspaceID, SessionID: key.ID}}, nil)
					if he != nil {
						return hostclient.RefreshResult{}, he
					}
					return hostclient.RefreshResult{ResourceRevision: v.ResourceRevision, Payload: v}, nil
				case hostclient.ResourceTask:
					v, he, _ := callDaemonRPC[hostapi.TaskView](t, cli, tok, hostapi.MethodTaskView,
						hostapi.TaskViewRequest{Scope: hostapi.Scope{WorkspaceID: key.WorkspaceID, SessionID: key.ID}}, nil)
					if he != nil {
						return hostclient.RefreshResult{}, he
					}
					return hostclient.RefreshResult{ResourceRevision: v.ResourceRevision, Payload: v}, nil
				default:
					return hostclient.RefreshResult{}, nil
				}
			},
			func(_ context.Context, key hostclient.ResourceKey, res hostclient.RefreshResult, p *hostclient.Publication) error {
				return p.Commit(func() { applied.Store(key, res) })
			},
		)
		return rec, applied
	}

	recA, _ := makeClientReconciler(cliA, tokA)
	recB, _ := makeClientReconciler(cliB, tokB)
	ctx := context.Background()

	sessKey := hostclient.ResourceKey{WorkspaceID: wsID, Kind: hostclient.ResourceSession, ID: sessA.SessionID}
	runKey := hostclient.ResourceKey{WorkspaceID: wsID, Kind: hostclient.ResourceRun, ID: sessA.SessionID}
	taskKey := hostclient.ResourceKey{WorkspaceID: wsID, Kind: hostclient.ResourceTask, ID: sessA.SessionID}
	wsKey := hostclient.ResourceKey{WorkspaceID: wsID, Kind: hostclient.ResourceWorkspace, ID: wsID}

	for _, k := range []hostclient.ResourceKey{wsKey, sessKey, runKey, taskKey} {
		if err := recA.Refresh(ctx, k); err != nil {
			t.Fatalf("recA initial refresh %+v: %v", k, err)
		}
		if err := recB.Refresh(ctx, k); err != nil {
			t.Fatalf("recB initial refresh %+v: %v", k, err)
		}
		rA, _ := recA.LastRevision(k)
		rB, _ := recB.LastRevision(k)
		if rA == "" || hostclient.RevisionChanged(rA, rB) {
			t.Fatalf("initial convergence mismatch for %+v: A=%q B=%q", k, rA, rB)
		}
	}
	initialSessRev, _ := recB.LastRevision(sessKey)

	// Client A patches presentation (title + pinned) -> session resourceRevision MUST change and both clients converge.
	_, herr, _ = callDaemonRPC[hostapi.SessionPresentationPatched](t, cliA, tokA, hostapi.MethodPatchPresentation,
		hostapi.UpdateSessionUIRequest{
			Scope:  hostapi.Scope{WorkspaceID: wsID, SessionID: sessA.SessionID},
			Title:  strPtr("Updated By Client A"),
			Pinned: boolPtr(true),
		},
		&hostapi.IPCCommandMeta{CommandID: "patch-ui-1", CommandNamespace: hsA.CommandNamespace})
	if herr != nil {
		t.Fatalf("patch presentation: %+v", herr)
	}

	// Drive concurrent refresh bursts on Client B to verify single-flight convergence.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := recB.Refresh(ctx, sessKey); err != nil {
				t.Errorf("concurrent recB refresh: %v", err)
			}
		}()
	}
	wg.Wait()
	if err := recA.Refresh(ctx, sessKey); err != nil {
		t.Fatalf("recA refresh after patch: %v", err)
	}
	revAfterPatchA, _ := recA.LastRevision(sessKey)
	revAfterPatchB, _ := recB.LastRevision(sessKey)
	if !hostclient.RevisionChanged(initialSessRev, revAfterPatchB) {
		t.Fatalf("session resourceRevision did not change after presentation patch: %q", revAfterPatchB)
	}
	if hostclient.RevisionChanged(revAfterPatchA, revAfterPatchB) {
		t.Fatalf("clients diverged after presentation patch: A=%q B=%q", revAfterPatchA, revAfterPatchB)
	}

	// Client B subscribes to scoped stream before Client A starts a run.
	streamCtx, streamCancel := context.WithCancel(context.Background())
	defer streamCancel()
	pRaw, _ := json.Marshal(hostapi.SubscribeEventsScopedRequest{
		Scope: hostapi.Scope{WorkspaceID: wsID, SessionID: sessA.SessionID},
	})
	body, _ := json.Marshal(hostapi.IPCRequest{Params: pRaw})
	sReq, _ := http.NewRequestWithContext(streamCtx, http.MethodPost, "http://"+ExpectedIPCHost+"/host/v1/stream/"+hostapi.MethodSubscribeEventsScoped, bytes.NewReader(body))
	sReq.Host = ExpectedIPCHost
	sReq.Header.Set("Content-Type", "application/json")
	sReq.Header.Set("Authorization", "Bearer "+tokB)
	sReq.Header.Set(hostapi.IPCHostAPIVersionHeader, hostapi.APIVersion)
	sResp, err := cliB.Do(sReq)
	if err != nil || sResp.StatusCode != http.StatusOK {
		t.Fatalf("client-b stream open failed: resp=%+v err=%v", sResp, err)
	}
	defer sResp.Body.Close()

	// Start a run via Client A and wait until it settles.
	_, herr, _ = callDaemonRPC[hostapi.CommandReceipt](t, cliA, tokA, hostapi.MethodStartIntent,
		hostapi.StartIntentRequest{
			CommandNamespace: hsA.CommandNamespace,
			CommandID:        "start-conv-1",
			Scope:            hostapi.Scope{WorkspaceID: wsID, SessionID: sessA.SessionID},
			Input:            "say hello",
			Mode:             hostapi.ModeNonInteractive,
			Policy:           hostapi.PolicyReadOnly,
		},
		&hostapi.IPCCommandMeta{CommandID: "start-conv-1", CommandNamespace: hsA.CommandNamespace})
	if herr != nil {
		t.Fatalf("start intent: %+v", herr)
	}

	// Verify Client B receives a durable streamed event with a non-empty r1: resourceRevision.
	durableEventRevCh := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(sResp.Body)
		for sc.Scan() {
			var item hostapi.ScopedStreamItem
			if json.Unmarshal(sc.Bytes(), &item) == nil && item.Kind == hostapi.StreamEvent && item.Event != nil &&
				item.Event.Reliability == hostapi.ReliabilityDurable && item.Event.ResourceRevision != "" {
				durableEventRevCh <- item.Event.ResourceRevision
				return
			}
		}
	}()
	select {
	case evRev := <-durableEventRevCh:
		if !strings.HasPrefix(evRev, "r1:") {
			t.Fatalf("unexpected durable event resourceRevision: %q", evRev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for durable streamed event with resourceRevision")
	}
	streamCancel()

	// Wait for run completion, then simulate a stream gap + cursor reset on Client B and assert full convergence.
	deadline := time.Now().Add(5 * time.Second)
	for {
		rv, rerr, _ := callDaemonRPC[hostapi.RunView](t, cliA, tokA, hostapi.MethodGetExecution,
			hostapi.GetExecutionRequest{Scope: hostapi.Scope{WorkspaceID: wsID, SessionID: sessA.SessionID}}, nil)
		if rerr != nil {
			t.Fatalf("execution.get: %+v", rerr)
		}
		if !rv.ActiveHere && rv.Status != hostapi.SessionRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("run did not settle: %+v", rv)
		}
		time.Sleep(20 * time.Millisecond)
	}

	if err := recB.HandleStreamGap(ctx, sessKey); err != nil {
		t.Fatalf("recB HandleStreamGap: %v", err)
	}
	if err := recB.HandleCursorReset(ctx, runKey, hostapi.CursorResetRetention); err != nil {
		t.Fatalf("recB HandleCursorReset: %v", err)
	}
	if recB.Health().Degraded {
		t.Fatalf("recB remained degraded after recovery: %+v", recB.Health())
	}
	for _, k := range []hostclient.ResourceKey{wsKey, sessKey, runKey, taskKey} {
		if err := recA.Refresh(ctx, k); err != nil {
			t.Fatalf("recA final refresh %+v: %v", k, err)
		}
		if err := recB.Refresh(ctx, k); err != nil {
			t.Fatalf("recB final refresh %+v: %v", k, err)
		}
		rA, _ := recA.LastRevision(k)
		rB, _ := recB.LastRevision(k)
		if !strings.HasPrefix(rA, "r1:") || hostclient.RevisionChanged(rA, rB) {
			t.Fatalf("final convergence mismatch for %+v: A=%q B=%q", k, rA, rB)
		}
	}
}

func TestP3WP2ResourceRevisionWireProjectionV10ToV13(t *testing.T) {
	d, base, cli := newTestDaemonWithConfig(t, nil)
	tok := registerAdminClient(t, d, "proj-client")

	hs14, herr, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake, hostapi.HandshakeRequest{
		ClientName: "proj-client", ClientVersion: "1.0", HostAPI: "1.4",
	}, nil)
	if herr != nil {
		t.Fatalf("1.4 handshake: %+v", herr)
	}
	wsDir := makeWorkspaceDir(t, base, "ws-proj")
	open14, herr, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: wsDir},
		&hostapi.IPCCommandMeta{CommandID: "proj-open", CommandNamespace: hs14.CommandNamespace})
	if herr != nil {
		t.Fatalf("open ws: %+v", herr)
	}
	wsID := open14.Workspace.WorkspaceID

	sess, herr, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession,
		hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID}, Goal: "projection-check"},
		&hostapi.IPCCommandMeta{CommandID: "proj-sess", CommandNamespace: hs14.CommandNamespace})
	if herr != nil {
		t.Fatalf("create session: %+v", herr)
	}
	_, herr, _ = callDaemonRPC[hostapi.CommandReceipt](t, cli, tok, hostapi.MethodStartIntent,
		hostapi.StartIntentRequest{
			CommandNamespace: hs14.CommandNamespace,
			CommandID:        "proj-run",
			Scope:            hostapi.Scope{WorkspaceID: wsID, SessionID: sess.SessionID},
			Input:            "ping",
			Mode:             hostapi.ModeNonInteractive,
			Policy:           hostapi.PolicyReadOnly,
		},
		&hostapi.IPCCommandMeta{CommandID: "proj-run", CommandNamespace: hs14.CommandNamespace})
	if herr != nil {
		t.Fatalf("start run: %+v", herr)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		rv, _, _ := callDaemonRPC[hostapi.RunView](t, cli, tok, hostapi.MethodGetExecution,
			hostapi.GetExecutionRequest{Scope: hostapi.Scope{WorkspaceID: wsID, SessionID: sess.SessionID}}, nil)
		if !rv.ActiveHere && rv.Status != hostapi.SessionRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("run did not finish")
		}
		time.Sleep(20 * time.Millisecond)
	}

	checks := []struct {
		method string
		params any
	}{
		{hostapi.MethodWorkspaceList, hostapi.WorkspaceListRequest{}},
		{hostapi.MethodDescribeWorkspace, hostapi.DescribeWorkspaceRequest{Scope: hostapi.Scope{WorkspaceID: wsID}}},
		{hostapi.MethodGetSession, hostapi.GetSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID, SessionID: sess.SessionID}}},
		{hostapi.MethodListSessions, hostapi.ListSessionsRequest{Scope: hostapi.Scope{WorkspaceID: wsID}}},
		{hostapi.MethodGetSessionRow, hostapi.GetSessionRequest{Scope: hostapi.Scope{WorkspaceID: wsID, SessionID: sess.SessionID}}},
		{hostapi.MethodListSessionRows, hostapi.ListSessionsRequest{Scope: hostapi.Scope{WorkspaceID: wsID}}},
		{hostapi.MethodGetExecution, hostapi.GetExecutionRequest{Scope: hostapi.Scope{WorkspaceID: wsID, SessionID: sess.SessionID}}},
		{hostapi.MethodTaskView, hostapi.TaskViewRequest{Scope: hostapi.Scope{WorkspaceID: wsID, SessionID: sess.SessionID}}},
		{hostapi.MethodEventsHistory, hostapi.EventsHistoryRequest{Scope: hostapi.Scope{WorkspaceID: wsID, SessionID: sess.SessionID}}},
	}

	for _, tc := range checks {
		raw14, err14, st14 := callDaemonRPCRawVersion(t, cli, tok, "1.4", tc.method, tc.params, nil)
		if err14 != nil || st14 != http.StatusOK {
			t.Fatalf("1.4 %s failed: status=%d err=%+v", tc.method, st14, err14)
		}
		if !bytes.Contains(raw14, []byte(`"resourceRevision":"r1:`)) {
			t.Fatalf("1.4 %s missing r1: resourceRevision: %s", tc.method, raw14)
		}

		raw13, err13, st13 := callDaemonRPCRawVersion(t, cli, tok, "1.3", tc.method, tc.params, nil)
		if err13 != nil || st13 != http.StatusOK {
			t.Fatalf("1.3 %s failed: status=%d err=%+v", tc.method, st13, err13)
		}
		if bytes.Contains(raw13, []byte(`"resourceRevision"`)) {
			t.Fatalf("1.3 %s leaked v1.4 resourceRevision field: %s", tc.method, raw13)
		}
	}
}

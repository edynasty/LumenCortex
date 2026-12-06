//go:build darwin || linux

package daemon

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

func TestP3WP3CrossEngineDirectStorePeriodicAndTriggeredRevalidation(t *testing.T) {
	d, base, cli := newTestDaemonWithConfig(t, nil)
	tok := registerAdminClient(t, d, "reval-client")

	hs, herr, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, tok, hostapi.MethodHandshake, hostapi.HandshakeRequest{
		ClientName: "reval-client", ClientVersion: "1.0", HostAPI: hostapi.APIVersion,
	}, nil)
	if herr != nil {
		t.Fatalf("handshake: %+v", herr)
	}
	wsDir := makeWorkspaceDir(t, base, "ws-cross-engine")
	openView, herr, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, tok, hostapi.MethodWorkspaceOpen,
		hostapi.WorkspaceOpenRequest{Path: wsDir},
		&hostapi.IPCCommandMeta{CommandID: "open-ce", CommandNamespace: hs.CommandNamespace})
	if herr != nil {
		t.Fatalf("open ws: %+v", herr)
	}
	wsID := openView.Workspace.WorkspaceID

	// Open a GENUINE second Core Engine + RunSupervisor directly against the exact same canonical
	// workspace SQLite store. Writes through foreignEng / foreignSup bypass the daemon completely
	// and emit ZERO notifications on the daemon's local eventBus (HP-11, HP-G07/08).
	bp := &blockingProvider{started: make(chan struct{}), release: make(chan struct{})}
	foreignEng, err := runtime.Open(runtime.Options{
		Workspace:       wsDir,
		ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) { return bp, nil },
		DeferScheduler:  true,
	})
	if err != nil {
		t.Fatalf("open foreign engine: %v", err)
	}
	defer foreignEng.Close()
	foreignSup, err := runtime.NewRunSupervisor(foreignEng)
	if err != nil {
		t.Fatalf("new foreign supervisor: %v", err)
	}
	defer foreignSup.Close()

	// Client-side authoritative state maintained solely via Reconciler + periodic/triggered Revalidator.
	var (
		stateMu       sync.Mutex
		sessions      = map[string]hostapi.SessionView{}
		runs          = map[string]hostapi.RunView{}
		membership    = map[string]string{}
		observedDiffs []hostclient.MembershipDiff
		authHalted    atomic.Int32
	)

	rec := hostclient.NewReconciler(
		func(_ context.Context, key hostclient.ResourceKey) (hostclient.RefreshResult, error) {
			switch key.Kind {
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
			default:
				return hostclient.RefreshResult{}, nil
			}
		},
		func(_ context.Context, key hostclient.ResourceKey, res hostclient.RefreshResult, p *hostclient.Publication) error {
			return p.Commit(func() {
				stateMu.Lock()
				defer stateMu.Unlock()
				switch key.Kind {
				case hostclient.ResourceSession:
					if v, ok := res.Payload.(hostapi.SessionView); ok {
						sessions[key.ID] = v
					}
				case hostclient.ResourceRun:
					if v, ok := res.Payload.(hostapi.RunView); ok {
						runs[key.ID] = v
					}
				}
			})
		},
	)

	revalidator := hostclient.NewRevalidator(hostclient.RevalidatorConfig{
		Interval:             60 * time.Millisecond, // fast cadence for deterministic E2E test
		MaxWatchedPerCycle:   16,
		MaxListPagesPerCycle: 1, // force continuation across cycles with the foreign rows below
		Reconciler:           rec,
		ListMembership: func(_ context.Context, targetWS, token string) (hostclient.MembershipSnapshot, error) {
			page, he, _ := callDaemonRPC[hostapi.SessionPage](t, cli, tok, hostapi.MethodListSessions,
				hostapi.ListSessionsRequest{Scope: hostapi.Scope{WorkspaceID: targetWS}, Limit: 1, PageToken: token}, nil)
			if he != nil {
				return hostclient.MembershipSnapshot{}, he
			}
			revs := make(map[string]string, len(page.Sessions))
			for _, s := range page.Sessions {
				revs[s.SessionID] = s.ResourceRevision
			}
			return hostclient.MembershipSnapshot{Revisions: revs, NextPageToken: page.NextPageToken}, nil
		},
		// One-row pages are separate reads, so a session missing from the scan is removed only
		// on proof. session.get cannot prove absence (Core answers PERMISSION_DENIED for a fenced
		// session, deleted or still listed); one complete list page is one consistent read.
		ConfirmMembership: func(_ context.Context, targetWS string, ids []string) (hostclient.MembershipConfirmation, error) {
			page, he, _ := callDaemonRPC[hostapi.SessionPage](t, cli, tok, hostapi.MethodListSessions,
				hostapi.ListSessionsRequest{Scope: hostapi.Scope{WorkspaceID: targetWS}, Limit: 50}, nil)
			if he != nil {
				return hostclient.MembershipConfirmation{}, he
			}
			if page.NextPageToken != "" {
				return hostclient.MembershipConfirmation{}, nil // not a snapshot: proves nothing
			}
			listed := make(map[string]string, len(page.Sessions))
			for _, s := range page.Sessions {
				listed[s.SessionID] = s.ResourceRevision
			}
			out := hostclient.MembershipConfirmation{Present: map[string]string{}}
			for _, id := range ids {
				if rev, ok := listed[id]; ok {
					out.Present[id] = rev
				} else {
					out.Absent = append(out.Absent, id)
				}
			}
			return out, nil
		},
		OnMembershipDiff: func(_ context.Context, _ string, diff hostclient.MembershipDiff, snap hostclient.MembershipSnapshot, p *hostclient.Publication) error {
			return p.Commit(func() {
				stateMu.Lock()
				observedDiffs = append(observedDiffs, diff)
				membership = snap.Revisions
				stateMu.Unlock()
			})
		},
		OnAuthError: func(_ error) {
			authHalted.Add(1)
		},
	})

	revalidator.WatchWorkspace(wsID)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for range 3 {
		if _, err := foreignEng.NewSession(ctx, runtime.SessionOptions{Goal: "membership filler"}); err != nil {
			t.Fatal(err)
		}
	}
	revalidator.Start(ctx)
	defer revalidator.Stop()

	waitUntil := func(desc string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			if cond() {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s (stats=%+v)", desc, revalidator.Stats())
			}
			time.Sleep(15 * time.Millisecond)
		}
	}

	// 1. Foreign Engine creates a brand-new session directly in SQLite (zero daemon bus events).
	foreignSess, err := foreignEng.NewSession(ctx, runtime.SessionOptions{Goal: "written-by-second-engine"})
	if err != nil {
		t.Fatalf("foreign NewSession: %v", err)
	}
	waitUntil("periodic revalidation to discover foreign-created session", func() bool {
		stateMu.Lock()
		defer stateMu.Unlock()
		return membership[foreignSess.ID] != ""
	})

	// Watch the newly discovered session & its run state.
	sessKey := hostclient.ResourceKey{WorkspaceID: wsID, Kind: hostclient.ResourceSession, ID: foreignSess.ID}
	runKey := hostclient.ResourceKey{WorkspaceID: wsID, Kind: hostclient.ResourceRun, ID: foreignSess.ID}
	revalidator.Watch(sessKey)
	revalidator.Watch(runKey)

	waitUntil("watched session initial convergence", func() bool {
		stateMu.Lock()
		defer stateMu.Unlock()
		return sessions[foreignSess.ID].Goal == "written-by-second-engine"
	})
	revBeforePatch, _ := rec.LastRevision(sessKey)

	// 2. Foreign Engine updates presentation directly in SQLite + TriggerRefocus() converges immediately.
	if err := foreignEng.PatchHostPresentation(ctx, foreignSess.ID, strPtr("Renamed By Foreign Engine"), boolPtr(true), nil); err != nil {
		t.Fatalf("foreign PatchHostPresentation: %v", err)
	}
	revalidator.TriggerRefocus()
	waitUntil("refocus revalidation to converge foreign presentation update", func() bool {
		stateMu.Lock()
		defer stateMu.Unlock()
		s := sessions[foreignSess.ID]
		return s.Title == "Renamed By Foreign Engine" && s.Pinned
	})
	revAfterPatch, _ := rec.LastRevision(sessKey)
	if !hostclient.RevisionChanged(revBeforePatch, revAfterPatch) {
		t.Fatalf("session resourceRevision did not change across cross-engine presentation update: %q", revAfterPatch)
	}

	// 3. Foreign Engine starts a live blocking Run holding the OS runlock -> TriggerReconnect() converges
	//    watched RunView to Status=running, ActiveHere=false, Owner="foreign" (HP-G07/08).
	if _, err := foreignSup.Start(ctx, foreignSess.ID, runtime.AgentOptions{
		Input:  "foreign-live-work",
		Policy: "read-only",
	}); err != nil {
		t.Fatalf("foreign Start: %v", err)
	}
	select {
	case <-bp.started:
	case <-time.After(5 * time.Second):
		t.Fatal("foreign run did not enter provider")
	}
	revalidator.TriggerReconnect()
	waitUntil("reconnect revalidation to observe foreign-owner live run", func() bool {
		stateMu.Lock()
		defer stateMu.Unlock()
		r := runs[foreignSess.ID]
		return r.Status == hostapi.SessionRunning && !r.ActiveHere && r.Owner == hostapi.RunOwnerForeign
	})
	runningRev, _ := rec.LastRevision(runKey)

	// Release the foreign run and verify periodic revalidation converges back to non-running.
	close(bp.release)
	waitUntil("periodic revalidation to observe foreign run completion", func() bool {
		stateMu.Lock()
		defer stateMu.Unlock()
		r := runs[foreignSess.ID]
		return r.Status != hostapi.SessionRunning && r.Owner == ""
	})
	doneRev, _ := rec.LastRevision(runKey)
	if !hostclient.RevisionChanged(runningRev, doneRev) {
		t.Fatalf("run resourceRevision did not change after foreign run finished: %q", doneRev)
	}

	// 4. Foreign Engine deletes a second session directly in SQLite -> MembershipDiff.Removed catches it.
	tempSess, err := foreignEng.NewSession(ctx, runtime.SessionOptions{Goal: "to-be-deleted"})
	if err != nil {
		t.Fatalf("foreign NewSession temp: %v", err)
	}
	waitUntil("membership to include temp session", func() bool {
		stateMu.Lock()
		defer stateMu.Unlock()
		return membership[tempSess.ID] != ""
	})
	if _, err := foreignEng.DeleteSession(ctx, tempSess.ID, runtime.WorktreeCleanup{}); err != nil {
		t.Fatalf("foreign DeleteSession: %v", err)
	}
	revalidator.TriggerRefocus()
	waitUntil("membership diff to record foreign session removal", func() bool {
		stateMu.Lock()
		defer stateMu.Unlock()
		for _, diff := range observedDiffs {
			if slices.Contains(diff.Removed, tempSess.ID) {
				return true
			}
		}
		return false
	})

	// 5. Revoking the client's token halts the revalidator cleanly on NOT_AUTHENTICATED without leaking goroutines.
	if err := d.Clients().Revoke("reval-client"); err != nil {
		t.Fatalf("revoke client: %v", err)
	}
	revalidator.TriggerReconnect()
	waitUntil("revalidator to halt cleanly on token revocation", func() bool {
		return revalidator.Stats().AuthHalted && authHalted.Load() == 1
	})
}

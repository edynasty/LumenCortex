package hostclient

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestRevalidatorBudgetedRoundRobinAndMembershipDiff(t *testing.T) {
	var (
		mu       sync.Mutex
		checked  = map[string]int{}
		memState = map[string]string{"s1": "r1:a", "s2": "r1:b"}
		diffs    []MembershipDiff
	)

	rec := NewReconciler(
		func(_ context.Context, key ResourceKey) (RefreshResult, error) {
			mu.Lock()
			checked[key.ID]++
			mu.Unlock()
			return RefreshResult{ResourceRevision: "r1:ok"}, nil
		},
		nil,
	)

	rev := NewRevalidator(RevalidatorConfig{
		Interval:             time.Hour, // driven synchronously here
		MaxWatchedPerCycle:   2,
		MaxListPagesPerCycle: 2,
		Reconciler:           rec,
		ListMembership: func(_ context.Context, _, _ string) (MembershipSnapshot, error) {
			mu.Lock()
			defer mu.Unlock()
			cp := make(map[string]string, len(memState))
			for k, v := range memState {
				cp[k] = v
			}
			return MembershipSnapshot{Revisions: cp}, nil
		},
		OnMembershipDiff: func(_ context.Context, _ string, diff MembershipDiff, _ MembershipSnapshot, p *Publication) error {
			return p.Commit(func() {
				mu.Lock()
				diffs = append(diffs, diff)
				mu.Unlock()
			})
		},
	})

	for i := 1; i <= 5; i++ {
		rev.Watch(ResourceKey{WorkspaceID: "ws-1", Kind: ResourceSession, ID: fmt.Sprintf("s%d", i)})
	}
	rev.WatchWorkspace("ws-1")

	// Cycle 1: probes only 2 watched resources (budgeted), captures initial membership [s1, s2].
	st1, err := rev.RevalidateNow(context.Background())
	if err != nil || st1.WatchedChecked != 2 {
		t.Fatalf("cycle 1 stats=%+v err=%v, want WatchedChecked=2", st1, err)
	}

	// Mutate membership: s1 changed, s2 removed, s3 added.
	mu.Lock()
	memState = map[string]string{"s1": "r1:a2", "s3": "r1:c"}
	mu.Unlock()

	// Cycle 2 + Cycle 3: round-robin visits all 5 watched keys within 3 cycles (2+2+2=6 checks).
	if _, err := rev.RevalidateNow(context.Background()); err != nil {
		t.Fatalf("cycle 2: %v", err)
	}
	if _, err := rev.RevalidateNow(context.Background()); err != nil {
		t.Fatalf("cycle 3: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	for i := 1; i <= 5; i++ {
		id := fmt.Sprintf("s%d", i)
		if checked[id] == 0 {
			t.Fatalf("round-robin missed watched key %s: %+v", id, checked)
		}
	}
	if len(diffs) != 2 {
		t.Fatalf("expected 2 membership diffs (initial + mutation), got %+v", diffs)
	}
	d := diffs[1]
	if len(d.Added) != 1 || d.Added[0] != "s3" || len(d.Removed) != 1 || d.Removed[0] != "s2" || len(d.Changed) != 1 || d.Changed[0] != "s1" {
		t.Fatalf("unexpected membership diff: %+v", d)
	}
}

func TestRevalidatorTriggerReconnectRefocusAndAuthHalt(t *testing.T) {
	var (
		failAuth atomic.Bool
		authSeen atomic.Int32
	)
	rec := NewReconciler(
		func(_ context.Context, _ ResourceKey) (RefreshResult, error) {
			if failAuth.Load() {
				return RefreshResult{}, hostapi.NewError(hostapi.CodePermissionDenied, "revoked")
			}
			return RefreshResult{ResourceRevision: "r1:ok"}, nil
		},
		nil,
	)

	rev := NewRevalidator(RevalidatorConfig{
		Interval:   50 * time.Millisecond,
		Reconciler: rec,
		OnAuthError: func(_ error) {
			authSeen.Add(1)
		},
	})
	rev.Watch(ResourceKey{WorkspaceID: "ws-1", Kind: ResourceSession, ID: "s1"})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rev.Start(ctx)
	defer rev.Stop()

	rev.TriggerReconnect()
	rev.TriggerRefocus()

	deadline := time.Now().Add(3 * time.Second)
	for {
		if rev.Stats().Cycles >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("revalidator did not run triggered cycle: %+v", rev.Stats())
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Simulate auth revocation: background loop must halt cleanly and invoke OnAuthError once.
	failAuth.Store(true)
	rev.TriggerRefocus()

	haltDeadline := time.Now().Add(3 * time.Second)
	for {
		if rev.Stats().AuthHalted && authSeen.Load() == 1 {
			break
		}
		if time.Now().After(haltDeadline) {
			t.Fatalf("revalidator did not halt on PERMISSION_DENIED: stats=%+v authSeen=%d", rev.Stats(), authSeen.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestP3CPD03StitchedRetentionCapacity(t *testing.T) {
	for _, capacity := range []int{3, 4} {
		t.Run(fmt.Sprint(capacity), func(t *testing.T) {
			ctx := context.Background()
			callbacks := 0
			v := NewRevalidator(RevalidatorConfig{
				MaxMembershipEntries: capacity,
				ListMembership: func(_ context.Context, _, token string) (MembershipSnapshot, error) {
					if token == "" {
						return MembershipSnapshot{
							Revisions:     map[string]string{"seen": "r", "new": "r"},
							NextPageToken: "page-two",
						}, nil
					}
					return MembershipSnapshot{Revisions: map[string]string{"newer": "r"}}, nil
				},
				OnMembershipDiff: func(_ context.Context, _ string, diff MembershipDiff, snapshot MembershipSnapshot, p *Publication) error {
					if len(diff.Removed) != 0 || len(snapshot.Revisions) != 4 {
						t.Fatalf("retention silently lost a row: %+v %+v", diff, snapshot)
					}
					return p.Commit(func() { callbacks++ })
				},
			})
			defer v.Stop()
			v.WatchWorkspace("w")
			w := v.workspaces["w"]
			w.applied = map[string]string{"seen": "r", "missing": "old"}
			w.held = map[string]struct{}{"missing": {}}
			gen := v.generation.currentView()
			if finished, published, err := v.scanPage(ctx, gen, w, "w"); finished || published || err != nil {
				t.Fatalf("partial page: finished=%v published=%v err=%v", finished, published, err)
			}
			finished, published, err := v.scanPage(ctx, gen, w, "w")
			if capacity == 3 {
				if !finished || published || hostapi.CodeOf(err) != hostapi.CodeCapacityExceeded ||
					callbacks != 0 || len(w.applied) != 2 || w.applied["seen"] != "r" || w.applied["missing"] != "old" ||
					len(w.held) != 1 || len(w.partial) != 0 || w.next != "" {
					t.Fatalf("overflow did not discard only the unfinished candidate: finished=%v published=%v err=%v watch=%+v calls=%d",
						finished, published, err, w, callbacks)
				}
				if _, held := w.held["missing"]; !held {
					t.Fatal("overflow evicted a held identity")
				}
			} else if !finished || !published || err != nil || callbacks != 1 || len(w.applied) != 4 ||
				w.applied["missing"] != "old" || len(w.held) != 1 {
				t.Fatalf("exact cap: finished=%v published=%v err=%v watch=%+v calls=%d", finished, published, err, w, callbacks)
			}
		})
	}
}

type pd03ReplyTransport struct {
	hostapi.Transport
	reply hostapi.SessionMembershipConfirmResponse
	calls int
}

func (t *pd03ReplyTransport) Call(_ context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
	if method != hostapi.MethodSessionConfirmMembership {
		return nil, fmt.Errorf("unexpected dispatch: %s", method)
	}
	var req hostapi.SessionMembershipConfirmRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	t.calls++
	return json.Marshal(t.reply)
}

func TestP3CPD03AdapterRejectsWholeMalformedBatch(t *testing.T) {
	ctx := context.Background()
	tr := &pd03ReplyTransport{}
	good := []hostapi.SessionMembershipEntry{
		{SessionID: "a", Status: hostapi.MembershipPresent, ResourceRevision: "r1:a"},
		{SessionID: "b", Status: hostapi.MembershipAbsent},
		{SessionID: "c", Status: hostapi.MembershipFenced},
		{SessionID: "d", Status: hostapi.MembershipUnknown},
	}
	caps := []hostapi.CapabilityStatus{
		{Name: hostapi.CapSessionsConfirmMembership, Supported: true, Available: true, Permitted: true},
		{Name: hostapi.CapSessionsRead, Supported: true, Available: true, Permitted: true},
	}
	client := &Client{t: tr, handshake: hostapi.HandshakeResponse{
		HostAPI: "1.5", Workspace: hostapi.WorkspaceView{WorkspaceID: "observed-workspace"}, Capabilities: caps,
	}}
	adapter := NewConfirmMembershipAdapter(client)
	if adapter == nil {
		t.Fatal("missing adapter for an attached 1.5 route")
	}
	ids := []string{"a", "b", "c", "d"}
	tr.reply = hostapi.SessionMembershipConfirmResponse{WorkspaceID: "observed-workspace", Entries: good}
	got, err := adapter(ctx, "observed-workspace", ids)
	if err != nil || !maps.Equal(got.Present, map[string]string{"a": "r1:a"}) || !slices.Equal(got.Absent, []string{"b"}) {
		t.Fatalf("valid response mapped incorrectly: %+v %v", got, err)
	}

	for _, tc := range []struct {
		name   string
		mutate func(*hostapi.SessionMembershipConfirmResponse)
	}{
		{"different workspace", func(r *hostapi.SessionMembershipConfirmResponse) { r.WorkspaceID = "other" }},
		{"truncated", func(r *hostapi.SessionMembershipConfirmResponse) { r.Entries = r.Entries[:3] }},
		{"duplicate", func(r *hostapi.SessionMembershipConfirmResponse) { r.Entries[3].SessionID = "a" }},
		{"unasked", func(r *hostapi.SessionMembershipConfirmResponse) { r.Entries[3].SessionID = "not-asked" }},
		{"out of order", func(r *hostapi.SessionMembershipConfirmResponse) {
			r.Entries[1], r.Entries[2] = r.Entries[2], r.Entries[1]
		}},
		{"empty present", func(r *hostapi.SessionMembershipConfirmResponse) { r.Entries[0].ResourceRevision = "" }},
		{"nonpresent revision", func(r *hostapi.SessionMembershipConfirmResponse) { r.Entries[3].ResourceRevision = "r1:bad" }},
		{"unknown status", func(r *hostapi.SessionMembershipConfirmResponse) { r.Entries[3].Status = "new-state" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr.reply = hostapi.SessionMembershipConfirmResponse{WorkspaceID: "observed-workspace", Entries: slices.Clone(good)}
			tc.mutate(&tr.reply)
			got, err := adapter(ctx, "observed-workspace", ids)
			if hostapi.CodeOf(err) != hostapi.CodeInternal || len(got.Present) != 0 || len(got.Absent) != 0 {
				t.Fatalf("accepted partial malformed result: %+v %v", got, err)
			}
		})
	}
	calls := tr.calls
	if _, err := adapter(ctx, "other", ids); hostapi.CodeOf(err) != hostapi.CodeNotFound || tr.calls != calls {
		t.Fatalf("adapter dispatched on wrong workspace: %v / %d calls", err, tr.calls-calls)
	}
	client.handshake.HostAPI = "1.4"
	if NewConfirmMembershipAdapter(client) != nil {
		t.Fatal("older route exposed a confirmation callback")
	}
	client.handshake.HostAPI = "1.5"
	client.handshake.Capabilities = caps[:1]
	if NewConfirmMembershipAdapter(client) != nil {
		t.Fatal("absent read grant exposed a confirmation callback")
	}
}

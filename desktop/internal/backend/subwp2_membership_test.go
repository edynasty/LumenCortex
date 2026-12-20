package backend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

type subWP2Transport struct {
	hostapi.Transport
	call         func(context.Context, string, json.RawMessage) (json.RawMessage, error)
	durableCalls int
}

func (s *subWP2Transport) Call(ctx context.Context, method string, request json.RawMessage) (json.RawMessage, error) {
	return s.call(ctx, method, request)
}

func (s *subWP2Transport) CallWithReceipt(context.Context, string, json.RawMessage) (json.RawMessage, *hostapi.CommandReceipt, error) {
	s.durableCalls++
	return nil, nil, hostapi.NewError(hostapi.CodeOutcomeUnknown, "unexpected recovery dispatch")
}

func (s *subWP2Transport) Stream(ctx context.Context, method string, request json.RawMessage) (hostapi.Stream, error) {
	return s.Transport.Stream(ctx, method, request)
}

func dialSubWP2Fixture(t *testing.T, r *Runtime, transport *subWP2Transport) {
	t.Helper()
	client, err := hostclient.Dial(context.Background(), transport, hostClientName, HostClientVersion)
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	previous := r.host.client
	r.host.client = client
	r.mu.Unlock()
	t.Cleanup(func() {
		r.mu.Lock()
		r.host.client = previous
		r.mu.Unlock()
	})
}

func TestSubWP2MembershipRejectsInvalidRequestsBeforeDispatch(t *testing.T) {
	r, _ := openHostRuntime(t)
	ctx, generation := context.Background(), r.Generation()
	tr := daemonWorkspaceTransport(t, r)
	calls := 0
	dialSubWP2Fixture(t, r, &subWP2Transport{Transport: tr, call: func(ctx context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		if method != hostapi.MethodHandshake {
			calls++
		}
		return tr.Call(ctx, method, raw)
	}})
	overLimit := make([]string, 51)
	for i := range overLimit {
		overLimit[i] = fmt.Sprintf("s_%d", i)
	}
	for name, ids := range map[string][]string{
		"zero IDs": nil, "51 IDs": overLimit, "duplicate IDs": {"s_1", "s_1"}, "empty ID": {""},
		"129 UTF-8 bytes": {strings.Repeat("界", 43)}, "invalid UTF-8": {"\xff"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := r.ConfirmSessionMembership(ctx, generation, ids)
			if got != nil || hostCode(err) != hostapi.CodeInvalidArgument {
				t.Fatalf("invalid request returned %+v, %v", got, err)
			}
		})
	}
	if got, err := r.ConfirmSessionMembership(ctx, generation+1, []string{"s_1"}); got != nil || !errors.Is(err, ErrWorkspaceChanged) {
		t.Fatalf("wrong generation returned %+v, %v", got, err)
	}
	if calls != 0 {
		t.Fatalf("invalid requests dispatched %d calls", calls)
	}
}

func TestSubWP2MembershipRejectsMalformedHostAnswerAsAWhole(t *testing.T) {
	r, _ := openHostRuntime(t)
	ctx, generation := context.Background(), r.Generation()
	ids := []string{"s_1", "s_2"}
	workspace := r.host.client.Workspace().WorkspaceID
	var response hostapi.SessionMembershipConfirmResponse
	tr := daemonWorkspaceTransport(t, r)
	dialSubWP2Fixture(t, r, &subWP2Transport{Transport: tr, call: func(ctx context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		if method == hostapi.MethodSessionConfirmMembership {
			return json.Marshal(response)
		}
		return tr.Call(ctx, method, raw)
	}})
	for name, corrupt := range map[string]func(*hostapi.SessionMembershipConfirmResponse){
		"wrong workspace": func(v *hostapi.SessionMembershipConfirmResponse) { v.WorkspaceID = "foreign" },
		"reordered": func(v *hostapi.SessionMembershipConfirmResponse) {
			v.Entries[0], v.Entries[1] = v.Entries[1], v.Entries[0]
		},
		"extra item":    func(v *hostapi.SessionMembershipConfirmResponse) { v.Entries = append(v.Entries, v.Entries[0]) },
		"missing item":  func(v *hostapi.SessionMembershipConfirmResponse) { v.Entries = v.Entries[:1] },
		"unknown state": func(v *hostapi.SessionMembershipConfirmResponse) { v.Entries[1].Status = "unexpected" },
		"revision on non-present": func(v *hostapi.SessionMembershipConfirmResponse) {
			v.Entries[1].ResourceRevision = "revision"
		},
		"missing present revision": func(v *hostapi.SessionMembershipConfirmResponse) { v.Entries[1].Status = hostapi.MembershipPresent },
	} {
		t.Run(name, func(t *testing.T) {
			response = hostapi.SessionMembershipConfirmResponse{WorkspaceID: workspace, Entries: []hostapi.SessionMembershipEntry{
				{SessionID: ids[0], Status: hostapi.MembershipAbsent}, {SessionID: ids[1], Status: hostapi.MembershipFenced},
			}}
			corrupt(&response)
			got, err := r.ConfirmSessionMembership(ctx, generation, ids)
			if got != nil || hostCode(err) != hostapi.CodeInternal {
				t.Fatalf("malformed proof returned %+v, %v", got, err)
			}
		})
	}
}

func TestSubWP2MembershipConfirmsPresentAndDeleted(t *testing.T) {
	r, _ := openHostRuntime(t)
	ctx, generation := context.Background(), r.Generation()
	kept, err := r.CreateSession(ctx, "Keep this session")
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := r.CreateSession(ctx, "Delete this session")
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{deleted.ID, kept.ID}
	before, err := r.ConfirmSessionMembership(ctx, generation, ids)
	if err != nil || len(before) != 2 || before[0].Status != hostapi.MembershipPresent || before[1].Status != hostapi.MembershipPresent {
		t.Fatalf("before removal: %+v, %v", before, err)
	}
	if outcome, err := r.DeleteSession(ctx, deleted.ID, WorktreeCleanup{}); err != nil || outcome.Result == nil {
		t.Fatalf("DeleteSession: %+v, %v", outcome, err)
	}
	got, err := r.ConfirmSessionMembership(ctx, generation, ids)
	if err != nil || len(got) != 2 || got[0].Status != hostapi.MembershipAbsent || got[1].Status != hostapi.MembershipPresent || got[1].ResourceRevision != before[1].ResourceRevision {
		t.Fatalf("after removal: %+v, %v", got, err)
	}
}

package host

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

func pd03Client(t *testing.T, f *linearFixture) *hostclient.Client {
	t.Helper()
	f.h.SetGrants([]string{hostapi.CapSessionsRead, hostapi.CapSessionsConfirmMembership})
	c, err := hostclient.Dial(context.Background(), f.h, "pd03-fixture", "1")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestP3CPD03SnapshotTruthBoundsAndRevision(t *testing.T) {
	ctx := context.Background()
	f := newLinearFixture(t)
	c := pd03Client(t, f)
	peer, err := session.Open(f.engine.StateInfo().Path)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	rawDB := openRawSQLite(t, f.engine.StateInfo().Path)
	seed := func(id string) {
		t.Helper()
		if err := peer.Create(ctx, session.Session{ID: id, Goal: "internal-goal-marker", Status: "created",
			Metadata: json.RawMessage(`{"ui":{"pinned":true,"archived":true,"title":"internal-title-marker"},"hidden":"not-for-membership"}`),
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"present", "live-fenced", "old-tombstone", "gone-without-fence"} {
		seed(id)
	}
	for _, id := range []string{"live-fenced", "old-tombstone"} {
		if _, err := peer.RevokeSession(ctx, id, "user_revoked"); err != nil {
			t.Fatal(err)
		}
	}
	if err := peer.Delete(ctx, "old-tombstone", "gone-without-fence"); err != nil {
		t.Fatal(err)
	}
	foreign, err := session.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer foreign.Close()
	if err := foreign.Create(ctx, session.Session{ID: "foreign-id", Goal: "foreign-content", Status: "created"}); err != nil {
		t.Fatal(err)
	}
	conf := func(ids ...string) []hostapi.SessionMembershipEntry {
		t.Helper()
		got, err := c.ConfirmSessionMembership(ctx, hostapi.SessionMembershipConfirmRequest{Scope: c.Workspace(), SessionIDs: ids})
		if err != nil || got.WorkspaceID != c.Workspace().WorkspaceID || len(got.Entries) != len(ids) {
			t.Fatalf("confirm: %+v %v", got, err)
		}
		for i, id := range ids {
			if got.Entries[i].SessionID != id {
				t.Fatalf("entry %d: %+v does not match input %q", i, got.Entries[i], id)
			}
		}
		return got.Entries
	}
	listRevision := func(expectOmittedFinal bool) string {
		t.Helper()
		token := ""
		// A later oversized row starts its own byte-bounded page.
		for range 5 {
			p, err := c.ListSessions(ctx, hostapi.ListSessionsRequest{Scope: c.Workspace(), PageToken: token})
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range p.Sessions {
				if row.SessionID != "present" {
					continue
				}
				omitted := row.ContentOmitted && slices.Contains(row.OmittedFields, "final") && row.Final == nil
				if omitted != expectOmittedFinal {
					t.Fatalf("list final omission=%t, want %t; fields=%v", omitted, expectOmittedFinal, row.OmittedFields)
				}
				return row.ResourceRevision
			}
			if p.NextPageToken == "" {
				break
			}
			if p.NextPageToken == token {
				t.Fatal("list cursor did not progress")
			}
			token = p.NextPageToken
		}
		t.Fatal("present row missing from paged list")
		return ""
	}
	conn, err := rawDB.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fingerprint := func() [2]int64 {
		t.Helper()
		var a [2]int64
		if err := conn.QueryRowContext(ctx, "PRAGMA data_version").Scan(&a[0]); err != nil {
			t.Fatal(err)
		}
		if err := conn.QueryRowContext(ctx, "SELECT count(*) FROM host_command_receipts").Scan(&a[1]); err != nil {
			t.Fatal(err)
		}
		return a
	}
	ids := []string{"live-fenced", "present", "old-tombstone", "gone-without-fence", "foreign-id", "random"}
	before := fingerprint()
	entries := conf(ids...)
	want := []hostapi.SessionMembershipStatus{
		hostapi.MembershipFenced, hostapi.MembershipPresent, hostapi.MembershipAbsent,
		hostapi.MembershipAbsent, hostapi.MembershipAbsent, hostapi.MembershipAbsent,
	}
	for i, status := range want {
		if entries[i].Status != status || (entries[i].ResourceRevision != "") != (status == hostapi.MembershipPresent) {
			t.Fatalf("entry %d: got %+v want %s", i, entries[i], status)
		}
	}
	first := entries[1].ResourceRevision
	if first != listRevision(false) {
		t.Fatal("confirm revision differs from list")
	}
	wire, err := f.h.Call(ctx, hostapi.MethodSessionConfirmMembership, mustJSON(t, hostapi.SessionMembershipConfirmRequest{Scope: c.Workspace(), SessionIDs: ids}))
	if err != nil {
		t.Fatal(err)
	}
	for _, canary := range []string{"internal-title-marker", "internal-goal-marker", "not-for-membership", "foreign-content", "user_revoked", f.engine.StateInfo().Path} {
		if strings.Contains(string(wire), canary) {
			t.Fatalf("membership response leaked %q", canary)
		}
	}
	if after := fingerprint(); before != after {
		t.Fatalf("query altered SQLite or receipt state: %v -> %v", before, after)
	}
	// Preserve the timestamp to establish that presentation and NULL-vs-empty final parity
	// are not vacuously satisfied by a timestamp-only revision.
	if _, err := rawDB.ExecContext(ctx, `UPDATE sessions SET metadata_json = '{"ui":{"title":"changed"}}' WHERE id = 'present'`); err != nil {
		t.Fatal(err)
	}
	second := conf("present")[0].ResourceRevision
	if second == first || second != listRevision(false) {
		t.Fatalf("metadata revision first=%q second=%q", first, second)
	}
	if _, err := rawDB.ExecContext(ctx, `UPDATE sessions SET final = '' WHERE id = 'present'`); err != nil {
		t.Fatal(err)
	}
	third := conf("present")[0].ResourceRevision
	if third == second || third != listRevision(false) {
		t.Fatalf("missing vs empty final revision second=%q third=%q", second, third)
	}
	if _, err := rawDB.ExecContext(ctx, `UPDATE sessions SET final = ? WHERE id = 'present'`, strings.Repeat("x", hostapi.MaxPageBytes+32)); err != nil {
		t.Fatal(err)
	}
	if r := conf("present")[0].ResourceRevision; r == third || r != listRevision(true) {
		t.Fatalf("oversized final revision %q differs from list or previous token", r)
	}

	fifty := make([]string, 50, 51)
	for i := range fifty {
		fifty[i] = fmt.Sprintf("missing-%02d", i)
	}
	fifty[0] = strings.Repeat("é", 64)
	if got := conf(fifty...)[0]; got.SessionID != fifty[0] || got.Status != hostapi.MembershipAbsent {
		t.Fatalf("exact 128 bytes / 50 IDs not accepted: %+v", got)
	}
	for _, ids := range [][]string{nil, {}, {""}, {"A", "A"}, {strings.Repeat("é", 64) + "x"}, append(fifty, "51st")} {
		_, err := f.h.Call(ctx, hostapi.MethodSessionConfirmMembership, mustJSON(t, hostapi.SessionMembershipConfirmRequest{Scope: c.Workspace(), SessionIDs: ids}))
		if hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
			t.Errorf("invalid input of count %d: %v", len(ids), err)
		}
	}
	for _, tc := range []struct {
		scope hostapi.Scope
		code  hostapi.Code
	}{
		{scope: hostapi.Scope{}, code: hostapi.CodeInvalidArgument},
		{scope: c.Session("present"), code: hostapi.CodeInvalidArgument},
		{scope: hostapi.Scope{WorkspaceID: "foreign"}, code: hostapi.CodeNotFound},
	} {
		_, err := f.h.Call(ctx, hostapi.MethodSessionConfirmMembership, mustJSON(t, hostapi.SessionMembershipConfirmRequest{Scope: tc.scope, SessionIDs: []string{"present"}}))
		if hostapi.CodeOf(err) != tc.code {
			t.Errorf("scope %+v: %v want %s", tc.scope, err, tc.code)
		}
	}
	bad := fmt.Sprintf(`{"scope":{"workspaceId":%q},"sessionIds":[4]}`, c.Workspace().WorkspaceID)
	if _, err := f.h.Call(ctx, hostapi.MethodSessionConfirmMembership, json.RawMessage(bad)); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Errorf("non-string ID = %v", err)
	}
}

func TestP3CPD03LegacyExecutorMembership(t *testing.T) {
	ctx := t.Context()
	f := newP4Fixture(t, true)
	visible := []string{"absent"}
	var hidden string
	want := []hostapi.SessionMembershipEntry{{SessionID: "absent", Status: hostapi.MembershipAbsent}}
	for _, harness := range []string{"lcx", "omp", "agy", "opencode"} {
		s, err := f.engine.NewSession(ctx, runtime.SessionOptions{Goal: "private membership goal", Harness: harness})
		if err != nil {
			t.Fatal(err)
		}
		_, info, err := f.engine.Session(ctx, s.ID)
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, hostapi.SessionMembershipEntry{SessionID: s.ID, Status: hostapi.MembershipPresent, ResourceRevision: sessionView(info).ResourceRevision})
		if harness == "opencode" {
			hidden = s.ID
		} else {
			visible = append(visible, s.ID)
		}
	}
	mixed := append(slices.Clone(visible), hidden)
	for minor := 5; minor <= 12; minor++ {
		cc := f.cc("")
		cc.HostAPIMinor = minor
		for _, ids := range [][]string{visible, mixed, {hidden}} {
			req := mustJSON(t, hostapi.SessionMembershipConfirmRequest{Scope: f.scope(), SessionIDs: ids})
			out, err := f.facade.Call(ctx, cc, hostapi.MethodSessionConfirmMembership, req)
			if minor < 12 && slices.Contains(ids, hidden) {
				if hostapi.CodeOf(err) != hostapi.CodeNotSupported || len(out) != 0 || strings.Contains(err.Error(), hidden) || strings.Contains(err.Error(), "opencode") {
					t.Fatalf("1.%d exposed hidden membership: %s %v", minor, out, err)
				}
				continue
			}
			var got hostapi.SessionMembershipConfirmResponse
			expected := want[:len(ids)]
			if ids[0] == hidden {
				expected = want[len(want)-1:]
			}
			if err != nil || json.Unmarshal(out, &got) != nil || !slices.Equal(got.Entries, expected) {
				t.Fatalf("1.%d membership: %s %v", minor, out, err)
			}
		}
	}
	cc := f.cc("")
	cc.HostAPIMinor = 11
	cc.Gate = NewGrantGate([]string{hostapi.CapSessionsConfirmMembership}, nil)
	req := mustJSON(t, hostapi.SessionMembershipConfirmRequest{Scope: f.scope(), SessionIDs: mixed})
	if out, err := f.facade.Call(ctx, cc, hostapi.MethodSessionConfirmMembership, req); hostapi.CodeOf(err) != hostapi.CodePermissionDenied || len(out) != 0 {
		t.Fatalf("missing sessions.read: %s %v", out, err)
	}
}

func TestP3CPD03SameReadSnapshotAcrossCommittedWrite(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	f := newLinearFixture(t)
	a, b := f.session("first"), f.session("second")
	peer, err := session.Open(f.engine.StateInfo().Path)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	_, before, err := f.engine.Session(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	oldRevision := sessionView(before).ResourceRevision
	projected, proceed := make(chan struct{}), make(chan struct{})
	errs := make(chan error, 1)
	go func() {
		entries, err := f.engine.ConfirmSessionMembership(ctx, []string{a, b}, func(info runtime.SessionInfo) string {
			if info.ID == a {
				close(projected)
				select {
				case <-proceed:
				case <-ctx.Done():
				}
			}
			return sessionView(info).ResourceRevision
		})
		if err == nil && (len(entries) != 2 || entries[1].Status != "present" || entries[1].Revision != oldRevision) {
			err = fmt.Errorf("snapshot mixed the second ID's post-read write: %+v want present %s", entries, oldRevision)
		}
		errs <- err
	}()
	select {
	case <-projected:
	case err := <-errs:
		t.Fatalf("snapshot ended before first projection: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	_, fenceErr := peer.RevokeSession(ctx, b, "user_revoked")
	close(proceed)
	if err := <-errs; err != nil || fenceErr != nil {
		t.Fatalf("proof=%v write=%v", err, fenceErr)
	}
	c := pd03Client(t, f)
	after, err := c.ConfirmSessionMembership(ctx, hostapi.SessionMembershipConfirmRequest{Scope: c.Workspace(), SessionIDs: []string{b}})
	if err != nil || len(after.Entries) != 1 || after.Entries[0].Status != hostapi.MembershipFenced {
		t.Fatalf("new snapshot lacks committed fence: %+v %v", after, err)
	}
}

func TestP3CPD03GrantConjunctionAndRevocationAfterRead(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	f := newLinearFixture(t)
	c := pd03Client(t, f)
	sid := f.session("synthetic protected content")
	req := mustJSON(t, hostapi.SessionMembershipConfirmRequest{Scope: c.Workspace(), SessionIDs: []string{sid}})
	for _, grant := range []string{hostapi.CapSessionsRead, hostapi.CapSessionsConfirmMembership} {
		f.h.SetGrants([]string{grant})
		out, err := f.h.Call(ctx, hostapi.MethodSessionConfirmMembership, req)
		if len(out) != 0 || hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
			t.Errorf("grant %q alone: output=%s err=%v", grant, out, err)
		}
	}
	for _, keep := range []string{hostapi.CapSessionsRead, hostapi.CapSessionsConfirmMembership} {
		f.h.SetGrants([]string{hostapi.CapSessionsRead, hostapi.CapSessionsConfirmMembership})
		readDone, resume := make(chan struct{}), make(chan struct{})
		f.h.facade.testEncodeHook = func(method string, resp any) error {
			if method != hostapi.MethodSessionConfirmMembership {
				return nil
			}
			p, ok := resp.(hostapi.SessionMembershipConfirmResponse)
			if !ok || len(p.Entries) != 1 || p.Entries[0].Status != hostapi.MembershipPresent {
				return fmt.Errorf("encoding hook was not after an authoritative read")
			}
			close(readDone)
			select {
			case <-resume:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		done := make(chan error, 1)
		go func() {
			out, err := f.h.Call(ctx, hostapi.MethodSessionConfirmMembership, req)
			if len(out) != 0 {
				err = fmt.Errorf("published revoked payload: %s", out)
			}
			done <- err
		}()
		select {
		case <-readDone:
		case err := <-done:
			t.Fatalf("query ended before the encoding boundary: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		f.h.SetGrants([]string{keep})
		close(resume)
		if err := <-done; hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
			t.Errorf("revocation after read (%s remains): %v", keep, err)
		}
		f.h.facade.testEncodeHook = nil
	}
}

func TestP3CPD03StitchedScanDeletesOnlyOnAuthoritativeAbsence(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	f := newLinearFixture(t)
	c := pd03Client(t, f)
	peer, err := session.Open(f.engine.StateInfo().Path)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range 203 {
		id := fmt.Sprintf("s%03d", i)
		if err := peer.Create(ctx, session.Session{ID: id, Goal: "fixture", Status: "created", UpdatedAt: at.Add(time.Duration(i) * time.Second)}); err != nil {
			t.Fatal(err)
		}
	}
	workspace := c.Workspace().WorkspaceID
	adapter := hostclient.NewConfirmMembershipAdapter(c)
	if adapter == nil {
		t.Fatal("confirmed 1.5 route not available")
	}
	var phase int
	var observed []string
	var applied map[string]string
	var diffs []hostclient.MembershipDiff
	changed := false
	v := hostclient.NewRevalidator(hostclient.RevalidatorConfig{
		MaxListPagesPerCycle: 1,
		ListMembership: func(ctx context.Context, _, token string) (hostclient.MembershipSnapshot, error) {
			p, err := c.ListSessions(ctx, hostapi.ListSessionsRequest{Scope: c.Workspace(), Limit: 200, PageToken: token})
			if err != nil {
				return hostclient.MembershipSnapshot{}, err
			}
			out := hostclient.MembershipSnapshot{Revisions: make(map[string]string), NextPageToken: p.NextPageToken}
			for _, s := range p.Sessions {
				out.Revisions[s.SessionID] = s.ResourceRevision
			}
			if phase == 1 && token == "" && !changed {
				changed = true
				if len(out.Revisions) != 200 || p.NextPageToken == "" {
					return hostclient.MembershipSnapshot{}, fmt.Errorf("first page did not straddle eligible oldest IDs")
				}
				// The exact event order is deterministic: commit while the client holds
				// page one's cursor, before it asks page two.
				for _, id := range []string{"s000", "s001"} {
					if err := peer.PatchSessionPresentation(ctx, id, json.RawMessage(`{"title":"moved"}`)); err != nil {
						return hostclient.MembershipSnapshot{}, err
					}
				}
				for _, id := range []string{"s001", "s002"} {
					if _, err := peer.RevokeSession(ctx, id, "user_revoked"); err != nil {
						return hostclient.MembershipSnapshot{}, err
					}
				}
				if err := peer.Delete(ctx, "s002"); err != nil {
					return hostclient.MembershipSnapshot{}, err
				}
			}
			return out, nil
		},
		ConfirmMembership: func(ctx context.Context, key string, ids []string) (hostclient.MembershipConfirmation, error) {
			observed = append(observed, ids...)
			return adapter(ctx, key, ids)
		},
		OnMembershipDiff: func(_ context.Context, _ string, d hostclient.MembershipDiff, s hostclient.MembershipSnapshot, p *hostclient.Publication) error {
			return p.Commit(func() {
				diffs = append(diffs, d)
				applied = s.Revisions
			})
		},
	})
	defer v.Stop()
	v.WatchWorkspace(workspace)
	cycle := func() {
		t.Helper()
		if _, err := v.RevalidateNow(ctx); err != nil {
			t.Fatal(err)
		}
	}
	cycle()
	cycle()
	if len(applied) != 203 || len(diffs) != 1 {
		t.Fatalf("baseline never applied: %d entries / %d diffs", len(applied), len(diffs))
	}
	initial := maps.Clone(applied)
	phase = 1
	cycle()
	cycle()
	if len(diffs) != 1 || !maps.Equal(initial, applied) || !changed {
		t.Fatalf("stitched scan invented a change/removal before confirmation: %+v", diffs)
	}
	cycle()
	if len(diffs) != 2 || !slices.Equal(diffs[1].Removed, []string{"s002"}) ||
		!slices.Equal(diffs[1].Changed, []string{"s000"}) || len(applied) != 202 ||
		applied["s001"] != initial["s001"] || !slices.Equal(observed, []string{"s000", "s001", "s002"}) {
		t.Fatalf("confirmation did not separate absent, fenced and moved: %+v, asked=%v, entries=%d", diffs, observed, len(applied))
	}
}

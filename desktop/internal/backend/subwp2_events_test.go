package backend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

func TestHostEventSearchResetRefusalKeepsOnlyTheRetentionBoundary(t *testing.T) {
	useConfigDir(t)
	r, _ := openHostRuntime(t)
	ctx := t.Context()
	client := r.host.client
	defer func() { r.host.client = client }()
	transport := wp8ReplyTransport{Transport: r.host.embedded, method: hostapi.MethodWP8EventsHistorySearch, err: hostapi.NewError(hostapi.CodeCursorExpired, "").WithDetails(hostapi.CursorResetDetails{
		Reason: hostapi.CursorResetRetention, PrunedThrough: "opaque.boundary",
	})}
	var err error
	r.host.client, err = hostclient.Dial(ctx, transport, hostClientName, HostClientVersion)
	if err != nil {
		t.Fatal(err)
	}
	page, err := r.ResumeRuntimeEvents(ctx, RuntimeEventSearchQuery{SessionID: "session", Search: "bash", After: "opaque.expired"})
	if err != nil || page.Reset != hostapi.CursorResetRetention || page.PrunedThrough != "opaque.boundary" || page.Events == nil || len(page.Events) != 0 || page.HasMore || page.Cursor != "" {
		t.Fatalf("cursor reset: %+v, %v", page, err)
	}
}

func TestHostEventSearchUsesOpaqueCursorAndFailsClosed(t *testing.T) {
	useConfigDir(t)
	r, _ := openHostRuntime(t)
	ctx := t.Context()
	session, err := r.CreateSession(ctx, "search history")
	if err != nil {
		t.Fatal(err)
	}
	attach(t, r, session.ID, "search-1")
	attach(t, r, session.ID, "search-2")
	q := RuntimeEventSearchQuery{SessionID: session.ID, Search: "HUB.COMMAND.ACCEPTED", Limit: 1}
	first, err := r.ResumeRuntimeEvents(ctx, q)
	if err != nil || len(first.Events) != 1 || first.Events[0].Type != "hub.command.accepted" || !first.HasMore || first.Cursor == "" {
		t.Fatalf("first search page: %+v, %v", first, err)
	}
	q.After = first.Cursor
	second, err := r.ResumeRuntimeEvents(ctx, q)
	if err != nil || len(second.Events) != 1 || second.Events[0].ID == first.Events[0].ID || second.HasMore {
		t.Fatalf("second search page: %+v, %v", second, err)
	}
	wrongFilter := q
	wrongFilter.Search = "another search"
	if page, err := r.ResumeRuntimeEvents(ctx, wrongFilter); hostCode(err) != hostapi.CodeCursorScopeMismatch || len(page.Events) != 0 {
		t.Fatalf("cross-filter cursor: %+v, %v", page, err)
	}
	r.eventKnown = func(string) bool { return false }
	if page, err := r.ResumeRuntimeEvents(ctx, q); !errors.Is(err, ErrEventTypeUnsupported) || hostCode(err) != hostapi.CodeNotSupported || len(page.Events) != 0 {
		t.Fatalf("unreviewed required event: %+v, %v", page, err)
	}
	r.eventKnown = nil
	r.host.embedded.SetGrants([]string{hostapi.CapSessionsRead, hostapi.CapEventsHistory})
	defer r.host.embedded.SetGrants(nil)
	if page, err := r.ResumeRuntimeEvents(ctx, q); hostCode(err) != hostapi.CodePermissionDenied || len(page.Events) != 0 {
		t.Fatalf("revoked search: %+v, %v", page, err)
	}
}

func TestHostHealthReadsAppliedBudgetAndNeverSerializesAPath(t *testing.T) {
	useConfigDir(t)
	r, _ := openHostRuntime(t)
	ctx := t.Context()
	assertHealthJSON := func(got *Health, kind string) {
		t.Helper()
		wire, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(wire, &fields); err != nil {
			t.Fatal(err)
		}
		if string(fields["database"]) != fmt.Sprintf(`{"kind":%q}`, kind) || strings.Contains(string(wire), "path") || strings.Contains(string(wire), "lumencortex.db") || strings.Contains(string(wire), r.engine.StateInfo().Path) {
			t.Fatalf("health leaks a location or has the wrong database kind: %s", wire)
		}
	}
	got, err := r.Health(ctx)
	if err != nil || got == nil {
		t.Fatalf("health: %+v, %v", got, err)
	}
	assertHealthJSON(got, "workspace_store")
	applied := r.engine.StorageHealthSnapshot()
	if got.Budget.MaxAgents != applied.Budget.MaxAgents || got.Budget.SoftBytes != applied.Budget.SoftBytes || got.Budget.HardBytes != applied.Budget.HardBytes || got.UsedBytes != applied.UsedBytes || got.ActiveAgents != applied.ActiveAgents || got.Pressure != applied.Pressure {
		t.Fatalf("health %+v does not match the applied resources %+v", got, applied)
	}
	r.host.embedded.SetGrants([]string{hostapi.CapWorkspace})
	if got, err := r.Health(ctx); hostCode(err) != hostapi.CodePermissionDenied || got != nil {
		t.Fatalf("revoked health: %+v, %v", got, err)
	}
	r.host.embedded.SetGrants(nil)

	// A real opened Engine always has a store. Inject only the alternate reply over the typed
	// Host transport; real Embedded still supplies the handshake and owns this Runtime.
	client := r.host.client
	defer func() { r.host.client = client }()
	transport := wp8ReplyTransport{Transport: r.host.embedded, method: hostapi.MethodWP8WorkspaceStorageHealth,
		body: json.RawMessage(`{"database":{"kind":"unavailable","path":"/private/state/lumencortex.db"},"budget":{}}`),
	}
	r.host.client, err = hostclient.Dial(ctx, transport, hostClientName, HostClientVersion)
	if err != nil {
		t.Fatal(err)
	}
	got, err = r.Health(ctx)
	if err != nil || got == nil {
		t.Fatalf("unavailable health: %+v, %v", got, err)
	}
	assertHealthJSON(got, "unavailable")
	var closed Runtime
	if got, err := closed.Health(ctx); got != nil || err != nil {
		t.Fatalf("health without workspace: %+v, %v", got, err)
	}
}

type wp8ReplyTransport struct {
	hostapi.Transport
	method string
	body   json.RawMessage
	err    error
}

func (t wp8ReplyTransport) Call(ctx context.Context, method string, req json.RawMessage) (json.RawMessage, error) {
	if method == t.method {
		return t.body, t.err
	}
	return t.Transport.Call(ctx, method, req)
}

func TestHostSkillsReadPagesAndBindContentToTheListedSource(t *testing.T) {
	useConfigDir(t)
	r, root := openHostRuntime(t)
	ctx := t.Context()
	const body = "---\nname: Project skill\ndescription: A test skill\n---\n\nRead the project guide.\n"
	if err := r.SaveSkill("project", "preferred", body); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, ".agents", "skills", "preferred", "SKILL.md"), "# Shadowed source\n")
	// Exceed the Host's maximum page of 200 without hitting any per-root limit.
	for _, source := range []string{".agents", ".claude"} {
		for i := range 100 {
			writeFile(t, filepath.Join(root, source, "skills", fmt.Sprintf("%s-%03d", source[1:], i), "SKILL.md"), body)
		}
	}
	items, err := r.Skills(ctx, "project")
	if err != nil || len(items) != 202 {
		t.Fatalf("project skills: got %d, want 202, err=%v", len(items), err)
	}
	index := slices.IndexFunc(items, func(s Skill) bool { return s.ID == "preferred" && s.Source == "lumencortex" })
	if index < 0 || items[index].Basis == "" || items[len(items)-1].Basis != items[0].Basis {
		t.Fatalf("missing preferred source or consistent catalog basis (index %d)", index)
	}
	item := items[index]
	identity := SkillContentIdentity{CatalogScope: "project", SkillScope: item.Scope, Source: item.Source, ID: item.ID, Basis: item.Basis}
	if content, err := r.SkillContent(ctx, identity); err != nil || content != body {
		t.Fatalf("listed content %q, err=%v", content, err)
	}
	shadow := identity
	shadow.Source = "agents"
	if content, err := r.SkillContent(ctx, shadow); hostCode(err) != hostapi.CodePreconditionFailed || content != "" {
		t.Fatalf("shadowed content %q, err=%v", content, err)
	}
	if err := r.SaveSkill("project", item.ID, body+"Updated guide.\n"); err != nil {
		t.Fatal(err)
	}
	if content, err := r.SkillContent(ctx, identity); hostCode(err) != hostapi.CodePreconditionFailed || content != "" {
		t.Fatalf("stale content %q, err=%v", content, err)
	}
	fresh, err := r.Skills(ctx, "project")
	if err != nil {
		t.Fatal(err)
	}
	identity.Basis = fresh[0].Basis
	r.host.embedded.SetGrants([]string{})
	defer r.host.embedded.SetGrants(nil)
	if items, err := r.Skills(ctx, "project"); hostCode(err) != hostapi.CodePermissionDenied || items != nil {
		t.Fatalf("revoked skill list: %d items, err=%v", len(items), err)
	}
	r.host.embedded.SetGrants([]string{hostapi.CapWP8SkillsList})
	if content, err := r.SkillContent(ctx, identity); hostCode(err) != hostapi.CodePermissionDenied || content != "" {
		t.Fatalf("revoked skill content %q, err=%v", content, err)
	}
}

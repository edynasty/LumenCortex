package runtime

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

func latestObservation(req protocol.ProviderRequest) string {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		m := req.Messages[i]
		if m.Role == "user" && strings.HasPrefix(m.Content, "[runtime] Partial validity snapshot") {
			return m.Content
		}
	}
	return ""
}

// Two real checks, a forged locator, a long read-only phase, an actual workspace mutation,
// another roll and a successful repair. Inspect the requests rather than calling the index.
func TestValidityLongRun(t *testing.T) {
	// Pin the original direct notebook surface: this fixture positions the
	// repair verdict immediately before a physical Hold boundary.
	useGlobalConfig(t, strings.ReplaceAll(modelConfig(`"compaction":{"enabled":false},"features":{"notebooks":true},"checks":{"api":{"kind":"test","command":"test -f api.go","required":false},"red":{"kind":"test","command":"test -f fixed","required":false}}`), `"context": 8000`, `"context": 32000`))
	e, root := gitEngine(t)
	put(t, filepath.Join(root, "api.go"), "package v1\n")
	put(t, filepath.Join(root, "big.txt"), strings.Repeat("a line of a big file\n", 700))
	approveChecks(t, e)
	ctx := t.Context()
	h := newTestSession(t, e, "keep the API compatible")
	p := &threadProvider{responses: []protocol.ProviderResponse{
		toolCalls(tc("a", "work_unit_update", `{"id":"a","status":"completed","evidence":[{"requirement":"r","ref":"check:api@eval:99"}]}`), tc("b", "work_unit_update", `{"id":"b","status":"active"}`), tc("red", "work_unit_update", `{"id":"b","status":"completed"}`)),
	}}
	read := func() {
		p.responses = append(p.responses, toolCalls(tc(fmt.Sprint("read", len(p.responses)), "read_file", `{"path":"big.txt"}`)))
	}
	for range 10 {
		read()
	}
	edit := len(p.responses)
	p.responses = append(p.responses, toolCalls(tc("fix", "write_file", `{"path":"fixed","content":"yes"}`)))
	for range 8 {
		read()
	}
	retry := len(p.responses)
	p.responses = append(p.responses, toolCalls(tc("retry", "work_unit_update", `{"id":"b","status":"completed"}`)), finalResponse("done"))
	bindRef(e, "a", p)
	result, err := e.RunAgent(ctx, h.ID, AgentOptions{ModelRef: "test/a", Policy: "workspace", Interactive: true, MaxSteps: retry + 2, WorkUnits: json.RawMessage(`[{"id":"a","goal":"A","checks":["api"]},{"id":"b","goal":"B","checks":["red"]},{"id":"c","goal":"C","dependsOn":["a"]}]`)})
	if err != nil || len(p.requests) != retry+2 {
		t.Fatalf("requests=%d result=%s err=%v", len(p.requests), result.Status, err)
	}
	var envs []session.RequestEnvelope
	rows, err := readEnvelopes(e.store.Path(), h.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Purpose != session.PurposeMain {
			continue
		}
		env, err := e.store.Request(ctx, row.RequestID)
		if err != nil {
			t.Fatal(err)
		}
		envs = append(envs, env)
	}
	slices.SortFunc(envs, func(a, b session.RequestEnvelope) int { return a.Step - b.Step })
	if len(envs) != len(p.requests) {
		t.Fatalf("envelopes=%d", len(envs))
	}
	cuts, held, negative, stale := 0, 0, 0, 0
	for i, req := range p.requests {
		x := latestObservation(req)
		if strings.Contains(x, "eval:99") || strings.Contains(x, root) {
			t.Fatalf("invented or private proof: %q", x)
		}
		if x != "" && (envs[i].ProjectionVersion != 5 || !slices.ContainsFunc(envs[i].Refs, func(r string) bool { return strings.HasPrefix(r, "v:after:") })) {
			t.Fatalf("missing observation provenance: %+v", envs[i])
		}
		if i == 0 {
			continue
		}
		if *envs[i].FirstSeq > *envs[i-1].FirstSeq {
			cuts++
		} else if x != "" && x == latestObservation(p.requests[i-1]) {
			prev := p.requests[i-1].Messages
			if len(req.Messages) < len(prev) || !reflect.DeepEqual(req.Messages[:len(prev)], prev) {
				t.Fatalf("step %d rewrote an unchanged held prefix", i)
			}
			held++
		}
		if lastToolResult(req, "red") != "" {
			continue
		}
		if i <= edit && strings.Contains(x, "check:red@eval:2 runtime refuted") {
			negative++
		}
		if i > edit && i <= retry && strings.Contains(x, "eval:1 runtime stale (workspace_changed) affects check:api,unit:a,unit:c") && strings.Contains(x, "owed unit:a runtime stale") && strings.Contains(x, "check:red@eval:2 runtime stale") && strings.Contains(x, "previous failure on ") {
			stale++
		}
	}
	if cuts < 2 || held < 1 || negative == 0 || stale == 0 || strings.Contains(latestObservation(p.requests[retry+1]), "check:red@") || !strings.Contains(latestObservation(p.requests[retry+1]), "unit:a runtime stale") {
		t.Fatalf("cuts=%d held=%d negative=%d stale=%d pre=%q post=%q final=%q failed tool=%s", cuts, held, negative, stale, latestObservation(p.requests[edit]), latestObservation(p.requests[edit+1]), latestObservation(p.requests[retry+1]), lastToolResult(p.requests[1], "red"))
	}
	if checks, err := e.CheckResults(ctx, h.ID, -1, 0); err != nil || len(checks) != 3 {
		t.Fatalf("reader ran extra checks: %+v err=%v", checks, err)
	}
	t.Logf("%d requests, %d natural cuts, %d unchanged held prefixes; after raw failure eviction: %d current, %d superseded-version observations", len(envs), cuts, held, negative, stale)
}

func TestValidityParentRequests(t *testing.T) {
	catalog := strings.Replace(boundCatalog("test/b0"), `{"model"`, `{"checks":{"ok":{"kind":"test","command":"test -f README.md"}},"model"`, 1)
	useGlobalConfig(t, strings.ReplaceAll(catalog, `"modelID":`, `"limit":{"context":32000,"output":1000},"modelID":`))
	root, escape := taskRepo(t)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	approveChecks(t, e)
	ctx := t.Context()
	parent := newParentSession(t, e, &taskFake{escape: escape})
	started, err := s.startExecutionTask(ctx, parent, childMarker+" write out.txt", "", "", AgentOptions{MaxSteps: 4})
	if err != nil {
		t.Fatal(err)
	}
	child := started.SessionID
	waitInactive(t, s, child)
	p := &threadProvider{}
	ref := bind(e, p)
	observe := func(want string) {
		t.Helper()
		if _, err := e.RunAgent(ctx, parent, AgentOptions{ModelRef: ref, Input: "check the handoff", MaxSteps: 1, Interactive: true}); err != nil {
			t.Fatal(err)
		}
		req := p.requests[len(p.requests)-1]
		x := latestObservation(req)
		if !strings.Contains(x, "parent join session:"+child+" "+want) || strings.Contains(x, started.Runtime.Path) || strings.Contains(x, childMarker) {
			t.Fatalf("want %s, got %q", want, x)
		}
	}
	observe("unapplied (uncommitted_changes)")
	old, err := e.store.NewestMessageSeq(ctx, parent)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 12 {
		if _, err := e.store.AppendMessage(ctx, parent, "user", protocol.Message{Role: "user", Content: fmt.Sprint(i, strings.Repeat("padding ", 2000))}); err != nil {
			t.Fatal(err)
		}
	}
	runGitIn(t, started.Runtime.Path, "add", "out.txt")
	runGitIn(t, started.Runtime.Path, "commit", "-m", "child")
	if _, err := e.ApplySessionWorktree(ctx, child); err != nil {
		t.Fatal(err)
	}
	observe("unverified (parent_check_unverified)")
	if _, err := e.AcceptCheck(ctx, parent, "ok", "reviewer"); err != nil {
		t.Fatal(err)
	}
	observe("verified (parent checks: attested)")
	put(t, filepath.Join(root, "out.txt"), "different\n")
	observe("diverged (product_changed)")
	if _, err := e.AcceptCheck(ctx, parent, "ok", "reviewer"); err != nil {
		t.Fatal(err)
	}
	observe("replaced (parent checks cover replacement only)")
	rows, err := readEnvelopes(e.store.Path(), parent)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Purpose != session.PurposeMain || row.AnsweredSeq.Int64 <= old {
			continue
		}
		env, err := e.store.Request(ctx, row.RequestID)
		if err != nil || *env.FirstSeq <= old || !slices.ContainsFunc(env.Refs, func(r string) bool { return strings.HasPrefix(r, "v:session:"+child+"@") }) {
			t.Fatalf("old result still visible or join source missing: %+v %v", env, err)
		}
	}
	if _, err := e.store.RevokeSession(ctx, child, "test"); err != nil {
		t.Fatal(err)
	}
	if products, err := e.store.RecentProducts(ctx, parent); err != nil || len(products) != 0 {
		t.Fatalf("withdrawn product: %+v %v", products, err)
	}
	if proj, err := e.store.Projection(ctx, parent); err != nil || proj.Isolated == "" {
		t.Fatalf("child exposure escaped revocation: %+v %v", proj, err)
	}
}

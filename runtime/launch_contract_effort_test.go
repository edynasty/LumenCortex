package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

func childEffortCatalog(profile, cap, format string, backup bool) string {
	entry := `{"model":"test/b"}`
	if backup {
		entry += `,{"model":"test/c"}`
	}
	if profile != "" {
		profile = `,"effort":` + fmt.Sprintf("%q", profile)
	}
	def := `{"modelID":"%s","reasoning":{"format":"%s","efforts":["low","medium","high","xhigh"]}}`
	return fmt.Sprintf(`{"model":"test/a","effort":{"subagentMax":%q},"agents":{"explore":{"models":[%s]%s},"worker":{"models":[%s]%s}},"providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"a":%s,"b":%s,"c":%s}}}}`, cap, entry, profile, entry, profile, fmt.Sprintf(def, "a", "reasoning-effort"), fmt.Sprintf(def, "b", format), fmt.Sprintf(def, "c", "reasoning-effort"))
}

type effortSpawnParent struct {
	spawnToolProvider
	suggestion string
}

func (*effortSpawnParent) EffortEncoding(s string) string { return fixtureNamedEffort(s) }
func (p *effortSpawnParent) Complete(ctx context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	resp, err := p.spawnToolProvider.Complete(ctx, req)
	if len(resp.Message.ToolCalls) > 0 && resp.Message.ToolCalls[0].Name == "spawn_subagent" && p.suggestion != "" {
		resp.Message.ToolCalls[0].Arguments = []byte(fmt.Sprintf(`{"goal":"inspect","effort":%q}`, p.suggestion))
	}
	return resp, err
}

func TestChildEffortAdmittedAtActualSubagentRequest(t *testing.T) {
	for _, tc := range []struct {
		name, parent, lock, suggestion, profile, hostMax, globalMax, format, source, requested, want string
		denied                                                                                       bool
	}{
		{"host_wins", "high", "medium", "low", "high", "", "max", "reasoning-effort", "host_lock", "medium", "medium", false},
		{"suggestion_bounded_by_parent", "low", "", "high", "medium", "", "max", "reasoning-effort", "caller_suggestion", "high", "low", false},
		{"suggestion_bounded_by_host", "high", "", "high", "low", "medium", "max", "reasoning-effort", "caller_suggestion", "high", "medium", false},
		{"global_subagent_max", "high", "", "high", "low", "high", "low", "reasoning-effort", "caller_suggestion", "high", "low", false},
		{"profile_before_parent", "high", "", "", "low", "", "max", "reasoning-effort", "child_profile", "low", "low", false},
		{"profile_auto", "high", "", "", "auto", "", "max", "reasoning-effort", "child_profile", "auto", "low", false},
		{"resolved_parent_auto", "auto", "", "", "", "", "max", "reasoning-effort", "parent_request", "low", "low", false},
		{"auto_specialist", "auto", "", "", "high", "", "max", "reasoning-effort", "child_profile", "high", "high", false},
		{"auto_host_limit", "auto", "", "", "xhigh", "medium", "max", "reasoning-effort", "child_profile", "xhigh", "medium", false},
		{"auto_config_limit", "auto", "", "", "xhigh", "", "medium", "reasoning-effort", "child_profile", "xhigh", "medium", false},
		{"auto_model_suggestion", "auto", "", "xhigh", "high", "", "max", "reasoning-effort", "caller_suggestion", "xhigh", "low", false},
		{"explicit_parent_still_caps_profile", "low", "", "", "high", "", "max", "reasoning-effort", "child_profile", "high", "low", false},
		{"explicit_conflicts_with_parent", "low", "high", "", "", "", "max", "reasoning-effort", "", "", "", true},
		{"explicit_not_faithful_on_child_wire", "xhigh", "xhigh", "", "", "", "max", "deepseek", "", "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useGlobalConfig(t, childEffortCatalog(tc.profile, tc.globalMax, tc.format, false))
			e := openTestEngine(t)
			s, err := NewRunSupervisor(e)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			p := &effortSpawnParent{suggestion: tc.suggestion}
			child := &recordingProvider{final: "done"}
			bindRef(e, "a", p)
			bindRef(e, "b", child)
			factory := e.providerFactory
			var builds atomic.Int32
			e.providerFactory = func(m config.ResolvedModel) (protocol.Provider, error) {
				if m.Ref == "test/b" {
					builds.Add(1)
				}
				return factory(m)
			}
			ctx := context.Background()
			parent := newTestSession(t, e, "inspect")
			_, err = s.Start(ctx, parent.ID, AgentOptions{Policy: "full", MaxSteps: 5, Effort: config.Effort(tc.parent), ChildExecution: &ChildExecutionOptions{Effort: config.Effort(tc.lock), EffortMax: config.Effort(tc.hostMax)}})
			if err != nil {
				t.Fatal(err)
			}
			waitInactive(t, s, parent.ID)
			edges, err := e.store.AllChildRelations(ctx, parent.ID)
			if err != nil {
				t.Fatal(err)
			}
			if tc.denied {
				if builds.Load() != 0 || len(edges) != 0 || len(child.requests) != 0 {
					t.Fatalf("denied: builds=%d, children=%d requests=%d", builds.Load(), len(edges), len(child.requests))
				}
				return
			}
			if len(edges) != 1 {
				t.Fatalf("children=%d; transcript=%+v", len(edges), transcript(t, parent))
			}
			id := edges[0].ChildSessionID
			waitInactive(t, s, id)
			if len(child.requests) != 1 || child.requests[0].ReasoningEffort != tc.want {
				t.Fatalf("child requests=%d, expected effort=%q", len(child.requests), tc.want)
			}
			checkEffortReceipt(t, e, id, "test/b", tc.source, tc.requested, tc.want)
		})
	}
}

func checkEffortReceipt(t *testing.T, e *Engine, id string, model config.ModelRef, source, requested, want string) {
	t.Helper()
	ctx := context.Background()
	c, err := e.store.ChildLaunch(ctx, id)
	if err != nil || c == nil || c.ChildEffort == nil {
		t.Fatalf("contract: %+v %v", c, err)
	}
	r, err := e.store.LastMainRequest(ctx, id)
	if err != nil || r == nil || r.Effort == nil {
		t.Fatalf("request: %+v %v", r, err)
	}
	ref, err := agent.DecodeEnvelopeModelRef(r.Refs)
	if err != nil || ref != model || r.State != session.RequestAnswered || r.Effort.ChildSource != source || string(r.Effort.ChildRequested) != requested || string(r.Effort.Effective) != want || c.ChildEffort.Source != source || string(c.ChildEffort.Requested) != requested {
		t.Fatalf("contract=%+v ref=%s state=%s effort=%+v err=%v", c.ChildEffort, ref, r.State, r.Effort, err)
	}
}

type effortTaskParent struct{ scriptedParent }

func (*effortTaskParent) EffortEncoding(s string) string { return fixtureNamedEffort(s) }

func TestChildEffortAdmittedAtExecutionAndProposalRequest(t *testing.T) {
	for _, grant := range []string{DelegationIsolated, DelegationPropose} {
		t.Run(grant, func(t *testing.T) {
			ctx := context.Background()
			useGlobalConfig(t, childEffortCatalog("low", "medium", "reasoning-effort", false))
			root, _ := taskRepo(t)
			e, s := openTaskEngine(t, root)
			defer e.Close()
			defer s.Close()
			parent := newTestSession(t, e, "start the task")
			p := &effortTaskParent{scriptedParent: scriptedParent{call: call("task1", "start_task", `{"objective":"check the file","effort":"high"}`)}}
			child := &recordingProvider{final: "done"}
			bindRef(e, "a", p)
			bindRef(e, "b", child)
			_, err := s.Start(ctx, parent.ID, AgentOptions{Policy: "full", Delegation: grant, Interactive: true, MaxSteps: 4, Effort: "high"})
			if err != nil {
				t.Fatal(err)
			}
			waitInactive(t, s, parent.ID)
			tasks := taskStateOf(t, e, parent.ID).Tasks
			if len(tasks) != 1 {
				t.Fatalf("task count %d; results %v", len(tasks), p.results)
			}
			id := tasks[0].SessionID
			if grant == DelegationPropose {
				if len(child.requests) != 0 {
					t.Fatal("proposing started a child")
				}
				useGlobalConfig(t, childEffortCatalog("high", "max", "reasoning-effort", false))
				task, err := s.StartProposedTask(ctx, parent.ID, tasks[0].ID)
				if err != nil {
					t.Fatal(err)
				}
				id = task.SessionID
			}
			waitInactive(t, s, id)
			if len(child.requests) == 0 || child.requests[0].ReasoningEffort != "medium" {
				t.Fatalf("worker requests %d, want medium", len(child.requests))
			}
			checkEffortReceipt(t, e, id, "test/b", "caller_suggestion", "high", "medium")
		})
	}
}

func TestChildRoleEffortFailoverAndRestore(t *testing.T) {
	for _, tc := range []struct {
		name, primary, fallback, parent, max, lock, suggestion, wantFirst, wantSecond string
	}{
		{"distinct", "high", "low", "high", "", "", "", "high", "low"},
		{"higher_fallback", "low", "high", "high", "", "", "", "low", "high"},
		{"parent_ceiling", "low", "high", "medium", "", "", "", "low", "medium"},
		{"role_survives_auto_parent", "high", "medium", "auto", "", "", "", "high", "medium"},
		{"host_ceiling", "low", "high", "high", "medium", "", "", "low", "medium"},
		{"host_lock", "high", "low", "high", "", "medium", "", "medium", "medium"},
		{"suggestion", "high", "low", "high", "", "", "medium", "medium", "medium"},
		{"fallback_auto", "high", "auto", "high", "", "", "", "high", "low"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			catalog := fmt.Sprintf(`{"roles":{"default":"test/a","smol":["test/b:%s","test/c:%s"]},
				"effort":{"default":"low","subagentMax":"max"},
				"providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{
					"a":{"reasoning":{"format":"reasoning-effort","efforts":["low","medium","high"]}},
					"b":{"reasoning":{"format":"reasoning-effort","efforts":["low","medium","high"]}},
					"c":{"serviceTier":"none","reasoning":{"format":"reasoning-effort","efforts":["low","medium","high"]}}
				}}}}`, tc.primary, tc.fallback)
			useGlobalConfig(t, catalog)
			e := openTestEngine(t)
			s, err := NewRunSupervisor(e)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			bindRef(e, "a", &effortSpawnParent{suggestion: tc.suggestion})
			var first string
			bindRef(e, "b", &exitProvider{fn: func(_ context.Context, _ int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
				first = req.ReasoningEffort
				return protocol.ProviderResponse{}, &protocol.ProviderError{Class: protocol.ClassAvailability, Status: 503, RetryAfter: time.Hour, Err: errors.New("offline")}
			}})
			second := &recordingProvider{final: "done"}
			bindRef(e, "c", second)
			ctx := context.Background()
			parent := newTestSession(t, e, "inspect")
			_, err = s.Start(ctx, parent.ID, AgentOptions{Policy: "full", MaxSteps: 5, Effort: config.Effort(tc.parent),
				ChildExecution: &ChildExecutionOptions{Effort: config.Effort(tc.lock), EffortMax: config.Effort(tc.max)}})
			if err != nil {
				t.Fatal(err)
			}
			waitInactive(t, s, parent.ID)
			edges, err := e.store.AllChildRelations(ctx, parent.ID)
			if err != nil || len(edges) != 1 {
				t.Fatalf("child relations: %+v err=%v", edges, err)
			}
			id := edges[0].ChildSessionID
			waitInactive(t, s, id)
			if first != tc.wantFirst || len(second.requests) != 1 || second.requests[0].ReasoningEffort != tc.wantSecond || second.requests[0].ServiceTier != "" {
				t.Fatalf("primary effort=%q, fallback=%+v; want %s then %s without a tier", first, second.requests, tc.wantFirst, tc.wantSecond)
			}
			var opts AgentOptions
			if err := e.restoreChildEffort(ctx, id, &opts); err != nil || opts.ModelRef != "test/c" || string(opts.Effort) != tc.wantSecond {
				t.Fatalf("restored fallback %q/%q: %v", opts.ModelRef, opts.Effort, err)
			}
			if tc.name == "distinct" {
				for _, changed := range []string{
					strings.Replace(catalog, "test/c:low", "test/c:high", 1),
					strings.Replace(catalog, `"serviceTier":"none"`, `"serviceTier":"priority"`, 1),
				} {
					useGlobalConfig(t, changed)
					if err := e.restoreChildEffort(ctx, id, &AgentOptions{}); !errors.Is(err, ErrChildLaunchContract) {
						t.Fatalf("accepted changed fallback grant: %v", err)
					}
				}
			}
		})
	}
}

func TestChildEffortSecondEngineRestoresDispatchedFallback(t *testing.T) {
	ctx := context.Background()
	catalog := childEffortCatalog("medium", "high", "reasoning-effort", true)
	useGlobalConfig(t, catalog)
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	parent := newParentSession(t, e, &scriptedParent{})
	bindRef(e, "b", &exitProvider{fn: func(context.Context, int, protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		return protocol.ProviderResponse{}, &protocol.ProviderError{Class: protocol.ClassAvailability, RetryAfter: time.Hour, Err: errors.New("offline outage")}
	}})
	second := &recordingProvider{final: "checked"}
	bindRef(e, "c", second)
	ctrl := subagentController{supervisor: s, parentID: parent}
	v, err := ctrl.Spawn(ctx, "inspect", "", "")
	if err != nil {
		t.Fatal(err)
	}
	id := v.(SubagentNode).SessionID
	waitInactive(t, s, id)
	if len(second.requests) != 1 || second.requests[0].ReasoningEffort != "medium" {
		t.Fatal("fixture did not answer on fallback with medium effort")
	}
	checkEffortReceipt(t, e, id, "test/c", "child_profile", "medium", "medium")
	peer, rs := openTaskEngine(t, root)
	defer peer.Close()
	defer rs.Close()
	var builds atomic.Int32
	peer.providerFactory = func(config.ResolvedModel) (protocol.Provider, error) {
		builds.Add(1)
		return nil, errors.New("unexpected client construction")
	}
	for _, bad := range []AgentOptions{{ModelRef: "test/b"}, {Effort: "high"}} {
		if err := peer.restoreChildEffort(ctx, id, &bad); !errors.Is(err, ErrChildLaunchContract) {
			t.Fatalf("conflicting restore: %v", err)
		}
	}
	useGlobalConfig(t, childEffortCatalog("high", "max", "reasoning-effort", true))
	var opts AgentOptions
	if err := peer.restoreChildEffort(ctx, id, &opts); err != nil || opts.ModelRef != "test/c" || opts.Effort != "medium" || opts.restoredEffort.ChildSource != "child_profile" {
		t.Fatalf("raised or wrong restored route: %q/%q %v", opts.ModelRef, opts.Effort, err)
	}
	useGlobalConfig(t, childEffortCatalog("high", "low", "reasoning-effort", true))
	opts = AgentOptions{}
	if err := peer.restoreChildEffort(ctx, id, &opts); err != nil || opts.ModelRef != "test/c" || opts.Effort != "low" {
		t.Fatalf("stricter recovered effort: %q/%q %v", opts.ModelRef, opts.Effort, err)
	}
	useGlobalConfig(t, strings.Replace(catalog, `"modelID":"c"`, `"modelID":"changed"`, 1))
	if err := peer.restoreChildEffort(ctx, id, &AgentOptions{}); !errors.Is(err, ErrChildLaunchContract) {
		t.Fatalf("accepted changed upstream: %v", err)
	}
	if builds.Load() != 0 {
		t.Fatalf("restore alone constructed %d clients", builds.Load())
	}
	checkEffortReceipt(t, peer, id, "test/c", "child_profile", "medium", "medium")

	// A pre-role reservation sent one effort on every candidate. A newly
	// configured fallback effort cannot enlarge that grant, nor can a tier.
	useGlobalConfig(t, catalog)
	c, err := peer.store.ChildLaunch(ctx, id)
	if err != nil || c == nil {
		t.Fatalf("child contract: %+v %v", c, err)
	}
	cfg, err := config.Load(peer.workspace)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := peer.originalChildPlan(ctx, cfg, c)
	if err != nil {
		t.Fatal(err)
	}
	plan.effort, plan.effortFor = config.Effort(c.Effort), nil
	c.RouteDigest, err = plan.childRouteDigest(1)
	if err != nil {
		t.Fatal(err)
	}
	// A launch contract cannot be updated. Seed a separate V1 child at
	// reservation time and obtain its own dispatched fallback receipt.
	edge := session.Relation{ParentSessionID: parent, Kind: RelationSubagent, Launch: c}
	child, err := e.createLinkedSession(ctx, SessionOptions{Goal: "legacy inspect", Metadata: map[string]any{session.MetadataKeySubagent: map[string]any{"parentSessionId": parent, "mode": "read-only"}}}, &edge)
	if err != nil {
		t.Fatal(err)
	}
	id = child.ID
	legacy := strings.Replace(catalog, `{"model":"test/c"}`, `{"model":"test/c","effort":"high"}`, 1)
	useGlobalConfig(t, legacy)
	if _, err := s.Start(ctx, id, ctrl.childOptions("test/b", config.AgentExplore)); err != nil {
		t.Fatal(err)
	}
	waitInactive(t, s, id)
	checkEffortReceipt(t, peer, id, "test/c", "child_profile", "medium", "medium")
	opts = AgentOptions{}
	if err := peer.restoreChildEffort(ctx, id, &opts); err != nil || opts.ModelRef != "test/c" || opts.Effort != "medium" {
		t.Fatalf("legacy fallback: %q/%q %v", opts.ModelRef, opts.Effort, err)
	}
	useGlobalConfig(t, strings.Replace(legacy, `"modelID":"c"`, `"modelID":"c","serviceTier":"priority"`, 1))
	if err := peer.restoreChildEffort(ctx, id, &AgentOptions{}); !errors.Is(err, ErrChildLaunchContract) {
		t.Fatalf("accepted legacy tier escalation: %v", err)
	}
}

func TestLegacyChildEffortContractStaysAbsentAndCannotStart(t *testing.T) {
	ctx := context.Background()
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	parent := newParentSession(t, e, &recordingProvider{final: "done"})
	ctrl := subagentController{supervisor: s, parentID: parent}
	opts := ctrl.childOptions("test/b0", config.AgentExplore)
	edge := session.Relation{Kind: RelationSubagent, ParentSessionID: parent}
	c, err := e.snapshotChildLaunch(ctx, edge, config.AgentExplore, opts, SessionRuntime{Kind: RuntimeLocal, Path: e.workspace})
	if err != nil {
		t.Fatal(err)
	}
	child, err := e.createLinkedSession(ctx, SessionOptions{Goal: "legacy effort", Metadata: map[string]any{session.MetadataKeySubagent: map[string]any{"parentSessionId": parent, "mode": "read-only"}}}, &edge)
	if err != nil {
		t.Fatal(err)
	}
	c.ChildID, c.ChildEffort = child.ID, nil
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "childEffort") {
		t.Fatal("legacy fixture has a Q16 field")
	}
	faultSQL(t, e, fmt.Sprintf("UPDATE sessions SET contract_version=1, contract_digest='%s', contract_json='%s' WHERE id='%s'", config.Digest(raw), strings.ReplaceAll(string(raw), "'", "''"), child.ID))
	peer, rs := openTaskEngine(t, root)
	defer peer.Close()
	defer rs.Close()
	var builds atomic.Int32
	peer.providerFactory = func(config.ResolvedModel) (protocol.Provider, error) {
		builds.Add(1)
		return nil, errors.New("unexpected client")
	}
	got, err := peer.store.ChildLaunch(ctx, child.ID)
	if err != nil || got == nil || got.ChildEffort != nil {
		t.Fatalf("legacy inspection: %+v %v", got, err)
	}
	if _, err := rs.Start(ctx, child.ID, opts); !errors.Is(err, ErrChildLaunchContract) {
		t.Fatalf("legacy start: %v", err)
	}
	if err := peer.restoreChildEffort(ctx, child.ID, &opts); !errors.Is(err, ErrChildLaunchContract) {
		t.Fatalf("legacy restore: %v", err)
	}
	if builds.Load() != 0 {
		t.Fatal("legacy contract constructed a client")
	}
	row, err := peer.store.Get(ctx, child.ID)
	if err != nil || row.RunEpoch != 0 {
		t.Fatalf("legacy epoch %d err=%v", row.RunEpoch, err)
	}
}

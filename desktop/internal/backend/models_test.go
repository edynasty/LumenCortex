package backend

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// requestModels records the upstream "model" of every chat request a test server receives.
type requestModels struct {
	mu     sync.Mutex
	models []string
}

func (r *requestModels) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		r.mu.Lock()
		r.models = append(r.models, body.Model)
		r.mu.Unlock()
		replyText(w, "ok")
	}
}

func (r *requestModels) last() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.models) == 0 {
		return ""
	}
	return r.models[len(r.models)-1]
}

func (r *requestModels) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.models)
}

// setDefaultModel changes the global default through the same path the provider panel uses.
func setDefaultModel(t *testing.T, r *Runtime, ref string) {
	t.Helper()
	doc, err := r.ProviderCatalogScope("global")
	if err != nil {
		t.Fatal(err)
	}
	doc.Catalog.Model = ref
	if _, err := r.SaveProviderCatalogScope("global", doc); err != nil {
		t.Fatal(err)
	}
}

func TestFastPerTurnThroughDaemon(t *testing.T) {
	path := useConfigDir(t)
	var mu sync.Mutex
	var tiers []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body map[string]json.RawMessage
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		mu.Lock()
		tiers = append(tiers, string(body["service_tier"]))
		mu.Unlock()
		replyText(w, "ok")
	}))
	defer server.Close()
	writeFile(t, path, `{"model":"test/a","providers":{"test":{"settings":{"baseURL":"`+server.URL+`/v1","serviceTier":"priority"},"models":{"a":{}}}},"agents":{"agent":{"serviceTier":"flex"}}}`)
	r := openRuntime(t, canonicalDir(t))
	trustOpen(t, r)
	before := readFile(t, path)
	state, err := r.ConfigState()
	if err != nil || len(state.Models) != 1 || !state.Models[0].SupportsFast || state.Models[0].ServiceTier != "priority" {
		t.Fatalf("native Fast capability: %+v, %v", state.Models, err)
	}
	ctx := t.Context()
	s, err := r.CreateSession(ctx, "tier")
	if err != nil {
		t.Fatal(err)
	}
	for i, cfg := range []AgentConfig{
		{ServiceTier: "none"}, {}, {Harness: "lcx", ServiceTier: "priority"}, {},
		{ServiceTier: "none", Debug: &lcx.AgentDebugOptions{}},
	} {
		if i == 0 {
			_, err = r.StartAgent(ctx, s.ID, cfg)
		} else {
			_, err = r.ContinueAgent(ctx, s.ID, "next", cfg)
		}
		if err != nil {
			t.Fatalf("turn %d: %v", i, err)
		}
		waitIdle(t, r, ctx)
		waitStatus(t, r, s.ID, "completed")
	}
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"", `"flex"`, `"priority"`, `"flex"`, ""}; !reflect.DeepEqual(tiers, want) {
		t.Fatalf("service_tier on wire: %q, want %q", tiers, want)
	}
	if readFile(t, path) != before {
		t.Fatal("turn override changed global settings")
	}
}

// The M2.4 integration contract against the pinned Core and its real OpenAI-compatible adapter:
// the picker's choice reaches the wire as the model's upstream id and is pinned on the session; a
// later default change does not move the session; only an explicit selection re-pins it.
func TestSessionModelPinningAcrossConfigurationChanges(t *testing.T) {
	configPath := useConfigDir(t)
	var seen requestModels
	server := httptest.NewServer(seen.handler(t))
	defer server.Close()
	writeTestCatalog(t, configPath, server.URL+"/v1", "test/b")

	ctx := context.Background()
	r := openRuntime(t, canonicalDir(t))
	state, err := r.ConfigState()
	if err != nil {
		t.Fatal(err)
	}
	if state.Model != "test/b" {
		t.Fatalf("a new session's picker starts at Effective.Model, got %q", state.Model)
	}

	// 1-3. A new session runs on test/b, sends b's modelID, and is pinned to test/b.
	session, err := r.CreateSession(ctx, "pinning")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.StartAgent(ctx, session.ID, AgentConfig{MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	pinned := waitStatus(t, r, session.ID, "completed")
	if seen.last() != "upstream-b" || pinned.ModelRef != "test/b" || pinned.Provider != "test" || pinned.Model != "upstream-b" {
		t.Fatalf("request model=%q pin=%q identity=%s/%s", seen.last(), pinned.ModelRef, pinned.Provider, pinned.Model)
	}

	// Terminal status and Host ActiveRuns can change before the run lock is released.
	waitForTurnRelease := func() {
		waitIdle(t, r, ctx)
	}

	// 4. The configured default moves to test/a; Continue without a ModelRef stays on b.
	setDefaultModel(t, r, "test/a")
	waitForTurnRelease()
	if _, err := r.ContinueAgent(ctx, session.ID, "second turn", AgentConfig{MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, r, ctx)
	continued, err := r.GetSession(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if seen.count() != 2 || seen.last() != "upstream-b" || continued.ModelRef != "test/b" {
		t.Fatalf("Continue moved the session: requests=%d last=%q pin=%q", seen.count(), seen.last(), continued.ModelRef)
	}

	// Sending the pinned ref again is not a change either.
	waitForTurnRelease()
	if _, err := r.ContinueAgent(ctx, session.ID, "third turn", AgentConfig{ModelRef: "test/b", MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, r, ctx)
	if seen.last() != "upstream-b" {
		t.Fatalf("last=%q", seen.last())
	}

	// 5. An explicit selection of test/a re-pins the session.
	waitForTurnRelease()
	if _, err := r.ContinueAgent(ctx, session.ID, "switch", AgentConfig{ModelRef: "test/a", MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, r, ctx)
	repinned, err := r.GetSession(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if seen.last() != "upstream-a" || repinned.ModelRef != "test/a" || repinned.Model != "upstream-a" {
		t.Fatalf("explicit selection: request=%q pin=%q model=%q", seen.last(), repinned.ModelRef, repinned.Model)
	}

	// The new pin survives the next default change too, and the listing carries it.
	setDefaultModel(t, r, "test/b")
	waitForTurnRelease()
	if _, err := r.ContinueAgent(ctx, session.ID, "after the re-pin", AgentConfig{MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, r, ctx)
	page, err := r.ListSessions(ctx, 10, "")
	if err != nil {
		t.Fatal(err)
	}
	listed := page.Sessions
	if seen.last() != "upstream-a" || len(listed) != 1 || listed[0].ModelRef != "test/a" {
		t.Fatalf("request=%q listed=%#v", seen.last(), listed)
	}
}

func TestRejectedStartsReportCoreSentinelsAndLeaveTheSessionUnpinned(t *testing.T) {
	configPath := useConfigDir(t)
	t.Setenv("LCX_REJECT_UNSET", "")
	var seen requestModels
	server := httptest.NewServer(seen.handler(t))
	defer server.Close()
	writeFile(t, configPath, `{"model": "test/a", "providers": {
  "test": {"settings": {"baseURL": "`+server.URL+`/v1"}, "models": {
    "a": {"modelID": "upstream-a", "limit": {"context": 65536, "output": 8192}},
    "notools": {"toolCalling": false, "limit": {"context": 65536, "output": 8192}}}},
  "nokey": {"settings": {"baseURL": "`+server.URL+`/v1", "apiKey": "{env:LCX_REJECT_UNSET}"}, "models": {"m": {}}}}}`)
	ctx := context.Background()
	r := openRuntime(t, canonicalDir(t))
	session, err := r.CreateSession(ctx, "rejections")
	if err != nil {
		t.Fatal(err)
	}
	// Host 1.3 classifies missing credentials without disclosing the key reference.
	cases := []struct {
		name   string
		cfg    AgentConfig
		is     error
		reason hostapi.StartRefusalReason
		code   hostapi.Code
	}{
		{"unknown model", AgentConfig{ModelRef: "test/zzz"}, nil, hostapi.StartUnknownModel, ""},
		{"malformed model", AgentConfig{ModelRef: "nonsense"}, nil, hostapi.StartUnknownModel, ""},
		{"no tool calling", AgentConfig{ModelRef: "test/notools"}, nil, hostapi.StartModelWithoutTools, ""},
		{"invalid effort", AgentConfig{Effort: "turbo"}, nil, hostapi.StartInvalidEffort, ""},
		{"missing key variable", AgentConfig{ModelRef: "nokey/m"}, nil, hostapi.StartCredentialMissing, ""},
		{"invalid policy", AgentConfig{Policy: "root"}, ErrInvalidPolicy, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := r.StartAgent(ctx, session.ID, tc.cfg)
			if err == nil {
				t.Fatal("the Start was accepted")
			}
			if tc.is != nil && !errors.Is(err, tc.is) {
				t.Fatalf("err=%v, want %v", err, tc.is)
			}
			var refusal *StartRefusal
			if got := errors.As(err, &refusal); got != (tc.reason != "") || (got && refusal.Reason != tc.reason) {
				t.Fatalf("err=%v, want refusal reason %q", err, tc.reason)
			}
			if tc.code != "" && hostCode(err) != tc.code {
				t.Fatalf("err=%v, want code %s", err, tc.code)
			}
			if strings.Contains(err.Error(), "LCX_REJECT_UNSET") || strings.Contains(err.Error(), "zzz") {
				t.Fatalf("Core's error text reached the page: %v", err)
			}
			current, err := r.GetSession(ctx, session.ID)
			if err != nil {
				t.Fatal(err)
			}
			if current.ModelRef != "" || current.Status == "running" || seen.count() != 0 {
				t.Fatalf("a rejected Start changed state: %#v requests=%d", current, seen.count())
			}
		})
	}
	// With the configured default available the same session then starts.
	if _, err := r.StartAgent(ctx, session.ID, AgentConfig{MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, r, session.ID, "completed")
}

// Auto is a request value, not a level: the bridge passes it to Core untouched and Core resolves
// one level per turn. The guard still refuses an unknown string before any run starts.
func TestAutoEffortReachesCoreUnchanged(t *testing.T) {
	configPath := useConfigDir(t)
	var seen requestModels
	server := httptest.NewServer(seen.handler(t))
	defer server.Close()
	writeTestCatalog(t, configPath, server.URL+"/v1", "test/a")

	ctx := context.Background()
	r := openRuntime(t, canonicalDir(t))
	session, err := r.CreateSession(ctx, "auto effort")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.StartAgent(ctx, session.ID, AgentConfig{Effort: "auto", MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, r, session.ID, "completed")
	if seen.count() != 1 {
		t.Fatalf("requests=%d, want 1", seen.count())
	}
}

func TestStartWithoutConfiguredModelIsUnknownModel(t *testing.T) {
	useConfigDir(t)
	ctx := context.Background()
	r := openRuntime(t, canonicalDir(t))
	session, err := r.CreateSession(ctx, "no config")
	if err != nil {
		t.Fatal(err)
	}
	var refusal *StartRefusal
	if _, err := r.StartAgent(ctx, session.ID, AgentConfig{}); !errors.As(err, &refusal) || refusal.Reason != hostapi.StartUnknownModel {
		t.Fatalf("err=%v, want the unknown_model refusal", err)
	}
}

// Core's error texts are what Wails delivers to the UI as strings; the UI matches substrings of
// them. frontend/src/lib/core-errors.json is the list the UI matches, and this test keeps it equal
// to the sentinels the pinned Core ships.
func TestFrontendCoreErrorMarkersMatchCoreSentinels(t *testing.T) {
	raw := readFile(t, "../../frontend/src/lib/core-errors.json")
	var markers map[string]string
	if err := json.Unmarshal([]byte(raw), &markers); err != nil {
		t.Fatal(err)
	}
	want := map[string]error{
		"databaseInUse":           lcx.ErrDatabaseInUse,
		"schemaTooNew":            lcx.ErrSchemaTooNew,
		"legacyNodeDatabase":      lcx.ErrLegacyNodeDatabase,
		"unknownModel":            config.ErrUnknownModel,
		"modelWithoutToolCalls":   lcx.ErrModelWithoutToolCalling,
		"invalidEffort":           lcx.ErrInvalidEffort,
		"conflict":                config.ErrConflict,
		"invalidConfig":           config.ErrInvalidConfig,
		"runHeld":                 lcx.ErrRunHeld,
		"worktreeBusy":            lcx.ErrWorktreeBusy,
		"noFingerprint":           lcx.ErrNoFingerprint,
		"unknownCheck":            lcx.ErrUnknownCheck,
		"taskProposalNotFound":    lcx.ErrTaskProposalNotFound,
		"taskProposalStarted":     lcx.ErrTaskProposalStarted,
		"taskNeedsCommit":         lcx.ErrExecutionTaskNeedsCommit,
		"childLimit":              lcx.ErrSubagentLimitExceeded,
		"agentLimit":              lcx.ErrAgentLimitExceeded,
		"subagentModelRetired":    config.ErrSubagentModelRetired,
		"unknownAgent":            lcx.ErrUnknownAgent,
		"agentNotForConversation": lcx.ErrAgentNotForConversation,
		"agentUseMismatch":        lcx.ErrAgentUseMismatch,
		"tooManyNotes":            lcx.ErrTooManyNotes,
		"untrustedWorkspace":      lcx.ErrUntrustedWorkspace,
	}
	got := map[string]string{}
	for key, err := range want {
		got[key] = err.Error()
	}
	if !reflect.DeepEqual(markers, got) {
		t.Fatalf("frontend/src/lib/core-errors.json is out of date\nwant %v\n got %v", got, markers)
	}
}

// frontend/src/lib/core-limits.json holds the note bounds the Task pane counts against while the user
// types; this keeps it equal to the pinned Core's.
func TestFrontendCoreLimitsMatchCore(t *testing.T) {
	var limits map[string]int
	if err := json.Unmarshal([]byte(readFile(t, "../../frontend/src/lib/core-limits.json")), &limits); err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"noteBytes": lcx.MaxThreadNoteBytes, "notes": lcx.MaxThreadNotes, "maxRequestBytes": hostapi.MaxRequestBytes}
	if !reflect.DeepEqual(limits, want) {
		t.Fatalf("frontend/src/lib/core-limits.json is out of date\nwant %v\n got %v", want, limits)
	}
}

// The Desktop bridge's own refusals the page words (desktop-errors.json): the texts are its sentinels'.
func TestFrontendDesktopErrorMarkersMatchTheBridge(t *testing.T) {
	var markers map[string]string
	if err := json.Unmarshal([]byte(readFile(t, "../../frontend/src/lib/desktop-errors.json")), &markers); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"archiveActive": ErrArchiveActive.Error(), "goalTooLarge": ErrGoalTooLarge.Error()}
	if !reflect.DeepEqual(markers, want) {
		t.Fatalf("frontend/src/lib/desktop-errors.json is out of date\nwant %v\n got %v", want, markers)
	}
}

// The page maps a refused Start by its typed reason and re-reads Core's state after an unknown outcome.
// frontend/src/lib/start-refusals.json holds the texts it matches; this test keeps them equal to the
// bridge's and the reason list equal to the reasons the bridge passes through.
func TestFrontendStartRefusalsMatchTheBridge(t *testing.T) {
	var contract struct {
		Prefix         string   `json:"prefix"`
		OutcomeUnknown string   `json:"outcomeUnknown"`
		Reasons        []string `json:"reasons"`
	}
	if err := json.Unmarshal([]byte(readFile(t, "../../frontend/src/lib/start-refusals.json")), &contract); err != nil {
		t.Fatal(err)
	}
	if contract.Prefix != StartRefusedPrefix || contract.OutcomeUnknown != StartOutcomeUnknownText {
		t.Fatalf("start-refusals.json texts = %q %q, want %q %q", contract.Prefix, contract.OutcomeUnknown, StartRefusedPrefix, StartOutcomeUnknownText)
	}
	want := make([]string, 0, len(knownStartRefusals))
	for reason := range knownStartRefusals {
		want = append(want, string(reason))
	}
	sort.Strings(want)
	got := append([]string(nil), contract.Reasons...)
	sort.Strings(got)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("start-refusals.json reasons = %v, want %v", got, want)
	}
}

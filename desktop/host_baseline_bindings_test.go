package main

// The Wails binding surface the frontend is built against, frozen as a reviewed baseline
// (docs/desktop-2.0/host-integration/wails-binding-baseline.json). The Stable Host Contract migration
// (Core host-platform-20261201, HP-P1 Embedded Adapter, later the Daemon Client) replaces what sits
// behind these methods; the page must keep seeing the same methods and the same JSON shapes unless a
// reviewed change updates this baseline. The file records, per bound method, its Go signature, the
// Host Contract domain it migrates to, and every Core-defined type its wire shape reaches - the
// concrete list of runtime types that leak into the UI today.
//
// Regenerate after a deliberate binding or Core change, and review the diff:
//
//	LCX_CORE_SOURCE=<core> scripts/with-local-core.sh go test -run TestHostBaselineWailsBindings . -update-host-baseline

import (
	"bytes"
	"encoding"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/desktop/internal/backend"
	"github.com/edynasty/LumenCortex/desktop/internal/update"
)

var updateHostBaseline = flag.Bool("update-host-baseline", false, "rewrite the Wails binding baseline from the current build")

const hostBaselinePath = "docs/desktop-2.0/host-integration/wails-binding-baseline.json"

// Targets: where a bound method goes once Desktop reaches Core through the Host Contract.
const (
	targetHost            = "host"         // served by the Host Contract (Embedded Adapter, then Daemon Client)
	targetDesktop         = "desktop"      // native window, menu, dialog or local-only check; stays in Desktop
	targetDesktopThenHost = "desktop+host" // a native step (dialog, Finder) around a Host call
)

// hostDomains are the twelve logical domains of HOST_CONTRACT_DESIGN.md §3, plus "desktop" for what is
// not Core's at all.
var hostDomains = map[string]bool{
	"workspace": true, "session": true, "execution": true, "agent": true, "task": true, "events": true,
	"tools": true, "debug": true, "cognitive": true, "configuration": true, "permissions": true, "plugins": true,
	"desktop": true,
}

type bindingClass struct{ domain, target string }

func classes(domain, target string, methods ...string) map[string]bindingClass {
	out := map[string]bindingClass{}
	for _, m := range methods {
		out[m] = bindingClass{domain, target}
	}
	return out
}

// bindingClassification is reviewed by hand: a new bound method fails the test until it is classified.
func bindingClassification() map[string]bindingClass {
	all := map[string]bindingClass{}
	for _, group := range []map[string]bindingClass{
		classes("workspace", targetHost,
			"OpenWorkspace", "GetState", "GetHealth", "ListDir", "SessionListDir", "ReadWorkspaceFile", "SessionReadWorkspaceFile",
			"SearchText", "FindFiles", "SessionSearchText", "SessionFindFiles",
			"GitHistory", "GitCommitDetail",
			"GitStatus", "SessionGitStatus", "GitDiff", "SessionGitDiff", "GitStage", "SessionGitStage",
			"GitUnstage", "SessionGitUnstage", "GitRevert", "SessionGitRevert", "GitCommit", "SessionGitCommit",
			"GitPush", "SessionGitPush",
			"GetSessionRuntime", "InspectSessionWorktree", "RemoveSessionWorktree", "WorktreeConflicts",
			"ListWorktreeVault", "InspectWorktreeVault",
			"WorktreeHandoffPlan", "ApplySessionWorktree", "DeliveryAccess", "PendingWorktreeApply", "VerifyAndApplySessionWorktree", "ResolveWorktreeApply", "DispatchHolds", "ResolveDispatchHold",
			"WriteLeases", "ReleaseWriteLease", "GetFileRevision", "GetEditDiff",
			"StartLSP", "StopLSP", "GetLSPStatus", "GetLSPDiagnosticsStatus",
			"GetDaemonStatus", "DrainDaemon"),
		classes("workspace", targetDesktopThenHost,
			"PickWorkspace", "PickContextFiles", "PickContextDirectory", "RevealInFinder", "SessionRevealInFinder"),
		classes("session", targetHost,
			"ListSessions", "ConfirmSessionMembership", "GetSession", "UpdateSessionUI", "CreateSession",
			"CreateSessionWithRuntime", "CreateHarnessSession", "DeleteSession", "MessagePage", "GetSessionCheckpoints"),
		classes("execution", targetHost,
			"StartAgent", "ContinueAgent", "CancelSubtree", "RunShell",
			"ListHarnesses", "HarnessCatalog", "DiscoverHarness", "HarnessState", "AnswerHarnessPermission",
			"EvalKernels", "CreateEvalKernel", "ExecuteEvalKernel", "InspectEvalKernel", "RestartEvalKernel",
			"ResetEvalKernel", "InterruptEvalKernel", "CloseEvalKernel", "ProcessCensus", "ExecutionResources",
			"ExecutionNotebooks", "ExecutionNotebook", "ExecutionRuntimes", "ExecutionKernels", "ExecutionNotebookRuns",
			"CreateExecutionNotebook", "DeleteExecutionNotebook", "AddExecutionCell",
			"UpdateExecutionCell", "DeleteExecutionCell", "MoveExecutionCell", "RunExecutionCell", "RunExecutionNotebook",
			"InterruptExecutionNotebook", "ResetExecutionKernel", "CloseExecutionKernel", "ExecutionArtifact",
			"StoredExecutionArtifact"),
		classes("execution", targetDesktopThenHost, "ImportExecutionNotebook", "ExportExecutionNotebook"),
		// HP-16 settled by Core 1.6 terminal.* (DESK-W3): the daemon owns the PTY; the Embedded session
		// keeps its Desktop-owned one until the daemon becomes the default.
		classes("execution", targetHost,
			"TerminalStart", "SessionTerminalStart", "TerminalWrite", "TerminalResize", "TerminalClose",
			"ListManagedTerminals", "AttachManagedTerminal", "DetachManagedTerminal"),
		classes("agent", targetHost,
			"GetAgents", "GetAgentPresets", "SaveAgent", "DeleteAgent",
			"GetSubagentTree", "GetEffectivePrompt",
			"RecoveryChildCapabilityStatus", "RecoveryChildPlan", "RecoveryChildEffects", "RecoveryChildInspections",
			"RecoveryChildInspection", "RecoveryChildReadObservation", "RecoveryChildDecision",
			"RecoveryChildInspectCommand", "RecoveryChildReviewCommand", "RecoveryChildReconcileCommand",
			"RecoveryChildAuthorizeCommand", "RecoveryChildRecoverCommand"),
		classes("task", targetHost,
			"StartProposedTask", "GetWorkflowSummary", "GetTaskState", "SetTaskBrief", "EditTaskReference",
			"EditTaskNote", "ThreadNotes", "ResolveThread", "ResetContext",
			"GetSessionChecks", "GetCheckResults", "GetCheckArtifact", "GetVerification",
			"ConfigureHub", "GetHubView", "ControlHub", "RespawnDriftedHubTask", "SendWorkerMessage", "GetWorkerMessages", "GetMuseAccess", "MuseCall"),
		classes("events", targetHost,
			"ResumeRuntimeEvents", "GetEventsHistory",
			"GetRuntimeEventDetails", "StartHubEvents", "StopHubEvents", "WatchSessionEvents", "WatchReplies"),
		classes("tools", targetHost,
			"StartMCP", "StopMCP", "GetMCPStatuses", "GetMCPTools", "RefreshMCPTools",
			"GetSkills", "GetSkillContent", "SaveSkill", "DeleteSkill", "SetSkillEnabled"),
		classes("debug", targetHost,
			"GetAgentDebugSnapshot", "ControlAgentDebug", "GetProgramDebugHost", "GetProgramDebugState",
			"StartProgramDebug", "ControlAndWaitProgramDebug",
			"StopProgramDebug", "TakeoverProgramDebug", "SetProgramBreakpoints", "SetProgramExceptionBreakpoints",
			"InspectProgramDebug", "EvaluateProgramDebug", "ReadProgramDebugOutput", "WatchAgentDebug"),
		classes("cognitive", targetHost, "GetContextGraph", "GetSessionContextWindow"),
		classes("configuration", targetHost,
			"GetConfigState", "SaveConcurrency", "GetProviderCatalogScope", "SaveProviderCatalogScope",
			"GetReasoningFormats", "GetReasoningEfforts", "GetProviderCredentialStatus", "SaveProviderCredential",
			"RemoveProviderCredential", "DiscoverProviderModels", "TestProviderConnection",
			"GetMCPConfigsScope", "SaveMCPConfigScope", "DeleteMCPConfigScope", "GetEvalConfig", "SetDaemonProgramDebugDiscovery",
			"MCPConfigScopeView", "ApplyMCPConfigChange"),
		classes("permissions", targetHost,
			"TrustWorkspace", "ApproveWorkflowGate", "AcceptCheck", "GetToolPermissions", "SaveToolPermissions",
			"SetProgramDebugGrant"),
		classes("plugins", targetHost,
			"Plugins", "SetPluginEnabled", "ImportSources", "ListImportSessions", "PreviewImport", "ImportSession",
			"PluginDeclarativeCatalog", "PluginDeclarativeData", "PluginDeclarativeAction"),
		// The projects the window lists beside the open one, each on its own attachment.
		classes("workspace", targetHost, "ListProjects"),
		classes("session", targetHost, "UpdateListedSession"),
		classes("execution", targetHost, "StopListedSession"),
		classes("permissions", targetHost, "ApproveListedGate"),
		classes("desktop", targetDesktop,
			"GetUpdateState", "UpdateAction",
			"HideWindow", "SetMenuLocale", "TitleBarDoubleClick", "GetBuildInfo", "MissingDirectories",
			"PickNotebookFile", "PickNotebookExportPath", "NoProjectDir", "ShowThread", "ConfigureIsland"),
	} {
		for name, class := range group {
			all[name] = class
		}
	}
	return all
}

type bindingRecord struct {
	Method    string   `json:"method"`
	Params    []string `json:"params"`
	Results   []string `json:"results"`
	Domain    string   `json:"domain"`
	Target    string   `json:"target"`
	CoreTypes []string `json:"coreTypes"`
}

type wireType struct {
	Kind string `json:"kind"`
	// Marshals itself (time.Time, json.RawMessage, ...): its JSON is not its fields.
	CustomJSON bool     `json:"customJSON,omitempty"`
	Fields     []string `json:"fields,omitempty"`
	Elem       string   `json:"elem,omitempty"`
}

// emittedRecord is a Wails event the Go side pushes to the page.
type emittedRecord struct {
	Event     string   `json:"event"`
	Payload   string   `json:"payload"`
	Domain    string   `json:"domain"`
	Target    string   `json:"target"`
	CoreTypes []string `json:"coreTypes"`
}

type bindingBaseline struct {
	Schema   int                 `json:"schema"`
	Note     string              `json:"note"`
	Bindings []bindingRecord     `json:"bindings"`
	Emitted  []emittedRecord     `json:"emitted"`
	Types    map[string]wireType `json:"types"`
}

// emittedEvents are the events App sends with EventsEmit (app.go, app_agents_hub.go, app_events.go,
// app_terminal.go, menu.go).
// Reflection cannot see a send, so TestHostBaselineEmitSites reads the sources for them.
var emittedEvents = []struct {
	event   string
	payload reflect.Type
	class   bindingClass
}{
	{hubEventName, reflect.TypeOf(backend.HubEventNotice{}), bindingClass{"events", targetHost}},
	// The window's watched-session stream (WatchSessionEvents, DT-08): runtime events read through the
	// daemon's events.subscribe, forwarded one by one.
	{runtimeEventName, reflect.TypeOf(runtimeEvent{}), bindingClass{"events", targetHost}},
	// The live replies of the threads the window shows (WatchReplies): session.reply.watch, forwarded
	// item by item and never stored.
	{replyEventName, reflect.TypeOf(backend.ReplyNotice{}), bindingClass{"events", targetHost}},
	// The threads and runs of each listed project (ListProjects), whenever they changed.
	{projectEventName, reflect.TypeOf(backend.ProjectState{}), bindingClass{"workspace", targetHost}},
	// A thread the user opened from the native island (app_island.go).
	{islandEventName, reflect.TypeOf(IslandTarget{}), bindingClass{"desktop", targetDesktop}},
	{terminalOutputEvent, reflect.TypeOf(TerminalOutput{}), bindingClass{"execution", targetHost}},
	{terminalExitEvent, reflect.TypeOf(TerminalExit{}), bindingClass{"execution", targetHost}},
	{menuCommandEvent, reflect.TypeOf(""), bindingClass{"desktop", targetDesktop}},
	{updateEventName, reflect.TypeOf(update.State{}), bindingClass{"desktop", targetDesktop}},
}

const (
	coreModulePrefix    = "github.com/edynasty/LumenCortex/"
	desktopModulePrefix = "github.com/edynasty/LumenCortex/desktop/"
)

func shortPackage(path string) string {
	switch {
	case path == "main" || path == strings.TrimSuffix(desktopModulePrefix, "/"):
		return "desktop/main"
	case strings.HasPrefix(path, desktopModulePrefix):
		return "desktop/" + strings.TrimPrefix(strings.TrimPrefix(path, desktopModulePrefix), "internal/")
	case strings.HasPrefix(path, coreModulePrefix):
		return "core/" + strings.TrimPrefix(path, coreModulePrefix)
	}
	return path
}

// shortName also shortens package paths inside generic type arguments.
func shortName(name string) string {
	name = strings.ReplaceAll(name, desktopModulePrefix+"internal/", "desktop/")
	name = strings.ReplaceAll(name, desktopModulePrefix, "desktop/")
	return strings.ReplaceAll(name, coreModulePrefix, "core/")
}

func typeName(t reflect.Type) string {
	if t.Name() == "" {
		switch t.Kind() {
		case reflect.Pointer:
			return "*" + typeName(t.Elem())
		case reflect.Slice:
			return "[]" + typeName(t.Elem())
		case reflect.Array:
			return fmt.Sprintf("[%d]%s", t.Len(), typeName(t.Elem()))
		case reflect.Map:
			return "map[" + typeName(t.Key()) + "]" + typeName(t.Elem())
		case reflect.Interface:
			if t.NumMethod() == 0 {
				return "any"
			}
		}
		return shortName(t.String())
	}
	if t.PkgPath() == "" {
		return t.Name()
	}
	return shortPackage(t.PkgPath()) + "." + shortName(t.Name())
}

var (
	jsonMarshaler = reflect.TypeOf((*json.Marshaler)(nil)).Elem()
	textMarshaler = reflect.TypeOf((*encoding.TextMarshaler)(nil)).Elem()
	errorType     = reflect.TypeOf((*error)(nil)).Elem()
)

func customJSON(t reflect.Type) bool {
	return t.Implements(jsonMarshaler) || t.Implements(textMarshaler) ||
		reflect.PointerTo(t).Implements(jsonMarshaler) || reflect.PointerTo(t).Implements(textMarshaler)
}

// wireGraph records the JSON shape of every named type the bound methods send or receive, and which
// named types each one directly serializes through.
type wireGraph struct {
	types map[string]wireType
	refs  map[string][]string
}

// named returns the named types a value of t directly serializes through, recording each of them.
func (g *wireGraph) named(t reflect.Type) []string {
	if t.Name() == "" || t.PkgPath() == "" {
		switch t.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array:
			return g.named(t.Elem())
		case reflect.Map:
			return append(g.named(t.Key()), g.named(t.Elem())...)
		case reflect.Struct:
			var out []string
			for i := range t.NumField() {
				out = append(out, g.named(t.Field(i).Type)...)
			}
			return out
		}
		return nil
	}
	name := typeName(t)
	if _, seen := g.types[name]; !seen {
		g.record(name, t)
	}
	return []string{name}
}

func (g *wireGraph) record(name string, t reflect.Type) {
	entry := wireType{Kind: t.Kind().String()}
	if customJSON(t) {
		entry.CustomJSON = true
		g.types[name] = entry
		return
	}
	g.types[name] = entry // a placeholder ends recursion through cyclic types
	var refs []string
	switch t.Kind() {
	case reflect.Struct:
		for i := range t.NumField() {
			field := t.Field(i)
			tag := field.Tag.Get("json")
			if tag == "-" || (!field.IsExported() && !field.Anonymous) {
				continue
			}
			jsonName, opts, _ := strings.Cut(tag, ",")
			if field.Anonymous && jsonName == "" {
				embedded := field.Type
				if embedded.Kind() == reflect.Pointer {
					embedded = embedded.Elem()
				}
				if embedded.Kind() == reflect.Struct {
					entry.Fields = append(entry.Fields, "(embedded) "+typeName(field.Type))
					refs = append(refs, g.named(field.Type)...)
					continue
				}
			}
			if !field.IsExported() {
				continue
			}
			if jsonName == "" {
				jsonName = field.Name
			}
			line := jsonName + " " + typeName(field.Type)
			if opts != "" {
				line += " ," + opts
			}
			entry.Fields = append(entry.Fields, line)
			refs = append(refs, g.named(field.Type)...)
		}
	case reflect.Slice, reflect.Array, reflect.Map, reflect.Pointer:
		entry.Elem = typeName(t.Elem())
		refs = append(refs, g.named(t.Elem())...)
		if t.Kind() == reflect.Map {
			refs = append(refs, g.named(t.Key())...)
		}
	}
	g.types[name] = entry
	g.refs[name] = refs
}

// reach adds every named type reachable from roots to reached.
func (g *wireGraph) reach(roots []string, reached map[string]bool) {
	for _, name := range roots {
		if reached[name] {
			continue
		}
		reached[name] = true
		g.reach(g.refs[name], reached)
	}
}

func currentBindingBaseline(t *testing.T) bindingBaseline {
	t.Helper()
	classification := bindingClassification()
	graph := &wireGraph{types: map[string]wireType{}, refs: map[string][]string{}}
	app := reflect.TypeOf(&App{})
	baseline := bindingBaseline{
		Schema: 1,
		Note: "Generated by host_baseline_bindings_test.go; domain/target are the reviewed classification. " +
			"coreTypes lists the Core-defined named types each method's JSON reaches (the runtime types the UI sees today).",
		Types: graph.types,
	}
	for i := range app.NumMethod() {
		method := app.Method(i)
		if probeBuild && strings.HasPrefix(method.Name, "Probe") {
			continue
		}
		class, ok := classification[method.Name]
		if !ok {
			t.Errorf("App.%s is bound but has no Host Contract classification in bindingClassification", method.Name)
		}
		record := bindingRecord{Method: method.Name, Domain: class.domain, Target: class.target, Params: []string{}, Results: []string{}, CoreTypes: []string{}}
		reached := map[string]bool{}
		for j := 1; j < method.Type.NumIn(); j++ {
			record.Params = append(record.Params, typeName(method.Type.In(j)))
			graph.reach(graph.named(method.Type.In(j)), reached)
		}
		for j := range method.Type.NumOut() {
			out := method.Type.Out(j)
			record.Results = append(record.Results, typeName(out))
			if out != errorType {
				graph.reach(graph.named(out), reached)
			}
		}
		for name := range reached {
			if strings.HasPrefix(name, "core/") {
				record.CoreTypes = append(record.CoreTypes, name)
			}
		}
		sort.Strings(record.CoreTypes)
		baseline.Bindings = append(baseline.Bindings, record)
	}
	sort.Slice(baseline.Bindings, func(i, j int) bool { return baseline.Bindings[i].Method < baseline.Bindings[j].Method })
	for _, emitted := range emittedEvents {
		reached := map[string]bool{}
		graph.reach(graph.named(emitted.payload), reached)
		record := emittedRecord{Event: emitted.event, Payload: typeName(emitted.payload), Domain: emitted.class.domain, Target: emitted.class.target, CoreTypes: []string{}}
		for name := range reached {
			if strings.HasPrefix(name, "core/") {
				record.CoreTypes = append(record.CoreTypes, name)
			}
		}
		sort.Strings(record.CoreTypes)
		baseline.Emitted = append(baseline.Emitted, record)
	}
	for name := range classification {
		if _, ok := app.MethodByName(name); !ok {
			t.Errorf("bindingClassification classifies %s, which App does not bind", name)
		}
	}
	return baseline
}

func encodeBaseline(t *testing.T, baseline bindingBaseline) []byte {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(baseline); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestHostBaselineWailsBindings fails when a bound method, its signature, its classification or the JSON
// shape of anything it sends or receives differs from the reviewed baseline. Every such difference is a
// change the page sees; under the Host Contract migration the adapter must keep it unchanged.
func TestHostBaselineWailsBindings(t *testing.T) {
	baseline := currentBindingBaseline(t)
	for _, record := range baseline.Bindings {
		if record.Domain != "" && !hostDomains[record.Domain] {
			t.Errorf("App.%s: unknown domain %q", record.Method, record.Domain)
		}
	}
	got := encodeBaseline(t, baseline)
	if *updateHostBaseline {
		if err := os.WriteFile(hostBaselinePath, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(hostBaselinePath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(got, want) {
		return
	}
	var frozen bindingBaseline
	if err := json.Unmarshal(want, &frozen); err != nil {
		t.Fatalf("%s: %v", hostBaselinePath, err)
	}
	for _, diff := range baselineDiff(frozen, baseline) {
		t.Error(diff)
	}
	t.Errorf("the Wails binding surface differs from %s; if the change is deliberate, regenerate with -update-host-baseline and review the diff", hostBaselinePath)
}

func baselineDiff(frozen, current bindingBaseline) []string {
	var out []string
	old := map[string]bindingRecord{}
	for _, record := range frozen.Bindings {
		old[record.Method] = record
	}
	seen := map[string]bool{}
	for _, record := range current.Bindings {
		seen[record.Method] = true
		before, ok := old[record.Method]
		switch {
		case !ok:
			out = append(out, "new binding "+record.Method)
		case !reflect.DeepEqual(before, record):
			out = append(out, fmt.Sprintf("binding %s changed: %+v -> %+v", record.Method, before, record))
		}
	}
	for name := range old {
		if !seen[name] {
			out = append(out, "removed binding "+name)
		}
	}
	if !reflect.DeepEqual(frozen.Emitted, current.Emitted) {
		out = append(out, fmt.Sprintf("emitted events changed: %+v -> %+v", frozen.Emitted, current.Emitted))
	}
	for name, shape := range current.Types {
		before, ok := frozen.Types[name]
		switch {
		case !ok:
			out = append(out, "new wire type "+name)
		case !reflect.DeepEqual(before, shape):
			out = append(out, fmt.Sprintf("wire type %s changed: %+v -> %+v", name, before, shape))
		}
	}
	for name := range frozen.Types {
		if _, ok := current.Types[name]; !ok {
			out = append(out, "removed wire type "+name)
		}
	}
	sort.Strings(out)
	return out
}

// emitSites are, keyed by file and in source order, the event argument of every EventsEmit and terminal
// emit call, and every use of the App's emit wrappers ("via <wrapper>"; emitTerminal takes any event
// name). A new pushed event, or an existing one sent from a new place, must be added here and to
// emittedEvents (and so to the baseline) on purpose.
var emitSites = map[string][]string{
	"app.go":                   {"updateEventName", "via emitTerminal", "via emitHubEvent", "hubEventName", "replyEventName", "projectEventName"},
	"app_agents_hub.go":        {"via emitHubEvent"},
	"app_context_inspector.go": {"event"}, // emitTerminal itself: the terminal manager's sink, fed only by app_terminal.go
	"app_events.go":            {"runtimeEventName"},
	"app_island.go":            {"islandEventName"},
	"menu.go":                  {"menuCommandEvent"},
	// The daemon session's managed terminals (DESK-W3 PTY) reuse the same two events: output, gap and
	// exit of a terminal.output stream, then its own exit.
	"app_terminal.go": {"terminalOutputEvent", "terminalOutputEvent", "terminalExitEvent", "terminalOutputEvent",
		"terminalExitEvent"},
}

func TestHostBaselineEmitSites(t *testing.T) {
	sends := regexp.MustCompile(`(?:wailsruntime\.EventsEmit\(\s*[^,]+,|\bm\.emit\()\s*([^,)]+)|\b(?:a|app)\.(emitTerminal|emitHubEvent)\b`)
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range sends.FindAllSubmatch(src, -1) {
			site := strings.TrimSpace(string(m[1]))
			if len(m[2]) > 0 {
				site = "via " + string(m[2])
			}
			got[file] = append(got[file], site)
		}
	}
	if !reflect.DeepEqual(got, emitSites) {
		t.Fatalf("the App's pushed events changed: sources send %v, baseline knows %v; update emitSites, emittedEvents and the baseline together", got, emitSites)
	}
	backendSrc, err := filepath.Glob(filepath.Join("internal", "backend", "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range backendSrc {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(file, "_test.go") && bytes.Contains(src, []byte("wails/v2")) {
			t.Fatalf("%s talks to Wails; only the App pushes events to the page", file)
		}
	}
}

// TestHostBaselineManifestsListTheSameBindings keeps the migration manifests in step (HBS08-NEON-F05):
// the frontend call map (generated by scripts/host-baseline/frontend-call-map.mjs) and the direct
// allowlist name exactly the bound methods of the Wails baseline. A binding missing from either hides a
// caller or a direct Core use from the migration list; regenerate the map after a binding change.
func TestHostBaselineManifestsListTheSameBindings(t *testing.T) {
	methods := func(path, list, field string) []string {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]json.RawMessage
		var rows []map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if err := json.Unmarshal(doc[list], &rows); err != nil {
			t.Fatalf("%s.%s: %v", path, list, err)
		}
		var out []string
		for _, row := range rows {
			name, _ := row[field].(string)
			out = append(out, name)
		}
		sort.Strings(out)
		return out
	}
	want := methods(hostBaselinePath, "bindings", "method")
	for _, check := range []struct{ path, list, field string }{
		{"docs/desktop-2.0/host-integration/frontend-call-map.json", "bindings", "method"},
		{hostAllowlistPath, "entries", "binding"},
	} {
		if got := methods(check.path, check.list, check.field); !reflect.DeepEqual(got, want) {
			t.Errorf("%s lists %d bindings, the baseline %d; missing or extra: %v", check.path, len(got), len(want), symmetricDiff(got, want))
		}
	}
}

func symmetricDiff(a, b []string) []string {
	count := map[string]int{}
	for _, name := range a {
		count[name]++
	}
	for _, name := range b {
		count[name]--
	}
	var out []string
	for name, n := range count {
		if n != 0 {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

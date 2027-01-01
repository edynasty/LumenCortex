package main

// The Embedded transition register (DT-04 §16): for every Wails binding, the Core functions and
// methods its code actually calls, transitively through the backend, outside the Host contract
// (hostapi / hostclient). The record is docs/desktop-2.0/host-integration/direct-allowlist.json; this
// test type-checks the real sources and compares, so a binding counted as migrated cannot keep an
// Engine call in a helper, and a new direct call cannot appear unregistered.
//
// The walk counts named functions used as values, including method expressions and generic
// instantiations. A reference to a package variable conservatively reaches its whole initializer:
// even a binding that only inspects an operation table is charged for all its callbacks.
//
// What the walk does not see (HBS08-NEON-F06): a call through a dynamically assigned field or variable
// (startIntentHook, presentationWriteHook, rowReadHook, worktreeCreateStageHook, deleteDispatchHook,
// daemonImportCommitHook, finderOpenHook, afterBackendOpenHook, afterHubSubscribeHook, eventKnown,
// emitHubEvent, emitRuntimeEvent, stopHubEvents, openFilesDialog, openDirectoryDialog, and the island's
// start, open and approve, which are the native panel, the window and ApproveListedGate), through an
// interface method is not followed to its target. Such a seam must not call Core outside the Host
// contract on the production path: today each is nil in production (test hooks), a Desktop-only
// predicate, a Wails event emitter or dialog, or the stop of a Desktop-owned stream goroutine. A new one
// needs the same review, recorded here, because this test cannot catch it. The HB-S08 review audited
// each by hand at 255cba5 and round-2 remediation; DT-08 removed the Embedded seams (providerHook,
// debugRebuildHook, attachWorktreeHook, credentialStore) with the Embedded session.
//
// The update worker's callbacks only emit Desktop state, quit Wails, hand off a verified bundle,
// and call updateDaemon for the pinned, non-forcing UDS drain. No in-process Core operations.
//
// Core rules (coreRules below) are the other exception: a few functions of Core's config package that
// Desktop runs in its own process as shared rule code (the schema's names and limits, reference
// parsing, the built-in agent table, the reasoning tables). They own no Core state, never reach the
// Engine, the store or the daemon, and the daemon re-applies each rule on its own write. Each one is
// listed with its reason; a binding's ruleCalls are computed like its coreCalls, and any other Core
// function stays a coreCall.
//
// Regenerate the computed calls (classifications are kept) after a deliberate change, and review:
//
//	LCX_CORE_SOURCE=<core> scripts/with-local-core.sh go test -run TestHostDirectAllowlist . -update-host-allowlist

import (
	"bytes"
	"encoding/json"
	"flag"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

var updateHostAllowlist = flag.Bool("update-host-allowlist", false, "rewrite the computed Core calls of the direct allowlist")

const hostAllowlistPath = "docs/desktop-2.0/host-integration/direct-allowlist.json"

const (
	desktopModule = "github.com/edynasty/LumenCortex/desktop"
	coreModule    = "github.com/edynasty/LumenCortex"
)

// Classifications of DT-04 §16. CORE_RULES (DT-08) is a binding answered from Core rules alone, with
// no Host call and no other Core call.
var allowlistClasses = map[string]bool{
	"MIGRATED_HOST": true, "EMBEDDED_TRANSITION": true, "DEFERRED_P2": true, "DEFERRED_P3": true, "DEFERRED_P4": true,
	"P4_DEFERRED_DEBUG_START": true, "DESKTOP_ONLY": true, "UNUSED": true, "BLOCKED": true, "CORE_RULES": true,
}

// coreRules are the Core functions Desktop may run in process as shared rule code (see the file
// comment), each with why it is not Core state. Only functions of Core's config package qualify.
var coreRules = map[string]string{
	"(config.Effort).IsLevel":            "the effort levels of the schema; the daemon validates the effort of each start again",
	"(*config.Concurrency).Limits":       "the schema's default concurrency limits, computed from constants",
	"config.GlobalDir":                   "names where the global file is (XDG_CONFIG_HOME or ~/.config) for display; reads no file",
	"config.EnvName":                     "parses an env:NAME credential reference",
	"config.SecretName":                  "parses a secret:NAME credential reference",
	"config.NormalizePackage":            "normalizes a provider package name before the daemon's config.patch validates it again",
	"config.ValidateProviderReasoning":   "checks a provider's reasoning format against the schema's tables before config.patch, which checks again",
	"(config.AgentInfo).ForConversation": "whether an agent use is offered for a conversation, from the agent table",
	"(config.Effective).Agent":           "looks an agent up in the configuration the daemon returned (config.get)",
	"config.IsBuiltinAgent":              "the built-in agent names",
	"(config.ModelRef).Split":            "splits a provider/model reference",
	"config.EffortLevels":                "the schema's effort levels",
	"config.ReasoningFormats":            "the reasoning formats a provider package accepts",
	"config.ReasoningEfforts":            "the efforts a reasoning format accepts",
	"config.OMPConfigPath":               "names the user's oh-my-pi config file (not LumenCortex state)",
	"config.ResolveAgentPresets":         "agent presets: Core's preset table plus model roles read from the user's oh-my-pi config, read-only; never LumenCortex configuration or credentials",
}

type allowlistEntry struct {
	Binding        string `json:"binding"`
	Classification string `json:"classification"`
	Domain         string `json:"domain"`
	// CoreCalls is computed: every Core function or method the binding reaches outside the contract.
	CoreCalls []string `json:"coreCalls"`
	// HostCalls is computed: the contract calls (hostclient) the binding reaches.
	HostCalls []string `json:"hostCalls,omitempty"`
	// RuleCalls is computed: the Core rules (coreRules) the binding reaches.
	RuleCalls []string `json:"ruleCalls,omitempty"`
	// TransitionCalls are the CoreCalls a MIGRATED_HOST binding may still make, each with its reason.
	TransitionCalls map[string]string `json:"transitionCalls,omitempty"`
	Reason          string            `json:"reason"`
	Precondition    string            `json:"precondition,omitempty"`
	EmbeddedOnly    bool              `json:"embeddedOnly"`
	TargetPhase     string            `json:"targetPhase"`
	RetireSlice     string            `json:"retireSlice"`
}

type allowlistFile struct {
	Schema  int              `json:"schema"`
	Note    string           `json:"note"`
	Entries []allowlistEntry `json:"entries"`
}

type listedPackage struct {
	ImportPath string
	Dir        string
	GoFiles    []string
	CgoFiles   []string
	Export     string
}

// loadDesktopPackages type-checks the main package and the backend from source, importing everything
// else from the export data `go list -export` built for this exact module graph.
func loadDesktopPackages(t *testing.T) (*token.FileSet, map[string]*ast.Package, map[string]*types.Info) {
	t.Helper()
	cmd := exec.Command("go", "list", "-export", "-deps", "-json", ".")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, stderr.String())
	}
	exports := map[string]string{}
	sources := map[string]listedPackage{}
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p listedPackage
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		exports[p.ImportPath] = p.Export
		if p.ImportPath == desktopModule || p.ImportPath == desktopModule+"/internal/backend" {
			sources[p.ImportPath] = p
		}
	}
	fset := token.NewFileSet()
	imp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		return os.Open(exports[path])
	})
	files := map[string]*ast.Package{}
	infos := map[string]*types.Info{}
	for _, path := range []string{desktopModule + "/internal/backend", desktopModule} {
		p := sources[path]
		pkg := &ast.Package{Files: map[string]*ast.File{}}
		var list []*ast.File
		for _, name := range append(p.GoFiles, p.CgoFiles...) {
			f, err := parser.ParseFile(fset, filepath.Join(p.Dir, name), nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			pkg.Files[name] = f
			list = append(list, f)
		}
		info := &types.Info{Uses: map[*ast.Ident]types.Object{}, Defs: map[*ast.Ident]types.Object{}}
		conf := types.Config{Importer: imp, FakeImportC: true}
		if _, err := conf.Check(path, fset, list, info); err != nil {
			t.Fatalf("type-check %s: %v", path, err)
		}
		files[path] = pkg
		infos[path] = info
	}
	return fset, files, infos
}

func coreFuncName(fn *types.Func) string {
	return strings.ReplaceAll(fn.FullName(), coreModule+"/", "")
}

type hostEdges struct {
	calls        []*types.Func
	initializers []string
}

// Walk identifiers, not just CallExpr.Fun: an operation factory may take a method
// expression as an argument and invoke it later inside a returned closure.
func hostReferences(info *types.Info, root ast.Node) hostEdges {
	var edges hostEdges
	for n := range ast.Preorder(root) {
		id, ok := n.(*ast.Ident)
		if !ok {
			continue
		}
		switch obj := info.Uses[id].(type) {
		case *types.Func:
			edges.calls = append(edges.calls, obj.Origin())
		case *types.Var:
			if pkg := obj.Pkg(); pkg != nil && obj.Parent() == pkg.Scope() {
				edges.initializers = append(edges.initializers, pkg.Path()+"."+obj.Name())
			}
		}
	}
	return edges
}

// callGraph keys functions and package variables by qualified name so that a
// reference imported from export data resolves to the corresponding source body.
func callGraph(files map[string]*ast.Package, infos map[string]*types.Info) (map[string]hostEdges, []string) {
	graph := map[string]hostEdges{}
	var bindings []string
	for path, pkg := range files {
		info := infos[path]
		// InitOrder pairs each package-level ValueSpec name with its initializer,
		// including grouped declarations and multi-result factory calls.
		for _, init := range info.InitOrder {
			edges := hostReferences(info, init.Rhs)
			for _, v := range init.Lhs {
				graph[path+"."+v.Name()] = edges
			}
		}
		for _, f := range pkg.Files {
			for _, decl := range f.Decls {
				fd, ok := decl.(*ast.FuncDecl)
				if !ok || fd.Body == nil {
					continue
				}
				fn := info.Defs[fd.Name].(*types.Func)
				graph[fn.FullName()] = hostReferences(info, fd.Body)
				if path == desktopModule && fd.Recv != nil && types.ExprString(fd.Recv.List[0].Type) == "*App" && fd.Name.IsExported() {
					bindings = append(bindings, fd.Name.Name)
				}
			}
		}
	}
	sort.Strings(bindings)
	return graph, bindings
}

// reach collects, from root, the Core calls outside the contract, the hostclient calls and the Core
// rules.
func reach(graph map[string]hostEdges, root string) (core, hostCalls, rules []string) {
	seen := map[string]bool{}
	coreSet, hostSet, ruleSet := map[string]bool{}, map[string]bool{}, map[string]bool{}
	var walk func(string)
	walk = func(name string) {
		if seen[name] {
			return
		}
		seen[name] = true
		edges := graph[name]
		for _, initializer := range edges.initializers {
			walk(initializer)
		}
		for _, fn := range edges.calls {
			pkg := ""
			if fn.Pkg() != nil {
				pkg = fn.Pkg().Path()
			}
			switch {
			case pkg == coreModule+"/hostclient":
				hostSet[coreFuncName(fn)] = true
			case pkg == coreModule+"/hostapi":
				// contract types and helpers
			case pkg == coreModule+"/config" && coreRules[coreFuncName(fn)] != "":
				ruleSet[coreFuncName(fn)] = true
			case pkg == desktopModule || strings.HasPrefix(pkg, desktopModule+"/"):
				walk(fn.FullName())
			case pkg == coreModule || strings.HasPrefix(pkg, coreModule+"/"):
				coreSet[coreFuncName(fn)] = true
			}
		}
	}
	walk(root)
	for k := range coreSet {
		core = append(core, k)
	}
	for k := range hostSet {
		hostCalls = append(hostCalls, k)
	}
	for k := range ruleSet {
		rules = append(rules, k)
	}
	sort.Strings(core)
	sort.Strings(hostCalls)
	sort.Strings(rules)
	return core, hostCalls, rules
}

type hostFixtureImporter struct{ runtime *types.Package }

func (i hostFixtureImporter) Import(path string) (*types.Package, error) {
	if path != i.runtime.Path() {
		return nil, os.ErrNotExist
	}
	return i.runtime, nil
}

func TestHostCallGraphOperationTable(t *testing.T) {
	fset := token.NewFileSet()
	parse := func(name, src string) *ast.File {
		t.Helper()
		file, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		return file
	}
	// Only type-check the forbidden calls. No Core runtime is imported or executed.
	runtimeFile := parse("runtime.go", `package runtime
		type Engine struct{}
		func (*Engine) Run() {}
		func FactoryOnly() {}
		func Hidden() {}
		func Unrelated() {}`)
	var conf types.Config
	runtimePkg, err := conf.Check(coreModule+"/runtime", fset, []*ast.File{runtimeFile}, nil)
	if err != nil {
		t.Fatal(err)
	}
	file := parse("app.go", `package main
		import "`+coreModule+`/runtime"
		type App struct{}
		type operation struct { invoke func(*runtime.Engine) }
		func wrap[A, B any](call func(*runtime.Engine)) operation {
			return operation{invoke: func(e *runtime.Engine) { runtime.FactoryOnly(); call(e) }}
		}
		var operations, unused = map[string]operation{
			"direct": {invoke: func(*runtime.Engine) { runtime.Hidden() }},
			"method": wrap[int, string]((*runtime.Engine).Run),
		}, runtime.Unrelated
		func (*App) MuseCall(key string, e *runtime.Engine) { operations[key].invoke(e) }`)
	conf.Importer = hostFixtureImporter{runtimePkg}
	info := &types.Info{Uses: map[*ast.Ident]types.Object{}, Defs: map[*ast.Ident]types.Object{}}
	if _, err := conf.Check(desktopModule, fset, []*ast.File{file}, info); err != nil {
		t.Fatal(err)
	}
	pkg := &ast.Package{Files: map[string]*ast.File{"app.go": file}}
	graph, _ := callGraph(map[string]*ast.Package{desktopModule: pkg}, map[string]*types.Info{desktopModule: info})
	core, _, _ := reach(graph, "(*"+desktopModule+".App).MuseCall")
	if strings.Join(core, ",") != "(*runtime.Engine).Run,runtime.FactoryOnly,runtime.Hidden" {
		t.Fatalf("reachable direct Core calls through the operation table: %v", core)
	}
}

func TestHostDirectAllowlist(t *testing.T) {
	_, files, infos := loadDesktopPackages(t)
	graph, bindings := callGraph(files, infos)
	computed := map[string]allowlistEntry{}
	for _, b := range bindings {
		core, hostCalls, rules := reach(graph, "(*"+desktopModule+".App)."+b)
		computed[b] = allowlistEntry{Binding: b, CoreCalls: core, HostCalls: hostCalls, RuleCalls: rules}
	}
	muse := computed["MuseCall"]
	if len(muse.CoreCalls) != 0 {
		t.Errorf("MuseCall: operation table bypasses the Host: %v", muse.CoreCalls)
	}
	for _, method := range []string{
		"BotSoulGet", "BotChatSend", "NotificationChannelTest", "CommandReceipt", "WorkspaceList",
		"GoalGetV2", "GoalBudgetGetV2", "GoalBudgetUpdateV2", "DelegationPrepare", "DelegationAuthorize", "DelegationRevoke", "DelegationList",
		"GoalCreateV2", "DispatchPrepareOrderV2", "DispatchWorkOrderV2", "DispatchAuthorizeV2", "DispatchRevokeV2", "DispatchStartV2", "DispatchEvidenceV2",
		"GoalCreateDelivery", "DispatchMerge", "DispatchMerges", "DispatchCancelMerge", "DispatchResolveMerge",
	} {
		if !contains(muse.HostCalls, "(*hostclient.Client)."+method) {
			t.Errorf("MuseCall: operation table no longer reaches hostclient.Client.%s", method)
		}
	}

	for binding, method := range map[string]string{
		"DispatchHolds": "WorktreesDispatchHolds", "ResolveDispatchHold": "WorktreesResolveDispatchHold", "RespawnDriftedHubTask": "HubRespawnDriftedTask",
		"PendingWorktreeApply":          "WorktreesPendingApply",
		"VerifyAndApplySessionWorktree": "WorktreesVerifyAndApply",
		"ResolveWorktreeApply":          "WorktreesResolveApply",
	} {
		e := computed[binding]
		sdk := "(*hostclient.Client)." + method
		if len(e.CoreCalls) != 0 || !contains(e.HostCalls, sdk) || contains(muse.HostCalls, sdk) {
			t.Errorf("%s must use its attached SDK command outside MuseCall: core=%v host=%v", binding, e.CoreCalls, e.HostCalls)
		}
	}
	raw, err := os.ReadFile(hostAllowlistPath)
	if err != nil && !*updateHostAllowlist {
		t.Fatal(err)
	}
	var file allowlistFile
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &file); err != nil {
			t.Fatal(err)
		}
	}
	recorded := map[string]allowlistEntry{}
	for _, e := range file.Entries {
		recorded[e.Binding] = e
	}

	if *updateHostAllowlist {
		file.Schema = 1
		file.Entries = nil
		for _, b := range bindings {
			e := recorded[b]
			e.Binding, e.CoreCalls, e.HostCalls, e.RuleCalls = b, computed[b].CoreCalls, computed[b].HostCalls, computed[b].RuleCalls
			if e.CoreCalls == nil {
				e.CoreCalls = []string{}
			}
			if e.Classification == "" {
				e.Classification = "UNCLASSIFIED"
			}
			file.Entries = append(file.Entries, e)
		}
		out, err := json.MarshalIndent(file, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(hostAllowlistPath, append(out, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}

	for _, b := range bindings {
		e, ok := recorded[b]
		if !ok {
			t.Errorf("%s: bound but not registered", b)
			continue
		}
		c := computed[b]
		if strings.Join(e.CoreCalls, ",") != strings.Join(c.CoreCalls, ",") || strings.Join(e.HostCalls, ",") != strings.Join(c.HostCalls, ",") || strings.Join(e.RuleCalls, ",") != strings.Join(c.RuleCalls, ",") {
			t.Errorf("%s: registered core=%v host=%v rules=%v, the source calls core=%v host=%v rules=%v", b, e.CoreCalls, e.HostCalls, e.RuleCalls, c.CoreCalls, c.HostCalls, c.RuleCalls)
		}
		if !allowlistClasses[e.Classification] {
			t.Errorf("%s: classification %q", b, e.Classification)
		}
		if e.Reason == "" || e.TargetPhase == "" || e.RetireSlice == "" {
			t.Errorf("%s: reason, target phase and retire slice are required", b)
		}
		switch e.Classification {
		case "MIGRATED_HOST":
			if len(c.HostCalls) == 0 {
				t.Errorf("%s: migrated but reaches no Host call", b)
			}
			for _, call := range c.CoreCalls {
				if e.TransitionCalls[call] == "" {
					t.Errorf("%s: migrated but still calls %s outside the Host without a registered reason", b, call)
				}
			}
		case "DESKTOP_ONLY":
			if len(c.CoreCalls) != 0 || len(c.HostCalls) != 0 || len(c.RuleCalls) != 0 {
				t.Errorf("%s: Desktop-only but calls Core: %v %v %v", b, c.CoreCalls, c.HostCalls, c.RuleCalls)
			}
		case "CORE_RULES":
			if len(c.CoreCalls) != 0 || len(c.HostCalls) != 0 || len(c.RuleCalls) == 0 {
				t.Errorf("%s: Core rules only, but calls core=%v host=%v rules=%v", b, c.CoreCalls, c.HostCalls, c.RuleCalls)
			}
		}
		for call := range e.TransitionCalls {
			if e.Classification != "MIGRATED_HOST" {
				t.Errorf("%s: transition calls are only for a migrated binding", b)
			}
			if !contains(c.CoreCalls, call) {
				t.Errorf("%s: registered transition call %s is no longer made", b, call)
			}
		}
	}
	for b := range recorded {
		if _, ok := computed[b]; !ok {
			t.Errorf("%s: registered but no longer bound", b)
		}
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

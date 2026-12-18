package main

// The Embedded transition register (DT-04 §16): for every Wails binding, the Core functions and
// methods its code actually calls, transitively through the backend, outside the Host contract
// (hostapi / hostclient). The record is docs/desktop-2.0/host-integration/direct-allowlist.json; this
// test type-checks the real sources and compares, so a binding counted as migrated cannot keep an
// Engine call in a helper, and a new direct call cannot appear unregistered.
//
// What the walk does not see (HBS08-NEON-F06): a call through a function-typed field or variable
// (startIntentHook, presentationWriteHook, rowReadHook, providerHook, debugRebuildHook,
// attachWorktreeHook, worktreeCreateStageHook, afterBackendOpenHook, afterHubSubscribeHook, eventKnown,
// openFilesDialog, openDirectoryDialog), through an interface method (credentialStore) or of a generic
// function instantiated with several type arguments (*ast.IndexListExpr) is not followed to its target.
// Such a seam must not call Core outside the Host contract on the production path: today each is nil
// in production (test hooks), a Desktop-only predicate, or Core's own credential store handed to the
// provider factory (HB-D09). A new one needs the same review, recorded here, because this test cannot
// catch it. The HB-S08 review audited each by hand at 255cba5 and round-2 remediation.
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
	desktopModule = "github.com/edynasty/LumenCortex-Desktop"
	coreModule    = "github.com/edynasty/LumenCortex"
)

// Classifications of DT-04 §16.
var allowlistClasses = map[string]bool{
	"MIGRATED_HOST": true, "EMBEDDED_TRANSITION": true, "DEFERRED_P2": true, "DEFERRED_P3": true, "DEFERRED_P4": true,
	"P4_DEFERRED_DEBUG_START": true, "DESKTOP_ONLY": true, "UNUSED": true, "BLOCKED": true,
}

type allowlistEntry struct {
	Binding        string `json:"binding"`
	Classification string `json:"classification"`
	Domain         string `json:"domain"`
	// CoreCalls is computed: every Core function or method the binding reaches outside the contract.
	CoreCalls []string `json:"coreCalls"`
	// HostCalls is computed: the contract calls (hostclient) the binding reaches.
	HostCalls []string `json:"hostCalls,omitempty"`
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
		info := &types.Info{Uses: map[*ast.Ident]types.Object{}, Selections: map[*ast.SelectorExpr]*types.Selection{}}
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

// callGraph maps each Desktop function (by full name) to the functions it calls statically, and
// lists the exported methods of *App.
func callGraph(t *testing.T) (map[string][]*types.Func, []string) {
	_, files, infos := loadDesktopPackages(t)
	graph := map[string][]*types.Func{}
	var bindings []string
	for path, pkg := range files {
		info := infos[path]
		for _, f := range pkg.Files {
			for _, decl := range f.Decls {
				fd, ok := decl.(*ast.FuncDecl)
				if !ok || fd.Body == nil {
					continue
				}
				var name string
				if fd.Recv != nil {
					recv := types.ExprString(fd.Recv.List[0].Type)
					if star := strings.TrimPrefix(recv, "*"); star != recv {
						name = "(*" + path + "." + star + ")." + fd.Name.Name
					} else {
						name = "(" + path + "." + recv + ")." + fd.Name.Name
					}
					if path == desktopModule && recv == "*App" && fd.Name.IsExported() {
						bindings = append(bindings, fd.Name.Name)
					}
				} else {
					name = path + "." + fd.Name.Name
				}
				ast.Inspect(fd.Body, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					var id *ast.Ident
					switch fun := ast.Unparen(call.Fun).(type) {
					case *ast.Ident:
						id = fun
					case *ast.SelectorExpr:
						id = fun.Sel
					case *ast.IndexExpr:
						if sel, ok := fun.X.(*ast.SelectorExpr); ok {
							id = sel.Sel
						} else if ident, ok := fun.X.(*ast.Ident); ok {
							id = ident
						}
					}
					if id == nil {
						return true
					}
					if fn, ok := info.Uses[id].(*types.Func); ok {
						graph[name] = append(graph[name], fn.Origin())
					}
					return true
				})
			}
		}
	}
	sort.Strings(bindings)
	return graph, bindings
}

// reach collects, from root, the Core calls outside the contract and the hostclient calls.
func reach(graph map[string][]*types.Func, root string) (core, hostCalls []string) {
	seen := map[string]bool{}
	coreSet, hostSet := map[string]bool{}, map[string]bool{}
	var walk func(string)
	walk = func(name string) {
		if seen[name] {
			return
		}
		seen[name] = true
		for _, fn := range graph[name] {
			pkg := ""
			if fn.Pkg() != nil {
				pkg = fn.Pkg().Path()
			}
			switch {
			case pkg == coreModule+"/hostclient":
				hostSet[coreFuncName(fn)] = true
			case pkg == coreModule+"/hostapi":
				// contract types and helpers
			case pkg == coreModule || strings.HasPrefix(pkg, coreModule+"/"):
				coreSet[coreFuncName(fn)] = true
			case pkg == desktopModule || strings.HasPrefix(pkg, desktopModule+"/"):
				walk(fn.FullName())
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
	sort.Strings(core)
	sort.Strings(hostCalls)
	return core, hostCalls
}

func TestHostDirectAllowlist(t *testing.T) {
	graph, bindings := callGraph(t)
	computed := map[string]allowlistEntry{}
	for _, b := range bindings {
		core, hostCalls := reach(graph, "(*"+desktopModule+".App)."+b)
		computed[b] = allowlistEntry{Binding: b, CoreCalls: core, HostCalls: hostCalls}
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
			e.Binding, e.CoreCalls, e.HostCalls = b, computed[b].CoreCalls, computed[b].HostCalls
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
		if strings.Join(e.CoreCalls, ",") != strings.Join(c.CoreCalls, ",") || strings.Join(e.HostCalls, ",") != strings.Join(c.HostCalls, ",") {
			t.Errorf("%s: registered core=%v host=%v, the source calls core=%v host=%v", b, e.CoreCalls, e.HostCalls, c.CoreCalls, c.HostCalls)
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
			if len(c.CoreCalls) != 0 || len(c.HostCalls) != 0 {
				t.Errorf("%s: Desktop-only but calls Core: %v %v", b, c.CoreCalls, c.HostCalls)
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

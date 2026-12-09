//go:build linux || darwin

package runtime

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// This owned helper only serves initialize and tools/list on its own stdio.
// No external endpoint, tool invocation, or model request is involved.
func TestD5OwnedCatalog22Service(t *testing.T) {
	dir := os.Getenv("LC_TEST_CATALOG22_SERVICE")
	if dir == "" {
		return
	}
	rd := bufio.NewScanner(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	for rd.Scan() {
		var m struct {
			ID     json.RawMessage
			Method string
		}
		if json.Unmarshal(rd.Bytes(), &m) != nil || len(m.ID) == 0 {
			continue
		}
		var result any
		switch m.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": mcp.ProtocolLegacy, "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "owned", "version": "1"}}
		case "tools/list":
			name, e := os.ReadFile(filepath.Join(dir, "offers"))
			if e != nil {
				t.Fatal(e)
			}
			ts := []map[string]any{}
			if len(name) > 0 {
				ts = append(ts, map[string]any{"name": string(name), "inputSchema": map[string]any{"type": "object"}, "annotations": map[string]any{"readOnlyHint": true}})
			}
			result = map[string]any{"tools": ts}
			l, e := os.OpenFile(filepath.Join(dir, "requests"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
			if e != nil {
				t.Fatal(e)
			}
			fmt.Fprintln(l, "list")
			l.Close()
		default:
			continue
		}
		if e := out.Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result}); e != nil {
			return
		}
	}
}

// Trust and exposure writes from separate supported mutators can complete in either order.
// The produced Catalog bytes must come from the resulting selected scope and epochs.
func TestD5Engine22ShadowFallbackAndOverlap(t *testing.T) {
	ctx := context.Background()
	z := e22setup(t)
	eng := e22open(t, z.ws, true)
	ps := filepath.Join(z.base, "project-service")
	e22mkdir(t, ps)
	e22file(t, filepath.Join(ps, "offers"), []byte("project_owned"))
	e22file(t, filepath.Join(ps, "requests"), nil)
	p := z.cfg
	p.Env = map[string]string{"LC_TEST_CATALOG22_SERVICE": ps}
	if e := eng.MCPUpsertConfigScope(mcp.ScopeProject, p); e != nil {
		t.Fatal(e)
	}
	e22start(t, eng)
	e22cold(t, eng, "alpha")
	var envelope struct {
		Capture struct {
			Kind, TrustState                  int
			Projection, TrustEpoch, BindEpoch string
		}
	}
	read := func() (int, int, string, string, string) {
		t.Helper()
		if e := json.Unmarshal(e22raw(t, z.image), &envelope); e != nil {
			t.Fatal(e)
		}
		v := envelope.Capture
		return v.Kind, v.TrustState, v.Projection, v.TrustEpoch, v.BindEpoch
	}
	k, state, _, denyU, _ := read()
	if k != 0 || state != 1 || denyU == e22u(0) {
		t.Fatal("missing Global fallback witness", k, state, denyU)
	}
	if e := eng.MCPStop(ctx, "", "owned"); e != nil {
		t.Fatal(e)
	}
	trDigest := config.Digest(e22raw(t, z.trust))
	if _, e := config.Save(z.trust, config.File{TrustedWorkspaces: []string{z.ws}}, trDigest); e != nil {
		t.Fatal(e)
	}
	e22cold(t, eng, "")
	e22start(t, eng)
	e22cold(t, eng, "project_owned")
	k, state, proj, grantedU, life := read()
	if k != 1 || state != 2 || grantedU == denyU {
		t.Fatal("incorrect Project witness", k, state, grantedU, denyU)
	}
	if e := eng.MCPStop(ctx, "", "owned"); e != nil {
		t.Fatal(e)
	}
	// Two normal document writers, both with their own current CAS. A single
	// channel releases both; neither runs in an authority lock or invokes a tool.
	gate := make(chan struct{})
	out := make(chan error, 2)
	trustD := config.Digest(e22raw(t, z.trust))
	projD := config.Digest(e22raw(t, z.pdoc))
	p.Name = "exposure label"
	go func() { <-gate; _, e := config.Save(z.trust, config.File{}, trustD); out <- e }()
	go func() { <-gate; _, e := mcp.SaveConfigCAS(z.pdoc, map[string]mcp.Config{"owned": p}, projD); out <- e }()
	close(gate)
	for range 2 {
		if e := <-out; e != nil {
			t.Fatal(e)
		}
	}
	e22close(t, eng)
	eng = e22open(t, z.ws, true)
	e22cold(t, eng, "")
	e22start(t, eng)
	e22cold(t, eng, "alpha")
	k, state, _, newDeny, _ := read()
	if k != 0 || state != 1 || newDeny == denyU || newDeny == grantedU {
		t.Fatal("denial epoch not fresh", k, state, newDeny)
	}
	if e := eng.MCPStop(ctx, "", "owned"); e != nil {
		t.Fatal(e)
	}
	if _, e := config.Save(z.trust, config.File{TrustedWorkspaces: []string{z.ws}}, config.Digest(e22raw(t, z.trust))); e != nil {
		t.Fatal(e)
	}
	e22cold(t, eng, "")
	e22start(t, eng)
	k, state, newP, newG, newL := read()
	if k != 1 || state != 2 || newP == proj || newG == grantedU || newL != life {
		t.Fatal("overlap lost change", k, state, newP, proj, newG, grantedU, newL, life)
	}
	if e := eng.MCPDeleteConfigScope(mcp.ScopeProject, "owned"); e != nil {
		t.Fatal(e)
	}
	e22start(t, eng)
	k, state, _, u, _ := read()
	if k != 0 || state != 0 || u != e22u(0) {
		t.Fatal("expected truly independent Global", k, state, u)
	}
	e22close(t, eng)
}
func TestD5Engine22UnqualifiedAndDrift(t *testing.T) {
	z := e22setup(t)
	ctx := context.Background()
	engine := e22open(t, z.ws, true)
	e22start(t, engine)
	e22close(t, engine)
	original := e22raw(t, z.image)
	// Unsupported transport is represented by the owner's resolver refusing to
	// supply any participating set. This is control flow, NOT a physical FS claim.
	engine, e := openContextWithCatalogDeployment(ctx, Options{Workspace: z.ws, DeferScheduler: true}, func(context.Context, string, string, string, string, string) (*mcp.CatalogParticipantSet, error) {
		return nil, errors.New("unqualified fixture filesystem")
	})
	if e != nil {
		t.Fatal(e)
	}
	e22cold(t, engine, "")
	e22start(t, engine)
	e22cold(t, engine, "alpha")
	e22close(t, engine)
	if string(e22raw(t, z.image)) != string(original) {
		t.Fatal("unqualified path mutated managed image")
	}
	// Benign out-of-band formatting drift: no endpoint/identity/permission change.
	// It invalidates this managed read-set until reconciled; don't erase its bytes.
	raw := e22raw(t, z.gdoc)
	e22file(t, z.gdoc, append(raw, ' '))
	engine = e22open(t, z.ws, true)
	e22cold(t, engine, "")
	if e := engine.Close(); e == nil || engine.closeErr != nil || engine.closeCatalogErr == nil {
		t.Fatalf("drift diagnostic must remain observable and must not become an external release failure: %v/%v/%v", e, engine.closeErr, engine.closeCatalogErr)
	}
	if string(e22raw(t, z.image)) != string(original) {
		t.Fatal("drift erased preserved owned image")
	}
	e22file(t, z.gdoc, raw)
	engine = e22open(t, z.ws, true)
	e22cold(t, engine, "")
	if e := engine.Close(); e == nil || engine.closeErr != nil {
		t.Fatal("restoring raw bytes silently cleared observed quarantine", e)
	}
}
func TestD5Engine22LegacyAndResidueSeparation(t *testing.T) {
	z := e22setup(t)
	ws := filepath.Join(z.base, "separate-preupgrade-workspace")
	e22mkdir(t, ws)
	e := e22open(t, ws, false)
	e22start(t, e)
	e22close(t, e)
	e = e22open(t, ws, false)
	e22cold(t, e, "alpha")
	e22close(t, e)
	d, er := externalStateDir(ws)
	if er != nil {
		t.Fatal(er)
	}
	r := filepath.Join(d, "mcp-catalog")
	legacy := filepath.Join(r, e22h(ws)[:16], "owned.json")
	before := e22raw(t, legacy)
	e22mkdir(t, filepath.Join(r, "v2"))
	e = e22open(t, ws, false)
	e22cold(t, e, "")
	e22start(t, e)
	e22cold(t, e, "alpha")
	e22close(t, e)
	if string(e22raw(t, legacy)) != string(before) {
		t.Fatal("live-only touched working legacy bytes")
	}
}

type catalog22Setup struct {
	base, ws, gd, pd, root, wsH, gdoc, pdoc, trust, image, svc string
	cfg                                                        mcp.Config
}

func e22h(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func e22u(n int) string    { return fmt.Sprintf("%016x", n) }
func e22mkdir(t *testing.T, p string) {
	t.Helper()
	if e := os.MkdirAll(p, 0700); e != nil {
		t.Fatal(e)
	}
}
func e22file(t *testing.T, p string, b []byte) {
	t.Helper()
	if e := os.WriteFile(p, b, 0600); e != nil {
		t.Fatal(e)
	}
}
func e22raw(t *testing.T, p string) []byte {
	t.Helper()
	b, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func e22id(t *testing.T, p string) string {
	t.Helper()
	v, e := safefs.PhysicalCatalogDirectory(p)
	if e != nil {
		t.Fatal(e)
	}
	return v
}
func e22seal(t *testing.T, root, lock, name string, fields []any, index, cap int) {
	t.Helper()
	e22mkdir(t, root)
	fs, e := safefs.Open(root)
	if e != nil {
		t.Fatal(e)
	}
	defer fs.Close()
	l, e := fs.TryCatalogLease(lock, true, false)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	raw, e := safefs.SealAuthority(fields, index, cap)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = l.WriteAuthority(name, raw); e != nil {
		t.Fatal(e)
	}
}
func e22env(t *testing.T, base string) {
	for k, p := range map[string]string{"HOME": filepath.Join(base, "home"), "XDG_CACHE_HOME": filepath.Join(base, "cache"), "XDG_CONFIG_HOME": filepath.Join(base, "conf"), "XDG_STATE_HOME": filepath.Join(base, "state")} {
		t.Setenv(k, p)
		e22mkdir(t, p)
	}
}
func e22setup(t *testing.T) catalog22Setup {
	t.Helper()
	base, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	e22env(t, base)
	z := catalog22Setup{base: base, ws: filepath.Join(base, "ws"), svc: filepath.Join(base, "svc")}
	z.gd, e = config.GlobalDir()
	if e != nil {
		t.Fatal(e)
	}
	z.pd = filepath.Join(z.ws, ".lumencortex")
	for _, p := range []string{z.gd, z.pd, z.svc} {
		e22mkdir(t, p)
	}
	z.wsH = e22h("lc.catalog.execution-workspace.v2\x00" + e22id(t, z.ws))
	state, e := externalStateDir(z.ws)
	if e != nil {
		t.Fatal(e)
	}
	z.root = filepath.Join(state, "mcp-catalog")
	z.gdoc = filepath.Join(z.gd, "mcp.json")
	z.pdoc = filepath.Join(z.pd, "mcp.json")
	z.trust = filepath.Join(z.gd, config.FileName)
	z.image = filepath.Join(z.root, "v2", z.wsH[:16], "owned-"+e22h("owned")+".json")
	e22file(t, filepath.Join(z.svc, "offers"), []byte("alpha"))
	e22file(t, filepath.Join(z.svc, "requests"), nil)
	rootMeta := filepath.Join(z.root, "v2", ".meta")
	e22mkdir(t, rootMeta)
	e22mkdir(t, filepath.Dir(z.image))
	rf, e := safefs.Open(z.root)
	if e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 256; i++ {
		l, e := rf.TryCatalogLease(fmt.Sprintf("v2/.meta/lease-%02x.lock", i), true, false)
		if e != nil {
			t.Fatal(e)
		}
		l.Close()
	}
	rf.Close()
	zero := e22u(0)
	i0 := strings.Repeat("0", 32)
	inc := strings.Repeat("a", 32)
	e22seal(t, z.root, "v2/.meta/root.lock", "manifest.v2", []any{21, e22h("lc.catalog.root.v2\x00" + e22id(t, z.root)), inc, zero, zero, 0, 0, nil, []any{0, 0, zero, zero, zero, zero, zero, zero}, make([]any, 256)}, 7, safefs.CatalogRootBytes)
	for k, p := range []string{z.gdoc, z.pdoc} {
		raw := []byte(`{"servers":{}}`)
		e22file(t, p, raw)
		meta, key, e := safefs.CatalogDocumentAddress(p, "scope")
		if e != nil {
			t.Fatal(e)
		}
		e22seal(t, meta, "scope.lock", "scope.v2", []any{22, k, key, inc, zero, i0, zero, 0, 0, 0, e22h("lc.catalog.config.v2\x00\x01" + string(raw)), []any{}, nil, nil}, 13, safefs.CatalogScopeBytes)
	}
	if _, e := config.Save(z.trust, config.File{}, ""); e != nil {
		t.Fatal(e)
	}
	raw := e22raw(t, z.trust)
	tm, _, e := safefs.CatalogDocumentAddress(z.trust, "trust")
	if e != nil {
		t.Fatal(e)
	}
	e22mkdir(t, tm)
	tk := e22h("lc.catalog.trust-document.v2\x00" + e22id(t, tm) + "\x00" + e22id(t, z.gd) + "\x00" + filepath.Base(z.trust))
	wk := e22h("lc.catalog.workspace.v2\x00" + tk + "\x00" + e22id(t, z.ws))
	e22seal(t, tm, "trust.lock", "trust.v2", []any{2, tk, inc, e22u(1), zero, e22h("lc.catalog.config.v2\x00\x01" + string(raw)), e22h("lc.catalog.trust-set.v2\x00"), 0, 0, []any{[]any{wk, e22u(1), 0}}, nil, nil}, 11, safefs.CatalogTrustBytes)
	z.cfg = mcp.Config{ID: "owned", Command: os.Args[0], Args: []string{"-test.run=^TestD5OwnedCatalog22Service$"}, Env: map[string]string{"LC_TEST_CATALOG22_SERVICE": z.svc}, ProtocolMode: mcp.ModeLegacy}
	if _, e = mcp.SaveConfigCAS(z.gdoc, map[string]mcp.Config{"owned": z.cfg}, config.Digest(e22raw(t, z.gdoc))); e != nil {
		t.Fatal(e)
	}
	return z
}
func e22resolver(ctx context.Context, ws, root, g, p, t string) (*mcp.CatalogParticipantSet, error) {
	return mcp.OpenCatalogParticipants(ws, root, g, p, t)
}
func e22open(t *testing.T, ws string, qualified bool) *Engine {
	t.Helper()
	opts := Options{Workspace: ws, DeferScheduler: true}
	var e *Engine
	var er error
	if qualified {
		var opened bool
		var why error
		e, er = openContextWithCatalogDeployment(context.Background(), opts, func(ctx context.Context, w, d, g, p, td string) (*mcp.CatalogParticipantSet, error) {
			set, x := e22resolver(ctx, w, d, g, p, td)
			opened = set != nil
			why = x
			return set, x
		})
		if !opened && er == nil {
			t.Fatalf("owned fixture failed to open actual authorities: %v", why)
		}
	} else {
		e, er = OpenContext(context.Background(), opts)
	}
	if er != nil {
		t.Fatal(er)
	}
	return e
}
func e22close(t *testing.T, e *Engine) {
	t.Helper()
	if er := e.Close(); er != nil {
		t.Fatal(er)
	}
}
func e22cold(t *testing.T, e *Engine, name string) {
	t.Helper()
	ts := e.mcpRegistry.ServerTools(e.workspace, "owned")
	if name == "" {
		if len(ts) != 0 {
			t.Fatalf("wanted no cold result, got %+v", ts)
		}
		return
	}
	if len(ts) != 1 || ts[0].Name != name {
		t.Fatalf("wanted %s, got %+v / states %+v", name, ts, e.mcpRegistry.Configs())
	}
}
func e22start(t *testing.T, e *Engine) {
	t.Helper()
	s, er := e.MCPStart(context.Background(), "", "owned")
	if er != nil || s.Tools != 1 {
		t.Fatalf("start %+v %v", s, er)
	}
}
func TestD5Engine22ProjectionDocumentProcess(t *testing.T) {
	const flag = "LC_TEST_CATALOG22_DOCUMENT_PROCESS"
	if base := os.Getenv(flag); base != "" {
		e22env(t, base)
		gd, e := config.GlobalDir()
		if e != nil {
			t.Fatal(e)
		}
		p := filepath.Join(gd, config.MCPFileName)
		for _, target := range []bool{true, false} {
			m, d, e := mcp.ReadConfigDocument(p)
			if e != nil {
				t.Fatal(e)
			}
			v := m["owned"]
			v.HostOnly = target
			m["owned"] = v
			if _, e = mcp.SaveConfigCAS(p, m, d); e != nil {
				t.Fatal(e)
			}
		}
		return
	}
	z := e22setup(t)
	e := e22open(t, z.ws, true)
	e22start(t, e)
	e22close(t, e)
	before := string(e22raw(t, z.gdoc))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestD5Engine22ProjectionDocumentProcess$")
	cmd.Env = append(os.Environ(), flag+"="+z.base)
	if b, er := cmd.CombinedOutput(); er != nil {
		t.Fatalf("%v %s", er, b)
	}
	if string(e22raw(t, z.gdoc)) != before {
		t.Fatal("fixture did not return to exactly the original bytes")
	}
	e = e22open(t, z.ws, true)
	e22cold(t, e, "")
	e22start(t, e)
	e22cold(t, e, "alpha")
	e22close(t, e)
}
func TestD5Engine22CompetingTrustCAS(t *testing.T) {
	z := e22setup(t)
	other := filepath.Join(z.base, "other-owned")
	e22mkdir(t, other)
	expected := config.Digest(e22raw(t, z.trust))
	gate := make(chan struct{})
	out := make(chan error, 2)
	for _, w := range []string{z.ws, other} {
		go func(w string) {
			<-gate
			_, e := config.Save(z.trust, config.File{TrustedWorkspaces: []string{w}}, expected)
			out <- e
		}(w)
	}
	close(gate)
	win, conflict := 0, 0
	for range 2 {
		e := <-out
		if e == nil {
			win++
		} else if errors.Is(e, config.ErrConflict) {
			conflict++
		} else {
			t.Fatal(e)
		}
	}
	if win != 1 || conflict != 1 {
		t.Fatal(win, conflict)
	}
	meta, _, er := safefs.CatalogDocumentAddress(z.trust, "trust")
	if er != nil {
		t.Fatal(er)
	}
	p, er := config.OpenCatalogTrustParticipant(meta, z.trust, z.ws)
	if er != nil {
		t.Fatal(er)
	}
	defer p.Close()
	s, er := p.Hold(context.Background())
	if er != nil {
		t.Fatal(er)
	}
	defer s.Close()
	var f config.File
	if er = json.Unmarshal(e22raw(t, z.trust), &f); er != nil {
		t.Fatal(er)
	}
	if !s.Tracked || len(f.TrustedWorkspaces) != 1 || s.Granted != (f.TrustedWorkspaces[0] == z.ws) {
		t.Fatal("winner not reflected", s, f.TrustedWorkspaces)
	}
}
func TestD5Engine22AdmissionEmptyAndRemovalRestart(t *testing.T) {
	const child = "LC_TEST_CATALOG22_RESTART"
	ctx := context.Background()
	if base := os.Getenv(child); base != "" {
		e22env(t, base) // Runtime TestMain normally resets XDG_CONFIG_HOME in every child.
		ws := filepath.Join(base, "ws")
		eng := e22open(t, ws, true)
		e22cold(t, eng, "")
		e22close(t, eng)
		return
	}
	z := e22setup(t)
	engine := e22open(t, z.ws, true)
	e22start(t, engine)
	if _, e := os.Stat(z.image); e != nil {
		t.Fatalf("no real managed image; states %v, diagnostics %+v: %v", engine.mcpRegistry.Configs(), engine.closeCatalogErr, e)
	}
	e22close(t, engine)
	n := len(e22raw(t, filepath.Join(z.svc, "requests")))
	denied := e22open(t, z.ws, false)
	e22cold(t, denied, "")
	e22close(t, denied)
	openAt := time.Now()
	engine = e22open(t, z.ws, true)
	openDur := time.Since(openAt)
	readAt := time.Now()
	e22cold(t, engine, "alpha")
	t.Logf("owned admitted Engine open=%s; verified single cold lookup=%s (no network)", openDur, time.Since(readAt))
	if len(e22raw(t, filepath.Join(z.svc, "requests"))) != n {
		t.Fatal("cold read discovered")
	}
	e22start(t, engine)
	e22file(t, filepath.Join(z.svc, "offers"), nil)
	ts, e := engine.MCPRefreshTools(ctx, "", "owned")
	if e != nil || len(ts) != 0 {
		t.Fatal(ts, e)
	}
	if _, e = os.Stat(z.image); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("authoritative empty did not retire exact image", e)
	}
	e22file(t, filepath.Join(z.svc, "offers"), []byte("beta"))
	ts, e = engine.MCPRefreshTools(ctx, "", "owned")
	if e != nil || len(ts) != 1 {
		t.Fatal(ts, e)
	}
	e22close(t, engine)
	if _, e = os.Stat(z.image); e != nil {
		t.Fatal("no owned positive before inactive removal", e)
	}
	if _, e = mcp.SaveConfigCAS(z.gdoc, map[string]mcp.Config{}, config.Digest(e22raw(t, z.gdoc))); e != nil {
		t.Fatal(e)
	}
	before := string(e22raw(t, filepath.Join(z.svc, "requests")))
	advances := 0
	// Cursor is intentionally not reset or hand-edited. Eight successful bounded
	// startups suffice to cover the 256 stable slots; read-only listing is no trigger.
	for ; advances < 8; advances++ {
		c, cancel := context.WithTimeout(ctx, 18*time.Second)
		cmd := exec.CommandContext(c, os.Args[0], "-test.run=^TestD5Engine22AdmissionEmptyAndRemovalRestart$")
		cmd.Env = append(os.Environ(), child+"="+z.base)
		b, er := cmd.CombinedOutput()
		cancel()
		if er != nil {
			t.Fatalf("fresh engine %v %s", er, b)
		}
		if _, er = os.Stat(z.image); errors.Is(er, os.ErrNotExist) {
			break
		}
	}
	if advances == 8 {
		t.Fatal("removed inactive service was never retired")
	}
	if string(e22raw(t, filepath.Join(z.svc, "requests"))) != before {
		t.Fatal("unwanted rediscovery")
	}
	t.Logf("new OS process recovery observed after %d bounded startup/close pairs; no discovery", advances+1)
}

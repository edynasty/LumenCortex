//go:build darwin || linux

package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func rootTestConfig() Config {
	return Config{ID: "Catalog.Model", Transport: TransportHTTP, URL: "http://127.0.0.1:1", ProtocolMode: ModeLegacy}
}
func rootTestCap() catalogCapture {
	cfg := rootTestConfig()
	d, _ := fullBindingV2(cfg)
	return catalogCapture{Workspace: chash([]byte("workspace-A")), ID: "Catalog.Model", Kind: 0, ScopeKey: chash([]byte("global")), ScopeInc: strings.Repeat("a", 32), BindEpoch: ustr(1), Projection: ustr(2), LegacyFP: catalogFingerprint(cfg, ScopeGlobal), BindingDigest: d, TrustInc: strings.Repeat("0", 32), TrustEpoch: ustr(0), Instance: 1, Generation: 1, LiveFence: 1}
}
func rootTestOpen(t *testing.T, path string) rootJournal {
	t.Helper()
	r, e := safefs.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = r.Close() })
	pair := &catalogDocPair{}
	for idx, name := range []string{"global", "project"} {
		p := filepath.Join(path, name)
		root, e := safefs.Open(p)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { root.Close() })
		pair[idx] = scopeProofSource{fs: root, key: chash([]byte(name)), kind: idx, doc: filepath.Join(path, name+".json")}
	}
	key, e := catalogRootIdentity(path)
	if e != nil {
		t.Fatal(e)
	}
	return rootJournal{r, key, pair}
}
func rootFixtureV2(t *testing.T) (string, rootJournal) {
	t.Helper()
	p, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	for _, d := range []string{"v2", "v2/.meta", "global", "project", "v2/" + rootTestCap().Workspace[:16]} {
		if e = os.Mkdir(filepath.Join(p, d), 0700); e != nil {
			t.Fatal(e)
		}
	}
	j := rootTestOpen(t, p)
	for i, src := range j.docs {
		raw := []byte("{}")
		if i == 0 {
			cfg := rootTestConfig()
			raw, _ = json.Marshal(ConfigFile{Servers: map[string]Config{cfg.ID: cfg}})
		}
		if e := os.WriteFile(src.doc, raw, 0600); e != nil {
			t.Fatal(e)
		}
		doc, e := scopeDocImage(src.doc)
		if e != nil {
			t.Fatal(e)
		}
		tab, e := newScopeV2(i, src.key, doc)
		if e != nil {
			t.Fatal(e)
		}
		if i == 0 {
			cap := rootTestCap()
			tab.inc, tab.high = cap.ScopeInc, 2
			tab.rows = []scopeRowV2{{cap.ID, cap.BindEpoch, cap.Projection, cap.BindingDigest, 0}}
		}
		lock, e := src.fs.TryCatalogLease("scope.lock", true, false)
		if e != nil {
			t.Fatal(e)
		}
		b, e := tab.encode()
		if e == nil {
			_, e = lock.WriteAuthority("scope.v2", b)
		}
		lock.Close()
		if e != nil {
			t.Fatal(e)
		}
	}
	if e = j.bootstrap(); e != nil {
		t.Fatal(e)
	}
	return p, j
}
func rootStart(t *testing.T, j rootJournal, c catalogCapture, label string) *catalogStager {
	t.Helper()
	raw, _ := json.Marshal([]map[string]string{{"name": label}})
	s, e := j.begin(context.Background(), c, raw)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.stagePayload(context.Background()); e != nil {
		t.Fatal(e)
	}
	return s
}
func TestD5RootRetirementRestart(t *testing.T) {
	const env = "LC_D5_OWNED_CATALOG_RESTART"
	ctx := context.Background()
	c := rootTestCap()
	if p := os.Getenv(env); p != "" {
		j := rootTestOpen(t, p)
		settled := 0
		for range 8 {
			m, e := j.recoverOne(ctx, time.Now().Add(time.Second))
			if e != nil {
				t.Fatal(e)
			}
			if m.Slots > 32 || m.Entries > 256 {
				t.Fatal(m)
			}
			settled += m.Settled
		}
		if settled != 1 {
			t.Fatalf("recovered owned retirement = %d", settled)
		}
		return
	}
	p, j := rootFixtureV2(t)
	s := rootStart(t, j, c, "healthy")
	if e := s.finish(ctx, c); e != nil {
		t.Fatal(e)
	}
	s.close()
	path := filepath.Join(p, positiveRel(c.Workspace, c.ID))
	if _, e := os.Stat(path); e != nil {
		t.Fatal(e)
	}
	_, prev, e := readBoundedScopeDocument(j.docs[0].doc)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = j.saveScope(ctx, []byte("{}"), "obsolete-expected"); !errors.Is(e, ErrConfigConflict) {
		t.Fatal("wrong failed CAS result", e)
	}
	// The unchanged positive must still be visible on disk after a losing CAS.
	if _, e = os.Stat(path); e != nil {
		t.Fatal("failed CAS removed healthy publication", e)
	}
	published, e := j.saveScope(ctx, []byte("{}"), prev)
	if e != nil || published.Outcome != safefs.DurablyPublished {
		t.Fatal("confirmed config removal", published, e)
	}
	current, _, e := readBoundedScopeDocument(j.docs[0].doc)
	if e != nil || len(current) != 0 {
		t.Fatal("service was not removed", current, e)
	}
	dir := filepath.Dir(path)
	if e := os.Chmod(dir, 0500); e != nil {
		t.Fatal(e)
	}
	defer os.Chmod(dir, 0700)
	m, e := j.recoverOne(ctx, time.Now().Add(time.Second))
	if e == nil || m.Settled != 0 {
		t.Fatalf("degraded medium incorrectly settled: %+v %v", m, e)
	}
	if _, e = os.Stat(path); e != nil {
		t.Fatal("original evidence lost", e)
	}
	if e = os.Chmod(dir, 0700); e != nil {
		t.Fatal(e)
	}
	proc, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(proc, os.Args[0], "-test.run=^TestD5RootRetirementRestart$")
	cmd.Env = append(os.Environ(), env+"="+p)
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("fresh local process, no configured-server input: %v %s", e, b)
	}
	if _, e = os.Stat(path); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("orphan retained", e)
	}
	x, e := j.open(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer x.lock.Close()
	if x.r.slots[0] != nil {
		t.Fatal("settled slot was not reclaimed")
	}
}
func TestD5RootPreemptedCatalogProcess(t *testing.T) {
	const env = "LC_D5_OWNED_CATALOG_STAGE"
	ctx := context.Background()
	c := rootTestCap()
	if p := os.Getenv(env); p != "" {
		j := rootTestOpen(t, p)
		s := rootStart(t, j, c, "old")
		defer s.close()
		fmt.Fprintln(os.Stdout, "old-stage:"+s.seq)
		_, e := bufio.NewReader(os.Stdin).ReadString('\n')
		if e != nil {
			t.Fatal(e)
		}
		if e = s.finish(ctx, c); !errors.Is(e, errAuthorityFenced) {
			t.Fatalf("old reservation not fenced: %v", e)
		}
		return
	}
	p, j := rootFixtureV2(t)
	proc, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(proc, os.Args[0], "-test.run=^TestD5RootPreemptedCatalogProcess$")
	cmd.Env = append(os.Environ(), env+"="+p)
	in, e := cmd.StdinPipe()
	if e != nil {
		t.Fatal(e)
	}
	out, e := cmd.StdoutPipe()
	if e != nil {
		t.Fatal(e)
	}
	cmd.Stderr = os.Stderr
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() {
		in.Close()
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	rd := bufio.NewReader(out)
	line, e := rd.ReadString('\n')
	if e != nil || !strings.HasPrefix(line, "old-stage:") {
		t.Fatal(line, e)
	}
	s := rootStart(t, j, c, "new")
	if s.seq == strings.TrimSpace(strings.TrimPrefix(line, "old-stage:")) {
		t.Fatal("stage identity reused")
	}
	// One live stale lane and one active reservation: a third request receives
	// finite capacity refusal, not a new unaccounted temporary.
	if _, e = j.begin(ctx, c, json.RawMessage(`[{"name":"third"}]`)); !errors.Is(e, errAuthorityCapacity) {
		t.Fatal(e)
	}
	if e = s.finish(ctx, c); e != nil {
		t.Fatal(e)
	}
	s.close()
	io.WriteString(in, "finish\n")
	in.Close()
	if e = cmd.Wait(); e != nil {
		t.Fatal(e)
	}
	m, e := j.recoverOne(ctx, time.Now().Add(time.Second))
	if e != nil || m.Stages != 1 {
		t.Fatal(m, e)
	}
	rr, e := os.ReadFile(filepath.Join(p, positiveRel(c.Workspace, c.ID)))
	if e != nil || !strings.Contains(string(rr), `"name":"new"`) {
		t.Fatal("winner lost", e)
	}
	files, e := filepath.Glob(filepath.Join(filepath.Dir(filepath.Join(p, positiveRel(c.Workspace, c.ID))), ".stage-*"))
	if e != nil || len(files) != 0 {
		t.Fatal("stage leak", files, e)
	}
}

// This controlled scope fixture checks only scope transaction recovery.
func TestD5ScopeRestartOutcomeEvidence(t *testing.T) {
	for _, tc := range []struct {
		name          string
		state         int
		present, deny bool
	}{{"prearmed", 1, false, false}, {"precommit-old", 2, false, true}, {"precommit-target", 2, true, false}, {"known-commit-target", 3, true, false}, {"unknown-old", 5, false, true}, {"unknown-target", 5, true, false}} {
		t.Run(tc.name, func(t *testing.T) {
			_, j := rootFixtureV2(t)
			src := j.docs[0]
			ctx := context.Background()
			g, e := j.docs.hold()
			if e != nil {
				t.Fatal(e)
			}
			l := g.byKind[0]
			old, _, e := readBoundedScopeDocument(src.doc)
			if e != nil {
				t.Fatal(e)
			}
			raw := []byte("{}")
			target := chash(append([]byte("lc.catalog.config.v2\x00\x01"), raw...))
			if e = l.t.prepare(l.t.current, target, old, map[string]Config{}); e != nil {
				t.Fatal(e)
			}
			q := l.t.prep
			if tc.state != 1 {
				if e = l.t.advance(q.txn, 1, 2); e != nil {
					t.Fatal(e)
				}
			}
			if tc.state > 2 {
				if e = l.t.advance(q.txn, 2, tc.state); e != nil {
					t.Fatal(e)
				}
			}
			if e = l.persist(); e != nil {
				t.Fatal(e)
			}
			if tc.present {
				if _, e = safefs.PublishDocument(safefs.NewPublication(src.doc, "", configDigest(raw)), raw); e != nil {
					t.Fatal(e)
				}
			}
			g.close()
			e = j.reconcileScopeOne(ctx)
			if tc.deny {
				if !errors.Is(e, errAuthorityUnknown) {
					t.Fatal("unproved rename resolved", e)
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			d, e := j.docs.hold()
			if e != nil {
				t.Fatal(e)
			}
			defer d.close()
			if d.byKind[0].t.prep != nil || (len(d.byKind[0].t.rows) == 0) != tc.present {
				t.Fatal("unexpected folded rows")
			}
		})
	}
}
func TestD5ScopeSemanticBoundary(t *testing.T) {
	h := chash([]byte("semantic"))
	s, e := newScopeV2(0, h, h)
	if e != nil {
		t.Fatal(e)
	}
	for i := 1; i <= 64; i++ {
		s.rows = append(s.rows, scopeRowV2{fmt.Sprintf("%064x", i), ustr(uint64(i)), ustr(uint64(64 + i)), h, 0})
	}
	s.high = 257
	s.state = 1
	s.prep = &scopePrepareV2{state: 1, prev: h, target: chash([]byte("next")), txn: ustr(129)}
	for i := 1; i <= 64; i++ {
		s.prep.rows = append(s.prep.rows, scopeRowV2{fmt.Sprintf("%064x", i), ustr(uint64(129 + i)), ustr(uint64(193 + i)), chash([]byte("new binding")), 0})
	}
	raw, e := s.encode()
	if e != nil {
		t.Fatal(e)
	}
	if _, e = readScopeV2(raw, h); e != nil {
		t.Fatal(e)
	}
	t.Logf("semantic_scope_active64_prepared64_bytes=%d", len(raw))
}
func BenchmarkD5Root256CheckedRoundTrip(b *testing.B) {
	r, e := freshRoot(chash([]byte("bench")))
	if e != nil {
		b.Fatal(e)
	}
	for i := range 256 {
		if _, _, e = r.slot(chash([]byte(fmt.Sprint(i))), fmt.Sprintf("service%d", i), true); e != nil {
			b.Fatal(e)
		}
	}
	raw, e := r.encode()
	if e != nil {
		b.Fatal(e)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(raw)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, e := readRootV2(raw, r.key); e != nil {
			b.Fatal(e)
		}
	}
}
func TestD5RootCapacityAndBasename(t *testing.T) {
	r, e := freshRoot(chash([]byte("fixture")))
	if e != nil {
		t.Fatal(e)
	}
	for i := range 256 {
		ws := chash([]byte(fmt.Sprintf("ws-%d", i)))
		if _, _, e = r.slot(ws, fmt.Sprintf("ID.%d", i), true); e != nil {
			t.Fatal(e)
		}
	}
	if _, _, e = r.slot(chash([]byte("excess")), "extra", true); !errors.Is(e, errAuthorityCapacity) {
		t.Fatal(e)
	}
	raw, e := r.encode()
	if e != nil || len(raw) > 512<<10 {
		t.Fatal(e, len(raw))
	}
	t.Logf("semantic_root256_identity_slots_bytes=%d", len(raw))
	a, _ := v2Base("Model")
	b, _ := v2Base("model")
	if strings.EqualFold(a, b) || a != "Model-"+chash([]byte("Model"))+".json" {
		t.Fatal(a, b)
	}
}

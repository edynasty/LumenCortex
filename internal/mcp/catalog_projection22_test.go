//go:build darwin || linux

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"golang.org/x/sys/unix"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestD5Projection22ProcessPublicationBoundaries(t *testing.T) {
	const child = "LC_TEST_OWNED_SCOPE22_PHASE"
	const baseKey = "LC_TEST_OWNED_SCOPE22_BASE"
	if phase := os.Getenv(child); phase != "" {
		j := rootTestOpen(t, os.Getenv(baseKey))
		g, e := j.docs.hold()
		if e != nil {
			t.Fatal(e)
		}
		l := g.byKind[0]
		doc := j.docs[0].doc
		old, expected, e := readBoundedScopeDocument(doc)
		if e != nil {
			t.Fatal(e)
		}
		next := map[string]Config{}
		for k, v := range old {
			v.HostOnly = !v.HostOnly
			next[k] = v
		}
		raw, _ := json.Marshal(ConfigFile{Servers: next})
		goal := chash(append([]byte("lc.catalog.config.v2\x00\x01"), raw...))
		if e = l.t.prepare(l.t.current, goal, old, next); e != nil {
			t.Fatal(e)
		}
		if e = l.persist(); e != nil {
			t.Fatal(e)
		}
		if phase != "prearmed" {
			if e = l.t.advance(l.t.prep.txn, 1, 2); e != nil {
				t.Fatal(e)
			}
			if e = l.persist(); e != nil {
				t.Fatal(e)
			}
		}
		if phase == "published" {
			p, e := safefs.PinCatalogDocument(doc)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = p.Publish(safefs.NewPublication(doc, expected, configDigest(raw)), raw); e != nil {
				t.Fatal(e)
			}
		}
		// Exit deliberately without application cleanup, keeping real document
		// locks and handles live until the OS closes them on process death.
		os.Exit(23)
	}
	for _, phase := range []string{"prearmed", "started", "published"} {
		t.Run(phase, func(t *testing.T) {
			base, j := rootFixtureV2(t)
			old := p22row(t, j, rootTestCap().ID)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestD5Projection22ProcessPublicationBoundaries$")
			cmd.Env = append(os.Environ(), child+"="+phase, baseKey+"="+base)
			b, e := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(e, &exit) || exit.ExitCode() != 23 {
				t.Fatalf("child exit %v %s", e, b)
			}
			e = j.reconcileScopeKind(ctx, 0)
			if phase == "started" {
				if !errors.Is(e, errAuthorityUnknown) {
					t.Fatalf("previous bytes certified ambiguous started save: %v", e)
				}
				if g, e := j.docs.hold(); e == nil {
					g.close()
					t.Fatal("uncertain scope offered a grant")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			now := p22row(t, j, old.id)
			if now.epoch != old.epoch || ((now.projection != old.projection) != (phase == "published")) {
				t.Fatal(phase, old, now)
			}
		})
	}
}

func TestD5Catalog22NativeResources(t *testing.T) {
	p, j := rootFixtureV2(t)
	c := rootTestCap()
	p22edit(t, j, func(m map[string]Config) {
		for i := 1; i < 64; i++ {
			x := rootTestConfig()
			x.ID = fmt.Sprintf("owned-%02d", i)
			m[x.ID] = x
		}
	})
	ctx := context.Background()
	var rl unix.Rlimit
	if e := unix.Getrlimit(unix.RLIMIT_NOFILE, &rl); e != nil {
		t.Fatal(e)
	}
	fds := func() int {
		n := 0
		for i := uint64(0); i < min(rl.Cur, uint64(65536)); i++ {
			if _, e := unix.FcntlInt(uintptr(i), unix.F_GETFD, 0); e == nil {
				n++
			}
		}
		return n
	}
	runtime.GC()
	var before, holding runtime.MemStats
	runtime.ReadMemStats(&before)
	n0 := fds()
	stages := make([]*catalogStager, 0, 64)
	defer func() {
		for _, s := range stages {
			if s != nil {
				s.close()
			}
		}
	}()
	guards, e := j.docs.hold()
	if e != nil {
		t.Fatal(e)
	}
	rows := append([]scopeRowV2(nil), guards.byKind[0].t.rows...)
	guards.close()
	if len(rows) != 64 {
		t.Fatal(len(rows))
	}
	start := time.Now()
	for _, row := range rows {
		x := rootTestConfig()
		x.ID = row.id
		cc := c
		cc.ID = row.id
		cc.BindEpoch = row.epoch
		cc.Projection = row.projection
		cc.BindingDigest = row.digest
		cc.LegacyFP = catalogFingerprint(x, ScopeGlobal)
		s := rootStart(t, j, cc, "read_owned")
		stages = append(stages, s)
	}
	stageDur := time.Since(start)
	hi := fds()
	runtime.GC()
	runtime.ReadMemStats(&holding)
	mt, e := os.Stat(filepath.Join(p, "v2", ".meta", "manifest.v2"))
	if e != nil {
		t.Fatal(e)
	}
	root, e := j.open(ctx)
	if e != nil {
		t.Fatal(e)
	}
	gate := make(chan struct{})
	dur := make(chan time.Duration, 64)
	var wg sync.WaitGroup
	for range 64 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-gate
			at := time.Now()
			x, e := j.open(ctx)
			if x != nil {
				x.lock.Close()
			}
			if !errors.Is(e, syscall.EWOULDBLOCK) && !errors.Is(e, syscall.EAGAIN) {
				t.Errorf("expected bounded busy refusal: %v", e)
			}
			dur <- time.Since(at)
		}()
	}
	close(gate)
	wg.Wait()
	close(dur)
	root.lock.Close()
	var sample []time.Duration
	for v := range dur {
		sample = append(sample, v)
	}
	sort.Slice(sample, func(i, j int) bool { return sample[i] < sample[j] })
	for i, s := range stages {
		if e = s.close(); e != nil {
			t.Fatal(e)
		}
		stages[i] = nil
	}
	var mx, all time.Duration
	settled, entries := 0, 0
	for range 8 {
		at := time.Now()
		report, e := j.recoverOne(ctx, at.Add(2*time.Second))
		took := time.Since(at)
		all += took
		if took > mx {
			mx = took
		}
		if e != nil {
			t.Fatal(e)
		}
		if report.Slots > 32 || report.Entries > 256 {
			t.Fatal(report)
		}
		settled += report.Stages
		entries += report.Entries
	}
	after := fds()
	if hi < n0+64 || after > n0+3 || settled != 64 {
		t.Fatalf("fd baseline/holding/after=%d/%d/%d, stages=%d", n0, hi, after, settled)
	}
	var rss unix.Rusage
	if e := unix.Getrusage(unix.RUSAGE_SELF, &rss); e != nil {
		t.Fatal(e)
	}
	scale := int64(1)
	if runtime.GOOS == "linux" {
		scale = 1024
	}
	raw, e := os.ReadFile(filepath.Join(p, "v2", ".meta", "manifest.v2"))
	if e != nil {
		t.Fatal(e)
	}
	mt0 := time.Now()
	for range 100 {
		tab, e := readRootV2(raw, j.key)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = tab.encode(); e != nil {
			t.Fatal(e)
		}
	}
	t.Logf("process peak RSS bytes=%d; 100 root decode+encode+strict semantic rereads after settlement (root %d bytes): %v", int64(rss.Maxrss)*scale, len(raw), time.Since(mt0))
	t.Logf("native=%s/%s controlled 1 root,64 separate concurrently held stages,small owned payload; fd baseline=%d held=%d after=%d; GC heapAlloc baseline=%d held=%d; cumulative allocated delta=%d; root bytes with 64 reservations=%d; setup=%s; 64 simultaneous busy try-lock p50=%s p95=%s max=%s; 8 bounded recovery passes wall=%s max=%s, slots=256 entries=%d reclaimed=%d", runtime.GOOS, runtime.GOARCH, n0, hi, after, before.HeapAlloc, holding.HeapAlloc, holding.TotalAlloc-before.TotalAlloc, mt.Size(), stageDur, sample[31], sample[60], sample[63], all, mx, entries, settled)
}
func p22row(t *testing.T, j rootJournal, id string) scopeRowV2 {
	t.Helper()
	g, e := j.docs.hold()
	if e != nil {
		t.Fatal(e)
	}
	defer g.close()
	r, ok := g.byKind[0].t.row(id)
	if !ok {
		t.Fatalf("missing %s", id)
	}
	return r
}
func p22edit(t *testing.T, j rootJournal, change func(map[string]Config)) {
	t.Helper()
	c, d, e := readBoundedScopeDocument(j.docs[0].doc)
	if e != nil {
		t.Fatal(e)
	}
	change(c)
	raw, e := json.Marshal(ConfigFile{Servers: c})
	if e != nil {
		t.Fatal(e)
	}
	p, e := j.saveScope(context.Background(), raw, d)
	if e != nil || p.Outcome != safefs.DurablyPublished {
		t.Fatal(p, e)
	}
}
func TestD5Projection22MultiProcess(t *testing.T) {
	const k = "LC_D5_OWNED_PROJECTION22"
	ctx := context.Background()
	c := rootTestCap()
	if p := os.Getenv(k); p != "" {
		j := rootTestOpen(t, p)
		initial := p22row(t, j, c.ID)
		other := p22row(t, j, "unrelated")
		for _, hide := range []bool{true, false} {
			p22edit(t, j, func(m map[string]Config) { v := m[c.ID]; v.HostOnly = hide; m[c.ID] = v })
			now := p22row(t, j, c.ID)
			if now.epoch != initial.epoch || unum(now.projection) <= unum(initial.projection) || p22row(t, j, "unrelated") != other {
				t.Fatal("projection or unrelated row", now, initial)
			}
			initial = now
		}
		return
	}
	p, j := rootFixtureV2(t)
	p22edit(t, j, func(m map[string]Config) { v := rootTestConfig(); v.ID = "unrelated"; m[v.ID] = v })
	orig := p22row(t, j, c.ID)
	if orig.projection != c.Projection {
		t.Fatal(orig)
	}
	base, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	for _, n := range []string{"v2", "v2/.meta", "v2/" + c.Workspace[:16]} {
		if e = os.Mkdir(filepath.Join(base, n), 0700); e != nil {
			t.Fatal(e)
		}
	}
	fs, e := safefs.Open(base)
	if e != nil {
		t.Fatal(e)
	}
	defer fs.Close()
	key, e := catalogRootIdentity(base)
	if e != nil {
		t.Fatal(e)
	}
	j2 := rootJournal{fs, key, j.docs}
	if e = j2.bootstrap(); e != nil {
		t.Fatal(e)
	}
	st := rootStart(t, j2, c, "owned-old")
	defer st.close()
	if _, e = j.saveScope(ctx, []byte("{}"), "not-current"); !errors.Is(e, ErrConfigConflict) || p22row(t, j, c.ID) != orig {
		t.Fatal("losing revision visible", e)
	}
	proc, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(proc, os.Args[0], "-test.run=^TestD5Projection22MultiProcess$")
	cmd.Env = append(os.Environ(), k+"="+p)
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("owned independent writer: %v %s", e, b)
	}
	now := p22row(t, j2, c.ID)
	if now.digest != orig.digest || now.epoch != orig.epoch || now.projection == orig.projection {
		t.Fatal("A/B/A stamps", orig, now)
	}
	if e := st.finish(ctx, c); !errors.Is(e, errAuthorityFenced) {
		t.Fatal("obsolete stage result", e)
	}
	if _, e = os.Stat(filepath.Join(base, positiveRel(c.Workspace, c.ID))); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("obsolete writer installed", e)
	}
	c.Projection = now.projection
	fresh := rootStart(t, j2, c, "owned-new")
	defer fresh.close()
	if e = fresh.finish(ctx, c); e != nil {
		t.Fatal(e)
	}
}
func TestD5Scope22ActualMaxAndPriorVersion(t *testing.T) {
	h := strings.Repeat("f", 64)
	s, e := newScopeV2(1, h, h)
	if e != nil {
		t.Fatal(e)
	}
	s.inc = strings.Repeat("f", 32)
	s.trustI = s.inc
	s.trustU = ustr(math.MaxUint64)
	s.trustState = 2
	start := uint64(math.MaxUint64) - 257
	s.high = math.MaxUint64
	s.state = 2
	s.prep = &scopePrepareV2{state: 2, prev: h, target: chash([]byte("target")), txn: ustr(start + 129)}
	for i := uint64(1); i <= 64; i++ {
		id := fmt.Sprintf("%064x", i)
		s.rows = append(s.rows, scopeRowV2{id, ustr(start + i), ustr(start + 64 + i), h, 3})
		s.prep.rows = append(s.prep.rows, scopeRowV2{id, ustr(start + 129 + i), ustr(start + 193 + i), s.prep.target, 3})
	}
	raw, e := s.encode()
	if e != nil || len(raw) != 23012 || len(raw) > safefs.CatalogScopeBytes {
		t.Fatal(len(raw), e)
	}
	if _, e = readScopeV2(raw, h); e != nil {
		t.Fatal(e)
	}
	v, e := safefs.DecodeAuthority(raw, 13, safefs.CatalogScopeBytes)
	if e != nil {
		t.Fatal(e)
	}
	v[0] = 21
	for _, v2 := range []any{v[11], v[12].([]any)[5]} {
		rows := v2.([]any)
		for i, value := range rows {
			a := value.([]any)
			rows[i] = []any{a[0], a[1], a[3], a[4]}
		}
	}
	old, e := safefs.SealAuthority(v, 13, safefs.CatalogScopeBytes)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = readScopeV2(old, h); e == nil {
		t.Fatal("incompatible prior scope adopted")
	}
	t.Logf("actual_semantic_tag22_max=%d headroom=%d prior_width=%d", len(raw), safefs.CatalogScopeBytes-len(raw), len(old))
	z, e := newScopeV2(0, h, h)
	if e != nil {
		t.Fatal(e)
	}
	z.high = math.MaxUint64
	if e = z.prepare(h, h, nil, nil); !errors.Is(e, errAuthorityCapacity) || z.prep != nil || z.high != math.MaxUint64 {
		t.Fatal("wrapped at capacity", e)
	}
}

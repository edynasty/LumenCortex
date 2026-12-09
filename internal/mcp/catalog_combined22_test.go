//go:build darwin || linux

package mcp

import (
	"context"
	"errors"
	"fmt"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestD5Scope22PreparedWithStagedWriter(t *testing.T) {
	_, j := rootFixtureV2(t)
	c := rootTestCap()
	ctx := context.Background()
	st := rootStart(t, j, c, "owned-prepared")
	defer st.close()
	g, e := j.docs.hold()
	if e != nil {
		t.Fatal(e)
	}
	l := g.byKind[0]
	old, _, e := readBoundedScopeDocument(j.docs[0].doc)
	if e != nil {
		t.Fatal(e)
	}
	if e = l.t.prepare(l.t.current, chash([]byte("owned-planned-target")), old, old); e != nil {
		t.Fatal(e)
	}
	if e = l.persist(); e != nil {
		t.Fatal(e)
	}
	g.close()
	if e = st.finish(ctx, c); e == nil {
		t.Fatal("CS3: unresolved prepare allowed staged publication")
	}
	if e = j.reconcileScopeOne(ctx); e != nil {
		t.Fatal(e)
	}
	row := p22row(t, j, c.ID)
	if row.epoch != c.BindEpoch || row.projection != c.Projection {
		t.Fatal("unpublished prepare changed active grant")
	}
}
func TestD5Scope22CapacityPendingClaim(t *testing.T) {
	base, j := rootFixtureV2(t)
	ctx := context.Background()
	orig := rootTestCap()
	writerDir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	for _, p := range []string{"v2", "v2/.meta", "v2/" + orig.Workspace[:16]} {
		if e = os.Mkdir(filepath.Join(writerDir, p), 0700); e != nil {
			t.Fatal(e)
		}
	}
	fs, e := safefs.Open(writerDir)
	if e != nil {
		t.Fatal(e)
	}
	defer fs.Close()
	key, e := catalogRootIdentity(writerDir)
	if e != nil {
		t.Fatal(e)
	}
	writer := rootJournal{fs, key, j.docs}
	if e = writer.bootstrap(); e != nil {
		t.Fatal(e)
	}
	positive := rootStart(t, j, orig, "owned-existing")
	if e = positive.finish(ctx, orig); e != nil {
		t.Fatal(e)
	}
	positive.close()
	x, e := j.open(ctx)
	if e != nil {
		t.Fatal(e)
	}
	_, slot, e := x.r.slot(orig.Workspace, orig.ID, false)
	if e != nil {
		t.Fatal(e)
	}
	dig := chash([]byte("owned-empty"))
	if e = x.r.arm(slot, 0, 0, dig, dig); e != nil {
		t.Fatal(e)
	}
	if e = x.save(); e != nil {
		t.Fatal(e)
	}
	x.lock.Close()
	stages := make([]*catalogStager, 0, 256)
	defer func() {
		for _, s := range stages {
			if s != nil {
				s.close()
			}
		}
	}()
	for batch := 0; batch < 4; batch++ {
		p22edit(t, writer, func(m map[string]Config) {
			clear(m)
			for col := 0; col < 64; col++ {
				num := batch*64 + col
				c := rootTestConfig()
				if num != 0 {
					c.ID = fmt.Sprintf("capacity-%03d", num)
				}
				m[c.ID] = c
			}
		})
		g, e := j.docs.hold()
		if e != nil {
			t.Fatal(e)
		}
		rows := append([]scopeRowV2(nil), g.byKind[0].t.rows...)
		g.close()
		for _, r := range rows {
			cfg := rootTestConfig()
			cfg.ID = r.id
			c := orig
			c.ID = r.id
			c.BindEpoch = r.epoch
			c.Projection = r.projection
			c.BindingDigest = r.digest
			c.LegacyFP = catalogFingerprint(cfg, ScopeGlobal)
			s := rootStart(t, j, c, "owned-pending")
			stages = append(stages, s)
		}
	}
	x, e = j.open(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = x.r.leaseIndex(); !errors.Is(e, errAuthorityCapacity) {
		t.Fatal("256 held bank leases not full", e)
	}
	if _, _, e = x.r.slot(orig.Workspace, "new-capacity", true); !errors.Is(e, errAuthorityCapacity) {
		t.Fatal("257th slot accepted", e)
	}
	x.lock.Close()
	for i, s := range stages {
		if e = s.close(); e != nil {
			t.Fatal(e)
		}
		stages[i] = nil
	}
	var claims, reclaimed int
	for range 8 {
		rr, e := j.recoverOne(ctx, time.Now().Add(2*time.Second))
		if e != nil {
			t.Fatal(e)
		}
		if rr.Slots > 32 || rr.Entries > 256 {
			t.Fatal(rr)
		}
		claims += rr.Settled
		reclaimed += rr.Stages
	}
	if claims != 1 || reclaimed != 256 {
		t.Fatalf("CS4 in-place recovery: %d claims / %d stages", claims, reclaimed)
	}
	if _, e = os.Stat(filepath.Join(base, positiveRel(orig.Workspace, orig.ID))); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	t.Log("CS4: 256 actual retained bank/temp FD pairs, 257th refused; 1 prior intent and 256 released stages settled without a spare slot")
}

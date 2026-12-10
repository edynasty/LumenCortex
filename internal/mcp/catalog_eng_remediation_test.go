//go:build linux || darwin

package mcp

import (
	"bytes"
	"context"
	"errors"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEngRem04RevalidatesAfterDroppingOuterLeases(t *testing.T) {
	_, j := rootFixtureV2(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	held, e := j.open(ctx)
	if e != nil {
		t.Fatal(e)
	}
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		close(started)
		g, x, er := j.acquireWork(ctx, -2)
		if er == nil {
			x.lock.Close()
			g.close()
		}
		done <- er
	}()
	<-started
	time.Sleep(20 * time.Millisecond)
	src := j.docs[0]
	var l *safefs.CatalogLease
	e = safefs.RetryCatalogContention(ctx, func() error { var err error; l, err = src.fs.TryCatalogLease("scope.lock", false, false); return err })
	if e != nil {
		held.lock.Close()
		t.Fatal("outer lock retained across sleep", e)
	}
	raw, e := l.ReadAuthority("scope.v2")
	if e != nil {
		l.Close()
		held.lock.Close()
		t.Fatal(e)
	}
	state, e := readScopeV2(raw, src.key)
	if e != nil {
		l.Close()
		held.lock.Close()
		t.Fatal(e)
	}
	state.quarantine = 1
	e = (lockedScope{l, state}).persist()
	l.Close()
	held.lock.Close()
	if e != nil {
		t.Fatal(e)
	}
	if e = <-done; !errors.Is(e, errAuthorityUnknown) {
		t.Fatal("changed readset was not revalidated", e)
	}
}
func TestEngRem03OlderObservationPreservesNewerPositive(t *testing.T) {
	p, j := rootFixtureV2(t)
	ctx := context.Background()
	c := rootTestCap()
	s := rootStart(t, j, c, "first")
	if e := s.finish(ctx, c); e != nil {
		t.Fatal(e)
	}
	s.close()
	g, x, e := j.acquireWork(ctx, -2)
	if e != nil {
		t.Fatal(e)
	}
	c.observed, e = x.observed(c.Workspace, c.ID)
	x.lock.Close()
	g.close()
	if e != nil {
		t.Fatal(e)
	}
	newer := rootStart(t, j, c, "new")
	if e = newer.finish(ctx, c); e != nil {
		t.Fatal(e)
	}
	newer.close()
	file := filepath.Join(p, positiveRel(c.Workspace, c.ID))
	before, e := os.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	e = j.retireEmpty(ctx, c, nil)
	if !errors.Is(e, errAuthorityFenced) {
		t.Fatal(e)
	}
	after, e := os.ReadFile(file)
	if e != nil || string(after) != string(before) {
		t.Fatal("new publication changed", e)
	}
}
func TestEngRem05ScopeObservedDriftDoesNotReportCAS(t *testing.T) {
	base, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	doc := filepath.Join(base, "mcp.json")
	b := []byte("{}")
	if e = os.WriteFile(doc, b, 0600); e != nil {
		t.Fatal(e)
	}
	meta, key, e := safefs.CatalogDocumentAddress(doc, "scope")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.MkdirAll(meta, 0700); e != nil {
		t.Fatal(e)
	}
	fs, e := safefs.Open(meta)
	if e != nil {
		t.Fatal(e)
	}
	defer fs.Close()
	l, e := fs.TryCatalogLease("scope.lock", true, false)
	if e != nil {
		t.Fatal(e)
	}
	im, _ := scopeDocImage(doc)
	s, e := newScopeV2(0, key, im)
	if e != nil {
		t.Fatal(e)
	}
	if e = (lockedScope{l, s}).persist(); e != nil {
		t.Fatal(e)
	}
	l.Close()
	_, e = SaveConfigCAS(doc, nil, "wrong-CAS")
	if !errors.Is(e, ErrConfigConflict) {
		t.Fatal(e)
	}
	changed := []byte("{ }\n")
	if e = os.WriteFile(doc, changed, 0600); e != nil {
		t.Fatal(e)
	}
	_, e = SaveConfigCAS(doc, nil, configDigest(changed))
	if !errors.Is(e, errAuthorityUnknown) || errors.Is(e, ErrConfigConflict) || !errors.Is(e, safefs.ErrSaveUnpublished) {
		t.Fatal(e)
	}
	l, e = fs.TryCatalogLease("scope.lock", false, false)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	raw, e := l.ReadAuthority("scope.v2")
	if e != nil {
		t.Fatal(e)
	}
	tab, e := readScopeV2(raw, key)
	if e != nil || tab.quarantine != 1 || tab.current != im {
		t.Fatal(tab, e)
	}
}

func TestEngRem05ScopeDriftPreservesRetirement(t *testing.T) {
	ctx := context.Background()
	base, j := rootFixtureV2(t)
	c := rootTestCap()
	staged := rootStart(t, j, c, "owned fixture")
	err := staged.finish(ctx, c)
	staged.close()
	if err != nil {
		t.Fatal(err)
	}
	src := j.docs[0]
	_, expected, err := readBoundedScopeDocument(src.doc)
	if err != nil {
		t.Fatal(err)
	}
	original := []byte("{}")
	if p, err := j.saveScope(ctx, original, expected); err != nil || p.Outcome != safefs.DurablyPublished {
		t.Fatalf("could not create a committed retirement obligation: %+v %v", p, err)
	}
	readRoot := func() []byte {
		t.Helper()
		x, err := j.open(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer x.lock.Close()
		_, s, err := x.r.slot(c.Workspace, c.ID, false)
		if err != nil || s[6] == nil || s[6].([]any)[14] != 1 {
			t.Fatalf("committed retirement evidence missing: %v", err)
		}
		raw, err := x.lock.ReadAuthority("manifest.v2")
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	rootBefore := readRoot()
	positivePath := filepath.Join(base, positiveRel(c.Workspace, c.ID))
	positiveBefore, err := os.ReadFile(positivePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, doc := range [][]byte{[]byte("{ }\n"), original} {
		if err := os.WriteFile(src.doc, doc, 0o600); err != nil {
			t.Fatal(err)
		}
		report, err := j.recoverOne(ctx, time.Now().Add(time.Second))
		if !errors.Is(err, errAuthorityUnknown) || report.Settled != 0 || !bytes.Equal(rootBefore, readRoot()) {
			t.Fatalf("unverifiable scope changed retirement evidence: %+v %v", report, err)
		}
		if raw, err := os.ReadFile(positivePath); err != nil || !bytes.Equal(raw, positiveBefore) {
			t.Fatalf("catalog image changed without verified continuity: %v", err)
		}
	}
}

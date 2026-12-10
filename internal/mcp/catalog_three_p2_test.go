//go:build darwin || linux

package mcp

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/edynasty/LumenCortex/internal/safefs"
)

// Project kind 1 in the test fixture has an empty document and no bindings;
// these tests exercise journal/file consistency, not an external service.
func TestThreeP2ScopePendingObservation(t *testing.T) {
	for _, c := range []struct {
		name              string
		state             int
		disk              string
		wantFence, settle bool
	}{
		{"prearm-target", 1, "target", true, false}, {"prearm-other", 1, "other", true, false},
		{"committed-previous", 3, "previous", true, false}, {"committed-absent", 3, "absent", true, false},
		{"started-other", 2, "other", true, false}, {"unknown-other", 5, "other", true, false},
		{"started-previous-indeterminate", 2, "previous", false, false}, {"unknown-previous-indeterminate", 5, "previous", false, false},
		{"prearm-previous", 1, "previous", false, true}, {"started-target", 2, "target", false, true}, {"committed-target", 3, "target", false, true}, {"unknown-target", 5, "target", false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, j := rootFixtureV2(t)
			src := j.docs[1]
			previous, er := os.ReadFile(src.doc)
			if er != nil {
				t.Fatal(er)
			}
			target := []byte("{ }\n")
			other := []byte("indeterminate input")
			read := func() lockedScope {
				t.Helper()
				l, e := src.fs.TryCatalogLease("scope.lock", false, false)
				if e != nil {
					t.Fatal(e)
				}
				b, e := l.ReadAuthority("scope.v2")
				if e != nil {
					l.Close()
					t.Fatal(e)
				}
				x, e := readScopeV2(b, src.key)
				if e != nil {
					l.Close()
					t.Fatal(e)
				}
				return lockedScope{l, x}
			}
			l := read()
			x := l.t
			th := chash(append([]byte("lc.catalog.config.v2\x00\x01"), target...))
			if er = x.prepare(x.current, th, nil, nil); er != nil {
				t.Fatal(er)
			}
			id := x.prep.txn
			if c.state != 1 {
				if er = x.advance(id, 1, 2); er != nil {
					t.Fatal(er)
				}
			}
			if c.state == 3 || c.state == 5 {
				if er = x.advance(id, 2, c.state); er != nil {
					t.Fatal(er)
				}
			}
			er = l.persist()
			l.lock.Close()
			if er != nil {
				t.Fatal(er)
			}
			// Compare two separately decoded records (nil vs empty decoded row slices).
			snap := read()
			x = snap.t
			snap.lock.Close()
			if c.disk == "absent" {
				er = os.Remove(src.doc)
			} else {
				er = os.WriteFile(src.doc, map[string][]byte{"previous": previous, "target": target, "other": other}[c.disk], 0600)
			}
			if er != nil {
				t.Fatal(er)
			}
			er = j.reconcileScopeKind(context.Background(), 1)
			if c.settle && er != nil || !c.settle && !errors.Is(er, errAuthorityUnknown) {
				t.Fatalf("recovery %v", er)
			}
			now := read()
			current := now.t
			now.lock.Close()
			if !c.settle {
				if c.wantFence {
					x.quarantine = 1
				}
				if !reflect.DeepEqual(x, current) {
					t.Fatal("incorrect disposition or lost prepared evidence")
				}
				if c.wantFence {
					if er = os.WriteFile(src.doc, previous, 0600); er != nil {
						t.Fatal(er)
					}
					if er = j.reconcileScopeKind(context.Background(), 1); !errors.Is(er, errAuthorityUnknown) {
						t.Fatal("fence did not persist", er)
					}
					next := read()
					defer next.lock.Close()
					if !reflect.DeepEqual(current, next.t) {
						t.Fatal("changed fenced transaction")
					}
				}
			} else if current.prep != nil || current.quarantine != 0 || (current.state != 0 && current.state != 4) {
				t.Fatal("legitimate recovery did not settle")
			}
		})
	}
}

func TestThreeP2ScopePendingWriter(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	path := filepath.Join(base, "mcp.json")
	prev, target := []byte("{}"), []byte("{ }\n")
	if err = os.WriteFile(path, prev, 0600); err != nil {
		t.Fatal(err)
	}
	meta, key, err := safefs.CatalogDocumentAddress(path, "scope")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(meta, 0700); err != nil {
		t.Fatal(err)
	}
	fs, err := safefs.Open(meta)
	if err != nil {
		t.Fatal(err)
	}
	defer fs.Close()
	l, err := fs.TryCatalogLease("scope.lock", true, false)
	if err != nil {
		t.Fatal(err)
	}
	h := func(raw []byte) string { return chash(append([]byte("lc.catalog.config.v2\x00\x01"), raw...)) }
	tab, err := newScopeV2(0, key, h(prev))
	if err != nil {
		t.Fatal(err)
	}
	if err = tab.prepare(h(prev), h(target), nil, nil); err != nil {
		t.Fatal(err)
	}
	err = (lockedScope{l, tab}).persist()
	l.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, target, 0600); err != nil {
		t.Fatal(err)
	}
	used, _, err := writeEnrolledScopeKind(context.Background(), path, prev, "wrong-CAS", 0)
	if !used || !errors.Is(err, errAuthorityUnknown) || !errors.Is(err, safefs.ErrSaveUnpublished) || errors.Is(err, ErrConfigConflict) {
		t.Fatal("incorrect pending observation", err)
	}
	l, err = fs.TryCatalogLease("scope.lock", false, false)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := l.ReadAuthority("scope.v2")
	l.Close()
	if err != nil {
		t.Fatal(err)
	}
	got, err := readScopeV2(stored, key)
	if err != nil || got.quarantine != 1 || got.prep == nil || got.prep.txn != tab.prep.txn || got.state != 1 {
		t.Fatal("persisted scope disposition", err)
	}
	// Simulate failed persistence with this test's already closed lease. It
	// cannot publish or weaken any real record; this memory fence is not disk proof.
	tmp, err := newScopeV2(0, key, h(prev))
	if err != nil {
		t.Fatal(err)
	}
	q := lockedScope{l, tmp}
	if e := fenceScope(q); !errors.Is(e, errAuthorityUnknown) || !scopeVolatile.Denied(tmp.key, tmp.inc) {
		t.Fatal("missing volatile failure disposition", e)
	}
	if b, e := os.ReadFile(path); e != nil || !bytes.Equal(b, target) {
		t.Fatal("writer changed document on refusal", e)
	}
}

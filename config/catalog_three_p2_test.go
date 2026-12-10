//go:build darwin || linux

package config

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/edynasty/LumenCortex/internal/safefs"
)

// These isolated documents change formatting only. The pending transactions
// never add a workspace grant. Read back the actual journal, not just an error.
func TestThreeP2TrustPendingObservation(t *testing.T) {
	for _, c := range []struct {
		name              string
		state             int
		disk              string
		wantFence, settle bool
	}{
		{"prearmed-foreign", 1, "other", true, false}, {"prearmed-target", 1, "target", true, false},
		{"committed-previous", 3, "previous", true, false}, {"committed-absent", 3, "absent", true, false},
		{"started-other", 2, "other", true, false}, {"unknown-other", 5, "other", true, false},
		{"started-previous-indeterminate", 2, "previous", false, false}, {"unknown-previous-indeterminate", 5, "previous", false, false},
		{"prearm-previous", 1, "previous", false, true}, {"started-target", 2, "target", false, true},
		{"committed-target", 3, "target", false, true}, {"unknown-target", 5, "target", false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			meta, doc, key, _, _ := catalogGTAFixture(t)
			j, close := openGTAFixture(t, meta, key)
			defer close()
			x, err := j.read()
			if err != nil {
				t.Fatal(err)
			}
			before, target, other := []byte("{}"), []byte("{ }\n"), []byte("indeterminate input")
			if err = x.prepare(docWitness(before, true), docWitness(target, true), nil, nil); err != nil {
				t.Fatal(err)
			}
			id := x.prep.txn
			if c.state != 1 {
				if err = x.mark(id, 1, 2); err != nil {
					t.Fatal(err)
				}
			}
			if c.state == 3 || c.state == 5 {
				if err = x.mark(id, 2, c.state); err != nil {
					t.Fatal(err)
				}
			}
			if err = j.store(x); err != nil {
				t.Fatal(err)
			}
			if c.disk == "absent" {
				err = os.Remove(doc)
			} else {
				err = os.WriteFile(doc, map[string][]byte{"previous": before, "target": target, "other": other}[c.disk], 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			err = j.recover(context.Background(), doc)
			if c.settle && err != nil || !c.settle && !errors.Is(err, errTrustUnknown) {
				t.Fatalf("recovery: %v", err)
			}
			got, err := j.read()
			if err != nil {
				t.Fatal(err)
			}
			if !c.settle {
				if c.wantFence {
					x.quarantine = 1
				}
				if !reflect.DeepEqual(x, got) {
					t.Fatalf("pending identity/decision/rows were not retained, fence=%v", c.wantFence)
				}
				if c.wantFence {
					if err = os.WriteFile(doc, before, 0600); err != nil {
						t.Fatal(err)
					}
					if err = j.recover(context.Background(), doc); !errors.Is(err, errTrustUnknown) {
						t.Fatal("quarantine cleared", err)
					}
					again, e := j.read()
					if e != nil || !reflect.DeepEqual(again, got) {
						t.Fatal("stable quarantine changed", e)
					}
				}
			} else if got.prep != nil || got.quarantine != 0 || (got.decision != 0 && got.decision != 4) {
				t.Fatal("legitimate recovery did not settle")
			}
		})
	}
}

func TestThreeP2TrustPendingWriteStorageFault(t *testing.T) {
	meta, doc, key, _, _ := catalogGTAFixture(t)
	j, done := openGTAFixture(t, meta, key)
	defer done()
	x, err := j.read()
	if err != nil {
		t.Fatal(err)
	}
	before, target := []byte("{}"), []byte("{ }\n")
	if err = x.prepare(docWitness(before, true), docWitness(target, true), nil, nil); err != nil {
		t.Fatal(err)
	}
	if err = j.store(x); err != nil {
		t.Fatal(err)
	}
	existing, err := j.lock.ReadAuthority("trust.v2")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(doc, target, 0600); err != nil {
		t.Fatal(err)
	}
	fault := errors.New("test quarantine storage not confirmed")
	w := trustWrites{func(p safefs.Publication, _ []byte) (safefs.Publication, error) {
		t.Fatal("candidate document unexpectedly reached publication")
		return p, nil
	}, func(table *trustTable) error {
		if table.quarantine != 1 || table.prep.txn != x.prep.txn {
			t.Fatal("lost intent")
		}
		return fault
	}}
	_, err = j.saveWith(context.Background(), doc, before, Digest(target), w)
	raw, e := j.lock.ReadAuthority("trust.v2")
	if !errors.Is(err, ErrSaveUnpublished) || !errors.Is(err, fault) || errors.Is(err, ErrConflict) || e != nil || !bytes.Equal(raw, existing) || !trustVolatile.Denied(x.key, x.inc) {
		t.Fatalf("fault truth: %v, %v", err, e)
	}
	if _, er := j.read(); !errors.Is(er, errTrustUnknown) {
		t.Fatal("volatile fence not consulted", er)
	}
}

func TestThreeP2TrustObserverRetainsFence(t *testing.T) {
	meta, doc, key, workspace, _ := catalogGTAFixture(t)
	j, close := openGTAFixture(t, meta, key)
	tab, e := j.read()
	if e != nil {
		t.Fatal(e)
	}
	target := []byte("{ }\n")
	if e = tab.prepare(tab.doc, docWitness(target, true), nil, nil); e != nil {
		t.Fatal(e)
	}
	if e = j.store(tab); e != nil {
		t.Fatal(e)
	}
	close()
	if e = os.WriteFile(doc, target, 0600); e != nil {
		t.Fatal(e)
	}
	r, e := safefs.Open(meta)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	parent, e := safefs.PhysicalCatalogDirectory(filepath.Dir(doc))
	if e != nil {
		t.Fatal(e)
	}
	p := CatalogTrustParticipant{root: r, doc: doc, docParent: parent, key: key, workspace: workspace}
	snap, e := p.TryHold(context.Background())
	if snap != nil {
		snap.Close()
		t.Fatal("unexpected snapshot")
	}
	if !errors.Is(e, errTrustUnknown) {
		t.Fatal(e)
	}
	j, close = openGTAFixture(t, meta, key)
	defer close()
	got, e := j.read()
	if e != nil || got.quarantine != 1 || got.prep == nil || got.prep.txn != tab.prep.txn || got.decision != 1 {
		t.Fatal("read observer did not retain the pending disposition", e)
	}
}

func TestThreeP2SettledMembership(t *testing.T) {
	meta, doc, key, a, b := catalogGTAFixture(t)
	j, done := openGTAFixture(t, meta, key)
	defer done()
	hidden := filepath.Join(filepath.Dir(doc), "untracked")
	if err := os.Mkdir(hidden, 0700); err != nil {
		t.Fatal(err)
	}
	image, e := json.Marshal(File{TrustedWorkspaces: []string{a, b, hidden}})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = j.save(context.Background(), doc, image, Digest([]byte("{}"))); e != nil {
		t.Fatal(e)
	}
	established, e := j.lock.ReadAuthority("trust.v2")
	if e != nil {
		t.Fatal(e)
	}
	for _, d := range []string{hidden, b} {
		if e = os.Rename(d, d+"-parked"); e != nil {
			t.Fatal(e)
		}
		if e = j.recover(context.Background(), doc); e != nil {
			t.Fatalf("healthy unrelated workspace must stay operational: %v", e)
		}
		got, er := j.lock.ReadAuthority("trust.v2")
		if er != nil || !bytes.Equal(got, established) {
			t.Fatal("settled read changed authority", er)
		}
	}
	// A surviving tracked row contradicted by actual membership is never
	// accepted under the opaque exception. This pure comparison makes no grant.
	current, e := j.read()
	if e != nil {
		t.Fatal(e)
	}
	obs, e := observeMembership(image, true, key, false)
	if e != nil {
		t.Fatal(e)
	}
	known := wsTrustTestKey(t, a, key)
	for i, row := range current.rows {
		if row.key == known {
			current.rows[i].member = 0
		}
	}
	if obs.settledMembership(current) {
		t.Fatal("unrelated missing directories hid a surviving row contradiction")
	}
	// Without missing spellings the recorded physical set fingerprint is mandatory.
	obs.missing = map[string]bool{}
	if obs.settledMembership(current) {
		t.Fatal("incomplete set treated as exact")
	}
}

func TestThreeP2UnresolvedSave(t *testing.T) {
	for _, caseName := range []string{"partial-revocation", "new-unavailable"} {
		t.Run(caseName, func(t *testing.T) {
			meta, doc, key, a, b := catalogGTAFixture(t)
			j, done := openGTAFixture(t, meta, key)
			defer done()
			initial, _ := json.Marshal(File{TrustedWorkspaces: []string{a, b}})
			if _, e := j.save(context.Background(), doc, initial, Digest([]byte("{}"))); e != nil {
				t.Fatal(e)
			}
			original, e := j.lock.ReadAuthority("trust.v2")
			if e != nil {
				t.Fatal(e)
			}
			next := []string{a, b, filepath.Join(filepath.Dir(doc), "not-created")}
			if caseName == "partial-revocation" {
				for _, dir := range []string{a, b} {
					if e = os.Rename(dir, dir+"-parked"); e != nil {
						t.Fatal(e)
					}
				}
				next = []string{b}
			}
			request, _ := json.Marshal(File{TrustedWorkspaces: next})
			_, err := j.save(context.Background(), doc, request, Digest(initial))
			if !errors.Is(err, ErrTrustMembershipUnresolved) || !errors.Is(err, ErrSaveUnpublished) || errors.Is(err, ErrConflict) {
				t.Fatal("expected distinct prior-publication refusal", err)
			}
			got, e := os.ReadFile(doc)
			im, ie := j.lock.ReadAuthority("trust.v2")
			if e != nil || ie != nil || !bytes.Equal(initial, got) || !bytes.Equal(original, im) {
				t.Fatal("refusal changed input or journal", e, ie)
			}
		})
	}
}

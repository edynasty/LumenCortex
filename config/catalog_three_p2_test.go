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
	// Use a fresh journal per filesystem subtest. All recovery below is
	// read-only: also check the original config and journal bytes at cleanup.
	setup := func(t *testing.T) (trustJournal, string, string, string, []byte) {
		t.Helper()
		meta, doc, key, a, b := catalogGTAFixture(t)
		j, done := openGTAFixture(t, meta, key)
		t.Cleanup(done)
		untracked := filepath.Join(filepath.Dir(doc), "untracked")
		if err := os.Mkdir(untracked, 0700); err != nil {
			t.Fatal(err)
		}
		image, err := json.Marshal(File{TrustedWorkspaces: []string{a, b, untracked}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = j.save(context.Background(), doc, image, Digest([]byte("{}"))); err != nil {
			t.Fatal(err)
		}
		original, err := j.lock.ReadAuthority("trust.v2")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			stored, err := j.lock.ReadAuthority("trust.v2")
			if err != nil || !bytes.Equal(stored, original) {
				t.Error("settled read changed the journal", err)
			}
			raw, err := os.ReadFile(doc)
			if err != nil || !bytes.Equal(raw, image) {
				t.Error("settled read changed the document", err)
			}
		})
		return j, doc, b, untracked, image
	}

	t.Run("exact-and-unrelated-disappearance", func(t *testing.T) {
		j, doc, b, untracked, image := setup(t)
		tab, err := j.read()
		if err != nil {
			t.Fatal(err)
		}
		obs, err := observeMembership(doc, image, true, j.key, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, exact := obs.prior(tab, tab.set, false); !exact || len(obs.missing) != 0 {
			t.Fatal("fixture must start with an exact, fully visible set")
		}
		if !obs.settledMembership(tab) {
			t.Fatal("complete matching set was rejected")
		}
		if err = j.recover(context.Background(), doc); err != nil {
			t.Fatal(err)
		}
		for _, d := range []string{untracked, b} {
			if err = os.Rename(d, d+"-parked"); err != nil {
				t.Fatal(err)
			}
			if err = j.recover(context.Background(), doc); err != nil {
				t.Fatalf("unrelated disappearance must not block settled recovery: %v", err)
			}
		}
	})

	t.Run("inode-replaced-untracked", func(t *testing.T) {
		j, doc, _, untracked, image := setup(t)
		before := wsTrustTestKey(t, untracked, j.key)
		if err := os.Rename(untracked, untracked+"-parked"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(untracked, 0700); err != nil {
			t.Fatal(err)
		}
		after := wsTrustTestKey(t, untracked, j.key)
		tab, err := j.read()
		if err != nil {
			t.Fatal(err)
		}
		obs, err := observeMembership(doc, image, true, j.key, false)
		if err != nil {
			t.Fatal(err)
		}
		if before == after || obs.live[before] || !obs.live[after] || len(obs.missing) != 0 {
			t.Fatal("fixture must have a distinct live identity at the same spelling")
		}
		if _, exact := obs.prior(tab, tab.set, false); exact {
			t.Fatal("physical replacement unexpectedly reproduced the stored membership digest")
		}
		for _, row := range tab.rows {
			if !obs.live[row.key] || row.member != 1 || row.key == before || row.key == after {
				t.Fatal("replacement must be untracked; all tracked rows must be live members")
			}
		}
		if obs.settledMembership(tab) {
			t.Fatal("settled comparison accepted an inode replacement with zero missing spellings")
		}
		if err := j.recover(context.Background(), doc); !errors.Is(err, errTrustUnknown) {
			t.Fatalf("settled journal recovery must reject physical replacement: %v", err)
		}
	})

	// Exercise the strict count independently of the exact-set and live-row
	// guards. The extra untracked identity makes prior() inexact even after
	// adding back all unseen active rows. No snapshot or grant is requested.
	for _, tc := range []struct {
		name                    string
		unseen, missing         int
		liveMember, wantSettled bool
	}{
		{"zero-missing-one-unseen", 1, 0, true, false},
		{"below-one-of-two", 1, 2, true, true},
		{"equal-one-of-one", 1, 1, true, false},
		{"above-two-of-one", 2, 1, true, false},
		{"contradictory-live-row", 0, 1, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			live := trustH([]byte("visible"))
			recorded := map[string]bool{live: true, trustH([]byte("untracked")): true}
			unseen := []string{trustH([]byte("first")), trustH([]byte("second"))}[:tc.unseen]
			for _, k := range unseen {
				recorded[k] = true
			}
			set, err := setWitness(recorded)
			if err != nil {
				t.Fatal(err)
			}
			tab, err := newTrustTable(trustH([]byte("fixture")), docWitness(nil, true), set)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = tab.enroll(live, tc.liveMember); err != nil {
				t.Fatal(err)
			}
			for _, k := range unseen {
				if _, err = tab.enroll(k, true); err != nil {
					t.Fatal(err)
				}
			}
			obs := membershipObservation{live: map[string]bool{live: true}, missing: map[string]bool{}}
			for _, p := range []string{"absent-a", "absent-b"}[:tc.missing] {
				obs.missing[p] = true
			}
			if _, exact := obs.prior(tab, tab.set, false); exact {
				t.Fatal("fixture would return on exact reconstruction before the fallback")
			}
			// There is exactly one visible row. All other rows are active and
			// unseen, so no unrelated mismatch can preempt a boundary assertion.
			if _, ok := tab.witness(live, tc.liveMember); !ok || len(tab.rows) != 1+tc.unseen {
				t.Fatal("incorrect fixture row membership")
			}
			if got := obs.settledMembership(tab); got != tc.wantSettled {
				t.Fatalf("settled=%t, want %t (unseen active=%d, missing=%d, live member=%t)", got, tc.wantSettled, tc.unseen, tc.missing, tc.liveMember)
			}
		})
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

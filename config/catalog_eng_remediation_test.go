//go:build linux || darwin

package config

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"os"
	"path/filepath"
	"testing"
)

func TestEngRem01ConfigDirectoryAlias(t *testing.T) {
	base, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	real := filepath.Join(base, "real")
	link := filepath.Join(base, "alias")
	if e = os.Mkdir(real, 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink(real, link); e != nil {
		t.Fatal(e)
	}
	t.Setenv("XDG_CONFIG_HOME", link)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(base, "cache"))
	gd, _ := GlobalDir()
	path := filepath.Join(gd, FileName)
	dig, e := Save(path, File{Model: "local/chat"}, "")
	if e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(filepath.Join(real, "lumencortex", FileName))
	if e != nil || Digest(raw) != dig {
		t.Fatal(dig, e)
	}
	ws := filepath.Join(base, "ws", ".lumencortex")
	if e = os.MkdirAll(ws, 0700); e != nil {
		t.Fatal(e)
	}
	if _, e = SaveWorkspace(filepath.Join(ws, FileName), File{}, ""); e != nil {
		t.Fatal(e)
	}
}
func TestEngRem02RemovedTrackedWorkspace(t *testing.T) {
	ctx := context.Background()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "cfg"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(base, "cache"))
	gd, err := GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	w1 := filepath.Join(base, "w1")
	w2 := filepath.Join(base, "w2")
	for _, d := range []string{gd, w1, w2} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	doc := filepath.Join(gd, FileName)
	rawInit, err := json.Marshal(File{TrustedWorkspaces: []string{w1, w2}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(doc, rawInit, 0o600); err != nil {
		t.Fatal(err)
	}
	meta, _, err := safefs.CatalogDocumentAddress(doc, "trust")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(meta, 0o700); err != nil {
		t.Fatal(err)
	}
	p0, err := OpenCatalogTrustParticipant(meta, doc, w1)
	if err != nil {
		t.Fatal(err)
	}
	l0, err := p0.root.TryCatalogLease("trust.lock", true, false)
	if err != nil {
		p0.Close()
		t.Fatal(err)
	}
	j0 := trustJournal{l0, p0.key}
	km0, err := physicalMembership([]string{w1, w2}, p0.key)
	if err != nil {
		l0.Close()
		p0.Close()
		t.Fatal(err)
	}
	sw0, err := setWitness(km0)
	if err != nil {
		l0.Close()
		p0.Close()
		t.Fatal(err)
	}
	if err := j0.bootstrap(docWitness(rawInit, true), sw0); err != nil {
		l0.Close()
		p0.Close()
		t.Fatal(err)
	}
	for k := range km0 {
		if _, err := j0.enroll(k, true); err != nil {
			l0.Close()
			p0.Close()
			t.Fatal(err)
		}
	}
	l0.Close()
	p0.Close()
	prevDigest := Digest(rawInit)
	p, e := OpenCatalogTrustParticipant(meta, doc, w1)
	if e != nil {
		t.Fatal(e)
	}
	defer p.Close()
	s, e := p.Hold(ctx)
	if e != nil || !s.Granted || !s.Tracked {
		t.Fatal(s, e)
	}
	epoch := s.Epoch
	s.Close()
	if e = os.Remove(w2); e != nil {
		t.Fatal(e)
	}
	s, e = p.Hold(ctx)
	if e != nil || !s.Granted || s.Epoch != epoch {
		t.Fatal(s, e)
	}
	s.Close()
	d, e := Save(doc, File{Model: "local/a", TrustedWorkspaces: []string{w1, w2}}, prevDigest)
	if e != nil {
		t.Fatal(e)
	}
	if e = p.Reconcile(ctx); e != nil {
		t.Fatal(e)
	}
	if _, e = Save(doc, File{Model: "local/a", TrustedWorkspaces: []string{w1}}, d); e != nil {
		t.Fatal(e)
	}
	s, e = p.Hold(ctx)
	if e != nil || !s.Granted || s.Epoch != epoch {
		t.Fatal(s, e)
	}
	s.Close()
	if e = os.Mkdir(w2, 0700); e != nil {
		t.Fatal(e)
	}
	re, e := OpenCatalogTrustParticipant(meta, doc, w2)
	if e != nil {
		t.Fatal(e)
	}
	defer re.Close()
	s, e = re.Hold(ctx)
	if e != nil || s.Granted {
		t.Fatal(s, e)
	}
	s.Close()
}
func TestEngRem08EnrolledMigration(t *testing.T) {
	for _, phase := range []string{"ordinary", "prearmed", "landed-finalization"} {
		t.Run(phase, func(t *testing.T) {
			realBase, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			xdg := filepath.Join(realBase, "xdg")
			t.Setenv("XDG_STATE_HOME", filepath.Join(realBase, "state"))
			t.Setenv("XDG_CONFIG_HOME", xdg)
			t.Setenv("XDG_CACHE_HOME", filepath.Join(realBase, "cache"))
			gd, err := GlobalDir()
			if err != nil {
				t.Fatal(err)
			}
			w1 := filepath.Join(realBase, "w1")
			for _, d := range []string{gd, w1} {
				if err := os.MkdirAll(d, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			globalDoc := filepath.Join(gd, FileName)
			legacyRaw := fmt.Sprintf(`{"model":"test/b0","subagentModel":"test/b0","providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"b0":{"modelID":"b0"}}}},"trustedWorkspaces":[%q]}`, w1)
			if err := os.WriteFile(globalDoc, []byte(legacyRaw), 0o600); err != nil {
				t.Fatal(err)
			}
			tm, _, err := safefs.CatalogDocumentAddress(globalDoc, "trust")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(tm, 0o700); err != nil {
				t.Fatal(err)
			}
			p, err := OpenCatalogTrustParticipant(tm, globalDoc, w1)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			l, err := p.root.TryCatalogLease("trust.lock", true, false)
			if err != nil {
				t.Fatal(err)
			}
			j := trustJournal{l, p.key}
			km, err := physicalMembership([]string{w1}, p.key)
			if err != nil {
				l.Close()
				t.Fatal(err)
			}
			sw, err := setWitness(km)
			if err != nil {
				l.Close()
				t.Fatal(err)
			}
			if err := j.bootstrap(docWitness([]byte(legacyRaw), true), sw); err != nil {
				l.Close()
				t.Fatal(err)
			}
			for k := range km {
				if _, err := j.enroll(k, true); err != nil {
					l.Close()
					t.Fatal(err)
				}
			}
			l.Close()
			if _, er := Parse([]byte(legacyRaw)); !errors.Is(er, ErrSubagentModelRetired) {
				t.Fatal(er)
			}
			if phase == "prearmed" {
				lj, done := openGTAFixture(t, tm, p.key)
				tab, e := lj.read()
				if e != nil {
					t.Fatal(e)
				}
				if e = tab.prepare(tab.doc, docWitness([]byte("reserved distinct target"), true), km, km); e != nil {
					t.Fatal(e)
				}
				if e = lj.store(tab); e != nil {
					t.Fatal(e)
				}
				done()
			}
			if phase == "landed-finalization" {
				changed, er := migrateSubagentModel(globalDoc, func(path string, f File, expected string, legacy bool) (string, error) {
					if !legacy {
						t.Fatal("migration contract")
					}
					raw, e := marshalFile(f)
					if e != nil {
						return "", e
					}
					lj, done := openGTAFixture(t, tm, p.key)
					defer done()
					pin, e := safefs.PinCatalogDocument(globalDoc)
					if e != nil {
						return "", e
					}
					defer pin.Close()
					w := trustWrites{pin.Publish, func(tab *trustTable) error {
						if tab.decision == 3 {
							return errors.New("simulated final sync interruption")
						}
						return lj.store(tab)
					}}
					receipt, e := lj.saveWithMode(context.Background(), globalDoc, raw, expected, w, true)
					return receipt.Target, e
				})
				var pe *safefs.PublicationError
				if changed || !errors.As(er, &pe) || pe.Evidence.Outcome != safefs.PostcommitFinalizeUnknown {
					t.Fatal(changed, er)
				}
			} else {
				migrated, er := MigrateSubagentModel(globalDoc)
				if !migrated || er != nil {
					t.Fatal(migrated, er)
				}
			}
			unchanged, er := MigrateSubagentModel(globalDoc)
			if unchanged || er != nil {
				t.Fatal(unchanged, er)
			}
			s, er := p.Hold(context.Background())
			if er != nil || !s.Tracked || !s.Granted {
				t.Fatal(s, er)
			}
			s.Close()
			raw, er := os.ReadFile(globalDoc)
			if er != nil {
				t.Fatal(er)
			}
			f, er := Parse(raw)
			if er != nil || len(f.TrustedWorkspaces) != 1 || f.TrustedWorkspaces[0] != w1 || f.Model != "test/b0" {
				t.Fatal(f, er)
			}
		})
	}
}
func TestEngRem05TrustDurableDriftAndStorageFault(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint("fault=", fail), func(t *testing.T) {
			meta, doc, key, _, _ := catalogGTAFixture(t)
			j, done := openGTAFixture(t, meta, key)
			defer done()
			ctx := context.Background()
			prearmStop := errors.New("stop before the publication-start tag reaches storage")
			prearm := trustWrites{safefs.PublishDocument, func(row *trustTable) error {
				if row.decision == 2 {
					return prearmStop
				}
				return j.store(row)
			}}
			if _, e := j.saveWith(ctx, doc, []byte(`{"model":"local/a"}`), Digest([]byte("{}")), prearm); !errors.Is(e, prearmStop) || !errors.Is(e, safefs.ErrSaveUnpublished) {
				t.Fatalf("could not leave a real unpublished prearm: %v", e)
			}
			n, e := j.read()
			if e != nil {
				t.Fatal(e)
			}
			if n.prep == nil || n.decision != 1 {
				t.Fatal("prearm not retained")
			}
			original, e := n.encode()
			if e != nil {
				t.Fatal(e)
			}
			// Owned harmless formatting drift, no grant/request/foreign workspace.
			current := []byte("{ }\n")
			if e = os.WriteFile(doc, current, 0600); e != nil {
				t.Fatal(e)
			}
			w := trustWrites{safefs.PublishDocument, j.store}
			fault := errors.New("simulated authority sync failure")
			if fail {
				w.store = func(*trustTable) error { return fault }
			}
			_, e = j.saveWith(ctx, doc, []byte("{}"), Digest(current), w)
			if !errors.Is(e, errTrustUnknown) || errors.Is(e, ErrConflict) || !errors.Is(e, safefs.ErrSaveUnpublished) {
				t.Fatal(e)
			}
			if fail {
				raw, readErr := j.lock.ReadAuthority("trust.v2")
				if !errors.Is(e, fault) || !trustVolatile.Denied(n.key, n.inc) || readErr != nil || !bytes.Equal(raw, original) {
					t.Fatalf("storage failure must remain visible without claiming durable quarantine: %v, read %v", e, readErr)
				}
			} else {
				z, er := j.read()
				if er != nil || z.quarantine != 1 {
					t.Fatalf("quarantine marker not persisted: %v", er)
				}
				z.quarantine = 0 // Compare the previously stored transaction and all other fields.
				kept, er := z.encode()
				if er != nil || !bytes.Equal(kept, original) {
					t.Fatalf("quarantine did not preserve the prepared journal: %v", er)
				}
			}
			if e = os.WriteFile(doc, []byte("{}"), 0600); e != nil {
				t.Fatal(e)
			}
			if e = j.recover(ctx, doc); !errors.Is(e, errTrustUnknown) {
				t.Fatalf("matching document bytes must not clear the observed fence: %v", e)
			}
		})
	}
}

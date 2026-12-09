//go:build darwin || linux

package config

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/safefs"
)

func catalogGTAFixture(t *testing.T) (string, string, string, string, string) {
	t.Helper()
	base, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	meta, doc, w1, w2 := filepath.Join(base, "authority"), filepath.Join(base, "lumencortex.json"), filepath.Join(base, "w1"), filepath.Join(base, "w2")
	for _, dir := range []string{meta, w1, w2} {
		if e = os.Mkdir(dir, 0700); e != nil {
			t.Fatal(e)
		}
	}
	raw := []byte("{}")
	if e = os.WriteFile(doc, raw, 0600); e != nil {
		t.Fatal(e)
	}
	key := trustH([]byte("authorized local fixture " + meta))
	r, e := safefs.Open(meta)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	lock, e := r.TryCatalogLease("trust.lock", true, false)
	if e != nil {
		t.Fatal(e)
	}
	defer lock.Close()
	j := trustJournal{lock, key}
	sh, _ := setWitness(nil)
	if e = j.bootstrap(docWitness(raw, true), sh); e != nil {
		t.Fatal(e)
	}
	for _, w := range []string{w1, w2} {
		k := wsTrustTestKey(t, w, key)
		if _, e = j.enroll(k, false); e != nil {
			t.Fatal(e)
		}
	}
	return meta, doc, key, w1, w2
}
func wsTrustTestKey(t *testing.T, ws, key string) string {
	t.Helper()
	m, e := physicalMembership([]string{ws}, key)
	if e != nil {
		t.Fatal(e)
	}
	for k := range m {
		return k
	}
	t.Fatal("workspace missing")
	return ""
}
func openGTAFixture(t *testing.T, meta, key string) (trustJournal, func()) {
	t.Helper()
	r, e := safefs.Open(meta)
	if e != nil {
		t.Fatal(e)
	}
	l, e := r.TryCatalogLease("trust.lock", false, false)
	if e != nil {
		r.Close()
		t.Fatal(e)
	}
	return trustJournal{l, key}, func() { l.Close(); r.Close() }
}
func TestD5ManagedTrustContinuity(t *testing.T) {
	meta, doc, key, w1, w2 := catalogGTAFixture(t)
	j, close := openGTAFixture(t, meta, key)
	defer close()
	k1, k2 := wsTrustTestKey(t, w1, key), wsTrustTestKey(t, w2, key)
	orig, e := j.read()
	if e != nil {
		t.Fatal(e)
	}
	unchanged, _ := orig.witness(k2, false)
	prev := "{}"
	last := uint64(0)
	seen := map[uint64]bool{}
	for _, set := range [][]string{{w1}, {}, {w1}} {
		raw, _ := json.Marshal(File{TrustedWorkspaces: set})
		p, e := j.save(context.Background(), doc, raw, Digest([]byte(prev)))
		if e != nil || p.Outcome != safefs.DurablyPublished {
			t.Fatalf("save %+v %v", p, e)
		}
		now, e := j.read()
		if e != nil {
			t.Fatal(e)
		}
		r, ok := now.witness(k1, len(set) > 0)
		if !ok || r.epoch <= last || seen[r.epoch] {
			t.Fatalf("workspace epoch %+v", r)
		}
		last = r.epoch
		seen[last] = true
		if r, ok = now.witness(k2, false); !ok || r != unchanged {
			t.Fatal("unrelated membership rotated")
		}
		prev = string(raw)
	}
	pre, _ := j.lock.ReadAuthority("trust.v2")
	_, e = j.save(context.Background(), doc, []byte("{}"), "not-current")
	post, _ := j.lock.ReadAuthority("trust.v2")
	if !errors.Is(e, ErrConflict) || !errors.Is(e, safefs.ErrSaveUnpublished) || string(pre) != string(post) {
		t.Fatal("failed CAS changed trust", e)
	}
}
func TestD5TrustWireStates(t *testing.T) {
	h := trustH([]byte("set"))
	now, _ := newTrustTable(h, h, h)
	for code := 0; code < 8; code++ {
		for flag := 0; flag < 3; flag++ {
			for _, has := range []bool{false, true} {
				q := *now
				q.decision, q.quarantine = code, flag
				if has {
					q.nextTxn = 1
					q.prep = &trustPrepare{kind: 1, decision: code, txn: 1, prevDoc: h, targetDoc: h, prevSet: h, targetSet: h}
				}
				ok := flag <= 1 && ((code == 0 || code == 4) && !has || (code == 1 || code == 2 || code == 3) && has || code == 5 && (has || flag == 1))
				raw, e := q.encode()
				if (e == nil) != ok {
					t.Fatalf("code/flag/prepare %d/%d/%v: %v", code, flag, has, e)
				}
				if ok {
					z, e := decodeTrust(raw, h)
					if e != nil {
						t.Fatal(e)
					}
					state, e := z.semantic()
					if e != nil || flag == 1 && state != "QUARANTINED" {
						t.Fatal(state, e)
					}
				}
			}
		}
	}
	tab, _ := newTrustTable(h, h, h)
	for i := 0; i < 256; i++ {
		if _, e := tab.enroll(fmt.Sprintf("%064x", i), false); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := tab.enroll(fmt.Sprintf("%064x", 256), true); !errors.Is(e, errTrustFull) {
		t.Fatal(e)
	}
	if _, ok := tab.witness(fmt.Sprintf("%064x", 256), true); ok {
		t.Fatal("untracked row authorized")
	}
}
func TestD5TrustSemanticBoundary(t *testing.T) {
	h := trustH([]byte("source"))
	empty, e := setWitness(nil)
	if e != nil {
		t.Fatal(e)
	}
	z, e := newTrustTable(h, h, empty)
	if e != nil {
		t.Fatal(e)
	}
	next := map[string]bool{}
	for i := 0; i < 256; i++ {
		k := fmt.Sprintf("%064x", i)
		if _, e = z.enroll(k, false); e != nil {
			t.Fatal(e)
		}
		next[k] = true
	}
	if e = z.prepare(h, trustH([]byte("target")), nil, next); e != nil {
		t.Fatal(e)
	}
	if z.prep.kind != 2 || len(z.prep.deltas) != 256 {
		t.Fatal("missing real membership delta")
	}
	raw, e := z.encode()
	if e != nil {
		t.Fatal(e)
	}
	if _, e = decodeTrust(raw, h); e != nil {
		t.Fatal(e)
	}
	t.Logf("semantic_gta256_full_delta_bytes=%d", len(raw))
}
func TestD5TrustJournalProcessRestart(t *testing.T) {
	const env = "LC_D5_BENIGN_JOURNAL_CHILD"
	if path := os.Getenv(env); path != "" {
		meta, doc, ws := filepath.Join(path, "authority"), filepath.Join(path, "lumencortex.json"), filepath.Join(path, "w1")
		key := trustH([]byte("authorized local fixture " + meta))
		j, close := openGTAFixture(t, meta, key)
		defer close()
		raw, _ := json.Marshal(File{TrustedWorkspaces: []string{ws}})
		at := os.Getenv(env + "_AT")
		n := 0
		barrier := func(label string) {
			if label == at {
				fmt.Fprintln(os.Stdout, "JOURNAL_BARRIER:"+label)
				_, _ = bufio.NewReader(os.Stdin).ReadByte()
			}
		}
		io := trustWrites{store: func(x *trustTable) error {
			n++
			e := j.store(x)
			if e == nil {
				barrier(fmt.Sprintf("store%d", n))
			}
			return e
		}, publish: func(p safefs.Publication, b []byte) (safefs.Publication, error) {
			q, e := safefs.PublishDocument(p, b)
			if e == nil {
				barrier("document")
			}
			return q, e
		}}
		_, e := j.saveWith(context.Background(), doc, raw, Digest([]byte("{}")), io)
		if e != nil {
			t.Fatal(e)
		}
		return
	}
	for _, at := range []string{"store1", "store2", "document", "store3", "store4"} {
		t.Run(at, func(t *testing.T) {
			meta, doc, key, w, _ := catalogGTAFixture(t)
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestD5TrustJournalProcessRestart$")
			cmd.Env = append(os.Environ(), env+"="+filepath.Dir(doc), env+"_AT="+at)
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
			s := bufio.NewScanner(out)
			found := false
			for s.Scan() {
				if strings.TrimSpace(s.Text()) == "JOURNAL_BARRIER:"+at {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("missing durable checkpoint %s: %v", at, s.Err())
			}
			other, e := safefs.Open(meta)
			if e != nil {
				t.Fatal(e)
			}
			busy, e := other.TryCatalogLease("trust.lock", false, false)
			other.Close()
			if e == nil {
				busy.Close()
				t.Fatal("second writer acquired same document")
			}
			if e = cmd.Process.Kill(); e != nil {
				t.Fatal(e)
			}
			if cmd.Wait() == nil {
				t.Fatal("expected child termination")
			}
			j, close := openGTAFixture(t, meta, key)
			defer close()
			err := j.recover(ctx, doc)
			tab, e := j.read()
			if e != nil {
				t.Fatal(e)
			}
			k := wsTrustTestKey(t, w, key)
			switch at {
			case "store1":
				if err != nil || tab.decision != 4 {
					t.Fatal("verified untouched prearm", tab.decision, err)
				}
			case "store2":
				if !errors.Is(err, errTrustUnknown) {
					t.Fatal("uncertainty falsely resolved", err)
				}
				if _, ok := tab.witness(k, false); ok {
					t.Fatal("old epoch revived")
				}
			default:
				if err != nil || tab.prep != nil {
					t.Fatal("forward recovery", err)
				}
				if _, ok := tab.witness(k, true); !ok {
					t.Fatal("recovered durable target missing")
				}
			}
		})
	}
}

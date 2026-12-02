package evindex

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
)

var vocab = []string{"error", "build", "failed", "internal/session/store.go", "TestRecall", "exit_code",
	"OPUS-RC2-N02", "deadline", "sqlite", "migration", "数据库", "锁住", "写入", "timeout", "panic",
	"runtime.go:42", "permission", "denied", "retry", "cache", "token", "worktree", "commit", "d0e631d"}

// corpusUnits is a deterministic message-unit corpus: sessions of messages, a message holding one
// to three units, so ordinals matter.
func corpusUnits(seed uint64, sessions, msgs int) []sessionlog.Unit {
	rng := rand.New(rand.NewPCG(seed, 7))
	kinds := []sessionlog.Kind{sessionlog.KindUser, sessionlog.KindAssistant, sessionlog.KindCall, sessionlog.KindResult}
	var us []sessionlog.Unit
	for s := range sessions {
		for m := range msgs {
			for range 1 + rng.IntN(3) {
				var b strings.Builder
				for range rng.IntN(40) {
					b.WriteString(vocab[rng.IntN(len(vocab))])
					b.WriteByte(' ')
				}
				us = append(us, sessionlog.Unit{SessionID: fmt.Sprintf("s%02d", s), FirstSeq: int64(m), LastSeq: int64(m),
					Kind: kinds[rng.IntN(len(kinds))], Text: b.String()})
			}
		}
	}
	return us
}

func query(rng *rand.Rand) string {
	var q []string
	for range 1 + rng.IntN(5) {
		q = append(q, vocab[rng.IntN(len(vocab))])
	}
	if rng.IntN(4) == 0 {
		q = append(q, "nowhere_in_corpus")
	}
	return strings.Join(q, " ")
}

func open(t *testing.T, name string) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), name), sessionlog.TokensCode, sessionlog.DefaultBM25)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// ordinals gives each unit its position among the units of its (session, seq), as Add numbers them.
func ordinals(us []sessionlog.Unit) []int {
	seen := map[string]int{}
	out := make([]int, len(us))
	for i, u := range us {
		k := fmt.Sprintf("%s#%d", u.SessionID, u.FirstSeq)
		out[i] = seen[k]
		seen[k]++
	}
	return out
}

// The table returns the in-memory index's top units, in its order, with its scores and coverage,
// whether the units were added at once or one message per transaction.
func TestSearchMatchesMemoryIndex(t *testing.T) {
	ctx := context.Background()
	us := corpusUnits(1, 12, 30)
	mem := sessionlog.Build(us, sessionlog.TokensCode, sessionlog.DefaultBM25)
	ord := ordinals(us)
	bulk := open(t, "bulk.db")
	if err := bulk.Add(ctx, us); err != nil {
		t.Fatal(err)
	}
	inc := open(t, "inc.db")
	for i := 0; i < len(us); {
		j := i + 1
		for j < len(us) && us[j].SessionID == us[i].SessionID && us[j].FirstSeq == us[i].FirstSeq {
			j++
		}
		if err := inc.Add(ctx, us[i:j]); err != nil {
			t.Fatal(err)
		}
		i = j
	}
	rng := rand.New(rand.NewPCG(2, 2))
	for range 300 {
		q := query(rng)
		want := mem.Search(q, 8)
		for name, s := range map[string]*Store{"bulk": bulk, "inc": inc} {
			got, err := s.Search(ctx, q, 8)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(want) {
				t.Fatalf("%s %q: %d hits, want %d", name, q, len(got), len(want))
			}
			for i, w := range want {
				u := us[w.Unit]
				g := got[i]
				if g.Session != u.SessionID || g.Seq != u.FirstSeq || g.Ord != ord[w.Unit] || g.Score != w.Score || g.Coverage != w.Coverage {
					t.Fatalf("%s %q rank %d: got %+v, want %s#%d/%d score %v cov %v", name, q, i, g, u.SessionID, u.FirstSeq, ord[w.Unit], w.Score, w.Coverage)
				}
			}
		}
	}
	db, di := digest(t, bulk), digest(t, inc)
	if db != di {
		t.Fatalf("bulk and incremental digests differ")
	}
}

func digest(t *testing.T, s *Store) string {
	t.Helper()
	d, err := s.Digest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Purging a session leaves nothing of it and equals a store that never held it.
func TestPurgeEqualsRebuildWithout(t *testing.T) {
	ctx := context.Background()
	us := corpusUnits(3, 8, 20)
	s := open(t, "purged.db")
	if err := s.Add(ctx, us); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsurePurgeIndex(ctx); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	rows, err := s.DB().QueryContext(ctx, `SELECT unit FROM ev_units WHERE session IN ('s02', 's05')`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	removed := 0
	for _, sid := range []string{"s02", "s05"} {
		n, err := s.Purge(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		removed += n
	}
	if removed != len(ids) || removed == 0 {
		t.Fatalf("removed %d units, held %d", removed, len(ids))
	}
	var left int
	for _, id := range ids {
		var c int
		s.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM ev_postings WHERE unit = ?`, id).Scan(&c)
		left += c
	}
	if left != 0 {
		t.Fatalf("%d postings of purged units left", left)
	}
	var keep []sessionlog.Unit
	for _, u := range us {
		if u.SessionID != "s02" && u.SessionID != "s05" {
			keep = append(keep, u)
		}
	}
	r := open(t, "rebuilt.db")
	if err := r.Add(ctx, keep); err != nil {
		t.Fatal(err)
	}
	if digest(t, s) != digest(t, r) {
		t.Fatal("purged store differs from the rebuild without the purged sessions")
	}
	// The purged store still ranks like the rebuild: ids have gaps but keep their order.
	rng := rand.New(rand.NewPCG(4, 4))
	for range 100 {
		q := query(rng)
		a, _ := s.Search(ctx, q, 8)
		b, _ := r.Search(ctx, q, 8)
		for i := range a {
			if a[i].Session != b[i].Session || a[i].Seq != b[i].Seq || a[i].Ord != b[i].Ord || a[i].Score != b[i].Score {
				t.Fatalf("%q rank %d: purged %+v, rebuilt %+v", q, i, a[i], b[i])
			}
		}
	}
}

// The database file and its WAL hold hashes, never the indexed words.
func TestNoTokenText(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "ev.db")
	s, err := Open(ctx, path, sessionlog.TokensCode, sessionlog.DefaultBM25)
	if err != nil {
		t.Fatal(err)
	}
	secret := []string{"zanzibarquokka", "internal/secretpkg/vault.go", "frobnicate_widget", "密钥泄露"}
	if err := s.Add(ctx, []sessionlog.Unit{{SessionID: "s1", FirstSeq: 1, LastSeq: 1, Kind: sessionlog.KindResult, Text: strings.Join(secret, " ")}}); err != nil {
		t.Fatal(err)
	}
	if hits, _ := s.Search(ctx, "zanzibarquokka", 8); len(hits) != 1 {
		t.Fatalf("hits %v", hits)
	}
	files, _ := filepath.Glob(path + "*")
	for _, f := range files {
		b, _ := os.ReadFile(f)
		for _, w := range append(secret, "vault.go", "secretpkg", "frobnicate", "widget") {
			if bytes.Contains(b, []byte(w)) {
				t.Fatalf("%s holds %q", filepath.Base(f), w)
			}
		}
	}
	s.Close()
}

// A message's units must arrive in one call: a repeated locator fails the whole transaction.
func TestRepeatedLocatorFails(t *testing.T) {
	ctx := context.Background()
	s := open(t, "dup.db")
	u := sessionlog.Unit{SessionID: "s1", FirstSeq: 1, LastSeq: 1, Kind: sessionlog.KindUser, Text: "build failed"}
	if err := s.Add(ctx, []sessionlog.Unit{u}); err != nil {
		t.Fatal(err)
	}
	if err := s.Add(ctx, []sessionlog.Unit{{SessionID: "s2", FirstSeq: 1, LastSeq: 1, Text: "other"}, u}); err == nil {
		t.Fatal("repeated locator accepted")
	}
	if n, total, _ := s.Stats(ctx); n != 1 || total != 2 {
		t.Fatalf("stats %d %d after a failed add", n, total)
	}
}

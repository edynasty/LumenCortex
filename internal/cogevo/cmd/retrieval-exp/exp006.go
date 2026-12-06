package main

// EXP-006 harness: the evidence index as a hashed postings table (Part S) and abstention rules chosen
// on a dev split (Part R). Protocol: docs/cognitive-evolution/experiments/
// EXP-006-evidence-index-storage-and-abstention.md. Real query texts, per-query rows and the scratch
// databases go to -private / -scratch, outside the repository; -out gets counts, rates and timings.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/evindex"
	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
)

// TypeErrCommon is an error line found in 6-50 evaluation sessions (EXP-006 §3.4).
const TypeErrCommon = "ERR-COMMON"

// Fixed by the protocol (§3-5).
const (
	exp006PerSession    = 2    // supporting units per session, as raw-msg-code
	incrementalMessages = 2000 // messages written one per transaction (§5.1)
	purgeSessions       = 20
	privacyTokens       = 2000
	coldOpens           = 20
	bootstrapResamples  = 2000
	thetaTolerance      = 1e-9
	maxFalseHitTenths   = 1 // H-ABS-1: FalseHit <= 0.10
	minAnsweredFifths   = 4 // H-ABS-1: answered with gold >= 0.80
)

var signalNames = []string{"cov-known", "cov-all", "rare+cov"}

// q6 is one EXP-006 query: an EXP-001-style query with its split, source task and draw.
type q6 struct {
	Query
	Split string `json:"split"`
	Task  string `json:"task"`
	Seed  uint64 `json:"seed"`
	// Source groups the tool an ABSTAIN line came from (§8 R2): "file" for file content and search
	// results, "other" for everything else.
	Source string `json:"source,omitempty"`
}

// fileTools show workspace file content or search over it (LumenCortex and OMP).
var fileTools = map[string]bool{"read_file": true, "list_dir": true, "find_files": true, "read": true, "grep": true,
	"glob": true, "find": true, "ast_grep": true, "lsp": true}

// sourceGroup is the Source of a line from a unit of this tool (§8 R2).
func sourceGroup(tool string) string {
	if fileTools[tool] || strings.HasPrefix(tool, "lsp_") || strings.Contains(tool, "file_contents") {
		return "file"
	}
	return "other"
}

// splitOf puts a task in dev or test (§4, as revised in §8): corpus.Split with salt "exp006:".
func splitOf(task string) string { return corpus.Split("exp006:", task) }

func parseSeeds(s string) ([]uint64, error) {
	var out []uint64
	for _, f := range strings.Split(s, ",") {
		if f = strings.TrimSpace(f); f == "" {
			continue
		}
		v, err := strconv.ParseUint(f, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("-seeds: %w", err)
		}
		out = append(out, v)
	}
	return out, nil
}

type exp006World struct {
	name    string
	eval    *corpus.Corpus
	held    []*corpus.Session
	queries []q6
}

func exp006Load(o options, seeds []uint64) ([]exp006World, []string, error) {
	if o.corpus == "synth" {
		var ws []exp006World
		for i := range o.worlds {
			c, qs := Synthetic(SynthConfig{Seed: o.seed + uint64(i)*1000, Sessions: o.synthSessions, HeldOut: o.heldOut, Codes: o.codes, Cover: o.cover})
			w := exp006World{name: fmt.Sprintf("synth-w%d", i), eval: c}
			for _, q := range qs {
				w.queries = append(w.queries, q6{Query: q, Split: "synth", Seed: o.seed})
			}
			ws = append(ws, w)
		}
		return ws, []string{"synthetic"}, nil
	}
	if len(seeds) == 0 {
		return nil, nil, errors.New("-seeds is required for a real corpus")
	}
	ss, sources, err := loadReal(o)
	if err != nil {
		return nil, nil, err
	}
	all, err := corpus.New(ss)
	if err != nil {
		return nil, nil, err
	}
	keep, held := heldOut(all.Sessions)
	eval, err := corpus.New(keep)
	if err != nil {
		return nil, nil, err
	}
	w := exp006World{name: o.corpus, eval: eval, held: held}
	for _, seed := range seeds {
		w.queries = append(w.queries, exp006Queries(eval, held, seed, o.perType)...)
	}
	return []exp006World{w}, sources, nil
}

// exp006Queries draws one query set per split (§4): EXP-001's construction (candidates,
// sampleWords, gold by containment), with a query's split given by its source task, up to perType
// queries per type and split, and error lines with 6-50 gold sessions kept as ERR-COMMON.
func exp006Queries(eval *corpus.Corpus, held []*corpus.Session, seed uint64, perType int) []q6 {
	rawNorm := map[string]string{}
	sumNorm := map[string]string{}
	for _, s := range eval.Sessions {
		rawNorm[s.ID] = corpus.Norm(s.Raw)
		sumNorm[s.ID] = corpus.Norm(s.Summary)
	}
	goldOf := func(atom string, field map[string]string) []string {
		var g []string
		for _, s := range eval.Sessions {
			if strings.Contains(field[s.ID], atom) {
				g = append(g, s.ID)
			}
		}
		return g
	}
	var qs []q6
	count := map[[2]string]int{}
	room := func(typ, split string) bool { return count[[2]string{typ, split}] < perType }
	add := func(typ, split, task, text string, gold []string, atom string) {
		k := [2]string{typ, split}
		count[k]++
		qs = append(qs, q6{Query: Query{ID: fmt.Sprintf("s%d-%s-%s-%03d", seed, split, typ, count[k]), Type: typ, Text: text, Gold: gold, Atom: atom},
			Split: split, Task: task, Seed: seed})
	}
	cands := candidates(eval.Sessions)
	for _, typ := range []string{TypeErr, TypeCmd} {
		trng := typeRNG(seed, "exp006:"+typ)
		pool := filterType(cands, typ)
		trng.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
		seen := map[string]bool{}
		for _, cd := range pool {
			if seen[cd.atom] {
				continue
			}
			seen[cd.atom] = true
			task := eval.ByID[cd.session].TaskKey
			split := splitOf(task)
			if !room(typ, split) && (typ != TypeErr || !room(TypeErrCommon, split)) {
				continue
			}
			text := sampleWords(cd.line, 6, trng)
			if text == "" {
				continue
			}
			gold := goldOf(cd.atom, rawNorm)
			qt := typ
			switch {
			case len(gold) >= 1 && len(gold) <= 5:
			case typ == TypeErr && len(gold) >= 6 && len(gold) <= 50:
				qt = TypeErrCommon
			default:
				continue
			}
			if room(qt, split) {
				add(qt, split, task, text, gold, cd.atom)
			}
		}
	}
	var notes []candidate
	for _, s := range eval.Sessions {
		for _, n := range s.Thread.Notes {
			if line := firstLine(n.Text, 200); letters(line) >= 12 {
				notes = append(notes, candidate{typ: TypeNote, line: line, atom: corpus.Norm(line), session: s.ID})
			}
		}
	}
	noteRNG := typeRNG(seed, "exp006:"+TypeNote)
	noteRNG.Shuffle(len(notes), func(i, j int) { notes[i], notes[j] = notes[j], notes[i] })
	for _, cd := range notes {
		task := eval.ByID[cd.session].TaskKey
		split := splitOf(task)
		if !room(TypeNote, split) {
			continue
		}
		text := sampleWords(cd.line, 6, noteRNG)
		if text == "" {
			continue
		}
		if gold := goldOf(cd.atom, sumNorm); len(gold) >= 1 && len(gold) <= 5 {
			add(TypeNote, split, task, text, gold, cd.atom)
		}
	}
	byTask := map[string][]string{}
	var tasks []string
	for _, s := range eval.Sessions {
		if _, ok := byTask[s.TaskKey]; !ok {
			tasks = append(tasks, s.TaskKey)
		}
		byTask[s.TaskKey] = append(byTask[s.TaskKey], s.ID)
	}
	sort.Strings(tasks)
	goalRNG := typeRNG(seed, "exp006:"+TypeGoal)
	for _, key := range tasks {
		split := splitOf(key)
		if !room(TypeGoal, split) {
			continue
		}
		if text := sampleWords(corpus.FirstChars(eval.ByID[byTask[key][0]].Thread.Goal, 400), 5, goalRNG); text != "" {
			add(TypeGoal, split, key, text, byTask[key], "")
		}
	}
	heldTask := map[string]string{}
	for _, s := range held {
		heldTask[s.ID] = s.TaskKey
	}
	heldCands := candidates(held)
	absRNG := typeRNG(seed, "exp006:"+TypeAbstain)
	absRNG.Shuffle(len(heldCands), func(i, j int) { heldCands[i], heldCands[j] = heldCands[j], heldCands[i] })
	seen := map[string]bool{}
	for _, cd := range heldCands {
		if seen[cd.atom] {
			continue
		}
		seen[cd.atom] = true
		task := heldTask[cd.session]
		split := splitOf(task)
		if !room(TypeAbstain, split) {
			continue
		}
		text := sampleWords(cd.line, 6, absRNG)
		if text == "" || len(goldOf(cd.atom, rawNorm)) > 0 {
			continue
		}
		add(TypeAbstain, split, task, text, nil, cd.atom)
		qs[len(qs)-1].Source = sourceGroup(cd.tool)
	}
	return qs
}

// unseenWords are surface words of held-out evidence lines none of whose tokens the index holds:
// the replacement vocabulary of perturbed positives (§3.2), sorted.
func unseenWords(held []*corpus.Session, ix *sessionlog.Index) []string {
	set := map[string]bool{}
	for _, cd := range candidates(held) {
		for _, w := range strings.Fields(cd.line) {
			w = strings.Trim(w, "\"'`()[]{},;:.!?<>")
			if set[w] || utf8.RuneCountInString(w) < 3 || !strings.ContainsFunc(w, unicode.IsLetter) || isStop(strings.ToLower(w)) {
				continue
			}
			_, df, _ := ix.TermIDF(w)
			if len(df) > 0 && !slices.ContainsFunc(df, func(d int) bool { return d > 0 }) {
				set[w] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for w := range set {
		out = append(out, w)
	}
	sort.Strings(out)
	return out
}

func isEvidence(typ string) bool { return typ == TypeErr || typ == TypeCmd || typ == TypeNote }

// perturb replaces one word of an evidence query by an unseen word, both chosen by the query's draw
// seed and id; "" when the query is not an evidence query or there is no unseen word. The caller
// perturbs only queries with at least three distinct terms (§3.2).
func perturb(q q6, pool []string) string {
	if !isEvidence(q.Type) || len(pool) == 0 {
		return ""
	}
	h := fnv.New64a()
	h.Write([]byte(q.ID))
	rng := rand.New(rand.NewPCG(q.Seed, h.Sum64()))
	words := strings.Fields(q.Text)
	words[rng.IntN(len(words))] = pool[rng.IntN(len(pool))]
	return strings.Join(words, " ")
}

// unitOrdinals numbers each unit among the units of its message, as evindex.Add does.
func unitOrdinals(us []sessionlog.Unit) []int {
	type loc struct {
		s   string
		seq int64
	}
	seen := map[loc]int{}
	out := make([]int, len(us))
	for i, u := range us {
		l := loc{u.SessionID, u.FirstSeq}
		out[i] = seen[l]
		seen[l]++
	}
	return out
}

// messageGroups are the [start, end) unit ranges of each message, in unit order.
func messageGroups(us []sessionlog.Unit) [][2]int {
	var out [][2]int
	for i := 0; i < len(us); {
		j := i + 1
		for j < len(us) && us[j].SessionID == us[i].SessionID && us[j].FirstSeq == us[i].FirstSeq {
			j++
		}
		out = append(out, [2]int{i, j})
		i = j
	}
	return out
}

func runExp006(o options) error {
	if o.out == "" {
		return errors.New("-out is required")
	}
	seeds, err := parseSeeds(o.seeds)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(o.out, 0o755); err != nil {
		return err
	}
	switch o.exp006 {
	case "storage":
		return exp006Storage(o, seeds)
	case "abstain":
		return exp006Abstain(o, seeds)
	}
	return fmt.Errorf("-exp006: unknown part %q", o.exp006)
}

func exp006Meta(o options, seeds []uint64, sources []string) map[string]any {
	return map[string]any{"experiment": "EXP-006", "part": o.exp006, "corpus": o.corpus, "seeds": seeds, "seed": o.seed,
		"perType": o.perType, "split": o.split, "sources": sources, "go": runtime.Version(), "goos": runtime.GOOS,
		"goarch": runtime.GOARCH, "at": time.Now().UTC().Format(time.RFC3339), "args": os.Args[1:]}
}

// ---- Part S: storage ----

type dist struct {
	N   int     `json:"n"`
	P50 float64 `json:"p50"`
	P95 float64 `json:"p95"`
	Max float64 `json:"max"`
}

func distOf(vs []float64) dist {
	if len(vs) == 0 {
		return dist{}
	}
	s := slices.Clone(vs)
	slices.Sort(s)
	at := func(p float64) float64 { return s[min(len(s)-1, int(math.Ceil(p*float64(len(s))))-1)] }
	return dist{N: len(s), P50: at(0.50), P95: at(0.95), Max: s[len(s)-1]}
}

type storageResult struct {
	World            string  `json:"world"`
	Sessions         int     `json:"sessions"`
	Messages         int     `json:"messages"`
	Units            int     `json:"units"`
	RawBytes         int64   `json:"rawBytes"`
	UnitTextBytes    int64   `json:"unitTextBytes"`
	TokenOccurrences int64   `json:"tokenOccurrences"`
	DistinctTokens   int     `json:"distinctTokens"`
	DistinctHashes   int     `json:"distinctHashes"`
	HeapUnitsBytes   int64   `json:"heapUnitsBytes"`
	HeapIndexBytes   int64   `json:"heapIndexBytes"`
	MemBuildMS       float64 `json:"memBuildMs"`
	// Per-message seconds of the corpus's own sessions: (updated - created) / messages (§5 measure 0).
	PerMessageSec dist `json:"perMessageSec"`

	Full           bool    `json:"full"`
	BulkUnits      int     `json:"bulkUnits"`
	BulkMS         float64 `json:"bulkMs"`
	PurgeIndexMS   float64 `json:"purgeIndexMs"`
	BytesBulk      int64   `json:"bytesBulk"`
	BytesWithIndex int64   `json:"bytesWithIndex"`
	BytesFinal     int64   `json:"bytesFinal"`
	BytesPerText   float64 `json:"bytesPerUnitTextByte"`
	Incremental    dist    `json:"incrementalMs"`
	IncrementalU   int     `json:"incrementalUnits"`

	ParityQueries int     `json:"parityQueries"`
	ParityDiffer  int     `json:"parityDiffer"`
	MaxRelDiff    float64 `json:"maxRelScoreDiff"`
	TableWarm     dist    `json:"tableWarmMs"`
	MemWarm       dist    `json:"memWarmMs"`
	TableCold     dist    `json:"tableFirstAfterOpenMs"`

	PurgedSessions   int      `json:"purgedSessions"`
	PurgedUnits      int      `json:"purgedUnits"`
	PurgeMS          dist     `json:"purgeMs"`
	ResidueUnits     int      `json:"residueUnits"`
	ResiduePostings  int      `json:"residuePostings"`
	RebuildMS        float64  `json:"rebuildMs"`
	DigestEqual      bool     `json:"digestEqual"`
	PrivacySampled   int      `json:"privacySampled"`
	PrivacyExcluded  int      `json:"privacyExcluded"`
	PrivacyFound     int      `json:"privacyFound"`
	PrivacyFilesRead []string `json:"privacyFiles"`
}

func exp006Storage(o options, seeds []uint64) error {
	if o.scratch == "" {
		return errors.New("-scratch is required")
	}
	ws, sources, err := exp006Load(o, seeds)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(o.scratch, 0o700); err != nil {
		return err
	}
	defer os.RemoveAll(o.scratch)
	var rs []storageResult
	for _, w := range ws {
		r, err := storageWorld(context.Background(), o, w, o.corpus != "synth")
		if err != nil {
			return fmt.Errorf("%s: %w", w.name, err)
		}
		rs = append(rs, r)
	}
	if err := writeJSON(filepath.Join(o.out, "meta.json"), exp006Meta(o, seeds, sources)); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(o.out, "storage.json"), rs); err != nil {
		return err
	}
	f, err := os.Create(filepath.Join(o.out, "tables.md"))
	if err != nil {
		return err
	}
	defer f.Close()
	storageReport(io.MultiWriter(f, os.Stdout), o, rs)
	return nil
}

func heapNow() int64 {
	var m runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func storageWorld(ctx context.Context, o options, w exp006World, full bool) (storageResult, error) {
	r := storageResult{World: w.name, Sessions: len(w.eval.Sessions), Full: full}
	var perMsg []float64
	for _, s := range w.eval.Sessions {
		r.Messages += len(s.Msgs)
		r.RawBytes += int64(len(s.Raw))
		if d := s.Thread.UpdatedAt.Sub(s.Created).Seconds(); d > 0 && len(s.Msgs) > 1 && !s.Created.IsZero() {
			perMsg = append(perMsg, d/float64(len(s.Msgs)))
		}
	}
	r.PerMessageSec = distOf(perMsg)
	h0 := heapNow()
	units := w.eval.Units(sessionlog.GranularityMessage)
	h1 := heapNow()
	start := time.Now()
	ix := sessionlog.Build(units, sessionlog.TokensCode, sessionlog.DefaultBM25)
	r.MemBuildMS = ms(time.Since(start))
	h2 := heapNow()
	r.HeapUnitsBytes, r.HeapIndexBytes = h1-h0, h2-h1
	r.Units, r.TokenOccurrences = len(units), ix.Tokens
	for _, u := range units {
		r.UnitTextBytes += int64(len(u.Text))
	}
	hashes := map[int64]struct{}{}
	ix.EachTerm(func(t string, _ int) {
		r.DistinctTokens++
		hashes[evindex.Hash(t)] = struct{}{}
	})
	r.DistinctHashes = len(hashes)
	hashes = nil

	dir := filepath.Join(o.scratch, w.name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return r, err
	}
	path := filepath.Join(dir, "ev.db")
	st, err := evindex.Open(ctx, path, sessionlog.TokensCode, sessionlog.DefaultBM25)
	if err != nil {
		return r, err
	}
	defer func() { st.Close() }()
	groups := messageGroups(units)
	cut := len(groups)
	if full {
		cut = max(0, len(groups)-incrementalMessages)
	}
	bulkEnd := len(units)
	if cut < len(groups) {
		bulkEnd = groups[cut][0]
	}
	r.BulkUnits = bulkEnd
	start = time.Now()
	if err := st.Add(ctx, units[:bulkEnd]); err != nil {
		return r, err
	}
	r.BulkMS = ms(time.Since(start))
	if r.BytesBulk, err = dbBytes(ctx, st); err != nil {
		return r, err
	}
	start = time.Now()
	if err := st.EnsurePurgeIndex(ctx); err != nil {
		return r, err
	}
	r.PurgeIndexMS = ms(time.Since(start))
	if r.BytesWithIndex, err = dbBytes(ctx, st); err != nil {
		return r, err
	}
	var inc []float64
	for _, g := range groups[cut:] {
		start = time.Now()
		if err := st.Add(ctx, units[g[0]:g[1]]); err != nil {
			return r, err
		}
		inc = append(inc, ms(time.Since(start)))
		r.IncrementalU += g[1] - g[0]
	}
	r.Incremental = distOf(inc)

	// Privacy before the final checkpoint, so the WAL still holds the incremental writes.
	if full {
		sample, excluded, err := privacySample(ctx, ix, w.eval, filepath.Join(dir, "empty.db"), o.seed)
		if err != nil {
			return r, err
		}
		r.PrivacySampled, r.PrivacyExcluded = len(sample), excluded
		files, _ := filepath.Glob(path + "*")
		for _, f := range files {
			r.PrivacyFilesRead = append(r.PrivacyFilesRead, filepath.Base(f))
		}
		if r.PrivacyFound, err = scanTokens(files, sample); err != nil {
			return r, err
		}
	}
	if r.BytesFinal, err = dbBytes(ctx, st); err != nil {
		return r, err
	}
	if r.UnitTextBytes > 0 {
		r.BytesPerText = float64(r.BytesFinal) / float64(r.UnitTextBytes)
	}

	// Parity and warm latency over every query (and perturbed variant) of both splits.
	ord := unitOrdinals(units)
	var pool []string
	if len(w.held) > 0 {
		pool = unseenWords(w.held, ix)
	}
	var texts []string
	for _, q := range w.queries {
		texts = append(texts, q.Text)
		if p := perturb(q, pool); p != "" {
			texts = append(texts, p)
		}
	}
	var tWarm, mWarm []float64
	for _, text := range texts {
		start = time.Now()
		want := ix.Search(text, K)
		mWarm = append(mWarm, ms(time.Since(start)))
		start = time.Now()
		got, err := st.Search(ctx, text, K)
		if err != nil {
			return r, err
		}
		tWarm = append(tWarm, ms(time.Since(start)))
		r.ParityQueries++
		differ := len(got) != len(want)
		for i := 0; !differ && i < len(want); i++ {
			u := units[want[i].Unit]
			g := got[i]
			if g.Session != u.SessionID || g.Seq != u.FirstSeq || g.Ord != ord[want[i].Unit] {
				differ = true
				break
			}
			rel := math.Abs(g.Score-want[i].Score) / math.Max(math.Abs(want[i].Score), math.SmallestNonzeroFloat64)
			r.MaxRelDiff = math.Max(r.MaxRelDiff, rel)
			differ = rel > 1e-9
		}
		if differ {
			r.ParityDiffer++
		}
	}
	r.TableWarm, r.MemWarm = distOf(tWarm), distOf(mWarm)
	if !full {
		return r, nil
	}

	// First query after open, coldOpens times (the OS page cache stays warm).
	var cold []float64
	for i := range coldOpens {
		if err := st.Close(); err != nil {
			return r, err
		}
		if st, err = evindex.Open(ctx, path, sessionlog.TokensCode, sessionlog.DefaultBM25); err != nil {
			return r, err
		}
		start = time.Now()
		if _, err := st.Search(ctx, texts[i*len(texts)/coldOpens], K); err != nil {
			return r, err
		}
		cold = append(cold, ms(time.Since(start)))
	}
	r.TableCold = distOf(cold)

	// Purge purgeSessions sessions drawn by seed, then compare with a rebuild that never held them.
	rng := rand.New(rand.NewPCG(o.seed, 0x5eed))
	var withUnits []string
	held := map[string]bool{}
	for _, u := range units {
		if !held[u.SessionID] {
			held[u.SessionID] = true
			withUnits = append(withUnits, u.SessionID)
		}
	}
	purged := map[string]bool{}
	for _, i := range rng.Perm(len(withUnits))[:min(purgeSessions, len(withUnits))] {
		purged[withUnits[i]] = true
	}
	var oldIDs []int64
	var purgeMS []float64
	for _, sid := range withUnits {
		if !purged[sid] {
			continue
		}
		rows, err := st.DB().QueryContext(ctx, `SELECT unit FROM ev_units WHERE session = ?`, sid)
		if err != nil {
			return r, err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return r, err
			}
			oldIDs = append(oldIDs, id)
		}
		rows.Close()
		start = time.Now()
		n, err := st.Purge(ctx, sid)
		if err != nil {
			return r, err
		}
		purgeMS = append(purgeMS, ms(time.Since(start)))
		r.PurgedUnits += n
	}
	r.PurgedSessions, r.PurgeMS = len(purged), distOf(purgeMS)
	for sid := range purged {
		var c int
		if err := st.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM ev_units WHERE session = ?`, sid).Scan(&c); err != nil {
			return r, err
		}
		r.ResidueUnits += c
	}
	for _, id := range oldIDs {
		var c int
		if err := st.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM ev_postings WHERE unit = ?`, id).Scan(&c); err != nil {
			return r, err
		}
		r.ResiduePostings += c
	}
	dPurged, err := st.Digest(ctx)
	if err != nil {
		return r, err
	}
	var keep []sessionlog.Unit
	for _, u := range units {
		if !purged[u.SessionID] {
			keep = append(keep, u)
		}
	}
	rb, err := evindex.Open(ctx, filepath.Join(dir, "rebuild.db"), sessionlog.TokensCode, sessionlog.DefaultBM25)
	if err != nil {
		return r, err
	}
	defer rb.Close()
	start = time.Now()
	if err := rb.Add(ctx, keep); err != nil {
		return r, err
	}
	r.RebuildMS = ms(time.Since(start))
	dRebuilt, err := rb.Digest(ctx)
	if err != nil {
		return r, err
	}
	r.DigestEqual = dPurged == dRebuilt
	return r, nil
}

// dbBytes checkpoints the WAL into the database and returns the database size.
func dbBytes(ctx context.Context, st *evindex.Store) (int64, error) {
	if _, err := st.DB().ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		return 0, err
	}
	var pages, size int64
	if err := st.DB().QueryRowContext(ctx, `PRAGMA page_count`).Scan(&pages); err != nil {
		return 0, err
	}
	if err := st.DB().QueryRowContext(ctx, `PRAGMA page_size`).Scan(&size); err != nil {
		return 0, err
	}
	return pages * size, nil
}

// privacySample draws privacyTokens indexed ASCII tokens of at least 6 bytes (§5.1), leaving out
// tokens an index file holds for reasons other than the transcript: anything in the file of an empty
// store (header, schema) or in a stored session id. It returns the sample and how many it left out.
func privacySample(ctx context.Context, ix *sessionlog.Index, c *corpus.Corpus, emptyPath string, seed uint64) ([]string, int, error) {
	e, err := evindex.Open(ctx, emptyPath, sessionlog.TokensCode, sessionlog.DefaultBM25)
	if err != nil {
		return nil, 0, err
	}
	if err := e.Close(); err != nil {
		return nil, 0, err
	}
	var fixed []byte
	files, _ := filepath.Glob(emptyPath + "*")
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, 0, err
		}
		fixed = append(fixed, bytes.ToLower(b)...)
	}
	var ids strings.Builder
	for _, s := range c.Sessions {
		ids.WriteString(strings.ToLower(s.ID))
		ids.WriteByte('\n')
	}
	var cands []string
	ix.EachTerm(func(t string, _ int) {
		if len(t) >= 6 && !strings.ContainsFunc(t, func(r rune) bool { return r < 0x21 || r > 0x7e }) {
			cands = append(cands, t)
		}
	})
	sort.Strings(cands)
	rng := rand.New(rand.NewPCG(seed, 0x9a1))
	rng.Shuffle(len(cands), func(i, j int) { cands[i], cands[j] = cands[j], cands[i] })
	var sample []string
	excluded := 0
	for _, t := range cands {
		if len(sample) == privacyTokens {
			break
		}
		if bytes.Contains(fixed, []byte(t)) || strings.Contains(ids.String(), t) {
			excluded++
			continue
		}
		sample = append(sample, t)
	}
	return sample, excluded, nil
}

// scanTokens counts the tokens (lower-case ASCII, >= 6 bytes) that occur anywhere in files,
// compared case-insensitively.
func scanTokens(files []string, tokens []string) (int, error) {
	var first [256]bool
	byPrefix := map[string][]string{}
	for _, t := range tokens {
		first[t[0]] = true
		byPrefix[t[:6]] = append(byPrefix[t[:6]], t)
	}
	found := map[string]bool{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return 0, err
		}
		for i, c := range b {
			if 'A' <= c && c <= 'Z' {
				b[i] = c + 'a' - 'A'
			}
		}
		for i := 0; i+6 <= len(b); i++ {
			if !first[b[i]] {
				continue
			}
			for _, t := range byPrefix[string(b[i:i+6])] {
				if bytes.HasPrefix(b[i:], []byte(t)) {
					found[t] = true
				}
			}
		}
	}
	return len(found), nil
}

func storageReport(w io.Writer, o options, rs []storageResult) {
	fmt.Fprintf(w, "# EXP-006 Part S - storage (%s)\n\nGenerated by `retrieval-exp -exp006 storage`. Timings in ms on this machine; sizes in bytes.\n\n", o.corpus)
	fmt.Fprintln(w, "| World | Sessions | Messages | Units | Unit text | Distinct tokens | Distinct hashes | Heap units | Heap index | Mem build |")
	fmt.Fprintln(w, "|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|")
	for _, r := range rs {
		fmt.Fprintf(w, "| %s | %d | %d | %d | %d | %d | %d | %d | %d | %.0f |\n", r.World, r.Sessions, r.Messages, r.Units, r.UnitTextBytes,
			r.DistinctTokens, r.DistinctHashes, r.HeapUnitsBytes, r.HeapIndexBytes, r.MemBuildMS)
	}
	fmt.Fprintln(w, "\n| World | Parity queries | Differ | Max rel score diff | Table warm p50 / p95 | Mem warm p50 / p95 |")
	fmt.Fprintln(w, "|---|---:|---:|---:|---|---|")
	for _, r := range rs {
		fmt.Fprintf(w, "| %s | %d | %d | %.3g | %.3f / %.3f | %.3f / %.3f |\n", r.World, r.ParityQueries, r.ParityDiffer, r.MaxRelDiff,
			r.TableWarm.P50, r.TableWarm.P95, r.MemWarm.P50, r.MemWarm.P95)
	}
	for _, r := range rs {
		if !r.Full {
			continue
		}
		fmt.Fprintf(w, "\n## %s table\n\n", r.World)
		fmt.Fprintf(w, "- Bulk build: %d units in %.0f ms; %d bytes; purge index %.0f ms -> %d bytes; final %d bytes (%.2f per unit-text byte)\n",
			r.BulkUnits, r.BulkMS, r.BytesBulk, r.PurgeIndexMS, r.BytesWithIndex, r.BytesFinal, r.BytesPerText)
		fmt.Fprintf(w, "- Incremental: %d messages (%d units), one transaction each: p50 %.3f, p95 %.3f, max %.3f ms\n",
			r.Incremental.N, r.IncrementalU, r.Incremental.P50, r.Incremental.P95, r.Incremental.Max)
		fmt.Fprintf(w, "- Per-message seconds of this corpus's sessions: n %d, median %.2f, p95 %.2f\n", r.PerMessageSec.N, r.PerMessageSec.P50, r.PerMessageSec.P95)
		fmt.Fprintf(w, "- First query after open (%d opens, OS cache warm): p50 %.3f, max %.3f ms\n", r.TableCold.N, r.TableCold.P50, r.TableCold.Max)
		fmt.Fprintf(w, "- Purge: %d sessions, %d units; p50 %.3f, max %.3f ms; residue units %d, postings %d; rebuild without them %.0f ms; digest equal %v\n",
			r.PurgedSessions, r.PurgedUnits, r.PurgeMS.P50, r.PurgeMS.Max, r.ResidueUnits, r.ResiduePostings, r.RebuildMS, r.DigestEqual)
		fmt.Fprintf(w, "- Privacy: %d tokens sampled (%d left out as schema/header/session-id text), %d found in %v\n",
			r.PrivacySampled, r.PrivacyExcluded, r.PrivacyFound, r.PrivacyFilesRead)
	}
}

// ---- Part R: abstention ----

// sig is what one ranking says about one query text (§3.2).
type sig struct {
	Hit      bool     `json:"hit"`
	CovKnown float64  `json:"covKnown"`
	CovAll   float64  `json:"covAll"`
	Rare     bool     `json:"rare"`   // the top unit holds the query term of largest idf
	Unseen   bool     `json:"unseen"` // some query term occurs nowhere in the corpus
	Returned []string `json:"returned"`
	GoldRank int      `json:"goldRank"` // 1-based rank of the first gold session in the top K, 0 if none
}

func signals(ix *sessionlog.Index, text string, gold []string) sig {
	var s sig
	hits := ix.Sessions(text, K, sessionlog.AggMax, exp006PerSession)
	terms, df, idf := ix.TermIDF(text)
	s.Unseen = slices.Contains(df, 0)
	for i, h := range hits {
		s.Returned = append(s.Returned, h.SessionID)
		if s.GoldRank == 0 && slices.Contains(gold, h.SessionID) {
			s.GoldRank = i + 1
		}
	}
	if len(hits) == 0 || len(hits[0].Units) == 0 {
		return s
	}
	s.Hit = true
	top := hits[0].Units[0]
	s.CovKnown = top.Coverage
	var num, den float64
	rare := -1
	for i, t := range terms {
		den += idf[i]
		if slices.Contains(top.Matched, t) {
			num += idf[i]
		}
		if rare < 0 || idf[i] > idf[rare] {
			rare = i
		}
	}
	if den > 0 {
		s.CovAll = num / den
	}
	s.Rare = rare >= 0 && slices.Contains(top.Matched, terms[rare])
	return s
}

type rule struct {
	Signal string  `json:"signal"`
	Theta  float64 `json:"theta"`
}

func allRules() []rule {
	var rs []rule
	for _, s := range signalNames {
		for i := 0; i <= 10; i++ {
			rs = append(rs, rule{s, float64(i) / 10})
		}
	}
	return rs
}

func (r rule) pass(s sig) bool {
	if !s.Hit {
		return false
	}
	switch r.Signal {
	case "cov-known":
		return s.CovKnown >= r.Theta-thetaTolerance
	case "cov-all":
		return s.CovAll >= r.Theta-thetaTolerance
	case "rare+cov":
		return s.Rare && s.CovAll >= r.Theta-thetaTolerance
	}
	panic("unknown signal " + r.Signal)
}

// rec6 is one evaluated query (private: it holds the query).
type rec6 struct {
	q6
	Sig       sig    `json:"sig"`
	PertText  string `json:"pertText,omitempty"`
	Pert      *sig   `json:"pert,omitempty"`
	Cue       bool   `json:"cue"`
	SuperRank int    `json:"superRank"` // GoldRank with the current-value rule applied (§3.3)
	SuperTop  string `json:"superTop"`
}

var englishCues = []string{"current", "currently", "now", "latest"}
var cjkCues = []string{"现在", "当前", "最新"}

// hasCue reports a current-value cue (§3.3): an English cue as a whole word, a Chinese cue anywhere.
func hasCue(q string) bool {
	for _, w := range strings.FieldsFunc(strings.ToLower(q), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if slices.Contains(englishCues, w) {
			return true
		}
	}
	for _, c := range cjkCues {
		if strings.Contains(q, c) {
			return true
		}
	}
	return false
}

func evaluate6(ix *sessionlog.Index, c *corpus.Corpus, q q6, pool []string) rec6 {
	r := rec6{q6: q, Sig: signals(ix, q.Text, q.Gold), Cue: hasCue(q.Text)}
	r.SuperRank = r.Sig.GoldRank
	if len(r.Sig.Returned) > 0 {
		r.SuperTop = r.Sig.Returned[0]
	}
	if r.Cue {
		hits := sessionlog.Supersede(ix.Sessions(q.Text, 0, sessionlog.AggMax, exp006PerSession), func(id string) time.Time { return c.ByID[id].Thread.UpdatedAt })
		r.SuperRank, r.SuperTop = 0, ""
		for i, h := range hits[:min(K, len(hits))] {
			if i == 0 {
				r.SuperTop = h.SessionID
			}
			if r.SuperRank == 0 && slices.Contains(q.Gold, h.SessionID) {
				r.SuperRank = i + 1
			}
		}
	}
	if len(ix.QueryTerms(q.Text)) >= 3 {
		if p := perturb(q, pool); p != "" {
			s := signals(ix, p, q.Gold)
			r.PertText, r.Pert = p, &s
		}
	}
	return r
}

type share struct {
	K  int        `json:"k"`
	N  int        `json:"n"`
	P  float64    `json:"p"`
	CI [2]float64 `json:"ci95"`
}

// wilsonShare is k/n with its 95% Wilson interval.
func wilsonShare(k, n int) share {
	if n == 0 {
		return share{}
	}
	const z = 1.959963984540054
	p := float64(k) / float64(n)
	d := 1 + z*z/float64(n)
	c := (p + z*z/(2*float64(n))) / d
	h := z * math.Sqrt(p*(1-p)/float64(n)+z*z/(4*float64(n)*float64(n))) / d
	return share{K: k, N: n, P: p, CI: [2]float64{math.Max(0, c-h), math.Min(1, c+h)}}
}

type ruleEval struct {
	Rule         rule             `json:"rule"`
	FalseHit     share            `json:"falseHit"`     // ABSTAIN queries the rule answers
	Answered     share            `json:"answered"`     // evidence positives the rule answers
	AnsweredGold share            `json:"answeredGold"` // evidence positives answered with a gold session in the top K
	ByType       map[string]share `json:"answeredGoldByType"`
	Pert         share            `json:"perturbedAnsweredGold"`
	PertAnswered share            `json:"perturbedAnswered"`
}

func evalRule(recs []rec6, r rule) ruleEval {
	var fh, nAb, ans, ansGold, pos, pertAns, pertGold, pertN int
	byK, byN := map[string]int{}, map[string]int{}
	for _, x := range recs {
		pass := r.pass(x.Sig)
		switch {
		case x.Type == TypeAbstain:
			nAb++
			if pass {
				fh++
			}
		case isEvidence(x.Type) || x.Type == TypeGoal:
			gold := pass && x.Sig.GoldRank > 0
			byN[x.Type]++
			if gold {
				byK[x.Type]++
			}
			if !isEvidence(x.Type) {
				continue
			}
			pos++
			if pass {
				ans++
			}
			if gold {
				ansGold++
			}
			if x.Pert != nil {
				pertN++
				if r.pass(*x.Pert) {
					pertAns++
					if x.Pert.GoldRank > 0 {
						pertGold++
					}
				}
			}
		}
	}
	e := ruleEval{Rule: r, FalseHit: wilsonShare(fh, nAb), Answered: wilsonShare(ans, pos), AnsweredGold: wilsonShare(ansGold, pos),
		ByType: map[string]share{}, Pert: wilsonShare(pertGold, pertN), PertAnswered: wilsonShare(pertAns, pertN)}
	for t, n := range byN {
		e.ByType[t] = wilsonShare(byK[t], n)
	}
	return e
}

// choose applies §3.2's choice: the most evidence positives answered with gold among rules with
// FalseHit <= 0.10; else the lowest FalseHit among rules answering >= 0.5 with gold. Rules are in
// signal order, then ascending theta, so the strict comparisons keep the earlier rule on a tie.
func choose(evals []ruleEval) (int, string) {
	best := -1
	for i, e := range evals {
		if e.FalseHit.K*10 <= maxFalseHitTenths*e.FalseHit.N && (best < 0 || e.AnsweredGold.P > evals[best].AnsweredGold.P) {
			best = i
		}
	}
	if best >= 0 {
		return best, "most evidence positives answered with gold among rules with FalseHit <= 0.10"
	}
	for i, e := range evals {
		if e.AnsweredGold.K*2 >= e.AnsweredGold.N && (best < 0 || e.FalseHit.P < evals[best].FalseHit.P) {
			best = i
		}
	}
	if best >= 0 {
		return best, "fallback: no rule reached FalseHit 0.10; lowest FalseHit among rules answering >= 0.5 with gold"
	}
	return -1, "no rule qualifies"
}

// clusterBootstrap resamples tasks (§4) and returns 95% percentile intervals of FalseHit and of
// evidence positives answered with gold under r.
func clusterBootstrap(recs []rec6, r rule, seed uint64) (falseHit, answeredGold [2]float64) {
	byTask := map[string][]int{}
	var tasks []string
	for i, x := range recs {
		if _, ok := byTask[x.Task]; !ok {
			tasks = append(tasks, x.Task)
		}
		byTask[x.Task] = append(byTask[x.Task], i)
	}
	sort.Strings(tasks)
	type tally struct{ fh, nab, ag, pos int }
	per := make([]tally, len(tasks))
	for i, t := range tasks {
		for _, j := range byTask[t] {
			x := recs[j]
			pass := r.pass(x.Sig)
			switch {
			case x.Type == TypeAbstain:
				per[i].nab++
				if pass {
					per[i].fh++
				}
			case isEvidence(x.Type):
				per[i].pos++
				if pass && x.Sig.GoldRank > 0 {
					per[i].ag++
				}
			}
		}
	}
	rng := rand.New(rand.NewPCG(seed, 0xb007))
	var fhs, ags []float64
	for range bootstrapResamples {
		var t tally
		for range tasks {
			p := per[rng.IntN(len(tasks))]
			t.fh, t.nab, t.ag, t.pos = t.fh+p.fh, t.nab+p.nab, t.ag+p.ag, t.pos+p.pos
		}
		if t.nab > 0 {
			fhs = append(fhs, float64(t.fh)/float64(t.nab))
		}
		if t.pos > 0 {
			ags = append(ags, float64(t.ag)/float64(t.pos))
		}
	}
	pct := func(vs []float64) [2]float64 {
		if len(vs) == 0 {
			return [2]float64{}
		}
		slices.Sort(vs)
		return [2]float64{vs[int(0.025*float64(len(vs)))], vs[min(len(vs)-1, int(0.975*float64(len(vs))))]}
	}
	return pct(fhs), pct(ags)
}

type choiceFile struct {
	Corpus string   `json:"corpus"`
	Seeds  []uint64 `json:"seeds"`
	Rule   rule     `json:"rule"`
	Reason string   `json:"reason"`
}

// commonEval is §3.4: error lines with many gold sessions.
type commonEval struct {
	Queries   int     `json:"queries"`
	GoldAt1   share   `json:"goldAt1"`
	Precision float64 `json:"meanPrecisionAtK"`
}

func evalCommon(recs []rec6) commonEval {
	var e commonEval
	var at1 int
	for _, x := range recs {
		if x.Type != TypeErrCommon {
			continue
		}
		e.Queries++
		if x.Sig.GoldRank == 1 {
			at1++
		}
		if n := len(x.Sig.Returned); n > 0 {
			g := 0
			for _, id := range x.Sig.Returned {
				if slices.Contains(x.Gold, id) {
					g++
				}
			}
			e.Precision += float64(g) / float64(n)
		}
	}
	e.GoldAt1 = wilsonShare(at1, e.Queries)
	if e.Queries > 0 {
		e.Precision /= float64(e.Queries)
	}
	return e
}

// intentEval is §3.3 on real queries: how often a cue fires and what it does to positives.
type intentEval struct {
	CueByType map[string]share `json:"cueByType"`
	CuePos    int              `json:"cuePositives"`
	MRR       float64          `json:"mrrWithoutRule"`
	MRRRule   float64          `json:"mrrWithRule"`
}

func evalIntent(recs []rec6) intentEval {
	e := intentEval{CueByType: map[string]share{}}
	k, n := map[string]int{}, map[string]int{}
	for _, x := range recs {
		n[x.Type]++
		if !x.Cue {
			continue
		}
		k[x.Type]++
		if len(x.Gold) > 0 {
			e.CuePos++
			if x.Sig.GoldRank > 0 {
				e.MRR += 1 / float64(x.Sig.GoldRank)
			}
			if x.SuperRank > 0 {
				e.MRRRule += 1 / float64(x.SuperRank)
			}
		}
	}
	for t := range n {
		e.CueByType[t] = wilsonShare(k[t], n[t])
	}
	if e.CuePos > 0 {
		e.MRR /= float64(e.CuePos)
		e.MRRRule /= float64(e.CuePos)
	}
	return e
}

func exp006Abstain(o options, seeds []uint64) error {
	ws, sources, err := exp006Load(o, seeds)
	if err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(o.out, "meta.json"), exp006Meta(o, seeds, sources)); err != nil {
		return err
	}
	if o.corpus == "synth" {
		return synthIntent(o, ws)
	}
	if o.split != "dev" && o.split != "test" {
		return errors.New("-split must be dev or test")
	}
	if o.private == "" {
		return errors.New("-private is required for a real corpus")
	}
	var chosen *choiceFile
	if o.split == "test" {
		if o.rule == "" {
			return errors.New("-split test needs -rule (the dev run's choice.json)")
		}
		raw, err := os.ReadFile(o.rule)
		if err != nil {
			return err
		}
		chosen = &choiceFile{}
		if err := json.Unmarshal(raw, chosen); err != nil {
			return err
		}
		if chosen.Corpus != o.corpus || !slices.Equal(chosen.Seeds, seeds) {
			return fmt.Errorf("choice is for %s %v, run is %s %v", chosen.Corpus, chosen.Seeds, o.corpus, seeds)
		}
	}
	w := ws[0]
	ix := sessionlog.Build(w.eval.Units(sessionlog.GranularityMessage), sessionlog.TokensCode, sessionlog.DefaultBM25)
	pool := unseenWords(w.held, ix)
	var recs []rec6
	for _, q := range w.queries {
		if q.Split == o.split {
			recs = append(recs, evaluate6(ix, w.eval, q, pool))
		}
	}
	if err := os.MkdirAll(o.private, 0o700); err != nil {
		return err
	}
	if err := writeJSONL(filepath.Join(o.private, "perquery-"+o.split+".jsonl"), recs); err != nil {
		return err
	}
	counts := map[string]int{}
	unseen := 0
	for _, x := range recs {
		counts[x.Type]++
		if x.Type == TypeAbstain && x.Sig.Unseen {
			unseen++
		}
	}
	out := map[string]any{"split": o.split, "counts": counts, "unseenWordPool": len(pool),
		"abstainWithUnseenTerm": wilsonShare(unseen, counts[TypeAbstain]), "common": evalCommon(recs), "intent": evalIntent(recs)}
	var rules []rule
	if chosen != nil {
		rules = []rule{chosen.Rule}
	} else {
		rules = allRules()
	}
	var evals []ruleEval
	for _, r := range rules {
		evals = append(evals, evalRule(recs, r))
	}
	pick := 0
	if chosen == nil {
		var reason string
		pick, reason = choose(evals)
		if pick < 0 {
			return errors.New(reason)
		}
		out["sweep"] = evals
		cf := choiceFile{Corpus: o.corpus, Seeds: seeds, Rule: evals[pick].Rule, Reason: reason}
		if err := writeJSON(filepath.Join(o.out, "choice.json"), cf); err != nil {
			return err
		}
		out["choice"] = cf
	} else {
		fhCI, agCI := clusterBootstrap(recs, chosen.Rule, 6)
		e := evals[0]
		out["test"] = e
		out["clusterBootstrap"] = map[string][2]float64{"falseHit": fhCI, "answeredGold": agCI}
		out["hABS1"] = map[string]bool{
			"falseHitAtMost0.10":      e.FalseHit.K*10 <= maxFalseHitTenths*e.FalseHit.N,
			"answeredGoldAtLeast0.80": e.AnsweredGold.K*5 >= minAnsweredFifths*e.AnsweredGold.N,
		}
	}
	perDraw := map[string]ruleEval{}
	for _, seed := range seeds {
		var sub []rec6
		for _, x := range recs {
			if x.Seed == seed {
				sub = append(sub, x)
			}
		}
		perDraw[strconv.FormatUint(seed, 10)] = evalRule(sub, evals[pick].Rule)
	}
	out["perDraw"] = perDraw
	// §8 R2 (exploratory): the chosen rule's FalseHit by source of the no-answer line, and the number
	// of distinct tasks behind each query type (queries of one task are not independent).
	bySource := map[string]share{}
	for _, g := range []string{"file", "other"} {
		var sub []rec6
		for _, x := range recs {
			if x.Type == TypeAbstain && x.Source == g {
				sub = append(sub, x)
			}
		}
		bySource[g] = evalRule(sub, evals[pick].Rule).FalseHit
	}
	out["abstainBySource"] = bySource
	taskSets := map[string]map[string]bool{}
	for _, x := range recs {
		if taskSets[x.Type] == nil {
			taskSets[x.Type] = map[string]bool{}
		}
		taskSets[x.Type][x.Task] = true
	}
	tasksByType := map[string]int{}
	for t, set := range taskSets {
		tasksByType[t] = len(set)
	}
	out["tasksByType"] = tasksByType
	if err := writeJSON(filepath.Join(o.out, "abstain-"+o.split+".json"), out); err != nil {
		return err
	}
	f, err := os.Create(filepath.Join(o.out, "tables.md"))
	if err != nil {
		return err
	}
	defer f.Close()
	abstainReport(io.MultiWriter(f, os.Stdout), o, counts, evals, pick, out)
	return nil
}

func fmtShare(s share) string {
	return fmt.Sprintf("%.3f [%.3f, %.3f] (%d/%d)", s.P, s.CI[0], s.CI[1], s.K, s.N)
}

func abstainReport(w io.Writer, o options, counts map[string]int, evals []ruleEval, pick int, out map[string]any) {
	fmt.Fprintf(w, "# EXP-006 Part R - abstention, %s, %s split\n\nGenerated by `retrieval-exp -exp006 abstain`. Evidence positives = ERR, CMD, NOTE. 95%% Wilson intervals.\n\n", o.corpus, o.split)
	types := make([]string, 0, len(counts))
	for t := range counts {
		types = append(types, t)
	}
	sort.Strings(types)
	fmt.Fprint(w, "Queries:")
	for _, t := range types {
		fmt.Fprintf(w, " %s %d;", t, counts[t])
	}
	fmt.Fprintf(w, " ABSTAIN with an unseen term: %s\n\n", fmtShare(out["abstainWithUnseenTerm"].(share)))
	fmt.Fprintln(w, "| Rule | FalseHit | Answered | Answered with gold | Perturbed answered with gold |")
	fmt.Fprintln(w, "|---|---|---|---|---|")
	for i, e := range evals {
		mark := ""
		if i == pick {
			mark = " **(chosen)**"
		}
		fmt.Fprintf(w, "| %s >= %.1f%s | %s | %s | %s | %s |\n", e.Rule.Signal, e.Rule.Theta, mark, fmtShare(e.FalseHit), fmtShare(e.Answered), fmtShare(e.AnsweredGold), fmtShare(e.Pert))
	}
	e := evals[pick]
	fmt.Fprintf(w, "\nChosen rule by type (answered with gold):")
	for _, t := range []string{TypeErr, TypeCmd, TypeNote, TypeGoal} {
		if s, ok := e.ByType[t]; ok {
			fmt.Fprintf(w, " %s %s;", t, fmtShare(s))
		}
	}
	fmt.Fprintln(w)
	if pd, ok := out["perDraw"].(map[string]ruleEval); ok {
		keys := make([]string, 0, len(pd))
		for k := range pd {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(w, "\n- draw %s: FalseHit %s; answered with gold %s", k, fmtShare(pd[k].FalseHit), fmtShare(pd[k].AnsweredGold))
		}
		fmt.Fprintln(w)
	}
	if bs, ok := out["abstainBySource"].(map[string]share); ok {
		fmt.Fprintf(w, "\nChosen rule FalseHit by source of the no-answer line (§8 R2): file content %s; other %s\n", fmtShare(bs["file"]), fmtShare(bs["other"]))
	}
	if tt, ok := out["tasksByType"].(map[string]int); ok {
		fmt.Fprint(w, "\nDistinct tasks behind the queries:")
		for _, t := range types {
			fmt.Fprintf(w, " %s %d;", t, tt[t])
		}
		fmt.Fprintln(w)
	}
	if cb, ok := out["clusterBootstrap"].(map[string][2]float64); ok {
		fmt.Fprintf(w, "\nTask-cluster bootstrap (95%%): FalseHit [%.3f, %.3f]; answered with gold [%.3f, %.3f]. H-ABS-1: %v\n",
			cb["falseHit"][0], cb["falseHit"][1], cb["answeredGold"][0], cb["answeredGold"][1], out["hABS1"])
	}
	c := out["common"].(commonEval)
	fmt.Fprintf(w, "\nERR-COMMON (§3.4): %d queries; gold@1 %s; mean precision in the top %d %.3f\n", c.Queries, fmtShare(c.GoldAt1), K, c.Precision)
	in := out["intent"].(intentEval)
	fmt.Fprintf(w, "\nCurrent-value cue (§3.3): positives with a cue %d; MRR without / with the rule %.3f / %.3f; cue share by type:", in.CuePos, in.MRR, in.MRRRule)
	for _, t := range types {
		fmt.Fprintf(w, " %s %s;", t, fmtShare(in.CueByType[t]))
	}
	fmt.Fprintln(w)
}

// synthIntent is §3.3 on synthetic worlds: UPDATE Latest@1 with and without the current-value rule,
// and what the rule does to the other query types.
func synthIntent(o options, ws []exp006World) error {
	type row struct {
		World        string           `json:"world"`
		Update       int              `json:"update"`
		Latest       int              `json:"latestAt1"`
		LatestRule   int              `json:"latestAt1WithRule"`
		Intent       intentEval       `json:"intent"`
		Changed      int              `json:"nonUpdateTopChanged"`
		CueNonUpdate map[string]share `json:"-"`
	}
	var rows []row
	for _, w := range ws {
		ix := sessionlog.Build(w.eval.Units(sessionlog.GranularityMessage), sessionlog.TokensCode, sessionlog.DefaultBM25)
		r := row{World: w.name}
		var recs []rec6
		for _, q := range w.queries {
			x := evaluate6(ix, w.eval, q, nil)
			recs = append(recs, x)
			top := ""
			if len(x.Sig.Returned) > 0 {
				top = x.Sig.Returned[0]
			}
			if q.Type == TypeUpdate {
				r.Update++
				if top == q.Latest {
					r.Latest++
				}
				if x.SuperTop == q.Latest {
					r.LatestRule++
				}
			} else if x.SuperTop != top {
				r.Changed++
			}
		}
		r.Intent = evalIntent(recs)
		rows = append(rows, r)
	}
	if err := writeJSON(filepath.Join(o.out, "intent-synth.json"), rows); err != nil {
		return err
	}
	f, err := os.Create(filepath.Join(o.out, "tables.md"))
	if err != nil {
		return err
	}
	defer f.Close()
	out := io.MultiWriter(f, os.Stdout)
	fmt.Fprintf(out, "# EXP-006 §3.3 - current-value rule on synth (seed %d)\n\n| World | UPDATE | Latest@1 | Latest@1 with rule | Non-UPDATE queries whose top changed | Cue share by type |\n|---|---:|---:|---:|---:|---|\n", o.seed)
	for _, r := range rows {
		var parts []string
		for t, s := range r.Intent.CueByType {
			parts = append(parts, fmt.Sprintf("%s %d/%d", t, s.K, s.N))
		}
		sort.Strings(parts)
		fmt.Fprintf(out, "| %s | %d | %d | %d | %d | %s |\n", r.World, r.Update, r.Latest, r.LatestRule, r.Changed, strings.Join(parts, "; "))
	}
	return nil
}

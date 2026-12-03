// Package eca implements Phase 5 converged core algorithmic prototypes for the Epistemic Control
// Architecture (L1 Episodic Navigation, L2 Snapshot-Consistent Bounded RecheckDNF with DF-2 Unique
// Least-Fixed-Point Conflict Semantics, L3 Attention & Core-Grounded Soft Completion, DF-6 Typed
// Cognitive Hint Channel, DF-3 Minimal 4-Edge Loop, and L4 Evidence-Grounded Learning).
// All code stays strictly inside internal/cogevo/eca without modifying production schemas,
// Stable Host Contract v1, or Core runtime paths.
package eca

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
	"github.com/edynasty/LumenCortex/internal/threadctx"
	"github.com/edynasty/LumenCortex/protocol"
)

// DefaultBoundedReadBytes matches runtime/transcript.go's per-message 4 KiB projection limit (CE-03).
const DefaultBoundedReadBytes = 4096

// PartnerReadBytes bounds the head of the partner shown with a located call or result: the call
// that produced a located result, or the result of a located call (OPUS-ECA-23).
const PartnerReadBytes = 512

// PassageChunkBytes and PassageStrideBytes govern overlapping passage-level BM25 scoring so long
// logs (>2 KiB) containing all query terms are not buried by whole-message length penalty (DF-1 / OPUS-ECA-20).
const (
	PassageChunkBytes  = 2048
	PassageStrideBytes = 1024
)

// GitBlobSHA1 computes the raw SHA-1 Git blob OID ("blob <len>\x00<content>") in pure Go without
// spawning `git hash-object`.
//
// Scope boundary (Astra CORE_2_0_COMPATIBILITY / TestRawGitParity):
// This matches `git hash-object --no-filters` for SHA-1 repositories ONLY. It does NOT apply
// `.gitattributes` clean/EOL filters and does NOT support SHA-256 Git object format, so it is a
// research fallback for non-Git containers without clean filters rather than a drop-in replacement
// for production `internal/repository.FileBlobs`.
func GitBlobSHA1(data []byte) string {
	h := sha1.New()
	h.Write([]byte("blob "))
	h.Write([]byte(strconv.Itoa(len(data))))
	h.Write([]byte{0})
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

// DiagnosticCueEntry is retained only for backward struct compatibility; per DF-1, Tier 1 cue
// headers have no runtime producer and are omitted from default two-lane navigation (Threads + Raw).
type DiagnosticCueEntry struct {
	SchemaID         string
	SymptomKey       string
	WhenToRead       string
	ProbeHint        string
	Verified         bool
	SourceSessionIDs []string
}

// AuthoritativeUnitReader fetches the current authoritative text for a located unit from the
// Session Store (or test backing store) at delivery time (Astra P4-03 source_revision, L1-AUD-02).
// ordinal is 1-based for multi-call assistant rows (0 otherwise), disambiguating duplicate CallIDs.
type AuthoritativeUnitReader func(sessionID string, seq int64, ordinal int, callID string, kind sessionlog.Kind) (text string, ok bool)

// NavConfig bounds the on-demand in-memory L1 index and bounded read viewport.
type NavConfig struct {
	MaxMemoryBytes            int64
	PageReadLimitBytes        int
	CenteredWindow            bool
	TopK                      int
	UbiquityCap               float64 // rho_ceil for ExcessInfoScore (default 0.20)
	SourceReader              AuthoritativeUnitReader
	DerivedFrom               map[string][]string // P6-ID10-01: session-level derived_origins closure
	EnableDeprecatedTier1Cues bool                // default false per DF-1 (two parallel lanes: Threads + Raw)
}

func (c NavConfig) normalized() NavConfig {
	if c.MaxMemoryBytes <= 0 {
		c.MaxMemoryBytes = 128 << 20 // 128 MiB default Engine-bounded research cap
	}
	if c.PageReadLimitBytes <= 0 {
		c.PageReadLimitBytes = DefaultBoundedReadBytes
	}
	if c.TopK <= 0 {
		c.TopK = 8
	}
	if c.UbiquityCap <= 0 || c.UbiquityCap >= 1 {
		c.UbiquityCap = 0.20
	}
	return c
}

type indexGeneration struct {
	epoch          uint64
	degraded       bool
	degradedReason string
	estimatedBytes int64
	rawIndex       *sessionlog.Index
	// partner[i] is the index in rawIndex.Units of unit i's partner (call <-> result), -1 if none.
	// Partner heads are computed dynamically from authoritative current reads at delivery time
	// (P5-MEM-02), never served from a build-time text cache.
	partner         []int32
	backingSessions map[string]*corpus.Session
	threads         []threadctx.Thread
	cues            []DiagnosticCueEntry
	fenced          map[string]bool
	ancestors       map[string][]string // session -> sorted unique transitive provenance sessions (incl. self)
	now             time.Time
}

// NavIndex is a concurrency-safe, race-free on-demand in-memory L1 index (CE-13, Astra P4-03).
// Generations are published strictly monotonically via CAS (delayed older epochs are rejected), and
// Navigate reads authoritative current content at delivery time rather than stale index snapshots.
type NavIndex struct {
	cfg NavConfig
	gen atomic.Pointer[indexGeneration]
}

// NewNavIndex builds an immutable initial generation respecting MaxMemoryBytes and fences.
func NewNavIndex(cfg NavConfig, sessions []*corpus.Session, cues []DiagnosticCueEntry, fenced map[string]bool, epoch uint64) *NavIndex {
	n := &NavIndex{cfg: cfg.normalized()}
	n.Rebuild(sessions, cues, fenced, epoch)
	return n
}

// Rebuild builds and publishes a new immutable generation strictly monotonically by fence epoch
// (Astra P4-03 generation_monotone). A delayed rebuild carrying epoch <= current.epoch is rejected
// via atomic CompareAndSwap so published generations can never regress.
func (n *NavIndex) Rebuild(sessions []*corpus.Session, cues []DiagnosticCueEntry, fenced map[string]bool, epoch uint64) {
	n.RebuildWithDerived(sessions, cues, fenced, n.cfg.DerivedFrom, epoch)
}

// RebuildWithDerived builds and publishes a new immutable generation strictly monotonically by
// fence epoch while enforcing transitive derived_origins + episode-note provenance fences (P6-ID10-01).
func (n *NavIndex) RebuildWithDerived(sessions []*corpus.Session, cues []DiagnosticCueEntry, fenced map[string]bool, derivedFrom map[string][]string, epoch uint64) {
	if cur := n.gen.Load(); cur != nil && epoch <= cur.epoch {
		return
	}
	// Merge explicit derivedFrom, config DerivedFrom, and any corpus.Session.ProvenanceSources
	// (e.g. from EpisodeNoteToCorpusSession so synthetic "note_*" IDs NEVER bypass fences!).
	mergedDerived := make(map[string][]string, len(derivedFrom)+len(n.cfg.DerivedFrom)+len(sessions))
	addEdge := func(child, parent string) {
		if child == "" || parent == "" {
			return
		}
		if !slices.Contains(mergedDerived[child], parent) {
			mergedDerived[child] = append(mergedDerived[child], parent)
		}
	}
	for child, parents := range n.cfg.DerivedFrom {
		for _, p := range parents {
			addEdge(child, p)
		}
	}
	for child, parents := range derivedFrom {
		for _, p := range parents {
			addEdge(child, p)
		}
	}
	for _, s := range sessions {
		if s == nil {
			continue
		}
		for _, src := range s.ProvenanceSources {
			addEdge(s.ID, src)
		}
	}

	// Compute transitive fenced session set (P6-ID10-01: fencing S_src transitively blocks S_cons and note_*!).
	fencedCopy := computeTransitiveFencedSessions(fenced, mergedDerived)

	// Precompute sorted transitive ancestor provenance set for every indexed session so liveAuthorized
	// checks ALL ancestors at Navigate time (even for revocations occurring after Rebuild).
	ancestors := make(map[string][]string, len(sessions))
	computeAncestors := func(sid string) []string {
		seen := map[string]bool{sid: true}
		q := []string{sid}
		for head := 0; head < len(q); head++ {
			for _, p := range mergedDerived[q[head]] {
				if p != "" && !seen[p] {
					seen[p] = true
					q = append(q, p)
				}
			}
		}
		slices.Sort(q)
		return q
	}

	backing := make(map[string]*corpus.Session, len(sessions))
	var units []sessionlog.Unit
	var threads []threadctx.Thread
	var estBytes int64
	var newest time.Time
	degraded := false
	degradedReason := ""

	for _, s := range sessions {
		if s == nil || fencedCopy[s.ID] {
			continue
		}
		anc := computeAncestors(s.ID)
		blocked := false
		for _, a := range anc {
			if fencedCopy[a] {
				blocked = true
				break
			}
		}
		if blocked {
			continue
		}
		ancestors[s.ID] = anc
		backing[s.ID] = s
		threads = append(threads, s.Thread)
		if s.Thread.UpdatedAt.After(newest) {
			newest = s.Thread.UpdatedAt
		}
		if !degraded {
			u := sessionlog.Extract(s.ID, s.Msgs, s.Seqs, sessionlog.GranularityMessage)
			for _, item := range u {
				// Approximate Go in-memory overhead: text + postings (~4x text bytes).
				estBytes += int64(len(item.Text))*4 + 128
			}
			if estBytes > n.cfg.MaxMemoryBytes {
				degraded = true
				degradedReason = fmt.Sprintf("estimated index bytes %d exceed MaxMemoryBytes %d", estBytes, n.cfg.MaxMemoryBytes)
				units = nil
			} else {
				units = append(units, u...)
			}
		}
	}

	var filteredCues []DiagnosticCueEntry
	if n.cfg.EnableDeprecatedTier1Cues {
		for _, c := range cues {
			blocked := false
			for _, sid := range c.SourceSessionIDs {
				if fencedCopy[sid] {
					blocked = true
					break
				}
			}
			if !blocked {
				filteredCues = append(filteredCues, c)
			}
		}
	}

	var rawIdx *sessionlog.Index
	var partner []int32
	if !degraded {
		rawIdx = sessionlog.Build(units, sessionlog.TokensCode, sessionlog.DefaultBM25)
		partner = pairExchanges(units)
	}
	if newest.IsZero() {
		newest = time.Now().UTC()
	}
	next := &indexGeneration{
		epoch:           epoch,
		degraded:        degraded,
		degradedReason:  degradedReason,
		estimatedBytes:  estBytes,
		rawIndex:        rawIdx,
		partner:         partner,
		backingSessions: backing,
		threads:         threads,
		cues:            filteredCues,
		fenced:          fencedCopy,
		ancestors:       ancestors,
		now:             newest.Add(24 * time.Hour),
	}
	for {
		cur := n.gen.Load()
		if cur != nil && epoch <= cur.epoch {
			return
		}
		if n.gen.CompareAndSwap(cur, next) {
			return
		}
	}
}

// pairExchanges links every call unit to its result unit and back within one session.
// Absorbed from review/cognitive-eca-opus-76845f9@2bf3d25c & f7af94ba (OPUS-ECA-23/34):
// fails closed when two calls with the same (session, callID) are simultaneously open (CE-06).
func pairExchanges(units []sessionlog.Unit) []int32 {
	type key struct{ session, call string }
	type openCalls struct {
		last      int32
		n         int
		ambiguous bool
	}
	partner := make([]int32, len(units))
	open := map[key]*openCalls{}
	for i, u := range units {
		partner[i] = -1
		if u.CallID == "" {
			continue
		}
		k := key{u.SessionID, u.CallID}
		o := open[k]
		switch u.Kind {
		case sessionlog.KindCall:
			if o == nil {
				o = &openCalls{}
				open[k] = o
			}
			o.ambiguous = o.ambiguous || o.n > 0
			o.last, o.n = int32(i), o.n+1
		case sessionlog.KindResult:
			if o == nil {
				continue
			}
			if !o.ambiguous {
				partner[i], partner[o.last] = o.last, int32(i)
			}
			if o.n--; o.n == 0 {
				delete(open, k)
			}
		}
	}
	return partner
}

// identifyingArgs name what a call acts on (OPUS-ECA-35/39/40).
var identifyingArgs = map[string]bool{
	"path": true, "file": true, "file_path": true, "filename": true, "cmd": true, "command": true,
}

// executionContextArgs name compact runtime execution parameters whose omission can hide why a
// long command timed out or ran asynchronously (Phase 5 §5 hardening for OPUS-ECA-40).
var executionContextArgs = map[string]bool{
	"timeout_sec": true, "timeout": true, "timeout_ms": true, "mode": true, "cwd": true, "workdir": true,
}

const (
	shortArgBytes       = PartnerReadBytes / 4 // 128 B
	shortExecContextCap = 64                   // max bytes for a single execution-context line
	maxRank1ExecKeys    = 3                    // cap top-level Rank-1 exec context lines (P5-MEM-07)
)

// callHeadText renders the bounded partner head of a tool call.
// Absorbs OPUS-ECA-35/39/40 and fixes P5-MEM-07:
//   - Rank 0: short identifying arguments (path, file, cmd, command <= 128 B)
//   - Rank 1: top-level short execution-context arguments (timeout_sec, mode, cwd <= 64 B,
//     capped at maxRank1ExecKeys distinct keys) — guarantees top-level timeout_sec/mode survive
//     while preventing nested arrays of timeout/mode from crowding out Rank-2 cmd.
//   - Rank 2: long identifying arguments (>128 B)
//   - Rank 3: short other arguments (<=128 B, including nested timeout/mode)
//   - Rank 4: long other arguments (>128 B)
//
// RenderCallHeadBounded renders a bounded partner tool-call head preserving top-level execution
// context keys (timeout_sec/mode/cwd) and target paths within limit bytes (OPUS-ECA-39/40, P5-MEM-07).
func RenderCallHeadBounded(tool string, args json.RawMessage, limit int) (string, bool) {
	return callHeadTextBounded(tool, args, limit)
}

func callHeadText(tool string, args json.RawMessage) (head string, ok bool) {
	return callHeadTextBounded(tool, args, PartnerReadBytes)
}

func callHeadTextBounded(tool string, args json.RawMessage, limit int) (head string, ok bool) {
	if limit <= 0 {
		return "", false
	}
	if t := bytes.TrimSpace(args); len(t) == 0 || t[0] != '{' {
		return "", false
	}
	type piece struct {
		rank int
		text string
	}
	var pieces []piece
	rank1Count := 0
	seenRank1Key := map[string]bool{}
	if !sessionlog.ArgsLinesWithDepth(args, func(key, line string, topLevel bool) {
		if line == "" {
			return
		}
		var rank int
		switch {
		case identifyingArgs[key] && len(line) <= shortArgBytes:
			rank = 0
		case topLevel && executionContextArgs[key] && len(line) <= shortExecContextCap && !seenRank1Key[key] && rank1Count < maxRank1ExecKeys:
			rank = 1
			seenRank1Key[key] = true
			rank1Count++
		case identifyingArgs[key]:
			rank = 2
		case len(line) <= shortArgBytes:
			rank = 3
		default:
			rank = 4
		}
		pieces = append(pieces, piece{rank, line})
	}) {
		return "", false
	}
	slices.SortStableFunc(pieces, func(a, b piece) int { return cmp.Compare(a.rank, b.rank) })
	var b strings.Builder
	b.WriteString(tool)
	b.WriteByte(' ')
	for i, p := range pieces {
		if b.Len() >= limit {
			break
		}
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(p.text)
	}
	return cutUTF8Head(b.String(), limit), true
}

// Epoch returns the currently published monotonic fence epoch.
func (n *NavIndex) Epoch() uint64 {
	if g := n.gen.Load(); g != nil {
		return g.epoch
	}
	return 0
}

// LocatedEvidence is one end-to-end L1 retrieval item after Authorization and Bounded Read (CE-03).
type LocatedEvidence struct {
	Tier             string // "thread" | "raw" (legacy "cue" disabled by default per DF-1)
	SessionID        string
	SourceSessionIDs []string
	ExactLocator     string
	SeqRange         string
	Score            float64
	ExcessInfoNats   float64
	CovAll           float64
	MatchedTerms     []string
	Authorized       bool
	FullTextBytes    int
	ShownText        string // bounded by PageReadLimitBytes (e.g. 4 KiB)
	Truncated        bool
	OmittedBytes     int
	CenteredAroundAt int    // byte offset where first matched window started
	FragmentCount    int    // number of disjoint projected fragments (>=1)
	PartnerLocator   string // exact locator of call<->result partner (OPUS-ECA-23)
	PartnerText      string // bounded head (<= PartnerReadBytes) of partner
}

// NavResult captures the full two-lane L1 retrieval trace (Threads + Raw).
type NavResult struct {
	Query               string
	Epoch               uint64
	Degraded            bool
	DegradedReason      string
	UnmatchedQueryTerms []string
	Cues                []LocatedEvidence // empty by default per DF-1
	Threads             []LocatedEvidence
	Raw                 []LocatedEvidence
	TotalShownBytes     int
}

// ExcessInfo computes excess matched self-information * sqrt(excess_coverage) in nats.
func ExcessInfo(ix *sessionlog.Index, query string, hit sessionlog.UnitHit, rhoCeil float64) (info float64, covAll float64, unmatched []string) {
	terms, df, idfs := ix.TermIDF(query)
	if len(terms) == 0 {
		return 0, 0, nil
	}
	lambda := math.Log(1.0 + (1.0-rhoCeil)/rhoCeil)
	exByTerm := make(map[string]float64, len(terms))
	idfByTerm := make(map[string]float64, len(terms))
	totalEx, totalIDF := 0.0, 0.0
	for i, t := range terms {
		idfByTerm[t] = idfs[i]
		totalIDF += idfs[i]
		ex := math.Max(0, idfs[i]-lambda)
		exByTerm[t] = ex
		totalEx += ex
		if df[i] == 0 {
			unmatched = append(unmatched, t)
		}
	}
	matchedEx, matchedIDF := 0.0, 0.0
	for _, m := range hit.Matched {
		matchedEx += exByTerm[m]
		matchedIDF += idfByTerm[m]
	}
	if totalIDF > 0 {
		covAll = matchedIDF / totalIDF
	}
	if totalEx > 0 {
		info = matchedEx * math.Sqrt(matchedEx/totalEx)
	}
	return info, covAll, unmatched
}

// cutUTF8Head returns the longest valid UTF-8 prefix of s whose byte length is <= maxBytes.
// Unlike strings.ToValidUTF8(s[:maxBytes], ""), it never splits a valid rune and guarantees
// exact byte accounting len(s) == len(shown) + omitted (Astra P4-02 head_byte_accounting).
func cutUTF8Head(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}

// cutUTF8Span returns the UTF-8-aligned substring within [start, end) without splitting runes.
func cutUTF8Span(s string, start, end int) string {
	if start < 0 {
		start = 0
	}
	if end > len(s) {
		end = len(s)
	}
	if start >= end {
		return ""
	}
	for start < end && !utf8.RuneStart(s[start]) {
		start++
	}
	for end > start && end < len(s) && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[start:end]
}

// ProjectBoundedRead projects text into at most maxBytes of valid UTF-8.
// Delegates to ProjectBoundedReadDetailed so byte accounting excludes separator bytes (P5-MEM-05).
func ProjectBoundedRead(text string, matchedTerms []string, maxBytes int, centered bool) (shown string, truncated bool, omitted int, startOffset int) {
	shown, truncated, omitted, startOffset, _ = ProjectBoundedReadDetailed(text, matchedTerms, maxBytes, centered)
	return shown, truncated, omitted, startOffset
}

// ProjectBoundedReadDetailed projects text into at most maxBytes of valid UTF-8 and returns exact
// source byte accounting (omitted = len(text) - shownSourceBytes, excluding "\n...\n" separator bytes)
// and exact structural fragCount (immune to literal "\n...\n" in source text; fixes P5-MEM-05).
func ProjectBoundedReadDetailed(text string, matchedTerms []string, maxBytes int, centered bool) (shown string, truncated bool, omitted int, startOffset int, fragCount int) {
	if maxBytes <= 0 {
		return "", len(text) > 0, len(text), 0, 0
	}
	if len(text) <= maxBytes {
		return text, false, 0, 0, 1
	}
	if !centered || len(matchedTerms) == 0 {
		head := cutUTF8Head(text, maxBytes)
		return head, true, len(text) - len(head), 0, 1
	}
	anchors := locateTermAnchors(text, matchedTerms)
	if len(anchors) == 0 {
		head := cutUTF8Head(text, maxBytes)
		return head, true, len(text) - len(head), 0, 1
	}

	// Select up to 3 well-separated anchors (preserving rarest-first priority order).
	const maxFrags = 3
	const sep = "\n...\n"
	var chosen []int
	for _, pos := range anchors {
		far := true
		for _, prev := range chosen {
			diff := pos - prev
			if diff < 0 {
				diff = -diff
			}
			if diff < maxBytes/2 {
				far = false
				break
			}
		}
		if far {
			chosen = append(chosen, pos)
			if len(chosen) == maxFrags {
				break
			}
		}
	}

	// Single window when one anchor covers all matched terms or budget is too tight to split.
	if len(chosen) <= 1 || maxBytes < 256 {
		pos := anchors[0]
		start := pos - maxBytes/3
		if start < 0 {
			start = 0
		}
		if start+maxBytes > len(text) {
			start = max(0, len(text)-maxBytes)
		}
		// L1-AUD-03: align start to a valid UTF-8 rune start so CenteredAroundAt always matches ShownText[0].
		for start < len(text) && !utf8.RuneStart(text[start]) {
			start++
		}
		slice := cutUTF8Span(text, start, min(len(text), start+maxBytes))
		return slice, true, len(text) - len(slice), start, 1
	}

	// Multi-fragment projection (DF-1 / P5-MEM-05): build non-overlapping spans in document order,
	// merge contiguous spans (so separator never claims a non-existent omission), enforce strict
	// <= maxBytes total output, and count exact source bytes excluding separators.
	slices.Sort(chosen)
	avail := maxBytes - len(sep)*(len(chosen)-1)
	perFrag := avail / len(chosen)
	type span struct{ s, e int }
	var spans []span
	prevEnd := 0
	for _, pos := range chosen {
		s := pos - perFrag/3
		if s < prevEnd {
			s = prevEnd
		}
		e := min(len(text), s+perFrag)
		if e-s < perFrag && s > prevEnd {
			s = max(prevEnd, e-perFrag)
		}
		// Align boundaries to valid UTF-8 runes.
		for s < e && !utf8.RuneStart(text[s]) {
			s++
		}
		for e > s && e < len(text) && !utf8.RuneStart(text[e]) {
			e--
		}
		if s >= e {
			continue
		}
		if len(spans) > 0 && s <= spans[len(spans)-1].e {
			if e > spans[len(spans)-1].e {
				spans[len(spans)-1].e = e
			}
		} else {
			spans = append(spans, span{s: s, e: e})
		}
		prevEnd = e
	}
	if len(spans) == 0 {
		head := cutUTF8Head(text, maxBytes)
		return head, true, len(text) - len(head), 0, 1
	}

	var b strings.Builder
	shownSrcBytes := 0
	emitted := 0
	for _, sp := range spans {
		frag := text[sp.s:sp.e]
		needSep := emitted > 0
		extra := len(frag)
		if needSep {
			extra += len(sep)
		}
		if b.Len()+extra > maxBytes {
			rem := maxBytes - b.Len()
			if needSep {
				rem -= len(sep)
			}
			if rem <= 0 {
				break
			}
			frag = cutUTF8Head(frag, rem)
			if len(frag) == 0 {
				break
			}
		}
		if needSep {
			b.WriteString(sep)
		}
		b.WriteString(frag)
		shownSrcBytes += len(frag)
		emitted++
	}
	out := b.String()
	return out, true, len(text) - shownSrcBytes, spans[0].s, emitted
}

// rarestFirst orders a hit's matched terms by document frequency in the raw index, rarest first
// (ties: longer term first). Absorbed from review/cognitive-eca-opus-76845f9@121173ca.
func rarestFirst(matched []string, df map[string]int) []string {
	out := slices.Clone(matched)
	slices.SortStableFunc(out, func(a, b string) int {
		if c := cmp.Compare(df[a], df[b]); c != 0 {
			return c
		}
		return cmp.Compare(len(b), len(a))
	})
	return out
}

// locateTermAnchors returns the first byte offset in text for each term in priority order:
// first using sessionlog.StreamSpans (exact index-tokenizer boundary, OPUS-ECA-33; maps "#h:" hex
// aliases to their exact 7-hex offset in text), then falling back to rune-mapped foldIndex
// (OPUS-ECA-02 / Astra P4-02).
func locateTermAnchors(text string, terms []string) []int {
	lower := make([]string, len(terms))
	at := make([]int, len(terms))
	for i, t := range terms {
		lower[i], at[i] = strings.ToLower(t), -1
	}
	sessionlog.StreamSpans(text, sessionlog.TokensCode, func(tok string, start, _ int) {
		for i, t := range lower {
			if tok == t && (at[i] < 0 || start < at[i]) {
				at[i] = start
			}
		}
	})
	var out []int
	for i, t := range lower {
		p := at[i]
		if p < 0 {
			// Also handle "#h:<hex>" queries passed directly without tokenizer match.
			rawTerm := strings.TrimPrefix(t, "#h:")
			p = foldIndex(text, rawTerm)
		}
		if p >= 0 {
			out = append(out, p)
		}
	}
	return out
}

// foldIndex returns the byte offset IN text of the first occurrence of lowerTerm under
// unicode.ToLower, mapping rune-by-rune so length-changing case folds (e.g. U+212A K 3B -> 'k' 1B)
// never corrupt the original byte coordinate (OPUS-ECA-02 / Astra P4-02).
func foldIndex(text, lowerTerm string) int {
	if lowerTerm == "" {
		return -1
	}
	ascii := true
	for i := range len(text) {
		if text[i] >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	if ascii {
		return strings.Index(strings.ToLower(text), lowerTerm)
	}
	folded := make([]byte, 0, len(text))
	origin := make([]int, 0, len(text))
	for i, r := range text {
		n := len(folded)
		folded = utf8.AppendRune(folded, unicode.ToLower(r))
		for range len(folded) - n {
			origin = append(origin, i)
		}
	}
	p := strings.Index(string(folded), lowerTerm)
	if p < 0 {
		return -1
	}
	return origin[p]
}

// rankRenderedCallHeadBounded preserves ranked call-head ordering (OPUS-ECA-35/39/40, L1-AUD-02)
// on SourceReader-returned tool calls, supporting both "<tool> <json>" and "<tool> key: val\n..." forms.
func rankRenderedCallHeadBounded(pAuth string, limit int) string {
	if limit <= 0 || len(pAuth) <= limit {
		return cutUTF8Head(pAuth, limit)
	}
	sp := strings.IndexByte(pAuth, ' ')
	if sp <= 0 || sp+1 >= len(pAuth) {
		return cutUTF8Head(pAuth, limit)
	}
	tool := pAuth[:sp]
	rest := strings.TrimSpace(pAuth[sp+1:])
	if len(rest) > 0 && rest[0] == '{' {
		if h, ok := callHeadTextBounded(tool, json.RawMessage(rest), limit); ok {
			return h
		}
	}
	// Pre-rendered key: value lines (from sessionlog.ArgsText): apply Rank 0..4 ordering.
	lines := strings.Split(rest, "\n")
	if len(lines) <= 1 {
		return cutUTF8Head(pAuth, limit)
	}
	type piece struct {
		rank int
		text string
	}
	pieces := make([]piece, 0, len(lines))
	rank1Count := 0
	seenRank1 := map[string]bool{}
	for _, line := range lines {
		if line == "" {
			continue
		}
		key := ""
		if ci := strings.IndexByte(line, ':'); ci > 0 {
			key = strings.TrimSpace(line[:ci])
			if dot := strings.LastIndexByte(key, '.'); dot >= 0 {
				key = key[dot+1:]
			}
		}
		var rank int
		switch {
		case identifyingArgs[key] && len(line) <= shortArgBytes:
			rank = 0
		case executionContextArgs[key] && len(line) <= shortExecContextCap && !seenRank1[key] && rank1Count < maxRank1ExecKeys:
			rank = 1
			seenRank1[key] = true
			rank1Count++
		case identifyingArgs[key]:
			rank = 2
		case len(line) <= shortArgBytes:
			rank = 3
		default:
			rank = 4
		}
		pieces = append(pieces, piece{rank, line})
	}
	slices.SortStableFunc(pieces, func(a, b piece) int { return cmp.Compare(a.rank, b.rank) })
	var b strings.Builder
	b.WriteString(tool)
	b.WriteByte(' ')
	for i, p := range pieces {
		if b.Len() >= limit {
			break
		}
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(p.text)
	}
	return cutUTF8Head(b.String(), limit)
}

// readAuthoritativeText resolves a candidate unit's current authoritative text from the backing
// store/session at delivery time rather than slicing cached index text (Astra P4-03, L1-AUD-01/02).
func (n *NavIndex) readAuthoritativeText(g *indexGeneration, u sessionlog.Unit) (string, bool) {
	if n.cfg.SourceReader != nil {
		if txt, ok := n.cfg.SourceReader(u.SessionID, u.FirstSeq, u.Ordinal, u.CallID, u.Kind); ok {
			return txt, true
		}
		return "", false
	}
	sess := g.backingSessions[u.SessionID]
	if sess == nil {
		return "", false
	}
	for i, seq := range sess.Seqs {
		if seq != u.FirstSeq || i >= len(sess.Msgs) {
			continue
		}
		m := sess.Msgs[i]
		if m.Origin == OriginCognitiveHint {
			return "", false
		}
		switch u.Kind {
		case sessionlog.KindUser:
			if m.Role == "user" {
				return m.Content, true
			}
		case sessionlog.KindAssistant:
			if m.Role == "assistant" {
				return m.Content, true
			}
		case sessionlog.KindCall:
			if m.Role == "assistant" {
				// P5-MEM-03 & L1-AUD-01(b): when Ordinal > 0, strictly fail closed on OOB or CallID
				// mismatch — NEVER fall through to a sibling call or build-time cache!
				if u.Ordinal > 0 {
					if u.Ordinal <= len(m.ToolCalls) {
						tc := m.ToolCalls[u.Ordinal-1]
						if u.CallID == "" || tc.ID == u.CallID {
							return tc.Name + " " + sessionlog.ArgsText(tc.Arguments), true
						}
					}
					return "", false
				}
				for _, tc := range m.ToolCalls {
					if tc.ID == u.CallID {
						return tc.Name + " " + sessionlog.ArgsText(tc.Arguments), true
					}
				}
				return "", false
			}
		case sessionlog.KindResult:
			if m.Role == "tool" && (u.CallID == "" || m.ToolCallID == u.CallID) {
				return sessionlog.ResultText(m.Content), true
			}
		}
	}
	// L1-AUD-01(a): row or call deleted after indexing -> fail closed, NEVER return cached u.Text!
	return "", false
}

// readAuthoritativePartnerText resolves the partner's bounded head strictly from the live
// authoritative source (P5-MEM-02, L1-AUD-01/02): NEVER serves build-time cached text or stale unit
// text when SourceReader refuses/redacts or when the backing row was deleted, and preserves ranked
// callHeadText ordering on BOTH SourceReader and backingSessions paths.
func (n *NavIndex) readAuthoritativePartnerText(g *indexGeneration, pu sessionlog.Unit, maxPartner int) (string, bool) {
	if maxPartner <= 0 {
		return "", false
	}
	if n.cfg.SourceReader != nil {
		pAuth, ok := n.cfg.SourceReader(pu.SessionID, pu.FirstSeq, pu.Ordinal, pu.CallID, pu.Kind)
		if !ok {
			return "", false
		}
		if pu.Kind == sessionlog.KindCall && len(pAuth) > maxPartner {
			return rankRenderedCallHeadBounded(pAuth, maxPartner), true
		}
		return cutUTF8Head(pAuth, maxPartner), true
	}
	if pu.Kind == sessionlog.KindCall {
		sess := g.backingSessions[pu.SessionID]
		if sess == nil {
			return "", false
		}
		for i, seq := range sess.Seqs {
			if seq != pu.FirstSeq || i >= len(sess.Msgs) {
				continue
			}
			m := sess.Msgs[i]
			if m.Origin == OriginCognitiveHint || m.Role != "assistant" {
				return "", false
			}
			var tc *protocol.ToolCall
			if pu.Ordinal > 0 {
				// L1-AUD-01(b): strict Ordinal match, zero sibling fallthrough.
				if pu.Ordinal <= len(m.ToolCalls) {
					cand := m.ToolCalls[pu.Ordinal-1]
					if pu.CallID == "" || cand.ID == pu.CallID {
						tc = &cand
					}
				}
				if tc == nil {
					return "", false
				}
			} else {
				for idx := range m.ToolCalls {
					if m.ToolCalls[idx].ID == pu.CallID {
						tc = &m.ToolCalls[idx]
						break
					}
				}
			}
			if tc != nil {
				full := tc.Name + " " + sessionlog.ArgsText(tc.Arguments)
				if len(full) > maxPartner {
					if h, ok := callHeadTextBounded(tc.Name, tc.Arguments, maxPartner); ok {
						return h, true
					}
				}
				return cutUTF8Head(full, maxPartner), true
			}
			return "", false
		}
		// L1-AUD-01(a): partner call row deleted -> fail closed, NEVER fall back to pu.Text!
		return "", false
	}
	pAuth, ok := n.readAuthoritativeText(g, pu)
	if !ok {
		return "", false
	}
	return cutUTF8Head(pAuth, maxPartner), true
}

// Navigate executes the L1 pipeline: Query -> Locate -> Authorize -> Authoritative Read -> Bounded Project.
// Per DF-1, returns two parallel lists: Threads (overview) and Raw (exact evidence + partner head).
func (n *NavIndex) Navigate(ctx context.Context, query string, liveAuthorized func(sessionID string) bool) (NavResult, error) {
	if err := ctx.Err(); err != nil {
		return NavResult{}, err
	}
	g := n.gen.Load()
	res := NavResult{
		Query:          query,
		Epoch:          g.epoch,
		Degraded:       g.degraded,
		DegradedReason: g.degradedReason,
	}
	qToks := sessionlog.Distinct(query, sessionlog.TokensCode)

	// Optional deprecated Tier 1 cues (OFF by default per DF-1).
	if n.cfg.EnableDeprecatedTier1Cues && len(g.cues) > 0 {
		qSet := make(map[string]bool, len(qToks))
		for _, t := range qToks {
			qSet[t] = true
		}
		type scoredCue struct {
			cue   DiagnosticCueEntry
			score float64
			match []string
		}
		var scs []scoredCue
		for _, cue := range g.cues {
			allAuth := len(cue.SourceSessionIDs) > 0
			for _, sid := range cue.SourceSessionIDs {
				if g.fenced[sid] || (liveAuthorized != nil && !liveAuthorized(sid)) {
					allAuth = false
					break
				}
			}
			if !allAuth {
				continue
			}
			toks := sessionlog.Distinct(cue.SymptomKey+" "+cue.WhenToRead, sessionlog.TokensCode)
			var matched []string
			for _, t := range toks {
				if qSet[t] {
					matched = append(matched, t)
				}
			}
			if len(matched) > 0 {
				scs = append(scs, scoredCue{cue: cue, score: float64(len(matched)), match: matched})
			}
		}
		sort.SliceStable(scs, func(a, b int) bool { return scs[a].score > scs[b].score })
		for i := 0; i < len(scs) && i < 3; i++ {
			c := scs[i].cue
			body := fmt.Sprintf("[cue %s] %s | probe: %s", c.SchemaID, c.WhenToRead, c.ProbeHint)
			shown, trunc, omit, off := ProjectBoundedRead(body, scs[i].match, n.cfg.PageReadLimitBytes, false)
			res.Cues = append(res.Cues, LocatedEvidence{
				Tier:             "cue",
				SessionID:        c.SourceSessionIDs[0],
				SourceSessionIDs: slices.Clone(c.SourceSessionIDs),
				ExactLocator:     "schema:" + c.SchemaID,
				Score:            scs[i].score,
				MatchedTerms:     scs[i].match,
				Authorized:       true,
				FullTextBytes:    len(body),
				ShownText:        shown,
				Truncated:        trunc,
				OmittedBytes:     omit,
				CenteredAroundAt: off,
				FragmentCount:    1,
			})
			res.TotalShownBytes += len(shown)
		}
	}

	// Helper checking ALL transitive provenance ancestors of sid against both generation fences
	// and liveAuthorized (P6-ID10-01: blocks echo-laundering & synthetic episode-note bypasses!).
	sessionAncestors := func(sid string) []string {
		if anc := g.ancestors[sid]; len(anc) > 0 {
			return anc
		}
		return []string{sid}
	}
	sessionAllowed := func(sid string) bool {
		for _, anc := range sessionAncestors(sid) {
			if g.fenced[anc] || (liveAuthorized != nil && !liveAuthorized(anc)) {
				return false
			}
		}
		return true
	}

	// Lane 1: Thread Overview (curated goal/notes/final via existing threadctx.Recall).
	tHits := threadctx.Recall(query, g.threads, g.now, n.cfg.TopK)
	for rank, th := range tHits {
		if !sessionAllowed(th.ID) {
			continue
		}
		body := th.Title + "\n" + th.Snippet
		shown, trunc, omit, off := ProjectBoundedRead(body, qToks, n.cfg.PageReadLimitBytes, false)
		res.Threads = append(res.Threads, LocatedEvidence{
			Tier:             "thread",
			SessionID:        th.ID,
			SourceSessionIDs: slices.Clone(sessionAncestors(th.ID)),
			ExactLocator:     "thread:" + th.ID,
			Score:            1.0 / float64(rank+1),
			Authorized:       true,
			FullTextBytes:    len(body),
			ShownText:        shown,
			Truncated:        trunc,
			OmittedBytes:     omit,
			CenteredAroundAt: off,
			FragmentCount:    1,
		})
		res.TotalShownBytes += len(shown)
	}

	// Lane 2: Raw Evidence in ONE single unified IDF space (SearchDamped, fixing P5-MEM-01 /
	// OPUS-ECA-20), authoritative delivery read for BOTH primary unit and partner (P5-MEM-02/03),
	// exact multi-fragment byte & count accounting (P5-MEM-05), and unconditional per-item budget
	// reservation including partner (P5-MEM-06).
	if !g.degraded && g.rawIndex != nil {
		terms, df, _ := g.rawIndex.TermIDF(query)
		dfOf := make(map[string]int, len(terms))
		for i, t := range terms {
			dfOf[t] = df[i]
			if df[i] == 0 {
				res.UnmatchedQueryTerms = append(res.UnmatchedQueryTerms, t)
			}
		}

		candidates := g.rawIndex.SearchDamped(query, n.cfg.TopK*4)

		seenLoc := map[string]bool{}
		for _, uh := range candidates {
			u := g.rawIndex.Units[uh.Unit]
			if !sessionAllowed(u.SessionID) {
				continue
			}
			exLoc := u.ExactLocator()
			if seenLoc[exLoc] {
				continue
			}
			seenLoc[exLoc] = true
			authText, ok := n.readAuthoritativeText(g, u)
			if !ok {
				continue
			}
			info, covAll, _ := ExcessInfo(g.rawIndex, query, uh, n.cfg.UbiquityCap)

			// Reserve partner budget unconditionally inside PageReadLimitBytes (P5-MEM-06) and read
			// partner strictly from the authoritative store (P5-MEM-02).
			maxPartner := min(PartnerReadBytes, n.cfg.PageReadLimitBytes/3)
			if n.cfg.PageReadLimitBytes < 64 {
				maxPartner = 0
			}
			var partnerLoc, partnerTxt string
			if p := g.partner[uh.Unit]; p >= 0 {
				pu := g.rawIndex.Units[p]
				if pTxt, ok := n.readAuthoritativePartnerText(g, pu, maxPartner); ok {
					partnerLoc = pu.ExactLocator()
					partnerTxt = pTxt
				}
			}
			bodyBudget := max(0, n.cfg.PageReadLimitBytes-len(partnerTxt))

			shown, trunc, omit, off, fragCount := ProjectBoundedReadDetailed(authText, rarestFirst(uh.Matched, dfOf), bodyBudget, n.cfg.CenteredWindow)
			ev := LocatedEvidence{
				Tier:             "raw",
				SessionID:        u.SessionID,
				SourceSessionIDs: slices.Clone(sessionAncestors(u.SessionID)),
				ExactLocator:     exLoc,
				SeqRange:         u.Locator(),
				Score:            uh.Score,
				ExcessInfoNats:   info,
				CovAll:           covAll,
				MatchedTerms:     uh.Matched,
				Authorized:       true,
				FullTextBytes:    len(authText),
				ShownText:        shown,
				Truncated:        trunc,
				OmittedBytes:     omit,
				CenteredAroundAt: off,
				FragmentCount:    fragCount,
				PartnerLocator:   partnerLoc,
				PartnerText:      partnerTxt,
			}
			res.Raw = append(res.Raw, ev)
			res.TotalShownBytes += len(shown) + len(partnerTxt)
			if len(res.Raw) >= n.cfg.TopK {
				break
			}
		}
	}
	return res, nil
}

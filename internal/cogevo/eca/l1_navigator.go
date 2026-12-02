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
// Session Store (or test backing store) at delivery time (Astra P4-03 source_revision).
type AuthoritativeUnitReader func(sessionID string, seq int64, callID string, kind sessionlog.Kind) (text string, ok bool)

// NavConfig bounds the on-demand in-memory L1 index and bounded read viewport.
type NavConfig struct {
	MaxMemoryBytes            int64
	PageReadLimitBytes        int
	CenteredWindow            bool
	TopK                      int
	UbiquityCap               float64 // rho_ceil for ExcessInfoScore (default 0.20)
	SourceReader              AuthoritativeUnitReader
	EnableDeprecatedTier1Cues bool // default false per DF-1 (two parallel lanes: Threads + Raw)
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
	passageIndex   *sessionlog.Index
	passageParent  []int
	// partner[i] is the index in rawIndex.Units of unit i's partner (call <-> result), -1 if none.
	partner []int32
	// callHead holds the ranked partner head of call units longer than PartnerReadBytes.
	callHead        map[int32]string
	backingSessions map[string]*corpus.Session
	threads         []threadctx.Thread
	cues            []DiagnosticCueEntry
	fenced          map[string]bool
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
	if cur := n.gen.Load(); cur != nil && epoch <= cur.epoch {
		return
	}
	fencedCopy := make(map[string]bool, len(fenced))
	for k, v := range fenced {
		if v {
			fencedCopy[k] = true
		}
	}
	backing := make(map[string]*corpus.Session, len(sessions))
	var units []sessionlog.Unit
	callHead := map[int32]string{}
	var threads []threadctx.Thread
	var estBytes int64
	var newest time.Time
	degraded := false
	degradedReason := ""

	for _, s := range sessions {
		if s == nil || fencedCopy[s.ID] {
			continue
		}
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
				units, callHead = nil, nil
			} else {
				addCallHeads(callHead, len(units), u, s.Msgs)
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
	var passageIdx *sessionlog.Index
	var passageParent []int
	var partner []int32
	if !degraded {
		rawIdx = sessionlog.Build(units, sessionlog.TokensCode, sessionlog.DefaultBM25)
		partner = pairExchanges(units)
		passageIdx, passageParent = buildPassageIndex(units)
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
		passageIndex:    passageIdx,
		passageParent:   passageParent,
		partner:         partner,
		callHead:        callHead,
		backingSessions: backing,
		threads:         threads,
		cues:            filteredCues,
		fenced:          fencedCopy,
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

// buildPassageIndex creates a unified passage-level BM25 space: short units (<= PassageChunkBytes)
// enter as a single passage and long units are split into overlapping PassageChunkBytes chunks
// (stride PassageStrideBytes). Scoring both in one IDF space prevents whole-document length
// normalization from burying long tool logs containing all query terms (DF-1 / OPUS-ECA-20).
func buildPassageIndex(units []sessionlog.Unit) (*sessionlog.Index, []int) {
	if len(units) == 0 {
		return nil, nil
	}
	var passages []sessionlog.Unit
	var parent []int
	for i, u := range units {
		if len(u.Text) <= PassageChunkBytes {
			passages = append(passages, u)
			parent = append(parent, i)
			continue
		}
		for start := 0; start < len(u.Text); start += PassageStrideBytes {
			end := min(len(u.Text), start+PassageChunkBytes)
			chunk := cutUTF8Span(u.Text, start, end)
			if strings.TrimSpace(chunk) == "" {
				continue
			}
			p := u
			p.Text = chunk
			passages = append(passages, p)
			parent = append(parent, i)
			if end >= len(u.Text) {
				break
			}
		}
	}
	if len(passages) == 0 {
		return nil, nil
	}
	return sessionlog.Build(passages, sessionlog.TokensCode, sessionlog.DefaultBM25), parent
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
	shortArgBytes        = PartnerReadBytes / 4 // 128 B
	shortExecContextCap  = 64                   // max bytes for a single execution-context line
)

func addCallHeads(heads map[int32]string, base int, units []sessionlog.Unit, msgs []protocol.Message) {
	j := 0
	for _, m := range msgs {
		if m.Origin == OriginCognitiveHint || m.Role != "assistant" {
			continue
		}
		for _, c := range m.ToolCalls {
			for j < len(units) && units[j].Kind != sessionlog.KindCall {
				j++
			}
			if j >= len(units) {
				return
			}
			if len(units[j].Text) > PartnerReadBytes {
				if h, ok := callHeadText(c.Name, c.Arguments); ok {
					heads[int32(base+j)] = h
				}
			}
			j++
		}
	}
}

// callHeadText renders the bounded partner head of a tool call at any JSON nesting depth.
// Absorbs OPUS-ECA-35/39/40 and hardens the OPUS-ECA-40 tradeoff (Phase 5 §5):
//   - Rank 0: short identifying arguments (path, file, cmd, command <= 128 B)
//   - Rank 1: short execution-context arguments (timeout_sec, mode, cwd <= 64 B) — guarantees long
//     bash commands (>512 B) never push out timeout_sec or mode: background
//   - Rank 2: long identifying arguments (>128 B) — still strictly ahead of non-identifying maps (env)
//   - Rank 3: short other arguments (<=128 B)
//   - Rank 4: long other arguments (>128 B)
func callHeadText(tool string, args json.RawMessage) (head string, ok bool) {
	if t := bytes.TrimSpace(args); len(t) == 0 || t[0] != '{' {
		return "", false
	}
	type piece struct {
		rank int
		text string
	}
	var pieces []piece
	if !sessionlog.ArgsLines(args, func(key, line string) {
		if line == "" {
			return
		}
		var rank int
		switch {
		case identifyingArgs[key] && len(line) <= shortArgBytes:
			rank = 0
		case executionContextArgs[key] && len(line) <= shortExecContextCap:
			rank = 1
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
		if b.Len() >= PartnerReadBytes {
			break
		}
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(p.text)
	}
	return cutUTF8Head(b.String(), PartnerReadBytes), true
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

// ProjectBoundedRead projects text into at most maxBytes of valid UTF-8:
//   - centered=false: exact UTF-8 head truncation with exact omitted = len(text) - len(shown) (P4-02).
//   - centered=true: anchors on the rarest matched terms using index-tokenizer spans (OPUS-ECA-01/28/33,
//     mapping "#h:" hex prefixes directly to their source byte span) with rune-mapped case-fold
//     fallback (OPUS-ECA-02 / P4-02). When multiple matched terms are separated by more than maxBytes,
//     projects up to 3 bounded fragments joined by "\n...\n" within maxBytes (DF-1).
func ProjectBoundedRead(text string, matchedTerms []string, maxBytes int, centered bool) (shown string, truncated bool, omitted int, startOffset int) {
	if maxBytes <= 0 {
		return "", len(text) > 0, len(text), 0
	}
	if len(text) <= maxBytes {
		return text, false, 0, 0
	}
	if !centered || len(matchedTerms) == 0 {
		head := cutUTF8Head(text, maxBytes)
		return head, true, len(text) - len(head), 0
	}
	anchors := locateTermAnchors(text, matchedTerms)
	if len(anchors) == 0 {
		head := cutUTF8Head(text, maxBytes)
		return head, true, len(text) - len(head), 0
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
		slice := cutUTF8Span(text, start, min(len(text), start+maxBytes))
		return slice, true, len(text) - len(slice), start
	}

	// Multi-fragment projection (DF-1): sort chosen anchors in document order and allocate equal
	// slices summing strictly <= maxBytes (including separators).
	slices.Sort(chosen)
	avail := maxBytes - len(sep)*(len(chosen)-1)
	perFrag := avail / len(chosen)
	var b strings.Builder
	firstStart := 0
	prevEnd := 0
	for idx, pos := range chosen {
		s := pos - perFrag/3
		if s < prevEnd {
			s = prevEnd
		}
		e := min(len(text), s+perFrag)
		if e-s < perFrag && s > prevEnd {
			s = max(prevEnd, e-perFrag)
		}
		frag := cutUTF8Span(text, s, e)
		if idx == 0 {
			firstStart = s
		} else {
			b.WriteString(sep)
		}
		b.WriteString(frag)
		prevEnd = e
	}
	out := b.String()
	if len(out) > maxBytes {
		out = cutUTF8Head(out, maxBytes)
	}
	return out, true, len(text) - len(out), firstStart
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

// readAuthoritativeText resolves a candidate unit's current authoritative text from the backing
// store/session at delivery time rather than slicing cached index text (Astra P4-03 source_revision).
func (n *NavIndex) readAuthoritativeText(g *indexGeneration, u sessionlog.Unit) (string, bool) {
	if n.cfg.SourceReader != nil {
		if txt, ok := n.cfg.SourceReader(u.SessionID, u.FirstSeq, u.CallID, u.Kind); ok {
			return txt, true
		}
		return "", false
	}
	sess := g.backingSessions[u.SessionID]
	if sess == nil {
		return u.Text, true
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
				for _, tc := range m.ToolCalls {
					if tc.ID == u.CallID {
						return tc.Name + " " + sessionlog.ArgsText(tc.Arguments), true
					}
				}
			}
		case sessionlog.KindResult:
			if m.Role == "tool" && (u.CallID == "" || m.ToolCallID == u.CallID) {
				return sessionlog.ResultText(m.Content), true
			}
		}
	}
	return u.Text, true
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

	// Lane 1: Thread Overview (curated goal/notes/final via existing threadctx.Recall).
	tHits := threadctx.Recall(query, g.threads, g.now, n.cfg.TopK)
	for rank, th := range tHits {
		if g.fenced[th.ID] || (liveAuthorized != nil && !liveAuthorized(th.ID)) {
			continue
		}
		body := th.Title + "\n" + th.Snippet
		shown, trunc, omit, off := ProjectBoundedRead(body, qToks, n.cfg.PageReadLimitBytes, false)
		res.Threads = append(res.Threads, LocatedEvidence{
			Tier:             "thread",
			SessionID:        th.ID,
			SourceSessionIDs: []string{th.ID},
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

	// Lane 2: Raw Evidence with passage-scored ranking (DF-1 / OPUS-ECA-20), authoritative read
	// (Astra P4-03), multi-fragment bounded projection, and partner call head (OPUS-ECA-23/34/35/39/40).
	if !g.degraded && g.rawIndex != nil {
		terms, df, _ := g.rawIndex.TermIDF(query)
		dfOf := make(map[string]int, len(terms))
		for i, t := range terms {
			dfOf[t] = df[i]
			if df[i] == 0 {
				res.UnmatchedQueryTerms = append(res.UnmatchedQueryTerms, t)
			}
		}

		// Merge whole-unit BM25 hits with passage-level BM25 hits (max score per unit).
		merged := map[int]sessionlog.UnitHit{}
		for _, uh := range g.rawIndex.Search(query, n.cfg.TopK*4) {
			merged[uh.Unit] = uh
		}
		if g.passageIndex != nil {
			for _, ph := range g.passageIndex.Search(query, n.cfg.TopK*4) {
				parentIdx := g.passageParent[ph.Unit]
				cur, exists := merged[parentIdx]
				if !exists || ph.Score > cur.Score {
					cur.Unit = parentIdx
					cur.Score = ph.Score
					cur.Coverage = max(cur.Coverage, ph.Coverage)
					for _, m := range ph.Matched {
						if !slices.Contains(cur.Matched, m) {
							cur.Matched = append(cur.Matched, m)
						}
					}
					merged[parentIdx] = cur
				}
			}
		}
		candidates := make([]sessionlog.UnitHit, 0, len(merged))
		for _, uh := range merged {
			candidates = append(candidates, uh)
		}
		slices.SortFunc(candidates, func(a, b sessionlog.UnitHit) int {
			if c := cmp.Compare(b.Score, a.Score); c != 0 {
				return c
			}
			return cmp.Compare(a.Unit, b.Unit)
		})

		seenLoc := map[string]bool{}
		for _, uh := range candidates {
			u := g.rawIndex.Units[uh.Unit]
			if g.fenced[u.SessionID] || (liveAuthorized != nil && !liveAuthorized(u.SessionID)) {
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

			// Reserve partner budget inside total per-item PageReadLimitBytes when partner exists (DF-1).
			var partnerLoc, partnerTxt string
			if p := g.partner[uh.Unit]; p >= 0 {
				pu := g.rawIndex.Units[p]
				partnerLoc = pu.ExactLocator()
				if h, ok := g.callHead[p]; ok {
					partnerTxt = h
				} else if pAuth, ok := n.readAuthoritativeText(g, pu); ok {
					partnerTxt = cutUTF8Head(pAuth, PartnerReadBytes)
				} else {
					partnerTxt = cutUTF8Head(pu.Text, PartnerReadBytes)
				}
			}
			bodyBudget := n.cfg.PageReadLimitBytes
			if len(partnerTxt) > 0 && bodyBudget > PartnerReadBytes {
				bodyBudget -= len(partnerTxt)
			}

			shown, trunc, omit, off := ProjectBoundedRead(authText, rarestFirst(uh.Matched, dfOf), bodyBudget, n.cfg.CenteredWindow)
			fragCount := 1 + strings.Count(shown, "\n...\n")
			ev := LocatedEvidence{
				Tier:             "raw",
				SessionID:        u.SessionID,
				SourceSessionIDs: []string{u.SessionID},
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

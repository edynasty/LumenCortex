// Package eca implements Phase 4 core algorithmic prototypes for the Epistemic Control
// Architecture (L1 Episodic Navigation, L2 Bounded RecheckDNF with Privacy Separation,
// L3 NEVI 6-Arm Control & Completion Grounding, Typed Cognitive Hint Channel, and
// L4 Diagnostic-Repair Schema Learning). All code stays strictly inside internal/cogevo/eca
// without modifying production schemas, Host Contract v1, or Core runtime paths.
package eca

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/edynasty/LumenCortex/internal/cogevo/corpus"
	"github.com/edynasty/LumenCortex/internal/cogevo/sessionlog"
	"github.com/edynasty/LumenCortex/internal/threadctx"
)

// DefaultBoundedReadBytes matches runtime/transcript.go's per-message 4 KiB projection limit (CE-03).
const DefaultBoundedReadBytes = 4096

// GitBlobSHA1 computes the exact Git blob OID ("blob <len>\x00<content>") in pure Go without
// spawning an external `git hash-object` process, eliminating non-Git container failures (ID-08).
func GitBlobSHA1(data []byte) string {
	h := sha1.New()
	h.Write([]byte("blob "))
	h.Write([]byte(strconv.Itoa(len(data))))
	h.Write([]byte{0})
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

// DiagnosticCueEntry is Tier 1 of L1 Three-Tier Cognitive Navigation: compact symptom-keyed
// headers bridging surface errors to target files/probes without dense embeddings.
type DiagnosticCueEntry struct {
	SchemaID         string
	SymptomKey       string
	WhenToRead       string
	ProbeHint        string
	Verified         bool
	SourceSessionIDs []string
}

// NavConfig bounds the on-demand in-memory L1 index and simulated bounded read viewport.
type NavConfig struct {
	MaxMemoryBytes     int64
	PageReadLimitBytes int
	CenteredWindow     bool
	TopK               int
	UbiquityCap        float64 // rho_ceil for ExcessInfoScore (default 0.20)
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
	threads        []threadctx.Thread
	cues           []DiagnosticCueEntry
	fenced         map[string]bool
	now            time.Time
}

// NavIndex is a concurrency-safe, race-free on-demand in-memory L1 index (CE-13).
// Every fence epoch bump or purge atomically swaps an immutable generation pointer so concurrent
// readers never observe a half-rebuilt or stale-fenced generation.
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

// Rebuild atomically installs a new immutable generation at fence epoch (CE-13).
// Sessions listed in fenced are excluded before indexing; if estimated RAM exceeds MaxMemoryBytes,
// the raw evidence tier gracefully degrades (explicitly reporting Degraded=true) instead of OOMing.
func (n *NavIndex) Rebuild(sessions []*corpus.Session, cues []DiagnosticCueEntry, fenced map[string]bool, epoch uint64) {
	fencedCopy := make(map[string]bool, len(fenced))
	for k, v := range fenced {
		if v {
			fencedCopy[k] = true
		}
	}
	var units []sessionlog.Unit
	var threads []threadctx.Thread
	var estBytes int64
	var newest time.Time
	degraded := false
	degradedReason := ""

	for _, s := range sessions {
		if fencedCopy[s.ID] {
			continue
		}
		threads = append(threads, s.Thread)
		if s.Thread.UpdatedAt.After(newest) {
			newest = s.Thread.UpdatedAt
		}
		if !degraded {
			u := sessionlog.Extract(s.ID, s.Msgs, s.Seqs, sessionlog.GranularityMessage)
			for _, item := range u {
				// Approximate Go in-memory overhead: text + postings (~3.5x text bytes).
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

	var rawIdx *sessionlog.Index
	if !degraded {
		rawIdx = sessionlog.Build(units, sessionlog.TokensCode, sessionlog.DefaultBM25)
	}
	if newest.IsZero() {
		newest = time.Now().UTC()
	}
	n.gen.Store(&indexGeneration{
		epoch:          epoch,
		degraded:       degraded,
		degradedReason: degradedReason,
		estimatedBytes: estBytes,
		rawIndex:       rawIdx,
		threads:        threads,
		cues:           filteredCues,
		fenced:         fencedCopy,
		now:            newest.Add(24 * time.Hour),
	})
}

// Epoch returns the currently published fence epoch.
func (n *NavIndex) Epoch() uint64 {
	if g := n.gen.Load(); g != nil {
		return g.epoch
	}
	return 0
}

// LocatedEvidence is one end-to-end L1 retrieval item after Authorization and Bounded Read (CE-03).
type LocatedEvidence struct {
	Tier             string // "cue" | "thread" | "raw"
	SessionID        string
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
	CenteredAroundAt int // byte offset where centered window started
}

// NavResult captures the full Query -> Locate -> Authorize -> Read -> Interpret -> Verify trace.
type NavResult struct {
	Query               string
	Epoch               uint64
	Degraded            bool
	DegradedReason      string
	UnmatchedQueryTerms []string
	Cues                []LocatedEvidence
	Threads             []LocatedEvidence
	Raw                 []LocatedEvidence
	TotalShownBytes     int
}

// ExcessInfo computes Carbon's excess matched self-information * sqrt(excess_coverage) in nats.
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

// ProjectBoundedRead simulates real bounded read_thread projection (CE-03):
//   - centered=false reproduces current runtime/transcript.go head truncation (first maxBytes);
//   - centered=true centers the maxBytes viewport around the densest matched query term offset,
//     preventing long tool outputs (>4 KiB) from silently dropping the located evidence needle.
func ProjectBoundedRead(text string, matchedTerms []string, maxBytes int, centered bool) (shown string, truncated bool, omitted int, startOffset int) {
	if len(text) <= maxBytes {
		return text, false, 0, 0
	}
	truncated = true
	omitted = len(text) - maxBytes
	if !centered || len(matchedTerms) == 0 {
		return strings.ToValidUTF8(text[:maxBytes], ""), true, omitted, 0
	}
	lower := strings.ToLower(text)
	// Find the earliest occurrence of the longest (most specific) matched term.
	bestTerm := ""
	for _, t := range matchedTerms {
		if len(t) > len(bestTerm) {
			bestTerm = strings.ToLower(t)
		}
	}
	pos := strings.Index(lower, bestTerm)
	if pos < 0 {
		return strings.ToValidUTF8(text[:maxBytes], ""), true, omitted, 0
	}
	start := pos - maxBytes/3
	if start < 0 {
		start = 0
	}
	if start+maxBytes > len(text) {
		start = len(text) - maxBytes
	}
	if start < 0 {
		start = 0
	}
	end := min(len(text), start+maxBytes)
	slice := strings.ToValidUTF8(text[start:end], "")
	return slice, true, len(text) - len(slice), start
}

// Navigate executes the full L1 pipeline: Query -> Locate -> Authorize -> Read -> Interpret.
// liveAuthorized enforces the Session Store as sole read authority (CE-03 / CE-11 / D-03):
// even if a session exists in the in-memory index, Authorize rejects it immediately if not
// currently authorized (e.g. newly fenced/revoked between index generations).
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
	qSet := make(map[string]bool, len(qToks))
	for _, t := range qToks {
		qSet[t] = true
	}

	// Tier 1: Diagnostic Cue Headers (symptom -> probe guidance).
	type scoredCue struct {
		cue   DiagnosticCueEntry
		score float64
		match []string
	}
	var scs []scoredCue
	for _, cue := range g.cues {
		allAuth := true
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
		sid := ""
		if len(c.SourceSessionIDs) > 0 {
			sid = c.SourceSessionIDs[0]
		}
		res.Cues = append(res.Cues, LocatedEvidence{
			Tier:             "cue",
			SessionID:        sid,
			ExactLocator:     "schema:" + c.SchemaID,
			Score:            scs[i].score,
			MatchedTerms:     scs[i].match,
			Authorized:       true,
			FullTextBytes:    len(body),
			ShownText:        shown,
			Truncated:        trunc,
			OmittedBytes:     omit,
			CenteredAroundAt: off,
		})
		res.TotalShownBytes += len(shown)
	}

	// Tier 2: Thread Overview (curated goal/notes/final via existing threadctx.Recall).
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
			ExactLocator:     "thread:" + th.ID,
			Score:            1.0 / float64(rank+1),
			Authorized:       true,
			FullTextBytes:    len(body),
			ShownText:        shown,
			Truncated:        trunc,
			OmittedBytes:     omit,
			CenteredAroundAt: off,
		})
		res.TotalShownBytes += len(shown)
	}

	// Tier 3: Exact Raw Evidence with Authorize + Bounded 4 KiB Read Projection (CE-03).
	if !g.degraded && g.rawIndex != nil {
		rawHits := g.rawIndex.Search(query, n.cfg.TopK*3)
		_, df, _ := g.rawIndex.TermIDF(query)
		terms := g.rawIndex.QueryTerms(query)
		for i, t := range terms {
			if df[i] == 0 {
				res.UnmatchedQueryTerms = append(res.UnmatchedQueryTerms, t)
			}
		}
		seenLoc := map[string]bool{}
		for _, uh := range rawHits {
			u := g.rawIndex.Units[uh.Unit]
			if g.fenced[u.SessionID] || (liveAuthorized != nil && !liveAuthorized(u.SessionID)) {
				continue
			}
			exLoc := u.ExactLocator()
			if seenLoc[exLoc] {
				continue
			}
			seenLoc[exLoc] = true
			info, covAll, _ := ExcessInfo(g.rawIndex, query, uh, n.cfg.UbiquityCap)
			shown, trunc, omit, off := ProjectBoundedRead(u.Text, uh.Matched, n.cfg.PageReadLimitBytes, n.cfg.CenteredWindow)
			res.Raw = append(res.Raw, LocatedEvidence{
				Tier:             "raw",
				SessionID:        u.SessionID,
				ExactLocator:     exLoc,
				SeqRange:         u.Locator(),
				Score:            uh.Score,
				ExcessInfoNats:   info,
				CovAll:           covAll,
				MatchedTerms:     uh.Matched,
				Authorized:       true,
				FullTextBytes:    len(u.Text),
				ShownText:        shown,
				Truncated:        trunc,
				OmittedBytes:     omit,
				CenteredAroundAt: off,
			})
			res.TotalShownBytes += len(shown)
			if len(res.Raw) >= n.cfg.TopK {
				break
			}
		}
	}
	return res, nil
}

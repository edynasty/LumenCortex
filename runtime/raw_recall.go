package runtime

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"sync/atomic"

	"github.com/edynasty/LumenCortex/internal/rawrecall"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/threadctx"
	"github.com/edynasty/LumenCortex/protocol"
)

// Initial mechanism bounds for on-demand, rebuildable raw-history retrieval during recall.
// Every index is constructed strictly from already-authorized sessions and discarded at return
// (no second database, no schema migration, no stale cache across revocations).
const (
	maxRawRecallSessions           = 100
	maxRawRecallMessagesPerSession = 200
	rawRecallPageSize              = 50
	maxRawRecallTotalMessages      = 4000
	maxRawRecallTotalBytes         = 8 << 20 // 8 MiB raw stored JSON scan budget
	maxRawEvidencePerHit           = 1       // 1 highest-scoring raw evidence locator per session hit keeps recall compact
)

// MatchSource values reported on RecallHit.MatchSource.
const (
	RecallMatchSummary    = "summary"
	RecallMatchRaw        = "raw"
	RecallMatchSummaryRaw = "summary+raw"
)

// wp2BeforeRecallExitFenceCheck is an unexported deterministic test hook (nil in production)
// invoked immediately before the fresh exit-path source-fence check in Engine.recall.
var wp2BeforeRecallExitFenceCheck atomic.Pointer[func()]

// wp2OnRawRecallBytesRead is an unexported test-only observer hook (nil in production) notified
// whenever rawRecallAuthorized transfers raw session_messages JSON bytes from SQLite so tests can
// independently verify total bytes transferred across both scan and verification reads (WP2-R2-SOL-03).
var wp2OnRawRecallBytesRead atomic.Pointer[func(int)]

func recordRawRecallBytesRead(n int) {
	if n <= 0 {
		return
	}
	if fn := wp2OnRawRecallBytesRead.Load(); fn != nil && *fn != nil {
		(*fn)(n)
	}
}

type scannedSessionCache struct {
	rows           []session.Message // contiguous newest suffix in ascending seq order
	mightHaveOlder bool              // true if SQLite may hold rows with seq < rows[0].Seq
}

func clampRecallLimit(limit int) int {
	if limit <= 0 {
		limit = threadctx.DefaultHits
	}
	return min(limit, threadctx.MaxRecallHits)
}

type rawSessionEvidence struct {
	sessionID string
	evidence  []threadctx.RawEvidenceHit
}

// rawRecallAuthorized builds an ephemeral in-memory BM25 index over deliverable visible messages
// of the already-authorized candidate threads (excluding fenced, maintenance, and excluded-subtree
// sessions pre-retrieval) and returns verified deliverable raw evidence per matching session while
// strictly charging BOTH scan reads and deliverability verification reads against remainingBytes.
func (e *Engine) rawRecallAuthorized(
	ctx context.Context,
	query string,
	limit int,
	threads []threadctx.Thread,
	summaryHits []RecallHit,
	remainingBytes *int,
) ([]rawSessionEvidence, error) {
	if len(threads) == 0 || remainingBytes == nil || *remainingBytes <= 0 {
		return nil, nil
	}
	// Strictly cap scanned sessions at maxRawRecallSessions (100): include authorized summary-hit
	// sessions first (at most limit <= 8), then fill remaining slots with newest authorized threads.
	scanIDs := make([]string, 0, min(len(threads), maxRawRecallSessions))
	seen := make(map[string]bool, min(len(threads), maxRawRecallSessions))
	for _, sh := range summaryHits {
		if len(scanIDs) >= maxRawRecallSessions {
			break
		}
		if !seen[sh.ID] {
			seen[sh.ID] = true
			scanIDs = append(scanIDs, sh.ID)
		}
	}
	for i := 0; i < len(threads) && len(scanIDs) < maxRawRecallSessions; i++ {
		id := threads[i].ID
		if !seen[id] {
			seen[id] = true
			scanIDs = append(scanIDs, id)
		}
	}

	var units []rawrecall.Unit
	totalMsgs := 0
	scannedCache := make(map[string]*scannedSessionCache, len(scanIDs))

	for _, sid := range scanIDs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if totalMsgs >= maxRawRecallTotalMessages || *remainingBytes <= 0 {
			break
		}
		reqMsgs := min(maxRawRecallMessagesPerSession, maxRawRecallTotalMessages-totalMsgs)
		stored, readBytes, budgetHit, err := e.store.ReadMessagesWithinBudget(
			ctx,
			sid,
			-1,
			reqMsgs,
			*remainingBytes,
		)
		if err != nil {
			return nil, err
		}
		recordRawRecallBytesRead(readBytes)
		*remainingBytes -= readBytes
		if *remainingBytes < 0 {
			*remainingBytes = 0
		}
		totalMsgs += len(stored)
		if len(stored) == 0 {
			continue
		}
		scannedCache[sid] = &scannedSessionCache{
			rows:           stored,
			mightHaveOlder: budgetHit || len(stored) >= reqMsgs,
		}
		// Compute exact deliverable per-row transcript byte caps (matching groupRows & oversizePage
		// in runtime/transcript.go) so cut tails and oversize-dropped rows are never indexed.
		rowLimits := computeDeliverableRowLimits(stored)
		msgs := make([]protocol.Message, 0, len(stored))
		seqs := make([]int64, 0, len(stored))
		alignedLimits := make([]int, 0, len(stored))
		for i, r := range stored {
			m, ok := rawrecall.DecodeRow(rawrecall.Row{Seq: r.Seq, Role: r.Role, JSON: r.JSON})
			if r.Seq < 0 || r.Seq > rawrecall.MaxExactWireSeq {
				if r.Role != "tool" {
					msgs = append(msgs, protocol.Message{Role: rawrecall.RoleBoundarySentinel})
				} else {
					// Out-of-range tool rows are never indexed (limit=0) but still participate in
					// group-wide duplicate/corruption tainting.
					msgs = append(msgs, m)
				}
				seqs = append(seqs, r.Seq)
				alignedLimits = append(alignedLimits, 0)
				continue
			}
			msgs = append(msgs, m)
			seqs = append(seqs, r.Seq)
			if !ok {
				alignedLimits = append(alignedLimits, 0)
			} else {
				alignedLimits = append(alignedLimits, rowLimits[i])
			}
		}
		if len(msgs) == 0 {
			continue
		}
		extracted := rawrecall.ExtractWithLimits(sid, msgs, seqs, rawrecall.GranularityMessage, alignedLimits, transcriptArgsBytes)
		for _, u := range extracted {
			if u.ReadBefore() > 0 {
				units = append(units, u)
			}
		}
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(units) == 0 {
		return nil, nil
	}
	ix := rawrecall.Build(units, rawrecall.TokensCode, rawrecall.DefaultBM25)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Request a small candidate buffer so if a top unit is dropped by an oversize group straddling
	// the scan window boundary, the next deliverable unit/session still qualifies.
	sessionHits := ix.SessionsDamped(query, min(limit*2, len(scanIDs)), rawrecall.AggMax, 3)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(sessionHits) == 0 {
		return nil, nil
	}

	out := make([]rawSessionEvidence, 0, min(limit, len(sessionHits)))
	for _, sh := range sessionHits {
		if len(out) >= limit {
			break
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		ev := make([]threadctx.RawEvidenceHit, 0, maxRawEvidencePerHit)
		seenLoc := make(map[string]bool, len(sh.Units))
		for _, uh := range sh.Units {
			if len(ev) >= maxRawEvidencePerHit {
				break
			}
			u := ix.Units[uh.Unit]
			readBefore := u.ReadBefore()
			if readBefore <= 0 {
				continue
			}
			loc := u.ExactLocator()
			if seenLoc[loc] {
				continue
			}
			seenLoc[loc] = true

			// Verify exact deliverability on the actual Agent transcript page returned by
			// read_thread(id=u.SessionID, transcript=true, before=readBefore), reusing already
			// scanned rows and charging any additional backscan strictly against remainingBytes.
			delivSnippet, ok, err := e.verifyDeliverableRawHit(ctx, u, uh.Matched, readBefore, scannedCache[u.SessionID], remainingBytes)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			ev = append(ev, threadctx.RawEvidenceHit{
				SessionID:  u.SessionID,
				FirstSeq:   u.FirstSeq,
				LastSeq:    u.LastSeq,
				ReadBefore: readBefore,
				Kind:       string(u.Kind),
				Tool:       u.Tool,
				Snippet:    delivSnippet,
				Coverage:   round4(uh.Coverage),
			})
		}
		if len(ev) > 0 {
			out = append(out, rawSessionEvidence{sessionID: sh.SessionID, evidence: ev})
		}
	}
	return out, nil
}

// fetchRowsBeforeBudgeted returns the newest up to limit rows of sessionID with seq < before
// (in ascending seq order), reusing cached suffix rows first and charging any needed older rows
// against *remainingBytes via ReadMessagesWithinBudget. Returns complete=false (fail-closed) if
// older rows exist in SQLite that cannot fit within *remainingBytes (WP2-R2-SOL-03).
func (e *Engine) fetchRowsBeforeBudgeted(
	ctx context.Context,
	sessionID string,
	before int64,
	limit int,
	cache *scannedSessionCache,
	remainingBytes *int,
) ([]session.Message, bool, error) {
	if limit <= 0 {
		return nil, true, nil
	}
	if cache == nil || len(cache.rows) == 0 {
		return nil, false, nil
	}
	if before >= 0 && before <= cache.rows[0].Seq {
		return nil, false, nil
	}
	// cache.rows is a contiguous newest suffix ordered by seq ASC.
	end := len(cache.rows)
	if before >= 0 {
		for end > 0 && cache.rows[end-1].Seq >= before {
			end--
		}
	}
	inCache := cache.rows[:end]
	if len(inCache) >= limit {
		return inCache[len(inCache)-limit:], true, nil
	}
	if !cache.mightHaveOlder {
		return inCache, true, nil
	}
	need := limit - len(inCache)
	olderBefore := cache.rows[0].Seq
	older, readBytes, budgetHit, err := e.store.ReadMessagesWithinBudget(ctx, sessionID, olderBefore, need, *remainingBytes)
	if err != nil {
		return nil, false, err
	}
	recordRawRecallBytesRead(readBytes)
	*remainingBytes -= readBytes
	if *remainingBytes < 0 {
		*remainingBytes = 0
	}
	if len(older) > 0 {
		merged := make([]session.Message, 0, len(older)+len(cache.rows))
		merged = append(merged, older...)
		merged = append(merged, cache.rows...)
		cache.rows = merged
	}
	if budgetHit {
		return nil, false, nil
	}
	if len(older) < need {
		cache.mightHaveOlder = false
	}
	// Re-slice from updated cache.rows.
	end = len(cache.rows)
	if before >= 0 {
		for end > 0 && cache.rows[end-1].Seq >= before {
			end--
		}
	}
	avail := cache.rows[:end]
	if len(avail) > limit {
		avail = avail[len(avail)-limit:]
	}
	return avail, true, nil
}

// verifyDeliverableRawHit confirms that read_thread(id, transcript=true, before=readBefore) for
// an agent reader actually includes u.LastSeq with non-redacted deliverable text still matching at
// least one of matched under TokensCode, while strictly respecting *remainingBytes so recall
// verification never exceeds the 8 MiB raw SQLite read budget (WP2-R2-SOL-03).
func (e *Engine) verifyDeliverableRawHit(
	ctx context.Context,
	u rawrecall.Unit,
	matched []string,
	readBefore int64,
	cache *scannedSessionCache,
	remainingBytes *int,
) (string, bool, error) {
	rows, complete, err := e.fetchRowsBeforeBudgeted(ctx, u.SessionID, readBefore, transcriptMaxMessages, cache, remainingBytes)
	if err != nil {
		return "", false, err
	}
	if !complete || len(rows) == 0 {
		return "", false, nil
	}
	fetchSuffix := func(prefixLen, prefixBytes int) ([]session.Message, bool, error) {
		if cache == nil || prefixLen > transcriptGroupScan || prefixBytes > maxRawRecallTotalBytes {
			return nil, false, nil
		}
		start := 0
		for start < len(cache.rows) && cache.rows[start].Seq < readBefore {
			start++
		}
		var suffix []session.Message
		totalRows := prefixLen
		totalBytes := prefixBytes
		for j := start; j < len(cache.rows); j++ {
			m := cache.rows[j]
			if m.Role != "tool" {
				break
			}
			if totalRows+1 > transcriptGroupScan || totalBytes+len(m.JSON) > maxRawRecallTotalBytes {
				return nil, false, nil
			}
			totalRows++
			totalBytes += len(m.JSON)
			suffix = append(suffix, m)
		}
		return suffix, true, nil
	}
	page, complete, err := assembleTranscriptPage(rows, func() ([]session.Message, bool, error) {
		return e.fetchRowsBeforeBudgeted(ctx, u.SessionID, readBefore, transcriptGroupScan, cache, remainingBytes)
	}, fetchSuffix, agentTranscriptGovernance)
	if err != nil {
		return "", false, err
	}
	if !complete {
		return "", false, nil
	}
	for _, pm := range page.Messages {
		if pm.Seq != u.LastSeq {
			continue
		}
		deliv := deliverableMessageText(pm, u)
		if strings.TrimSpace(deliv) == "" {
			return "", false, nil
		}
		// Ensure at least one matched query token survives the exact transcript cut & redaction.
		delivSet := map[string]bool{}
		for _, tok := range rawrecall.Distinct(deliv, rawrecall.TokensCode) {
			delivSet[tok] = true
		}
		var surviving []string
		for _, m := range matched {
			if delivSet[m] {
				surviving = append(surviving, m)
			}
		}
		if len(surviving) == 0 {
			return "", false, nil
		}
		return rawrecall.SnippetForText(deliv, surviving), true, nil
	}
	return "", false, nil
}

func deliverableMessageText(pm transcriptMessage, u rawrecall.Unit) string {
	switch u.Kind {
	case rawrecall.KindCall:
		if u.CallID != "" {
			for _, c := range pm.ToolCalls {
				if c.ID == u.CallID {
					return strings.TrimSpace(c.Name + " " + rawrecall.ArgsTextBounded(json.RawMessage(c.Args), transcriptArgsBytes))
				}
			}
			return ""
		}
		if u.Ordinal > 0 && u.Ordinal <= len(pm.ToolCalls) {
			c := pm.ToolCalls[u.Ordinal-1]
			if c.Name == u.Tool {
				return strings.TrimSpace(c.Name + " " + rawrecall.ArgsTextBounded(json.RawMessage(c.Args), transcriptArgsBytes))
			}
		}
		for _, c := range pm.ToolCalls {
			if c.Name == u.Tool {
				return strings.TrimSpace(c.Name + " " + rawrecall.ArgsTextBounded(json.RawMessage(c.Args), transcriptArgsBytes))
			}
		}
		return ""
	case rawrecall.KindResult:
		return rawrecall.ResultTextBounded(pm.Content, transcriptMessageBytes)
	default:
		return pm.Content
	}
}

// computeDeliverableRowLimits mirrors runtime/transcript.go groupRows + oversizePage bounds so
// rows dropped past transcriptMaxMessages within an oversize group receive limit 0 (skipped),
// oversize shown rows receive their share cut, and normal rows receive transcriptMessageBytes.
func computeDeliverableRowLimits(rows []session.Message) []int {
	limits := make([]int, len(rows))
	if len(rows) == 0 {
		return limits
	}
	groups := groupRows(rows)
	idx := 0
	for _, g := range groups {
		n := len(g.rows)
		oversize := n > transcriptMaxMessages || g.bytes(transcriptMessageBytes) > transcriptMaxBytes
		if oversize {
			shown := min(n, transcriptMaxMessages)
			share := max(256, transcriptMaxBytes/shown-transcriptOverhead)
			for j := 0; j < shown; j++ {
				limits[idx+j] = share
			}
		} else {
			for j := 0; j < n; j++ {
				limits[idx+j] = transcriptMessageBytes
			}
		}
		idx += n
	}
	return limits
}

// loadSessionStoredWithinBudget loads up to maxMsgs newest messages of sessionID whose cumulative
// stored raw JSON bytes do not exceed maxBytes, strictly enforced in SQL before materializing JSON
// bodies (WP2-SOL-06).
func (e *Engine) loadSessionStoredWithinBudget(ctx context.Context, sessionID string, maxMsgs, maxBytes int) ([]session.Message, int, error) {
	if maxMsgs <= 0 || maxBytes <= 0 {
		return nil, 0, nil
	}
	msgs, rawBytes, _, err := e.store.ReadMessagesWithinBudget(ctx, sessionID, -1, maxMsgs, maxBytes)
	if err != nil {
		return nil, 0, err
	}
	return msgs, rawBytes, nil
}

// loadSessionRawRows loads up to maxMsgs newest rows of sessionID within maxBytes in ascending seq
// order, strictly enforcing maxBytes in SQL before materializing JSON bodies.
func (e *Engine) loadSessionRawRows(ctx context.Context, sessionID string, maxMsgs, maxBytes int) ([]rawrecall.Row, int, int, error) {
	stored, rawBytes, err := e.loadSessionStoredWithinBudget(ctx, sessionID, maxMsgs, maxBytes)
	if err != nil {
		return nil, 0, 0, err
	}
	rows := make([]rawrecall.Row, len(stored))
	for i, m := range stored {
		rows[i] = rawrecall.Row{Seq: m.Seq, Role: m.Role, JSON: m.JSON}
	}
	return rows, len(rows), rawBytes, nil
}

// mergeRecallLanes combines summary hits and raw-history hits using transparent syntactic
// query-type routing (QueryTopic favors summary; QueryTechnical favors raw message BM25) while
// deduplicating sessions, enriching overlapping hits with both Notes and raw Evidence, and
// strictly bounding the merged result to limit.
func mergeRecallLanes(
	query string,
	limit int,
	summaryHits []RecallHit,
	rawHits []rawSessionEvidence,
	byID map[string]threadctx.Thread,
) []RecallHit {
	if len(summaryHits) == 0 && len(rawHits) == 0 {
		return []RecallHit{}
	}

	summaryByID := make(map[string]RecallHit, len(summaryHits))
	for _, h := range summaryHits {
		h.MatchSource = RecallMatchSummary
		summaryByID[h.ID] = h
	}
	rawByID := make(map[string][]threadctx.RawEvidenceHit, len(rawHits))
	for _, r := range rawHits {
		rawByID[r.sessionID] = r.evidence
	}

	makeRawOnlyHit := func(sid string, ev []threadctx.RawEvidenceHit) RecallHit {
		t := byID[sid]
		h := RecallHit{
			ID:          t.ID,
			ParentID:    t.ParentID,
			Title:       t.Title(),
			Kind:        t.Kind,
			Status:      t.Status,
			Resolution:  t.Resolution,
			Agent:       t.Agent,
			UpdatedAt:   t.UpdatedAt,
			Snippet:     threadctx.Cut(strings.TrimSpace(t.Final), 160),
			MatchSource: RecallMatchRaw,
			Evidence:    ev,
		}
		return h
	}

	var primary, secondaryOnly []RecallHit
	if rawrecall.ClassifyQuery(query) == rawrecall.QueryTechnical && len(rawHits) > 0 {
		// Technical lane first: raw hits (enriched with summary fields/notes when overlapping),
		// followed by non-overlapping summary hits.
		primary = make([]RecallHit, 0, len(rawHits))
		for _, r := range rawHits {
			if sh, ok := summaryByID[r.sessionID]; ok {
				sh.MatchSource = RecallMatchSummaryRaw
				sh.Evidence = r.evidence
				primary = append(primary, sh)
			} else {
				primary = append(primary, makeRawOnlyHit(r.sessionID, r.evidence))
			}
		}
		for _, sh := range summaryHits {
			if _, inRaw := rawByID[sh.ID]; !inRaw {
				sh.MatchSource = RecallMatchSummary
				secondaryOnly = append(secondaryOnly, sh)
			}
		}
	} else {
		// Topic lane first (or fallback when rawHits is empty): summary hits (enriched with raw
		// evidence when overlapping), followed by non-overlapping raw-only hits.
		primary = make([]RecallHit, 0, len(summaryHits))
		for _, sh := range summaryHits {
			sh.MatchSource = RecallMatchSummary
			if ev, ok := rawByID[sh.ID]; ok {
				sh.MatchSource = RecallMatchSummaryRaw
				sh.Evidence = ev
			}
			primary = append(primary, sh)
		}
		for _, r := range rawHits {
			if _, inSummary := summaryByID[r.sessionID]; !inSummary {
				secondaryOnly = append(secondaryOnly, makeRawOnlyHit(r.sessionID, r.evidence))
			}
		}
	}

	primBudget, secBudget := rawrecall.LaneBudgets(limit, len(primary), len(secondaryOnly))
	out := make([]RecallHit, 0, primBudget+secBudget)
	out = append(out, primary[:primBudget]...)
	out = append(out, secondaryOnly[:secBudget]...)
	return out
}

func round4(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*10000) / 10000
}

package session

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/protocol"
)

// RequestState is the persisted state of a provider request. 'prepared' exists only in memory.
//
//	admitted ──► answered   (main: AppendAnswered; other purposes: SettleRequest)
//	admitted ──► unknown    (the request may have been sent and no answer was stored)
//	admitted ──► failed     (certainly never sent, including proven local pre-send refusals)
//
// answered, failed and unknown are terminal. unknown counts as possibly delivered in every exposure
// report; it is never rewritten to failed because a provider error does not prove non-delivery.
type RequestState string

const (
	RequestAdmitted RequestState = "admitted"
	RequestAnswered RequestState = "answered"
	RequestFailed   RequestState = "failed"
	RequestUnknown  RequestState = "unknown"
)

func (s RequestState) valid() bool {
	switch s {
	case RequestAdmitted, RequestAnswered, RequestFailed, RequestUnknown:
		return true
	}
	return false
}

// Reason codes the persistence layer itself writes.
const (
	ReasonFenced          = "fenced"
	ReasonFencedAnswer    = "fenced_before_answer"
	ReasonRestartNoAnswer = "restart_without_answer"
)

// RequestAdmission describes the outgoing request. Ephemeral projection inputs
// and staged transcript rows never become part of the stored envelope.
type RequestAdmission struct {
	Attachments     []AttachmentProof `json:"-"`
	VisionRemaining int               `json:"-"` // outstanding captions including this request
	VisionOwner     RunOwner          `json:"-"`
	RequestID       string
	SessionID       string
	// RunID is the in-memory run identity (runtime prepareRun); "" is stored as NULL.
	RunID   string
	Step    int
	Attempt int
	Purpose string
	// FirstSeq/LastSeq are the transcript window of a main request. PrevUserSeq/LastAssistantSeq are
	// the context an auto_effort judge saw before the input was stored.
	FirstSeq, LastSeq, PrevUserSeq, LastAssistantSeq *int64
	// PendingInputDigest is the digest of input not yet stored in the transcript (sha256:<hex>).
	PendingInputDigest string
	// Refs identify the rendered Task State items, system layers and tool data (strict ids, at most
	// MaxEnvelopeRefs of MaxEnvelopeRefBytes). A longer list is cut and the envelope marked
	// incomplete.
	Refs              []string
	ToolSpecsDigest   string
	ProjectionVersion int
	Effort            *RequestEffort
	Prefix            *PrefixShape // final projection of a main request, nil for an unmeasured request
	Notices           NoticeBasis  `json:"-"` // ephemeral; the envelope stores only provenance refs
	ValidityFence     *int64       `json:"-"` // oldest fence cursor of any request-only observations
	FoldRevisions     []int64      `json:"-"` // visible anchors, in physical order; never a substitute for the window
	WithdrawnFolds    [][2]int64   `json:"-"` // whole intervals replaced by fold tombstones on this request only
	Shaken            []int64      `json:"-"` // actual shortened receipts in this projection, not a watermark
	Withheld          []int64      `json:"-"` // sorted withdrawn rows; not new envelope data
	Tail              []RuntimeRow `json:"-"` // projected, not yet stored: optional Task State update then optional turn
	TailEpoch         int64        `json:"-"` // issuing Run; an unbound turn alone may use zero
	// LineageComplete is the caller's claim; the store only ever lowers it.
	LineageComplete bool
}

// RequestEnvelope is the stored row.
type RequestEnvelope struct {
	RequestID, SessionID, RunID                                   string
	Step, Attempt                                                 int
	Purpose                                                       string
	State                                                         RequestState
	FirstSeq, LastSeq, PrevUserSeq, LastAssistantSeq, AnsweredSeq *int64
	PendingInputDigest                                            string
	Refs                                                          []string
	ToolSpecsDigest                                               string
	ProjectionVersion                                             int
	Effort                                                        *RequestEffort
	Prefix                                                        *PrefixEvidence
	LineageComplete                                               bool
	FenceEpoch                                                    int64
	// Decision is the bounded host decision of a non-main answered request, e.g. {"level":"high"}.
	Decision  json.RawMessage
	Reason    string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// RequestEffort is the observable admission policy. It is not the provider's response or private reasoning.
type RequestEffort struct {
	Requested      config.Effort `json:"requested"`
	Resolved       config.Effort `json:"resolved,omitempty"` // classified and capped target for Auto
	Effective      config.Effort `json:"effective"`          // empty means no effort field
	Source         string        `json:"source"`
	Encoding       string        `json:"encoding,omitempty"`
	ChildSource    string        `json:"childSource,omitempty"` // Selection authority, independent of an Auto classifier's source.
	ChildRequested config.Effort `json:"childRequested,omitempty"`
	SubagentMax    config.Effort `json:"subagentMax,omitempty"` // Host/config child ceiling at the time this parent request was sent.
}

func (e RequestEffort) valid() bool {
	if e.SubagentMax != "" && !e.SubagentMax.IsLevel() {
		return false
	}
	if e.ChildSource != "" {
		if !validChildSource(e.ChildSource, e.ChildRequested) || (e.ChildSource == ChildEffortHost && e.ChildRequested != e.Effective) {
			return false
		}
	} else if e.ChildRequested != "" {
		return false
	}
	target := e.Requested
	switch e.Source {
	case "judge", "heuristic", "auto":
		if e.Requested != config.EffortAuto || !e.Resolved.IsLevel() {
			return false
		}
		target = e.Resolved
	case "override", "default", "candidate", "judge_request":
		if e.Resolved != "" || (target != "" && !target.IsLevel()) {
			return false
		}
		if (e.Source == "override" || e.Source == "judge_request") && target != e.Effective {
			return false
		}
	default:
		return false
	}
	if e.Effective == "" {
		return e.Encoding == ""
	}
	if !config.ValidEffortEncoding(e.Effective, e.Encoding) {
		return false
	}
	levels := config.EffortLevels()
	return slices.Index(levels, e.Effective) <= slices.Index(levels, target)
}

func (a RequestAdmission) validate() error {
	if err := checkID("request id", a.RequestID); err != nil {
		return err
	}
	if err := checkID("session id", a.SessionID); err != nil {
		return err
	}
	if err := checkOptionalID("run id", a.RunID); err != nil {
		return err
	}
	if !knownPurposes[a.Purpose] {
		return invalid("unknown purpose %q", a.Purpose)
	}
	if a.Effort != nil && (!a.Effort.valid() || (a.Effort.Source == "judge_request") != (a.Purpose == PurposeAutoEffort)) {
		return invalid("invalid request effort evidence")
	}
	if a.Step < 0 || a.Attempt < 0 || a.ProjectionVersion < 0 {
		return invalid("step, attempt and projection version must not be negative")
	}
	for name, v := range map[string]*int64{"first_seq": a.FirstSeq, "last_seq": a.LastSeq, "prev_user_seq": a.PrevUserSeq, "last_assistant_seq": a.LastAssistantSeq} {
		if v != nil && *v < 0 {
			return invalid("%s must not be negative", name)
		}
	}
	if (a.FirstSeq == nil) != (a.LastSeq == nil) {
		return invalid("first_seq and last_seq come together")
	}
	if a.FirstSeq != nil && *a.FirstSeq > *a.LastSeq {
		return invalid("first_seq %d is after last_seq %d", *a.FirstSeq, *a.LastSeq)
	}
	if a.Purpose == PurposeMain && a.FirstSeq == nil {
		return invalid("a main request records its transcript window")
	}
	if len(a.Tail) != 0 || a.TailEpoch != 0 {
		if err := a.validateTail(); err != nil {
			return err
		}
	}
	if p := a.Prefix; p != nil {
		if a.Purpose != PurposeMain || p.FirstSeq != *a.FirstSeq || p.Tools != a.ToolSpecsDigest || a.Effort == nil || p.Effort != string(a.Effort.Effective) {
			return invalid("prefix shape does not describe this main admission")
		}
		if err := validShape(*p); err != nil {
			return err
		}
	}
	if a.Purpose == PurposeAutoEffort && a.FirstSeq != nil {
		// DATA §6 CR-AJ-1: a judge's input is either one stored row or a pending digest, never both.
		if *a.FirstSeq != *a.LastSeq {
			return invalid("an auto_effort request names one stored input row, not %d..%d", *a.FirstSeq, *a.LastSeq)
		}
		if a.PendingInputDigest != "" {
			return invalid("an auto_effort request names its input by a stored row or a pending digest, not both")
		}
	}
	if err := checkDigest("pending input digest", a.PendingInputDigest); err != nil {
		return err
	}
	if err := checkDigest("tool specs digest", a.ToolSpecsDigest); err != nil {
		return err
	}
	for _, ref := range a.Refs {
		if a.ValidityFence == nil && isLightRef(ref) {
			return ErrValidityChanged
		}
		if !refRE.MatchString(ref) {
			return invalid("ref %q must match %s", ref, refRE)
		}
	}
	return nil
}

func (a RequestAdmission) validateTail() error {
	if a.Purpose != PurposeMain || a.TailEpoch < 0 || len(a.Tail) == 0 || len(a.Tail) > 2 || a.PrevUserSeq != nil || a.LastAssistantSeq != nil {
		return invalid("invalid main request tail")
	}
	for i, row := range a.Tail {
		if row.Seq < *a.FirstSeq || row.Seq != *a.LastSeq-int64(len(a.Tail)-1-i) {
			return invalid("request tail is not the projected suffix")
		}
		m := row.Message
		if m.Role != "user" || m.Name != "" || m.ToolCallID != "" || m.ToolCalls != nil || m.Images != nil {
			return invalid("invalid request tail payload")
		}
		switch m.Origin {
		case protocol.OriginTurn:
			if i != len(a.Tail)-1 || m.Content != protocol.TurnContent {
				return invalid("invalid request turn boundary")
			}
		case protocol.OriginRuntimeNotice:
			if i != 0 || !validDeltaTail(m.Content, a.TailEpoch) {
				return invalid("invalid request Task State update")
			}
			if a.Notices.Epoch != 0 || len(a.Notices.Visible) != 0 {
				if !slices.Contains(a.Notices.Visible, ProjectedNotice{Seq: row.Seq, Content: m.Content}) {
					return fmt.Errorf("%w: Task State update missing from notice projection", ErrTaskStateConflict)
				}
			}
		default:
			return invalid("invalid request tail origin")
		}
	}
	return nil
}

// AdmitRequest records that a provider request is about to be sent. In one write transaction it reads
// the session's fence and writes the envelope: 'admitted' when the session is not fenced, otherwise
// 'failed' with reason "fenced", and ErrFenced is returned with the failed envelope. The caller sends
// the request only when the error is nil and the returned state is admitted; once the call returned
// without error the request is durable, so a crash afterwards is recovered as unknown by Reconcile.
//
// The refs, digests and window are computed by the caller before the call: nothing inside the
// transaction touches the filesystem, git or the network.
func (s *Store) AdmitRequest(ctx context.Context, a RequestAdmission) (RequestEnvelope, error) {
	if err := a.validate(); err != nil {
		return RequestEnvelope{}, err
	}
	// Reserved provenance, derived only from a physical, unmodified notice.
	for _, ref := range a.Refs {
		if strings.HasPrefix(ref, "att:") || strings.HasPrefix(ref, "caption:") || strings.HasPrefix(ref, "dispatch:") {
			return RequestEnvelope{}, ErrRunAdmission
		}
	}
	if l, ok := ctx.Value(goalLeaseKey{}).(GoalLease); ok && a.Purpose == PurposeMain && a.Notices.Epoch > 0 {
		for _, n := range a.Notices.Visible {
			if strings.HasPrefix(n.Content, dispatchPageHeader(l.ID)) {
				if len(a.Refs) >= MaxEnvelopeRefs {
					return RequestEnvelope{}, ErrRunAdmission
				}
				a.Refs = append(a.Refs[:len(a.Refs):len(a.Refs)], "dispatch:"+l.ID)
				break
			}
		}
	}
	if a.Purpose == PurposeVision || a.VisionRemaining != 0 || len(a.Attachments) > 0 {
		if err := addAttachmentRefs(&a); err != nil {
			return RequestEnvelope{}, err
		}
	}
	refs, complete := a.Refs, a.LineageComplete
	if len(refs) > MaxEnvelopeRefs {
		refs, complete = refs[:MaxEnvelopeRefs], false
	}
	if refs == nil {
		refs = []string{}
	}
	raw, err := json.Marshal(refs)
	if err != nil {
		return RequestEnvelope{}, err
	}
	if len(raw) > MaxRefsJSONBytes {
		// Unreachable with the strict ref charset; kept so the DDL bound is never the first check.
		return RequestEnvelope{}, invalid("refs exceed %d bytes", MaxRefsJSONBytes)
	}
	var effort any
	if a.Effort != nil {
		encoded, err := json.Marshal(a.Effort)
		if err != nil {
			return RequestEnvelope{}, err
		}
		effort = string(encoded)
	}
	at := now()
	env := RequestEnvelope{
		RequestID: a.RequestID, SessionID: a.SessionID, RunID: a.RunID, Step: a.Step, Attempt: a.Attempt, Purpose: a.Purpose,
		State: RequestAdmitted, FirstSeq: a.FirstSeq, LastSeq: a.LastSeq, PrevUserSeq: a.PrevUserSeq, LastAssistantSeq: a.LastAssistantSeq,
		PendingInputDigest: a.PendingInputDigest, Refs: refs, ToolSpecsDigest: a.ToolSpecsDigest, ProjectionVersion: a.ProjectionVersion,
		Effort: a.Effort, LineageComplete: complete, CreatedAt: parseTime(at), UpdatedAt: parseTime(at),
	}
	err = s.writeTx(ctx, func(conn *sql.Conn) error {
		// Check both private control sessions and Watch execution sessions in
		// the existing identity lookup. Losing context must not bypass a grant.
		var duplicate, managed, manual, target bool
		err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM request_envelopes WHERE request_id=?2),
			EXISTS(SELECT 1 FROM goals WHERE control_session_id=?1) OR EXISTS(SELECT 1 FROM goal_episodes WHERE session_id=?1),
			EXISTS(SELECT 1 FROM bot_turns WHERE session_id=?1) OR EXISTS(SELECT 1 FROM bot_chats WHERE session_id=?1),
			EXISTS(SELECT 1 FROM dispatch_tickets WHERE session_id=?1)
			FROM sessions WHERE id=?1`, a.SessionID, a.RequestID).Scan(&duplicate, &managed, &manual, &target)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if duplicate {
			return fmt.Errorf("%w: request %s", ErrExists, a.RequestID)
		}
		lease, leased := ctx.Value(goalLeaseKey{}).(GoalLease)
		_, claimed := ctx.Value(botLeaseKey{}).(botLease)
		_, dispatched := ctx.Value(dispatchTargetKey{}).(dispatch.Ticket)
		if managed != leased || manual != claimed || target != dispatched || (manual || target) && a.Purpose != PurposeMain && a.Purpose != PurposeVision {
			return ErrRunAdmission
		}
		if a.Purpose == PurposeVision {
			if err := requireOutcomeOwner(ctx, conn, a.VisionOwner, "running"); err != nil {
				return err
			}
		}
		if manual {
			if err := liveBotTurn(ctx, conn, a.SessionID, a.RunID); err != nil {
				return err
			}
			if a.Purpose == PurposeVision {
				_, _, left, _, err := turnRemainder(ctx, conn, a.SessionID)
				// One-off bot turns have only a Run limit. Bound chat continuations
				// additionally share the original explicit turn's persisted limits.
				if err == nil && left < a.VisionRemaining+1 {
					return ErrGoalBudget
				}
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return err
				}
			}
		}
		epoch, fenced, err := consumerFence(ctx, conn, a.SessionID)
		if err != nil {
			return err
		}
		// Unlike the main loop, a title always cites the original first row.
		// Projecting a later run must never make that source eligible again.
		if a.Purpose == PurposeTitle && epoch != 0 {
			fenced = true
		}
		if !fenced && len(a.Attachments) > 0 {
			if err = checkAttachments(ctx, conn, a); err != nil {
				return err
			}
		}
		refusal := ErrFenced
		if !fenced && len(a.FoldRevisions) != 0 {
			if fenced, err = contextFoldsFenced(ctx, conn, a); err != nil {
				return err
			}
			if fenced {
				refusal = ErrFoldFenced
			}
		}
		if !fenced && a.FirstSeq != nil {
			// A fold never covers its closing assistant. Check the remaining
			// physical rows on every admission, including retry and Resume.
			if fenced, err = rawSourcesFenced(ctx, conn, a); err != nil {
				return err
			}
		}
		// A history splice can cite a hidden prefix, but never changes the
		// physical suffix, the fold exemptions, or the repair interval. Check
		// its sources under this same writer lock on every admission.
		if !fenced && a.Purpose == PurposeMain {
			for i, ref := range a.Refs {
				if raw, ok := strings.CutPrefix(ref, "v:steer:"); ok {
					before, err := strconv.ParseInt(raw, 10, 64)
					if err != nil || before <= 0 || before > *a.FirstSeq || i >= MaxEnvelopeRefs {
						return invalid("invalid retired steer boundary")
					}
					// A reset is not permission to bypass a later source withdrawal.
					if err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM steer_messages s
						JOIN source_fences f ON f.scope_kind='source' AND f.scope_ref='message:'||s.session_id||':'||s.applied_seq
						WHERE s.session_id=? AND s.applied_seq>=0 AND s.applied_seq<? AND s.observed_seq IS NULL)`, a.SessionID, before).Scan(&fenced); err != nil {
						return err
					}
					if fenced {
						break
					}
					continue
				}
				raw, ok := strings.CutPrefix(ref, "v:history:")
				if !ok {
					continue
				}
				from, err := strconv.ParseInt(raw, 10, 64)
				if err != nil || from < 0 || from >= *a.FirstSeq || len(a.Withheld) != 0 || len(a.Refs) > MaxEnvelopeRefs {
					return ErrValidityChanged
				}
				through := *a.FirstSeq - 1
				prefix := RequestAdmission{SessionID: a.SessionID, Purpose: PurposeMain, FirstSeq: &from, LastSeq: &through}
				if blocked, err := rawSourcesFenced(ctx, conn, prefix); err != nil {
					return err
				} else if blocked {
					return ErrValidityChanged
				}
			}
		}
		// A matching notice basis checks the same owner before commit. A
		// fenced admission does not reach that check, but commits its refusal.
		if a.TailEpoch != 0 && (fenced || a.TailEpoch != a.Notices.Epoch) {
			if err := requireNoticeOwner(ctx, conn, RunOwner{SessionID: a.SessionID, RunID: a.RunID, Epoch: a.TailEpoch}); err != nil {
				return err
			}
		}
		env.FenceEpoch = epoch
		var reason, prefix any
		if fenced {
			env.State, env.Reason = RequestFailed, ReasonFenced
			reason = ReasonFenced
			if len(a.Tail) != 0 {
				// Never point a failed envelope at future rows. The entire
				// projected window may have consisted of the discarded tail.
				var first, last sql.NullInt64
				if err := conn.QueryRowContext(ctx, `SELECT min(seq),max(seq) FROM session_messages
					WHERE session_id=? AND seq>=? AND seq<?`, a.SessionID, *a.FirstSeq, a.Tail[0].Seq).Scan(&first, &last); err != nil {
					return err
				}
				env.FirstSeq, env.LastSeq = int64Ptr(first), int64Ptr(last)
			}
		} else if a.ValidityFence != nil {
			if err := admitValidity(ctx, conn, a, &env); err != nil {
				return err
			}
		}
		if !fenced && a.Prefix != nil {
			env.Prefix, err = prefixForAdmission(ctx, conn, a.SessionID, *a.Prefix)
			if err != nil {
				return err
			}
			encoded, err := json.Marshal(env.Prefix)
			if err != nil {
				return err
			}
			prefix = string(encoded)
		}
		if target && !fenced {
			if err := admitDispatchUnit(ctx, conn, a.SessionID, a.RunID, false, a.VisionRemaining); err != nil {
				return err
			}
		}
		if managed && !fenced {
			if err := admitCampaignUnit(ctx, conn, lease, &a); err != nil {
				return err
			}
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO request_envelopes(
			request_id, session_id, run_id, step, attempt, purpose, state, first_seq, last_seq, prev_user_seq, last_assistant_seq,
			pending_input_digest, refs_json, tool_specs_digest, projection_version, lineage_complete, fence_epoch, effort_json, prefix_evidence_json, reason, created_at, updated_at)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			a.RequestID, a.SessionID, nullString(a.RunID), a.Step, a.Attempt, a.Purpose, string(env.State),
			nullInt(env.FirstSeq), nullInt(env.LastSeq), nullInt(a.PrevUserSeq), nullInt(a.LastAssistantSeq),
			nullString(a.PendingInputDigest), string(raw), nullString(a.ToolSpecsDigest), a.ProjectionVersion, boolInt(env.LineageComplete), epoch,
			effort, prefix, reason, at, at); err != nil {
			return err
		}
		if fenced {
			return commitThen{refusal}
		}
		// All commit-on-refusal paths are behind us. Notice verification
		// must see the new delta, and any conflict rolls back the entire tail.
		for _, row := range a.Tail {
			body, err := json.Marshal(row.Message)
			if err != nil {
				return err
			}
			seq, err := appendMessageRow(ctx, conn, a.SessionID, row.Message.Role, body, "")
			if err != nil {
				return err
			}
			if seq != row.Seq {
				return fmt.Errorf("%w: projected tail at %d, next transcript seq %d", ErrTaskStateConflict, row.Seq, seq)
			}
		}
		for _, p := range a.Attachments {
			if err := recordAttachmentUse(ctx, conn, a, p); err != nil {
				return err
			}
		}
		return admitNoticeBasis(ctx, conn, a, env.Refs)
	})
	// A dispatch refusal can return ErrFenced without committing an envelope.
	// Do not return a speculative window as if that request were admitted.
	if err != nil && (!errors.Is(err, ErrFenced) || len(a.Tail) != 0 && env.State != RequestFailed) {
		return RequestEnvelope{}, err
	}
	return env, err
}

// rawSourcesFenced starts at the sparse source index, not the transcript.
// A bare Withhold masks text and images, not assistant tool arguments (e.g.
// probe findings). Only a whole-interval tombstone hides an assistant row.
func rawSourcesFenced(ctx context.Context, conn *sql.Conn, a RequestAdmission) (bool, error) {
	var hidden any
	if len(a.WithdrawnFolds) != 0 && a.Purpose == PurposeMain {
		spans, err := json.Marshal(a.WithdrawnFolds)
		if err != nil {
			return false, err
		}
		hidden = string(spans)
	}
	rows, err := conn.QueryContext(ctx, `WITH revoked(seq,assistant) AS (
		SELECT r.answered_seq,1 FROM source_fences f CROSS JOIN request_envelopes r
		WHERE f.scope_kind='source' AND f.scope_ref GLOB 'request:*'
		AND r.request_id=substr(f.scope_ref,length('request:')+1) AND r.session_id=?1 AND r.answered_seq BETWEEN ?2 AND ?3
		UNION ALL SELECT r.answered_seq,1 FROM request_envelopes r WHERE r.session_id=?1 AND r.answered_seq BETWEEN ?2 AND ?3 AND `+invalidImageProof+`
 UNION ALL SELECT t.seq,t.role='assistant' FROM source_fences f CROSS JOIN session_messages t
		WHERE f.scope_kind='source' AND f.scope_ref GLOB 'message:*'
		AND t.session_id=?1 AND t.seq=substr(f.scope_ref,length(?4)+1) AND f.scope_ref=?4||t.seq
		AND t.seq BETWEEN ?2 AND ?3)
		SELECT seq,assistant FROM revoked WHERE NOT EXISTS (
			SELECT 1 FROM json_each(?5) j JOIN session_context_marks m ON m.session_id=?1
			AND m.from_seq=j.value->>0 AND m.through_seq=j.value->>1
			WHERE (m.kind='fold' OR m.withdrawn_kind='fold') AND m.from_seq>=?2 AND m.through_seq<=?3
			AND seq BETWEEN m.from_seq AND m.through_seq
			AND m.revision>coalesce((SELECT max(revision) FROM session_context_marks WHERE session_id=?1 AND kind='reset'),0))`,
		a.SessionID, *a.FirstSeq, *a.LastSeq, "message:"+a.SessionID+":", hidden)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var seq int64
		var assistant bool
		if err := rows.Scan(&seq, &assistant); err != nil {
			return false, err
		}
		if _, withheld := slices.BinarySearch(a.Withheld, seq); assistant || !withheld {
			return true, nil
		}
	}
	return false, rows.Err()
}

// A recovered prefix covers only previously unread instructions before the
// retired boundary. A shorter retry must not imply exposure of the gap between
// that boundary and its actual suffix. Keep this predicate in sync with 0038.
const steerExposureSQL = `s.applied_seq BETWEEN a.first_seq AND a.last_seq OR EXISTS (
	SELECT 1 FROM json_each(a.refs_json) WHERE value GLOB 'v:steer:*'
	AND s.applied_seq < CAST(substr(value,length('v:steer:')+1) AS INTEGER))`

// AppendAnswered stores the assistant message of a main request and marks the request answered, in
// one transaction: either the visible response exists with answered_seq pointing at it, or neither
// does. It returns the message's seq.
//
// The request must belong to the session, have purpose main and still be admitted; any other state,
// terminal or not, is ErrInvalidTransition and nothing is written. If the session has been fenced since
// admission the message is NOT stored: the envelope becomes 'unknown' (reason fenced_before_answer),
// that is committed, and ErrFenced is returned. T3 may refine this branch; until then it fails closed.
func (s *Store) AppendAnswered(ctx context.Context, sessionID, requestID string, m protocol.Message) (int64, error) {
	return s.appendAnswered(ctx, sessionID, requestID, m, "", nil, nil, nil)
}

// AppendAnsweredForRun is AppendAnswered bound to the run that sent the request. The answer is stored only while the
// owner's run and epoch still own the session and the request belongs to that run; then the owner's recovery owed is
// cleared in the same transaction. A superseded owner gets ErrRunSuperseded and nothing is written.
// displayThought is the accepted attempt's display-only stream, never part of m or a replay input.
// usage is the cumulative snapshot after metering the accepted request, not a delta to add on replay.
func (s *Store) AppendAnsweredForRun(ctx context.Context, owner RunOwner, requestID string, m protocol.Message, displayThought string, usage *protocol.Usage) (int64, error) {
	return s.appendAnswered(ctx, owner.SessionID, requestID, m, displayThought, &owner, usage, nil)
}

// AppendAnchoredAnswer accepts a main answer whose actual request switched to
// the latest Task State. Its assistant group can itself produce note receipts,
// so the new epoch starts at the answer, not at the following row.
func (s *Store) AppendAnchoredAnswer(ctx context.Context, owner RunOwner, requestID string, m protocol.Message, displayThought string, usage *protocol.Usage, version int64) (int64, error) {
	return s.appendAnswered(ctx, owner.SessionID, requestID, m, displayThought, &owner, usage, &version)
}

// appendAnswered stores an answer. A nil owner is the unbound form and clears no recovery contract.
func (s *Store) appendAnswered(ctx context.Context, sessionID, requestID string, m protocol.Message, displayThought string, owner *RunOwner, usage *protocol.Usage, anchor *int64) (int64, error) {
	if owner != nil {
		if err := checkID("session id", owner.SessionID); err != nil {
			return 0, err
		}
		if err := checkID("run id", owner.RunID); err != nil {
			return 0, err
		}
	}
	if m.Role != "assistant" {
		return 0, invalid("AppendAnswered stores an assistant message, not %q", m.Role)
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return 0, err
	}
	var counters []byte
	if usage != nil {
		counters, err = json.Marshal(usage)
		if err != nil {
			return 0, err
		}
	}
	var seq int64
	err = s.writeTx(ctx, func(conn *sql.Conn) error {
		purpose, state, err := loadRequestState(ctx, conn, sessionID, requestID)
		if err != nil {
			return err
		}
		if purpose != PurposeMain {
			return invalid("request %s has purpose %q: only a main request is answered by a message", requestID, purpose)
		}
		if state != RequestAdmitted {
			return transitionError(state, RequestAnswered)
		}
		if owner != nil {
			if err := checkAnswerOwner(ctx, conn, *owner, requestID); err != nil {
				return err
			}
		}
		epoch, fenced, err := consumerFence(ctx, conn, sessionID)
		if err != nil {
			return err
		}
		if !fenced {
			if err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM source_fences WHERE scope_kind='source' AND scope_ref='request:'||?)`, requestID).Scan(&fenced); err != nil {
				return err
			}
		}
		if !fenced {
			if err := checkDispatchOwner(ctx, conn, sessionID, owner); errors.Is(err, ErrFenced) {
				fenced = true
			} else if err != nil {
				return err
			}
		}
		if fenced {
			if err := settle(ctx, conn, requestID, RequestUnknown, ReasonFencedAnswer, nil, epoch); err != nil {
				return err
			}
			return commitThen{ErrFenced}
		}
		if seq, err = appendMessageRow(ctx, conn, sessionID, "assistant", raw, displayThought); err != nil {
			return err
		}
		at := now()
		res, err := conn.ExecContext(ctx,
			`UPDATE request_envelopes SET state = 'answered', answered_seq = ?, updated_at = ? WHERE request_id = ? AND state = 'admitted'`,
			seq, at, requestID)
		if err != nil {
			return err
		}
		if err := requireOne(res, requestID); err != nil {
			return err
		}
		if len(m.ToolCalls) == 0 {
			if role := verdictRole(m.Content); role != "" {
				if _, err = conn.ExecContext(ctx, `UPDATE sessions SET first_review_verdict_seq=? WHERE id=? AND agent_id=? AND first_review_verdict_seq IS NULL`, seq, sessionID, role); err != nil {
					return err
				}
			}
		}
		// Only the accepted envelope's suffix and explicitly pinned inputs count.
		if _, err := conn.ExecContext(ctx, `UPDATE steer_messages AS s SET observed_seq=?
			WHERE s.session_id=? AND s.applied_seq>=0 AND s.observed_seq IS NULL AND EXISTS (
			SELECT 1 FROM request_envelopes a WHERE a.request_id=? AND (`+steerExposureSQL+`))`, seq, sessionID, requestID); err != nil {
			return err
		}
		if owner == nil {
			return nil
		}
		if anchor != nil {
			res, err := conn.ExecContext(ctx, `UPDATE sessions SET context_base_version=?2,context_base_seq=?3
				WHERE id=?1 AND ?2=(SELECT coalesce(max(version),0) FROM task_states WHERE session_id=?1)`, sessionID, *anchor, seq)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n != 1 {
				return ErrTaskStateConflict
			}
		}
		if counters != nil {
			if _, err := conn.ExecContext(ctx, `UPDATE sessions SET usage_json=? WHERE id=?`, string(counters), sessionID); err != nil {
				return err
			}
		}
		// The owner's answer clears the recovery owed to its run and epoch. An ordinary answer writes nothing here.
		_, err = conn.ExecContext(ctx, `UPDATE sessions SET retry_contract_json = json_set(retry_contract_json, '$.pending', json('false'))
			WHERE id = ? AND run_epoch = ? AND current_run_id = ? AND status = 'running' AND retry_contract_json IS NOT NULL
			AND json_extract(retry_contract_json, '$.pending') = 1`, sessionID, owner.Epoch, owner.RunID)
		return err
	})
	if err != nil {
		return 0, err
	}
	return seq, nil
}

// Settlement moves an admitted request to its final state without a stored message.
type Settlement struct {
	To RequestState
	// Reason is a short machine code, required for failed and unknown.
	Reason string
	// Decision is the bounded result of an answered non-main request (for the Auto judge
	// {"level":"high"}): a flat JSON object of short strings, numbers and booleans, at most
	// MaxDecisionBytes. It is rejected for any other target state.
	Decision json.RawMessage
	// Retry, when non-nil, is the host's observation of a failed main request. It is applied to the owner's recovery
	// contract in the same transaction as the settlement. It is valid only for an unknown target: a request that was sent
	// and then failed is unknown, never failed.
	Retry *RetryObservation
}

// AuxiliaryAnswer records a numeric receipt on the request itself. SettleRequest's
// admitted-to-terminal transition commits the charge exactly once, even when the
// caller subsequently discards an unusable answer. Never reprice it on resume.
func AuxiliaryAnswer(u protocol.Usage, price *config.Cost) (Settlement, error) {
	receipt := struct {
		Prompt     int64    `json:"promptTokens"`
		Completion int64    `json:"completionTokens"`
		Total      int64    `json:"totalTokens"`
		Cached     int64    `json:"cachedTokens,omitempty"`
		CostUSD    *float64 `json:"costUsd,omitempty"`
	}{Prompt: u.PromptTokens, Completion: u.CompletionTokens, Total: max(u.TotalTokens, u.PromptTokens+u.CompletionTokens)}
	// As for main requests, legacy counters without input coverage are uncertain.
	// Only an exact catalog price is usable; estimates need no local token count.
	if u.InputUsage != nil {
		receipt.Cached = u.InputUsage.Read.Tokens
		receipt.CostUSD = ExactUsagePrice(u, price)
	}
	decision, err := json.Marshal(receipt)
	return Settlement{To: RequestAnswered, Decision: decision}, err
}

// ExactUsagePrice freezes the answering route's catalog price before a later
// configuration change. A missing price is distinct from a zero-cost response.
func ExactUsagePrice(u protocol.Usage, price *config.Cost) *float64 {
	if price != nil {
		if usd, exact := price.PriceUsage(u, 0, 0); exact && usd >= 0 && !math.IsInf(usd, 1) {
			return &usd
		}
	}
	return nil
}

// AuxiliaryCost is a session-wide snapshot, independent of main usage, steps and
// prompt calibration. Only proven pre-send failures can be ignored. An admitted,
// unknown, legacy or unpriced request makes the entire total unavailable.
func (s *Store) AuxiliaryCost(ctx context.Context, sessionID string) (float64, bool, error) {
	var total sql.NullFloat64
	err := s.db.QueryRowContext(ctx, `SELECT CASE WHEN count(*) = count(usd) THEN total(usd) END FROM (
		SELECT CASE WHEN state = 'answered' AND json_type(decision_json, '$.costUsd') IN ('integer','real')
			THEN json_extract(decision_json, '$.costUsd') END AS usd
		FROM request_envelopes WHERE session_id = ? AND purpose IN (?, ?, ?) AND state <> 'failed'
	)`, sessionID, PurposeCompaction, PurposeTitle, PurposeWatchdog).Scan(&total)
	return total.Float64, total.Valid, err
}

// SettleRequest ends an admitted request. The allowed moves are admitted -> unknown, admitted -> failed
// (only with proof of non-transmission) and, for a purpose other than main,
// admitted -> answered. Everything else is ErrInvalidTransition, in particular any move out of a
// terminal state and any move to answered of a main request, which AppendAnswered owns.
func (s *Store) SettleRequest(ctx context.Context, requestID string, st Settlement) error {
	if err := checkID("request id", requestID); err != nil {
		return err
	}
	if !st.To.valid() {
		return invalid("unknown target state %q", st.To)
	}
	switch st.To {
	case RequestFailed, RequestUnknown:
		if err := checkReason(st.Reason); err != nil {
			return err
		}
		if len(st.Decision) != 0 {
			return invalid("only an answered request carries a decision")
		}
		if st.Retry != nil {
			// A request that was sent and rejected or cut off is unknown, never failed: a retry observation records that.
			if st.To != RequestUnknown {
				return invalid("a retry observation is recorded only on an unknown settlement")
			}
			if err := validateRetryObservation(*st.Retry); err != nil {
				return err
			}
		}
	case RequestAnswered:
		if st.Reason != "" {
			return invalid("an answered request has no reason")
		}
		if st.Retry != nil {
			return invalid("an answered request carries no retry observation")
		}
		if err := checkDecision(st.Decision); err != nil {
			return err
		}
	}
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		var sessionID, purpose string
		var state RequestState
		if err := conn.QueryRowContext(ctx, `SELECT session_id, purpose, state FROM request_envelopes WHERE request_id = ?`, requestID).Scan(&sessionID, &purpose, &state); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrRequestNotFound
			}
			return err
		}
		if state != RequestAdmitted || st.To == RequestAdmitted {
			return transitionError(state, st.To)
		}
		if st.To == RequestAnswered && purpose == PurposeVision {
			return ErrInvalidTransition
		}
		if st.To == RequestAnswered && purpose == PurposeMain {
			return fmt.Errorf("%w: a main request is answered by AppendAnswered", ErrInvalidTransition)
		}
		epoch, _, err := consumerFence(ctx, conn, sessionID)
		if err != nil {
			return err
		}
		if st.Retry != nil {
			if err := applyRetryFor(ctx, conn, requestID, sessionID, purpose, *st.Retry); err != nil {
				return err
			}
		}
		if err := settle(ctx, conn, requestID, st.To, st.Reason, st.Decision, epoch); err != nil {
			return err
		}
		if st.To == RequestFailed {
			// Only this transition proves non-transmission. Failed envelopes
			// inserted directly by a fence never held a reservation.
			if _, err := conn.ExecContext(ctx, `UPDATE dispatch_tickets SET requests=requests-1 WHERE session_id=? AND state IN ('running','cancelled')`, sessionID); err != nil {
				return err
			}
			// Proven non-delivery: a request-only dependency must not fence this consumer
			// or its other children later. An unknown request may have been transmitted.
			if _, err := conn.ExecContext(ctx, `DELETE FROM derived_origins WHERE session_id=? AND
				kind='artifact' AND target_ref=? AND source_kind='session'`, sessionID, "view:"+requestID); err != nil {
				return err
			}
			return clearNoticeAckForRequest(ctx, conn, sessionID, requestID)
		}
		return nil
	})
}

// settle performs admitted -> to. The WHERE clause is the last line of defence: a row that is no longer
// admitted matches nothing and the caller's transaction fails.
func settle(ctx context.Context, q querier, requestID string, to RequestState, reason string, decision json.RawMessage, epoch int64) error {
	res, err := q.ExecContext(ctx,
		`UPDATE request_envelopes SET state = ?, reason = ?, decision_json = ?, fence_epoch = MAX(fence_epoch, ?), updated_at = ?
		 WHERE request_id = ? AND state = 'admitted'`,
		string(to), nullString(reason), nullDecision(decision), epoch, now(), requestID)
	if err != nil {
		return err
	}
	return requireOne(res, requestID)
}

func nullDecision(d json.RawMessage) any {
	if len(d) == 0 {
		return nil
	}
	return string(d)
}

func requireOne(res sql.Result, id string) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("%w: %s changed under the transaction", ErrInvalidTransition, id)
	}
	return nil
}

func transitionError(from, to RequestState) error {
	return fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, from, to)
}

// loadRequestState reads purpose and state of a request the session owns. A request of another
// session is reported as not found.
func loadRequestState(ctx context.Context, q rowQuerier, sessionID, requestID string) (purpose string, state RequestState, err error) {
	var owner string
	if err := q.QueryRowContext(ctx, `SELECT session_id, purpose, state FROM request_envelopes WHERE request_id = ?`, requestID).Scan(&owner, &purpose, &state); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", "", ErrRequestNotFound
		}
		return "", "", err
	}
	if owner != sessionID {
		return "", "", ErrRequestNotFound
	}
	return purpose, state, nil
}

// checkDecision accepts nothing but a small flat object, so a decision cannot carry a body.
func checkDecision(d json.RawMessage) error {
	if len(d) == 0 {
		return nil
	}
	if len(d) > MaxDecisionBytes {
		return invalid("decision exceeds %d bytes", MaxDecisionBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(d))
	dec.UseNumber()
	var fields map[string]any
	if err := dec.Decode(&fields); err != nil || fields == nil || dec.More() {
		return invalid("decision must be one JSON object")
	}
	for k, v := range fields {
		if !idRE.MatchString(k) {
			return invalid("decision key %q must match %s", k, idRE)
		}
		switch x := v.(type) {
		case bool, json.Number:
		case string:
			if len(x) > 32 || !idRE.MatchString(x) {
				return invalid("decision value of %q must be a short identifier", k)
			}
		default:
			return invalid("decision value of %q must be a string, number or boolean", k)
		}
	}
	return nil
}

const requestColumns = `request_id, session_id, COALESCE(run_id,''), COALESCE(step,0), COALESCE(attempt,0), purpose, state,
	first_seq, last_seq, prev_user_seq, last_assistant_seq, COALESCE(pending_input_digest,''), refs_json, COALESCE(tool_specs_digest,''),
	projection_version, lineage_complete, fence_epoch, answered_seq, COALESCE(decision_json,''), COALESCE(reason,''), created_at, updated_at, COALESCE(effort_json,''), prefix_evidence_json`

// Request returns one envelope, or ErrRequestNotFound.
func (s *Store) Request(ctx context.Context, requestID string) (RequestEnvelope, error) {
	var e RequestEnvelope
	var first, last, prev, lastAsst, answered sql.NullInt64
	var refs, decision, created, updated, effort string
	var prefix sql.NullString
	var complete int
	err := s.db.QueryRowContext(ctx, `SELECT `+requestColumns+` FROM request_envelopes WHERE request_id = ?`, requestID).Scan(
		&e.RequestID, &e.SessionID, &e.RunID, &e.Step, &e.Attempt, &e.Purpose, &e.State,
		&first, &last, &prev, &lastAsst, &e.PendingInputDigest, &refs, &e.ToolSpecsDigest,
		&e.ProjectionVersion, &complete, &e.FenceEpoch, &answered, &decision, &e.Reason, &created, &updated, &effort, &prefix)
	if errors.Is(err, sql.ErrNoRows) {
		return RequestEnvelope{}, ErrRequestNotFound
	}
	if err != nil {
		return RequestEnvelope{}, err
	}
	e.FirstSeq, e.LastSeq, e.PrevUserSeq, e.LastAssistantSeq, e.AnsweredSeq = int64Ptr(first), int64Ptr(last), int64Ptr(prev), int64Ptr(lastAsst), int64Ptr(answered)
	if err := json.Unmarshal([]byte(refs), &e.Refs); err != nil {
		return RequestEnvelope{}, err
	}
	if decision != "" {
		e.Decision = json.RawMessage(decision)
	}
	if effort != "" {
		var receipt RequestEffort
		if err := json.Unmarshal([]byte(effort), &receipt); err != nil || !receipt.valid() {
			return RequestEnvelope{}, invalid("invalid stored request effort")
		}
		e.Effort = &receipt
	}
	if prefix.Valid {
		e.Prefix, err = decodePrefixEvidence(prefix.String)
		if err != nil {
			return RequestEnvelope{}, err
		}
	}
	e.LineageComplete = complete == 1
	e.CreatedAt, e.UpdatedAt = parseTime(created), parseTime(updated)
	return e, nil
}

// A continuity splice conservatively exposes [source start, first_seq) as
// well as the physical suffix. A steer prefix exposes only instructions not
// yet answered at admission. Keep reporting and revocation identical.
const coversSourceSQL = `last_seq >= ? AND (first_seq <= ? OR EXISTS (
	SELECT 1 FROM json_each(request_envelopes.refs_json) CROSS JOIN (SELECT ? AS source_seq)
	WHERE (value GLOB 'v:history:*' AND CAST(substr(value,length('v:history:')+1) AS INTEGER) <= source_seq)
	OR (value GLOB 'v:steer:*' AND source_seq < CAST(substr(value,length('v:steer:')+1) AS INTEGER)
		AND EXISTS (SELECT 1 FROM steer_messages s WHERE s.session_id=request_envelopes.session_id
		AND s.applied_seq=source_seq AND (s.observed_seq IS NULL OR s.observed_seq>request_envelopes.last_seq)))))`

// RequestsExposing returns, in admission order, the ids of the session's requests that may have
// carried the transcript row seq to a provider: a main request whose window covers it, an
// auto_effort judge that saw it as context or as its stored input, or a judge whose pending input
// had contentDigest (the "sha256:<hex>" of the row's text; "" skips that match). A failed request
// was never sent and exposes nothing. A digest that matches a duplicate text over-reports, which is
// the safe direction (DATA §6 CR-AJ-1).
func (s *Store) RequestsExposing(ctx context.Context, sessionID string, seq int64, contentDigest string) ([]string, error) {
	if contentDigest != "" {
		if err := checkDigest("content digest", contentDigest); err != nil {
			return nil, err
		}
	}
	// Envelopes are inserted once, under the admission writer lock. The rowid follows that order;
	// formatted wall times need not sort chronologically, and request IDs are opaque.
	rows, err := s.db.QueryContext(ctx, `SELECT request_id FROM request_envelopes
		WHERE session_id = ? AND state <> ?
		  AND ((`+coversSourceSQL+`)
		    OR prev_user_seq = ? OR last_assistant_seq = ?
		    OR (? <> '' AND pending_input_digest = ?))
		ORDER BY rowid`,
		sessionID, string(RequestFailed), seq, seq, seq, seq, seq, contentDigest, contentDigest)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func int64Ptr(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	v := n.Int64
	return &v
}

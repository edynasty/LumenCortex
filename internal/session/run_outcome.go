package session

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/internal/diag"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/internal/verify"
)

// RunOutcome is the receipt of one terminal owner, not the thread's resolution.
// A missing receipt (including a crash before cleanup) proves nothing.
type RunOutcome struct {
	SessionID          string          `json:"sessionId"`
	RunID              string          `json:"runId"`
	RunEpoch           int64           `json:"runEpoch"`
	TaskCompleted      bool            `json:"taskCompleted"`
	VerificationPassed bool            `json:"verificationPassed"`
	DeliverySucceeded  bool            `json:"deliverySucceeded"`
	Coverage           string          `json:"coverage"`
	Facts              RunOutcomeFacts `json:"facts"`
}

// RunOutcomeFacts deliberately cannot carry a review, a diagnostic or Task State.
// Clean belongs to the original execution. A delivery retry cannot repair it.
type RunOutcomeFacts struct {
	Status      string                         `json:"status"`
	Clean       bool                           `json:"clean"`
	Delivery    string                         `json:"delivery,omitempty"`
	Levels      map[verify.Level]verify.Status `json:"levels,omitempty"`
	EvidenceIDs []string                       `json:"evidenceIds,omitempty"`
	Uncovered   []verify.ByteRange             `json:"uncovered,omitempty"`
	Gaps        []verify.Gap                   `json:"gaps,omitempty"`
	Links       []verify.Link                  `json:"links,omitempty"`
	Truncated   bool                           `json:"truncated,omitempty"`
}

var (
	outcomeEvidenceID = regexp.MustCompile(`^((exec|file|user|steer):[0-9a-f]{24}|review:rq-[0-9a-f]{32}|check:[A-Za-z0-9_.:-]+@eval:[1-9][0-9]*)$`)
	outcomeClaimID    = regexp.MustCompile(`^(final:|h|c)[0-9]+$`)
)

func evidenceID(id string) bool {
	return len(id) <= 128 && outcomeEvidenceID.MatchString(id) && diag.MaskSecrets(id) == id
}

// Host-assigned claim IDs, paths and free-form gap references need not be
// identifiers. Preserve equality without copying their contents into history.
func outcomeRef(ref string) string {
	if ref == "" || evidenceID(ref) || (len(ref) <= 32 && outcomeClaimID.MatchString(ref)) {
		return ref
	}
	sum := sha256.Sum256([]byte(ref))
	return "ref:" + hex.EncodeToString(sum[:12])
}

// ProjectOutcomeReport returns the durable evidence and verification decision.
// Bound both dimensions of the links. Even with maximum-length IDs the
// projection fits migration 0038's 64 KiB, including a later delivery retry.
func ProjectOutcomeReport(report verify.Report) (RunOutcomeFacts, bool) {
	var facts RunOutcomeFacts
	passed := report.Passed && report.Scope.Complete() && len(report.Gaps) == 0
	for level, status := range report.Levels {
		if !level.Valid() || !status.Valid() {
			passed = false
			continue
		}
		if facts.Levels == nil {
			facts.Levels = make(map[verify.Level]verify.Status)
		}
		facts.Levels[level] = status
		if status != verify.StatusPassed && (level == verify.LevelFinal || status != verify.StatusUnknown) {
			passed = false
		}
	}
	const maxIDs, maxLinks, maxGaps, maxRanges = 128, 64, 48, 32
	facts.Truncated = len(report.EvidenceIDs) > maxIDs || len(report.Links) > maxLinks || len(report.Gaps) > maxGaps || len(report.Scope.Uncovered) > maxRanges
	facts.Uncovered = report.Scope.Uncovered[:min(len(report.Scope.Uncovered), maxRanges)]
	var evidence bool
	for _, id := range report.EvidenceIDs[:min(len(report.EvidenceIDs), maxIDs)] {
		if !evidenceID(id) {
			continue
		}
		facts.EvidenceIDs = append(facts.EvidenceIDs, id)
		// An instruction alone is not an observation of work or a review.
		evidence = evidence || !(strings.HasPrefix(id, "user:") || strings.HasPrefix(id, "steer:"))
	}
	for _, gap := range report.Gaps[:min(len(report.Gaps), maxGaps)] {
		switch gap.Kind {
		case "check_failed", "constraint_unmet", "missing_diff", "missing_evidence", "invalid_artifact", "incomplete_coverage", "unverified_semantics", "unresolved_check", "review_blocked":
		default:
			gap.Kind = "unknown"
		}
		gap.Ref = outcomeRef(gap.Ref)
		facts.Gaps = append(facts.Gaps, gap)
	}
	remaining := maxIDs
	for _, link := range report.Links[:min(len(report.Links), maxLinks)] {
		if link.ClaimID == "" {
			continue
		}
		out := verify.Link{ClaimID: outcomeRef(link.ClaimID)}
		if len(link.Evidence) > remaining {
			facts.Truncated = true
		}
		for _, id := range link.Evidence[:min(remaining, len(link.Evidence))] {
			remaining--
			if evidenceID(id) {
				out.Evidence = append(out.Evidence, id)
			}
		}
		if len(out.Evidence) != 0 {
			facts.Links = append(facts.Links, out)
		}
	}
	return facts, passed && evidence
}

// BindsClaims checks the gate's exact claim witnesses, not just the host's
// confirmation status. A link to a Final statement cannot cover a host claim.
func (f RunOutcomeFacts) BindsClaims(claims []verify.Claim, fingerprint string) bool {
	bound := 0
	for _, link := range f.Links {
		if !strings.HasPrefix(link.ClaimID, "final:") {
			bound++
		}
	}
	for _, c := range claims {
		if !c.CountsAsRequired() {
			continue
		}
		if f.Truncated || fingerprint == "" || c.Fingerprint != fingerprint || len(c.Evidence) == 0 ||
			(c.Status != verify.ClaimConfirmed && c.Status != verify.ClaimRevalidated) {
			return false
		}
		id := outcomeRef(c.ID)
		if !slices.ContainsFunc(f.Links, func(l verify.Link) bool {
			return l.ClaimID == id && slices.Equal(l.Evidence, c.Evidence)
		}) {
			return false
		}
		for _, ref := range c.Evidence {
			if !slices.Contains(f.EvidenceIDs, ref) {
				return false
			}
		}
		bound--
	}
	return bound == 0
}

// RunOutcome resolves epoch zero against the session in the same snapshot as
// the receipt and source fence. Never fall back to the latest recorded epoch.
func (s *Store) RunOutcome(ctx context.Context, id string, epoch int64) (RunOutcome, error) {
	if epoch < 0 {
		return RunOutcome{}, ErrInvalid
	}
	var out RunOutcome
	var raw []byte
	var fenced bool
	err := s.db.QueryRowContext(ctx, `SELECT o.session_id,o.run_id,o.run_epoch,o.task_completed,
		o.verification_passed,o.delivery_succeeded,o.coverage,o.facts_json,
		EXISTS(SELECT 1 FROM source_fences WHERE scope_kind='session' AND scope_ref=s.id)
		FROM sessions s JOIN session_run_outcomes o ON o.session_id=s.id
		AND o.run_epoch=CASE WHEN ?2=0 THEN s.run_epoch ELSE ?2 END
		WHERE s.id=?1 AND (o.run_epoch<s.run_epoch OR (o.run_epoch=s.run_epoch AND o.run_id=s.current_run_id
			AND s.status=json_extract(o.facts_json,'$.status')))`, id, epoch).
		Scan(&out.SessionID, &out.RunID, &out.RunEpoch, &out.TaskCompleted, &out.VerificationPassed, &out.DeliverySucceeded, &out.Coverage, &raw, &fenced)
	if errors.Is(err, sql.ErrNoRows) {
		return RunOutcome{}, ErrNotFound
	}
	if err != nil {
		return RunOutcome{}, err
	}
	if fenced {
		return RunOutcome{}, ErrFenced
	}
	if err := json.Unmarshal(raw, &out.Facts); err != nil {
		return RunOutcome{}, err
	}
	return out, nil
}

func requireOutcomeOwner(ctx context.Context, conn *sql.Conn, owner RunOwner, status string) error {
	if owner.Epoch <= 0 || owner.RunID == "" {
		return ErrRunSuperseded
	}
	var current bool
	if err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sessions WHERE id=? AND run_epoch=? AND current_run_id=? AND status=?)`, owner.SessionID, owner.Epoch, owner.RunID, status).Scan(&current); err != nil {
		return err
	}
	if !current {
		return ErrRunSuperseded
	}
	if _, fenced, err := consumerFence(ctx, conn, owner.SessionID); err != nil {
		return err
	} else if fenced {
		return ErrFenced
	}
	return nil
}

const outcomePendingSQL = `SELECT
		(?3>=0 AND ?3<>COALESCE((SELECT MAX(version) FROM task_states WHERE session_id=?1),0))
		OR EXISTS(SELECT 1 FROM steer_messages WHERE session_id=?1 AND applied_at='')
		OR EXISTS(SELECT 1 FROM steer_messages WHERE session_id=?1 AND applied_seq>=0 AND observed_seq IS NULL)
		OR EXISTS(SELECT 1 FROM jobs WHERE session_id=?1 AND (state IN ('queued','running') OR (run_id=?2 AND state='outcome_unknown')))
		OR EXISTS(SELECT 1 FROM request_envelopes WHERE session_id=?1 AND state='admitted' AND purpose<>?4)
		OR EXISTS(SELECT 1 FROM derived_origins INDEXED BY idx_execution_unsettled WHERE session_id=?1 AND kind='execution' AND outcome='admitted')
		OR EXISTS(SELECT 1 FROM task_state_inbox INDEXED BY idx_task_state_inbox_edits WHERE session_id=?1 AND notification_id IS NULL)
		OR EXISTS(SELECT 1` + unsettledMarks + `)`

// Run ownership is necessary but not sufficient: an inbox edit, job or Steer
// can commit without the run lock. Check these in the receipt writer itself.
func outcomeSettled(ctx context.Context, conn *sql.Conn, owner RunOwner, version int64) (bool, error) {
	var pending bool
	err := conn.QueryRowContext(ctx, outcomePendingSQL, owner.SessionID, owner.RunID, version, PurposeTitle).Scan(&pending)
	return !pending, err
}

// RecordRunOutcome accepts one receipt after the terminal write. Only a
// delivery retry can change its delivery fields, never the execution baseline.
func (s *Store) RecordRunOutcome(ctx context.Context, owner RunOwner, status string, report verify.Report, delivery string, clean bool, version int64) (RunOutcome, error) {
	switch status {
	case "completed", "failed", "interrupted", "waiting_gate":
	default:
		return RunOutcome{}, ErrInvalidTransition
	}
	switch delivery {
	case "", taskstate.DeliveryPending, taskstate.DeliveryVerified, taskstate.DeliveryFailed, taskstate.DeliveryUnavailable:
	default:
		return RunOutcome{}, ErrInvalid
	}
	facts, verified := ProjectOutcomeReport(report)
	facts.Status, facts.Clean, facts.Delivery = status, clean, delivery
	out := RunOutcome{SessionID: owner.SessionID, RunID: owner.RunID, RunEpoch: owner.Epoch, TaskCompleted: status == "completed", VerificationPassed: verified, Facts: facts}
	switch report.Scope.Coverage {
	case verify.CoverageFull, verify.CoverageChunked, verify.CoveragePartial:
		out.Coverage = report.Scope.Coverage
	}
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		if err := requireOutcomeOwner(ctx, conn, owner, status); err != nil {
			return err
		}
		if out.Facts.Clean && out.TaskCompleted {
			settled, err := outcomeSettled(ctx, conn, owner, version)
			if err != nil {
				return err
			}
			out.Facts.Clean = settled
		}
		artifact := delivery == "" && facts.Levels[verify.LevelArtifact] == verify.StatusPassed &&
			slices.ContainsFunc(facts.EvidenceIDs, func(id string) bool { return strings.HasPrefix(id, "file:") })
		out.DeliverySucceeded = out.TaskCompleted && verified && out.Facts.Clean && (delivery == taskstate.DeliveryVerified || artifact)
		raw, err := json.Marshal(out.Facts)
		if err != nil {
			return err
		}
		return updateOne(ctx, conn, `INSERT INTO session_run_outcomes(session_id,run_id,run_epoch,task_completed,verification_passed,delivery_succeeded,coverage,facts_json)
			VALUES(?,?,?,?,?,?,?,?)`, []any{owner.SessionID, owner.RunID, owner.Epoch, out.TaskCompleted, verified, out.DeliverySucceeded, out.Coverage, string(raw)})
	})
	if err != nil {
		return RunOutcome{}, err
	}
	return out, nil
}

// PutDeliveryState withdraws an earlier positive receipt atomically with the
// pending Task State, then settles both together. UPDATE (never UPSERT) is
// essential: neither a crashed initial settlement nor a legacy run supplies a
// verification/cleanup baseline for a delivery-only retry.
func (s *Store) PutDeliveryState(ctx context.Context, owner RunOwner, w TaskStateWrite, status string, gatesClear bool) (int64, error) {
	if err := w.validateEdges(); err != nil {
		return 0, err
	}
	switch status {
	case taskstate.DeliveryPending, taskstate.DeliveryVerified, taskstate.DeliveryFailed, taskstate.DeliveryUnavailable:
	default:
		return 0, ErrInvalid
	}
	var version int64
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		if err := requireOutcomeOwner(ctx, conn, owner, "completed"); err != nil {
			return err
		}
		var err error
		version, err = putTaskState(ctx, conn, owner.SessionID, w)
		if err != nil {
			return err
		}
		promote := gatesClear && status == taskstate.DeliveryVerified
		if promote {
			promote, err = outcomeSettled(ctx, conn, owner, version)
			if err != nil {
				return err
			}
		}
		err = updateOne(ctx, conn, `UPDATE session_run_outcomes SET
			delivery_succeeded=CASE WHEN ?1 AND task_completed AND verification_passed AND json_extract(facts_json,'$.clean')=1
				AND json_extract(facts_json,'$.delivery')='pending' THEN 1 ELSE 0 END,
			facts_json=json_set(facts_json,'$.delivery',?2)
			WHERE session_id=?3 AND run_epoch=?4 AND run_id=?5 AND json_type(facts_json,'$.delivery')='text'`, []any{promote, status, owner.SessionID, owner.Epoch, owner.RunID})
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		// Zero changes is normal before the initial receipt. It must not
		// permit a skipped UPDATE to expose a stale positive during a retry.
		var exists bool
		if err := conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM session_run_outcomes WHERE session_id=? AND run_epoch=?)`, owner.SessionID, owner.Epoch).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return ErrInvalidTransition
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return version, nil
}

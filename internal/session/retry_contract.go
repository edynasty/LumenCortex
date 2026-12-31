package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

// ErrRecoveryLimit refuses a recovery charge once the session's contract has no allowance left.
var ErrRecoveryLimit = errors.New("recovery allowance is exhausted")

// ErrRecoveryCharged refuses a second charge of the same admitted request. It never authorizes a second dispatch.
var ErrRecoveryCharged = errors.New("recovery request was already charged")

const (
	maxRetryContractRefs = 64
	// A full history can hold a cache, retention and tier refusal for each candidate.
	maxOptionRefusals = 3 * maxRetryContractRefs
)

// OptionRefusal is one explicit refusal on a specific wire route. Reason
// identifies the parameter. Cache markers are present or absent (never store
// the affinity key); retention and service tier have a specific sent value.
type OptionRefusal struct {
	Route  string          `json:"route"`
	Reason protocol.Reason `json:"reason"`
	Value  string          `json:"value,omitempty"`
}

func (o OptionRefusal) valid() bool {
	if !digestRE.MatchString(o.Route) {
		return false
	}
	switch o.Reason {
	case protocol.ReasonCacheUnsupported:
		return o.Value == ""
	case protocol.ReasonRetentionUnsupported:
		return o.Value == "1h" || o.Value == "24h"
	case protocol.ReasonServiceTierUnsupported:
		return validRefusedTier(o.Value)
	}
	return false
}

// RetryContract is the session's durable recovery allowance: how many recovery requests its contract admits, how
// many it has spent, whether a recovery is owed after an availability failure, the explicit provider not-before
// instants per model, and explicit cache and tier refusals. It holds no provider text, request or reasoning.
type RetryContract struct {
	Limit     int                           `json:"limit"`
	Used      int                           `json:"used"`
	Pending   bool                          `json:"pending,omitempty"`
	NotBefore map[config.ModelRef]time.Time `json:"notBefore,omitempty"`
	Refusals  []OptionRefusal               `json:"optionRefusals,omitempty"`
}

// RetryObservation is the host's bounded report of a failed main request: the owner it was sent for, the model it
// went to, and what the provider said in typed form. It is applied in the settlement transaction.
type RetryObservation struct {
	Owner            RunOwner
	Model            config.ModelRef
	AvailableFailure bool
	NotBefore        time.Time
	Refusal          OptionRefusal
}

// validate checks the contract's bounds: non-negative counts, and model keys that split into a bounded provider id
// and model key with printable characters only.
func (c RetryContract) validate() error {
	if c.Limit < 0 || c.Used < 0 {
		return invalid("retry contract limit %d and used %d must not be negative", c.Limit, c.Used)
	}
	if len(c.NotBefore) > maxRetryContractRefs {
		return invalid("retry contract records at most %d models", maxRetryContractRefs)
	}
	for ref := range c.NotBefore {
		if err := checkRetryRef(ref); err != nil {
			return err
		}
	}
	if len(c.Refusals) > maxOptionRefusals {
		return invalid("retry contract records at most %d option refusals", maxOptionRefusals)
	}
	seen := make(map[OptionRefusal]bool, len(c.Refusals))
	for _, option := range c.Refusals {
		if !option.valid() || seen[option] {
			return invalid("invalid or duplicate refused option")
		}
		seen[option] = true
	}
	return nil
}

// Older records could not prove which endpoint rejected an option. Validate
// their original bounds, but never transfer those hints to a resolved route.
type storedRetryContract struct {
	RetryContract
	CacheOff      map[config.ModelRef]bool     `json:"cacheOff,omitempty"`
	RetentionOff  map[config.ModelRef]bool     `json:"retentionOff,omitempty"`
	TierOff       map[config.ModelRef][]string `json:"tierOffByValue,omitempty"`
	LegacyTierOff map[config.ModelRef]bool     `json:"tierOff,omitempty"`
}

func (c storedRetryContract) validate() error {
	if len(c.CacheOff) > maxRetryContractRefs || len(c.RetentionOff) > maxRetryContractRefs || len(c.TierOff)+len(c.LegacyTierOff) > maxRetryContractRefs {
		return invalid("retry contract records at most %d models", maxRetryContractRefs)
	}
	for ref, tiers := range c.TierOff {
		if err := checkRetryRef(ref); err != nil {
			return err
		}
		for i, tier := range tiers {
			if !validRefusedTier(tier) || slices.Contains(tiers[:i], tier) {
				return invalid("invalid or duplicate refused service tier")
			}
		}
	}
	for _, refusals := range []map[config.ModelRef]bool{c.CacheOff, c.RetentionOff, c.LegacyTierOff} {
		for ref := range refusals {
			if err := checkRetryRef(ref); err != nil {
				return err
			}
		}
	}
	return c.RetryContract.validate()
}

// All current wire tiers are in the OpenAI set, including Anthropic's
// priority (sent as speed=fast). Neither inheritance nor none sends an option.
func validRefusedTier(tier string) bool {
	return tier != "" && tier != "none" && config.ValidateServiceTier(config.PackageOpenAICompatible, tier) == nil
}

func checkRetryRef(ref config.ModelRef) error {
	provider, model, ok := ref.Split()
	if !ok || !utf8.ValidString(string(ref)) || provider == "" || model == "" || len(provider) > config.MaxProviderIDBytes || len(model) > config.MaxModelKeyBytes ||
		strings.IndexFunc(string(ref), func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return invalid("retry contract model %q is not a bounded catalog reference", ref)
	}
	return nil
}

// encode returns the contract's JSON, validated and within the column bound.
func (c RetryContract) encode() (string, error) {
	if err := c.validate(); err != nil {
		return "", err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	// Long escaped cooldown keys can fill the column. Optional wire hints
	// must never prevent charging or settlement.
	if len(raw) > 65536 && len(c.Refusals) > 0 {
		c.Refusals = nil
		return c.encode()
	}
	if len(raw) > 65536 {
		return "", invalid("retry contract exceeds 65536 bytes")
	}
	return string(raw), nil
}

// decodeRetryContract reads a stored contract. Unknown keys and invalid bounds are errors, never a silent nil.
func decodeRetryContract(raw string) (*RetryContract, error) {
	if len(raw) > 65536 {
		return nil, invalid("stored retry contract exceeds 65536 bytes")
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	var c storedRetryContract
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("stored retry contract: %w", err)
	}
	if strings.TrimSpace(raw[dec.InputOffset():]) != "" {
		return nil, invalid("stored retry contract contains trailing data")
	}
	if err := c.validate(); err != nil {
		return nil, fmt.Errorf("stored retry contract: %w", err)
	}
	return &c.RetryContract, nil
}

// checkAnswerOwner refuses an answer of requestID that the owner's run no longer owns: the session must name the
// owner's run and epoch while running, and the request must belong to that run.
func checkAnswerOwner(ctx context.Context, conn *sql.Conn, owner RunOwner, requestID string) error {
	var epoch int64
	var current, status, reqRun string
	err := conn.QueryRowContext(ctx, `SELECT run_epoch, current_run_id, status FROM sessions WHERE id = ?`, owner.SessionID).Scan(&epoch, &current, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if owner.RunID == "" || epoch != owner.Epoch || current != owner.RunID || status != "running" {
		return ErrRunSuperseded
	}
	if err := conn.QueryRowContext(ctx, `SELECT COALESCE(run_id, '') FROM request_envelopes WHERE request_id = ?`, requestID).Scan(&reqRun); err != nil {
		return err
	}
	if reqRun != owner.RunID {
		return ErrRunSuperseded
	}
	return nil
}

// ownedRetryContract reads the contract of the session as owner, which must still be the session's current run.
// A superseded owner, a non-running session or a fenced session is refused and nothing is read further.
func ownedRetryContract(ctx context.Context, conn *sql.Conn, owner RunOwner) (*RetryContract, error) {
	var epoch int64
	var current, status string
	var raw sql.NullString
	err := conn.QueryRowContext(ctx, `SELECT run_epoch, current_run_id, status, retry_contract_json FROM sessions WHERE id = ?`,
		owner.SessionID).Scan(&epoch, &current, &status, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if owner.RunID == "" || epoch != owner.Epoch || current != owner.RunID || status != "running" {
		return nil, ErrRunSuperseded
	}
	if _, fenced, err := consumerFence(ctx, conn, owner.SessionID); err != nil {
		return nil, err
	} else if fenced {
		return nil, ErrFenced
	}
	if !raw.Valid {
		return nil, nil
	}
	return decodeRetryContract(raw.String)
}

// writeOwnedRetryContract stores the contract for owner in the caller's transaction. The write is refused unless the
// session still names owner's run and epoch, so a superseded run cannot change the allowance.
func writeOwnedRetryContract(ctx context.Context, conn *sql.Conn, owner RunOwner, c RetryContract) error {
	raw, err := c.encode()
	if err != nil {
		return err
	}
	res, err := conn.ExecContext(ctx, `UPDATE sessions SET retry_contract_json = ?, updated_at = ?
		WHERE id = ? AND run_epoch = ? AND current_run_id = ? AND status = 'running'`,
		raw, now(), owner.SessionID, owner.Epoch, owner.RunID)
	if err != nil {
		return err
	}
	return requireOne(res, owner.SessionID)
}

// ChargeRecovery spends one recovery from the owner's contract for the admitted main request requestID, in one
// transaction with the envelope's charge flag. It is called once per request, immediately before the provider is
// called. A repeated charge returns ErrRecoveryCharged; the caller must not dispatch on it.
func (s *Store) ChargeRecovery(ctx context.Context, owner RunOwner, requestID string) error {
	if err := checkID("session id", owner.SessionID); err != nil {
		return err
	}
	if err := checkID("run id", owner.RunID); err != nil {
		return err
	}
	if err := checkID("request id", requestID); err != nil {
		return err
	}
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		contract, err := ownedRetryContract(ctx, conn, owner)
		if err != nil {
			return err
		}
		if contract == nil {
			return invalid("session %s has no retry contract to charge", owner.SessionID)
		}
		var sessionID, runID, purpose, state string
		var charged int
		err = conn.QueryRowContext(ctx, `SELECT session_id, COALESCE(run_id, ''), purpose, state, recovery_charged FROM request_envelopes WHERE request_id = ?`,
			requestID).Scan(&sessionID, &runID, &purpose, &state, &charged)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrRequestNotFound
		}
		if err != nil {
			return err
		}
		if sessionID != owner.SessionID || runID != owner.RunID || purpose != PurposeMain || state != string(RequestAdmitted) {
			return ErrRunSuperseded
		}
		if charged == 1 {
			return ErrRecoveryCharged
		}
		if contract.Used >= contract.Limit {
			return ErrRecoveryLimit
		}
		// Every member pays the pinned top-level generation, including the root.
		// One writer wins the last shared credit before any caller may dispatch.
		shared, err := conn.ExecContext(ctx, `UPDATE retry_allowances SET used=used+1 WHERE (root_id,generation)=(SELECT root_id,generation FROM retry_members WHERE session_id=?) AND used<ceiling`, owner.SessionID)
		if err != nil {
			return err
		}
		if n, err := shared.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return ErrRecoveryLimit
		}
		res, err := conn.ExecContext(ctx, `UPDATE request_envelopes SET recovery_charged = 1, updated_at = ?
			WHERE request_id = ? AND session_id = ? AND run_id = ? AND purpose = 'main' AND state = 'admitted' AND recovery_charged = 0`,
			now(), requestID, owner.SessionID, owner.RunID)
		if err != nil {
			return err
		}
		if err := requireOne(res, requestID); err != nil {
			return err
		}
		contract.Used++
		contract.Pending = true
		return writeOwnedRetryContract(ctx, conn, owner, *contract)
	})
}

// applyRetryObservation folds a host observation of a failed main request into the owner's contract. An availability
// failure owes a recovery and may set an explicit not-before instant for the model; option refusals record only
// the rejected option. Neither spends an allowance.
func applyRetryObservation(c *RetryContract, obs RetryObservation) {
	if obs.AvailableFailure {
		c.Pending = true
		if !obs.NotBefore.IsZero() {
			if c.NotBefore == nil {
				c.NotBefore = map[config.ModelRef]time.Time{}
			}
			if obs.NotBefore.After(c.NotBefore[obs.Model]) {
				c.NotBefore[obs.Model] = obs.NotBefore
			}
		}
	}
	if !obs.AvailableFailure && !slices.Contains(c.Refusals, obs.Refusal) {
		// Evict only the oldest optional hint, never a cooldown or charge.
		if len(c.Refusals) == maxOptionRefusals {
			c.Refusals = slices.Delete(c.Refusals, 0, 1)
		}
		c.Refusals = append(c.Refusals, obs.Refusal)
	}
}

// validateRetryObservation checks the bounded shape of a host observation before it is applied.
func validateRetryObservation(obs RetryObservation) error {
	if err := checkID("session id", obs.Owner.SessionID); err != nil {
		return err
	}
	if err := checkID("run id", obs.Owner.RunID); err != nil {
		return err
	}
	if obs.AvailableFailure {
		if obs.Refusal != (OptionRefusal{}) {
			return invalid("an availability failure cannot also refuse an option")
		}
	} else if !obs.Refusal.valid() || !obs.NotBefore.IsZero() {
		return invalid("expected a route-bound parameter refusal without a cooldown")
	}
	return checkRetryRef(obs.Model)
}

// nextRetryContract starts a fresh allowance for a new session or explicit input after a completed or
// interrupted top-level turn. A resume, model switch alone or child keeps the spent allowance and can
// only narrow the limit. Unexpired provider cooldowns survive even a fresh turn.
func nextRetryContract(ctx context.Context, conn *sql.Conn, current Session, admission RunAdmission, start RunStart, at time.Time) (RetryContract, error) {
	limit := *start.RetryLimit
	if limit < 0 {
		return RetryContract{}, invalid("retry limit %d must not be negative", limit)
	}
	topLevel := admission.ParentID == ""
	if topLevel {
		var one int
		switch err := conn.QueryRowContext(ctx, `SELECT 1 FROM session_relations WHERE child_session_id = ?`, current.ID).Scan(&one); {
		case err == nil:
			topLevel = false
		case !errors.Is(err, sql.ErrNoRows):
			return RetryContract{}, err
		}
	}
	if topLevel {
		child, err := hasSubagentMetadata(current.Metadata)
		if err != nil {
			return RetryContract{}, err
		}
		topLevel = !child
	}
	freshTurn := topLevel && start.Input != nil && (current.Status == "completed" || current.Status == "interrupted")
	var next RetryContract
	switch {
	case current.Retry == nil && !freshTurn && executedBefore(current):
		// A session that ran before any contract existed has unrecorded counts: Limit and Used stay zero. Pending is set
		// only by a persisted availability stop, or by a last main request that may have been dispatched and not answered.
		next = RetryContract{}
		if current.Status == "interrupted" || current.Status == "running" {
			var cause struct {
				Kind string `json:"kind"`
			}
			if len(current.Error) > 0 {
				if err := json.Unmarshal(current.Error, &cause); err != nil {
					return RetryContract{}, err
				}
			}
			next.Pending = cause.Kind == "provider:availability"
			if !next.Pending {
				var state string
				err := conn.QueryRowContext(ctx, `SELECT state FROM request_envelopes WHERE session_id = ? AND purpose = 'main' AND state != 'failed' ORDER BY rowid DESC LIMIT 1`, current.ID).Scan(&state)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return RetryContract{}, err
				}
				next.Pending = state == string(RequestAdmitted) || state == string(RequestUnknown)
			}
		}
	case current.Retry == nil:
		next = RetryContract{Limit: limit}
	case freshTurn:
		// Only the allowance resets. Provider cooldowns and option refusals
		// belong to the session, not to the turn that observed them.
		next = *current.Retry
		next.Limit, next.Used, next.Pending = limit, 0, false
	default:
		next = *current.Retry
		if limit < next.Limit {
			next.Limit = limit
		}
	}
	for ref, until := range next.NotBefore {
		if !until.After(at) {
			delete(next.NotBefore, ref)
		}
	}
	if len(next.NotBefore) == 0 {
		next.NotBefore = nil
	}
	if err := bindSharedAllowance(ctx, conn, current, topLevel, freshTurn, &next); err != nil {
		return RetryContract{}, err
	}
	return next, nil
}

func bindSharedAllowance(ctx context.Context, conn *sql.Conn, current Session, root, fresh bool, next *RetryContract) error {
	var generation int64
	var ceiling, used int
	err := conn.QueryRowContext(ctx, `SELECT a.generation,a.ceiling,a.used FROM retry_members m JOIN retry_allowances a USING(root_id,generation) WHERE m.session_id=?`, current.ID).Scan(&generation, &ceiling, &used)
	missing := errors.Is(err, sql.ErrNoRows)
	if err != nil && !missing {
		return err
	}
	if !root {
		// No parent contract at reservation (legacy or host-created parent): no
		// independent child allowance. The ordinary first request remains valid.
		if missing {
			next.Limit = 0
		}
		return nil
	}
	if !fresh && !missing {
		_, err = conn.ExecContext(ctx, `UPDATE retry_allowances SET ceiling=min(ceiling,?) WHERE root_id=? AND generation=?`, next.Limit, current.ID, generation)
		next.Used = used
		next.Limit = min(next.Limit, ceiling)
		return err
	}
	_, err = conn.ExecContext(ctx, `INSERT INTO retry_allowances(root_id,generation,ceiling,used) VALUES(?,?,?,?)`, current.ID, current.RunEpoch+1, next.Limit, next.Used)
	if err != nil {
		return err
	}
	_, err = conn.ExecContext(ctx, `INSERT INTO retry_members(session_id,root_id,generation) VALUES(?,?,?) ON CONFLICT(session_id) DO UPDATE SET generation=excluded.generation`, current.ID, current.ID, current.RunEpoch+1)
	if err != nil {
		return err
	}
	if !fresh {
		return nil
	}
	_, err = conn.ExecContext(ctx, `DELETE FROM retry_allowances WHERE root_id=? AND NOT EXISTS(SELECT 1 FROM retry_members m WHERE m.root_id=retry_allowances.root_id AND m.generation=retry_allowances.generation)`, current.ID)
	return err
}

// applyRetryFor applies a host observation of the main request requestID to the contract of the request's owner, in the
// caller's transaction. A request that belongs to another run, or another session, is refused.
func applyRetryFor(ctx context.Context, conn *sql.Conn, requestID, sessionID, purpose string, obs RetryObservation) error {
	if obs.Owner.SessionID != sessionID {
		return ErrRunSuperseded
	}
	if purpose != PurposeMain {
		return invalid("only a main request carries a retry observation")
	}
	var runID string
	var route sql.NullString
	if err := conn.QueryRowContext(ctx, `SELECT COALESCE(run_id, ''), json_extract(prefix_evidence_json, '$.shape.route')
		FROM request_envelopes WHERE request_id = ?`, requestID).Scan(&runID, &route); err != nil {
		return err
	}
	if runID != obs.Owner.RunID {
		return ErrRunSuperseded
	}
	if !obs.AvailableFailure && route.Valid && obs.Refusal.Route != route.String {
		return invalid("refused option does not match the admitted route")
	}
	contract, err := ownedRetryContract(ctx, conn, obs.Owner)
	if err != nil {
		return err
	}
	if contract == nil {
		return invalid("session %s has no retry contract to observe", sessionID)
	}
	applyRetryObservation(contract, obs)
	return writeOwnedRetryContract(ctx, conn, obs.Owner, *contract)
}

// executedBefore reports whether the session has run or ended a run, which a fresh session never has.
func executedBefore(s Session) bool {
	switch s.Status {
	case "interrupted", "running", "failed", "completed":
		return true
	}
	return s.RunEpoch > 0
}

// hasSubagentMetadata reports whether the session's metadata carries the child-session marker, written once when a
// child is created. A child is never a top-level conversation.
func hasSubagentMetadata(raw json.RawMessage) (bool, error) {
	if len(raw) == 0 {
		return false, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return false, fmt.Errorf("session metadata: %w", err)
	}
	_, ok := fields[MetadataKeySubagent]
	return ok, nil
}

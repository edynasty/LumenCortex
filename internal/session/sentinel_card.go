package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// CardSpec is plain display data. References select a closed Core transition,
// never a tool, capability, free-form answer, or callback supplied by a model.
type CardSpec struct {
	Kind             string       `json:"kind"`
	Title            string       `json:"title"`
	Message          string       `json:"message,omitempty"`
	ActionRef        string       `json:"actionRef,omitempty"`
	ConfirmLabel     string       `json:"confirmLabel,omitempty"`
	CancelLabel      string       `json:"cancelLabel,omitempty"`
	Options          []CardOption `json:"options,omitempty"`
	ExpiresInSeconds int64        `json:"expiresInSeconds"`
}

type CardOption struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	ActionRef string `json:"actionRef,omitempty"`
}

type Card struct {
	ID, BotID, BindingID, GoalID, TurnID, SessionID, State, Digest              string
	ChoiceID, DecisionID, ContinuationID, ContinuationState, ContinuationTurnID string
	Revision, AuthorityRevision, ExpiresMS                                      int64
	Spec                                                                        CardSpec
}

var cardMarkup = regexp.MustCompile(`(?i)<[!/?a-z]|[a-z][a-z0-9+.-]*://|(?:javascript|data|file):`)

func cardLabel(s string) bool {
	return len(s) <= 480 && utf8.RuneCountInString(s) <= 120 && strings.TrimSpace(s) != "" && !strings.ContainsRune(s, '\n') && !cardMarkup.MatchString(s)
}

func cardAction(ref string) (string, error) {
	switch ref {
	case "":
		return "action:continue", nil
	case "action:continue", "action:pause", "action:reject":
		return ref, nil
	default:
		return "", ErrInvalid
	}
}

func parseCard(raw json.RawMessage) (CardSpec, error) {
	// Presence matters: zero expiry is not a request for the default, and
	// confirm-only fields, even empty ones, aren't part of a choice.
	var in struct {
		Kind         string       `json:"kind"`
		Title        string       `json:"title"`
		Message      string       `json:"message"`
		Options      []CardOption `json:"options"`
		ActionRef    *string      `json:"actionRef"`
		ConfirmLabel *string      `json:"confirmLabel"`
		CancelLabel  *string      `json:"cancelLabel"`
		TTL          *int64       `json:"expiresInSeconds"`
	}
	if decodeSentinel(raw, &in) != nil || !cardLabel(in.Title) || len(in.Message) > 4096 || cardMarkup.MatchString(in.Message) {
		return CardSpec{}, ErrInvalid
	}
	p := CardSpec{Kind: in.Kind, Title: in.Title, Message: in.Message, Options: in.Options, ExpiresInSeconds: 86400}
	if in.TTL != nil {
		if *in.TTL < 60 || *in.TTL > 604800 {
			return CardSpec{}, ErrInvalid
		}
		p.ExpiresInSeconds = *in.TTL
	}
	switch p.Kind {
	case "confirm":
		if p.Options != nil {
			return CardSpec{}, ErrInvalid
		}
		if in.ActionRef != nil {
			p.ActionRef = *in.ActionRef
		}
		var err error
		if p.ActionRef, err = cardAction(p.ActionRef); err != nil {
			return CardSpec{}, err
		}
		if in.ConfirmLabel != nil {
			if !cardLabel(*in.ConfirmLabel) {
				return CardSpec{}, ErrInvalid
			}
			p.ConfirmLabel = *in.ConfirmLabel
		}
		if in.CancelLabel != nil {
			if !cardLabel(*in.CancelLabel) {
				return CardSpec{}, ErrInvalid
			}
			p.CancelLabel = *in.CancelLabel
		}
	case "choice":
		if len(p.Options) < 2 || len(p.Options) > 8 || in.ActionRef != nil || in.ConfirmLabel != nil || in.CancelLabel != nil {
			return CardSpec{}, ErrInvalid
		}
		seen := make(map[string]bool, len(p.Options))
		for i, o := range p.Options {
			if len(o.ID) > 64 || !idRE.MatchString(o.ID) || o.ID == "cancel" || seen[o.ID] || !cardLabel(o.Label) {
				return CardSpec{}, ErrInvalid
			}
			seen[o.ID] = true
			ref, err := cardAction(o.ActionRef)
			if err != nil {
				return CardSpec{}, err
			}
			p.Options[i].ActionRef = ref
		}
	default:
		return CardSpec{}, ErrInvalid
	}
	return p, nil
}

// Keep changing state and receipt fields outside the immutable decision hash.
// The option array is ordered and already contains the resolved Core actions.
type cardOrigin struct {
	EpisodeID, AttemptID, RunID, ExecutionID, SpecDigest string
	Epoch, Fence, PolicyRevision, HighWater              int64
}

type cardRecord struct {
	Card
	cardOrigin
}

func (r cardRecord) decisionDigest() string {
	raw, _ := json.Marshal(struct {
		Version                                         string
		ID, BotID, BindingID, GoalID, TurnID, SessionID string
		AuthorityRevision, ExpiresMS                    int64
		Origin                                          cardOrigin
		Spec                                            CardSpec
	}{"sentinel-card-v1", r.ID, r.BotID, r.BindingID, r.GoalID, r.TurnID, r.SessionID, r.AuthorityRevision, r.ExpiresMS, r.cardOrigin, r.Spec})
	return "sha256:" + sha256SumHex(string(raw))
}

func stageCard(ctx context.Context, c *sql.Conn, stage *SentinelStage, owner RunOwner, g Goal, t BotTurn) error {
	p, err := parseCard(stage.Args)
	if err != nil {
		return err
	}
	if (g.ID == "") == (t.ID == "") || !idRE.MatchString(stage.ExecutionID) || !idRE.MatchString(stage.ID) {
		return ErrInvalid
	}
	ms := time.Now().UnixMilli()
	r := cardRecord{Card: Card{ID: stage.ID, Spec: p, SessionID: owner.SessionID, GoalID: g.ID, TurnID: t.ID, ExpiresMS: ms + p.ExpiresInSeconds*1000},
		cardOrigin: cardOrigin{EpisodeID: g.EpisodeID, AttemptID: g.ActiveAttempt, RunID: owner.RunID, Epoch: owner.Epoch, ExecutionID: stage.ExecutionID, PolicyRevision: g.PolicyRevision}}
	if g.ID != "" {
		r.BotID, r.BindingID, r.AuthorityRevision, r.Fence = g.BotID, g.BindingID, g.AuthorityRevision, g.Fence
		r.ExpiresMS = min(r.ExpiresMS, g.Limits.DeadlineMS)
		r.SpecDigest = cardGoalDigest(g)
		if err := c.QueryRowContext(ctx, `SELECT high_water FROM goal_episodes WHERE goal_id=? AND episode_id=? AND session_id=? AND state='active'`, g.ID, g.EpisodeID, owner.SessionID).Scan(&r.HighWater); err != nil {
			return err
		}
	} else {
		r.BotID, r.BindingID, r.AuthorityRevision, r.Fence = t.BotID, t.BindingID, t.AuthorityRevision, t.Fence
		terms, deadline, err := directCardTerms(ctx, c, t)
		if err != nil {
			return err
		}
		r.SpecDigest = terms
		r.ExpiresMS = min(r.ExpiresMS, t.LeaseUntil.UnixMilli(), deadline)
	}
	auth, err := botAuthority(ctx, c, r.BotID)
	if err != nil {
		return err
	}
	if !auth.ExpiresAt.IsZero() {
		r.ExpiresMS = min(r.ExpiresMS, auth.ExpiresAt.UnixMilli())
	}
	body, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = c.ExecContext(ctx, `INSERT INTO sentinel_cards(card_id,bot_id,binding_id,authority_revision,session_id,run_id,run_epoch,execution_id,source_fence,
 goal_id,episode_id,attempt_id,turn_id,policy_revision,spec_digest,high_water,state,presentation_json,decision_digest,created_ms,expires_ms)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,'staged',?,?,?,?)`, r.ID, r.BotID, nullString(r.BindingID), r.AuthorityRevision, r.SessionID, r.RunID, r.Epoch, r.ExecutionID, r.Fence,
		nullString(g.ID), nullString(r.EpisodeID), nullString(r.AttemptID), nullString(t.ID), r.PolicyRevision, r.SpecDigest, r.HighWater, string(body), r.decisionDigest(), ms, r.ExpiresMS)
	return err
}

// The lease includes cleanup time. It must never extend the request window
// pinned when the root Turn was admitted, even for a later continuation.
func directCardTerms(ctx context.Context, c *sql.Conn, t BotTurn) (string, int64, error) {
	var terms struct {
		Intent, Root              string
		Requests, Tools, Deadline int64
	}
	terms.Intent = t.IntentDigest
	err := c.QueryRowContext(ctx, `SELECT root_turn_id,max_requests,max_tools,deadline_ms FROM bot_turn_limits WHERE session_id=?`, t.SessionID).Scan(&terms.Root, &terms.Requests, &terms.Tools, &terms.Deadline)
	if err != nil {
		return "", 0, err
	}
	raw, _ := json.Marshal(terms)
	return "sha256:" + sha256SumHex(string(raw)), terms.Deadline, nil
}

// A campaign increase doesn't rewrite the original goal spec digest.
func cardGoalDigest(g Goal) string {
	limits, _ := json.Marshal(g.Limits)
	return "sha256:" + sha256SumHex(g.Digest+":"+string(limits))
}

const cardSQL = `SELECT s.card_id,s.bot_id,coalesce(s.binding_id,''),s.authority_revision,s.session_id,s.run_id,s.run_epoch,s.execution_id,s.source_fence,
 coalesce(s.goal_id,''),coalesce(s.episode_id,''),coalesce(s.attempt_id,''),coalesce(s.turn_id,''),s.policy_revision,s.spec_digest,s.high_water,
 s.state,s.presentation_json,s.decision_digest,s.revision,s.expires_ms,
 coalesce(d.decision_id,''),coalesce(d.choice_id,''),coalesce(k.continuation_id,''),coalesce(k.state,''),coalesce(k.turn_id,'')
 FROM sentinel_cards s LEFT JOIN sentinel_decisions d USING(card_id) LEFT JOIN sentinel_continuations k USING(card_id) `

func readCard(ctx context.Context, q rowQuerier, where string, args ...any) (cardRecord, error) {
	var r cardRecord
	var raw []byte
	err := q.QueryRowContext(ctx, cardSQL+where, args...).Scan(&r.ID, &r.BotID, &r.BindingID, &r.AuthorityRevision, &r.SessionID, &r.RunID, &r.Epoch, &r.ExecutionID, &r.Fence,
		&r.GoalID, &r.EpisodeID, &r.AttemptID, &r.TurnID, &r.PolicyRevision, &r.SpecDigest, &r.HighWater, &r.State, &raw, &r.Digest, &r.Revision, &r.ExpiresMS,
		&r.DecisionID, &r.ChoiceID, &r.ContinuationID, &r.ContinuationState, &r.ContinuationTurnID)
	if errors.Is(err, sql.ErrNoRows) {
		return cardRecord{}, ErrNotFound
	}
	if err != nil {
		return cardRecord{}, err
	}
	if raw == nil {
		return cardRecord{}, ErrFenced
	}
	if json.Unmarshal(raw, &r.Spec) != nil || r.decisionDigest() != r.Digest {
		return cardRecord{}, ErrBotConflict
	}
	return r, nil
}

// Staged questions and private tombstones never enter the public read model.
func (s *Store) Card(ctx context.Context, id string) (Card, error) {
	r, err := readCard(ctx, s.db, `WHERE s.card_id=? AND s.published_ms IS NOT NULL AND s.presentation_json IS NOT NULL`, id)
	return r.Card, err
}

func (s *Store) CardIDs(ctx context.Context, after string, limit int) ([]string, error) {
	if limit < 1 || limit > 100 {
		return nil, ErrInvalid
	}
	return selectStrings(ctx, s.db, `SELECT card_id FROM sentinel_cards WHERE card_id>? AND published_ms IS NOT NULL AND presentation_json IS NOT NULL ORDER BY card_id LIMIT ?`, after, limit)
}

// A Goal needs new evidence to move its breaker. Direct Turns instead share
// the pinned root across continuations; a missing root never grants a reset.
func (r *cardRecord) withinCardLimit(ctx context.Context, q rowQuerier) (bool, error) {
	if r.GoalID != "" {
		var total, since int
		var rejected bool
		err := q.QueryRowContext(ctx, `SELECT count(*),count(*) FILTER (WHERE high_water=?1),
   count(*) FILTER (WHERE high_water=?1 AND state='rejected')>0 FROM sentinel_cards
   WHERE session_id=?2 AND published_ms IS NOT NULL`, r.HighWater, r.SessionID).Scan(&total, &since, &rejected)
		return total < 8 && since < 2 && !rejected, err
	}
	var allowed bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bot_turn_limits l JOIN bot_turns root ON root.turn_id=l.root_turn_id
 WHERE l.session_id=?1 AND root.session_id=?1 AND root.epoch<=?2
 AND (SELECT count(*)<2 AND count(*) FILTER (WHERE state='rejected')=0 FROM sentinel_cards
      WHERE session_id=?1 AND goal_id IS NULL AND run_epoch>=root.epoch AND published_ms IS NOT NULL))`, r.SessionID, r.Epoch).Scan(&allowed)
	return allowed, err
}

// Called inside owner settlement, after effect and outcome inspection.
func publishCard(ctx context.Context, c *sql.Conn, owner RunOwner, allow bool) (string, error) {
	const stage = `WHERE s.session_id=? AND s.run_id=? AND s.run_epoch=? AND s.state='staged'`
	r, err := readCard(ctx, c, stage, owner.SessionID, owner.RunID, owner.Epoch)
	if errors.Is(err, ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	ms := time.Now().UnixMilli()
	state, reason := "cancelled", ""
	var published any
	if allow {
		withinLimit, err := r.withinCardLimit(ctx, c)
		if err != nil {
			return "", err
		}
		state = "invalidated"
		switch {
		case r.ExpiresMS-ms < 1000:
			reason = "decision_window_too_short"
			if ms >= r.ExpiresMS {
				state = "expired"
			}
		case !withinLimit:
			reason = "repeated_decision_request"
		default:
			state, reason, published = "pending", "awaiting_card", ms
		}
	}
	err = updateOne(ctx, c, `UPDATE sentinel_cards SET state=?,reason=?,published_ms=?,revision=revision+1,
 presentation_json=CASE WHEN ?='pending' THEN presentation_json END WHERE card_id=? AND state='staged'`, []any{state, reason, published, state, r.ID})
	return reason, err
}

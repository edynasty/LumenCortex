package session

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

// A Goal is a controller, never a transcript. The immutable contract digest
// covers the objective, acceptance, target, trigger and original limits.
type GoalAcceptance struct {
	Candidate    *dispatch.Candidate `json:"candidate,omitempty"`
	FinalSHA256  string              `json:"finalSha256,omitempty"`
	RequiredKeys []string            `json:"requiredKeys,omitempty"`
	Verification bool                `json:"verification,omitempty"`
	Delivery     bool                `json:"delivery,omitempty"`
}

type CampaignLimits struct {
	Attempts   int64 `json:"maxAttempts"`
	Requests   int64 `json:"maxRequests"`
	Tools      int64 `json:"maxTools"`
	ActiveMS   int64 `json:"maxActiveMs"`
	DeadlineMS int64 `json:"deadlineMs"`
}

type CampaignBudget struct {
	Limits                                                          CampaignLimits
	Attempts, Requests, Tools, ActiveMS, UnknownRequests, UnknownMS int64
	UnknownTools, UnknownAttempts, MaxExtDispatches, MaxExtWallMS   int64
	ExtDispatches, ExtWallMS, UnknownExtDispatches, UnknownExtMS    int64
}

type GoalSpec struct {
	BotID, BindingID, Mode, Objective, Source, Incarnation, EventType string
	AuthorityRevision                                                 int64
	Acceptance                                                        GoalAcceptance
	Limits                                                            CampaignLimits
}

type Goal struct {
	AcceptanceVersion      int
	ReconcileEventRevision int64
	GoalSpec
	ID, ControlSessionID, Digest, Desired, State, Reason, EpisodeID, ActiveAttempt string
	Revision, Fence, DueMS, PolicyRevision                                         int64
	Enabled                                                                        bool
	Budget                                                                         CampaignBudget
}

type GoalAttempt struct {
	ID, GoalID, EpisodeID, SessionID, Owner, RunID, State, Reason                                  string
	Ordinal, Fence, LeaseMS, StartedMS, DeadlineMS, RequestLimit, ToolLimit, Epoch, PolicyRevision int64
}

type GoalLease struct {
	ID, Owner string
	Fence     int64
}

func (a GoalAttempt) Lease() GoalLease { return GoalLease{a.ID, a.Owner, a.Fence} }

func newGoalID(prefix string) string {
	var id [12]byte
	rand.Read(id[:])
	return prefix + hex.EncodeToString(id[:])
}

func (l CampaignLimits) valid(ms int64) bool {
	return l.Attempts > 0 && l.Attempts <= 10000 && l.Requests > 0 && l.Requests <= 1000000 && l.Tools >= 0 && l.Tools <= 1000000 && l.ActiveMS > 0 && l.ActiveMS <= 365*86400000 && l.DeadlineMS > ms && l.DeadlineMS-ms <= 365*86400000
}

func (p GoalSpec) validContract(ms int64) bool {
	a := p.Acceptance
	if !p.Limits.valid(ms) || p.BindingID != "" && !idRE.MatchString(p.BindingID) || strings.TrimSpace(p.Objective) == "" || len(p.Objective) > 8192 || !utf8.ValidString(p.Objective) || strings.ContainsRune(p.Objective, 0) {
		return false
	}
	if a.Candidate != nil {
		return p.Mode == "continuous" && p.BindingID != "" && (!a.Delivery || a.Candidate.Mode == "checks") && !a.Verification && len(a.RequiredKeys) == 0 && a.Candidate.Valid(a.FinalSHA256)
	}
	if a.FinalSHA256 != "" && !digestRE.MatchString(a.FinalSHA256) || len(a.RequiredKeys) > 32 || a.FinalSHA256 == "" && len(a.RequiredKeys) == 0 && !a.Verification && !a.Delivery {
		return false
	}
	keys := make(map[string]bool, len(a.RequiredKeys))
	for _, k := range a.RequiredKeys {
		if !idRE.MatchString(k) || keys[k] {
			return false
		}
		keys[k] = true
	}
	return true
}

func (p GoalSpec) valid(ms int64) bool {
	if !p.validContract(ms) || !idRE.MatchString(p.BotID) || p.AuthorityRevision <= 0 {
		return false
	}
	switch p.Mode {
	case "continuous":
		return p.Source == "" && p.Incarnation == "" && p.EventType == ""
	case "watch":
		return idRE.MatchString(p.Source) && idRE.MatchString(p.Incarnation) && idRE.MatchString(p.EventType)
	}
	return false
}

const goalSQL = `SELECT g.goal_id,g.bot_id,coalesce(g.binding_id,''),g.authority_revision,g.control_session_id,g.mode,g.objective,g.acceptance,g.acceptance_version,g.spec_digest,
 g.revision,g.desired,g.state,g.reason,coalesce(g.episode_id,''),coalesce(g.active_attempt,''),g.fence,coalesce(g.due_ms,0),p.enabled,p.revision,
 b.max_attempts,b.max_requests,b.max_tools,b.max_active_ms,b.deadline_ms,b.attempts,b.requests,b.tools,b.active_ms,b.unknown_requests,b.unknown_ms,
 b.unknown_tools,b.unknown_attempts,b.max_ext_dispatches,b.max_ext_wall_ms,b.ext_dispatches,b.ext_wall_ms,b.unknown_ext_dispatches,b.unknown_ext_ms,coalesce(g.reconcile_event_revision,0),
 coalesce(t.source,''),coalesce(t.incarnation,''),coalesce(t.event_type,'') FROM goals g JOIN session_goal_policy p ON p.session_id=g.control_session_id
 JOIN campaign_budgets b ON b.goal_id=g.goal_id LEFT JOIN goal_triggers t ON t.goal_id=g.goal_id `

func readGoal(ctx context.Context, q rowQuerier, id string) (Goal, error) {
	var g Goal
	var a string
	b, l := &g.Budget, &g.Limits
	err := q.QueryRowContext(ctx, goalSQL+`WHERE g.goal_id=?`, id).Scan(&g.ID, &g.BotID, &g.BindingID, &g.AuthorityRevision, &g.ControlSessionID, &g.Mode, &g.Objective, &a, &g.AcceptanceVersion, &g.Digest,
		&g.Revision, &g.Desired, &g.State, &g.Reason, &g.EpisodeID, &g.ActiveAttempt, &g.Fence, &g.DueMS, &g.Enabled, &g.PolicyRevision,
		&l.Attempts, &l.Requests, &l.Tools, &l.ActiveMS, &l.DeadlineMS, &b.Attempts, &b.Requests, &b.Tools, &b.ActiveMS, &b.UnknownRequests, &b.UnknownMS,
		&b.UnknownTools, &b.UnknownAttempts, &b.MaxExtDispatches, &b.MaxExtWallMS, &b.ExtDispatches, &b.ExtWallMS, &b.UnknownExtDispatches, &b.UnknownExtMS, &g.ReconcileEventRevision, &g.Source, &g.Incarnation, &g.EventType)
	if errors.Is(err, sql.ErrNoRows) {
		return Goal{}, ErrNotFound
	}
	if err == nil {
		if g.State == "paused" && (g.Reason == "awaiting_card" || dispatchWait(g.Reason)) {
			g.State = g.Reason
		}
		b.Limits = *l
		err = json.Unmarshal([]byte(a), &g.Acceptance)
		if err == nil && g.Reason != "session_fenced" && (g.AcceptanceVersion == 2) != (g.Acceptance.Candidate != nil) {
			return Goal{}, ErrInvalid
		}
	}
	return g, err
}

func (s *Store) Goal(ctx context.Context, id string) (Goal, error) { return readGoal(ctx, s.db, id) }

func (s *Store) CreateGoal(ctx context.Context, p GoalSpec) (Goal, error) {
	ms := time.Now().UnixMilli()
	if !p.valid(ms) || p.Source == routineTimerSource {
		return Goal{}, ErrInvalid
	}
	var out Goal
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		var err error
		out, err = insertGoal(ctx, c, p, ms)
		return err
	})
	return out, err
}

// Routine activation must create the Goal, its one campaign and its grant
// binding in the same transaction. No unbound draft can escape to a caller.
func insertGoal(ctx context.Context, c *sql.Conn, p GoalSpec, ms int64) (Goal, error) {
	spec, err := json.Marshal(p)
	if err != nil {
		return Goal{}, err
	}
	a, err := json.Marshal(p.Acceptance)
	if err != nil {
		return Goal{}, err
	}
	id, sid := newGoalID("goal_"), newGoalID("session_")
	if err := requireBotAuthority(ctx, c, p.BotID, p.AuthorityRevision, p.BindingID); err != nil {
		return Goal{}, err
	}
	if err := insertSession(ctx, c, Session{ID: sid, Status: "created", Goal: "Private managed goal"}); err != nil {
		return Goal{}, err
	}
	if _, err := c.ExecContext(ctx, `INSERT INTO session_goal_policy(session_id) VALUES(?)`, sid); err != nil {
		return Goal{}, err
	}
	version := 1
	if p.Acceptance.Candidate != nil {
		version = 2
	}
	if _, err := c.ExecContext(ctx, `INSERT INTO goals(goal_id,bot_id,binding_id,authority_revision,control_session_id,mode,objective,acceptance,acceptance_version,spec_digest,updated_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, id, p.BotID, nullString(p.BindingID), p.AuthorityRevision, sid, p.Mode, p.Objective, string(a), version, "sha256:"+sha256SumHex(string(spec)), ms); err != nil {
		return Goal{}, err
	}
	l := p.Limits
	if _, err := c.ExecContext(ctx, `INSERT INTO campaign_budgets(goal_id,max_attempts,max_requests,max_tools,max_active_ms,deadline_ms) VALUES(?,?,?,?,?,?)`, id, l.Attempts, l.Requests, l.Tools, l.ActiveMS, l.DeadlineMS); err != nil {
		return Goal{}, err
	}
	if p.Mode == "watch" {
		if _, err := c.ExecContext(ctx, `INSERT INTO goal_triggers(goal_id,source,incarnation,event_type) VALUES(?,?,?,?)`, id, p.Source, p.Incarnation, p.EventType); err != nil {
			return Goal{}, err
		}
	}
	return readGoal(ctx, c, id)
}

func newEpisode(ctx context.Context, c *sql.Conn, g Goal, key string) (string, error) {
	sid := g.ControlSessionID
	if g.Mode == "watch" {
		sid = newGoalID("session_")
		if err := insertSession(ctx, c, Session{ID: sid, Status: "created", Goal: "Private watch episode"}); err != nil {
			return "", err
		}
	}
	id := newGoalID("ep_")
	if _, err := c.ExecContext(ctx, `INSERT INTO goal_episodes(episode_id,goal_id,episode_key,session_id,state) VALUES(?,?,?,?,'active')`, id, g.ID, key, sid); err != nil {
		return "", err
	}
	return id, materializeDispatchOrder(ctx, c, g.ID, id)
}

// GoalControl always compares the observable business revision. A pause or
// cancellation of a live attempt changes intent, not execution evidence.
func (s *Store) GoalControl(ctx context.Context, id string, revision int64, action string) (Goal, error) {
	return s.controlGoal(ctx, id, revision, action, "", 0)
}

func (s *Store) controlGoal(ctx context.Context, id string, revision int64, action, incarnation string, cursor int64) (Goal, error) {
	var out Goal
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		g, err := readGoal(ctx, c, id)
		if err != nil {
			return err
		}
		if revision != g.Revision {
			return ErrBotConflict
		}
		if err := requireManualGoal(ctx, c, id); err != nil {
			return err
		}
		if g.State == "completed" || g.State == "failed" || g.Desired == "cancelled" || g.Reason == "session_fenced" || g.State == "awaiting_card" && action != "cancel" {
			return ErrInvalidTransition
		}
		ms := time.Now().UnixMilli()
		switch action {
		case "authorize_delegated", "resume_delegated":
			if g.AcceptanceVersion != 2 || g.Mode != "continuous" {
				return ErrInvalidTransition
			}
			// Paused intent disables dispatch. Only an explicit resume may
			// inspect its still-current grant before reactivating this episode.
			if action == "resume_delegated" {
				if g.Desired != "paused" || g.EpisodeID == "" {
					return ErrInvalidTransition
				}
				action = "resume"
			} else {
				if g.Desired != "active" {
					return ErrInvalidTransition
				}
				action = "authorize"
			}
			env, err := scanEnvelope(c.QueryRowContext(ctx, `SELECT `+envelopeColumns+currentEnvelopeFrom+` AND e.goal_id=?2`, ms, g.ID))
			if errors.Is(err, ErrNotFound) {
				return ErrInvalidTransition
			}
			if err != nil {
				return err
			}
			if err = checkEnvelopeOwner(ctx, c, g, &env, ms); err != nil {
				return err
			}
			fallthrough
		case "authorize", "resume":
			if action == "authorize" && g.State != "draft" || action == "resume" && g.State != "paused" || !g.Enabled || g.ActiveAttempt != "" {
				return ErrInvalidTransition
			}
			if err := requireBotAuthority(ctx, c, g.BotID, g.AuthorityRevision, g.BindingID); err != nil {
				return err
			}
			if ms >= g.Limits.DeadlineMS {
				return ErrInvalidTransition
			}
			if action == "authorize" && g.Mode == "watch" {
				if err := s.initWatch(ctx, c, g, incarnation, cursor); err != nil {
					return err
				}
			} else if action == "resume" && g.Mode == "watch" && g.BindingID == "" && !isRoutineTimer(g) {
				if err := checkWatchSource(ctx, c, g); err != nil {
					return err
				}
			}
			if err := waitAvailable(ctx, c, g.ID); err != nil {
				return err
			}
			if action == "authorize" && g.Mode == "continuous" && g.EpisodeID == "" {
				g.EpisodeID, err = newEpisode(ctx, c, g, "initial")
				if err != nil {
					return err
				}
			}
			g.Desired, g.State, g.Reason = "active", "ready", ""
			if g.EpisodeID == "" {
				g.State = "waiting_event"
			}
		case "enable", "disable", "pause":
			if pending, err := hasPendingDecision(ctx, c, id); err != nil {
				return err
			} else if pending {
				return ErrInvalidTransition
			}
			if action != "pause" {
				if g.Enabled == (action == "enable") {
					return ErrInvalidTransition
				}
				if _, err := c.ExecContext(ctx, `UPDATE session_goal_policy SET enabled=?,revision=revision+1 WHERE session_id=?`, action == "enable", g.ControlSessionID); err != nil {
					return err
				}
				if action == "enable" || g.State != "ready" && g.State != "waiting_event" && g.State != "running" && !dispatchWait(g.State) {
					break
				}
			} else if g.Desired != "active" || g.State != "ready" && g.State != "waiting_event" && g.State != "running" && !dispatchWait(g.State) {
				return ErrInvalidTransition
			}
			g.Desired = "paused"
			if g.ActiveAttempt == "" {
				if dispatchWait(g.State) {
					g.Reason = "paused"
				}
				g.State = "paused"
			}
		case "cancel":
			g.Desired, g.State, g.Reason = "cancelled", "cancelling", "cancelled"
			if g.ActiveAttempt == "" {
				g.State = "cancelled"
				if err := closeGoalInbox(ctx, c, id); err != nil {
					return err
				}
			}
		default:
			return ErrInvalid
		}
		var due any
		if g.State == "ready" {
			due = ms
		}
		_, err = c.ExecContext(ctx, `UPDATE goals SET state=?,desired=?,reason=?,episode_id=?,due_ms=?,updated_ms=?,revision=revision+1 WHERE goal_id=?`, g.State, g.Desired, g.Reason, nullString(g.EpisodeID), due, ms, id)
		if err != nil {
			return err
		}
		out, err = readGoal(ctx, c, id)
		return err
	})
	return out, err
}

func hasPendingDecision(ctx context.Context, c *sql.Conn, id string) (bool, error) {
	var pending bool
	err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sentinel_continuations i JOIN sentinel_cards k ON k.card_id=i.card_id WHERE k.goal_id=? AND i.state IN ('ready','admitting'))`, id).Scan(&pending)
	return pending, err
}

func closeGoalInbox(ctx context.Context, c *sql.Conn, id string) error {
	if _, err := c.ExecContext(ctx, `UPDATE goal_episodes SET state='cancelled' WHERE goal_id=? AND state='active'`, id); err != nil {
		return err
	}
	_, err := c.ExecContext(ctx, `UPDATE goal_events SET state='cancelled' WHERE goal_id=? AND state IN ('received','assigned')`, id)
	return err
}

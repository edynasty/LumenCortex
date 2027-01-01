package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

const budgetUpdateAction = "goal.budget.updateV2"

// BudgetLimits is a snapshot of effective hard caps. The signed Goal and
// Routine definitions remain unchanged, including their original deadlines.
type BudgetLimits struct {
	CampaignLimits
	MaxExtDispatches, MaxExtWallMS int64
}

type BudgetUpdate struct {
	BotID, GoalID, Digest, RoutineID, RoutineDigest, GrantID string
	Revision, RoutineRevision, GrantRevision                 int64
	Before, After                                            BudgetLimits
}

func (b CampaignBudget) limits() BudgetLimits {
	return BudgetLimits{b.Limits, b.MaxExtDispatches, b.MaxExtWallMS}
}

func (u BudgetUpdate) increases() bool {
	b, a := u.Before, u.After
	return a != b && a.DeadlineMS == b.DeadlineMS && a.Attempts >= b.Attempts && a.Requests >= b.Requests && a.Tools >= b.Tools && a.ActiveMS >= b.ActiveMS &&
		a.MaxExtDispatches >= b.MaxExtDispatches && a.MaxExtWallMS >= b.MaxExtWallMS && a.MaxExtDispatches <= a.Attempts && a.MaxExtWallMS <= 365*86400000 && (a.MaxExtDispatches == 0) == (a.MaxExtWallMS == 0)
}

type budgetReceipt struct {
	CandidateGoalReceipt
	Update BudgetUpdate
}

func readBudgetUpdate(ctx context.Context, q rowQuerier, op, actor, intent string) (budgetReceipt, error) {
	var out budgetReceipt
	var raw string
	var same bool
	err := q.QueryRowContext(ctx, `SELECT receipt,actor=? AND intent_digest=? AND action=? AND contract_minor=23 FROM bot_dispatch_commands WHERE operation_id=?`, actor, intent, budgetUpdateAction, op).Scan(&raw, &same)
	if errors.Is(err, sql.ErrNoRows) {
		return out, ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if !same || json.Unmarshal([]byte(raw), &out) != nil || out.GoalID == "" || out.GoalID != out.Update.GoalID || out.BotID != out.Update.BotID || out.Revision <= out.Update.Revision || !out.Update.increases() {
		return budgetReceipt{}, ErrBotConflict
	}
	return out, nil
}

// GoalBudgetUpdate replays the exact original response, not a projection of
// the current campaign (which may already be resumed, revoked or redacted).
func (s *Store) GoalBudgetUpdate(ctx context.Context, op, actor, intent string) (CandidateGoalReceipt, error) {
	r, err := readBudgetUpdate(ctx, s.db, op, actor, intent)
	return r.CandidateGoalReceipt, err
}

// Verify every link from the immutable original limits to the current caps.
// A grant id alone is not sufficient: a revoked grant or a gap in the chain
// cannot authorize another timer, model request, or dispatch.
func effectiveBudget(ctx context.Context, q rowsQuerier, g Goal, r Routine) (BudgetLimits, error) {
	rows,err:=q.QueryContext(ctx,`SELECT operation_id,actor,intent_digest,receipt FROM bot_dispatch_commands
	 WHERE action=? AND contract_minor=23 AND json_extract(receipt,'$.GoalID')=? ORDER BY rowid`,budgetUpdateAction,g.ID)
	if err!=nil{return BudgetLimits{},err}
	defer rows.Close()
	var limits BudgetLimits
	var revision,rr int64
	for rows.Next(){
		var op,actor,intent string
		var raw []byte
		if err:=rows.Scan(&op,&actor,&intent,&raw);err!=nil{return BudgetLimits{},err}
		var receipt budgetReceipt
		if !idRE.MatchString(op) || !idRE.MatchString(actor) || !botIntentDigest.MatchString(intent) || json.Unmarshal(raw,&receipt)!=nil{return BudgetLimits{},ErrBotAuthority}
		u:=receipt.Update
		if revision==0 {
			limits=u.Before
			if limits.MaxExtDispatches!=0 || limits.MaxExtWallMS!=0 || r.ID!="" && limits.CampaignLimits!=r.Spec.Limits{return BudgetLimits{},ErrBotAuthority}
			spec:=g.GoalSpec;spec.Limits=limits.CampaignLimits
			encoded,err:=json.Marshal(spec);if err!=nil{return BudgetLimits{},err}
			if "sha256:"+sha256SumHex(string(encoded))!=g.Digest{return BudgetLimits{},ErrBotAuthority}
		}
		if u.GoalID!=g.ID || u.BotID!=g.BotID || u.Digest!=g.Digest || u.RoutineID!=r.ID || u.RoutineDigest!=r.Digest || u.GrantID!=r.GrantID || u.GrantRevision!=r.GrantRevision ||
			u.Before!=limits || !u.increases() || u.Revision<revision || u.Revision<=0 || receipt.Revision<=u.Revision || receipt.Revision>g.Revision || receipt.BotID!=g.BotID ||
			r.ID!="" && (u.RoutineRevision<=rr || u.RoutineRevision>=r.Revision) {return BudgetLimits{},ErrBotAuthority}
		limits,revision,rr=u.After,receipt.Revision,u.RoutineRevision
	}
	if err:=rows.Err();err!=nil{return BudgetLimits{},err}
	if revision==0{return BudgetLimits{},ErrBotAuthority}
	return limits,nil
}

func (s *Store) UpdateGoalBudgetV2(ctx context.Context, u BudgetUpdate, op, actor, intent string) (CandidateGoalReceipt, error) {
	var out CandidateGoalReceipt
	if !idRE.MatchString(op) || !idRE.MatchString(actor) || !botIntentDigest.MatchString(intent) || !idRE.MatchString(u.GoalID) || !idRE.MatchString(u.BotID) || !digestRE.MatchString(u.Digest) || u.Revision <= 0 {
		return out, ErrInvalid
	}
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		prior, err := readBudgetUpdate(ctx, c, op, actor, intent)
		if err == nil {
			if prior.Update != u {
				return ErrBotConflict
			}
			out = prior.CandidateGoalReceipt
			return nil
		}
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		g, err := readGoal(ctx, c, u.GoalID)
		if err != nil {
			return err
		}
		if u.BotID != g.BotID || u.Revision != g.Revision || u.Digest != g.Digest || u.Before != g.Budget.limits() {
			return ErrBotConflict
		}
		ms := time.Now().UnixMilli()
		if !u.increases() || !u.After.valid(ms) || g.AcceptanceVersion != 2 && u.After.MaxExtDispatches != 0 {
			return ErrInvalid
		}
		if err := requireBotAuthority(ctx, c, g.BotID, g.AuthorityRevision, g.BindingID); err != nil {
			return err
		}
		if !g.Enabled || g.ActiveAttempt != "" || g.Objective == "" || ms >= g.Limits.DeadlineMS || g.Desired == "cancelled" {
			return ErrInvalidTransition
		}
		if _, fenced, err := sessionFence(ctx, c, g.ControlSessionID); err != nil {
			return err
		} else if fenced {
			return ErrFenced
		}
		resume := g.State == "budget_exhausted"
		switch g.State {
		case "budget_exhausted":
			if g.Desired != "active" || g.Reason == "" || g.Reason != g.Budget.remaining().controlReason() {
				return ErrInvalidTransition
			}
		case "draft", "ready", "waiting_event", "paused":
		default:
			return ErrInvalidTransition
		}
		if g.EpisodeID != "" {
			var active bool
			if err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM goal_episodes e WHERE e.goal_id=? AND e.episode_id=? AND e.state='active'
    AND NOT EXISTS(SELECT 1 FROM source_fences WHERE scope_ref=e.session_id AND scope_kind IN ('privacy','session'))
    AND NOT EXISTS(SELECT 1 FROM sentinel_cards k LEFT JOIN sentinel_continuations n USING(card_id) WHERE k.episode_id=e.episode_id AND (k.state='expired' OR n.state='invalidated')))`, g.ID, g.EpisodeID).Scan(&active); err != nil {
				return err
			}
			if !active {
				return ErrInvalidTransition
			}
		} else if resume && g.Mode != "watch" {
			return ErrInvalidTransition
		}
		if g.Mode == "watch" && g.BindingID == "" && !isRoutineTimer(g) {
			if err := checkWatchSource(ctx, c, g); err != nil {
				return err
			}
		}
		r, err := readRoutine(ctx, c, `WHERE r.goal_id=?`, g.ID)
		if err != nil && (!errors.Is(err, ErrNotFound) || isRoutineTimer(g)) {
			return err
		}
		if u.RoutineID != r.ID || u.RoutineDigest != r.Digest || u.RoutineRevision != r.Revision || u.GrantID != r.GrantID || u.GrantRevision != r.GrantRevision {
			return ErrBotConflict
		}
		if r.ID != "" {
			if err := authorizeRoutine(ctx, c, r, ms); err != nil {
				return err
			}
			if !r.matches(g) || resume && (r.State != "blocked" || r.Reason != g.Reason) || !resume && r.State != "enabled" && r.State != "paused" {
				return ErrInvalidTransition
			}
		} else if err := verifyManualBudget(ctx, c, g); err != nil {
			return err
		}
		next := g.Budget
		next.Limits = u.After.CampaignLimits
		if resume && next.Exhausted(ms) != "" {
			return ErrInvalidTransition
		}
		a := u.After
		if err := updateOne(ctx, c, `UPDATE campaign_budgets SET max_attempts=?,max_requests=?,max_tools=?,max_active_ms=?,max_ext_dispatches=?,max_ext_wall_ms=? WHERE goal_id=?`, []any{a.Attempts, a.Requests, a.Tools, a.ActiveMS, a.MaxExtDispatches, a.MaxExtWallMS, g.ID}); err != nil {
			return err
		}
		if r.ID != "" {
			if resume {
				r.State, r.Reason = "enabled", ""
			}
			if err := updateOne(ctx, c, `UPDATE routines SET state=?,reason=?,contract_version=2,revision=revision+1 WHERE routine_id=? AND revision=? AND digest=?`, []any{r.State, r.Reason, r.ID, r.Revision, r.Digest}); err != nil {
				return err
			}
		}
		if resume {
			g.State, g.Reason = "waiting_event", ""
			if g.EpisodeID != "" {
				g.State, g.DueMS = "ready", ms
			}
		}
		if err := updateOne(ctx, c, `UPDATE goals SET state=?,reason=?,due_ms=?,revision=revision+1,updated_ms=? WHERE goal_id=? AND revision=?`, []any{g.State, g.Reason, sql.NullInt64{Int64: g.DueMS, Valid: g.State == "ready"}, ms, g.ID, g.Revision}); err != nil {
			return err
		}
		out = CandidateGoalReceipt{g.BotID, g.ID, g.State, g.Revision + 1}
		raw, err := json.Marshal(budgetReceipt{out, u})
		if err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `INSERT INTO bot_dispatch_commands(operation_id,actor,action,intent_digest,receipt,contract_minor) VALUES(?,?,?,?,?,23)`, op, actor, budgetUpdateAction, intent, string(raw)); err != nil {
			return err
		}
		if err := reduceAfterFact(ctx, c, g.ID, ms); err != nil {
			return err
		}
		live, err := readGoal(ctx, c, g.ID)
		if err != nil {
			return err
		}
		if live.Revision != out.Revision || live.State != out.State {
			out.State, out.Revision = live.State, live.Revision
			raw, err = json.Marshal(budgetReceipt{out, u})
			if err != nil {
				return err
			}
			return updateOne(ctx, c, `UPDATE bot_dispatch_commands SET receipt=? WHERE operation_id=?`, []any{string(raw), op})
		}
		return nil
	})
	if err != nil {
		return CandidateGoalReceipt{}, err
	}
	return out, nil
}

func verifyManualBudget(ctx context.Context, c *sql.Conn, g Goal) error {
	if g.AcceptanceVersion != 2 {
		return nil
	}
	spec, err := json.Marshal(g.GoalSpec)
	if err != nil {
		return err
	}
	if g.Budget.MaxExtDispatches == 0 && g.Budget.MaxExtWallMS == 0 && "sha256:"+sha256SumHex(string(spec)) == g.Digest {
		return nil
	}
	limits, err := effectiveBudget(ctx, c, g, Routine{})
	if err != nil {
		return err
	}
	if limits != g.Budget.limits() {
		return ErrBotAuthority
	}
	return nil
}

package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Only the native, private Bot controller can execute this closed contract.
// There is no executable schedule payload, ambient Skill set or MCP capability.
type RoutineTrigger struct {
	Kind            string `json:"kind"`
	Source          string `json:"source,omitempty"`
	EventType       string `json:"eventType,omitempty"`
	At              string `json:"at,omitempty"`
	Timezone        string `json:"timezone,omitempty"`
	IntervalSeconds int64  `json:"intervalSeconds,omitempty" sentinel:"positive"`
}

// Optional sublimits only narrow the immutable lifetime Campaign. Calendar
// windows use UTC; an interval's display zone does not move a billing boundary.
type RoutineQuota struct {
	Attempts int64 `json:"maxAttempts"`
	Requests int64 `json:"maxRequests"`
	Tools    int64 `json:"maxTools"`
	ActiveMS int64 `json:"maxActiveMs"`
}

type RoutineWindow struct {
	Period      string       `json:"period"`
	MaxEpisodes int64        `json:"maxEpisodes"`
	Limits      RoutineQuota `json:"limits"`
}

func (q RoutineQuota) fits(l CampaignLimits) bool {
	return q.Attempts > 0 && q.Attempts <= l.Attempts && q.Requests > 0 && q.Requests <= l.Requests && q.Tools >= 0 && q.Tools <= l.Tools && q.ActiveMS > 0 && q.ActiveMS <= l.ActiveMS
}

type RoutineSpec struct {
	Title           string         `json:"title"`
	Objective       string         `json:"objective"`
	Mode            string         `json:"mode"`
	BindingID       string         `json:"bindingId,omitempty"`
	Trigger         RoutineTrigger `json:"trigger"`
	Acceptance      GoalAcceptance `json:"acceptance"`
	Limits          CampaignLimits `json:"limits"`
	RequestedTools  []string       `json:"requestedTools"`
	Discovery       bool           `json:"discovery"`
	MaxItemsPerScan int            `json:"maxItemsPerScan,omitempty" sentinel:"positive"`
	Window          *RoutineWindow `json:"window,omitempty"`
	EpisodeLimits   *RoutineQuota  `json:"episodeLimits,omitempty"`
}

type Routine struct {
	ID, BotID, BindingID, GoalID, SessionID, State, Digest, GrantID, Reason string
	Revision, AuthorityRevision, GrantRevision                              int64
	Spec                                                                    RoutineSpec
	incarnation                                                             string
	scopeGeneration, nextMS                                                 int64
	grantValid                                                              bool
	effective                                                               BudgetLimits
}

const routineTimerSource = "routine:timer"

func isRoutineTimer(g Goal) bool { return g.Mode == "watch" && g.Source == routineTimerSource }

func parseProposal(raw json.RawMessage) (RoutineSpec, error) {
	var p RoutineSpec
	if err := decodeSentinel(raw, &p); err != nil {
		return RoutineSpec{}, err
	}
	if p.RequestedTools == nil {
		p.RequestedTools = []string{}
	}
	if !cardLabel(p.Title) || len(p.Title) > 200 || len(p.RequestedTools) > 1 ||
		len(p.RequestedTools) == 1 && (p.RequestedTools[0] != "show_card" || p.Limits.Tools == 0) {
		return RoutineSpec{}, ErrInvalid
	}
	contract := GoalSpec{BindingID: p.BindingID, Objective: p.Objective, Acceptance: p.Acceptance, Limits: p.Limits}
	if !contract.validContract(time.Now().UnixMilli()) {
		return RoutineSpec{}, ErrInvalid
	}
	if w := p.Window; w != nil {
		if p.Mode != "watch" || (w.Period != "daily" && w.Period != "weekly" && w.Period != "monthly") || w.MaxEpisodes < 1 || w.MaxEpisodes > p.Limits.Attempts || !w.Limits.fits(p.Limits) || w.Limits.Tools == 0 && len(p.RequestedTools) > 0 {
			return RoutineSpec{}, ErrInvalid
		}
	}
	if e := p.EpisodeLimits; e != nil && (!e.fits(p.Limits) || e.Tools == 0 && len(p.RequestedTools) > 0) {
		return RoutineSpec{}, ErrInvalid
	}
	if p.MaxItemsPerScan > 32 || !p.Discovery && p.MaxItemsPerScan != 0 {
		return RoutineSpec{}, ErrInvalid
	}
	t := &p.Trigger
	if t.Kind == "runtime_event" {
		if p.Mode != "watch" || !idRE.MatchString(t.Source) || t.Source == routineTimerSource || !idRE.MatchString(t.EventType) {
			return RoutineSpec{}, ErrInvalid
		}
		if p.Discovery && p.MaxItemsPerScan == 0 {
			p.MaxItemsPerScan = 32
		}
		if t.IntervalSeconds == 0 {
			if t.At != "" || t.Timezone != "" {
				return RoutineSpec{}, ErrInvalid
			}
			return p, nil
		}
		if !p.Discovery || t.IntervalSeconds < 60 || t.IntervalSeconds > 365*86400 {
			return RoutineSpec{}, ErrInvalid
		}
	} else if p.Discovery || t.Source != "" || t.EventType != "" {
		return RoutineSpec{}, ErrInvalid
	}
	if t.Timezone == "Local" || len(t.Timezone) > 128 {
		return RoutineSpec{}, ErrInvalid
	}
	if t.Timezone == "" {
		t.Timezone = "UTC"
	}
	if _, err := time.LoadLocation(t.Timezone); err != nil {
		return RoutineSpec{}, ErrInvalid
	}
	switch t.Kind {
	case "runtime_event": // timed discovery checked above
	case "once":
		if p.Mode != "continuous" || t.IntervalSeconds != 0 {
			return RoutineSpec{}, ErrInvalid
		}
	case "interval":
		// Match the native scheduler's 60s minimum. Intervals are elapsed
		// seconds from a UTC instant, not local clock recurrences across DST.
		if p.Mode != "watch" || p.BindingID != "" || t.IntervalSeconds < 60 || t.IntervalSeconds > 365*86400 {
			return RoutineSpec{}, ErrInvalid
		}
	default:
		return RoutineSpec{}, ErrInvalid
	}
	if t.At != "" {
		at, err := time.Parse(time.RFC3339Nano, t.At)
		if err != nil || at.UnixMilli() <= 0 || at.UnixMilli() >= p.Limits.DeadlineMS || at.Nanosecond()%1e6 != 0 {
			return RoutineSpec{}, ErrInvalid
		}
		t.At = at.UTC().Format(time.RFC3339Nano)
	}
	return p, nil
}

func (r Routine) goalSpec() GoalSpec {
	p := r.Spec
	g := GoalSpec{BotID: r.BotID, BindingID: r.BindingID, AuthorityRevision: r.AuthorityRevision, Mode: p.Mode, Objective: p.Objective, Acceptance: p.Acceptance, Limits: p.Limits}
	switch p.Trigger.Kind {
	case "interval":
		g.Source, g.Incarnation, g.EventType = routineTimerSource, r.incarnation, "routine.slot"
	case "runtime_event":
		g.Source, g.Incarnation, g.EventType = p.Trigger.Source, r.incarnation, p.Trigger.EventType
	}
	return g
}

// The reviewed digest includes the exact authority and source incarnation,
// not just the textual proposal. None of these are chosen by the model.
func (r Routine) contractDigest(spec string) string {
	data, _ := json.Marshal(struct {
		Bot, Session, Incarnation string
		Authority, Scope          int64
		Spec                      string
	}{r.BotID, r.SessionID, r.incarnation, r.AuthorityRevision, r.scopeGeneration, spec})
	return "sha256:" + sha256SumHex(string(data))
}

func stageProposal(ctx context.Context, c *sql.Conn, stage *SentinelStage, owner RunOwner, goal Goal, turn BotTurn) error {
	if (goal.ID == "") == (turn.ID == "") || !idRE.MatchString(stage.ID) || !idRE.MatchString(stage.ExecutionID) {
		return ErrInvalid
	}
	p, err := parseProposal(stage.Args)
	if err != nil {
		return err
	}
	r := Routine{ID: stage.ID, SessionID: owner.SessionID, Spec: p, BotID: turn.BotID, BindingID: turn.BindingID, AuthorityRevision: turn.AuthorityRevision}
	if goal.ID != "" {
		if err := requireManualGoal(ctx, c, goal.ID); err != nil {
			return err
		}
		r.BotID, r.BindingID, r.AuthorityRevision = goal.BotID, goal.BindingID, goal.AuthorityRevision
	}
	if r.BindingID != p.BindingID {
		return ErrBotAuthority
	}
	if err := requireBotAuthority(ctx, c, r.BotID, r.AuthorityRevision, r.BindingID); err != nil {
		return err
	}
	if _, fenced, err := sessionFence(ctx, c, r.SessionID); err != nil {
		return err
	} else if fenced {
		return ErrFenced
	}
	if r.BindingID != "" {
		err = c.QueryRowContext(ctx, `SELECT db_incarnation,scope_generation FROM bot_workspace_bindings WHERE binding_id=? AND state='active'`, r.BindingID).Scan(&r.incarnation, &r.scopeGeneration)
	} else {
		err = c.QueryRowContext(ctx, `SELECT value FROM metadata WHERE key=?`, DBIncarnationKey).Scan(&r.incarnation)
	}
	if err != nil {
		return err
	}
	if p.Trigger.Kind == "runtime_event" && r.BindingID == "" {
		if err := checkWatchSource(ctx, c, Goal{GoalSpec: r.goalSpec()}); err != nil {
			return err
		}
	}
	spec, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = c.ExecContext(ctx, `INSERT INTO routines(routine_id,bot_id,binding_id,authority_revision,scope_generation,incarnation,session_id,run_id,epoch,execution_id,spec,digest,deadline_ms)
	 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, r.ID, r.BotID, nullString(r.BindingID), r.AuthorityRevision, r.scopeGeneration, r.incarnation, r.SessionID, owner.RunID, owner.Epoch, stage.ExecutionID, string(spec), r.contractDigest(string(spec)), p.Limits.DeadlineMS)
	return err
}

const routineSQL = `SELECT r.routine_id,r.bot_id,coalesce(r.binding_id,''),coalesce(r.goal_id,''),r.session_id,r.state,r.digest,coalesce(a.grant_id,''),r.reason,
 r.revision,r.authority_revision,coalesce(a.revision,0),r.spec,r.incarnation,r.scope_generation,coalesce(r.next_ms,0),r.contract_version,
 coalesce(a.state='active' AND a.digest=r.digest AND a.revision=1 AND b.revision=r.authority_revision AND b.revoked=0
 AND a.client_id=b.client_id AND a.generation=b.generation,0)
 FROM routines r LEFT JOIN routine_grants a ON a.routine_id=r.routine_id JOIN bot_authority b ON b.bot_id=r.bot_id `

type routineReader interface {
	rowQuerier
	rowsQuerier
}

func readRoutine(ctx context.Context, q routineReader, where, id string) (Routine, error) {
	var r Routine
	var spec string
	var version int
	err := q.QueryRowContext(ctx, routineSQL+where, id).Scan(&r.ID, &r.BotID, &r.BindingID, &r.GoalID, &r.SessionID, &r.State, &r.Digest, &r.GrantID, &r.Reason, &r.Revision, &r.AuthorityRevision, &r.GrantRevision, &spec, &r.incarnation, &r.scopeGeneration, &r.nextMS, &version, &r.grantValid)
	if errors.Is(err, sql.ErrNoRows) {
		return Routine{}, ErrNotFound
	}
	if err != nil {
		return Routine{}, err
	}
	if spec == "{}" && r.Reason == "session_fenced" {
		r.Spec.RequestedTools = []string{}
		return r, nil
	}
	if r.contractDigest(spec) != r.Digest || json.Unmarshal([]byte(spec), &r.Spec) != nil || r.Spec.RequestedTools == nil || r.Spec.BindingID != r.BindingID {
		return Routine{}, ErrBotConflict
	}
	r.effective.CampaignLimits = r.Spec.Limits
	if version == 2 && r.grantValid {
		g, err := readGoal(ctx, q, r.GoalID)
		if err != nil {
			return Routine{}, err
		}
		r.effective, err = effectiveBudget(ctx, q, g, r)
		if err != nil {
			return Routine{}, err
		}
	}
	return r, nil
}

func (s *Store) Routine(ctx context.Context, id string) (Routine, error) {
	return readRoutine(ctx, s.db, `WHERE r.routine_id=?`, id)
}

func (s *Store) GoalRoutine(ctx context.Context, goalID string) (Routine, error) {
	return readRoutine(ctx, s.db, `WHERE r.goal_id=?`, goalID)
}

func (s *Store) RoutineIDs(ctx context.Context, proposals bool, after string, limit int) ([]string, error) {
	if limit < 1 || limit > 101 {
		return nil, ErrInvalid
	}
	where := `EXISTS(SELECT 1 FROM routine_grants a WHERE a.routine_id=routines.routine_id)`
	if proposals {
		where = `state='proposed'`
	}
	return selectStrings(ctx, s.db, `SELECT routine_id FROM routines WHERE `+where+` AND routine_id>? ORDER BY routine_id LIMIT ?`, after, limit)
}

func requireManualGoal(ctx context.Context, c *sql.Conn, id string) error {
	var bound bool
	if err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM routines WHERE goal_id=?)`, id).Scan(&bound); err != nil {
		return err
	}
	if bound {
		return ErrInvalidTransition
	}
	return nil
}

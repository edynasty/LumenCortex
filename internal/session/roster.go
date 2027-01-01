package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

const seatSelect = `SELECT seat_id,bot_id,authority_revision,binding_id,origin_session_id,display_name,profile_id,paths_json,state,revision,max_requests,max_tools,max_active_ms,max_ext_dispatches,max_ext_wall_ms FROM bot_roster_seats `

func scanSeat(row dispatchScanner) (dispatch.Seat, error) {
	var v dispatch.Seat
	var paths string
	err := row.Scan(&v.ID, &v.BotID, &v.AuthorityRevision, &v.BindingID, &v.OriginSessionID, &v.DisplayName, &v.ProfileID, &paths, &v.State, &v.Revision, &v.MaxRequests, &v.MaxTools, &v.MaxActiveMS, &v.MaxExternal, &v.MaxExternalMS)
	if errors.Is(err, sql.ErrNoRows) {
		return v, ErrNotFound
	}
	if err != nil {
		return v, err
	}
	err = json.Unmarshal([]byte(paths), &v.Paths)
	return v, err
}
func readSeat(ctx context.Context, q rowQuerier, id string) (dispatch.Seat, error) {
	return scanSeat(q.QueryRowContext(ctx, seatSelect+`WHERE seat_id=?`, id))
}
func (s *Store) Seat(ctx context.Context, id string) (dispatch.Seat, error) {
	return readSeat(ctx, s.db, id)
}
func (s *Store) SeatPage(ctx context.Context, bot, binding, cursor string, limit int) ([]dispatch.Seat, error) {
	if limit < 1 || limit > 51 {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, seatSelect+`WHERE bot_id=? AND binding_id=? AND seat_id>? ORDER BY seat_id LIMIT ?`, bot, binding, cursor, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []dispatch.Seat
	for rows.Next() {
		v, err := scanSeat(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}
func seatOperation(ctx context.Context, q rowQuerier, cmd dispatch.SeatCommand) (dispatch.SeatReceipt, error) {
	var r dispatch.SeatReceipt
	var body string
	var match bool
	err := q.QueryRowContext(ctx, `SELECT receipt,actor=? AND intent_digest=? AND action=? AND contract_minor=25 FROM bot_dispatch_commands WHERE operation_id=?`, cmd.Actor, cmd.IntentDigest, cmd.Action, cmd.OperationID).Scan(&body, &match)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	if !match {
		return r, ErrBotConflict
	}
	err = json.Unmarshal([]byte(body), &r)
	return r, err
}
func (s *Store) SeatOperation(ctx context.Context, cmd dispatch.SeatCommand) (dispatch.SeatReceipt, error) {
	return seatOperation(ctx, s.db, cmd)
}
func (s *Store) SeatCommand(ctx context.Context, cmd dispatch.SeatCommand) (dispatch.SeatReceipt, error) {
	var r dispatch.SeatReceipt
	if !idRE.MatchString(cmd.Actor) || !idRE.MatchString(cmd.OperationID) || !botIntentDigest.MatchString(cmd.IntentDigest) || cmd.AuthorityRevision < 1 {
		return r, ErrInvalid
	}
	err := s.writeTx(ctx, func(c *sql.Conn) error {
		var err error
		r, err = seatOperation(ctx, c, cmd)
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		spec := cmd.Spec
		ms := time.Now().UnixMilli()
		create := cmd.Action == "bot.roster.appoint" || cmd.Action == "bot.roster.clone"
		if cmd.Action != "bot.roster.appoint" {
			prev, err := readSeat(ctx, c, cmd.ID)
			if err != nil {
				return err
			}
			if prev.BotID != cmd.BotID || prev.BindingID != spec.BindingID || prev.AuthorityRevision != cmd.AuthorityRevision || prev.Revision != cmd.Revision || prev.State == "archived" {
				return ErrBotConflict
			}
			r = dispatch.SeatReceipt{ID: prev.ID, Revision: prev.Revision + 1, State: cmd.State}
			switch cmd.Action {
			case "bot.roster.clone":
				spec = prev.SeatSpec
				if cmd.Spec.DisplayName != "" {
					spec.DisplayName = cmd.Spec.DisplayName
				}
			case "bot.roster.archive":
				r.State = "archived"
				spec = prev.SeatSpec
			case "bot.roster.update":
				if spec.OriginSessionID != prev.OriginSessionID || r.State != "active" && r.State != "paused" {
					return ErrInvalid
				}
			default:
				return ErrInvalid
			}
			if !create && r.State != "paused" {
				var busy bool
				if err = c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bot_dispatches WHERE seat_id=? AND state NOT IN ('cancelled','blocked','failed','succeeded'))`, prev.ID).Scan(&busy); err != nil {
					return err
				}
				if busy {
					return ErrBotBusy
				}
			}
		}
		if create {
			r = dispatch.SeatReceipt{ID: newGoalID("seat_"), Revision: 1, State: "active"}
		}
		if r.State != "archived" && !spec.Valid() {
			return ErrInvalid
		}
		if err = requireBotAuthority(ctx, c, cmd.BotID, cmd.AuthorityRevision, spec.BindingID); err != nil {
			return err
		}
		var ok bool
		if err = c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bot_authority a JOIN bot_workspace_bindings b USING(bot_id) WHERE a.bot_id=? AND a.client_id=? AND b.binding_id=? AND b.authority_revision=a.revision AND b.state='active')`, cmd.BotID, cmd.Actor, spec.BindingID).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return ErrBotAuthority
		}
		if spec.OriginSessionID != "" && r.State != "archived" {
			if err = c.QueryRowContext(ctx, `SELECT (EXISTS(SELECT 1 FROM goals WHERE control_session_id=?1 AND bot_id=?2) OR EXISTS(SELECT 1 FROM bot_chats WHERE session_id=?1 AND bot_id=?2)) AND NOT EXISTS(SELECT 1 FROM source_fences WHERE scope_kind IN ('session','privacy') AND scope_ref=?1)`, spec.OriginSessionID, cmd.BotID).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return ErrFenced
			}
		}
		if r.State == "active" {
			var n int
			if err = c.QueryRowContext(ctx, `SELECT count(*) FROM bot_roster_seats WHERE state='active' AND seat_id<>?`, r.ID).Scan(&n); err != nil {
				return err
			}
			if n >= 16 {
				return ErrBotBusy
			}
		}
		paths, _ := json.Marshal(append([]string{}, spec.Paths...))
		if create {
			err = updateOne(ctx, c, `INSERT INTO bot_roster_seats(seat_id,bot_id,authority_revision,binding_id,origin_session_id,display_name,profile_id,paths_json,max_requests,max_tools,max_active_ms,max_ext_dispatches,max_ext_wall_ms,created_ms,updated_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, []any{r.ID, cmd.BotID, cmd.AuthorityRevision, spec.BindingID, spec.OriginSessionID, spec.DisplayName, spec.ProfileID, string(paths), spec.MaxRequests, spec.MaxTools, spec.MaxActiveMS, spec.MaxExternal, spec.MaxExternalMS, ms, ms})
		} else {
			err = updateOne(ctx, c, `UPDATE bot_roster_seats SET revision=revision+1,state=?,display_name=?,profile_id=?,paths_json=?,max_requests=?,max_tools=?,max_active_ms=?,max_ext_dispatches=?,max_ext_wall_ms=?,updated_ms=? WHERE seat_id=? AND revision=?`, []any{r.State, spec.DisplayName, spec.ProfileID, string(paths), spec.MaxRequests, spec.MaxTools, spec.MaxActiveMS, spec.MaxExternal, spec.MaxExternalMS, ms, r.ID, cmd.Revision})
			if err == nil {
				_, err = c.ExecContext(ctx, `UPDATE bot_execution_grants SET state='revoked',revision=revision+1 WHERE state='active' AND order_id IN (SELECT order_id FROM bot_work_orders WHERE json_extract(spec,'$.seatId')=? UNION SELECT order_id FROM bot_dispatches WHERE seat_id=?)`, r.ID, r.ID)
			}
		}
		if err != nil {
			return err
		}
		body, _ := json.Marshal(r)
		return updateOne(ctx, c, `INSERT INTO bot_dispatch_commands(operation_id,actor,action,intent_digest,receipt,contract_minor) VALUES(?,?,?,?,?,25)`, []any{cmd.OperationID, cmd.Actor, cmd.Action, cmd.IntentDigest, string(body)})
	})
	if err != nil {
		return dispatch.SeatReceipt{}, err
	}
	return r, nil
}

func checkSeatOrder(ctx context.Context, q rowQuerier, o dispatch.Order) error {
	if o.SeatID == "" {
		return nil
	}
	v, err := readSeat(ctx, q, o.SeatID)
	if err != nil {
		return err
	}
	profile := v.ProfileID
	if profile == "default" {
		profile = ""
	}
	if v.State != "active" || v.BotID != o.BotID || v.AuthorityRevision != o.AuthorityRevision || v.Revision != o.SeatRevision || v.BindingID != o.BindingID || profile != o.ProfileID {
		return ErrBotAuthority
	}
	for _, path := range o.Paths {
		if !dispatch.InScope(path, v.Paths) {
			return ErrBotAuthority
		}
	}
	return nil
}

// The reservation ledger is the only seat balance. Unknown usage keeps
// the residual, not a second copy of the known spend. Zero is unlimited.
func checkSeatCapacity(ctx context.Context, c *sql.Conn, o dispatch.Order, exclude string) error {
	if o.SeatID == "" {
		return nil
	}
	v, err := readSeat(ctx, c, o.SeatID)
	if err != nil {
		return err
	}
	var used BudgetUnits
	err = c.QueryRowContext(ctx, `SELECT coalesce(sum(CASE WHEN r.state IN ('held','conditional') THEN max_requests ELSE requests+unknown_requests END),0),
 coalesce(sum(CASE WHEN r.state IN ('held','conditional') THEN max_tools ELSE tools+unknown_tools END),0),
 coalesce(sum(CASE WHEN r.state IN ('held','conditional') THEN max_ms ELSE active_ms+unknown_ms END),0),
 coalesce(sum(CASE WHEN r.state IN ('held','conditional') THEN max_ext_dispatches ELSE ext_dispatches+unknown_ext_dispatches END),0),
 coalesce(sum(CASE WHEN r.state IN ('held','conditional') THEN max_ext_ms ELSE ext_wall_ms+unknown_ext_ms END),0)
 FROM bot_dispatch_reservations r JOIN bot_dispatches d USING(dispatch_id) WHERE d.seat_id=? AND d.dispatch_id<>? AND r.state<>'released'`, o.SeatID, exclude).Scan(&used.Requests, &used.Tools, &used.ActiveMS, &used.ExtDispatches, &used.ExtWallMS)
	if err != nil {
		return err
	}
	ask := dispatchUnits(o)
	fits := func(cap, spent, add int64) bool { return cap == 0 || add <= cap-spent }
	if !fits(v.MaxRequests, used.Requests, ask.Requests) || !fits(v.MaxTools, used.Tools, ask.Tools) || !fits(v.MaxActiveMS, used.ActiveMS, ask.ActiveMS) || !fits(v.MaxExternal, used.ExtDispatches, ask.ExtDispatches) || !fits(v.MaxExternalMS, used.ExtWallMS, ask.ExtWallMS) {
		return ErrGoalBudget
	}
	return nil
}

type seatOption struct {
	ID       string `json:"seatId"`
	Revision int64  `json:"seatRevision"`
	Profile  string `json:"profileId"`
}

func seatOptions(ctx context.Context, c *sql.Conn, e dispatch.Envelope) ([]seatOption, error) {
	if !e.AllowSeatManagement {
		return nil, nil
	}
	rows, err := c.QueryContext(ctx, `SELECT seat_id,revision,coalesce(nullif(profile_id,''),'default') FROM bot_roster_seats s WHERE bot_id=? AND authority_revision=? AND binding_id=? AND state='active' AND NOT EXISTS(SELECT 1 FROM bot_dispatches d WHERE d.seat_id=s.seat_id AND d.state NOT IN ('cancelled','blocked','failed','succeeded')) ORDER BY seat_id LIMIT 16`, e.BotID, e.AuthorityRevision, e.BindingID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []seatOption
	for rows.Next() {
		var v seatOption
		if err = rows.Scan(&v.ID, &v.Revision, &v.Profile); err != nil {
			return nil, err
		}
		if slices.Contains(e.AllowedProfiles, v.Profile) {
			out = append(out, v)
		}
	}
	return out, rows.Err()
}

// Match worker and serial verification samples in the same Goal. A fast
// publication reused a certificate; it provides no check duration sample.
func suggestSlots(ctx context.Context, c *sql.Conn, e dispatch.Envelope) (int, error) {
	if !e.AllowSeatManagement {
		return 0, nil
	}
	rows, err := c.QueryContext(ctx, `SELECT r.active_ms,json_extract(a.receipt,'$.VerifyMS')-m.verify_remaining_ms AS verify_ms
 FROM bot_dispatch_merges m JOIN bot_dispatch_commands a ON a.operation_id=m.operation_id
 JOIN bot_dispatch_reservations r ON r.dispatch_id=m.dispatch_id
 WHERE m.goal_id=? AND m.state='applied' AND r.state='settled' AND r.active_ms>0 AND verify_ms>0
 ORDER BY m.settled_ms DESC,m.merge_id LIMIT 31`, e.GoalID)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var work, checks []int64
	for rows.Next() {
		var w, v int64
		if err = rows.Scan(&w, &v); err != nil {
			return 0, err
		}
		work = append(work, w)
		checks = append(checks, v)
	}
	if err = rows.Err(); err != nil {
		return 0, err
	}
	return slotHint(work, checks), nil
}
func slotHint(work, checks []int64) int {
	if len(work) == 0 || len(checks) == 0 {
		return 1
	}
	twiceMedian := func(ms []int64) int64 { slices.Sort(ms); return ms[(len(ms)-1)/2] + ms[len(ms)/2] }
	v := twiceMedian(checks)
	if v <= 0 {
		return 1
	}
	return int(min(8, max(1, twiceMedian(work)/v)))
}

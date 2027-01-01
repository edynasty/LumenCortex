package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/edynasty/LumenCortex/internal/dispatch"
)

func (s *Store) DispatchOrderPage(ctx context.Context, order, goal, cursor string, limit int) ([]dispatch.Order, error) {
	if limit < 1 || limit > 51 {
		return nil, ErrInvalid
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+orderColumns+orderFrom+`WHERE (?1='' OR o.order_id=?1) AND (?2='' OR o.goal_id=?2) AND o.order_id>?3 ORDER BY o.order_id LIMIT ?4`, order, goal, cursor, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []dispatch.Order
	for rows.Next() {
		var o dispatch.Order
		if err := scanOrder(rows, &o); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

const activeOrderFrom = ` FROM bot_work_orders o JOIN bot_execution_grants a ON a.order_id=coalesce(o.template_id,o.order_id)
 JOIN bot_workspace_bindings b ON b.binding_id=o.binding_id AND b.bot_id=o.bot_id AND b.workspace_id=o.workspace_id AND b.db_incarnation=o.incarnation AND b.scope_generation=o.scope_generation AND b.authority_revision=o.authority_revision
 JOIN bot_authority x ON x.bot_id=b.bot_id AND x.revision=o.authority_revision AND x.client_id=o.issuer AND x.generation=a.generation AND x.revoked=0
 JOIN goals g ON g.goal_id=o.goal_id AND g.authority_revision=o.authority_revision
 JOIN session_goal_policy p ON p.session_id=g.control_session_id AND p.enabled=1
 WHERE (o.spec_version=1 OR EXISTS (SELECT 1 FROM bot_delegation_envelopes env WHERE env.envelope_id=o.envelope_id AND env.state='active' AND env.expires_ms>?1)) AND a.state='active' AND a.expires_ms>?1 AND (o.episode_id IS NULL OR o.episode_id=g.episode_id) AND (o.routine_id IS NULL OR o.template_id IS NOT NULL OR o.envelope_id IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatches d WHERE d.order_id=o.order_id)`

// Distinct summary only. Do not materialize private work orders to render a
// page of bindings, or advertise the harness of a spent or expired grant.
func (s *Store) AvailableDispatchHarnesses(ctx context.Context, botID, issuer string, write bool) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT o.binding_id,json_extract(o.spec,'$.harness') AS harness`+activeOrderFrom+`
 AND o.bot_id=?2 AND o.issuer=?3 AND b.state='active' AND g.desired='active'
 AND (?4 OR (json_extract(o.spec,'$.harness')='lcx' AND json_array_length(o.spec,'$.paths')=0))
 UNION SELECT e.binding_id,h.value AS harness FROM (SELECT e.binding_id,e.spec `+liveEnvelopeFrom+` AND e.bot_id=?2 AND e.client_id=?3) e, json_each(e.spec,'$.allowedHarnesses') h
 WHERE ?4 OR (h.value='lcx' AND json_array_length(e.spec,'$.allowedPaths')=0) ORDER BY 1,2`, time.Now().UnixMilli(), botID, issuer, write)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string][]string)
	for rows.Next() {
		var id, h string
		if err := rows.Scan(&id, &h); err != nil {
			return nil, err
		}
		out[id] = append(out[id], h)
	}
	return out, rows.Err()
}

func IsWorkspaceTool(tool string) bool {
	switch tool {
	case "workspace_list", "workspace_order_derive", "workspace_dispatch", "workspace_steer", "workspace_cancel":
		return true
	}
	return false
}

type workspaceListArgs struct {
	Cursor         string `json:"cursor"`
	Limit          int    `json:"limit" sentinel:"positive"`
	IncludeBlocked bool   `json:"includeBlocked"`
}

func parseWorkspace(tool string, raw json.RawMessage) (dispatch.Command, workspaceListArgs, error) {
	var cmd dispatch.Command
	var page workspaceListArgs
	switch tool {
	case "workspace_list":
		page.Limit = 20
		if decodeSentinel(raw, &page) != nil || page.Limit > 50 || page.Cursor != "" && !idRE.MatchString(page.Cursor) {
			return cmd, page, ErrInvalid
		}
		cmd.Action = "list"
	case "workspace_order_derive":
		var d dispatch.Derivation
		if decodeSentinel(raw, &d) != nil || !idRE.MatchString(d.EnvelopeID) || d.Revision <= 0 || len(d.Objective) == 0 || len(d.Objective) > 8192 || len(d.Paths) > 32 || len(d.GuardChecks) > 32 || d.Harness != dispatch.Native && d.Harness != dispatch.OMP {
			return cmd, page, ErrInvalid
		}
		cmd.Action, cmd.Derivation = "derive", d
	case "workspace_dispatch":
		var batch struct {
			BindingID string               `json:"bindingId"`
			Slots     []dispatch.BatchSlot `json:"slots"`
		}
		if decodeSentinel(raw, &batch) == nil && idRE.MatchString(batch.BindingID) && validBatch(batch.Slots) {
			cmd.Action, cmd.BindingID, cmd.Slots = "batch", batch.BindingID, batch.Slots
			break
		}
		var p struct {
			BindingID string `json:"bindingId"`
			OrderID   string `json:"workOrderRef"`
			Revision  int64  `json:"expectedOrderRevision"`
			Harness   string `json:"harness"`
		}
		if decodeSentinel(raw, &p) != nil || !idRE.MatchString(p.BindingID) || !idRE.MatchString(p.OrderID) || p.Revision <= 0 || p.Harness != "" && p.Harness != dispatch.Native && p.Harness != dispatch.OMP {
			return cmd, page, ErrInvalid
		}
		cmd.Action, cmd.BindingID, cmd.OrderID, cmd.Revision, cmd.Harness = "start", p.BindingID, p.OrderID, p.Revision, p.Harness
	case "workspace_steer":
		var p struct {
			ID       string `json:"dispatchId"`
			Revision int64  `json:"expectedControlRevision"`
			Ref      string `json:"instructionRef"`
		}
		if decodeSentinel(raw, &p) != nil || !idRE.MatchString(p.ID) || !idRE.MatchString(p.Ref) || p.Revision <= 0 {
			return cmd, page, ErrInvalid
		}
		cmd.Action, cmd.DispatchID, cmd.Revision, cmd.InstructionID = "steer", p.ID, p.Revision, p.Ref
	case "workspace_cancel":
		var p struct {
			ID       string `json:"dispatchId"`
			Revision int64  `json:"expectedControlRevision"`
			Reason   string `json:"reason"`
		}
		if decodeSentinel(raw, &p) != nil || !idRE.MatchString(p.ID) || p.Revision <= 0 || p.Reason != "no_longer_needed" && p.Reason != "scope_changed" && p.Reason != "owner_request" {
			return cmd, page, ErrInvalid
		}
		cmd.Action, cmd.DispatchID, cmd.Revision, cmd.Reason = "cancel", p.ID, p.Revision, p.Reason
	default:
		return cmd, page, ErrInvalid
	}
	return cmd, page, nil
}

type workspaceEnvelope struct {
	SuggestedSlots int          `json:"suggestedSlots,omitempty"`
	Seats          []seatOption `json:"seats,omitempty"`
	Cognition      string       `json:"maxCognitionMode,omitempty"`
	ID             string       `json:"envelopeId"`
	BindingID      string       `json:"bindingId"`
	Revision       int64        `json:"expectedRevision"`
	Harnesses      []string     `json:"harnesses"`
	ExpiresMS      int64        `json:"expiresMs"`
}

type workspaceItem struct {
	BindingID   string `json:"bindingId"`
	WorkspaceID string `json:"workspaceId"`
	State       string `json:"state"`
	OrderID     string `json:"workOrderRef"`
	Revision    int64  `json:"expectedOrderRevision"`
	Harness     string `json:"harness"`
}

// WorkspaceReceipt reads only the current Goal's Home ledger. The actual
// mutation re-parses the same args and checks its revision at result commit.
func (s *Store) WorkspaceReceipt(ctx context.Context, l GoalLease, stage *SentinelStage) (string, error) {
	cmd, p, err := parseWorkspace(stage.Tool, stage.Args)
	if err != nil {
		return "", err
	}
	c, err := s.db.Conn(ctx)
	if err != nil {
		return "", err
	}
	defer c.Close()
	a, err := scanAttempt(c.QueryRowContext(ctx, attemptSQL+`WHERE attempt_id=?`, l.ID))
	if err != nil {
		return "", err
	}
	if err := liveGoal(ctx, c, a, l); err != nil {
		return "", err
	}
	if cmd.Action == "derive" {
		env, err := activeEnvelope(ctx, c, a.GoalID, time.Now().UnixMilli())
		if err != nil {
			return "", err
		}
		d := cmd.Derivation
		if d.EnvelopeID != env.ID || d.Revision != env.Revision {
			return "", ErrBotConflict
		}
		r := workspaceItem{BindingID: env.BindingID, WorkspaceID: env.WorkspaceID, State: "authorized", OrderID: stage.ID, Revision: 1, Harness: d.Harness}
		body, err := json.Marshal(r)
		if err != nil || len(body) > 2048 {
			return "", ErrInvalid
		}
		return string(body), nil
	}
	if cmd.Action == "batch" {
		for _, v := range cmd.Slots {
			o, err := readDispatchOrder(ctx, c, v.OrderID)
			if err != nil {
				return "", err
			}
			if o.GoalID != a.GoalID || o.EpisodeID != a.EpisodeID || o.BindingID != cmd.BindingID || o.EnvelopeID == "" || o.State != "authorized" || o.Revision != v.Revision || v.Digest != "" && o.Digest != v.Digest {
				return "", ErrBotConflict
			}
		}
		body, err := json.Marshal(batchReceipt(stage.ID, "staged", cmd.Slots))
		if err != nil || len(body) > 2048 {
			return "", ErrInvalid
		}
		return string(body), nil
	}
	if cmd.Action == "list" {
		return workspaceList(ctx, c, a, p)
	}
	r := struct {
		ID       string `json:"dispatchId"`
		State    string `json:"state"`
		Harness  string `json:"harness"`
		Revision int64  `json:"controlRevision"`
	}{ID: cmd.DispatchID, State: "queued", Revision: cmd.Revision + 1}
	if cmd.Action == "start" {
		o, err := readDispatchOrder(ctx, c, cmd.OrderID)
		if err != nil {
			return "", err
		}
		if o.GoalID != a.GoalID || o.BindingID != cmd.BindingID || o.State != "authorized" || o.Revision != cmd.Revision || cmd.Harness != "" && cmd.Harness != o.Harness {
			return "", ErrBotConflict
		}
		r.ID, r.State, r.Harness, r.Revision = stage.ID, "staged", o.Harness, 1
	} else {
		j, err := readDispatch(ctx, c, cmd.DispatchID)
		if err != nil {
			return "", err
		}
		if j.Order.GoalID != a.GoalID || j.Order.EpisodeID != a.EpisodeID || j.ControlRevision != cmd.Revision {
			return "", ErrBotConflict
		}
		r.Harness = j.Order.Harness
		if cmd.Action == "cancel" {
			r.State = "cancelling"
			if j.State == "staged" {
				r.State = "cancelled"
			}
		}
	}
	data, err := json.Marshal(r)
	if len(data) > 2<<10 {
		return "", ErrInvalid
	}
	return string(data), err
}

func workspaceList(ctx context.Context, c *sql.Conn, a GoalAttempt, p workspaceListArgs) (string, error) {
	rows, err := c.QueryContext(ctx, `SELECT o.binding_id,o.workspace_id,b.state,o.order_id,o.revision,json_extract(o.spec,'$.harness')`+activeOrderFrom+`
 AND o.goal_id=?2 AND g.episode_id=?3 AND (?4 OR b.state='active') AND o.order_id>?5 ORDER BY o.order_id LIMIT ?6`, time.Now().UnixMilli(), a.GoalID, a.EpisodeID, p.IncludeBlocked, p.Cursor, p.Limit+1)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	page := struct {
		Items    []workspaceItem    `json:"items"`
		Envelope *workspaceEnvelope `json:"envelope,omitempty"`
		Cursor   string             `json:"nextCursor,omitempty"`
	}{Items: []workspaceItem{}}
	// Reserve space for the cursor; never truncate a JSON value.
	remaining := (16 << 10) - 512
	if p.Cursor == "" {
		e, err := activeEnvelope(ctx, c, a.GoalID, time.Now().UnixMilli())
		if err != nil && !errors.Is(err, ErrNotFound) {
			return "", err
		}
		if err == nil {
			seats, err := seatOptions(ctx, c, e)
			if err != nil {
				return "", err
			}
			suggested, err := suggestSlots(ctx, c, e)
			if err != nil {
				return "", err
			}
			page.Envelope = &workspaceEnvelope{SuggestedSlots: suggested, ID: e.ID, BindingID: e.BindingID, Revision: e.Revision, Harnesses: e.AllowedHarnesses, ExpiresMS: e.ExpiresMS, Seats: seats, Cognition: e.MaxCognitionMode}
			encoded, err := json.Marshal(page.Envelope)
			if err != nil {
				return "", err
			}
			remaining -= len(encoded)
		}
	}
	for rows.Next() {
		var v workspaceItem
		if err := rows.Scan(&v.BindingID, &v.WorkspaceID, &v.State, &v.OrderID, &v.Revision, &v.Harness); err != nil {
			return "", err
		}
		encoded, err := json.Marshal(v)
		if err != nil {
			return "", err
		}
		remaining -= len(encoded) + 1
		if remaining < 0 || len(page.Items) == p.Limit {
			if len(page.Items) == 0 {
				return "", ErrInvalid
			}
			page.Cursor = page.Items[len(page.Items)-1].OrderID
			break
		}
		page.Items = append(page.Items, v)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	data, err := json.Marshal(page)
	if len(data) > 16<<10 {
		return "", ErrInvalid
	}
	return string(data), err
}

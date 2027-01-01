package session

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/bot"
)

// SentinelStage is transient. Only a successful, paired native tool commit can
// turn one into a durable request; the model cannot supply an execution ID.
type SentinelStage struct {
	ID, Tool, ExecutionID string
	Args                  json.RawMessage
}

func PrepareSentinel(tool string, raw json.RawMessage) (*SentinelStage, error) {
	var prefix string
	switch tool {
	case "report_contract_drift":
		if err := decodeSentinel(raw, &struct{}{}); err != nil {
			return nil, err
		}
		prefix = "drift_"
	case "show_card":
		if _, err := parseCard(raw); err != nil {
			return nil, ErrInvalid
		}
		prefix = "card_"
	case "propose_routine":
		if _, err := parseProposal(raw); err != nil {
			return nil, ErrInvalid
		}
		prefix = "routine_"
	case "workspace_list", "workspace_order_derive", "workspace_dispatch", "workspace_steer", "workspace_cancel":
		if _, _, err := parseWorkspace(tool, raw); err != nil {
			return nil, err
		}
		prefix = "dispatch_"
		if tool == "workspace_order_derive" {
			prefix = "order_"
		}
	default:
		return nil, ErrInvalid
	}
	return &SentinelStage{ID: newGoalID(prefix), Tool: tool, Args: raw}, nil
}

// Check decoded strings, not their JSON spelling. Follow the finite schema,
// so a duplicate, a case-folded alias or null cannot silently drop a limit.
func decodeSentinel(raw json.RawMessage, out any) error {
	if len(raw) > 16<<10 || !utf8.Valid(raw) {
		return ErrInvalid
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if !sentinelValue(dec, reflect.TypeOf(out).Elem(), false) {
		return ErrInvalid
	}
	if _, err := dec.Token(); err != io.EOF || json.Unmarshal(raw, out) != nil {
		return ErrInvalid
	}
	return nil
}

func sentinelValue(d *json.Decoder, t reflect.Type, positive bool) bool {
	token, err := d.Token()
	if err != nil || token == nil {
		return false
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Struct:
		if token != json.Delim('{') {
			return false
		}
		var seen uint64
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return false
			}
			index := -1
			for i := range t.NumField() {
				name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
				if name != "" && name != "-" && key == name {
					index = i
					break
				}
			}
			if index < 0 || index >= 64 || seen&(1<<index) != 0 {
				return false
			}
			field := t.Field(index)
			if !sentinelValue(d, field.Type, field.Tag.Get("sentinel") == "positive") {
				return false
			}
			seen |= 1 << index
		}
		end, err := d.Token()
		return err == nil && end == json.Delim('}')
	case reflect.Slice:
		if token != json.Delim('[') {
			return false
		}
		for d.More() {
			if !sentinelValue(d, t.Elem(), false) {
				return false
			}
		}
		end, err := d.Token()
		return err == nil && end == json.Delim(']')
	case reflect.String:
		v, ok := token.(string)
		return ok && bot.SafeText(v) && !strings.ContainsRune(v, utf8.RuneError)
	case reflect.Bool:
		_, ok := token.(bool)
		return ok
	case reflect.Int, reflect.Int64:
		n, ok := token.(json.Number)
		if !ok || !positive {
			return ok
		}
		// Zero would otherwise turn a scheduled scan into a live watch or
		// silently replace an explicit page limit with the maximum.
		v, err := n.Int64()
		return err == nil && v > 0
	}
	return false
}

// A missing Goal lease must not turn a managed invocation into a free manual
// one. Bind the answered envelope and exact running owner before charging.
func admitSentinel(ctx context.Context, c *sql.Conn, a ExecutionAdmission) error {
	if a.ParentToolCallID != "" || a.ToolCallID == "" || a.RunID == "" {
		return ErrRunAdmission
	}
	var attempt string
	err := c.QueryRowContext(ctx, `SELECT coalesce(g.attempt_id,'') FROM request_envelopes r
 JOIN sessions s ON s.id=r.session_id AND s.current_run_id=r.run_id AND s.status='running'
 LEFT JOIN goal_attempts g ON g.session_id=s.id AND g.run_id=r.run_id AND g.run_epoch=s.run_epoch AND g.state='running'
 WHERE r.request_id=? AND r.session_id=? AND r.run_id=? AND r.purpose=? AND r.state='answered'
 AND NOT EXISTS(SELECT 1 FROM derived_origins WHERE kind='execution' AND session_id=r.session_id AND run_id=r.run_id AND source_ref=r.request_id AND derived_from=?)`,
		a.RequestID, a.SessionID, a.RunID, PurposeMain, encodeExecutionCallRef(a.ToolCallID, "")).Scan(&attempt)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrRunAdmission
	}
	if err != nil {
		return err
	}
	if lease, ok := ctx.Value(goalLeaseKey{}).(GoalLease); ok {
		if attempt == "" || lease.ID != attempt {
			return ErrRunAdmission
		}
		return admitCampaignUnit(ctx, c, lease, nil)
	}
	if attempt != "" || IsWorkspaceTool(a.ToolName) {
		return ErrRunAdmission
	}
	if err := liveBotTurn(ctx, c, a.SessionID, a.RunID); err != nil {
		return err
	}
	return admitTurnTool(ctx, c, a.SessionID)
}

// The same BEGIN IMMEDIATE owns admission evidence, source fences, the
// assistant/tool pair, the domain record and the execution outcome.
func stageSentinel(ctx context.Context, c *sql.Conn, commit ToolCommit) error {
	stage := *commit.Sentinel
	x, o := commit.Execution, commit.Owner
	if x == nil || x.Outcome != OutcomeComplete || commit.OK == nil || !*commit.OK || o.SessionID != commit.SessionID || o.RunID != commit.RunID || commit.Message.Name != stage.Tool || commit.Message.ToolCallID == "" || !idRE.MatchString(stage.ID) {
		return ErrRunAdmission
	}
	if err := requireOutcomeOwner(ctx, c, o, "running"); err != nil {
		return err
	}
	var admitted bool
	err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM derived_origins WHERE kind='execution' AND session_id=? AND run_id=? AND execution_id=? AND outcome='admitted' AND tool_name=? AND derived_from=? AND args_digest=?)`, o.SessionID, o.RunID, x.ExecutionID, stage.Tool, encodeExecutionCallRef(commit.Message.ToolCallID, ""), fmt.Sprintf("sha256:%x", sha256.Sum256(stage.Args))).Scan(&admitted)
	if err != nil {
		return err
	}
	if !admitted {
		return ErrRunAdmission
	}
	stage.ExecutionID = x.ExecutionID
	if stage.Tool == "report_contract_drift" {
		return stageContractDrift(ctx, c, commit)
	}
	var g Goal
	var turn BotTurn
	a, err := scanAttempt(c.QueryRowContext(ctx, attemptSQL+`WHERE session_id=? AND run_id=? AND run_epoch=? AND state='running'`, o.SessionID, o.RunID, o.Epoch))
	if err == nil {
		if err = liveGoal(ctx, c, a, a.Lease()); err != nil {
			return err
		}
		g, err = readGoal(ctx, c, a.GoalID)
		if err != nil {
			return err
		}
	} else if errors.Is(err, ErrNotFound) {
		turn, err = scanBotTurn(c.QueryRowContext(ctx, botTurnSelect+`WHERE session_id=? AND run_id=? AND epoch=? AND state='running'`, o.SessionID, o.RunID, o.Epoch))
		if err != nil {
			return err
		}
		if !turn.LeaseUntil.After(time.Now()) {
			return ErrBotConflict
		}
		if err = requireBotAuthority(ctx, c, turn.BotID, turn.AuthorityRevision, turn.BindingID); err != nil {
			return err
		}
	} else {
		return err
	}
	switch stage.Tool {
	case "show_card":
		if g.ID != "" {
			r, err := admittedRoutine(ctx, c, g, time.Now().UnixMilli())
			if err != nil {
				return err
			}
			if r.ID != "" && len(r.Spec.RequestedTools) == 0 {
				return ErrBotAuthority
			}
		}
		return stageCard(ctx, c, &stage, o, g, turn)
	case "propose_routine":
		return stageProposal(ctx, c, &stage, o, g, turn)
	case "workspace_list", "workspace_order_derive", "workspace_dispatch", "workspace_steer", "workspace_cancel":
		cmd, _, err := parseWorkspace(stage.Tool, stage.Args)
		if err != nil {
			return err
		}
		if cmd.Action == "start" {
			o, err := readDispatchOrder(ctx, c, cmd.OrderID)
			if err != nil {
				return err
			}
			if o.EnvelopeID != "" {
				cmd.ContractMinor, cmd.Digest = 23, o.Digest
			}
		}
		return stageWorkspace(ctx, c, g, a, stage, cmd)
	default:
		return ErrInvalid
	}
}

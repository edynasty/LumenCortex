package daemon

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/session"
)

// Before generic recovery makes outcome_unknown absorbing, join reservations
// to exact native admissions. No prompt, model call or side effect is replayed.
func (d *Daemon) recoverGlobalReceipts(ctx context.Context) error {
	g := d.globalReceipts
	rows, err := g.db.QueryContext(ctx, `SELECT namespace, command_id, principal_id, intent_digest, method
		FROM host_command_receipts WHERE phase='reserved' AND workspace_id=? AND (method IN (?,?,?,?,?,?,?,?,?,?,?) OR method LIKE 'bot.roster.%' OR method LIKE 'bot.dispatch.%' OR method LIKE 'bot.delegation.%' OR method IN (?,?,?))`, GlobalControlWorkspace,
		hostapi.MethodBotTurnStart, hostapi.MethodBotChatSend, hostapi.MethodCardAnswer, hostapi.MethodCardCancel, hostapi.MethodRoutineApprove, hostapi.MethodRoutineReject,
		hostapi.MethodRoutineEnable, hostapi.MethodRoutinePause, hostapi.MethodRoutineDisable, hostapi.MethodRoutineRevoke, hostapi.MethodNotificationChannelTest, hostapi.MethodGoalCreateV2, hostapi.MethodGoalCreateDelivery, hostapi.MethodGoalBudgetUpdateV2)
	if err != nil {
		return err
	}
	var pending []session.HostCommandReceipt
	for rows.Next() {
		r := session.HostCommandReceipt{WorkspaceID: GlobalControlWorkspace}
		if err := rows.Scan(&r.Namespace, &r.CommandID, &r.PrincipalID, &r.IntentDigest, &r.Method); err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, r)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, rec := range pending {
		for _, b := range d.bots.homes {
			result := b.recoverCommand(ctx, rec)
			if result == nil {
				continue
			}
			body, err := json.Marshal(result)
			if err != nil {
				return err
			}
			rec.Phase, rec.ResultJSON, rec.Outcome = session.HostReceiptSettled, string(body), "succeeded"
			if err := g.Commit(ctx, rec); err != nil {
				return err
			}
			break
		}
	}
	return g.recoverOrphans(ctx)
}

func (b *managedBot) recoverCommand(ctx context.Context, rec session.HostCommandReceipt) any {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.engine == nil || b.state != "ready" || b.authority.ClientID != rec.PrincipalID {
		return nil
	}
	s := b.engine.BotStore()
	if rec.Method == hostapi.MethodGoalBudgetUpdateV2 {
		r, err := s.GoalBudgetUpdate(ctx, session.NativeCommandID(rec, s.DBIncarnation()), rec.PrincipalID, rec.IntentDigest)
		if err == nil {
			return hostapi.GoalResult(r)
		}
		return nil
	}
	if action, ok := strings.CutPrefix(rec.Method, "bot.delegation."); ok {
		r, err := s.EnvelopeOperation(ctx, session.NativeCommandID(rec, s.DBIncarnation()), rec.PrincipalID, rec.IntentDigest, action)
		if err == nil {
			return envelopeResult(b.id, r)
		}
		return nil
	}
	if rec.Method == hostapi.MethodGoalCreateV2 || rec.Method == hostapi.MethodGoalCreateDelivery {
		creation := s.GoalCreation
		if rec.Method == hostapi.MethodGoalCreateDelivery {
			creation = s.DeliveryGoalCreation
		}
		r, err := creation(ctx, session.NativeCommandID(rec, s.DBIncarnation()), rec.PrincipalID, rec.IntentDigest)
		if err == nil && r.BotID == b.id {
			return hostapi.GoalResult(r)
		}
		return nil
	}
	if hostapi.IsDispatchMethod(rec.Method) {
		if hostapi.IsRosterMethod(rec.Method) {
			r, err := s.SeatOperation(ctx, dispatch.SeatCommand{OperationID: session.NativeCommandID(rec, s.DBIncarnation()), Actor: rec.PrincipalID, IntentDigest: rec.IntentDigest, Action: rec.Method})
			if err != nil {
				return nil
			}
			return seatReceipt(b.id, r)
		}
		if rec.Method == hostapi.MethodDispatchStartBatch {
			r, err := s.BatchOperation(ctx, session.NativeCommandID(rec, s.DBIncarnation()), rec.PrincipalID, rec.IntentDigest)
			if err != nil {
				return nil
			}
			return batchResult(b.id, r)
		}
		if publicationMethod(rec.Method) {
			m, err := s.MergeOperation(ctx, session.NativeCommandID(rec, s.DBIncarnation()), rec.PrincipalID, rec.IntentDigest, rec.Method)
			if err != nil {
				return nil
			}
			return publicationView(b.id, m)
		}
		if strings.HasSuffix(rec.Method, "V2") {
			action := strings.TrimSuffix(strings.TrimPrefix(rec.Method, "bot.dispatch."), "V2")
			r, err := s.CandidateOperation(ctx, session.NativeCommandID(rec, s.DBIncarnation()), rec.PrincipalID, rec.IntentDigest, action)
			if err != nil {
				return nil
			}
			return candidateResult(b.id, action, r)
		}
		r, err := s.DispatchByOperation(ctx, session.NativeCommandID(rec, s.DBIncarnation()), rec.IntentDigest)
		if err != nil {
			return nil
		}
		o, err := s.DispatchOrder(ctx, r.OrderID)
		if err == nil && o.BotID == b.id && o.Issuer == rec.PrincipalID && o.AuthorityRevision == b.authority.Revision {
			return dispatchResult(b.id, r)
		}
		return nil
	}
	switch rec.Method {
	case hostapi.MethodBotTurnStart, hostapi.MethodBotChatSend:
		t, err := s.BotTurnByOperation(ctx, session.NativeCommandID(rec, s.DBIncarnation()))
		if err == nil && t.AuthorityRevision == b.authority.Revision && t.IntentDigest == rec.IntentDigest && t.RunID != "" && t.SessionID != "" && t.Epoch > 0 {
			return hostapi.BotTurnResult{TurnID: t.ID, State: "admitted"}
		}
	case hostapi.MethodCardAnswer, hostapi.MethodCardCancel:
		v, err := s.CardByOperation(ctx, rec)
		if err == nil && v.BotID == b.id && v.AuthorityRevision == b.authority.Revision {
			return cardResult(v)
		}
	case hostapi.MethodRoutineApprove, hostapi.MethodRoutineReject, hostapi.MethodRoutineEnable, hostapi.MethodRoutinePause, hostapi.MethodRoutineDisable, hostapi.MethodRoutineRevoke:
		v, err := s.RoutineByOperation(ctx, rec)
		if err == nil && v.BotID == b.id && v.AuthorityRevision == b.authority.Revision {
			return routineResult(v)
		}
	case hostapi.MethodNotificationChannelTest:
		v, err := s.NotificationTestByOperation(ctx, rec, b.authority.Revision)
		if err == nil {
			return deliveryResult(b.id, v)
		}
	}
	return nil
}

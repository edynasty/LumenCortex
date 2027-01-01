package daemon

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/session"
)

func seatReceipt(bot string, r dispatch.SeatReceipt) hostapi.SeatReceipt {
	return hostapi.SeatReceipt{BotID: bot, SeatID: r.ID, Revision: r.Revision, State: r.State}
}
func (b *managedBot) handleRoster(ctx context.Context, c *AuthenticatedClient, name string, p any, effect *GlobalEffect) (any, error) {
	s := b.engine.BotStore()
	cmd := dispatch.SeatCommand{Actor: c.ClientID, Action: name, BotID: b.id, AuthorityRevision: b.authority.Revision}
	switch q := p.(type) {
	case *hostapi.RosterSeatAppointRequest:
		cmd.Spec = dispatch.SeatSpec(q.Spec)
	case *hostapi.SeatCAS:
		cmd.ID, cmd.Revision, cmd.State = q.SeatID, q.ExpectedRevision, q.State
		cmd.Spec.BindingID = q.BindingID
		if q.Spec != nil {
			cmd.Spec = dispatch.SeatSpec(*q.Spec)
		}
	case *hostapi.SeatQuery:
		cmd.Spec.BindingID = q.BindingID
	default:
		return nil, session.ErrInvalid
	}
	binding, err := b.binding(ctx, c, cmd.Spec.BindingID)
	issuer, ok := b.currentIssuer()
	if !ok || err != nil || binding.State != "active" || b.bindingReason(binding, issuer) != "" {
		return nil, session.ErrBotAuthority
	}
	if q, ok := p.(*hostapi.SeatQuery); ok {
		rows, err := s.SeatPage(ctx, b.id, binding.ID, q.Cursor, q.Limit+1)
		if err != nil {
			return nil, err
		}
		out := hostapi.SeatPage{Items: []hostapi.SeatView{}}
		if len(rows) > q.Limit {
			rows = rows[:q.Limit]
			out.NextCursor = rows[len(rows)-1].ID
		}
		for _, row := range rows {
			if row.AuthorityRevision == cmd.AuthorityRevision {
				out.Items = append(out.Items, hostapi.SeatView{Receipt: seatReceipt(b.id, dispatch.SeatReceipt{ID: row.ID, Revision: row.Revision, State: row.State}), Spec: hostapi.RosterSeatSpec(row.SeatSpec)})
			}
		}
		return out, nil
	}
	if effect == nil {
		return nil, session.ErrInvalid
	}
	cmd.OperationID = session.NativeCommandID(effect.base, s.DBIncarnation())
	cmd.IntentDigest = effect.base.IntentDigest
	r, err := s.SeatCommand(ctx, cmd)
	if err != nil {
		return nil, err
	}
	return seatReceipt(b.id, r), nil
}

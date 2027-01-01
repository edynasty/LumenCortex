package hostclient

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

func (c *Client) RosterAppoint(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.RosterSeatAppointRequest) (hostapi.SeatReceipt, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.SeatReceipt](ctx, c, hostapi.MethodRosterAppoint, ref, p)
}
func (c *Client) RosterClone(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.SeatCAS) (hostapi.SeatReceipt, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.SeatReceipt](ctx, c, hostapi.MethodRosterClone, ref, p)
}
func (c *Client) RosterUpdate(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.SeatCAS) (hostapi.SeatReceipt, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.SeatReceipt](ctx, c, hostapi.MethodRosterUpdate, ref, p)
}
func (c *Client) RosterArchive(ctx context.Context, ref hostapi.IPCCommandMeta, p hostapi.SeatCAS) (hostapi.SeatReceipt, *hostapi.CommandReceipt, error) {
	return botCommand[hostapi.SeatReceipt](ctx, c, hostapi.MethodRosterArchive, ref, p)
}
func (c *Client) RosterList(ctx context.Context, p hostapi.SeatQuery) (hostapi.SeatPage, error) {
	return botQuery[hostapi.SeatPage](ctx, c, hostapi.MethodRosterList, p)
}

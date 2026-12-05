package host_test

// FROZEN v1 CLIENT FIXTURE (HP-G01). This file is a Host API v1 client the way a Desktop adapter uses
// the contract. It imports only hostapi, hostclient and the standard library. Do not edit it to follow
// a contract change: if it no longer compiles or no longer passes, the change broke v1 clients.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

func v1ClientFlow(ctx context.Context, t hostapi.Transport) (string, error) {
	c, err := hostclient.Dial(ctx, t, "v1-fixture", "1.0.0", hostapi.CapSessionsWrite, hostapi.CapExecutionStart, hostapi.CapEventsQuery)
	if err != nil {
		return "", err
	}
	if !c.Capability(hostapi.CapSessionsRead).Usable() {
		return "", errors.New("sessions not usable after a successful handshake")
	}
	s, err := c.CreateSession(ctx, hostapi.CreateSessionRequest{Scope: c.Workspace(), Goal: "v1 fixture"})
	if err != nil {
		return "", err
	}
	start := hostapi.StartExecutionRequest{
		CommandNamespace: c.Handshake().CommandNamespace, CommandID: "fixture-1",
		Scope: c.Session(s.SessionID), Input: "hello", Policy: hostapi.PolicyReadOnly,
	}
	receipt, err := c.StartExecution(ctx, start)
	if err != nil {
		var he *hostapi.Error
		if errors.As(err, &he) && he.Retry == hostapi.RetryAfterReconcile {
			receipt, err = c.CommandReceipt(ctx, hostapi.ReceiptRequest{Scope: c.Workspace(), CommandNamespace: start.CommandNamespace, CommandID: start.CommandID})
		}
		if err != nil {
			return "", err
		}
	}
	for receipt.Phase != hostapi.PhaseSettled {
		if receipt.Phase == hostapi.PhaseRejected {
			return "", fmt.Errorf("start rejected: %s", hostapi.CodeOf(receipt.Error))
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
		if receipt, err = c.CommandReceipt(ctx, hostapi.ReceiptRequest{Scope: c.Workspace(), CommandNamespace: start.CommandNamespace, CommandID: start.CommandID}); err != nil {
			return "", err
		}
	}
	if receipt.Outcome != hostapi.OutcomeSucceeded {
		return "", fmt.Errorf("outcome %s", receipt.Outcome)
	}
	view, err := c.GetSession(ctx, s.SessionID)
	if err != nil {
		return "", err
	}
	if !view.Status.Terminal() {
		return "", fmt.Errorf("settled session is %s", view.Status)
	}
	tracker := hostclient.NewTracker(func(typ string) bool { return strings.Contains(typ, ".") })
	applied := 0
	for {
		page, err := c.QueryEvents(ctx, hostapi.QueryEventsRequest{Scope: c.Session(s.SessionID), After: tracker.After()})
		if tracker.HandleQueryError(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		for _, ev := range page.Events {
			if a := tracker.ObserveHistory(ev); a == hostclient.ActionApply || a == hostclient.ActionRefresh {
				applied++
				tracker.MarkApplied(ev)
			}
		}
		tracker.PageDone(page)
		if !page.HasMore {
			break
		}
	}
	if applied == 0 {
		return "", errors.New("no durable history for a settled run")
	}
	msgs, err := c.Messages(ctx, hostapi.MessagesRequest{Scope: c.Session(s.SessionID)})
	if err != nil {
		return "", err
	}
	if len(msgs.Messages) == 0 {
		return "", errors.New("empty transcript after a run")
	}
	return string(msgs.Messages[len(msgs.Messages)-1].Content), nil
}

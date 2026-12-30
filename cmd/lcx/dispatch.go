package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

const dispatchUsage = `usage: lcx dispatch ACTION --request FILE|- [daemon profile flags]
  workspaces | harnesses | probe | orders | prepare | authorize | revoke
  start | list | show | history | evidence | effects | resolve
  instruction | steer | cancel | answer-permission

Read one Host 1.18 JSON request (including botId) from a file or stdin.
Examples: workspaces {"botId":"muse"}, show {"botId":"muse","dispatchId":"..."}.
Prepare freezes a work order; authorize requires its exact revision and digest.
Start consumes that grant once. External OMP requires a reviewed model, mode
and externalFallback; provider request and tool counts are not measurable.
Mutations print --command-namespace and --command-id before submission.
Reuse both with the original request after reconciliation. A live permission
uses its own one-shot permissionId; never retry it after disconnection.`

var dispatchMethods = map[string]string{
	"workspaces":        hostapi.MethodBotWorkspaceList,
	"harnesses":         hostapi.MethodDispatchHarnesses,
	"show":              hostapi.MethodDispatchGet,
	"list":              hostapi.MethodDispatchList,
	"orders":            hostapi.MethodDispatchWorkOrder,
	"evidence":          hostapi.MethodDispatchEvidence,
	"effects":           hostapi.MethodDispatchEffects,
	"history":           hostapi.MethodDispatchHistory,
	"prepare":           hostapi.MethodDispatchPrepareOrder,
	"authorize":         hostapi.MethodDispatchAuthorize,
	"revoke":            hostapi.MethodDispatchRevoke,
	"instruction":       hostapi.MethodDispatchInstruction,
	"probe":             hostapi.MethodDispatchProbe,
	"start":             hostapi.MethodDispatchStart,
	"steer":             hostapi.MethodDispatchSteer,
	"cancel":            hostapi.MethodDispatchCancel,
	"resolve":           hostapi.MethodDispatchEffectResolve,
	"answer-permission": hostapi.MethodDispatchAnswerPermission,
}

func runDispatchCommand(ctx context.Context, args []string, in io.Reader, out, refs io.Writer) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help") {
		_, err := fmt.Fprintln(out, dispatchUsage)
		return err
	}
	usage := errors.New(dispatchUsage)
	if len(args) == 0 {
		return usage
	}
	m, ok := hostapi.LookupMethod(dispatchMethods[args[0]])
	if !ok {
		return usage
	}
	var rpc botRPC
	fs := flag.NewFlagSet("dispatch "+args[0], flag.ContinueOnError)
	if m.Name == hostapi.MethodDispatchAnswerPermission {
		fs.SetOutput(io.Discard)
		rpc.paths, rpc.method = bindDaemonPathFlags(fs), m
	} else {
		rpc.bind(fs, m)
	}
	file := fs.String("request", "", "Host request file or -")
	if fs.Parse(args[1:]) != nil || fs.NArg() != 0 || *file == "" || m.Name != hostapi.MethodDispatchAnswerPermission && !rpc.validFlags(fs) {
		return usage
	}
	if *file != "-" {
		f, err := os.Open(*file)
		if err != nil {
			return errors.New("cannot open dispatch request")
		}
		defer f.Close()
		in = f
	}
	const maxSize = 128 << 10
	body, err := io.ReadAll(io.LimitReader(in, maxSize+1))
	if err != nil || len(body) > maxSize {
		return errors.New("dispatch request unreadable or exceeds 128 KiB")
	}
	params, err := host.DecodeDispatchRequest(m.Name, body)
	if err != nil {
		return errors.New("invalid dispatch request; review the Host 1.18 request contract")
	}
	return rpc.run(ctx, out, refs, func(ctx context.Context, c *hostclient.Client) (any, error) {
		ref := hostapi.IPCCommandMeta{CommandNamespace: rpc.commandNamespace, CommandID: rpc.commandID}
		switch m.Name {
		case hostapi.MethodBotWorkspaceList:
			return c.BotWorkspaceList(ctx, *params.(*hostapi.DispatchPageRequest))
		case hostapi.MethodDispatchHarnesses:
			return c.DispatchHarnesses(ctx, *params.(*hostapi.DispatchHarnessRequest))
		case hostapi.MethodDispatchGet:
			return c.DispatchGet(ctx, *params.(*hostapi.DispatchGetRequest))
		case hostapi.MethodDispatchList:
			return c.DispatchList(ctx, *params.(*hostapi.DispatchPageRequest))
		case hostapi.MethodDispatchWorkOrder:
			return c.DispatchWorkOrder(ctx, *params.(*hostapi.WorkOrderRequest))
		case hostapi.MethodDispatchEvidence:
			return c.DispatchEvidence(ctx, *params.(*hostapi.DispatchGetRequest))
		case hostapi.MethodDispatchEffects:
			return c.DispatchEffects(ctx, *params.(*hostapi.DispatchGetRequest))
		case hostapi.MethodDispatchHistory:
			return c.DispatchHistory(ctx, *params.(*hostapi.DispatchGetRequest))
		case hostapi.MethodDispatchPrepareOrder:
			return botResult(c.DispatchPrepareOrder(ctx, ref, *params.(*hostapi.PrepareOrderRequest)))
		case hostapi.MethodDispatchAuthorize:
			return botResult(c.DispatchAuthorize(ctx, ref, *params.(*hostapi.OrderDecisionRequest)))
		case hostapi.MethodDispatchRevoke:
			return botResult(c.DispatchRevoke(ctx, ref, *params.(*hostapi.OrderDecisionRequest)))
		case hostapi.MethodDispatchInstruction:
			return botResult(c.DispatchInstruction(ctx, ref, *params.(*hostapi.DispatchInstructionRequest)))
		case hostapi.MethodDispatchProbe:
			return botResult(c.DispatchProbe(ctx, ref, *params.(*hostapi.DispatchHarnessRequest)))
		case hostapi.MethodDispatchStart:
			return botResult(c.DispatchStart(ctx, ref, *params.(*hostapi.DispatchStartRequest)))
		case hostapi.MethodDispatchSteer:
			return botResult(c.DispatchSteer(ctx, ref, *params.(*hostapi.DispatchSteerRequest)))
		case hostapi.MethodDispatchCancel:
			return botResult(c.DispatchCancel(ctx, ref, *params.(*hostapi.DispatchStopRequest)))
		case hostapi.MethodDispatchEffectResolve:
			return botResult(c.DispatchEffectResolve(ctx, ref, *params.(*hostapi.DispatchStopRequest)))
		case hostapi.MethodDispatchAnswerPermission:
			return c.DispatchAnswerPermission(ctx, *params.(*hostapi.DispatchPermissionRequest))
		default:
			return nil, usage
		}
	})
}

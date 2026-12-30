package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	"github.com/edynasty/LumenCortex/internal/notify"
)

const sentinelCommonUsage = `
Every command requires --bot BOT and a running Host 1.17 daemon with
LCX_DAEMON_TOKEN and explicit grants. Lists accept --after ID --limit N
(1-100). Profile flags: --profile, --runtime-dir, --state-dir.
New mutations print --command-namespace NS --command-id ID to stderr
before submission. Retry only with both flags and the original arguments.
Never change the identity after a timeout or resubmit a stale decision.`

var sentinelHelp = map[string]string{
	"card": `usage: lcx card <command> --bot BOT [flags]
  list
  show CARD_ID
  answer CARD_ID --choice confirm|reject|OPTION_ID --revision N --expect-digest DIGEST
  cancel CARD_ID --revision N --expect-digest DIGEST
  decision CARD_ID

Review the exact action and options in show. Supply that revision and digest.
An answer records a decision, not execution. Check decision for continuation
state and the resumed turn ID. Grants: sentinel.cards.read.v1, .answer.v1,
.manage.v1 (cancel). Private reads require bot.interact.v1 and bot.memory.read.v1.` + sentinelCommonUsage,
	"routine": `usage: lcx routine <command> --bot BOT [flags]
  proposals | proposal ID
  approve|reject ID --revision N --expect-digest DIGEST
  list | show ID | history ID [--after FENCE] [--limit N]
  enable|pause|disable|revoke ID --revision N --expect-digest DIGEST

Review proposal or show for the trigger, scope, tools, acceptance, budget,
revision and digest. Approval does not enable execution. Use the approved
revision for enable. Grants: routines.read.v1, .approve.v1, .manage.v1,
.revoke.v1. Approval and enable also require private Bot reads, interaction,
Goal management and authorization.` + sentinelCommonUsage,
	"notification": `usage: lcx notification <command> --bot BOT [flags]
  list | show DELIVERY_ID
  retry DELIVERY_ID --revision N
  channels
  channel put CHANNEL_ID --revision N --kind system
  channel put CHANNEL_ID --revision N --kind webhook --endpoint HTTPS_URL --secret-env LCX_NOTIFY_NAME
  channel disable CHANNEL_ID --revision N
  channel test CHANNEL_ID --revision N

Use revision 0 only to create a channel. Webhooks require a public HTTPS
endpoint without credentials, query or fragment. Set a secret of at least
32 bytes in the daemon environment. Supply only its LCX_NOTIFY_ variable
name, never its value. Test enqueues a real, fixed notification. Inspect
the returned delivery ID with show.
Grants: notifications.read.v1, notifications.retry.v1,
notifications.channels.manage.v1 and notifications.channels.test.v1.
Retry and test also require channel management.` + sentinelCommonUsage,
}

var sentinelMethods = map[string]string{
	"card list": hostapi.MethodCardList, "card show": hostapi.MethodCardGet, "card answer": hostapi.MethodCardAnswer,
	"card cancel": hostapi.MethodCardCancel, "card decision": hostapi.MethodCardDecision,
	"routine proposals": hostapi.MethodRoutineProposals, "routine proposal": hostapi.MethodRoutineProposal,
	"routine approve": hostapi.MethodRoutineApprove, "routine reject": hostapi.MethodRoutineReject,
	"routine list": hostapi.MethodRoutineList, "routine show": hostapi.MethodRoutineGet,
	"routine enable": hostapi.MethodRoutineEnable, "routine pause": hostapi.MethodRoutinePause,
	"routine disable": hostapi.MethodRoutineDisable, "routine revoke": hostapi.MethodRoutineRevoke,
	"routine history":   hostapi.MethodRoutineHistory,
	"notification list": hostapi.MethodNotificationList, "notification show": hostapi.MethodNotificationGet,
	"notification retry": hostapi.MethodNotificationRetry, "notification channels": hostapi.MethodNotificationChannels,
	"notification channel put": hostapi.MethodNotificationChannelPut, "notification channel disable": hostapi.MethodNotificationChannelDisable,
	"notification channel test": hostapi.MethodNotificationChannelTest,
}

type sentinelInvocation struct {
	botRPC
	botID, id, digest, choice string
	revision                  int64
	after                     string
	afterFence                int64
	limit                     int
	kind, endpoint, secretEnv string
}

func runSentinelCommand(ctx context.Context, args []string, out, refs io.Writer) error {
	if len(args) == 2 && (args[1] == "--help" || args[1] == "-h" || args[1] == "help") {
		if help, ok := sentinelHelp[args[0]]; ok {
			_, err := fmt.Fprintln(out, help)
			return err
		}
	}
	s, err := parseSentinelCommand(args)
	if err != nil {
		return err
	}
	return s.run(ctx, out, refs, s.invoke)
}

func parseSentinelCommand(args []string) (*sentinelInvocation, error) {
	if len(args) == 0 || sentinelHelp[args[0]] == "" {
		return nil, errors.New("usage: lcx card|routine|notification --help")
	}
	usage := errors.New(sentinelHelp[args[0]])
	if len(args) < 2 {
		return nil, usage
	}
	family := args[0]
	action, args := family+" "+args[1], args[2:]
	if action == "notification channel" && len(args) > 0 {
		action, args = action+" "+args[0], args[1:]
	}
	method, ok := hostapi.LookupMethod(sentinelMethods[action])
	if !ok {
		return nil, usage
	}
	fs := flag.NewFlagSet(action, flag.ContinueOnError)
	s := &sentinelInvocation{}
	s.bind(fs, method)
	fs.StringVar(&s.botID, "bot", "", "enabled bot ID")
	list := method.Request == "SentinelListRequest"
	command := method.Kind == hostapi.KindCommand
	history := method.Name == hostapi.MethodRoutineHistory
	if list || history {
		if history {
			fs.Int64Var(&s.afterFence, "after", 0, "last attempt fence")
		} else {
			fs.StringVar(&s.after, "after", "", "last ID")
		}
		fs.IntVar(&s.limit, "limit", 50, "page size (1-100)")
	}
	if command {
		fs.Int64Var(&s.revision, "revision", -1, "expected revision")
		if family != "notification" {
			fs.StringVar(&s.digest, "expect-digest", "", "reviewed digest")
		}
	}
	switch method.Name {
	case hostapi.MethodCardAnswer:
		fs.StringVar(&s.choice, "choice", "", "choice ID")
	case hostapi.MethodNotificationChannelPut:
		fs.StringVar(&s.kind, "kind", "", "system or webhook")
		fs.StringVar(&s.endpoint, "endpoint", "", "public webhook URL")
		fs.StringVar(&s.secretEnv, "secret-env", "", "daemon environment variable name")
	}
	if fs.Parse(args) != nil {
		return nil, usage
	}
	if !list {
		s.id = fs.Arg(0)
		if !hostapi.ValidGoalID(s.id) || fs.Parse(fs.Args()[1:]) != nil {
			return nil, usage
		}
	}
	if fs.NArg() != 0 || !s.validFlags(fs) || !hostapi.ValidGoalID(s.botID) {
		return nil, usage
	}
	if (list || history) && (s.limit < 1 || s.limit > 100 || s.afterFence < 0 || s.after != "" && !hostapi.ValidGoalID(s.after)) {
		return nil, usage
	}
	if command && (s.revision < 0 || s.revision == 0 && method.Name != hostapi.MethodNotificationChannelPut || family != "notification" && !hostapi.ValidP4Digest(s.digest)) {
		return nil, usage
	}
	switch method.Name {
	case hostapi.MethodCardAnswer:
		if !hostapi.ValidGoalID(s.choice) || len(s.choice) > 64 || s.choice == "cancel" {
			return nil, usage
		}
	case hostapi.MethodNotificationChannelPut:
		if !notify.ValidChannel(s.kind, s.endpoint, s.secretEnv) {
			return nil, usage
		}
	}
	return s, nil
}

func (s *sentinelInvocation) invoke(ctx context.Context, c *hostclient.Client) (any, error) {
	ref := hostapi.IPCCommandMeta{CommandNamespace: s.commandNamespace, CommandID: s.commandID}
	list := hostapi.SentinelListRequest{BotID: s.botID, After: s.after, Limit: s.limit}
	card := hostapi.CardGetRequest{BotID: s.botID, CardID: s.id}
	answer := hostapi.CardAnswerRequest{BotID: s.botID, CardID: s.id, ExpectedRevision: s.revision, ExpectedDecisionDigest: s.digest, ChoiceID: s.choice}
	routine := hostapi.RoutineGetRequest{BotID: s.botID, RoutineID: s.id}
	control := hostapi.RoutineControlRequest{BotID: s.botID, RoutineID: s.id, ExpectedRevision: s.revision, ExpectedDigest: s.digest}
	channel := hostapi.NotificationChannelRequest{BotID: s.botID, ChannelID: s.id, ExpectedRevision: s.revision}
	switch s.method.Name {
	case hostapi.MethodCardList:
		return c.CardList(ctx, list)
	case hostapi.MethodCardGet:
		return c.CardGet(ctx, card)
	case hostapi.MethodCardDecision:
		return c.CardDecision(ctx, card)
	case hostapi.MethodCardAnswer:
		return botResult(c.CardAnswer(ctx, ref, answer))
	case hostapi.MethodCardCancel:
		return botResult(c.CardCancel(ctx, ref, answer))
	case hostapi.MethodRoutineProposals:
		return c.RoutineProposals(ctx, list)
	case hostapi.MethodRoutineProposal:
		return c.RoutineProposal(ctx, routine)
	case hostapi.MethodRoutineList:
		return c.RoutineList(ctx, list)
	case hostapi.MethodRoutineGet:
		return c.RoutineGet(ctx, routine)
	case hostapi.MethodRoutineHistory:
		routine.After, routine.Limit = s.afterFence, s.limit
		return c.RoutineHistory(ctx, routine)
	case hostapi.MethodRoutineApprove:
		return botResult(c.RoutineApprove(ctx, ref, control))
	case hostapi.MethodRoutineReject:
		return botResult(c.RoutineReject(ctx, ref, control))
	case hostapi.MethodRoutineEnable:
		return botResult(c.RoutineEnable(ctx, ref, control))
	case hostapi.MethodRoutinePause:
		return botResult(c.RoutinePause(ctx, ref, control))
	case hostapi.MethodRoutineDisable:
		return botResult(c.RoutineDisable(ctx, ref, control))
	case hostapi.MethodRoutineRevoke:
		return botResult(c.RoutineRevoke(ctx, ref, control))
	case hostapi.MethodNotificationList:
		return c.NotificationList(ctx, list)
	case hostapi.MethodNotificationGet:
		return c.NotificationGet(ctx, hostapi.NotificationGetRequest{BotID: s.botID, DeliveryID: s.id})
	case hostapi.MethodNotificationRetry:
		return botResult(c.NotificationRetry(ctx, ref, hostapi.NotificationRetryRequest{BotID: s.botID, DeliveryID: s.id, ExpectedRevision: s.revision}))
	case hostapi.MethodNotificationChannels:
		return c.NotificationChannels(ctx, list)
	case hostapi.MethodNotificationChannelPut:
		return botResult(c.NotificationChannelPut(ctx, ref, hostapi.NotificationChannelPutRequest{BotID: s.botID, ChannelID: s.id, Kind: s.kind, Endpoint: s.endpoint, SecretEnv: s.secretEnv, ExpectedRevision: s.revision}))
	case hostapi.MethodNotificationChannelDisable:
		return botResult(c.NotificationChannelDisable(ctx, ref, channel))
	case hostapi.MethodNotificationChannelTest:
		return botResult(c.NotificationChannelTest(ctx, ref, channel))
	default:
		return nil, hostapi.NewError(hostapi.CodeNotSupported, "")
	}
}

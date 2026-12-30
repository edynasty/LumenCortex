package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	"github.com/edynasty/LumenCortex/internal/daemon"
)

const botUsage = `usage: lcx bot <command> [flags]
  create BOT [--name NAME]            Create a disabled home
  list | status BOT | enable BOT | disable BOT
  ask BOT [--binding ID] MESSAGE      Start one turn and return its ID
  turn BOT TURN | cancel BOT TURN
  memory get BOT
  memory update BOT --file PATH --expect-digest DIGEST
  soul get BOT
  soul update BOT --file PATH --expect-digest DIGEST
  skill list BOT | skill get BOT NAME
  skill put BOT NAME --file PATH (--create | --expect-digest DIGEST)
  skill delete BOT NAME --expect-digest DIGEST
  binding list BOT | binding add BOT --workspace WORKSPACE_ID
  binding revoke BOT BINDING_ID

Requires a running daemon, LCX_DAEMON_TOKEN and explicit bot grants.
ask and turn require both bot.interact.v1 and bot.memory.read.v1.
Profile flags: --profile, --runtime-dir, --state-dir. New mutations print
--command-namespace NS --command-id ID to stderr before submission. Reuse
both flags for a retry, even after reconnecting. Never retry an uncertain
operation with a new identity.

Document reads require bot.memory.read.v1; writes require bot.memory.write.v1.
Use the digest returned by get (or skill list); --create only adds a new skill.
Files must be UTF-8: up to 8 KiB for soul or memory, 128 KiB for skills.
Memory accepts Fact: or Preference: lines; an empty file clears it.`

var botMethods = map[string]string{
	"create": hostapi.MethodBotCreate, "list": hostapi.MethodBotList, "status": hostapi.MethodBotGet,
	"enable": hostapi.MethodBotSetEnabled, "disable": hostapi.MethodBotSetEnabled,
	"ask": hostapi.MethodBotTurnStart, "turn": hostapi.MethodBotTurnGet, "cancel": hostapi.MethodBotTurnCancel,
	"memory get": hostapi.MethodBotMemoryGet, "memory update": hostapi.MethodBotMemoryUpdate,
	"soul get": hostapi.MethodBotSoulGet, "soul update": hostapi.MethodBotSoulUpdate,
	"skill list": hostapi.MethodBotSkillList, "skill get": hostapi.MethodBotSkillGet,
	"skill put": hostapi.MethodBotSkillPut, "skill delete": hostapi.MethodBotSkillDelete,
	"binding list": hostapi.MethodBotBindingList, "binding add": hostapi.MethodBotBindingPut,
	"binding revoke": hostapi.MethodBotBindingRevoke,
}

// Bot and Goal calls share a verified, daemon-global endpoint and durable
// command identities. Neither family may fall back to the cwd workspace.
type botRPC struct {
	paths                       *daemonPathFlags
	method                      hostapi.Method
	commandNamespace, commandID string
}

func (b *botRPC) bind(fs *flag.FlagSet, method hostapi.Method) {
	fs.SetOutput(io.Discard) // never echo invalid arguments, tokens or prompt text
	b.paths, b.method = bindDaemonPathFlags(fs), method
	if method.Kind == hostapi.KindCommand {
		fs.StringVar(&b.commandNamespace, "command-namespace", "", "original command namespace")
		fs.StringVar(&b.commandID, "command-id", "", "original command ID")
	}
}

func (b *botRPC) validFlags(fs *flag.FlagSet) bool {
	// Never turn an explicitly blank identity into a fresh operation or
	// silently discard a requested binding.
	var blank bool
	fs.Visit(func(f *flag.Flag) {
		if strings.TrimSpace(f.Value.String()) == "" {
			blank = true
		}
	})
	if blank {
		return false
	}
	if b.method.Kind == hostapi.KindCommand {
		if b.commandID == "" && b.commandNamespace == "" {
			b.commandID = rand.Text()
		} else if !hostapi.ValidP4ID(b.commandID) || !hostapi.ValidP4ID(b.commandNamespace) {
			return false
		}
	}
	return true
}

type botInvocation struct {
	botRPC
	botID, name, bindingID, workspaceID, turnID, input, file, digest string
	enabled                                                          bool
}

func parseBotCommand(args []string) (*botInvocation, error) {
	usage := errors.New(botUsage)
	if len(args) == 0 {
		return nil, usage
	}
	action, args := args[0], args[1:]
	if (action == "memory" || action == "soul" || action == "skill" || action == "binding") && len(args) > 0 {
		action, args = action+" "+args[0], args[1:]
	}
	method, ok := hostapi.LookupMethod(botMethods[action])
	if !ok {
		return nil, usage
	}
	fs := flag.NewFlagSet("bot "+action, flag.ContinueOnError)
	b := &botInvocation{enabled: action == "enable"}
	b.bind(fs, method)
	var create bool
	switch method.Name {
	case hostapi.MethodBotCreate:
		fs.StringVar(&b.name, "name", "", "display name")
	case hostapi.MethodBotTurnStart:
		fs.StringVar(&b.bindingID, "binding", "", "binding ID")
	case hostapi.MethodBotMemoryUpdate, hostapi.MethodBotSoulUpdate, hostapi.MethodBotSkillPut, hostapi.MethodBotSkillDelete:
		if method.Name != hostapi.MethodBotSkillDelete {
			fs.StringVar(&b.file, "file", "", "document path")
		}
		if method.Name == hostapi.MethodBotSkillPut {
			fs.BoolVar(&create, "create", false, "create a new skill only")
		}
		fs.StringVar(&b.digest, "expect-digest", "", "current document digest")
	case hostapi.MethodBotBindingPut:
		fs.StringVar(&b.workspaceID, "workspace", "", "managed workspace ID")
	}
	// Accept profile flags before BOT and action flags after it. In particular,
	// never mistake --binding for part of the prompt after a profile flag.
	if err := fs.Parse(args); err != nil {
		return nil, usage
	}
	if method.Name != hostapi.MethodBotList {
		b.botID = fs.Arg(0)
		if !hostapi.ValidP4ID(b.botID) || fs.Parse(fs.Args()[1:]) != nil {
			return nil, usage
		}
	}
	switch method.Name {
	case hostapi.MethodBotSkillGet, hostapi.MethodBotSkillPut, hostapi.MethodBotSkillDelete:
		b.name = fs.Arg(0)
		if !hostapi.ValidBotSkillName(b.name) || fs.Parse(fs.Args()[1:]) != nil {
			return nil, usage
		}
	}
	if !b.validFlags(fs) {
		return nil, usage
	}
	args = fs.Args()
	switch method.Name {
	case hostapi.MethodBotTurnStart:
		b.input = strings.Join(args, " ")
		if strings.TrimSpace(b.input) == "" || !utf8.ValidString(b.input) || b.bindingID != "" && !hostapi.ValidP4ID(b.bindingID) {
			return nil, usage
		}
		return b, nil
	case hostapi.MethodBotTurnGet, hostapi.MethodBotTurnCancel, hostapi.MethodBotBindingRevoke:
		if len(args) != 1 || !hostapi.ValidP4ID(args[0]) {
			return nil, usage
		}
		if method.Name == hostapi.MethodBotBindingRevoke {
			b.bindingID = args[0]
		} else {
			b.turnID = args[0]
		}
		return b, nil
	case hostapi.MethodBotCreate:
		if b.name == "" {
			b.name = b.botID
		}
	case hostapi.MethodBotMemoryUpdate:
		if b.file == "" || strings.TrimSpace(b.digest) == "" {
			return nil, usage
		}
	case hostapi.MethodBotSoulUpdate, hostapi.MethodBotSkillPut, hostapi.MethodBotSkillDelete:
		if method.Name != hostapi.MethodBotSkillDelete && b.file == "" {
			return nil, usage
		}
		// Only --create may send the explicit empty digest. Home returns raw
		// lowercase SHA-256 hex, without the prefix used by the P4 validator.
		if create && b.digest != "" || !create && !hostapi.ValidP4Digest("sha256:"+b.digest) {
			return nil, usage
		}
	case hostapi.MethodBotBindingPut:
		if !hostapi.ValidP4ID(b.workspaceID) {
			return nil, usage
		}
	}
	if len(args) != 0 {
		return nil, usage
	}
	return b, nil
}

func runBotCommand(ctx context.Context, args []string, out, refs io.Writer) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help") {
		_, err := fmt.Fprintln(out, botUsage)
		return err
	}
	b, err := parseBotCommand(args)
	if err != nil {
		return err
	}
	return b.run(ctx, out, refs, b.invoke)
}

func (b *botRPC) run(ctx context.Context, out, refs io.Writer, invoke func(context.Context, *hostclient.Client) (any, error)) error {
	token := strings.TrimSpace(os.Getenv("LCX_DAEMON_TOKEN"))
	if token == "" {
		return errors.New("LCX_DAEMON_TOKEN is required")
	}
	paths, err := daemon.ResolveProfilePaths(b.paths.profile, b.paths.runtimeDir, b.paths.stateDir)
	if err != nil {
		return errors.New("invalid daemon profile or directories")
	}
	ep, running, err := daemon.IsRunning(paths)
	if err != nil || !running || ep.ServerInstanceID == "" || ep.StateDir != paths.StateDir {
		return errors.New("no running daemon for this profile and state directory")
	}
	tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{
		Token: token,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return daemon.DialVerifiedEndpoint(ctx, paths, ep)
		},
	})
	if err != nil {
		return err
	}
	defer tr.Close()
	client, err := hostclient.Dial(ctx, tr, "lcx-cli", currentBuild().Version, b.method.Capability)
	if err != nil {
		return hostapi.NewError(hostapi.CodeOf(err), "")
	}
	hs := client.Handshake()
	if hs.ServerInstanceID != ep.ServerInstanceID || hs.WireProtocol != hostapi.WireProtocolVersion || hs.Transport != hostapi.TransportDaemon {
		return errors.New("daemon instance or protocol mismatch")
	}
	if b.commandID != "" && b.commandNamespace == "" {
		b.commandNamespace = hs.CommandNamespace
		if !hostapi.ValidP4ID(b.commandNamespace) {
			return hostapi.NewError(hostapi.CodeNotSupported, "daemon did not issue a command namespace")
		}
		// Make the complete identity recoverable even if the response is lost.
		if _, err := fmt.Fprintf(refs, "--command-namespace %s --command-id %s\n", b.commandNamespace, b.commandID); err != nil {
			return err
		}
	}
	result, err := invoke(ctx, client)
	if err != nil {
		if he, ok := hostapi.AsError(err); ok {
			safe := hostapi.NewError(he.Code, "")
			if b.commandID != "" && he.Retry == hostapi.RetryAfterReconcile {
				return fmt.Errorf("%w; reconcile --command-namespace %s --command-id %s before retrying", safe, b.commandNamespace, b.commandID)
			}
			return safe
		}
		return err
	}
	return json.NewEncoder(out).Encode(result)
}

// Only print the typed result. The SDK has already checked the durable
// receipt and its identity, and no raw envelope is part of CLI output.
func botResult[T any](result T, _ *hostapi.CommandReceipt, err error) (any, error) {
	return result, err
}

func (b *botInvocation) invoke(ctx context.Context, c *hostclient.Client) (any, error) {
	ref := hostapi.IPCCommandMeta{CommandNamespace: b.commandNamespace, CommandID: b.commandID}
	switch b.method.Name {
	case hostapi.MethodBotList:
		return c.BotList(ctx, hostapi.BotListRequest{})
	case hostapi.MethodBotGet:
		return c.BotGet(ctx, hostapi.BotGetRequest{BotID: b.botID})
	case hostapi.MethodBotCreate:
		return botResult(c.BotCreate(ctx, ref, hostapi.BotCreateRequest{BotID: b.botID, DisplayName: b.name}))
	case hostapi.MethodBotSetEnabled:
		return botResult(c.BotSetEnabled(ctx, ref, hostapi.BotSetEnabledRequest{BotID: b.botID, Enabled: b.enabled}))
	case hostapi.MethodBotTurnStart:
		return botResult(c.BotTurnStart(ctx, ref, hostapi.BotTurnStartRequest{BotID: b.botID, Input: b.input, BindingID: b.bindingID}))
	case hostapi.MethodBotTurnGet:
		return c.BotTurnGet(ctx, hostapi.BotTurnGetRequest{BotID: b.botID, TurnID: b.turnID})
	case hostapi.MethodBotTurnCancel:
		return botResult(c.BotTurnCancel(ctx, ref, hostapi.BotTurnCancelRequest{BotID: b.botID, TurnID: b.turnID}))
	case hostapi.MethodBotMemoryGet:
		return c.BotMemoryGet(ctx, hostapi.BotMemoryGetRequest{BotID: b.botID})
	case hostapi.MethodBotSoulGet:
		return c.BotSoulGet(ctx, hostapi.BotMemoryGetRequest{BotID: b.botID})
	case hostapi.MethodBotMemoryUpdate, hostapi.MethodBotSoulUpdate:
		content, err := readBotDocumentFile(b.file, hostapi.MaxBotMemoryBytes)
		if err != nil {
			return nil, err
		}
		req := hostapi.BotMemoryUpdateRequest{BotID: b.botID, ExpectedDigest: b.digest, Content: content}
		if b.method.Name == hostapi.MethodBotSoulUpdate {
			return botResult(c.BotSoulUpdate(ctx, ref, req))
		}
		return botResult(c.BotMemoryUpdate(ctx, ref, req))
	case hostapi.MethodBotSkillList:
		return c.BotSkillList(ctx, hostapi.BotGetRequest{BotID: b.botID})
	case hostapi.MethodBotSkillGet:
		return c.BotSkillGet(ctx, hostapi.BotSkillGetRequest{BotID: b.botID, Name: b.name})
	case hostapi.MethodBotSkillPut:
		content, err := readBotDocumentFile(b.file, hostapi.MaxBotSkillBytes)
		if err != nil {
			return nil, err
		}
		return botResult(c.BotSkillPut(ctx, ref, hostapi.BotSkillPutRequest{BotID: b.botID, Name: b.name, ExpectedDigest: b.digest, Content: content}))
	case hostapi.MethodBotSkillDelete:
		return botResult(c.BotSkillDelete(ctx, ref, hostapi.BotSkillDeleteRequest{BotID: b.botID, Name: b.name, ExpectedDigest: b.digest}))
	case hostapi.MethodBotBindingList:
		return c.BotBindingList(ctx, hostapi.BotBindingListRequest{BotID: b.botID})
	case hostapi.MethodBotBindingPut:
		return botResult(c.BotBindingPut(ctx, ref, hostapi.BotBindingPutRequest{BotID: b.botID, WorkspaceID: b.workspaceID}))
	case hostapi.MethodBotBindingRevoke:
		return botResult(c.BotBindingRevoke(ctx, ref, hostapi.BotBindingRevokeRequest{BotID: b.botID, BindingID: b.bindingID}))
	default:
		return nil, errors.New(botUsage)
	}
}

func readBotDocumentFile(path string, limit int) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", errors.New("cannot open bot document file")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil || len(data) > limit || !utf8.Valid(data) {
		return "", fmt.Errorf("bot document file must be readable UTF-8 of at most %d KiB", limit>>10)
	}
	return string(data), nil
}

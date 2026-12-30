//go:build darwin || linux

package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/bot"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

type botFixture struct {
	d         *Daemon
	base      string
	cli       *http.Client
	token, ns string
}

func newBotFixture(t *testing.T, configure func(*Config)) *botFixture {
	t.Helper()
	d, base, cli := newTestDaemonWithConfig(t, configure)
	f := &botFixture{d: d, base: base, cli: cli, token: registerAdminClient(t, d, "owner")}
	hs := botRPC[hostapi.HandshakeResponse](t, f, hostapi.MethodHandshake, hostapi.HandshakeRequest{ClientName: "bot", HostAPI: hostapi.APIVersion}, "")
	f.ns = hs.CommandNamespace
	if f.ns == "" {
		t.Fatal("no durable namespace")
	}
	v := botRPC[hostapi.BotView](t, f, hostapi.MethodBotCreate, hostapi.BotCreateRequest{BotID: "muse", DisplayName: "Muse"}, "create")
	if v.Enabled || v.State != "disabled" {
		t.Fatalf("creation granted execution: %+v", v)
	}
	return f
}

func (f *botFixture) meta(id string) *hostapi.IPCCommandMeta {
	if id == "" {
		return nil
	}
	return &hostapi.IPCCommandMeta{CommandNamespace: f.ns, CommandID: id}
}

func botRPC[T any](t *testing.T, f *botFixture, method string, p any, id string) T {
	t.Helper()
	v, he, _ := callDaemonRPC[T](t, f.cli, f.token, method, p, f.meta(id))
	if he != nil {
		t.Fatalf("%s (%s): %v", method, id, he)
	}
	return v
}

func (f *botFixture) enable(t *testing.T) *managedBot {
	t.Helper()
	v := botRPC[hostapi.BotView](t, f, hostapi.MethodBotSetEnabled, hostapi.BotSetEnabledRequest{BotID: "muse", Enabled: true}, "enable")
	if v.State != "ready" || !v.Enabled {
		t.Fatal(v)
	}
	b, err := f.d.bots.lookup("muse")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func waitBotSettlement(t *testing.T, b *managedBot) {
	t.Helper()
	b.mu.Lock()
	active := b.active
	b.mu.Unlock()
	if active == nil {
		return
	}
	select {
	case <-active.done:
		if active.err != nil {
			t.Fatal(active.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Turn was not settled")
	}
}

func TestBotResidentLifecycleAndPrivateCAS(t *testing.T) {
	f := newBotFixture(t, func(c *Config) { c.MaxWorkspaces = 1 })
	ctx := t.Context()
	if bot.SafeText("note: " + f.token) {
		t.Fatal("daemon-issued credential was admissible as private Bot content")
	}
	for _, cap := range daemonHandshakeCapabilities(f.d.clients.Gate("owner"), 14) {
		if hostapi.IsBotCapability(cap.Name) {
			t.Fatalf("old handshake advertised %s", cap.Name)
		}
	}
	if _, he, _ := callDaemonRPCRawVersion(t, f.cli, f.token, "1.14", hostapi.MethodBotList, hostapi.BotListRequest{}, nil); he == nil || he.Code != hostapi.CodeNotSupported {
		t.Fatalf("legacy dispatch: %v", he)
	}
	if _, he, _ := callDaemonRPC[hostapi.BotView](t, f.cli, f.token, hostapi.MethodBotSetEnabled, hostapi.BotSetEnabledRequest{BotID: "muse", Enabled: true}, nil); he == nil || he.Code != hostapi.CodeInvalidArgument {
		t.Fatalf("missing identity: %v", he)
	}
	get := hostapi.BotMemoryGetRequest{BotID: "muse"}
	before := botRPC[hostapi.BotMemoryView](t, f, hostapi.MethodBotMemoryGet, get, "")
	edit := hostapi.BotMemoryUpdateRequest{BotID: "muse", Content: "Preference: short replies", ExpectedDigest: before.Digest}
	wrote := botRPC[hostapi.BotMemoryUpdateResult](t, f, hostapi.MethodBotMemoryUpdate, edit, "edit")
	if wrote.Digest == before.Digest || wrote.Revision != before.Revision+1 {
		t.Fatal(wrote)
	}
	if _, he, _ := callDaemonRPC[hostapi.BotMemoryUpdateResult](t, f.cli, f.token, hostapi.MethodBotMemoryUpdate, edit, f.meta("stale")); he == nil || he.Code != hostapi.CodePreconditionFailed {
		t.Fatalf("stale write: %v", he)
	}
	edit.ExpectedDigest = wrote.Digest
	edit.Content = "Fact: password is not for storage"
	if _, he, _ := callDaemonRPC[hostapi.BotMemoryUpdateResult](t, f.cli, f.token, hostapi.MethodBotMemoryUpdate, edit, f.meta("unsafe")); he == nil || he.Code != hostapi.CodeInvalidArgument || strings.Contains(he.Message, edit.Content) {
		t.Fatalf("secret write: %v", he)
	}
	got := botRPC[hostapi.BotMemoryView](t, f, hostapi.MethodBotMemoryGet, get, "")
	if got.Content != "Preference: short replies" || got.Digest != wrote.Digest {
		t.Fatal("rejected writes changed private memory")
	}
	rec, err := f.d.globalReceipts.Get(ctx, f.ns, "edit", "owner")
	if err != nil || !strings.HasPrefix(rec.IntentDigest, "hmac-sha256:") || strings.Contains(rec.ResultJSON, "short replies") {
		t.Fatalf("private receipt: %v", err)
	}
	var wg sync.WaitGroup
	var results [3]hostapi.BotView
	for i := range results {
		wg.Go(func() {
			v, he, _ := callDaemonRPC[hostapi.BotView](t, f.cli, f.token, hostapi.MethodBotSetEnabled, hostapi.BotSetEnabledRequest{BotID: "muse", Enabled: true}, f.meta(fmt.Sprintf("on-%d", i)))
			if he != nil {
				t.Errorf("concurrent enable: %v", he)
			}
			results[i] = v
		})
	}
	wg.Wait()
	for _, v := range results {
		if v.State != "ready" || v.Revision != results[0].Revision {
			t.Fatalf("enable did not single-flight: %+v", results)
		}
	}
	pool := f.d.workspaces
	client, err := f.d.clients.Authenticate(f.token)
	if err != nil {
		t.Fatal(err)
	}
	if len(pool.List(ctx, client)) != 0 || len(pool.Engines()) != 0 || pool.BudgetStats().ActiveWorkspaces != 1 {
		t.Fatal("resident Home visibility/capacity")
	}
	root := filepath.Join(f.d.paths.StateDir, "bots", "muse")
	alias := filepath.Join(f.base, "alias")
	if err := os.Symlink(filepath.Join(root, "work"), alias); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{f.d.paths.StateDir, root, alias, filepath.Join(root, "state")} {
		if _, err := pool.Open(ctx, client, path, false); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
			t.Fatalf("public path %q: %v", path, err)
		}
	}
	project := makeWorkspaceDir(t, f.base, "public")
	if _, err := pool.Open(ctx, client, project, false); hostapi.CodeOf(err) != hostapi.CodeCapacityExceeded {
		t.Fatalf("resident bypassed cap: %v", err)
	}
	v := botRPC[hostapi.BotView](t, f, hostapi.MethodBotSetEnabled, hostapi.BotSetEnabledRequest{BotID: "muse", Enabled: false}, "off")
	if v.State != "disabled" || v.Enabled || pool.BudgetStats().ActiveWorkspaces != 0 {
		t.Fatalf("disable: %+v", v)
	}
	if _, err := pool.Open(ctx, client, project, false); err != nil {
		t.Fatal(err)
	}
	if _, he, _ := callDaemonRPC[hostapi.BotView](t, f.cli, f.token, hostapi.MethodBotSetEnabled, hostapi.BotSetEnabledRequest{BotID: "muse", Enabled: true}, f.meta("full")); he == nil || he.Code != hostapi.CodeCapacityExceeded {
		t.Fatalf("workspace bypassed cap: %v", he)
	}
	if err := f.d.clients.SetWorkspaceScopes("owner", []string{"*"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.d.clients.SetGrants("owner", slices.DeleteFunc(allIPCGrants(), func(c string) bool { return c == hostapi.CapBotMemoryWrite })); err != nil {
		t.Fatal(err)
	}
	if _, he, _ := callDaemonRPC[hostapi.CommandReceipt](t, f.cli, f.token, hostapi.MethodCommandReceipt, hostapi.ReceiptRequest{CommandNamespace: f.ns, CommandID: "edit"}, nil); he == nil || he.Code != hostapi.CodePermissionDenied {
		t.Fatalf("receipt after grant loss: %v", he)
	}
}

type botTestProvider struct {
	calls atomic.Int32
	live  *blockingProvider
}

func (p *botTestProvider) Model() string { return "bot-local" }
func (p *botTestProvider) Complete(ctx context.Context, r protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	p.calls.Add(1)
	return p.live.Complete(ctx, r)
}

func TestBotTurnDisconnectRestartAndCrashGap(t *testing.T) {
	ctx := t.Context()
	p := &botTestProvider{live: &blockingProvider{started: make(chan struct{}), release: make(chan struct{})}}
	var cfg Config
	f := newBotFixture(t, func(c *Config) {
		c.ProviderFactory = func(config.ResolvedModel) (protocol.Provider, error) { return p, nil }
		cfg = *c
	})
	b := f.enable(t)
	inc := b.engine.StateInfo().DBIncarnation
	ask := hostapi.BotTurnStartRequest{BotID: "muse", Input: "private user question"}
	ref := f.meta("ask")
	ref.RequiredCapabilities = []string{hostapi.CapBotMemoryRead}
	turn, he, _ := callDaemonRPC[hostapi.BotTurnResult](t, f.cli, f.token, hostapi.MethodBotTurnStart, ask, ref)
	if he != nil {
		t.Fatal(he)
	}
	f.cli.CloseIdleConnections()
	select {
	case <-p.live.started:
	case <-time.After(5 * time.Second):
		t.Fatal("no provider call")
	}
	duplicate, he, _ := callDaemonRPC[hostapi.BotTurnResult](t, f.cli, f.token, hostapi.MethodBotTurnStart, ask, ref)
	if he != nil || duplicate != turn || turn.TurnID == "" || p.calls.Load() != 1 {
		t.Fatalf("duplicate start: %v", he)
	}
	if _, he, _ := callDaemonRPC[hostapi.BotTurnResult](t, f.cli, f.token, hostapi.MethodBotTurnStart, ask, f.meta("ask")); he == nil || he.Code != hostapi.CodeIdempotencyConflict {
		t.Fatalf("dropped capability not bound to intent: %v", he)
	}
	for _, tc := range []struct {
		id   string
		code hostapi.Code
	}{{"ask", hostapi.CodeIdempotencyConflict}, {"other", hostapi.CodeRunHeld}} {
		meta := f.meta(tc.id)
		meta.RequiredCapabilities = ref.RequiredCapabilities
		if _, he, _ := callDaemonRPC[hostapi.BotTurnResult](t, f.cli, f.token, hostapi.MethodBotTurnStart, hostapi.BotTurnStartRequest{BotID: "muse", Input: "different"}, meta); he == nil || he.Code != tc.code {
			t.Fatalf("%s: %v", tc.id, he)
		}
	}
	close(p.live.release)
	waitBotSettlement(t, b)
	query := hostapi.BotTurnGetRequest{BotID: "muse", TurnID: turn.TurnID}
	before := botRPC[hostapi.BotTurnView](t, f, hostapi.MethodBotTurnGet, query, "")
	if before.State != "completed" || before.Text != "done" || before.Epoch == 0 || before.RunID == "" {
		t.Fatalf("disconnected outcome %+v", before)
	}
	rec, err := f.d.globalReceipts.Get(ctx, f.ns, "ask", "owner")
	if err != nil || strings.Contains(rec.ResultJSON, ask.Input) || strings.Contains(rec.ResultJSON, before.Text) || !strings.HasPrefix(rec.IntentDigest, "hmac-sha256:") {
		t.Fatalf("receipt leaks turn: %v", err)
	}
	// Simulate loss of the final global write after BeginRun has committed.
	if _, err := f.d.globalReceipts.db.ExecContext(ctx, `CREATE TRIGGER fail_bot_settle BEFORE UPDATE ON host_command_receipts WHEN NEW.command_id='crash' AND NEW.phase='settled' BEGIN SELECT RAISE(ABORT,'interrupted receipt'); END`); err != nil {
		t.Fatal(err)
	}
	if _, he, _ := callDaemonRPC[hostapi.BotTurnResult](t, f.cli, f.token, hostapi.MethodBotTurnStart, ask, f.meta("crash")); he == nil || he.Code != hostapi.CodeOutcomeUnknown {
		t.Fatalf("unconfirmed admission: %v", he)
	}
	waitBotSettlement(t, b)
	if _, err := f.d.globalReceipts.db.ExecContext(ctx, "DROP TRIGGER fail_bot_settle"); err != nil {
		t.Fatal(err)
	}
	if err := f.d.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	f.cli.CloseIdleConnections()
	if _, err := bot.Create(cfg.StateDir, "broken", "Broken"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.StateDir, "bots", "broken", "bot.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	reopened, err := Start(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Shutdown(context.Background()) })
	f.d = reopened
	f.cli = newDurableUnixClient(reopened.Endpoint().SocketPath)
	list := botRPC[hostapi.BotListView](t, f, hostapi.MethodBotList, hostapi.BotListRequest{}, "")
	if len(list.Bots) != 2 || list.Bots[0].State != "faulted" || list.Bots[1].State != "ready" {
		t.Fatalf("fault isolation: %+v", list)
	}
	live, _ := reopened.bots.lookup("muse")
	if live.engine.StateInfo().DBIncarnation != inc {
		t.Fatal("Home incarnation changed")
	}
	if got := botRPC[hostapi.BotTurnView](t, f, hostapi.MethodBotTurnGet, query, ""); got != before {
		t.Fatalf("history changed: %+v", got)
	}
	recovered := botRPC[hostapi.BotTurnResult](t, f, hostapi.MethodBotTurnStart, ask, "crash")
	if recovered.TurnID == turn.TurnID || recovered.TurnID == "" || p.calls.Load() != 2 {
		t.Fatalf("replayed a crash: %+v %d calls", recovered, p.calls.Load())
	}
	query.TurnID = recovered.TurnID
	if got := botRPC[hostapi.BotTurnView](t, f, hostapi.MethodBotTurnGet, query, ""); got.Text != "done" || got.RunID == before.RunID {
		t.Fatalf("recovery did not return original admission: %+v", got)
	}
	if r, err := reopened.globalReceipts.Get(ctx, f.ns, "crash", "owner"); err != nil || r.Phase != session.HostReceiptSettled || r.Disposition != "" || !json.Valid([]byte(r.ResultJSON)) {
		t.Fatalf("recovered receipt: %+v %v", r, err)
	}
}

//go:build darwin || linux

package daemon

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/migrate"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

func TestBotRevocationStopsOnlyTheBoundTurn(t *testing.T) {
	runBotRevocationModes(t, "trust", "patch", "offline", "offline-final", "offline-recovery")
}

func TestBotRevocationStopsOnlyTheBoundTurnScopesAndGrants(t *testing.T) {
	runBotRevocationModes(t, "scope", "scope-gap", "client", "grants", "profile")
}

func TestBotRevocationStopsOnlyTheBoundTurnLifecycle(t *testing.T) {
	runBotRevocationModes(t, "binding", "incarnation", "cancel", "shutdown")
}

func runBotRevocationModes(t *testing.T, sources ...string) {
	for _, source := range sources {
		t.Run(source, func(t *testing.T) {
			ctx := t.Context()
			p := &blockingProvider{started: make(chan struct{}), release: make(chan struct{})}
			var cfg Config
			f := newBotFixture(t, func(c *Config) {
				c.ProviderFactory = func(config.ResolvedModel) (protocol.Provider, error) { return p, nil }
				cfg = *c
			})
			release := sync.OnceFunc(func() { close(p.release) })
			defer release()
			b := f.enable(t)
			d := f.d
			client, err := d.clients.Authenticate(f.token)
			if err != nil {
				t.Fatal(err)
			}
			path := makeWorkspaceDir(t, f.base, "target")
			v, err := d.workspaces.Open(ctx, client, path, false)
			if err != nil {
				t.Fatal(err)
			}
			id := v.Workspace.WorkspaceID
			bind := hostapi.BotBindingPutRequest{BotID: "muse", WorkspaceID: id}
			if _, he, _ := callDaemonRPC[hostapi.BotBindingView](t, f.cli, f.token, hostapi.MethodBotBindingPut, bind, f.meta("refused")); he == nil || he.Code != hostapi.CodeWorkspaceUntrusted {
				t.Fatalf("untrusted binding: %v", he)
			}
			dir, err := config.GlobalDir()
			if err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(dir, config.FileName)
			original, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			trust := func(on bool, cmd string) string {
				doc, err := config.ReadDocument(file)
				if err != nil {
					t.Fatal(err)
				}
				r := botRPC[hostapi.ConfigTrustSetResult](t, f, hostapi.MethodConfigTrustSet, hostapi.ConfigTrustSetRequest{Scope: hostapi.Scope{WorkspaceID: id}, Trusted: on, ExpectedGlobalDigest: doc.Digest}, cmd)
				return r.GlobalDigest
			}
			digest := trust(true, "trust")
			binding := botRPC[hostapi.BotBindingView](t, f, hostapi.MethodBotBindingPut, bind, "put")
			if binding.State != "active" || binding.BindingID == "" {
				t.Fatal(binding)
			}
			ask := hostapi.BotTurnStartRequest{BotID: "muse", BindingID: binding.BindingID, Input: "bounded turn"}
			if source == "incarnation" {
				state := d.workspaces.Engines()[id].StateInfo().Path
				result := botRPC[hostapi.WorkspaceCloseResult](t, f, hostapi.MethodWorkspaceClose, hostapi.WorkspaceCloseRequest{Scope: hostapi.Scope{WorkspaceID: id}, Confirm: true}, "close")
				if !result.Closed {
					t.Fatal("target not closed")
				}
				if err := os.Rename(state, state+"-detached"); err != nil {
					t.Fatal(err)
				}
				replacement, err := d.workspaces.Open(ctx, client, path, false)
				if err != nil || replacement.DBIncarnation == v.DBIncarnation || replacement.Workspace.WorkspaceID != id {
					t.Fatalf("rebuild: %+v %v", replacement, err)
				}
				if _, he, _ := callDaemonRPC[hostapi.BotTurnResult](t, f.cli, f.token, hostapi.MethodBotTurnStart, ask, f.meta("stale")); he == nil || he.Code != hostapi.CodePermissionDenied {
					t.Fatalf("old binding reached new incarnation: %v", he)
				}
				list := botRPC[hostapi.BotBindingListView](t, f, hostapi.MethodBotBindingList, hostapi.BotBindingListRequest{BotID: "muse"}, "")
				if len(list.Bindings) != 1 || list.Bindings[0].State != "blocked" || list.Bindings[0].Reason != "target_changed" {
					t.Fatalf("stale binding: %+v", list)
				}
				return
			}
			turn := botRPC[hostapi.BotTurnResult](t, f, hostapi.MethodBotTurnStart, ask, "ask")
			select {
			case <-p.started:
			case <-time.After(5 * time.Second):
				t.Fatal("provider never reached")
			}
			d.workspaces.mu.Lock()
			entry := d.workspaces.byID[id]
			count := len(entry.references)
			var revoked <-chan struct{}
			for ref := range entry.references {
				revoked = ref.revoked
			}
			d.workspaces.mu.Unlock()
			if count != 1 {
				t.Fatalf("Turn holds %d references", count)
			}
			if _, err := d.workspaces.Release(client, id, v.AttachmentID); err != nil {
				t.Fatal(err)
			}
			// An unrelated ordinary Run on the very same workspace must survive.
			var ordinary string
			if source == "trust" {
				s, err := entry.engine.NewSession(ctx, runtime.SessionOptions{Goal: "unrelated"})
				if err != nil {
					t.Fatal(err)
				}
				ordinary = s.ID
				if _, err := entry.supervisor.Start(ctx, s.ID, runtime.AgentOptions{Input: "keep going", Policy: "read-only"}); err != nil {
					t.Fatal(err)
				}
			}
			switch source {
			case "trust":
				trust(false, "revoke")
			case "patch":
				botRPC[hostapi.ConfigPatchResult](t, f, hostapi.MethodConfigPatch, hostapi.ConfigPatchRequest{ScopeKind: hostapi.ConfigScopeGlobal, Document: json.RawMessage(original), ExpectedDigest: digest}, "patch")
			case "offline-final":
				// Exclude the watcher until the provider has returned a valid
				// answer and settlement has committed. Neither can rely on a tick.
				func() {
					b.mu.Lock()
					defer b.mu.Unlock()
					if err := os.WriteFile(file, original, 0600); err != nil {
						t.Fatal(err)
					}
					release()
					select {
					case <-b.active.done:
					case <-time.After(5 * time.Second):
						t.Fatal("settlement waited on lifecycle mutex")
					}
					run, err := b.engine.RunIdentity(ctx, b.active.sessionID)
					if err != nil || run.Status != "completed" {
						t.Fatalf("expected successful native Run: %+v %v", run, err)
					}
					got, err := b.engine.BotStore().BotTurn(ctx, turn.TurnID)
					if err != nil || got.State != "blocked" {
						t.Fatalf("accepted completion before refresh: %+v %v", got, err)
					}
				}()
			case "offline-recovery":
				release()
				waitBotSettlement(t, b)
				store := b.engine.BotStore()
				got, err := store.BotTurn(ctx, turn.TurnID)
				if err != nil || got.State != "completed" {
					t.Fatalf("missing native completion: %+v %v", got, err)
				}
				path := store.Path()
				if err := d.Shutdown(ctx); err != nil {
					t.Fatal(err)
				}
				// Recreate the crash boundary: native Finish persisted, but the
				// Home still needs to decide whether to accept that evidence.
				db, err := sql.Open("sqlite3", migrate.SQLiteFileURI(path))
				if err != nil {
					t.Fatal(err)
				}
				_, err = db.ExecContext(ctx, `UPDATE bot_turns SET state='running',settled_at=NULL WHERE turn_id=?`, turn.TurnID)
				if closeErr := db.Close(); err != nil || closeErr != nil {
					t.Fatalf("prepare interrupted settlement: %v %v", err, closeErr)
				}
				if err := os.WriteFile(file, original, 0600); err != nil {
					t.Fatal(err)
				}
				restarted, err := Start(cfg)
				if err != nil {
					t.Fatal(err)
				}
				defer restarted.Shutdown(context.Background())
				live, err := restarted.bots.lookup("muse")
				if err != nil || live.engine == nil {
					t.Fatalf("Home did not reopen: %v", err)
				}
				got, err = live.engine.BotStore().BotTurn(ctx, turn.TurnID)
				if err != nil || got.State != "blocked" || got.Reason != "authority_lost" {
					t.Fatalf("recovery accepted a revoked completion: %+v %v", got, err)
				}
				return
			case "offline":
				if err := os.WriteFile(file, original, 0600); err != nil {
					t.Fatal(err)
				}
			case "scope":
				for _, scopes := range [][]string{{id}, {id, "ws_other"}} {
					if err := d.clients.SetWorkspaceScopes("owner", scopes); err != nil {
						t.Fatal(err)
					}
					active, err := b.engine.BotStore().BotTurn(ctx, turn.TurnID)
					if err != nil || active.State != "running" {
						t.Fatalf("unrelated scope change revoked Turn: %+v %v", active, err)
					}
				}
				if err := d.clients.SetWorkspaceScopes("owner", []string{"ws_other"}); err != nil {
					t.Fatal(err)
				}
				if _, he, _ := callDaemonRPC[hostapi.BotBindingView](t, f.cli, f.token, hostapi.MethodBotBindingPut, bind, f.meta("put")); he == nil || he.Code != hostapi.CodeNotFound {
					t.Fatalf("replay exposed a lost target: %v", he)
				}
				if _, he, _ := callDaemonRPC[hostapi.BotTurnView](t, f.cli, f.token, hostapi.MethodBotTurnGet, hostapi.BotTurnGetRequest{BotID: "muse", TurnID: turn.TurnID}, nil); he == nil || he.Code != hostapi.CodeNotFound {
					t.Fatalf("turn query exposed a lost target: %v", he)
				}
			case "scope-gap":
				external, err := OpenClientStore(d.paths.StateDir, nil)
				if err != nil {
					t.Fatal(err)
				}
				for _, scopes := range [][]string{{"ws_other"}, {"*"}} {
					if err := external.SetWorkspaceScopes("owner", scopes); err != nil {
						t.Fatal(err)
					}
				}
			case "grants":
				if _, err := d.clients.SetGrants("owner", []string{hostapi.CapBotInspect, hostapi.CapBotManage}); err != nil {
					t.Fatal(err)
				}
			case "profile":
				file := filepath.Join(b.home.Root, "bot.json")
				raw, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				var profile map[string]any
				if err := json.Unmarshal(raw, &profile); err != nil {
					t.Fatal(err)
				}
				profile["grants"] = []string{"*"}
				raw, err = json.Marshal(profile)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, raw, 0600); err != nil {
					t.Fatal(err)
				}
			case "client":
				if err := d.clients.Revoke("owner"); err != nil {
					t.Fatal(err)
				}
			case "binding":
				botRPC[hostapi.BotBindingView](t, f, hostapi.MethodBotBindingRevoke, hostapi.BotBindingRevokeRequest{BotID: "muse", BindingID: binding.BindingID}, "revoke")
			case "cancel":
				botRPC[hostapi.BotTurnResult](t, f, hostapi.MethodBotTurnCancel, hostapi.BotTurnCancelRequest{BotID: "muse", TurnID: turn.TurnID}, "cancel")
			case "shutdown":
				done := make(chan error, 1)
				go func() { done <- d.Shutdown(context.Background()) }()
				select {
				case err := <-done:
					if err != nil {
						t.Fatal(err)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("drain stuck behind reference")
				}
				if d.workspaces.BudgetStats().ActiveWorkspaces != 0 || len(entry.references) != 0 {
					t.Fatal("drain left engine or reference")
				}
				return
			}
			waitBotSettlement(t, b)
			select {
			case <-revoked:
			default:
				t.Fatal("reference holder did not receive cancellation")
			}
			d.workspaces.mu.Lock()
			count = len(entry.references)
			d.workspaces.mu.Unlock()
			if count != 0 {
				t.Fatal("settlement leaked reference")
			}
			if ordinary != "" && !entry.supervisor.Active(ordinary) {
				t.Fatal("unrelated run cancelled")
			}
			store := b.engine.BotStore()
			end, err := store.BotTurn(ctx, turn.TurnID)
			if err != nil || (end.State != "cancelled" && end.State != "blocked") {
				t.Fatalf("revoked turn: %+v %v", end, err)
			}
			bindings, err := store.BotBindings(ctx, "muse")
			if err != nil || len(bindings) != 1 || (bindings[0].State == "blocked") != (source != "cancel") {
				t.Fatalf("bindings: %+v %v", bindings, err)
			}
			if source == "trust" || source == "patch" || source == "offline" {
				trust(true, "again")
				if _, he, _ := callDaemonRPC[hostapi.BotTurnResult](t, f.cli, f.token, hostapi.MethodBotTurnStart, ask, f.meta("again-ask")); he == nil || he.Code != hostapi.CodePermissionDenied {
					t.Fatalf("regrant revived stale binding: %v", he)
				}
			}
		})
	}
}

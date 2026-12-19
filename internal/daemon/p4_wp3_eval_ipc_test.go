//go:build darwin || linux

package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/evalruntime"
	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

func TestP4WP3EvalConfigUDS(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		name := "disabled"
		if enabled {
			name = "opt-in"
		}
		t.Run(name, func(t *testing.T) {
			// Only the daemon's startup options are authoritative, even in a
			// process whose environment advertises a different configuration.
			t.Setenv("LCX_EVAL_ENABLED", "1")
			t.Setenv("LCX_EVAL_JAVASCRIPT", "client-js")
			const grant = "private-broker-fixture"
			var opts *runtime.EvalOptions
			d, base, cli := newTestDaemonWithConfig(t, func(cfg *Config) {
				if enabled {
					opts = &runtime.EvalOptions{
						Python: filepath.Join(cfg.StateDir, "private-python"),
						Broker: &evalruntime.BrokerOptions{Socket: filepath.Join(cfg.StateDir, "private.sock"), GrantID: grant},
					}
					cfg.Eval = opts
				}
			})
			defer cli.CloseIdleConnections()
			if enabled {
				opts.Python = ""
				opts.Broker.GrantID = "changed-after-start"
			}
			tok := registerAdminClient(t, d, "wp3-reader")
			read := func(req hostapi.EvalConfigRequest) {
				t.Helper()
				raw, he, status := callDaemonRPCRawVersion(t, cli, tok, "1.6", hostapi.MethodEvalConfig, req, nil)
				if status != http.StatusOK || he != nil {
					t.Fatalf("eval.config: HTTP %d, %v", status, he)
				}
				for _, private := range []string{base, grant, "private-python", "private.sock", "client-js", "changed-after-start"} {
					if bytes.Contains(raw, []byte(private)) {
						t.Fatal("eval.config disclosed host or client configuration")
					}
				}
				var env hostapi.IPCResponse
				var view hostapi.EvalConfigView
				if json.Unmarshal(raw, &env) != nil || env.Receipt != nil || host.DecodeStrict(env.Result, &view) != nil {
					t.Fatal("unexpected eval.config response shape or receipt")
				}
				if view.Enabled != enabled || view.PythonExplicit != enabled || view.JavaScriptExplicit || view.Runtimes == nil || len(view.Runtimes) != 0 {
					t.Fatalf("wrong eval view: enabled=%t python=%t js=%t runtimes=%d", view.Enabled, view.PythonExplicit, view.JavaScriptExplicit, len(view.Runtimes))
				}
			}
			read(hostapi.EvalConfigRequest{})
			if n, _ := d.Workspaces().Counts(); n != 0 {
				t.Fatal("global eval.config opened a workspace")
			}
			if stats, err := d.GlobalReceipts().Stats(context.Background()); err != nil || stats.ActiveNamespaces != 0 || stats.TotalReceipts != 0 {
				t.Fatalf("query changed the global receipt domain: %+v %v", stats, err)
			}
			root := makeWorkspaceDir(t, base, "workspace")
			ws, ns := openWP3Workspace(t, cli, tok, root)
			scope := hostapi.Scope{WorkspaceID: ws.Workspace.WorkspaceID}
			bound := d.Workspaces().Engines()[scope.WorkspaceID].EvalConfiguration()
			if (bound != nil) != enabled || enabled && (bound.Broker == nil || bound.Broker.GrantID != grant) {
				t.Fatal("engine did not receive the original daemon opt-in")
			}
			sess, he, _ := callDaemonRPC[hostapi.SessionView](t, cli, tok, hostapi.MethodCreateSession, hostapi.CreateSessionRequest{Scope: scope, Goal: "eval reads"}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "session"})
			if he != nil {
				t.Fatal(he)
			}
			// A trust check via config.Load would block opening this FIFO until
			// the HTTP timeout. Release a stuck reader even on a test failure.
			fifo := filepath.Join(root, config.FileName)
			if err := syscall.Mkfifo(fifo, 0600); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if f, err := os.OpenFile(fifo, os.O_RDWR|syscall.O_NONBLOCK, 0); err == nil {
					defer f.Close()
				}
				_ = os.Remove(fifo)
			}()
			read(hostapi.EvalConfigRequest{})
			read(hostapi.EvalConfigRequest{Scope: &scope, AttachmentID: ws.AttachmentID})
			runtimes, re, _ := callDaemonRPC[hostapi.NotebookRuntimesView](t, cli, tok, hostapi.MethodNotebooksRuntimes, hostapi.NotebooksRuntimesRequest{Scope: scope, AttachmentID: ws.AttachmentID}, nil)
			sessionScope := scope
			sessionScope.SessionID = sess.SessionID
			kernels, ke, _ := callDaemonRPC[hostapi.EvalKernelsListView](t, cli, tok, hostapi.MethodEvalKernelsList, hostapi.EvalKernelsListRequest{Scope: sessionScope, AttachmentID: ws.AttachmentID}, nil)
			if !enabled {
				if p2oCode(re) != hostapi.CodeNotSupported || p2oCode(ke) != hostapi.CodeNotSupported {
					t.Fatalf("disabled: runtimes=%v kernels=%v", re, ke)
				}
			} else if re != nil || ke != nil || runtimes.Runtimes == nil || kernels.Kernels == nil || len(runtimes.Runtimes)+len(kernels.Kernels) != 0 {
				t.Fatalf("enabled but empty: runtimes=%v kernels=%v", re, ke)
			}
			writer, err := OpenClientStore(d.Clients().stateDir, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := writer.SetGrants("wp3-reader", []string{hostapi.CapWorkspace, hostapi.CapDaemonDetach}); err != nil {
				t.Fatal(err)
			}
			for _, req := range []hostapi.EvalConfigRequest{{}, {Scope: &scope, AttachmentID: ws.AttachmentID}} {
				raw, he, _ := callDaemonRPCRawVersion(t, cli, tok, "1.6", hostapi.MethodEvalConfig, req, nil)
				if p2oCode(he) != hostapi.CodePermissionDenied || bytes.Contains(raw, []byte("enabled")) {
					t.Fatalf("eval.config after revocation: %v", he)
				}
			}
		})
	}
}

func TestP4WP3EvalConfigAdmissionUDS(t *testing.T) {
	d, base, cli := newTestDaemonWithConfig(t, nil)
	defer cli.CloseIdleConnections()
	client, token, err := d.Clients().Register(RegisterOptions{
		PrincipalName: "wp3-reader", WorkspaceScopes: []string{"*"}, Grants: []string{hostapi.CapDaemonDetach},
	})
	if err != nil {
		t.Fatal(err)
	}
	writer, err := OpenClientStore(d.Clients().stateDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	set := func(grants ...string) {
		t.Helper()
		if _, err := writer.SetGrants(client.ClientID, grants); err != nil {
			t.Fatal(err)
		}
	}
	// Raw requests exercise daemon preflight even when the SDK would refuse locally.
	check := func(params any, cmd *hostapi.IPCCommandMeta, want hostapi.Code) {
		t.Helper()
		_, he, status := callDaemonRPCRawVersion(t, cli, token, "1.6", hostapi.MethodEvalConfig, params, cmd)
		if p2oCode(he) != want || (status == http.StatusOK) != (want == "") {
			t.Fatalf("eval.config HTTP %d: %v, want %s", status, he, want)
		}
	}
	global := hostapi.EvalConfigRequest{}
	missing := hostapi.Scope{WorkspaceID: "ws_missing"}
	scoped := hostapi.EvalConfigRequest{Scope: &missing, AttachmentID: "att-missing"}
	check(global, nil, hostapi.CodePermissionDenied)
	check(scoped, nil, hostapi.CodePermissionDenied)
	check(global, &hostapi.IPCCommandMeta{CommandNamespace: "ns", CommandID: "id"}, hostapi.CodeInvalidArgument)
	for _, bad := range []any{
		hostapi.EvalConfigRequest{Scope: &missing},
		hostapi.EvalConfigRequest{AttachmentID: "att"},
		hostapi.EvalConfigRequest{Scope: &hostapi.Scope{}, AttachmentID: "att"},
		hostapi.EvalConfigRequest{Scope: &hostapi.Scope{WorkspaceID: missing.WorkspaceID, SessionID: "session"}, AttachmentID: "att"},
		map[string]any{"scope": nil}, map[string]any{"workspaceId": "ws_missing"},
	} {
		check(bad, nil, hostapi.CodeInvalidArgument)
	}
	set(hostapi.CapEvalRead)
	check(global, nil, hostapi.CodePermissionDenied)
	set(hostapi.CapEvalRead, hostapi.CapDaemonDetach)
	check(global, nil, "")
	check(scoped, nil, hostapi.CodePermissionDenied)
	set(hostapi.CapEvalRead, hostapi.CapDaemonDetach, hostapi.CapWorkspace)
	check(scoped, nil, hostapi.CodeNotFound)
	if _, he, _ := callDaemonRPCRawVersion(t, cli, token, "1.5", hostapi.MethodEvalConfig, global, nil); p2oCode(he) != hostapi.CodeNotSupported {
		t.Fatalf("legacy eval.config: %v", he)
	}
	if _, he, _ := callDaemonRPCRawVersion(t, cli, token, "1.6", hostapi.MethodNotebooksRuntimes, global, nil); p2oCode(he) != hostapi.CodeInvalidArgument {
		t.Fatalf("unscoped notebooks.runtimes: %v", he)
	}
	owner := registerAdminClient(t, d, "wp3-owner")
	ws, _ := openWP3Workspace(t, cli, owner, makeWorkspaceDir(t, base, "workspace"))
	foreign := hostapi.EvalConfigRequest{Scope: &hostapi.Scope{WorkspaceID: ws.Workspace.WorkspaceID}, AttachmentID: ws.AttachmentID}
	check(foreign, nil, hostapi.CodeNotFound)
}

func openWP3Workspace(t *testing.T, cli *http.Client, token, root string) (hostapi.WorkspaceOpenView, string) {
	t.Helper()
	hs, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, token, hostapi.MethodHandshake, hostapi.HandshakeRequest{HostAPI: "1.6", ClientName: "wp3"}, nil)
	if he != nil {
		t.Fatal(he)
	}
	cmd := &hostapi.IPCCommandMeta{CommandNamespace: hs.CommandNamespace, CommandID: "open"}
	ws, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, token, hostapi.MethodWorkspaceOpen, hostapi.WorkspaceOpenRequest{Path: root}, cmd)
	if he != nil || ws.AttachmentID == "" {
		t.Fatalf("open: %v", he)
	}
	return ws, hs.CommandNamespace
}

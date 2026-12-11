//go:build darwin || linux

package daemon

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
)

func TestSolP3LegacyIPCSessionProjectionPreservesCanonicalReceipt(t *testing.T) {
	ctx := context.Background()
	d, base, cli := newTestDaemonWithConfig(t, nil)
	const principal = "p3-legacy-session"
	token := registerAdminClient(t, d, principal)
	hs, he, _ := callDaemonRPC[hostapi.HandshakeResponse](t, cli, token, hostapi.MethodHandshake, hostapi.HandshakeRequest{ClientName: principal, ClientVersion: "1", HostAPI: hostapi.APIVersion}, nil)
	if he != nil {
		t.Fatal(he)
	}
	ns := hs.CommandNamespace
	opened, he, _ := callDaemonRPC[hostapi.WorkspaceOpenView](t, cli, token, hostapi.MethodWorkspaceOpen, hostapi.WorkspaceOpenRequest{Path: makeWorkspaceDir(t, base, "legacy-session")}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "open"})
	if he != nil {
		t.Fatal(he)
	}
	ws := opened.Workspace.WorkspaceID
	d.Workspaces().mu.Lock()
	eng := d.Workspaces().byID[ws].engine
	d.Workspaces().mu.Unlock()
	db, err := session.Open(eng.StateInfo().Path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	final := strings.Repeat("<é>", 400000)
	const sid = "large-legacy"
	if err := db.Create(ctx, session.Session{ID: sid, Goal: "test goal", Status: "completed", Final: &final, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{"1.1", "1.2", "1.3"} {
		t.Run(version, func(t *testing.T) {
			wsScope := hostapi.Scope{WorkspaceID: ws}
			scope := hostapi.Scope{WorkspaceID: ws, SessionID: sid}
			cases := []struct {
				method string
				req    any
			}{
				{hostapi.MethodGetSession, hostapi.GetSessionRequest{Scope: scope}},
				{hostapi.MethodListSessions, hostapi.ListSessionsRequest{Scope: wsScope, Limit: 1}},
			}
			if version != "1.1" {
				cases = append(cases, struct {
					method string
					req    any
				}{hostapi.MethodGetSessionRow, hostapi.GetSessionRequest{Scope: scope}}, struct {
					method string
					req    any
				}{hostapi.MethodListSessionRows, hostapi.ListSessionsRequest{Scope: wsScope, Limit: 1}})
			}
			for _, c := range cases {
				if _, e, _ := callDaemonRPCRawVersion(t, cli, token, version, c.method, c.req, nil); e == nil || e.Code != hostapi.CodePayloadTooLarge {
					t.Errorf("%s: expected explicit PAYLOAD_TOO_LARGE, got %v", c.method, e)
				}
			}
			title := "saved by API " + version
			cmd := &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "ui-" + version}
			req := hostapi.UpdateSessionUIRequest{Scope: scope, Title: &title}
			checkLegacy := func() {
				t.Helper()
				_, e, _ := callDaemonRPCRawVersion(t, cli, token, version, hostapi.MethodUpdateSessionUI, req, cmd)
				if e == nil || e.Code != hostapi.CodeOutcomeUnknown {
					t.Errorf("legacy committed command should require reconciliation, got %+v", e)
				}
			}
			checkLegacy()
			first, err := eng.GetHostReceipt(ctx, ns, cmd.CommandID, principal, ws)
			if err != nil || first.Phase != session.HostReceiptSettled || first.Outcome != "succeeded" || first.Disposition != "" {
				t.Fatalf("canonical receipt lost commit truth: %+v, %v", first, err)
			}
			checkLegacy()
			raw, e, _ := callDaemonRPCRawVersion(t, cli, token, "1.4", hostapi.MethodUpdateSessionUI, req, cmd)
			if e != nil {
				t.Fatal(e)
			}
			var wire struct {
				Result  hostapi.SessionView
				Receipt hostapi.CommandReceipt
			}
			if err := json.Unmarshal(raw, &wire); err != nil {
				t.Fatal(err)
			}
			if !wire.Result.ContentOmitted || wire.Result.Title != title || wire.Receipt.Outcome != hostapi.OutcomeSucceeded {
				t.Fatalf("1.4 replay lost result/receipt: %+v", wire)
			}
			last, err := eng.GetHostReceipt(ctx, ns, cmd.CommandID, principal, ws)
			if err != nil || last.ResultJSON != first.ResultJSON || last.Phase != first.Phase || last.Outcome != first.Outcome || last.Disposition != first.Disposition {
				t.Fatalf("projection rewrote canonical settlement: %v", err)
			}
		})
	}
	// Keep creates out of the read matrix: a new head row would displace the oversized fixture.
	for _, version := range []string{"1.1", "1.2", "1.3"} {
		t.Run("create/"+version, func(t *testing.T) {
			// An ordinary legacy create remains complete, including on replay.
			create := hostapi.CreateSessionRequest{Scope: hostapi.Scope{WorkspaceID: ws}, Goal: "created by API " + version}
			createCmd := &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "create-" + version}
			created, ce, _ := callDaemonRPCRawVersion(t, cli, token, version, hostapi.MethodCreateSession, create, createCmd)
			replayed, re, _ := callDaemonRPCRawVersion(t, cli, token, version, hostapi.MethodCreateSession, create, createCmd)
			var cv, rv struct {
				Result  hostapi.SessionView
				Receipt hostapi.CommandReceipt
			}
			if ce != nil || re != nil || json.Unmarshal(created, &cv) != nil || json.Unmarshal(replayed, &rv) != nil || cv.Result.SessionID == "" || cv.Result.SessionID != rv.Result.SessionID || cv.Receipt.Outcome != hostapi.OutcomeSucceeded || rv.Receipt.Outcome != hostapi.OutcomeSucceeded || strings.Contains(string(created), `"resourceRevision"`) || strings.Contains(string(replayed), `"contentOmitted"`) {
				t.Fatalf("legacy create/replay not complete and version-correct: %v / %v", ce, re)
			}
		})
	}
	stored, err := db.Get(ctx, sid)
	if err != nil || stored.Final == nil || *stored.Final != final {
		t.Fatal("projection changed stored content")
	}
}

//go:build !windows

package daemon

import (
	"encoding/json"
	"errors"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/internal/safefs"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
	"testing"
)

func TestD5F4R2PublicationReceipts(t *testing.T) {
	for _, tc := range []struct {
		name     string
		out      safefs.SaveOutcome
		noEffect bool
	}{
		{"prepublish", safefs.DefinitelyUnpublished, true}, {"pure-conflict", safefs.Superseded, true}, {"visible-unsynced", safefs.VisibleDurabilityUnknown, false}, {"ambiguous", safefs.PrecommitOutcomeUnknown, false}, {"later-superseded", safefs.Superseded, false}, {"known-commit-finalize-failed", safefs.PostcommitFinalizeUnknown, false}, {"committed", safefs.DurablyPublished, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := p2flEnv(t)
			owner, tok := e.register(t, "owner", nil)
			ns := e.handshake(t, tok)
			id := e.mustOpen(t, tok, ns, "open").Workspace.WorkspaceID
			eng := e.d.Workspaces().Engines()[id]
			cause := errors.New("controlled cutover")
			if tc.out == safefs.Superseded {
				cause = mcp.ErrConfigConflict
			}
			// Daemon path receives a per-command cutover result; safefs tests separately
			// verify actual disk bytes for both interrupted rename outcomes and sync failure.
			e.d.coordMu.Lock()
			e.d.testMCPSave = func(path string, servers map[string]mcp.Config, expected string) (string, error) {
				if tc.out == safefs.DurablyPublished {
					return mcp.SaveConfigCAS(path, servers, expected)
				}
				if tc.out == safefs.PostcommitFinalizeUnknown {
					digest, err := mcp.SaveConfigCAS(path, servers, expected)
					if err != nil {
						return "", err
					}
					return "", &safefs.PublicationError{Evidence: safefs.Publication{Document: path, Expected: expected, Target: digest, Transaction: "fixture", Outcome: tc.out, Stage: tc.name}, Cause: cause}
				}
				return "", &safefs.PublicationError{Evidence: safefs.Publication{Document: path, Expected: expected, Transaction: "fixture", Outcome: tc.out, NoEffect: tc.noEffect, Stage: tc.name}, Cause: cause}
			}
			e.d.coordMu.Unlock()
			_, he, _ := callDaemonRPC[hostapi.MCPConfigView](t, e.cli, tok, hostapi.MethodMCPConfigUpdate, hostapi.MCPConfigUpdateRequest{ScopeKind: hostapi.ConfigScopeGlobal, Servers: json.RawMessage("{}")}, &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: "cutover"})
			rec := p2flGlobal(t, e.d, ns, "cutover", owner)
			obs := p2flObligations(t, e.d)
			if rec.Namespace != ns || rec.PrincipalID != owner || rec.CommandID != "cutover" {
				t.Fatalf("wrong durable identity: %+v", rec)
			}
			switch {
			case tc.out == safefs.DurablyPublished:
				if he != nil || rec.Outcome != "succeeded" || len(obs) != 0 {
					t.Fatalf("success: %+v obs=%v %v", rec, obs, he)
				}
			case tc.out == safefs.PostcommitFinalizeUnknown:
				if he == nil || he.Code != hostapi.CodeOutcomeUnknown || rec.Phase != session.HostReceiptSettled || rec.Disposition == session.HostDispositionCleanupPending || len(obs) != 0 {
					t.Fatalf("committed, release-verified, finalization unknown: %+v %v %v", rec, obs, he)
				}
			case tc.noEffect:
				if he == nil || rec.Phase != session.HostReceiptRejected || len(obs) != 0 {
					t.Fatalf("no effect: %+v obs=%v %v", rec, obs, he)
				}
			default:
				if he == nil || he.Code != hostapi.CodeOutcomeUnknown || rec.Phase != session.HostReceiptSettled || rec.Disposition != session.HostDispositionCleanupPending || len(obs) != 1 || obs[0].StateDir != eng.StateInfo().Path {
					t.Fatalf("uncertain: %+v obs=%v %v", rec, obs, he)
				}
			}
		})
	}
}
func TestD5F4R2ReleaseWitnessIsPerRegisteredEngine(t *testing.T) {
	a, b, other := new(runtime.Engine), new(runtime.Engine), new(runtime.Engine)
	e := GlobalEffect{cleanup: []*runtime.Engine{a, b}, disposition: session.HostDispositionCleanupPending}
	for _, eng := range []*runtime.Engine{other, nil, a, a} {
		e.verifyCleanup(eng)
	}
	if len(e.verified) != 1 || e.disposition != session.HostDispositionCleanupPending {
		t.Fatal("duplicate or unrelated witness settled another target")
	}
	e.verifyCleanup(b)
	if len(e.verified) != 2 || e.disposition != "" {
		t.Fatal("exact pair did not settle")
	}
}

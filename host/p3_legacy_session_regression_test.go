package host_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
)

func TestSolP3LegacyNeverReturnsSilentPartialSession(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, nil, harnessOptions{})
	db, err := session.Open(h.engine.StateInfo().Path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	final := strings.Repeat("<é>", 400000)
	if err := db.Create(ctx, session.Session{ID: "oversized-legacy", Goal: "original goal", Final: &final, Status: "completed", UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{"1.0", "1.1", "1.2", "1.3"} {
		t.Run(version, func(t *testing.T) {
			srv := h.newTransport(t)
			raw, _ := json.Marshal(hostapi.HandshakeRequest{ClientName: "sol-review", ClientVersion: "1", HostAPI: version})
			if _, err := srv.Call(ctx, hostapi.MethodHandshake, raw); err != nil {
				t.Fatal(err)
			}
			scope := hostapi.Scope{WorkspaceID: h.client.Workspace().WorkspaceID, SessionID: "oversized-legacy"}
			for _, tc := range []struct {
				method string
				params any
			}{
				{hostapi.MethodGetSession, hostapi.GetSessionRequest{Scope: scope}},
				{hostapi.MethodListSessions, hostapi.ListSessionsRequest{Scope: h.client.Workspace(), Limit: 1}},
			} {
				p, _ := json.Marshal(tc.params)
				out, err := srv.Call(ctx, tc.method, p)
				if hostapi.CodeOf(err) != hostapi.CodePayloadTooLarge {
					t.Errorf("%s: expected legacy PAYLOAD_TOO_LARGE, got error=%v; returned absent-final=%t", tc.method, err, !strings.Contains(string(out), `"final":`))
				}
			}
		})
	}
	stored, err := db.Get(ctx, "oversized-legacy")
	if err != nil || stored.Final == nil || *stored.Final != final {
		t.Fatal("presentation mutated stored final")
	}
}

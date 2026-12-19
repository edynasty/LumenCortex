package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
)

func TestP4WP3GrantNormalizationAndNegotiation(t *testing.T) {
	want := []string{
		hostapi.CapNotebooksRead, hostapi.CapNotebooksWrite, hostapi.CapNotebooksExecute,
		hostapi.CapEvalRead, hostapi.CapEvalManage, hostapi.CapEvalExecute, hostapi.CapProcessesCensusRead,
	}
	grants, err := normalizeGrants(append(slices.Clone(want), " "+hostapi.CapEvalRead+" "))
	slices.Sort(want)
	if err != nil || !slices.Equal(grants, want) {
		t.Fatalf("normalized grants = %v, %v; want %v", grants, err, want)
	}
	gate := host.NewGrantGate(grants, nil)
	for minor := 0; minor <= 6; minor++ {
		var reported []string
		for _, status := range daemonHandshakeCapabilities(gate, minor) {
			if slices.Contains(want, status.Name) {
				if minor < 6 || !status.Supported || !status.Available || !status.Permitted {
					t.Errorf("unexpected 1.%d capability: %+v", minor, status)
				}
				reported = append(reported, status.Name)
			}
		}
		slices.Sort(reported)
		if minor == 6 && !slices.Equal(reported, want) {
			t.Errorf("1.6 reported %v, want %v", reported, want)
		}
	}
}

// Even a rotation back to identical permissions must not carry a preflight
// across generations. Use a recorder so socket teardown cannot mask a stale write.
func TestP4WP3GlobalEvalGeneration(t *testing.T) {
	m, _ := hostapi.LookupMethod(hostapi.MethodEvalConfig)
	params := json.RawMessage(`{}`)
	grants := []string{hostapi.CapEvalRead, hostapi.CapDaemonDetach}
	for _, stage := range []string{"before admission", "before write"} {
		t.Run(stage, func(t *testing.T) {
			gate := host.NewGrantGate(grants, nil)
			client := &AuthenticatedClient{ClientID: "reader", Principal: host.Principal{Name: "reader"}, Gate: gate}
			ctx, err := host.PreflightP4(context.Background(), 6, gate, m.Name, params, nil)
			if err != nil {
				t.Fatal(err)
			}
			if stage == "before admission" {
				gate.SetGrants(grants)
			}
			s := NewIPCServer(IPCServerConfig{})
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx)
			called := false
			s.serveDaemonHandler(w, r, nil, client, m, hostapi.IPCRequest{Params: params}, func(context.Context, *AuthenticatedClient, hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
				called = true
				gate.SetGrants(grants)
				return hostapi.EvalConfigView{Enabled: true}, nil, nil
			})
			var he hostapi.Error
			if called != (stage == "before write") || json.Unmarshal(w.Body.Bytes(), &he) != nil || he.Code != hostapi.CodePermissionDenied || bytes.Contains(w.Body.Bytes(), []byte("enabled")) {
				t.Fatalf("stale read: handler called=%t, status=%d, code=%s", called, w.Code, he.Code)
			}
		})
	}
}

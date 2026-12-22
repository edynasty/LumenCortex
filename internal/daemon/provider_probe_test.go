//go:build darwin || linux

package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

const (
	probeSavedKey = "saved-canary-0123456789"
	probeDraftKey = "draft-canary-9876543210"
)

// probeUpstream answers /models for the two keys; other paths select a failure that echoes the key.
func probeUpstream(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	keys := make(chan string, 64)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		keys <- auth
		status := map[string]int{"/500/models": 500, "/401/models": 401}[r.URL.Path]
		if status != 0 {
			w.WriteHeader(status)
			fmt.Fprintf(w, `{"error":"rejected Authorization: Bearer %s"}`, auth)
			return
		}
		fmt.Fprintf(w, `{"data":[{"id":"m1"},{"id":"m2"},{"id":%q}]}`, auth)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		var out []string
		for len(keys) > 0 {
			out = append(out, <-keys)
		}
		return out
	}
}

func writeProbeConfig(t *testing.T, base string) {
	t.Helper()
	dir := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "lumencortex")
	doc := fmt.Sprintf(`{"model":"test/b0","providers":{
"test":{"settings":{"baseURL":%q,"apiKey":"{secret:probe.key}"},"models":{"b0":{"modelID":"b0"}}},
"nokey":{"settings":{"baseURL":%q,"apiKey":"{secret:probe.absent}"},"models":{"b0":{"modelID":"b0"}}},
"open":{"settings":{"baseURL":%q},"models":{"b0":{"modelID":"b0"}}}}}`, base, base, base)
	if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	path, err := config.DefaultCredentialStorePath()
	if err != nil {
		t.Fatal(err)
	}
	if err := config.NewFileCredentialStore(path).Set("probe.key", probeSavedKey); err != nil {
		t.Fatal(err)
	}
}

func TestProviderProbeOverIPC(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	e := p2oNewEnv(t, nil)
	upstream, used := probeUpstream(t)
	writeProbeConfig(t, upstream.URL)
	_, token := e.register(t, "probe", nil)
	c := p4WP2Dial(t, ctx, e, token)
	draft := func(path, key string) *hostapi.ProviderProbeDraft {
		return &hostapi.ProviderProbeDraft{BaseURL: upstream.URL + path, APIKey: key}
	}

	for name, tc := range map[string]struct {
		req    hostapi.ProvidersTestConnectionRequest
		reason hostapi.ProviderProbeReason
		status int
		models int
		keys   []string
	}{
		"saved":             {hostapi.ProvidersTestConnectionRequest{ProviderID: "test"}, "", 0, 2, []string{probeSavedKey}},
		"draft":             {hostapi.ProvidersTestConnectionRequest{Draft: draft("/x", probeDraftKey)}, "", 0, 2, []string{probeDraftKey}},
		"draft key":         {hostapi.ProvidersTestConnectionRequest{ProviderID: "test", Draft: &hostapi.ProviderProbeDraft{APIKey: probeDraftKey}}, "", 0, 2, []string{probeDraftKey}},
		"draft same url":    {hostapi.ProvidersTestConnectionRequest{ProviderID: "test", Draft: draft("", "")}, "", 0, 2, []string{probeSavedKey}},
		"new url, no key":   {hostapi.ProvidersTestConnectionRequest{ProviderID: "open", Draft: draft("/x", "")}, "", 0, 2, []string{""}},
		"401":               {hostapi.ProvidersTestConnectionRequest{Draft: draft("/401", probeDraftKey)}, hostapi.ProviderProbeUnauthorized, 401, 0, []string{probeDraftKey}},
		"500":               {hostapi.ProvidersTestConnectionRequest{ProviderID: "test", Draft: draft("/500", probeDraftKey)}, hostapi.ProviderProbeUpstreamStatus, 500, 0, []string{probeDraftKey}},
		"missing saved key": {hostapi.ProvidersTestConnectionRequest{ProviderID: "nokey"}, hostapi.ProviderProbeCredentialMissing, 0, 0, nil},
	} {
		v, err := c.ProvidersTestConnection(ctx, tc.req)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		d, err := c.ProvidersDiscoverModels(ctx, hostapi.ProvidersDiscoverModelsRequest(tc.req))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		// The upstream lists the key as a model id too; an open provider's empty id is dropped as well.
		if v.OK != (tc.reason == "") || v.ModelCount != tc.models || len(d.Models) != tc.models || d.Models == nil {
			t.Errorf("%s: %+v %+v", name, v, d)
		}
		for _, f := range []*hostapi.ProviderProbeFailure{v.Failure, d.Failure} {
			if (f == nil) != (tc.reason == "") || (f != nil && (f.Reason != tc.reason || f.HTTPStatus != tc.status)) {
				t.Errorf("%s: failure %+v", name, f)
			}
		}
		if got, want := used(), append(slices.Clone(tc.keys), tc.keys...); !slices.Equal(got, want) {
			t.Errorf("%s: upstream saw %d requests with other keys", name, len(got))
		}
		raw, _ := json.Marshal([]any{v, d})
		if bytes.Contains(raw, []byte("canary")) {
			t.Errorf("%s: a view holds a key: %s", name, raw)
		}
	}

	for name, tc := range map[string]struct {
		req  hostapi.ProvidersTestConnectionRequest
		code hostapi.Code
	}{
		"nothing named":          {hostapi.ProvidersTestConnectionRequest{}, hostapi.CodeInvalidArgument},
		"unknown provider":       {hostapi.ProvidersTestConnectionRequest{ProviderID: "nope"}, hostapi.CodeNotFound},
		"saved key to a new url": {hostapi.ProvidersTestConnectionRequest{ProviderID: "test", Draft: draft("/x", "")}, hostapi.CodeInvalidArgument},
		"reference as key":       {hostapi.ProvidersTestConnectionRequest{Draft: draft("", "{secret:probe.key}")}, hostapi.CodeInvalidArgument},
		"key with newline":       {hostapi.ProvidersTestConnectionRequest{Draft: draft("", probeDraftKey+"\n"+probeDraftKey)}, hostapi.CodeInvalidArgument},
		"not http":               {hostapi.ProvidersTestConnectionRequest{Draft: &hostapi.ProviderProbeDraft{BaseURL: "file:///" + probeDraftKey, APIKey: probeDraftKey}}, hostapi.CodeInvalidArgument},
		"unknown package":        {hostapi.ProvidersTestConnectionRequest{Draft: &hostapi.ProviderProbeDraft{BaseURL: upstream.URL, Package: probeDraftKey}}, hostapi.CodeInvalidArgument},
		"unknown workspace":      {hostapi.ProvidersTestConnectionRequest{Scope: &hostapi.Scope{WorkspaceID: "ws_unknown"}, ProviderID: "test"}, hostapi.CodeNotFound},
	} {
		_, err := c.ProvidersTestConnection(ctx, tc.req)
		if hostapi.CodeOf(err) != tc.code || strings.Contains(fmt.Sprintf("%+v", err), "canary") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got := used(); len(got) != 0 {
		t.Errorf("a refused probe reached the upstream %d times", len(got))
	}

	// A caller that attaches a command identity still leaves no receipt or key behind.
	meta := hostapi.IPCCommandMeta{CommandNamespace: c.Handshake().CommandNamespace, CommandID: "probe-1"}
	if _, err := c.ProvidersTestConnection(hostclient.WithCommand(ctx, meta), hostapi.ProvidersTestConnectionRequest{Draft: draft("", probeDraftKey)}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CommandReceipt(ctx, hostapi.ReceiptRequest{CommandNamespace: meta.CommandNamespace, CommandID: meta.CommandID}); hostapi.CodeOf(err) != hostapi.CodeNotFound {
		t.Errorf("a probe has a receipt: %v", err)
	}
	e.stop(t)
	files := 0
	if err := filepath.WalkDir(e.base, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		files++
		raw, err := os.ReadFile(path)
		if err == nil && bytes.Contains(raw, []byte(probeDraftKey)) {
			t.Errorf("the draft key was written to %s", path)
		}
		return err
	}); err != nil || files == 0 {
		t.Fatalf("state scan: %d files, %v", files, err)
	}
}

func TestProviderProbeNegotiationAndGrant(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	e := p2oNewEnv(t, nil)
	id, token := e.register(t, "probe", nil)
	gate := e.d.Clients().Gate(id)
	for minor := 1; minor <= hostapi.APIMinor; minor++ {
		listed := slices.ContainsFunc(daemonHandshakeCapabilities(gate, minor), func(s hostapi.CapabilityStatus) bool { return s.Name == hostapi.CapProvidersProbe })
		if listed != (minor >= 8) {
			t.Errorf("1.%d lists the probe: %t", minor, listed)
		}
	}
	// A 1.7 client is refused by the daemon itself, whatever its SDK checks.
	tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: e.d.Endpoint().SocketPath, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	hello, _ := json.Marshal(hostapi.HandshakeRequest{ClientName: "old", HostAPI: "1.7"})
	raw, err := tr.Call(ctx, hostapi.MethodHandshake, hello)
	var hs hostapi.HandshakeResponse
	if err != nil || json.Unmarshal(raw, &hs) != nil || hs.HostAPI != "1.7" {
		t.Fatalf("1.7 handshake: %s %v", hs.HostAPI, err)
	}
	for _, method := range []string{hostapi.MethodProvidersTestConnection, hostapi.MethodProvidersDiscoverModels} {
		if _, err := tr.Call(ctx, method, json.RawMessage(`{"providerId":"test"}`)); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
			t.Errorf("1.7 %s: %v", method, err)
		}
	}

	_, bare := e.register(t, "bare", []string{hostapi.CapHandshake, hostapi.CapDaemonDetach, hostapi.CapConfiguration})
	bareTr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: e.d.Endpoint().SocketPath, Token: bare})
	if err != nil {
		t.Fatal(err)
	}
	defer bareTr.Close()
	if _, err := hostclient.Dial(ctx, bareTr, "bare", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := bareTr.Call(ctx, hostapi.MethodProvidersTestConnection, json.RawMessage(`{"providerId":"test"}`)); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
		t.Errorf("ungranted probe: %v", err)
	}
}

// The caller's cancellation must reach the upstream request, not only the local socket.
func TestProviderProbeCancellationReachesUpstream(t *testing.T) {
	e := p2oNewEnv(t, nil)
	started, gone := make(chan struct{}), make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(gone)
	}))
	defer upstream.Close()
	_, token := e.register(t, "probe", nil)
	c := p4WP2Dial(t, context.Background(), e, token)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-started; cancel() }()
	if _, err := c.ProvidersTestConnection(ctx, hostapi.ProvidersTestConnectionRequest{Draft: &hostapi.ProviderProbeDraft{BaseURL: upstream.URL}}); err == nil {
		t.Fatal("a cancelled probe succeeded")
	}
	select {
	case <-gone:
	case <-time.After(5 * time.Second):
		t.Fatal("the upstream request outlived its caller")
	}

	for want, ctx := range map[hostapi.Code]context.Context{
		hostapi.CodeCancelled:        canceledContext(),
		hostapi.CodeDeadlineExceeded: expiredContext(t),
	} {
		_, _, err := e.d.probeProvider(ctx, nil, nil, "", &hostapi.ProviderProbeDraft{BaseURL: upstream.URL})
		if hostapi.CodeOf(err) != want {
			t.Errorf("%s: %v", want, err)
		}
	}
}

func canceledContext() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func expiredContext(t *testing.T) context.Context {
	ctx, cancel := context.WithDeadline(context.Background(), time.Unix(1, 0))
	t.Cleanup(cancel)
	return ctx
}

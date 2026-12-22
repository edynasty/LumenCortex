package backend

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

// recordingIPC is an IPC endpoint that answers every unary call and records the methods it saw.
type recordingIPC struct {
	mu      sync.Mutex
	methods []string
}

func (s *recordingIPC) transport(t *testing.T) *hostclient.IPCTransport {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		method := hostapi.MethodHandshake
		if req.URL.Path != "/host/handshake" {
			method = req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:]
		}
		s.mu.Lock()
		s.methods = append(s.methods, method)
		s.mu.Unlock()
		result := json.RawMessage(`{}`)
		if method == hostapi.MethodHandshake {
			result, _ = json.Marshal(hostapi.HandshakeResponse{HostAPI: hostapi.APIVersion, Transport: hostapi.TransportDaemon, CommandNamespace: "gns_route"})
		}
		_ = json.NewEncoder(w).Encode(hostapi.IPCResponse{Result: result})
	}))
	t.Cleanup(server.Close)
	tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{Token: "route", DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", server.Listener.Addr().String())
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.Close)
	return tr
}

func (s *recordingIPC) seen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.methods...)
}

// NEON-W3S2-01: the blocking execution commands go over the execution transport and nothing else
// does, the handshake and the interrupts included; both the receipt and the plain call paths route.
func TestWorkspaceTransportRoutesOnlyBlockingExecution(t *testing.T) {
	var control, execution recordingIPC
	w := workspaceTransport{inner: control.transport(t), exec: execution.transport(t), view: hostapi.WorkspaceView{WorkspaceID: "ws"}}
	ctx := hostclient.WithCommand(t.Context(), hostapi.IPCCommandMeta{CommandNamespace: "gns_route", CommandID: "route-1"})
	if _, err := w.Call(ctx, hostapi.MethodHandshake, nil); err != nil {
		t.Fatal(err)
	}
	long := []string{hostapi.MethodEvalKernelExecute, hostapi.MethodNotebooksCellRun, hostapi.MethodNotebooksRun, hostapi.MethodExecutionRunShell}
	short := []string{hostapi.MethodEvalKernelInterrupt, hostapi.MethodNotebooksInterrupt, hostapi.MethodEvalKernelCreate, hostapi.MethodNotebooksGet, hostapi.MethodDaemonHealth}
	for i, method := range append(append([]string{}, long...), short...) {
		var err error
		if i%2 == 0 {
			_, _, err = w.CallWithReceipt(ctx, method, nil)
		} else {
			_, err = w.Call(ctx, method, nil)
		}
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}
	}
	if got := execution.seen(); strings.Join(got, ",") != strings.Join(long, ",") {
		t.Fatalf("execution transport carried %v, want %v", got, long)
	}
	if got := control.seen(); strings.Join(got, ",") != strings.Join(append([]string{hostapi.MethodHandshake}, short...), ",") {
		t.Fatalf("control transport carried %v", got)
	}
	for _, m := range long {
		if !longExecutionMethod(m) {
			t.Fatalf("%s is not a long execution method", m)
		}
	}
}

//go:build darwin || linux

package daemon

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestUnifiedIPCVersionStaysPinnedAcrossHandshakesAndCalls(t *testing.T) {
	h := newIPCTestHarness(t, nil)
	_, tok, err := h.clients.Register(RegisterOptions{PrincipalName: "unified", Grants: allIPCGrants(), WorkspaceScopes: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	var socket net.Conn
	post := func(route, header string, params any) (json.RawMessage, hostapi.Code) {
		t.Helper()
		p, err := json.Marshal(params)
		if err != nil {
			t.Fatal(err)
		}
		body, err := json.Marshal(hostapi.IPCRequest{Params: p})
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(http.MethodPost, "http://"+ExpectedIPCHost+route, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		if header != "" {
			req.Header.Set(hostapi.IPCHostAPIVersionHeader, header)
		}
		var used net.Conn
		req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) { used = info.Conn }}))
		res, err := h.httpCli.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		if socket != nil && used != socket {
			t.Fatal("request did not reuse the socket under test")
		}
		socket = used
		if res.StatusCode != http.StatusOK {
			var he hostapi.Error
			if err := json.Unmarshal(raw, &he); err != nil {
				t.Fatal(err)
			}
			return nil, he.Code
		}
		var env hostapi.IPCResponse
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatal(err)
		}
		return env.Result, ""
	}
	offer := func(ver string) hostapi.HandshakeRequest {
		return hostapi.HandshakeRequest{HostAPI: ver, ClientName: "unified"}
	}
	const handshake = "/host/handshake"
	const rpc = "/host/v1/rpc/"
	if _, code := post(handshake, "", offer("1.2")); code != "" {
		t.Fatalf("initial handshake: %s", code)
	}
	if _, code := post(handshake, "", offer("1.3")); code != hostapi.CodeVersionIncompatible {
		t.Fatalf("renegotiation: %s", code)
	}
	if _, code := post(rpc+hostapi.MethodAcknowledgeReceipt, "", struct{}{}); code != hostapi.CodeNotSupported {
		t.Fatalf("ACK on an old connection: %s", code)
	}
	if _, code := post(rpc+hostapi.MethodAcknowledgeReceipt, "1.3", struct{}{}); code != hostapi.CodeVersionIncompatible {
		t.Fatalf("header cannot change a pinned socket: %s", code)
	}
	if data, code := post(handshake, "1.2", offer("1.2")); code != "" {
		t.Fatalf("compatible repeat: %s", code)
	} else {
		var hs hostapi.HandshakeResponse
		if err := json.Unmarshal(data, &hs); err != nil || hs.HostAPI != "1.2" {
			t.Fatalf("compatible repeat negotiated %q: %v", hs.HostAPI, err)
		}
		for _, c := range hs.Capabilities {
			if hostapi.IsV13AddedCapability(c.Name) {
				t.Fatalf("leaked v1.3 capability on 1.2: %s", c.Name)
			}
		}
	}
}

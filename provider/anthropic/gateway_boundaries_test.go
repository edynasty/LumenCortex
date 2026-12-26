package anthropic

import (
	"context"
	"errors"
	"github.com/edynasty/LumenCortex/protocol"
	"io"
	"net/http"
	"strings"
	"testing"
)

type gatewaySender func(*http.Request) (*http.Response, error)

func (f gatewaySender) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type cancellingBody struct {
	io.Reader
	cancel context.CancelFunc
}

func (c cancellingBody) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	c.cancel()
	return n, err
}

func TestCanceledMessagesNeverReflectEcho(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		client, err := New(Config{Model: "m", BaseURL: "https://gateway.test/api?version=1", Headers: map[string]string{"session_id": "private-header"}, HTTPClient: &http.Client{Transport: gatewaySender(func(r *http.Request) (*http.Response, error) {
			if r.URL.RequestURI() != "/api/v1/messages?version=1" {
				t.Fatal("incorrect path or query")
			}
			var body io.Reader = strings.NewReader("private-header")
			if cancelled {
				body = cancellingBody{strings.NewReader("private-echo"), cancel}
			}
			return &http.Response{StatusCode: 400, Body: io.NopCloser(body), Header: http.Header{}}, nil
		})}})
		if err != nil {
			t.Fatal(err)
		}
		req := request()
		if cancelled {
			req.Echo = []protocol.Echo{{}}
		}
		_, err = client.Complete(ctx, req)
		cancel()
		if err == nil || strings.Contains(err.Error(), "private-") || errors.Is(err, context.Canceled) != cancelled {
			t.Fatalf("cancelled=%t: unsafe or unclassified failure", cancelled)
		}
	}
}
func TestToolUseNullStartDoesNotPrefixArgumentDeltas(t *testing.T) {
	events := sseEvents(`{"type":"message_start","message":{}}`, `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","name":"read","id":"c1","input":null}}`, `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"path\":\"a\"}"}}`, `{"type":"content_block_stop","index":0}`, `{"type":"message_delta","delta":{"stop_reason":"tool_use"}}`, `{"type":"message_stop"}`)
	client, err := New(Config{Model: "m", BaseURL: "https://gateway.test", HTTPClient: &http.Client{Transport: gatewaySender(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(events))}, nil
	})}})
	if err != nil {
		t.Fatal(err)
	}
	out, err := client.Complete(t.Context(), request())
	if err != nil || len(out.Message.ToolCalls) != 1 || string(out.Message.ToolCalls[0].Arguments) != `{"path":"a"}` {
		t.Fatalf("null placeholder affected tool input: %v", err)
	}
}

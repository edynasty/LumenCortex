package provider_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/provider"
)

func TestSessionAffinityOnTheWire(t *testing.T) {
	const chat = config.PackageOpenAICompatible
	const responses = config.PackageOpenAIResponses
	const messages = config.PackageAnthropicMessages
	for _, tc := range []struct {
		name, pkg, base, endpoint, path, policy string
		disable, override                       bool
		sticky, key, retention, markers         bool
	}{
		{"chat default", chat, "/v1/", "", "/v1/chat/completions", "", false, false, true, false, false, false},
		{"chat opt in", chat, "", "", "/chat/completions", "5m", false, false, true, true, false, false},
		{"chat retention", chat, "", "", "/chat/completions", "24h", false, true, true, true, true, false},
		{"chat off", chat, "", "", "/chat/completions", "off", false, false, false, false, false, false},
		{"native default", responses, "/gateway/", "", "/gateway/v1/responses", "", false, false, true, true, false, false},
		{"native v1", responses, "/api/v1///", "", "/api/v1/responses", "24h", false, false, true, true, true, false},
		{"native exact", responses, "/ignored", "/custom", "/custom", "5m", false, true, true, true, false, false},
		{"native off", responses, "", "", "/v1/responses", "off", false, false, false, false, false, false},
		{"native cost guard", responses, "", "", "/v1/responses", "24h", true, false, false, false, false, false},
		{"messages default", messages, "", "", "/v1/messages", "", false, false, true, false, false, true},
		{"messages explicit", messages, "", "", "/v1/messages", "1h", false, true, true, false, false, true},
		{"messages off", messages, "", "", "/v1/messages", "off", false, false, false, false, false, false},
		{"messages cost guard", messages, "", "", "/v1/messages", "5m", true, false, false, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := probeRequest()
			req.CacheAffinity = "test-affinity"
			req.DisablePromptCache = tc.disable
			req.Tools = []protocol.ToolSpec{{Name: "read_file", Description: "read", Parameters: map[string]any{"type": "object", "properties": map[string]any{"z": map[string]string{"type": "string"}, "a": map[string]string{"type": "number"}}}}}
			second := "session_id"
			if tc.pkg == messages {
				second = "X-Claude-Code-Session-Id"
			}
			wires := make(chan []byte, 2)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.path {
					t.Errorf("wrong endpoint %q", r.URL.Path)
				}
				for _, name := range []string{"X-Session-Id", second} {
					want := ""
					if tc.sticky {
						want = req.CacheAffinity
					}
					if tc.override {
						want = "explicit-" + strings.ToUpper(name)
					}
					if r.Header.Get(name) != want || len(r.Header.Values(name)) > 1 {
						t.Errorf("wrong or duplicate %s", name)
					}
				}
				raw, _ := io.ReadAll(r.Body)
				wires <- raw
				var body map[string]any
				if json.Unmarshal(raw, &body) != nil {
					t.Error("malformed request")
				}
				key, has := body["prompt_cache_key"].(string)
				ret, hasRet := body["prompt_cache_retention"].(string)
				if has != tc.key || has && (len(key) > 64 || key != "pc_"+req.CacheAffinity) || hasRet != tc.retention || hasRet && ret != "24h" || bytes.Contains(raw, []byte(`"cache_control"`)) != tc.markers {
					t.Error("unexpected cache policy")
				}
				w.Header().Set("Content-Type", "application/json")
				switch tc.pkg {
				case responses:
					fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}]}`)
				case messages:
					fmt.Fprint(w, `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn"}`)
				case chat:
					fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
				}
			}))
			defer srv.Close()
			model := config.ResolvedModel{Package: tc.pkg, ProviderID: "p", ModelID: "m", BaseURL: srv.URL + tc.base, PromptCache: tc.policy, Output: 1024}
			if tc.endpoint != "" {
				model.Endpoint = srv.URL + tc.endpoint
			}
			if tc.override {
				model.Headers = map[string]string{"x-SESSION-id": "explicit-X-SESSION-ID", strings.ToLower(second): "explicit-" + strings.ToUpper(second)}
			}
			c, err := provider.FromModel(model, provider.Options{DisableStreaming: true})
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				out, err := c.Complete(t.Context(), req)
				if err != nil || out.Message.Content != "ok" {
					t.Fatalf("completion: %v", err)
				}
			}
			if !bytes.Equal(<-wires, <-wires) {
				t.Fatal("identical request gave different wire bytes")
			}
		})
	}
}

func TestResponsesLookupAndEffort(t *testing.T) {
	list := listFrom(t, config.ResolvedProvider{Package: config.PackageOpenAIResponses, Headers: map[string]string{"session_id": "custom-session-private"}}, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"data":[{"id":%q},{"id":"safe"}]}`, r.Header.Get("session_id"))
	})
	if len(list.IDs) != 1 || list.IDs[0] != "safe" {
		t.Fatal("model list exposed a custom session header")
	}
	for _, base := range []string{"", "/v1", "/proxy/v1/", "/proxy/"} {
		p := config.ResolvedProvider{Package: config.PackageOpenAIResponses, BaseURL: base}
		list := listFrom(t, p, func(w http.ResponseWriter, r *http.Request) {
			want := "/v1/models"
			if strings.HasPrefix(base, "/proxy") {
				want = "/proxy" + want
			}
			if r.URL.Path != want || r.Header.Get("Authorization") != "Bearer "+listKey {
				t.Errorf("list request %s", r.URL.Path)
			}
			fmt.Fprint(w, `{"data":[{"id":"native"}]}`)
		})
		if len(list.IDs) != 1 || list.IDs[0] != "native" {
			t.Fatalf("lookup: %+v", list)
		}
	}
	for _, format := range []string{"", config.ReasoningObject, config.ReasoningEffortField} {
		m := config.ResolvedModel{Package: config.PackageOpenAIResponses, ModelID: "m", BaseURL: "https://example.invalid", Efforts: config.EffortLevels(), ReasoningFormat: format}
		c, err := provider.FromModel(m, provider.Options{})
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range m.Efforts {
			k := provider.EffortEncoding(m, e)
			if !config.ValidEffortEncoding(e, k) || k != c.(protocol.EffortEncoder).EffortEncoding(string(e)) {
				t.Errorf("%q %q picker=%q", format, e, k)
			}
		}
	}
}

func TestPrivateEchoAndEndpointStayOutOfErrors(t *testing.T) {
	const sentinel = "wire-private-echo"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":{"message":"`+sentinel+`"}}`)
	}))
	defer server.Close()
	for _, pkg := range []string{config.PackageAnthropicMessages, config.PackageOpenAICompatible, config.PackageOpenAIResponses} {
		c, err := provider.FromModel(config.ResolvedModel{ModelID: "m", Package: pkg, BaseURL: server.URL}, provider.Options{})
		if err != nil {
			t.Fatal(err)
		}
		req := probeRequest()
		req.Echo = []protocol.Echo{protocol.NewEcho("private", []byte(sentinel), 1)}
		_, err = c.Complete(t.Context(), req)
		var pe *protocol.ProviderError
		if !errors.As(err, &pe) || pe.Status != 400 || strings.Contains(err.Error(), sentinel) {
			t.Fatalf("%s leaked a private diagnostic or lost its classification", pkg)
		}
	}
	server.Close()
	c, err := provider.FromModel(config.ResolvedModel{ModelID: "m", Endpoint: server.URL + "/v1?api-key=" + sentinel}, provider.Options{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Complete(t.Context(), probeRequest())
	if err == nil || strings.Contains(err.Error(), sentinel) {
		t.Fatal("gateway URL reached transport error")
	}
}

func TestProvidersProtectEndpointAndClassifyMissingConfiguration(t *testing.T) {
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer other.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	for _, pkg := range []string{config.PackageAnthropicMessages, config.PackageOpenAICompatible, config.PackageOpenAIResponses} {
		m := config.ResolvedModel{ModelID: "m", Package: pkg, Headers: map[string]string{"session_id": "custom-guarded-identifier", "X-Sensitive": "do-not-forward"}}
		if _, err := provider.FromModel(m, provider.Options{}); !errors.Is(err, config.ErrInvalidConfig) {
			t.Errorf("%s: missing endpoint not a config error: %v", pkg, err)
		}
		m.BaseURL = redirect.URL
		injected := &http.Client{Timeout: time.Second}
		c, err := provider.FromModel(m, provider.Options{HTTPClient: injected})
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Complete(t.Context(), probeRequest())
		var failed *protocol.ProviderError
		if !errors.As(err, &failed) || failed.Status != 307 || injected.CheckRedirect != nil {
			t.Errorf("%s followed redirect or mutated shared client", pkg)
		}
	}
	if hits.Load() != 0 {
		t.Fatal("credential-bearing body crossed origins")
	}
}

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

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/provider"
)

func TestServiceTierIsNotPartOfSerializedProviderRequests(t *testing.T) {
	req := requestForProbe()
	req.ServiceTier = "priority"
	raw, err := json.Marshal(req)
	if err != nil || bytes.Contains(raw, []byte("priority")) {
		t.Fatalf("attempt-only tier persisted: %s (%v)", raw, err)
	}
	var decoded protocol.ProviderRequest
	if err := json.Unmarshal([]byte(`{"serviceTier":"priority"}`), &decoded); err != nil || decoded.ServiceTier != "" {
		t.Fatalf("serialized request controlled tier: %q (%v)", decoded.ServiceTier, err)
	}
}

func TestServiceTierWireAndUsage(t *testing.T) {
	const fast = "fast-mode-2026-02-01"
	for _, pkg := range []string{config.PackageOpenAICompatible, config.PackageOpenAIResponses, config.PackageAnthropicMessages} {
		t.Run(pkg, func(t *testing.T) {
			type attempt struct {
				header http.Header
				body   []byte
			}
			wires := make(chan attempt, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				wires <- attempt{r.Header, raw}
				w.Header().Set("Content-Type", "application/json")
				switch pkg {
				case config.PackageOpenAICompatible:
					fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":1,"total_tokens":11,"prompt_tokens_details":{"cached_tokens":8}}}`)
				case config.PackageOpenAIResponses:
					fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":10,"output_tokens":1,"total_tokens":11,"input_tokens_details":{"cached_tokens":8}}}`)
				case config.PackageAnthropicMessages:
					fmt.Fprint(w, `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":2,"cache_read_input_tokens":8,"cache_creation_input_tokens":0,"output_tokens":1}}`)
				}
			}))
			defer server.Close()
			model := config.ResolvedModel{Package: pkg, ModelID: "m", BaseURL: server.URL, PromptCache: "24h", ServiceTier: "priority"}
			model.Headers = map[string]string{"X-Custom": "keep"}
			if pkg == config.PackageAnthropicMessages {
				model.PromptCache = "1h"
				model.Headers["aNTHROPIC-bETA"] = "first, " + fast + ",second," + fast
			}
			client, err := provider.FromModel(model, provider.Options{DisableStreaming: true})
			if err != nil {
				t.Fatal(err)
			}
			for _, tier := range []string{"priority", "none", "", "auto", "default", "scale", "ultrafast", "flex"} {
				req := requestForProbe()
				req.ServiceTier, req.CacheAffinity = tier, "affinity"
				out, err := client.Complete(t.Context(), req)
				if err != nil || out.Usage.TotalTokens != 11 || out.Usage.InputUsage == nil || out.Usage.InputUsage.Read.Tokens != 8 {
					t.Fatalf("tier %q: usage=%+v err=%v", tier, out.Usage, err)
				}
				wire := <-wires
				var body map[string]any
				if json.Unmarshal(wire.body, &body) != nil || wire.header.Get("X-Custom") != "keep" {
					t.Fatal("malformed request or custom header lost")
				}
				tierValue, hasTier := body["service_tier"]
				speed, hasSpeed := body["speed"]
				if pkg == config.PackageAnthropicMessages {
					beta := "first,second"
					if tier == "priority" {
						beta += "," + fast
					}
					if hasTier || hasSpeed != (tier == "priority") || hasSpeed && speed != "fast" ||
						strings.Join(wire.header.Values("anthropic-beta"), ",") != beta || !bytes.Contains(wire.body, []byte(`"cache_control"`)) {
						t.Fatalf("tier %q: headers=%v body=%s", tier, wire.header, wire.body)
					}
				} else if hasSpeed || hasTier != (tier != "" && tier != "none") || hasTier && tierValue != tier ||
					body["prompt_cache_key"] != "pc_affinity" || body["prompt_cache_retention"] != "24h" {
					t.Fatalf("tier %q: body=%s", tier, wire.body)
				}
			}
		})
	}
}

func TestServiceTierRejectionRequiresSentOptionAndExplicitHTTP400(t *testing.T) {
	const chat, responses, messages = config.PackageOpenAICompatible, config.PackageOpenAIResponses, config.PackageAnthropicMessages
	const refused = protocol.ReasonServiceTierUnsupported
	for _, tc := range []struct {
		pkg, tier, body string
		status          int
		want            protocol.Reason
	}{
		{chat, "priority", `{"error":{"param":"service_tier","code":"unsupported_parameter"}}`, 400, refused},
		{chat, "priority", `{"error":{"param":"service_tier","message":"Unknown field: service_tier"}}`, 400, refused},
		{chat, "priority", `{"error":{"param":"service_tier","message":"Unknown field"}}`, 400, refused},
		{chat, "priority", `{"error":{"param":"service_tier","message":"Invalid value: 'priority'. Supported values are 'default' and 'auto'."}}`, 400, refused},
		{responses, "flex", `service_tier=flex is not supported`, 400, refused},
		{responses, "flex", `service_tier is not supported`, 400, refused},
		{responses, "priority", `service_tier=flex is not supported`, 400, ""},
		{messages, "priority", `speed: 'standard' is not supported`, 400, ""},
		{chat, "priority", `{"error":{"type":"unsupported_parameter","param":"service_tier"}}`, 400, refused},
		{chat, "priority", `{"error":{"code":400,"message":"The 'service_tier' parameter is not supported with this model."}}`, 400, refused},
		{responses, "flex", `{"error":{"message":"Unsupported value: 'service_tier' does not support 'flex' with this model."}}`, 400, refused},
		{responses, "priority", `{"error":{"message":"Unsupported value: 'service_tier' does not support 'flex' with this model."}}`, 400, ""},
		{chat, "priority", `{"error":{"param":"service_tier","message":"'priority' is not supported for this model."}}`, 400, refused},
		{chat, "priority", `{"error":{"param":"service_tier","message":"'flex' is not supported for this model.","code":"unsupported_value"}}`, 400, ""},
		{chat, "priority", `{"detail":"Unrecognized request argument supplied: service_tier"}`, 400, refused},
		{chat, "priority", `{"detail":[{"loc":["body","service_tier"],"type":"literal_error"}]}`, 400, refused},
		{responses, "priority", `service_tier: extra fields not permitted`, 400, refused},
		{responses, "priority", `{"error":{"param":"service_tier","message":"Unknown field: prompt_cache_key"}}`, 400, ""},
		{messages, "priority", `{"error":{"param":"speed","message":"Unknown field: speed"}}`, 400, refused},
		{messages, "priority", `{"error":{"message":"speed: fast is not supported for this model"}}`, 400, refused},
		{messages, "priority", `{"error":{"message":"speed: Input should be 'standard'"}}`, 400, refused},
		{messages, "priority", `{"error":{"message":"Fast mode is not enabled for this organization."}}`, 400, refused},
		{messages, "priority", `{"error":{"message":"Unexpected value(s) 'fast-mode-2026-02-01' for the anthropic-beta header"}}`, 400, refused},
		{messages, "priority", `anthropic-beta: invalid beta flag: fast-mode-2026-02-01`, 400, refused},
		{messages, "priority", `anthropic-beta: fast-mode-2026-02-01 is not a valid beta`, 400, refused},
		{responses, "flex", `{"error":{"message":"Unsupported parameter: 'service_tier' is not supported with this model."}}`, 400, refused},
		{chat, "auto", `{"detail":[{"loc":["body","service_tier"],"type":"extra_forbidden"}]}`, 400, refused},
		{messages, "priority", `{"error":{"type":"invalid_request_error","message":"speed: Extra inputs are not permitted"}}`, 400, refused},
		{messages, "priority", `{"error":{"param":"anthropic-beta","message":"Unsupported beta flag: fast-mode-2026-02-01"}}`, 400, refused},
		{messages, "priority", `fast-mode-2026-02-01 is not supported`, 400, refused},
		{messages, "priority", "Unexpected value(s) for the `anthropic-beta` header: 'fast-mode-2026-02-01'", 400, refused},
		{messages, "priority", `{"error":{"type":"invalid_request_error","message":"cache_control: Extra inputs are not permitted"}}`, 400, protocol.ReasonCacheUnsupported},
		{responses, "priority", `{"error":{"param":"prompt_cache_key","code":"unknown_parameter"}}`, 400, protocol.ReasonCacheUnsupported},
		{messages, "none", `Unknown parameter: speed`, 400, ""},
		{chat, "", `Unknown parameter: service_tier`, 400, ""},
		{responses, "none", `Unknown parameter: service_tier`, 400, ""},
		{chat, "priority", `Unknown parameter: service_tier_id`, 400, ""},
		{chat, "priority", `{"error":{"message":"invalid prompt: Unknown parameter: service_tier"}}`, 400, ""},
		{chat, "priority", `{"error":{"param":"service_tier","message":"invalid prompt: Unknown parameter: service_tier"}}`, 400, ""},
		{chat, "priority", `{"error":{"param":"service_tier","message":"Unknown parameter: max_tokens"}}`, 400, ""},
		{chat, "priority", `{"detail":[{"loc":["body","tools",0,"service_tier"],"type":"literal_error"}]}`, 400, ""},
		{messages, "priority", `{"error":{"param":"anthropic-beta","message":"Invalid beta flag: another-beta"}}`, 400, ""},
		{messages, "priority", `anthropic-beta: unexpected value(s) fast-mode-2026-02-01-other`, 400, ""},
		{messages, "priority", `input_schema.speed: Extra inputs are not permitted`, 400, ""},
		{messages, "priority", `Fast mode is enabled but this tool is not supported`, 400, ""},
		{messages, "none", `Fast mode is not enabled for this organization`, 400, ""},
		{messages, "priority", `Unsupported parameter: service_tier`, 400, ""},
		{messages, "priority", `Unsupported beta: fast-mode-2026-02-01-other`, 400, ""},
		{messages, "priority", `Unsupported parameter: anthropic-beta`, 400, ""},
		{chat, "priority", `Unknown parameter: speed`, 400, ""},
		{chat, "priority", `Unknown parameter: service_tier`, 401, ""},
		{messages, "priority", `Unknown parameter: speed`, 422, ""},
	} {
		var attempts atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			attempts.Add(1)
			if tc.pkg == messages && tc.tier == "priority" && r.Header.Get("anthropic-beta") != "fast-mode-2026-02-01" {
				t.Error("fast-mode beta missing")
			}
			w.WriteHeader(tc.status)
			fmt.Fprint(w, tc.body)
		}))
		client, err := provider.FromModel(config.ResolvedModel{Package: tc.pkg, ModelID: "m", BaseURL: server.URL}, provider.Options{})
		if err != nil {
			server.Close()
			t.Fatal(err)
		}
		req := requestForProbe()
		req.ServiceTier, req.CacheAffinity = tc.tier, "affinity"
		_, err = client.Complete(t.Context(), req)
		server.Close()
		var pe *protocol.ProviderError
		if attempts.Load() != 1 || !errors.As(err, &pe) || pe.Status != tc.status || pe.Reason != tc.want || pe.PreSend ||
			tc.status == 400 && pe.Class != protocol.ClassBadRequest {
			t.Fatalf("%s %q: attempts=%d err=%v; want status=%d reason=%q", tc.pkg, tc.body, attempts.Load(), err, tc.status, tc.want)
		}
	}
}

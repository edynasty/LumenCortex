package exp002r

// Provider preflight (OPUS-FINAL-PREFLIGHT-01 / SANDBOX-04): a standalone,
// locked-by-default entry that can send at most two serial, non-streaming,
// thinking-disabled Chat Completions requests whose bytes are frozen and bound
// to an Owner authorization record. It is NOT the Stage 1 live runner: it
// shares no network path with AdmissionProxy/NewAdmissionProxy and proves
// nothing about a supplier billing upper bound.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	PreflightConfigSchema        = "exp002r-provider-preflight-config-v1"
	PreflightAuthorizationSchema = "exp002r-provider-preflight-authorization-v2"
	PreflightEvidenceSchema      = "exp002r-provider-preflight-evidence-v2"
	preflightTemplateSchema      = "exp002r-provider-preflight-template-v1"

	PreflightMaxOutputTokens     = 256
	preflightRequests            = 2
	preflightMaxTimeoutSeconds   = 120
	preflightMaxAuthorizationAge = 7 * 24 * time.Hour

	// RouteIdentityHeaderEquals requires an exact response header value on both
	// responses. RouteIdentityDeclaredUnavailable is an explicit Owner statement
	// that the route exposes no identity header; evidence then records
	// route_identity_verified=false.
	RouteIdentityHeaderEquals        = "header_equals"
	RouteIdentityDeclaredUnavailable = "declared_unavailable"

	PreflightVerdictPass    = "PASS"
	PreflightVerdictStopped = "STOPPED"
	preflightCheckOK        = "OK"
	preflightTool           = "read_file"
	preflightRedacted       = "[REDACTED_API_KEY]"
)

// Frozen synthetic, non-sensitive request template. No task data, user files,
// historical sessions or hidden reasoning are involved.
const (
	preflightSystemPrompt = "EXP-002-R provider preflight. This is a synthetic, non-sensitive protocol check with no task data."
	preflightUserPrompt   = "Call the read_file tool exactly once with path \"PREFLIGHT.txt\". Do not reply with text."
	preflightToolResult   = "PREFLIGHT.txt: synthetic non-sensitive fixture line for protocol validation. Reply with the single word DONE."
	preflightRequest2Rule = "request2 = request1 with messages extended by exactly: response1 assistant (public content and tool_calls verbatim) " +
		"followed by one tool message {tool_call_id = the single response1 call id, name = read_file, content = tool_result}; every other field byte-identical"
)

var (
	ErrPreflightConfigInvalid          = errors.New("PREFLIGHT_CONFIG_INVALID")
	ErrPreflightLocked                 = errors.New("PREFLIGHT_LOCKED_NO_OWNER_AUTHORIZATION")
	ErrPreflightAuthorizationMismatch  = errors.New("PREFLIGHT_AUTHORIZATION_MISMATCH")
	ErrPreflightCredentialUnavailable  = errors.New("PREFLIGHT_CREDENTIAL_UNAVAILABLE")
	ErrPreflightRequestBytesRefused    = errors.New("PREFLIGHT_REQUEST_BYTES_REFUSED")
	ErrPreflightStopped                = errors.New("PREFLIGHT_STOPPED")
	ErrPreflightEvidenceInvalid        = errors.New("PREFLIGHT_EVIDENCE_INVALID")
	ErrPreflightEvidenceCredentialLeak = errors.New("PREFLIGHT_EVIDENCE_WOULD_CONTAIN_CREDENTIAL")

	preflightEnvNamePattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
	preflightAuthIDPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	preflightSHAPattern     = regexp.MustCompile(`^[0-9a-f]{64}$`)

	// Message-level hidden reasoning names; kept in sync with
	// openAIResponseMessage.hasHiddenFields (TestPreflightHiddenFieldNamesMatchParser).
	preflightHiddenFieldNames = []string{"reasoning_content", "reasoning", "reasoning_details", "thinking",
		"redacted_thinking", "chain_of_thought", "analysis", "scratchpad", "internal_notes"}
	preflightForbiddenHeaders = []string{"Authorization", "Proxy-Authorization", "Cookie", "Set-Cookie", "Www-Authenticate", "Proxy-Authenticate"}
)

// PreflightRouteIdentity is the explicit route-identity rule.
type PreflightRouteIdentity struct {
	Mode     string `json:"mode"`
	Header   string `json:"header"`
	Expected string `json:"expected"`
}

// ProviderPreflightConfig is the single, independent preflight configuration.
// It shares no defaults with Stage1ModelConfig: every field must be present in
// the file and is validated explicitly (zero values are never filled in).
type ProviderPreflightConfig struct {
	SchemaVersion           string                 `json:"schema_version"`
	Endpoint                string                 `json:"endpoint"`
	Model                   string                 `json:"model"`
	APIKeyEnv               string                 `json:"api_key_env"`
	MaxRequests             int                    `json:"max_requests"`
	Concurrency             int                    `json:"concurrency"`
	Stream                  bool                   `json:"stream"`
	Temperature             float64                `json:"temperature"`
	Thinking                string                 `json:"thinking"`
	MaxTokens               int                    `json:"max_tokens"`
	Request1MaxInputBytes   int                    `json:"request1_max_input_bytes"`
	Request2MaxInputBytes   int                    `json:"request2_max_input_bytes"`
	MaxResponseBytes        int                    `json:"max_response_bytes"`
	TimeoutSeconds          int                    `json:"timeout_seconds"`
	MaxRetries              int                    `json:"max_retries"`
	Fallback                string                 `json:"fallback"`
	Recovery                string                 `json:"recovery"`
	RouteIdentity           PreflightRouteIdentity `json:"route_identity"`
	EvidenceResponseHeaders []string               `json:"evidence_response_headers"`
	Request1SHA256          string                 `json:"request1_sha256"`
	TemplateSHA256          string                 `json:"template_sha256"`
}

var preflightConfigKeys = []string{"schema_version", "endpoint", "model", "api_key_env", "max_requests", "concurrency",
	"stream", "temperature", "thinking", "max_tokens", "request1_max_input_bytes", "request2_max_input_bytes",
	"max_response_bytes", "timeout_seconds", "max_retries", "fallback", "recovery", "route_identity",
	"evidence_response_headers", "request1_sha256", "template_sha256"}

// ProviderPreflightAuthorization is the Owner authorization record. It is an
// auditable, exact-match record (not a cryptographic signature): the run is
// refused unless every field equals the frozen config and plan.
type ProviderPreflightAuthorization struct {
	SchemaVersion   string           `json:"schema_version"`
	AuthorizationID string           `json:"authorization_id"`
	Endpoint        string           `json:"endpoint"`
	Model           string           `json:"model"`
	ConfigSHA256    string           `json:"config_sha256"`
	Request1SHA256  string           `json:"request1_sha256"`
	TemplateSHA256  string           `json:"template_sha256"`
	MaxRequests     int              `json:"max_requests"`
	MaxTokens       int              `json:"max_tokens"`
	IssuedAt        string           `json:"issued_at"`
	ExpiresAt       string           `json:"expires_at"`
	Signer          string           `json:"signer"`
	Binding         PreflightBinding `json:"binding"`
}

var preflightAuthorizationKeys = []string{"schema_version", "authorization_id", "endpoint", "model", "config_sha256",
	"request1_sha256", "template_sha256", "max_requests", "max_tokens", "issued_at", "expires_at", "signer", "binding"}

// ProviderPreflightFrozen is the offline-computable identity of a config.
type ProviderPreflightFrozen struct {
	ConfigSHA256   string `json:"config_sha256"`
	Request1SHA256 string `json:"request1_sha256"`
	Request1Bytes  int    `json:"request1_bytes"`
	TemplateSHA256 string `json:"template_sha256"`
	PinsMatch      bool   `json:"pins_match"`
	Request1Body   []byte `json:"-"`
}

// PreflightStrippedField records only the name and size of a removed hidden field.
type PreflightStrippedField struct {
	Name  string `json:"name"`
	Bytes int    `json:"bytes"`
}

// PreflightRequestEvidence is one request record. It never holds the API key,
// request headers, or hidden reasoning content.
type PreflightRequestEvidence struct {
	Index                 int                      `json:"index"`
	RequestSHA256         string                   `json:"request_sha256"`
	RequestBytes          int                      `json:"request_bytes"`
	RequestBody           string                   `json:"request_body"`
	SentAt                string                   `json:"sent_at"`
	LatencyMillis         int64                    `json:"latency_ms"`
	TransportError        string                   `json:"transport_error"`
	HTTPStatus            int                      `json:"http_status"`
	ResponseHeaders       map[string]string        `json:"response_headers"`
	ResponseBodySHA256    string                   `json:"response_body_sha256"`
	ResponseBody          string                   `json:"response_body"`
	ResponseBodyTruncated bool                     `json:"response_body_truncated"`
	CredentialRedacted    bool                     `json:"credential_redacted"`
	StrippedHiddenFields  []PreflightStrippedField `json:"stripped_hidden_fields"`
	ResponseModel         string                   `json:"response_model"`
	FinishReason          string                   `json:"finish_reason"`
	ToolCallCount         int                      `json:"tool_call_count"`
	Usage                 *ProviderUsage           `json:"usage"`
	UsageKeys             []string                 `json:"usage_keys"`
	AccountingStatus      string                   `json:"accounting_status"`
	ReservedCostPicos     int64                    `json:"reserved_cost_picos"`
	LockedCostPicos       int64                    `json:"locked_cost_picos"`
	Check                 string                   `json:"check"`
}

// ProviderPreflightEvidence is the complete run record.
type ProviderPreflightEvidence struct {
	SchemaVersion         string                     `json:"schema_version"`
	AuthorizationID       string                     `json:"authorization_id"`
	Endpoint              string                     `json:"endpoint"`
	Model                 string                     `json:"model"`
	ConfigSHA256          string                     `json:"config_sha256"`
	Request1SHA256        string                     `json:"request1_sha256"`
	TemplateSHA256        string                     `json:"template_sha256"`
	StartedAt             string                     `json:"started_at"`
	FinishedAt            string                     `json:"finished_at"`
	Requests              []PreflightRequestEvidence `json:"requests"`
	Verdict               string                     `json:"verdict"`
	StopReason            string                     `json:"stop_reason"`
	StopAfterRequest      int                        `json:"stop_after_request"`
	RouteIdentityVerified bool                       `json:"route_identity_verified"`
	Binding               PreflightBinding           `json:"binding"`
}

type preflightPlan struct {
	cfg         ProviderPreflightConfig
	frozen      ProviderPreflightFrozen
	model       ModelConfig
	history     []ObservableMessage
	routeHeader string
}

type preflightEnv struct {
	now       func() time.Time
	getenv    func(string) string
	rootCAs   *x509.CertPool
	admission *preflightAdmission
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// decodeExactObject requires exactly the listed keys (no duplicates, no
// case collisions, no nulls, no unknown fields) before decoding.
func decodeExactObject(raw []byte, keys []string, v any) error {
	obj, err := parseObject(raw)
	if err != nil {
		return err
	}
	if len(obj) != len(keys) {
		return fmt.Errorf("want exactly the fields %v", keys)
	}
	for _, k := range keys {
		value, ok := obj[k]
		if !ok {
			return fmt.Errorf("missing field %q", k)
		}
		if string(value) == "null" {
			return fmt.Errorf("field %q is null", k)
		}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// LoadProviderPreflightConfig strictly decodes a config file.
func LoadProviderPreflightConfig(raw []byte) (ProviderPreflightConfig, error) {
	var cfg ProviderPreflightConfig
	if err := decodeExactObject(raw, preflightConfigKeys, &cfg); err != nil {
		return ProviderPreflightConfig{}, fmt.Errorf("%w: %v", ErrPreflightConfigInvalid, err)
	}
	obj, _ := parseObject(raw)
	var route PreflightRouteIdentity
	if err := decodeExactObject(obj["route_identity"], []string{"mode", "header", "expected"}, &route); err != nil {
		return ProviderPreflightConfig{}, fmt.Errorf("%w: route_identity: %v", ErrPreflightConfigInvalid, err)
	}
	return cfg, nil
}

// LoadProviderPreflightAuthorization strictly decodes an authorization record.
func LoadProviderPreflightAuthorization(raw []byte) (ProviderPreflightAuthorization, error) {
	var a ProviderPreflightAuthorization
	if err := decodeExactObject(raw, preflightAuthorizationKeys, &a); err != nil {
		return ProviderPreflightAuthorization{}, fmt.Errorf("%w: %v", ErrPreflightAuthorizationMismatch, err)
	}
	obj, _ := parseObject(raw)
	if err := decodeExactObject(obj["binding"], preflightBindingKeys, &a.Binding); err != nil || !validPreflightBinding(a.Binding) {
		return ProviderPreflightAuthorization{}, fmt.Errorf("%w: invalid execution binding", ErrPreflightAuthorizationMismatch)
	}
	return a, nil
}

func validatePreflightEndpoint(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.String() != raw || u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		u.ForceQuery || u.Host == "" || u.Path != mockChatRoute {
		return errors.New("endpoint must be an exact scheme://host[:port]/v1/chat/completions URL without credentials, query or fragment")
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		if ip := net.ParseIP(u.Hostname()); ip != nil && ip.IsLoopback() {
			return nil
		}
		return errors.New("non-loopback endpoints require https (plain http only for a numeric loopback address)")
	default:
		return errors.New("endpoint scheme must be https (or http on numeric loopback)")
	}
}

func (cfg ProviderPreflightConfig) validate() error {
	fail := func(format string, a ...any) error {
		return fmt.Errorf("%w: "+format, append([]any{ErrPreflightConfigInvalid}, a...)...)
	}
	switch {
	case cfg.SchemaVersion != PreflightConfigSchema:
		return fail("schema_version must be %q", PreflightConfigSchema)
	case cfg.Model != FixedModelID:
		return fail("model must be %q", FixedModelID)
	case !preflightEnvNamePattern.MatchString(cfg.APIKeyEnv):
		return fail("api_key_env must name an environment variable ([A-Z][A-Z0-9_]*)")
	case cfg.MaxRequests != preflightRequests:
		return fail("max_requests must be exactly %d", preflightRequests)
	case cfg.Concurrency != 1:
		return fail("concurrency must be 1 (serial)")
	case cfg.Stream:
		return fail("stream must be false")
	case cfg.Temperature != 0:
		return fail("temperature must be 0")
	case cfg.Thinking != ThinkingDisabled:
		return fail("thinking must be %q", ThinkingDisabled)
	case cfg.MaxTokens < 1 || cfg.MaxTokens > PreflightMaxOutputTokens:
		return fail("max_tokens must be in [1,%d]", PreflightMaxOutputTokens)
	case cfg.Request1MaxInputBytes < 1 || cfg.Request1MaxInputBytes > MaxBodyBytes:
		return fail("request1_max_input_bytes must be in [1,%d]", MaxBodyBytes)
	case cfg.Request2MaxInputBytes < 1 || cfg.Request2MaxInputBytes > MaxBodyBytes:
		return fail("request2_max_input_bytes must be in [1,%d]", MaxBodyBytes)
	case cfg.MaxResponseBytes < 1 || cfg.MaxResponseBytes > MaxBodyBytes:
		return fail("max_response_bytes must be in [1,%d]", MaxBodyBytes)
	case cfg.TimeoutSeconds < 1 || cfg.TimeoutSeconds > preflightMaxTimeoutSeconds:
		return fail("timeout_seconds must be in [1,%d]", preflightMaxTimeoutSeconds)
	case cfg.MaxRetries != 0:
		return fail("max_retries must be 0")
	case cfg.Fallback != "none":
		return fail(`fallback must be "none"`)
	case cfg.Recovery != "none":
		return fail(`recovery must be "none"`)
	case cfg.EvidenceResponseHeaders == nil:
		return fail("evidence_response_headers must be an explicit list")
	case !preflightSHAPattern.MatchString(cfg.Request1SHA256) || !preflightSHAPattern.MatchString(cfg.TemplateSHA256):
		return fail("request1_sha256 and template_sha256 must be lowercase hex SHA-256")
	}
	if err := validatePreflightEndpoint(cfg.Endpoint); err != nil {
		return fail("%v", err)
	}
	headers := slices.Clone(cfg.EvidenceResponseHeaders)
	switch cfg.RouteIdentity.Mode {
	case RouteIdentityHeaderEquals:
		if cfg.RouteIdentity.Header == "" || cfg.RouteIdentity.Expected == "" {
			return fail("route_identity header_equals needs header and expected")
		}
		headers = append(headers, cfg.RouteIdentity.Header)
	case RouteIdentityDeclaredUnavailable:
		if cfg.RouteIdentity.Header != "" || cfg.RouteIdentity.Expected != "" {
			return fail("route_identity declared_unavailable must have empty header and expected")
		}
	default:
		return fail("route_identity.mode must be %q or %q", RouteIdentityHeaderEquals, RouteIdentityDeclaredUnavailable)
	}
	seen := map[string]bool{}
	for _, h := range cfg.EvidenceResponseHeaders {
		if seen[h] {
			return fail("duplicate evidence header %q", h)
		}
		seen[h] = true
	}
	for _, h := range headers {
		if h == "" || http.CanonicalHeaderKey(h) != h || slices.Contains(preflightForbiddenHeaders, h) {
			return fail("header %q must be canonical and not credential-bearing", h)
		}
	}
	return nil
}

func preflightHistory() []ObservableMessage {
	return []ObservableMessage{
		{Seq: 1, Role: "system", Content: preflightSystemPrompt},
		{Seq: 2, Role: "user", Content: preflightUserPrompt},
	}
}

// preflightWire builds the exact upstream bytes with the Stage 1 projection
// (BuildOpenAIChatRequest) and the AdmissionProxy canonical form (sorted keys,
// meter request allowlist), so the preflight exercises the runner's wire shape.
func preflightWire(model ModelConfig, history []ObservableMessage) ([]byte, error) {
	payload, err := BuildOpenAIChatRequest(model, history, []string{preflightTool})
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	canonical, _, err := MeterContract{Version: fixtureMeter, Model: model.Model}.request(raw)
	return canonical, err
}

func preflightTemplateSHA(request1SHA string) string {
	b, _ := json.Marshal(struct {
		Schema         string `json:"schema"`
		Request1SHA256 string `json:"request1_sha256"`
		ToolName       string `json:"tool_name"`
		ToolResult     string `json:"tool_result"`
		Request2Rule   string `json:"request2_rule"`
	}{preflightTemplateSchema, request1SHA, preflightTool, preflightToolResult, preflightRequest2Rule})
	return sha256Hex(b)
}

// ComputeProviderPreflightFrozen validates a config (except the pinned hashes)
// and returns the exact request-1 bytes and identities. Offline; no network.
func ComputeProviderPreflightFrozen(cfg ProviderPreflightConfig) (ProviderPreflightFrozen, error) {
	if err := cfg.validate(); err != nil {
		return ProviderPreflightFrozen{}, err
	}
	model := ModelConfig{Model: cfg.Model, Temperature: cfg.Temperature, Thinking: cfg.Thinking, MaxOutputTokens: cfg.MaxTokens}
	body, err := preflightWire(model, preflightHistory())
	if err != nil {
		return ProviderPreflightFrozen{}, fmt.Errorf("%w: %v", ErrPreflightRequestBytesRefused, err)
	}
	if len(body) > cfg.Request1MaxInputBytes {
		return ProviderPreflightFrozen{}, fmt.Errorf("%w: request 1 is %d bytes, cap %d", ErrPreflightRequestBytesRefused, len(body), cfg.Request1MaxInputBytes)
	}
	f := ProviderPreflightFrozen{Request1SHA256: sha256Hex(body), Request1Bytes: len(body), Request1Body: body}
	f.TemplateSHA256 = preflightTemplateSHA(f.Request1SHA256)
	f.PinsMatch = f.Request1SHA256 == cfg.Request1SHA256 && f.TemplateSHA256 == cfg.TemplateSHA256
	pinned := cfg
	pinned.Request1SHA256, pinned.TemplateSHA256 = f.Request1SHA256, f.TemplateSHA256
	cb, err := json.Marshal(pinned)
	if err != nil {
		return ProviderPreflightFrozen{}, err
	}
	f.ConfigSHA256 = sha256Hex(cb)
	return f, nil
}

func newPreflightPlan(cfg ProviderPreflightConfig) (*preflightPlan, error) {
	f, err := ComputeProviderPreflightFrozen(cfg)
	if err != nil {
		return nil, err
	}
	if !f.PinsMatch {
		return nil, fmt.Errorf("%w: frozen request bytes drifted from the config pins (request1 %s, template %s)",
			ErrPreflightRequestBytesRefused, f.Request1SHA256, f.TemplateSHA256)
	}
	p := &preflightPlan{cfg: cfg, frozen: f, history: preflightHistory(),
		model: ModelConfig{Model: cfg.Model, Temperature: cfg.Temperature, Thinking: cfg.Thinking, MaxOutputTokens: cfg.MaxTokens}}
	if cfg.RouteIdentity.Mode == RouteIdentityHeaderEquals {
		p.routeHeader = cfg.RouteIdentity.Header
	}
	return p, nil
}

func (a ProviderPreflightAuthorization) check(p *preflightPlan, now time.Time) error {
	issued, err1 := time.Parse(time.RFC3339, a.IssuedAt)
	expires, err2 := time.Parse(time.RFC3339, a.ExpiresAt)
	mismatch := func(what string) error { return fmt.Errorf("%w: %s", ErrPreflightAuthorizationMismatch, what) }
	switch {
	case a.SchemaVersion != PreflightAuthorizationSchema:
		return mismatch("schema_version")
	case !preflightAuthIDPattern.MatchString(a.AuthorizationID):
		return mismatch("authorization_id")
	case strings.TrimSpace(a.Signer) == "":
		return mismatch("signer")
	case a.Endpoint != p.cfg.Endpoint:
		return mismatch("endpoint")
	case a.Model != p.cfg.Model:
		return mismatch("model")
	case a.ConfigSHA256 != p.frozen.ConfigSHA256:
		return mismatch("config_sha256")
	case a.Request1SHA256 != p.frozen.Request1SHA256:
		return mismatch("request1_sha256")
	case a.TemplateSHA256 != p.frozen.TemplateSHA256:
		return mismatch("template_sha256")
	case a.MaxRequests != p.cfg.MaxRequests:
		return mismatch("max_requests")
	case a.MaxTokens != p.cfg.MaxTokens:
		return mismatch("max_tokens")
	case err1 != nil || err2 != nil || !expires.After(issued) || expires.Sub(issued) > preflightMaxAuthorizationAge:
		return mismatch("issued_at/expires_at")
	case now.Before(issued) || !now.Before(expires):
		return mismatch("authorization not valid at the current time")
	}
	return nil
}

// checkPreflightWire re-checks the authorized invariants on the exact bytes
// about to be sent; any inconsistency is refused before dialing.
func checkPreflightWire(cfg ProviderPreflightConfig, body []byte, maxBytes int) error {
	if len(body) > maxBytes {
		return fmt.Errorf("%d bytes exceeds cap %d", len(body), maxBytes)
	}
	obj, err := parseObject(body)
	if err != nil {
		return err
	}
	want := map[string]string{
		"model":       `"` + cfg.Model + `"`,
		"temperature": "0",
		"max_tokens":  fmt.Sprint(cfg.MaxTokens),
		"thinking":    `{"type":"disabled"}`,
		"stream":      "false",
	}
	if len(obj) != len(want)+2 || obj["messages"] == nil || obj["tools"] == nil {
		return errors.New("unexpected top-level fields")
	}
	for k, v := range want {
		if string(obj[k]) != v {
			return fmt.Errorf("field %s is %s, authorized %s", k, obj[k], v)
		}
	}
	return nil
}

func preflightRequest2(p *preflightPlan, resp1 ProviderChatResponse) ([]byte, error) {
	if len(resp1.ToolCalls) != 1 {
		return nil, errors.New("request 2 needs exactly one response-1 tool call")
	}
	call := resp1.ToolCalls[0]
	history := append(slices.Clone(p.history),
		ObservableMessage{Seq: 3, Role: "assistant", Content: resp1.Content, ToolCalls: resp1.ToolCalls},
		ObservableMessage{Seq: 4, Role: "tool", ToolName: call.Name, ToolCallID: call.ID, Content: preflightToolResult})
	return preflightWire(p.model, history)
}

// validatePreflightRequest2 independently checks request 2 against the
// authorized template: same fields as request 1 except messages, which must be
// request 1's messages byte-for-byte plus the public assistant turn and the
// one fixed tool result.
func validatePreflightRequest2(p *preflightPlan, resp1 ProviderChatResponse, body []byte) string {
	if len(body) > p.cfg.Request2MaxInputBytes {
		return "REQUEST2_INPUT_CAP_EXCEEDED"
	}
	if checkPreflightWire(p.cfg, body, p.cfg.Request2MaxInputBytes) != nil {
		return "REQUEST2_TEMPLATE_VIOLATION"
	}
	o1, _ := parseObject(p.frozen.Request1Body)
	o2, err := parseObject(body)
	if err != nil || len(o1) != len(o2) {
		return "REQUEST2_TEMPLATE_VIOLATION"
	}
	for k, v := range o1 {
		if k != "messages" && !bytes.Equal(v, o2[k]) {
			return "REQUEST2_TEMPLATE_VIOLATION"
		}
	}
	var m1, m2 []json.RawMessage
	if json.Unmarshal(o1["messages"], &m1) != nil || json.Unmarshal(o2["messages"], &m2) != nil || len(m2) != len(m1)+2 {
		return "REQUEST2_TEMPLATE_VIOLATION"
	}
	for i := range m1 {
		if !bytes.Equal(m1[i], m2[i]) {
			return "REQUEST2_TEMPLATE_VIOLATION"
		}
	}
	var assistant, tool OpenAIMessage
	if json.Unmarshal(m2[len(m1)], &assistant) != nil || json.Unmarshal(m2[len(m1)+1], &tool) != nil || len(resp1.ToolCalls) != 1 {
		return "REQUEST2_TEMPLATE_VIOLATION"
	}
	call := resp1.ToolCalls[0]
	if assistant.Role != "assistant" || assistant.Content != resp1.Content || len(assistant.ToolCalls) != 1 ||
		assistant.ToolCalls[0].ID != call.ID || assistant.ToolCalls[0].Type != "function" ||
		assistant.ToolCalls[0].Function.Name != call.Name || assistant.ToolCalls[0].Function.Arguments != string(call.Args) ||
		tool.Role != "tool" || tool.ToolCallID != call.ID || tool.Name != preflightTool || tool.Content != preflightToolResult {
		return "REQUEST2_TEMPLATE_VIOLATION"
	}
	return ""
}

// projectPreflightResponse persists only fields needed to re-derive the
// protocol and accounting decisions. Malformed, truncated and error payloads
// are never preserved as raw bodies.
func projectPreflightResponse(raw []byte, includeChoices bool) ([]byte, []PreflightStrippedField) {
	top, err := parseObject(raw)
	if err != nil {
		return nil, nil
	}
	var stripped []PreflightStrippedField
	project := func(src map[string]json.RawMessage, keys ...string) map[string]json.RawMessage {
		out := make(map[string]json.RawMessage)
		for _, key := range keys {
			if v, ok := src[key]; ok {
				var s *string
				var i int
				if key == "index" && json.Unmarshal(v, &i) == nil {
					out[key] = v
				} else if key != "index" && json.Unmarshal(v, &s) == nil {
					out[key], _ = json.Marshal(s)
				} else {
					out[key] = json.RawMessage(`false`)
				}
			}
		}
		return out
	}
	out := make(map[string]json.RawMessage)
	if v := top["model"]; v != nil {
		var model string
		if json.Unmarshal(v, &model) == nil {
			out["model"], _ = json.Marshal(model)
		} else {
			out["model"] = json.RawMessage(`false`)
		}
	}
	if v := top["error"]; len(v) != 0 && string(v) != "null" {
		out["error"] = json.RawMessage(`{}`)
	}
	if v := top["usage"]; v != nil {
		// Only a validated numeric observation may be retained. An invalid
		// object is deliberately represented as missing, never zero usage.
		u, err := (MeterContract{Model: FixedModelID}).usage(raw, false)
		if err == nil {
			out["usage"], _ = json.Marshal(map[string]any{"prompt_tokens": u.Prompt, "completion_tokens": u.Completion, "cached_tokens": u.Cached,
				"total_tokens": u.Total, "extra_tokens": u.Extra, "completion_tokens_details": map[string]int64{"reasoning_tokens": u.Reasoning}})
		}
	}
	if includeChoices && out["error"] == nil {
		var choices []json.RawMessage
		if json.Unmarshal(top["choices"], &choices) == nil && len(choices) == 1 {
			if choice, err := parseObject(choices[0]); err == nil {
				if m, err := parseObject(choice["message"]); err == nil {
					for _, name := range preflightHiddenFieldNames {
						if v, ok := m[name]; ok {
							stripped = append(stripped, PreflightStrippedField{Name: name, Bytes: len(v)})
						}
					}
					pub := project(m, "role", "content")
					if v := m["function_call"]; len(v) != 0 && string(v) != "null" {
						pub["function_call"] = json.RawMessage(`{}`)
					}
					var calls []json.RawMessage
					if v := m["tool_calls"]; v != nil {
						if json.Unmarshal(v, &calls) != nil {
							calls = []json.RawMessage{json.RawMessage(`{}`)}
						}
						for i, c := range calls {
							obj, e := parseObject(c)
							if e != nil {
								calls[i] = json.RawMessage(`{}`)
								continue
							}
							f, e := parseObject(obj["function"])
							if e != nil {
								calls[i] = json.RawMessage(`{}`)
								continue
							}
							call := project(obj, "id", "type")
							call["function"], _ = json.Marshal(project(f, "name", "arguments"))
							calls[i], _ = json.Marshal(call)
						}
						pub["tool_calls"], _ = json.Marshal(calls)
					}
					c := project(choice, "index", "finish_reason")
					c["message"], _ = json.Marshal(pub)
					out["choices"], _ = json.Marshal([]any{c})
				}
			}
		}
	}
	b, _ := json.Marshal(out)
	return b, stripped
}

type preflightEvaluation struct {
	check        string
	model        string
	finishReason string
	toolCalls    int
	usage        *ProviderUsage
	usageKeys    []string
	parsed       ProviderChatResponse
}

// evaluatePreflightResponse is the single response rule set, used live and by
// offline re-verification on the stored evidence bytes.
func evaluatePreflightResponse(p *preflightPlan, binding PreflightBinding, index, status int, headers map[string]string, body []byte, stripped int) preflightEvaluation {
	var ev preflightEvaluation
	var loose struct {
		Model   string `json:"model"`
		Choices []struct {
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage map[string]json.RawMessage `json:"usage"`
	}
	if json.Unmarshal(body, &loose) == nil {
		ev.model = loose.Model
		if len(loose.Choices) > 0 {
			ev.finishReason = loose.Choices[0].FinishReason
		}
		for k := range loose.Usage {
			ev.usageKeys = append(ev.usageKeys, k)
		}
		slices.Sort(ev.usageKeys)
	}
	if usage, err := (MeterContract{Model: p.cfg.Model}).usage(body, status == http.StatusOK); err == nil {
		ev.usage = &usage
		if usage.Prompt > binding.PromptTokenCaps[index-1] || usage.Completion > int64(p.cfg.MaxTokens) || usage.Extra != 0 {
			ev.check = "USAGE_EXCEEDS_RESERVATION"
			return ev
		}
		if usage.Reasoning > 0 {
			ev.check = "REASONING_TOKENS_NONZERO"
			return ev
		}
	}
	if status != http.StatusOK {
		ev.check = "HTTP_STATUS_NOT_200"
		return ev
	}
	if stripped > 0 {
		ev.check = "HIDDEN_REASONING_PRESENT"
		return ev
	}
	if mt, _, err := mime.ParseMediaType(headers["Content-Type"]); err != nil || mt != "application/json" {
		ev.check = "CONTENT_TYPE_NOT_JSON"
		return ev
	}
	parsed, err := ParseOpenAIChatResponse(headers["Content-Type"], body, p.cfg.Model, StandardOpenAITools([]string{preflightTool}))
	switch {
	case errors.Is(err, ErrModelMismatch):
		ev.check = "MODEL_MISMATCH"
		return ev
	case errors.Is(err, errProviderErrorEnvelope):
		ev.check = "ERROR_ENVELOPE"
		return ev
	case err != nil:
		ev.check = "RESPONSE_PROTOCOL_INVALID"
		return ev
	}
	ev.parsed, ev.toolCalls = parsed, len(parsed.ToolCalls)
	if ev.usage == nil {
		ev.check = "USAGE_MISSING_OR_INVALID"
		return ev
	}
	if p.routeHeader != "" && headers[p.routeHeader] != p.cfg.RouteIdentity.Expected {
		// An unverified channel cannot release an observed reservation.
		ev.check = "ROUTE_IDENTITY_MISMATCH"
		return ev
	}
	if index == 1 && (parsed.StopReason != "tool_calls" || len(parsed.ToolCalls) != 1) {
		ev.check = "TOOL_CALL_NOT_EXACTLY_ONE"
		return ev
	}
	if index == 2 && (parsed.StopReason != "stop" || len(parsed.ToolCalls) != 0 || strings.TrimSpace(parsed.Content) == "") {
		ev.check = "FINAL_COMPLETION_NOT_TERMINAL_TEXT"
		return ev
	}
	ev.check = preflightCheckOK
	return ev
}

func (p *preflightPlan) capturedHeaders() []string {
	names := append([]string{"Content-Type"}, p.cfg.EvidenceResponseHeaders...)
	if p.routeHeader != "" {
		names = append(names, p.routeHeader)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

func preflightClient(cfg ProviderPreflightConfig, env preflightEnv) *http.Client {
	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	endpoint, _ := url.Parse(cfg.Endpoint) // numeric TLS loopback validated before claim
	dialer := &net.Dialer{Timeout: timeout}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy: nil, // never route through an environment proxy
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				if network != "tcp" || addr != endpoint.Host {
					return nil, ErrPreflightExternalGate
				}
				return dialer.DialContext(ctx, network, addr)
			},
			DisableCompression:     true,
			TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: env.rootCAs, VerifyConnection: env.admission.pin},
			TLSHandshakeTimeout:    timeout,
			ResponseHeaderTimeout:  timeout,
			DisableKeepAlives:      true,
			MaxResponseHeaderBytes: 64 << 10,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func redactKey(s, key string) (string, bool) {
	if key == "" || !strings.Contains(s, key) {
		return s, false
	}
	return strings.ReplaceAll(s, key, preflightRedacted), true
}

// send performs exactly one POST: no retry, no redirect, no keep-alive reuse,
// no body replay (GetBody is cleared).
func (p *preflightPlan) send(ctx context.Context, client *http.Client, env preflightEnv, key string, index int, body []byte) (PreflightRequestEvidence, preflightEvaluation) {
	rec := PreflightRequestEvidence{Index: index, RequestSHA256: sha256Hex(body), RequestBytes: len(body), RequestBody: string(body),
		ResponseHeaders: map[string]string{}, StrippedHiddenFields: []PreflightStrippedField{}, UsageKeys: []string{}}
	start := env.now()
	rec.SentAt = start.UTC().Format(time.RFC3339Nano)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.cfg.Endpoint, bytes.NewReader(body))
	if err != nil {
		rec.TransportError, rec.Check = "request construction failed", "TRANSPORT_ERROR"
		return rec, preflightEvaluation{check: rec.Check}
	}
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "exp002r-preflight/1")
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := client.Do(req)
	if err != nil {
		rec.LatencyMillis = env.now().Sub(start).Milliseconds()
		msg, _ := redactKey(err.Error(), key)
		rec.TransportError, rec.Check = msg, "TRANSPORT_ERROR"
		var ne net.Error
		if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
			rec.Check = "TIMEOUT"
		}
		return rec, preflightEvaluation{check: rec.Check}
	}
	defer resp.Body.Close()
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, int64(p.cfg.MaxResponseBytes)+1))
	rec.LatencyMillis = env.now().Sub(start).Milliseconds()
	rec.HTTPStatus = resp.StatusCode
	for _, name := range p.capturedHeaders() {
		if values := resp.Header.Values(name); len(values) > 0 {
			v, red := redactKey(strings.Join(values, ", "), key)
			rec.ResponseHeaders[name] = v
			rec.CredentialRedacted = rec.CredentialRedacted || red
		}
	}
	if len(raw) > p.cfg.MaxResponseBytes {
		raw = raw[:p.cfg.MaxResponseBytes]
		rec.ResponseBodyTruncated = true
	}
	var stored []byte
	var stripped []PreflightStrippedField
	if readErr == nil && !rec.ResponseBodyTruncated {
		stored, stripped = projectPreflightResponse(raw, resp.StatusCode == http.StatusOK && strings.HasPrefix(strings.ToLower(rec.ResponseHeaders["Content-Type"]), "application/json"))
		// Detect credential echoes before projecting away private/error fields.
		rec.CredentialRedacted = rec.CredentialRedacted || bytes.Contains(raw, []byte(key))
		text, red := redactKey(string(stored), key)
		rec.CredentialRedacted = rec.CredentialRedacted || red
		stored = []byte(text)
		if rec.CredentialRedacted {
			// Retain only non-content fields so a credential echo does not
			// discard numeric billing observations.
			stored, _ = projectPreflightResponse(raw, false)
			if bytes.Contains(stored, []byte(key)) {
				stored = nil
			}
		}
	}
	rec.ResponseBody, rec.ResponseBodySHA256 = string(stored), sha256Hex(stored)
	if stripped != nil {
		rec.StrippedHiddenFields = stripped
	}
	if readErr != nil {
		msg, _ := redactKey(readErr.Error(), key)
		rec.TransportError, rec.Check = msg, "TRANSPORT_ERROR"
		return rec, preflightEvaluation{check: rec.Check}
	}
	ev := p.evaluateRecord(rec, env.admission.binding)
	rec.Check = ev.check
	return rec, ev
}

func (p *preflightPlan) evaluateRecord(rec PreflightRequestEvidence, binding PreflightBinding) preflightEvaluation {
	if rec.ResponseBodyTruncated {
		return preflightEvaluation{check: "RESPONSE_TOO_LARGE"}
	}
	ev := evaluatePreflightResponse(p, binding, rec.Index, rec.HTTPStatus, rec.ResponseHeaders, []byte(rec.ResponseBody), len(rec.StrippedHiddenFields))
	if rec.CredentialRedacted && rec.HTTPStatus == http.StatusOK && ev.check != "USAGE_EXCEEDS_RESERVATION" && ev.check != "REASONING_TOKENS_NONZERO" {
		ev.check = "RESPONSE_CREDENTIAL_ECHO"
	}
	return ev
}

func fillEvaluation(rec *PreflightRequestEvidence, ev preflightEvaluation) {
	rec.ResponseModel, rec.FinishReason, rec.ToolCallCount, rec.Usage = ev.model, ev.finishReason, ev.toolCalls, ev.usage
	if ev.usageKeys != nil {
		rec.UsageKeys = ev.usageKeys
	}
}

// RunProviderPreflight has no trusted online admission source in this release.
// No CLI-supplied document can authorize a credential lookup or a dial.
func RunProviderPreflight(ctx context.Context, cfg ProviderPreflightConfig, auth *ProviderPreflightAuthorization) (ProviderPreflightEvidence, error) {
	return runProviderPreflight(ctx, cfg, auth, preflightEnv{now: time.Now})
}

func runProviderPreflight(ctx context.Context, cfg ProviderPreflightConfig, auth *ProviderPreflightAuthorization, env preflightEnv) (ProviderPreflightEvidence, error) {
	p, err := newPreflightPlan(cfg)
	if err != nil {
		return ProviderPreflightEvidence{}, err
	}
	if auth == nil {
		return ProviderPreflightEvidence{}, ErrPreflightLocked
	}
	if err := auth.check(p, env.now()); err != nil {
		return ProviderPreflightEvidence{}, err
	}
	if err := checkPreflightWire(cfg, p.frozen.Request1Body, cfg.Request1MaxInputBytes); err != nil {
		return ProviderPreflightEvidence{}, fmt.Errorf("%w: request 1: %v", ErrPreflightRequestBytesRefused, err)
	}
	if err := env.admission.check(cfg, auth); err != nil {
		return ProviderPreflightEvidence{}, err
	}
	if err := ctx.Err(); err != nil {
		return ProviderPreflightEvidence{}, err
	}
	key := env.getenv(cfg.APIKeyEnv)
	if key == "" || strings.IndexFunc(key, func(r rune) bool { return r <= 0x20 || r >= 0x7f }) >= 0 {
		return ProviderPreflightEvidence{}, fmt.Errorf("%w: environment variable %s is unset or not a single printable token", ErrPreflightCredentialUnavailable, cfg.APIKeyEnv)
	}
	dir, err := env.admission.claim(auth)
	if err != nil {
		return ProviderPreflightEvidence{}, err
	}
	ev := ProviderPreflightEvidence{SchemaVersion: PreflightEvidenceSchema, AuthorizationID: auth.AuthorizationID,
		Endpoint: cfg.Endpoint, Model: cfg.Model, ConfigSHA256: p.frozen.ConfigSHA256, Request1SHA256: p.frozen.Request1SHA256,
		TemplateSHA256: p.frozen.TemplateSHA256, Binding: auth.Binding, StartedAt: env.now().UTC().Format(time.RFC3339Nano), Requests: []PreflightRequestEvidence{}}
	client := preflightClient(cfg, env)
	stop := func(after int, reason string) {
		ev.Verdict, ev.StopReason, ev.StopAfterRequest = PreflightVerdictStopped, reason, after
	}
	body := p.frozen.Request1Body
	for index := 1; index <= preflightRequests; index++ {
		if err := env.admission.reserve(dir, auth, env.now(), index, body); err != nil {
			if index == 1 {
				return ProviderPreflightEvidence{}, fmt.Errorf("%w: reservation before first request: %v", ErrPreflightStopped, err)
			}
			stop(index-1, "ADMISSION_RESERVATION_REFUSED")
			break
		}
		rec, eval := p.send(ctx, client, env, key, index, body)
		fillEvaluation(&rec, eval)
		rec.account(auth.Binding, rec.ResponseHeaders[p.routeHeader] == p.cfg.RouteIdentity.Expected)
		ev.Requests = append(ev.Requests, rec)
		if err := env.admission.settle(dir, rec); err != nil {
			r := &ev.Requests[len(ev.Requests)-1]
			r.AccountingStatus, r.LockedCostPicos = "persistence_failed", r.ReservedCostPicos
			stop(index, "ACCOUNTING_PERSISTENCE_FAILED")
			break
		}
		if rec.Check != preflightCheckOK {
			stop(index, rec.Check)
			break
		}
		if index == preflightRequests {
			ev.Verdict, ev.StopAfterRequest, ev.RouteIdentityVerified = PreflightVerdictPass, index, true
			break
		}
		body, err = preflightRequest2(p, eval.parsed)
		if err != nil {
			stop(index, "REQUEST2_TEMPLATE_VIOLATION")
			break
		}
		if reason := validatePreflightRequest2(p, eval.parsed, body); reason != "" {
			stop(index, reason)
			break
		}
	}
	ev.FinishedAt = env.now().UTC().Format(time.RFC3339Nano)
	if b, err := json.Marshal(ev); err != nil || bytes.Contains(b, []byte(key)) {
		return ProviderPreflightEvidence{}, ErrPreflightEvidenceCredentialLeak
	}
	if ev.Verdict != PreflightVerdictPass {
		return ev, fmt.Errorf("%w: %s after request %d", ErrPreflightStopped, ev.StopReason, ev.StopAfterRequest)
	}
	return ev, nil
}

// VerifyProviderPreflightEvidence re-derives every recorded decision offline
// from the config and the stored bytes: request-1 bytes, request-2 bytes from
// response 1 and the template, every response check, and the verdict.
func VerifyProviderPreflightEvidence(cfg ProviderPreflightConfig, raw []byte) (ProviderPreflightEvidence, error) {
	fail := func(format string, a ...any) (ProviderPreflightEvidence, error) {
		return ProviderPreflightEvidence{}, fmt.Errorf("%w: "+format, append([]any{ErrPreflightEvidenceInvalid}, a...)...)
	}
	p, err := newPreflightPlan(cfg)
	if err != nil {
		return ProviderPreflightEvidence{}, err
	}
	if _, err := parseObject(raw); err != nil {
		return fail("%v", err)
	}
	var ev ProviderPreflightEvidence
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&ev); err != nil {
		return fail("%v", err)
	}
	if ev.SchemaVersion != PreflightEvidenceSchema || ev.Endpoint != cfg.Endpoint || ev.Model != cfg.Model ||
		ev.ConfigSHA256 != p.frozen.ConfigSHA256 || ev.Request1SHA256 != p.frozen.Request1SHA256 || ev.TemplateSHA256 != p.frozen.TemplateSHA256 ||
		!preflightAuthIDPattern.MatchString(ev.AuthorizationID) || !validPreflightBinding(ev.Binding) ||
		p.routeHeader == "" || ev.Binding.ChannelID != cfg.RouteIdentity.Expected {
		return fail("identity fields do not match the frozen config")
	}
	if len(ev.Requests) < 1 || len(ev.Requests) > cfg.MaxRequests {
		return fail("request count %d outside [1,%d]", len(ev.Requests), cfg.MaxRequests)
	}
	allowed := p.capturedHeaders()
	var resp1 ProviderChatResponse
	lastCheck := ""
	for i, rec := range ev.Requests {
		if rec.Index != i+1 || rec.RequestSHA256 != sha256Hex([]byte(rec.RequestBody)) || rec.RequestBytes != len(rec.RequestBody) {
			return fail("request %d body/hash inconsistent", i+1)
		}
		for name := range rec.ResponseHeaders {
			if !slices.Contains(allowed, name) {
				return fail("request %d stores non-allowlisted header %q", i+1, name)
			}
		}
		if rec.ResponseBodySHA256 != sha256Hex([]byte(rec.ResponseBody)) && rec.TransportError == "" {
			return fail("request %d response hash mismatch", i+1)
		}
		switch i {
		case 0:
			if rec.RequestBody != string(p.frozen.Request1Body) {
				return fail("request 1 bytes differ from the frozen request")
			}
		case 1:
			body2, err := preflightRequest2(p, resp1)
			if err != nil || rec.RequestBody != string(body2) || validatePreflightRequest2(p, resp1, body2) != "" {
				return fail("request 2 bytes are not the template applied to response 1")
			}
		}
		check := rec.Check
		if rec.TransportError != "" {
			if check != "TRANSPORT_ERROR" && check != "TIMEOUT" {
				return fail("request %d transport error with check %q", i+1, check)
			}
		} else {
			e := p.evaluateRecord(rec, ev.Binding)
			if e.check != check || e.model != rec.ResponseModel || e.finishReason != rec.FinishReason || e.toolCalls != rec.ToolCallCount ||
				!slices.Equal(e.usageKeys, rec.UsageKeys) || (e.usage == nil) != (rec.Usage == nil) || (e.usage != nil && *e.usage != *rec.Usage) {
				return fail("request %d recorded decision %q differs from re-derived %q", i+1, check, e.check)
			}
			resp1 = e.parsed
		}
		expected := rec
		expected.account(ev.Binding, rec.ResponseHeaders[p.routeHeader] == cfg.RouteIdentity.Expected)
		if rec.AccountingStatus == "persistence_failed" && i == len(ev.Requests)-1 {
			expected.AccountingStatus, expected.LockedCostPicos = rec.AccountingStatus, expected.ReservedCostPicos
			check = "ACCOUNTING_PERSISTENCE_FAILED"
		}
		if expected.AccountingStatus != rec.AccountingStatus || expected.LockedCostPicos != rec.LockedCostPicos || expected.ReservedCostPicos != rec.ReservedCostPicos {
			return fail("request %d accounting inconsistent", i+1)
		}
		if check != preflightCheckOK && i != len(ev.Requests)-1 {
			return fail("request %d failed (%s) but a later request was sent", i+1, check)
		}
		lastCheck = check
	}
	wantVerdict, wantReason, wantAfter, wantRoute := PreflightVerdictPass, "", 2, p.routeHeader != ""
	switch {
	case lastCheck != preflightCheckOK:
		wantVerdict, wantReason, wantAfter, wantRoute = PreflightVerdictStopped, lastCheck, len(ev.Requests), false
	case len(ev.Requests) == 1:
		wantVerdict, wantAfter, wantRoute = PreflightVerdictStopped, 1, false
		if body2, err := preflightRequest2(p, resp1); err != nil {
			wantReason = "REQUEST2_TEMPLATE_VIOLATION"
		} else {
			wantReason = validatePreflightRequest2(p, resp1, body2)
		}
		if wantReason == "" {
			if ev.StopReason != "ADMISSION_RESERVATION_REFUSED" {
				return fail("request 2 was valid but not sent")
			}
			wantReason = "ADMISSION_RESERVATION_REFUSED"
		}
	}
	if ev.Verdict != wantVerdict || ev.StopReason != wantReason || ev.StopAfterRequest != wantAfter || ev.RouteIdentityVerified != wantRoute {
		return fail("verdict %s/%s/%d differs from re-derived %s/%s/%d", ev.Verdict, ev.StopReason, ev.StopAfterRequest, wantVerdict, wantReason, wantAfter)
	}
	return ev, nil
}

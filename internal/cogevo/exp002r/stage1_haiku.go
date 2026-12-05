package exp002r

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

const (
	haikuFixtureMeter      = "haiku-messages-tls-fixture-v1"
	haikuLiveMeter         = "haiku-messages-live-v1"
	haikuFixtureCredential = "exp002r-synthetic-fixture-only"
	haikuFixtureMode       = "offline_haiku_messages_tls_fixture"
	haikuLiveMode          = "live_haiku_messages_owner_approved"
	haikuFixtureMaxOutput  = 2048
)

// isHaikuMessagesMeter selects the native Messages translation and metering
// path. The fixture and the live route share every byte rule; they differ only
// in transport, credential and report labels.
func isHaikuMessagesMeter(version string) bool {
	return version == haikuFixtureMeter || version == haikuLiveMeter
}

// MessagesInputTotals partitions settled input; cache writes never count as hits.
// NonCacheReadInput = Uncached + CacheWrite (all input tokens not served from cache read).
type MessagesInputTotals struct {
	Uncached          int64 `json:"uncached"`
	CacheRead         int64 `json:"cacheRead"`
	CacheWrite        int64 `json:"cacheWrite"`
	NonCacheReadInput int64 `json:"nonCacheReadInput"`
}

// Only a caller-owned, certificate-pinned TLS fixture can use this path.
// There is deliberately no CLI/config selector or real credential source.
func newStage1HaikuFixtureProxy(raw string, cert *x509.Certificate, statePath string, cfg ProxyConfig) (*AdmissionProxy, error) {
	endpoint, err := url.Parse(raw)
	if err != nil || cert == nil || cfg.Open != OpenCreate || cfg.ThinkingReserveTokens != 0 ||
		endpoint.Scheme != "https" || endpoint.User != nil || endpoint.Path != "" || endpoint.RawQuery != "" || endpoint.ForceQuery || strings.Contains(raw, "#") {
		return nil, ErrUntrustedUpstream
	}
	ip, ipErr := netip.ParseAddr(endpoint.Hostname())
	port, portErr := strconv.Atoi(endpoint.Port())
	if ipErr != nil || !ip.IsLoopback() || ip.Zone() != "" || portErr != nil || port < 1 || port > 65535 || port == LocalGatewayPort {
		return nil, ErrUntrustedUpstream
	}
	endpoint.Host = net.JoinHostPort(ip.String(), strconv.Itoa(port))
	endpoint.Path = haikuPreflightRoute
	pin := sha256.Sum256(cert.Raw)
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	transport := stage1HaikuTransport(endpoint.Host, &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, VerifyConnection: func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) == 0 || sha256.Sum256(cs.PeerCertificates[0].Raw) != pin {
			return ErrUntrustedUpstream
		}
		return nil
	}})
	return openStage1HaikuProxy(endpoint, transport, haikuFixtureCredential, haikuFixtureMeter,
		fmt.Sprintf("%s#cert-sha256=%x", endpoint, pin), statePath, cfg)
}

// newStage1HaikuLiveProxy is reachable only from RunHaikuStage1 after a valid
// Owner approval has been claimed. The endpoint is the approved HTTPS Messages
// URL; the server is authenticated by the system roots (tests inject roots)
// and hostname. The credential stays in memory: it is sent as X-Api-Key and
// used only to detect reflection, never persisted.
func newStage1HaikuLiveProxy(raw, credential string, roots *x509.CertPool, statePath string, cfg ProxyConfig) (*AdmissionProxy, error) {
	endpoint, err := parseStage1LiveEndpoint(raw)
	if err != nil || cfg.Open != OpenCreate || cfg.ThinkingReserveTokens != 0 || len(credential) < 16 || !haikuCredential.MatchString(credential) {
		return nil, ErrUntrustedUpstream
	}
	host := endpoint.Host
	if endpoint.Port() == "" {
		host = net.JoinHostPort(endpoint.Hostname(), "443")
	}
	transport := stage1HaikuTransport(host, &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: endpoint.Hostname()})
	return openStage1HaikuProxy(endpoint, transport, credential, haikuLiveMeter, endpoint.String(), statePath, cfg)
}

// parseStage1LiveEndpoint accepts only https://<host>[:port]/v1/messages with
// no userinfo, query, fragment, escaped path or local-gateway port. The
// approval loader calls it before the claim, so a bad endpoint never consumes
// an authorization.
func parseStage1LiveEndpoint(raw string) (*url.URL, error) {
	endpoint, err := url.Parse(raw)
	if err != nil || endpoint.Scheme != "https" || endpoint.User != nil || endpoint.Hostname() == "" || endpoint.Path != haikuPreflightRoute || endpoint.RawPath != "" ||
		endpoint.RawQuery != "" || endpoint.ForceQuery || strings.Contains(raw, "#") || endpoint.Port() == strconv.Itoa(LocalGatewayPort) {
		return nil, ErrUntrustedUpstream
	}
	return endpoint, nil
}

// One POST per reservation: a fresh HTTP/1.1 connection, no environment
// proxy, no compression negotiation, no redirect (RoundTrip never follows
// one) and no dial to any address other than the approved host.
func stage1HaikuTransport(host string, tlsConfig *tls.Config) *http.Transport {
	dialer := &net.Dialer{}
	return &http.Transport{
		DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 64 << 10,
		TLSNextProto:    make(map[string]func(string, *tls.Conn) http.RoundTripper),
		TLSClientConfig: tlsConfig,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if network != "tcp" || address != host {
				return nil, ErrUntrustedUpstream
			}
			return dialer.DialContext(ctx, network, address)
		},
	}
}

func openStage1HaikuProxy(endpoint *url.URL, transport *http.Transport, credential, version, upstreamID, statePath string, cfg ProxyConfig) (*AdmissionProxy, error) {
	p, err := openFixtureProxy(statePath, cfg, version, haikuPreflightRoute, haikuPreflightModel, upstreamID, func(req *http.Request) (*http.Response, error) {
		req.URL = endpoint
		req.Host = ""
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Anthropic-Version", "2023-06-01")
		req.Header.Set("X-Api-Key", credential)
		// Requests have no GetBody and the transport makes a fresh connection
		// for each reservation, so nothing can be replayed.
		return transport.RoundTrip(req)
	})
	if err != nil {
		return nil, err
	}
	p.credential = credential
	return p, nil
}

// The executor talks to its own proxy without a listener, env proxy, or redirect.
// Only the proxy's outbound Messages exchange exercises TLS.
type stage1FixtureTransport struct{ proxy *AdmissionProxy }

func (t stage1FixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	w := httptest.NewRecorder()
	t.proxy.ServeHTTP(w, r)
	return w.Result(), nil
}

type stage1MessagesBlock struct {
	Type         string             `json:"type"`
	Text         *string            `json:"text,omitempty"`
	ID           string             `json:"id,omitempty"`
	Name         string             `json:"name,omitempty"`
	Input        json.RawMessage    `json:"input,omitempty"`
	ToolUseID    string             `json:"tool_use_id,omitempty"`
	Content      *string            `json:"content,omitempty"`
	CacheControl *haikuCacheControl `json:"cache_control,omitempty"`
}

type haikuCacheControl struct {
	Type string `json:"type"`
}

// Keep the executor's existing observable-history/tool validation and translate
// at the admission boundary. Reserve against the actual native bytes, not the
// executor's local JSON. The byte formula is a fixture invariant only.
func buildStage1HaikuRequest(raw []byte, meter MeterContract) ([]byte, TokenBounds, error) {
	if _, _, err := meter.request(raw); err != nil {
		return nil, TokenBounds{}, err
	}
	var in OpenAIChatRequest
	if json.Unmarshal(raw, &in) != nil || in.MaxTokens > haikuFixtureMaxOutput || in.Thinking.Type != ThinkingDisabled {
		return nil, TokenBounds{}, errors.New("INVALID_HAIKU_FIXTURE_REQUEST")
	}
	if in.Temperature != nil {
		return nil, TokenBounds{}, errors.New("HAIKU_TEMPERATURE_NOT_SUPPORTED")
	}
	var history []ObservableMessage
	for _, m := range in.Messages {
		obs := ObservableMessage{Role: m.Role, Content: m.Content, ToolCallID: m.ToolCallID, ToolName: m.Name}
		for _, tc := range m.ToolCalls {
			if tc.Type != "function" {
				return nil, TokenBounds{}, ErrProtocolViolation
			}
			obs.ToolCalls = append(obs.ToolCalls, ToolCall{ID: tc.ID, Name: tc.Function.Name, Args: json.RawMessage(tc.Function.Arguments)})
		}
		history = append(history, obs)
	}
	defs := StandardOpenAITools(nil)
	if err := validateCompleteObservableHistoryWithMode(history, openAIToolSchemas(defs), true); err != nil {
		return nil, TokenBounds{}, err
	}
	if len(history) < 2 || history[0].Role != "system" || history[1].Role != "user" {
		return nil, TokenBounds{}, ErrProtocolViolation
	}
	var wireMessages []haikuWireMessage
	// Tool results are contiguous user blocks, before any cognitive hint or
	// ordinary user text. Group adjacent roles without reordering their blocks.
	appendBlocks := func(role string, blocks []stage1MessagesBlock) {
		n := len(wireMessages)
		if n > 0 && wireMessages[n-1].Role == role {
			m := &wireMessages[n-1]
			m.Content = append(m.Content.([]stage1MessagesBlock), blocks...)
			return
		}
		wireMessages = append(wireMessages, haikuWireMessage{Role: role, Content: blocks})
	}
	for _, m := range history[1:] {
		switch m.Role {
		case "user":
			appendBlocks("user", []stage1MessagesBlock{{Type: "text", Text: &m.Content}})
		case "assistant":
			var blocks []stage1MessagesBlock
			if m.Content != "" {
				blocks = append(blocks, stage1MessagesBlock{Type: "text", Text: &m.Content})
			}
			for _, tc := range m.ToolCalls {
				blocks = append(blocks, stage1MessagesBlock{Type: "tool_use", ID: tc.ID, Name: tc.Name, Input: tc.Args})
			}
			appendBlocks("assistant", blocks)
		case "tool":
			appendBlocks("user", []stage1MessagesBlock{{Type: "tool_result", ToolUseID: m.ToolCallID, Content: &m.Content}})
		default:
			return nil, TokenBounds{}, ErrProtocolViolation
		}
	}
	// Place up to 4 ephemeral prompt-cache breakpoints matching Core
	// provider/anthropic/cache.go without altering observable semantics or
	// padding context:
	//   1. tools[last] (static across all tasks and arms)
	//   2. system[0]   (static across all tasks and arms)
	//   3. pre-hint tool_result boundary (fork turn 1 with cognitive/placebo
	//      hint) OR penultimate user message's final block (turn 2+)
	//   4. final message's last block
	// Because Cognitive Hint is appended strictly after the pre-fork
	// tool_result block, it is never written back into the shared prefix.
	lastMsg := wireMessages[len(wireMessages)-1]
	if lastBlocks, ok := lastMsg.Content.([]stage1MessagesBlock); ok && len(lastBlocks) > 0 {
		lastBlocks[len(lastBlocks)-1].CacheControl = &haikuCacheControl{Type: "ephemeral"}
		if lastMsg.Role == "user" && len(lastBlocks) >= 2 &&
			lastBlocks[len(lastBlocks)-1].Type == "text" &&
			lastBlocks[len(lastBlocks)-2].Type == "tool_result" {
			lastBlocks[len(lastBlocks)-2].CacheControl = &haikuCacheControl{Type: "ephemeral"}
		} else {
			for i := len(wireMessages) - 2; i >= 0; i-- {
				if wireMessages[i].Role != "user" {
					continue
				}
				if blocks, ok := wireMessages[i].Content.([]stage1MessagesBlock); ok && len(blocks) > 0 {
					blocks[len(blocks)-1].CacheControl = &haikuCacheControl{Type: "ephemeral"}
					break
				}
			}
		}
	}
	body, err := marshalHaikuMessagesRequestWithCache(in.Model, in.MaxTokens, history[0].Content, wireMessages, defs, MaxBodyBytes, true)
	if err != nil {
		return nil, TokenBounds{}, errors.New("INVALID_HAIKU_NATIVE_REQUEST")
	}
	return body, TokenBounds{Input: int64(len(body)) + 32, Output: int64(in.MaxTokens)}, nil
}

// stage1HaikuSampleRequest runs a canonical synthetic prompt through the exact
// Stage 1 OpenAI-to-Haiku request translation pipeline so precheck tooling and
// stage1-describe inspect the true outgoing native wire JSON of this binary.
func stage1HaikuSampleRequest() ([]byte, error) {
	payload, err := BuildOpenAIChatRequest(
		Stage1HaikuModelConfig(),
		[]ObservableMessage{
			{Seq: 1, Role: "system", Content: DefaultSystemPrompt},
			{Seq: 2, Role: "user", Content: "Stage 1 binary precheck synthetic probe."},
		},
		StandardToolNames(),
	)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	meter := MeterContract{
		Version: haikuLiveMeter,
		Model:   haikuPreflightModel,
		Route:   haikuPreflightRoute,
	}
	body, _, err := buildStage1HaikuRequest(raw, meter)
	return body, err
}

func stage1HaikuCounts(u *HaikuPreflightUsage) *ProviderUsage {
	// Do not invent zero for omitted cache counters in this metering contract.
	if u == nil || u.Input == nil || u.Output == nil || u.CacheRead == nil || u.CacheWrite == nil {
		return nil
	}
	prompt, promptOK := sumTokens(*u.Input, *u.CacheRead, *u.CacheWrite)
	total, totalOK := checkedAdd(prompt, *u.Output)
	if !promptOK || !totalOK {
		return nil
	}
	return &ProviderUsage{Prompt: prompt, Cached: *u.CacheRead, CacheWrite: *u.CacheWrite, Completion: *u.Output, Total: total}
}

// errHaikuContent marks a response whose transport, model, usage and privacy
// checks all passed but whose public content the executor cannot replay (empty
// or blank final text, malformed tool call, unsupported stop reason). Billing
// is confirmed, so the proxy settles the usage together with a content-free
// fixed-enum fault code and fails only the arm; the run does not halt.
var errHaikuContent = errors.New("HAIKU_CONTENT_PROTOCOL_INVALID")

// Closed fixed-enum diagnostic codes for errHaikuContent. Never include raw
// response text, hidden reasoning, field names, values, or credentials.
const (
	HaikuFaultContentEmpty            = "CONTENT_EMPTY"
	HaikuFaultTextFieldMissing        = "TEXT_FIELD_MISSING"
	HaikuFaultTextCitationsNotNull    = "TEXT_CITATIONS_NOT_NULL"
	HaikuFaultTextCacheControlNotNull = "TEXT_CACHE_CONTROL_NOT_NULL"
	HaikuFaultTextFieldUnknown        = "TEXT_FIELD_UNKNOWN"
	HaikuFaultTextNotString           = "TEXT_NOT_STRING"
	HaikuFaultToolUseFieldMissing     = "TOOL_USE_FIELD_MISSING"
	HaikuFaultToolUseCallerNotDirect  = "TOOL_USE_CALLER_NOT_DIRECT"
	HaikuFaultToolUseCacheCtrlNotNull = "TOOL_USE_CACHE_CONTROL_NOT_NULL"
	HaikuFaultToolUseFieldUnknown     = "TOOL_USE_FIELD_UNKNOWN"
	HaikuFaultToolUseIDOrNameInvalid  = "TOOL_USE_ID_OR_NAME_INVALID"
	HaikuFaultToolIDInvalid           = "TOOL_ID_INVALID"
	HaikuFaultToolIDDuplicate         = "TOOL_ID_DUPLICATE"
	HaikuFaultToolDisabled            = "TOOL_DISABLED"
	HaikuFaultToolArgsNotObject       = "TOOL_ARGS_NOT_OBJECT"
	HaikuFaultToolArgsDuplicateKey    = "TOOL_ARGS_DUPLICATE_KEY"
	HaikuFaultToolArgsUnprojectable   = "TOOL_ARGS_UNPROJECTABLE"
	// HaikuFaultToolArgsInvalid is retained in knownHaikuContentFaults solely so
	// historical ledgers recorded before the L1/L2 split still pass validLedger.
	HaikuFaultToolArgsInvalid      = "TOOL_ARGS_INVALID"
	HaikuFaultStopReasonRefusal    = "STOP_REASON_REFUSAL"
	HaikuFaultStopReasonUnexpected = "STOP_REASON_UNEXPECTED"
	HaikuFaultToolUseWithoutCalls  = "TOOL_USE_WITHOUT_CALLS"
	HaikuFaultEndTurnWithCalls     = "END_TURN_WITH_CALLS"
	HaikuFaultMaxTokensWithCalls   = "MAX_TOKENS_WITH_CALLS"
	HaikuFaultEndTurnEmptyText     = "END_TURN_EMPTY_TEXT"
)

var knownHaikuContentFaults = map[string]bool{
	HaikuFaultContentEmpty:            true,
	HaikuFaultTextFieldMissing:        true,
	HaikuFaultTextCitationsNotNull:    true,
	HaikuFaultTextCacheControlNotNull: true,
	HaikuFaultTextFieldUnknown:        true,
	HaikuFaultTextNotString:           true,
	HaikuFaultToolUseFieldMissing:     true,
	HaikuFaultToolUseCallerNotDirect:  true,
	HaikuFaultToolUseCacheCtrlNotNull: true,
	HaikuFaultToolUseFieldUnknown:     true,
	HaikuFaultToolUseIDOrNameInvalid:  true,
	HaikuFaultToolIDInvalid:           true,
	HaikuFaultToolIDDuplicate:         true,
	HaikuFaultToolDisabled:            true,
	HaikuFaultToolArgsNotObject:       true,
	HaikuFaultToolArgsDuplicateKey:    true,
	HaikuFaultToolArgsUnprojectable:   true,
	HaikuFaultToolArgsInvalid:         true,
	HaikuFaultStopReasonRefusal:       true,
	HaikuFaultStopReasonUnexpected:    true,
	HaikuFaultToolUseWithoutCalls:     true,
	HaikuFaultEndTurnWithCalls:        true,
	HaikuFaultMaxTokensWithCalls:      true,
	HaikuFaultEndTurnEmptyText:        true,
}

func isKnownHaikuContentFault(code string) bool {
	return knownHaikuContentFaults[code]
}

type haikuContentError struct {
	Code string
}

func (e haikuContentError) Error() string {
	if !isKnownHaikuContentFault(e.Code) {
		return errHaikuContent.Error()
	}
	return errHaikuContent.Error() + ":" + e.Code
}

func (e haikuContentError) Unwrap() error { return errHaikuContent }

func haikuContentFault(code string) error {
	if !isKnownHaikuContentFault(code) {
		return errHaikuContent
	}
	return haikuContentError{Code: code}
}

func extractHaikuContentFault(err error) string {
	var ce haikuContentError
	if errors.As(err, &ce) && isKnownHaikuContentFault(ce.Code) {
		return ce.Code
	}
	return ""
}

// CacheBucketStats summarizes provider-reported input cache counters and output
// tokens for one execution phase or arm.
// NonCacheReadInputTokens = UncachedInputTokens + CacheWriteTokens.
// HitRate = cache_read / (uncached + cache_read + cache_write).
type CacheBucketStats struct {
	Requests                int     `json:"requests"`
	UncachedInputTokens     int64   `json:"uncachedInputTokens"`
	CacheReadTokens         int64   `json:"cacheReadTokens"`
	CacheWriteTokens        int64   `json:"cacheWriteTokens"`
	NonCacheReadInputTokens int64   `json:"nonCacheReadInputTokens"`
	TotalInputTokens        int64   `json:"totalInputTokens"`
	OutputTokens            int64   `json:"outputTokens"`
	CacheHitRate            float64 `json:"cacheHitRate"`
}

func (b *CacheBucketStats) add(u ProviderUsage) {
	b.Requests++
	uncached := u.Prompt - u.Cached - u.CacheWrite
	b.UncachedInputTokens += uncached
	b.CacheReadTokens += u.Cached
	b.CacheWriteTokens += u.CacheWrite
	b.NonCacheReadInputTokens += uncached + u.CacheWrite
	b.TotalInputTokens += u.Prompt
	b.OutputTokens += u.Completion
	if b.TotalInputTokens > 0 {
		b.CacheHitRate = float64(b.CacheReadTokens) / float64(b.TotalInputTokens)
	}
}

// Stage1CacheBreakdown partitions confirmed provider-reported Haiku prompt
// cache metrics across cold start, warm prefork, fork turn 1, subsequent arm
// turns, and individual arms. Engineering target (98%) is advisory, not a gate.
type Stage1CacheBreakdown struct {
	HitRateFormula     string                      `json:"hitRateFormula"`
	Overall            CacheBucketStats            `json:"overall"`
	RunColdStart       CacheBucketStats            `json:"runColdStart"`
	TaskFirstTurn      CacheBucketStats            `json:"taskFirstTurn"`
	WarmPrefork        CacheBucketStats            `json:"warmPrefork"`
	ForkFirstTurn      CacheBucketStats            `json:"forkFirstTurn"`
	ArmSubsequentTurns CacheBucketStats            `json:"armSubsequentTurns"`
	ByArm              map[string]CacheBucketStats `json:"byArm"`
}

func computeHaikuCacheBreakdown(ledger []LedgerEntry) *Stage1CacheBreakdown {
	out := &Stage1CacheBreakdown{
		HitRateFormula: "cache_read_input_tokens / (input_tokens + cache_read_input_tokens + cache_creation_input_tokens)",
		ByArm:          map[string]CacheBucketStats{},
	}
	firstSettled := true
	for _, e := range ledger {
		if e.Status != ledgerCompleted || e.ObservedUsage == nil {
			continue
		}
		u := *e.ObservedUsage
		out.Overall.add(u)
		if firstSettled {
			out.RunColdStart.add(u)
			firstSettled = false
		}
		if e.Branch == "prefork" {
			if e.Step <= 1 {
				out.TaskFirstTurn.add(u)
			} else {
				out.WarmPrefork.add(u)
			}
		} else {
			if e.Step <= 1 {
				out.ForkFirstTurn.add(u)
			} else {
				out.ArmSubsequentTurns.add(u)
			}
		}
		armStats := out.ByArm[e.Branch]
		armStats.add(u)
		out.ByArm[e.Branch] = armStats
	}
	return out
}

// jsonStringsContain reports whether any decoded JSON string (key or value)
// contains s, so an escaped spelling such as \u002d cannot hide a reflected
// credential from a raw byte search.
func jsonStringsContain(raw []byte, s string) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		return false
	}
	var walk func(any) bool
	walk = func(v any) bool {
		switch t := v.(type) {
		case string:
			return strings.Contains(t, s)
		case []any:
			for _, e := range t {
				if walk(e) {
					return true
				}
			}
		case map[string]any:
			for k, e := range t {
				if strings.Contains(k, s) || walk(e) {
					return true
				}
			}
		}
		return false
	}
	return walk(v)
}

// Project only public blocks and trusted fixture usage; the native envelope
// never reaches the executor, and HTTP errors never authorize settlement.
func projectStage1HaikuResponse(status int, contentType string, raw []byte, model, credential string) ([]byte, *ProviderUsage, error) {
	media, _, err := mime.ParseMediaType(contentType)
	if err != nil || media != "application/json" {
		return nil, nil, errors.New("HAIKU_RESPONSE_NOT_JSON")
	}
	if credential == "" || bytes.Contains(raw, []byte(credential)) || jsonStringsContain(raw, credential) {
		return nil, nil, errors.New("HAIKU_RESPONSE_CREDENTIAL_REFLECTION")
	}
	top, err := parseObject(raw)
	if err != nil {
		return nil, nil, errMeterUsage
	}
	observed, faults := haikuUsageStrict(top["usage"])
	u := stage1HaikuCounts(observed)
	if status != http.StatusOK {
		return nil, u, errors.New("HAIKU_HTTP_BILLING_UNCONFIRMED")
	}
	if len(faults) > 0 || u == nil {
		return nil, u, errMeterUsage
	}
	// The request disables thinking; billed thinking means the declared arm
	// configuration did not take effect and is not settled as a normal turn.
	if observed.Thinking != nil && *observed.Thinking != 0 {
		return nil, u, errors.New("HAIKU_THINKING_NOT_DISABLED")
	}
	str := func(obj map[string]json.RawMessage, key string) string {
		var val string
		_ = json.Unmarshal(obj[key], &val)
		return val
	}
	if str(top, "model") != model {
		return nil, u, errMeterModel
	}
	private := func(obj map[string]json.RawMessage) bool {
		for _, key := range preflightHiddenFieldNames {
			if _, present := obj[key]; present {
				return true
			}
		}
		return obj["signature"] != nil
	}
	if str(top, "type") != "message" || str(top, "role") != "assistant" || (top["error"] != nil && string(top["error"]) != "null") || private(top) {
		return nil, u, ErrProtocolViolation
	}
	var blocks []json.RawMessage
	if json.Unmarshal(top["content"], &blocks) != nil {
		return nil, u, ErrProtocolViolation
	}
	if len(blocks) == 0 {
		return nil, u, haikuContentFault(HaikuFaultContentEmpty)
	}
	// Pass 1 (whole-response fail-closed pre-scan): inspect EVERY block before
	// any arm-local haikuContentFault can settle. A malformed earlier block
	// (e.g. bad discriminator, unknown field, invalid tool args) must NEVER
	// mask a hidden reasoning block, private field, signature, or unknown
	// semantic block later in the same response.
	parsedBlocks := make([]map[string]json.RawMessage, len(blocks))
	blockTypes := make([]string, len(blocks))
	for i, rawBlock := range blocks {
		block, err := parseObject(rawBlock)
		if err != nil || private(block) {
			return nil, u, ErrProtocolViolation
		}
		blockType, ok := haikuJSONString(block["type"])
		if !ok || (blockType != "text" && blockType != "tool_use") {
			// Invalid discriminator, thinking, redacted_thinking, server-tool,
			// and any unknown block types are not public replayable content
			// and may carry hidden reasoning or unmetered work: halt.
			return nil, u, ErrProtocolViolation
		}
		if blockType == "tool_use" && hasHiddenToolArgKey(block["input"]) {
			// Hidden/private keys inside tool_use.input are never allowed to be
			// masked by earlier arm-local content faults: fail closed.
			return nil, u, ErrProtocolViolation
		}
		parsedBlocks[i] = block
		blockTypes[i] = blockType
	}
	var text strings.Builder
	message := OpenAIMessage{Role: "assistant"}
	seen := make(map[string]bool)
	schemas := openAIToolSchemas(StandardOpenAITools(nil))
	for i, block := range parsedBlocks {
		switch blockTypes[i] {
		case "text":
			// Match Core provider/anthropic/wire.go (responseToProtocol): legal
			// text and tool_use blocks may appear in any order; validate every
			// text block's shape and string value and concatenate public text.
			if code := haikuBlockShape("text", block); code != "" {
				return nil, u, haikuContentFault(code)
			}
			val, ok := haikuJSONString(block["text"])
			if !ok {
				return nil, u, haikuContentFault(HaikuFaultTextNotString)
			}
			text.WriteString(val)
		case "tool_use":
			if code := haikuBlockShape("tool_use", block); code != "" {
				return nil, u, haikuContentFault(code)
			}
			id, idOK := haikuJSONString(block["id"])
			name, nameOK := haikuJSONString(block["name"])
			if !idOK || !nameOK {
				return nil, u, haikuContentFault(HaikuFaultToolUseIDOrNameInvalid)
			}
			if !toolCallIDPattern.MatchString(id) {
				return nil, u, haikuContentFault(HaikuFaultToolIDInvalid)
			}
			if seen[id] {
				return nil, u, haikuContentFault(HaikuFaultToolIDDuplicate)
			}
			if _, enabled := schemas[name]; !enabled {
				return nil, u, haikuContentFault(HaikuFaultToolDisabled)
			}
			// L1 protocol & security validation: reject non-object input,
			// duplicate JSON keys, hidden keys, and unprojectable nesting here.
			// L2 per-tool schema mismatches (missing required, extra key, wrong
			// type) are passed through so IsolatedToolRuntime returns a standard
			// ToolDispositionUnsupportedCapability ToolResult without side effects.
			canonicalArgs, l1Fault, protoErr := validateToolArgsObjectL1(block["input"])
			if protoErr {
				return nil, u, ErrProtocolViolation
			}
			if l1Fault != "" {
				return nil, u, haikuContentFault(l1Fault)
			}
			seen[id] = true
			message.ToolCalls = append(message.ToolCalls, OpenAIToolCall{ID: id, Type: "function", Function: OpenAIFunctionCall{Name: name, Arguments: string(canonicalArgs)}})
		}
	}
	message.Content = text.String()
	// Avoid replaying pure-whitespace filler alongside tool calls, while
	// keeping all meaningful observable text intact.
	if len(message.ToolCalls) > 0 && strings.TrimSpace(message.Content) == "" {
		message.Content = ""
	}
	stopReason, ok := haikuJSONString(top["stop_reason"])
	if !ok {
		return nil, u, haikuContentFault(HaikuFaultStopReasonUnexpected)
	}
	var finish string
	switch stopReason {
	case "tool_use":
		if len(message.ToolCalls) == 0 {
			return nil, u, haikuContentFault(HaikuFaultToolUseWithoutCalls)
		}
		finish = "tool_calls"
	case "end_turn", "stop_sequence":
		if len(message.ToolCalls) > 0 {
			return nil, u, haikuContentFault(HaikuFaultEndTurnWithCalls)
		}
		if strings.TrimSpace(message.Content) == "" {
			return nil, u, haikuContentFault(HaikuFaultEndTurnEmptyText)
		}
		finish = "stop"
	case "max_tokens", "model_context_window_exceeded":
		if len(message.ToolCalls) > 0 {
			return nil, u, haikuContentFault(HaikuFaultMaxTokensWithCalls)
		}
		if strings.TrimSpace(message.Content) == "" {
			return nil, u, haikuContentFault(HaikuFaultEndTurnEmptyText)
		}
		finish = "length"
	case "refusal":
		return nil, u, haikuContentFault(HaikuFaultStopReasonRefusal)
	default:
		return nil, u, haikuContentFault(HaikuFaultStopReasonUnexpected)
	}
	body, err := json.Marshal(map[string]any{"model": model, "choices": []map[string]any{{"index": 0, "finish_reason": finish, "message": message}},
		"usage": map[string]int64{"prompt_tokens": u.Prompt, "completion_tokens": u.Completion, "cached_tokens": u.Cached}})
	if err != nil || len(body) > MaxBodyBytes {
		return nil, u, ErrProtocolViolation
	}
	return body, u, nil
}

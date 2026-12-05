package exp002r

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
	coreopenai "github.com/edynasty/LumenCortex/provider/openai"
)

// Closed fixed-enum arm-local DeepSeek L1 content fault codes (settled billing,
// ends only the current arm; NEVER echoes raw text, tool args, or secrets).
const (
	DeepSeekFaultInvalidFinishReason   = "DEEPSEEK_CONTENT_INVALID_FINISH_REASON"
	DeepSeekFaultToolIDInvalid         = "DEEPSEEK_CONTENT_TOOL_ID_INVALID"
	DeepSeekFaultToolIDDuplicate       = "DEEPSEEK_CONTENT_TOOL_ID_DUPLICATE"
	DeepSeekFaultToolDisabled          = "DEEPSEEK_CONTENT_TOOL_DISABLED"
	DeepSeekFaultToolArgsNotObject     = "DEEPSEEK_CONTENT_TOOL_ARGS_NOT_OBJECT"
	DeepSeekFaultToolArgsDuplicateKey  = "DEEPSEEK_CONTENT_TOOL_ARGS_DUPLICATE_KEY"
	DeepSeekFaultToolArgsUnprojectable = "DEEPSEEK_CONTENT_TOOL_ARGS_UNPROJECTABLE"
	DeepSeekFaultToolCallsEmpty        = "DEEPSEEK_CONTENT_TOOL_CALLS_EMPTY"
	DeepSeekFaultUnexpectedToolCalls   = "DEEPSEEK_CONTENT_UNEXPECTED_TOOL_CALLS"
	DeepSeekFaultEmptyFinalText        = "DEEPSEEK_CONTENT_EMPTY_FINAL_TEXT"
	DeepSeekFaultLegacyFunctionCall    = "DEEPSEEK_CONTENT_LEGACY_FUNCTION_CALL"
	DeepSeekFaultMalformedDSMLStop     = "DEEPSEEK_CONTENT_MALFORMED_DSML_STOP"
	DeepSeekFaultToolCallTypeInvalid   = "DEEPSEEK_CONTENT_TOOL_CALL_TYPE_INVALID"
)

func isKnownDeepSeekContentFault(code string) bool {
	switch code {
	case DeepSeekFaultInvalidFinishReason,
		DeepSeekFaultToolIDInvalid,
		DeepSeekFaultToolIDDuplicate,
		DeepSeekFaultToolDisabled,
		DeepSeekFaultToolArgsNotObject,
		DeepSeekFaultToolArgsDuplicateKey,
		DeepSeekFaultToolArgsUnprojectable,
		DeepSeekFaultToolCallsEmpty,
		DeepSeekFaultUnexpectedToolCalls,
		DeepSeekFaultEmptyFinalText,
		DeepSeekFaultLegacyFunctionCall,
		DeepSeekFaultMalformedDSMLStop,
		DeepSeekFaultToolCallTypeInvalid:
		return true
	default:
		return false
	}
}

type deepSeekContentFaultError struct {
	code string
}

func (e deepSeekContentFaultError) Error() string {
	if e.code == "" {
		return errDeepSeekContent.Error()
	}
	return e.code
}

func (e deepSeekContentFaultError) Unwrap() error { return errDeepSeekContent }

func deepSeekContentFault(code string) error {
	return deepSeekContentFaultError{code: code}
}

func extractDeepSeekContentFault(err error) string {
	var fe deepSeekContentFaultError
	if errors.As(err, &fe) && fe.code != "" {
		return fe.code
	}
	return errDeepSeekContent.Error()
}

func mapL1ToolArgFaultToDeepSeek(l1Fault string) string {
	switch l1Fault {
	case HaikuFaultToolArgsDuplicateKey:
		return DeepSeekFaultToolArgsDuplicateKey
	case HaikuFaultToolArgsUnprojectable:
		return DeepSeekFaultToolArgsUnprojectable
	default:
		return DeepSeekFaultToolArgsNotObject
	}
}

var (
	errDeepSeekSwitchToJSONDecode = errors.New("deepseek_switch_to_core_json_decode")
	errDeepSeekAuditAborted       = errors.New("deepseek_audit_aborted")
)

// deepSeekAuditingRoundTripper wraps a pinned TLS transport and plugs into LC
// Core's provider/openai.Client. It captures the exact wire request/response
// bytes on the single HTTP attempt so EXP-002-R can enforce strict SSE/JSON
// completeness, model locking, hidden-reasoning isolation, and credential
// reflection checks while reusing 100% of Core's SSE parser and tool-call
// fragment aggregator.
type deepSeekAuditingRoundTripper struct {
	mu                  sync.Mutex
	transport           http.RoundTripper
	credential          string
	maxResponseBytes    int64
	reqBody             []byte
	httpStatus          int
	contentType         string
	responseMedia       string
	responseMeta        map[string]string
	rawRespBody         []byte
	redirectRefused     bool
	oversized           bool
	credentialReflected bool
	mediaUnsupported    bool
	nonStreamingJSON    bool
	readErr             error
	transportErr        error
}

func (a *deepSeekAuditingRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	var reqBody []byte
	if req.Body != nil {
		var err error
		reqBody, err = io.ReadAll(io.LimitReader(req.Body, MaxBodyBytes+1))
		_ = req.Body.Close()
		if err != nil {
			a.mu.Lock()
			a.transportErr = err
			a.mu.Unlock()
			return nil, err
		}
		if int64(len(reqBody)) > MaxBodyBytes {
			return nil, errors.New("REQUEST_BODY_TOO_LARGE")
		}
	}
	req = req.Clone(req.Context())
	req.Body = io.NopCloser(bytes.NewReader(reqBody))
	req.GetBody = nil
	req.ContentLength = int64(len(reqBody))

	a.mu.Lock()
	a.reqBody = slices.Clone(reqBody)
	a.mu.Unlock()

	resp, err := a.transport.RoundTrip(req)
	if err != nil {
		a.mu.Lock()
		a.transportErr = err
		a.mu.Unlock()
		return nil, err
	}
	defer resp.Body.Close()

	meta := map[string]string{}
	for _, h := range []string{"Request-Id", "X-Request-Id", "X-Client-Request-Id", "X-Channel-Id", "X-Upstream-Model"} {
		vals := resp.Header.Values(h)
		if len(vals) == 1 && haikuSafeMetadata.MatchString(vals[0]) && (a.credential == "" || !strings.Contains(vals[0], a.credential)) {
			meta[strings.ToLower(h)] = vals[0]
		}
	}

	a.mu.Lock()
	a.httpStatus = resp.StatusCode
	a.contentType = resp.Header.Get("Content-Type")
	if len(meta) > 0 {
		a.responseMeta = meta
	}
	a.mu.Unlock()

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		a.mu.Lock()
		a.redirectRefused = true
		a.mu.Unlock()
		return nil, errDeepSeekAuditAborted
	}

	limit := a.maxResponseBytes
	if limit <= 0 {
		limit = MaxBodyBytes
	}
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if readErr != nil {
		a.mu.Lock()
		a.readErr = readErr
		a.mu.Unlock()
		return nil, readErr
	}
	if int64(len(raw)) > limit {
		a.mu.Lock()
		a.oversized = true
		a.mu.Unlock()
		return nil, errDeepSeekAuditAborted
	}
	if a.credential != "" && (bytes.Contains(raw, []byte(a.credential)) || jsonStringsContain(raw, a.credential)) {
		a.mu.Lock()
		a.credentialReflected = true
		a.mu.Unlock()
		return nil, errDeepSeekAuditAborted
	}

	media, _, merr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	a.mu.Lock()
	a.rawRespBody = raw
	a.responseMedia = media
	a.mu.Unlock()

	if resp.StatusCode != http.StatusOK {
		return nil, errDeepSeekAuditAborted
	}
	if merr != nil {
		a.mu.Lock()
		a.mediaUnsupported = true
		a.mu.Unlock()
		return nil, errDeepSeekAuditAborted
	}
	switch media {
	case "text/event-stream":
		cloned := *resp
		cloned.Body = io.NopCloser(bytes.NewReader(raw))
		return &cloned, nil
	case "application/json":
		a.mu.Lock()
		a.nonStreamingJSON = true
		a.mu.Unlock()
		return nil, errDeepSeekSwitchToJSONDecode
	default:
		a.mu.Lock()
		a.mediaUnsupported = true
		a.mu.Unlock()
		return nil, errDeepSeekAuditAborted
	}
}

type staticResponseRoundTripper struct {
	status      int
	contentType string
	body        []byte
}

func (s staticResponseRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	hdr := make(http.Header)
	hdr.Set("Content-Type", s.contentType)
	return &http.Response{
		StatusCode: s.status,
		Status:     fmt.Sprintf("%d %s", s.status, http.StatusText(s.status)),
		Header:     hdr,
		Body:       io.NopCloser(bytes.NewReader(s.body)),
	}, nil
}

// deepSeekArmEchoStore holds LC Core protocol.Echo values strictly in running
// RAM for the active experimental arm's current tool turn (Owner Thinking-Enabled
// Cognitive Experiment boundary):
//   - Never serializable (MarshalJSON / MarshalText fail closed with ErrEchoNotSerializable).
//   - Keyed strictly by arm scope (stage/taskID/arm), so arms never share Echo.
//   - Aligned by both message index and public assistant fingerprint, and only
//     replayed for assistant messages strictly after the last user message
//     (matching LC Core's run-memory Echo turn scope).
//   - Zeroed and deleted immediately when the arm finishes or the run stops.
type deepSeekEchoEntry struct {
	msgIndex    int
	fingerprint string
	echo        protocol.Echo
}

type deepSeekArmEchoStore struct {
	mu     sync.Mutex
	closed bool
	arms   map[string][]deepSeekEchoEntry
}

func newDeepSeekArmEchoStore() *deepSeekArmEchoStore {
	return &deepSeekArmEchoStore{arms: make(map[string][]deepSeekEchoEntry)}
}

func (s *deepSeekArmEchoStore) MarshalJSON() ([]byte, error) {
	return nil, protocol.ErrEchoNotSerializable
}

func (s *deepSeekArmEchoStore) MarshalText() ([]byte, error) {
	return nil, protocol.ErrEchoNotSerializable
}

func (s *deepSeekArmEchoStore) String() string {
	return "deepseek_arm_echo_store(in-memory-only)"
}

func deepSeekAssistantFingerprint(m OpenAIMessage) string {
	h := sha256.New()
	fmt.Fprintf(h, "r%d:%s;c%d:%s;t%d:", len(m.Role), m.Role, len(m.Content), m.Content, len(m.ToolCalls))
	for _, tc := range m.ToolCalls {
		fmt.Fprintf(h, "i%d:%s;y%d:%s;n%d:%s;a%d:%s;",
			len(tc.ID), tc.ID,
			len(tc.Type), tc.Type,
			len(tc.Function.Name), tc.Function.Name,
			len(tc.Function.Arguments), tc.Function.Arguments,
		)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func cloneProtocolEcho(e protocol.Echo) protocol.Echo {
	if e.IsZero() {
		return protocol.Echo{}
	}
	return protocol.NewEcho(e.Kind(), e.Data(), e.Tokens())
}

func clearProtocolEcho(e *protocol.Echo) {
	if e == nil || e.IsZero() {
		return
	}
	clear(e.Data())
	*e = protocol.Echo{}
}

func clearEchoSlice(echos []protocol.Echo) {
	for i := range echos {
		clearProtocolEcho(&echos[i])
	}
}

func (s *deepSeekArmEchoStore) Store(scope string, msgIndex int, msg OpenAIMessage, echo protocol.Echo) {
	if s == nil || scope == "" || msgIndex < 0 || msg.Role != "assistant" ||
		echo.IsZero() || echo.Kind() != config.ReasoningEchoContent {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	entry := deepSeekEchoEntry{
		msgIndex:    msgIndex,
		fingerprint: deepSeekAssistantFingerprint(msg),
		echo:        cloneProtocolEcho(echo),
	}
	if s.arms == nil {
		s.arms = make(map[string][]deepSeekEchoEntry)
	}
	list := s.arms[scope]
	for i := range list {
		if list[i].msgIndex == msgIndex {
			clearProtocolEcho(&list[i].echo)
			list[i] = entry
			s.arms[scope] = list
			return
		}
	}
	s.arms[scope] = append(list, entry)
}

func (s *deepSeekArmEchoStore) BuildRequestEcho(scope string, msgs []OpenAIMessage) []protocol.Echo {
	if s == nil || scope == "" || len(msgs) == 0 {
		return nil
	}
	lastUserIdx := -1
	for i, m := range msgs {
		if m.Role == "user" {
			lastUserIdx = i
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	entries := s.arms[scope]
	if len(entries) == 0 {
		return nil
	}
	out := make([]protocol.Echo, len(msgs))
	anyEcho := false
	for _, entry := range entries {
		if entry.msgIndex <= lastUserIdx || entry.msgIndex < 0 || entry.msgIndex >= len(msgs) {
			continue
		}
		m := msgs[entry.msgIndex]
		if m.Role != "assistant" || entry.echo.IsZero() || entry.echo.Kind() != config.ReasoningEchoContent {
			continue
		}
		if deepSeekAssistantFingerprint(m) != entry.fingerprint {
			continue
		}
		out[entry.msgIndex] = cloneProtocolEcho(entry.echo)
		anyEcho = true
	}
	if !anyEcho {
		return nil
	}
	return out
}

func (s *deepSeekArmEchoStore) ClearArm(scope string) {
	if s == nil || scope == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entries := s.arms[scope]
	for i := range entries {
		clearProtocolEcho(&entries[i].echo)
	}
	delete(s.arms, scope)
}

func (s *deepSeekArmEchoStore) ClearAll() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for scope, entries := range s.arms {
		for i := range entries {
			clearProtocolEcho(&entries[i].echo)
		}
		delete(s.arms, scope)
	}
}

// CloseAndClear permanently seals the store against further insertions (e.g.
// from an in-flight response finishing after proxy Stop or internal halt) and
// zeroes every retained Echo buffer in RAM.
func (s *deepSeekArmEchoStore) CloseAndClear() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for scope, entries := range s.arms {
		for i := range entries {
			clearProtocolEcho(&entries[i].echo)
		}
		delete(s.arms, scope)
	}
	s.arms = nil
}

func (s *deepSeekArmEchoStore) ActiveArmCount() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.arms)
}

func (s *deepSeekArmEchoStore) ActiveEntryCount() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	total := 0
	for _, entries := range s.arms {
		total += len(entries)
	}
	return total
}

// openAIChatRequestToCoreProtocol translates an EXP-002-R OpenAIChatRequest
// into LC Core's protocol.ProviderRequest, forwarding thinking effort and
// in-memory Core Echo aligned to current-turn assistant messages.
func openAIChatRequestToCoreProtocol(in OpenAIChatRequest, reqEcho []protocol.Echo) protocol.ProviderRequest {
	msgs := make([]protocol.Message, 0, len(in.Messages))
	for _, m := range in.Messages {
		pm := protocol.Message{
			Role:       m.Role,
			Content:    m.Content,
			Name:       m.Name,
			ToolCallID: m.ToolCallID,
		}
		for _, tc := range m.ToolCalls {
			pm.ToolCalls = append(pm.ToolCalls, protocol.ToolCall{
				ID:        tc.ID,
				Name:      tc.Function.Name,
				Arguments: json.RawMessage(tc.Function.Arguments),
			})
		}
		msgs = append(msgs, pm)
	}
	tools := make([]protocol.ToolSpec, 0, len(in.Tools))
	for _, td := range in.Tools {
		tools = append(tools, protocol.ToolSpec{
			Name:        td.Function.Name,
			Description: td.Function.Description,
			Parameters:  td.Function.Parameters,
		})
	}
	effort := string(config.EffortNone)
	if in.Thinking.Type == ThinkingEnabled {
		effort = in.ReasoningEffort
	}
	return protocol.ProviderRequest{
		Messages:        msgs,
		Echo:            reqEcho,
		Tools:           tools,
		Temperature:     in.Temperature,
		MaxTokens:       in.MaxTokens,
		ReasoningEffort: effort,
	}
}

// buildDeepSeekCoreWirePreview builds the exact outbound streaming JSON payload
// (without in-memory Echo) that LC Core's provider/openai.Client sends to Sub2API.
func buildDeepSeekCoreWirePreview(in OpenAIChatRequest) ([]byte, error) {
	return buildDeepSeekCoreWirePreviewWithEcho(in, nil)
}

// buildDeepSeekCoreWirePreviewWithEcho builds the exact outbound streaming JSON
// payload (including aligned in-memory Echo when provided) with zero network calls.
func buildDeepSeekCoreWirePreviewWithEcho(in OpenAIChatRequest, reqEcho []protocol.Echo) ([]byte, error) {
	var captured []byte
	var oversized bool
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		raw, err := io.ReadAll(io.LimitReader(req.Body, MaxBodyBytes+1))
		_ = req.Body.Close()
		if err != nil {
			return nil, err
		}
		if len(raw) > MaxBodyBytes {
			oversized = true
			return nil, errors.New("REQUEST_BODY_TOO_LARGE")
		}
		captured = raw
		return nil, errors.New("preview_only_no_network")
	})
	client, err := coreopenai.New(coreopenai.Config{
		Endpoint:         "https://preview.invalid/v1/chat/completions",
		Model:            in.Model,
		HTTPClient:       &http.Client{Transport: rt},
		DisableStreaming: false,
		MaxResponseBytes: MaxBodyBytes,
		ReasoningFormat:  config.ReasoningDeepSeek,
		ReasoningEcho:    config.ReasoningEchoContent,
	})
	if err != nil {
		return nil, err
	}
	_, _ = client.Complete(context.Background(), openAIChatRequestToCoreProtocol(in, reqEcho))
	if oversized {
		return nil, errors.New("REQUEST_BODY_TOO_LARGE")
	}
	if len(captured) == 0 {
		return nil, errors.New("DEEPSEEK_WIRE_PREVIEW_FAILED")
	}
	return captured, nil
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

type deepSeekWireAudit struct {
	ReportedModel        string
	ModelMatched         bool
	SawDone                  bool
	SawFinishReason          bool
	UsageSeenAtOrAfterFinish bool
	NonZeroReasoningUsage    bool
	EarlierUsageInvalid      bool
	ConflictingUsageEvents   bool
	InvalidToolCallType      bool
	HiddenToolArgKey         bool
	FinishReason             string
	StreamErrorEvent         bool
	MalformedChunk           bool
	LegacyFunctionCall       bool
	CredentialReflected      bool
	RawUsage                 json.RawMessage
	OffendingRawUsage        json.RawMessage
	StrippedHiddenFields     []PreflightStrippedField
	ChunkCount               int
	UsedSSE                  bool
}

func deepSeekDeltaHasPayload(subObj map[string]json.RawMessage) bool {
	for k, rawVal := range subObj {
		v := bytes.TrimSpace(rawVal)
		if len(v) == 0 || bytes.Equal(v, []byte("null")) {
			continue
		}
		switch k {
		case "content", "refusal", "role", "reasoning_content":
			var s string
			if json.Unmarshal(v, &s) != nil || s != "" {
				return true
			}
		case "tool_calls":
			var arr []json.RawMessage
			if json.Unmarshal(v, &arr) != nil || len(arr) > 0 {
				return true
			}
		default:
			return true
		}
	}
	return false
}

func hasHiddenToolArgKeyAny(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	if hasHiddenToolArgKey(json.RawMessage(s)) {
		return true
	}
	dec := json.NewDecoder(strings.NewReader(s))
	for {
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return false
		}
		if hasHiddenToolArgKey(val) {
			return true
		}
	}
}

func auditDeepSeekToolCalls(
	rawCalls json.RawMessage,
	isDelta bool,
	seenIndices, seenFuncType map[int64]bool,
	seenToolID map[int64]string,
	rawToolArgs map[int64]*strings.Builder,
	indexRawToolArgs map[int64]*strings.Builder,
	completedArgs *[]string,
	audit *deepSeekWireAudit,
) {
	if bytes.Equal(bytes.TrimSpace(rawCalls), []byte("null")) {
		return
	}
	var calls []json.RawMessage
	if json.Unmarshal(rawCalls, &calls) != nil {
		audit.InvalidToolCallType = true
		if hasHiddenToolArgKey(rawCalls) {
			audit.HiddenToolArgKey = true
		}
		return
	}
	for i, rawCall := range calls {
		obj, err := parseObject(rawCall)
		if err != nil {
			audit.InvalidToolCallType = true
			if hasHiddenToolArgKey(rawCall) {
				audit.HiddenToolArgKey = true
			}
			continue
		}
		if hidden := inspectDeepSeekHiddenFields(obj); len(hidden) > 0 {
			audit.StrippedHiddenFields = append(audit.StrippedHiddenFields, hidden...)
		}
		idx := int64(i)
		if rawIdx, ok := obj["index"]; ok && !bytes.Equal(bytes.TrimSpace(rawIdx), []byte("null")) {
			n, ok := nonNegInt(rawIdx)
			if !ok {
				audit.InvalidToolCallType = true
			} else if isDelta {
				idx = n
			}
		}
		if seenIndices != nil {
			seenIndices[idx] = true
		}
		if isDelta && seenToolID != nil && rawToolArgs != nil {
			if rawID, hasID := obj["id"]; hasID && !bytes.Equal(bytes.TrimSpace(rawID), []byte("null")) {
				var callID string
				if json.Unmarshal(rawID, &callID) == nil && callID != "" {
					if prev := seenToolID[idx]; prev != "" && prev != callID {
						if prevSB := rawToolArgs[idx]; prevSB != nil && prevSB.Len() > 0 && completedArgs != nil {
							*completedArgs = append(*completedArgs, prevSB.String())
						}
						rawToolArgs[idx] = &strings.Builder{}
					}
					seenToolID[idx] = callID
				}
			}
		}
		if rawFn, hasFn := obj["function"]; hasFn && !bytes.Equal(bytes.TrimSpace(rawFn), []byte("null")) {
			if fnObj, ferr := parseObject(rawFn); ferr == nil {
				if hidden := inspectDeepSeekHiddenFields(fnObj); len(hidden) > 0 {
					audit.StrippedHiddenFields = append(audit.StrippedHiddenFields, hidden...)
				}
				if rawArgs, hasArgs := fnObj["arguments"]; hasArgs && !bytes.Equal(bytes.TrimSpace(rawArgs), []byte("null")) {
					var argStr string
					if json.Unmarshal(rawArgs, &argStr) == nil {
						if hasHiddenToolArgKeyAny(argStr) {
							audit.HiddenToolArgKey = true
						}
						if isDelta && rawToolArgs != nil {
							sb := rawToolArgs[idx]
							if sb == nil {
								sb = &strings.Builder{}
								rawToolArgs[idx] = sb
							}
							sb.WriteString(argStr)
						}
						if isDelta && indexRawToolArgs != nil {
							idxSB := indexRawToolArgs[idx]
							if idxSB == nil {
								idxSB = &strings.Builder{}
								indexRawToolArgs[idx] = idxSB
							}
							idxSB.WriteString(argStr)
						}
					} else if hasHiddenToolArgKey(rawArgs) {
						audit.HiddenToolArgKey = true
					}
				}
			} else if hasHiddenToolArgKey(rawFn) {
				audit.HiddenToolArgKey = true
			}
		}
		rawType, hasType := obj["type"]
		if !hasType || bytes.Equal(bytes.TrimSpace(rawType), []byte("null")) {
			if !isDelta {
				audit.InvalidToolCallType = true
			}
			continue
		}
		var typ string
		if json.Unmarshal(rawType, &typ) != nil || typ != "function" {
			audit.InvalidToolCallType = true
			continue
		}
		if seenFuncType != nil {
			seenFuncType[idx] = true
		}
	}
}

func auditDeepSeekRawSSE(raw []byte, expectedModel, credential string, thinkingEnabled bool) deepSeekWireAudit {
	audit := deepSeekWireAudit{UsedSSE: true}
	reader := bufio.NewReader(bytes.NewReader(raw))
	modelMismatch := false
	seenToolIndices := map[int64]bool{}
	seenToolFuncType := map[int64]bool{}
	seenToolID := map[int64]string{}
	rawToolArgs := map[int64]*strings.Builder{}
	indexRawToolArgs := map[int64]*strings.Builder{}
	var completedArgs []string
	var joinedReasoning []byte
	var joinedDeltaContent []byte
	var joinedMessageContent []byte
	var prevUsage *ProviderUsage
	var prevRawUsage json.RawMessage
	defer func() {
		clear(joinedReasoning)
		clear(joinedDeltaContent)
		clear(joinedMessageContent)
	}()
	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			trimmed := strings.TrimSpace(line)
			switch {
			case trimmed == "", strings.HasPrefix(trimmed, ":"):
				// SSE keepalive/comment or event separator.
			case strings.HasPrefix(trimmed, "event:"):
				evName := strings.TrimSpace(strings.TrimPrefix(trimmed, "event:"))
				if strings.EqualFold(evName, "error") {
					audit.StreamErrorEvent = true
				}
			case strings.HasPrefix(trimmed, "id:"), strings.HasPrefix(trimmed, "retry:"):
				// Standard SSE metadata lines.
			case strings.HasPrefix(trimmed, "data:"):
				payload := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
				if payload == "" {
					// Empty data line.
				} else if payload == "[DONE]" {
					if audit.SawDone {
						// Duplicate [DONE] violates single-terminator SSE framing.
						audit.MalformedChunk = true
					}
					audit.SawDone = true
				} else if audit.SawDone {
					// Trailing non-empty data after [DONE] violates stream framing.
					audit.MalformedChunk = true
				} else {
					alreadyFinished := audit.SawFinishReason
					alreadyHadFinalUsage := audit.UsageSeenAtOrAfterFinish
					audit.ChunkCount++
					if credential != "" && (strings.Contains(payload, credential) || jsonStringsContain([]byte(payload), credential)) {
						audit.CredentialReflected = true
					}
					obj, perr := parseObject([]byte(payload))
					if perr != nil {
						audit.MalformedChunk = true
						continue
					}
					if errField, ok := obj["error"]; ok && !bytes.Equal(bytes.TrimSpace(errField), []byte("null")) {
						audit.StreamErrorEvent = true
					}
					if rawModel, ok := obj["model"]; ok && !bytes.Equal(bytes.TrimSpace(rawModel), []byte("null")) {
						var m string
						if json.Unmarshal(rawModel, &m) != nil {
							modelMismatch = true
						} else if m != "" {
							if audit.ReportedModel == "" && haikuSafeMetadata.MatchString(m) {
								audit.ReportedModel = m
							}
							if m != expectedModel {
								modelMismatch = true
							} else {
								audit.ModelMatched = true
							}
						}
					}
					if hidden := inspectDeepSeekHiddenFields(obj); len(hidden) > 0 {
						audit.StrippedHiddenFields = append(audit.StrippedHiddenFields, hidden...)
					}
					if rawChoices, ok := obj["choices"]; ok && !bytes.Equal(bytes.TrimSpace(rawChoices), []byte("null")) {
						var choices []json.RawMessage
						if json.Unmarshal(rawChoices, &choices) != nil {
							audit.MalformedChunk = true
						} else if len(choices) > 1 {
							audit.MalformedChunk = true
						} else if len(choices) == 1 {
							cObj, cerr := parseObject(choices[0])
							if cerr != nil {
								audit.MalformedChunk = true
							} else {
								if hidden := inspectDeepSeekHiddenFields(cObj); len(hidden) > 0 {
									audit.StrippedHiddenFields = append(audit.StrippedHiddenFields, hidden...)
								}
								if idxRaw, hasIdx := cObj["index"]; hasIdx && !bytes.Equal(bytes.TrimSpace(idxRaw), []byte("null")) {
									if idx, ok := nonNegInt(idxRaw); !ok || idx != 0 {
										audit.MalformedChunk = true
									}
								}
								if frRaw, hasFR := cObj["finish_reason"]; hasFR && !bytes.Equal(bytes.TrimSpace(frRaw), []byte("null")) {
									var fr string
									if json.Unmarshal(frRaw, &fr) != nil {
										audit.MalformedChunk = true
									} else if fr != "" {
										if audit.SawFinishReason {
											audit.MalformedChunk = true
										}
										audit.SawFinishReason = true
										audit.FinishReason = fr
									}
								}
								for _, subKey := range []string{"delta", "message"} {
									if subRaw, hasSub := cObj[subKey]; hasSub && !bytes.Equal(bytes.TrimSpace(subRaw), []byte("null")) {
										subObj, serr := parseObject(subRaw)
										if serr != nil {
											audit.MalformedChunk = true
											continue
										}
										allowRC := thinkingEnabled && subKey == "delta"
										if hidden := inspectDeepSeekHiddenFieldsWithMode(subObj, allowRC); len(hidden) > 0 {
											audit.StrippedHiddenFields = append(audit.StrippedHiddenFields, hidden...)
										}
										if allowRC {
											if rawRC, hasRC := subObj["reasoning_content"]; hasRC && !bytes.Equal(bytes.TrimSpace(rawRC), []byte("null")) {
												var s string
												if json.Unmarshal(rawRC, &s) != nil {
													audit.MalformedChunk = true
												} else if credential != "" && len(s) > 0 {
													joinedReasoning = append(joinedReasoning, s...)
												}
											}
										}
										if rawContent, hasContent := subObj["content"]; hasContent && !bytes.Equal(bytes.TrimSpace(rawContent), []byte("null")) {
											var s string
											if json.Unmarshal(rawContent, &s) != nil {
												audit.MalformedChunk = true
											} else if credential != "" && len(s) > 0 {
												if subKey == "delta" {
													joinedDeltaContent = append(joinedDeltaContent, s...)
												} else {
													joinedMessageContent = append(joinedMessageContent, s...)
												}
											}
										}
										if rawRole, hasRole := subObj["role"]; hasRole && !bytes.Equal(bytes.TrimSpace(rawRole), []byte("null")) {
											var s string
											if json.Unmarshal(rawRole, &s) != nil {
												audit.MalformedChunk = true
											}
										}
										if (alreadyFinished || alreadyHadFinalUsage) && deepSeekDeltaHasPayload(subObj) {
											audit.MalformedChunk = true
										}
										if fc, hasFC := subObj["function_call"]; hasFC && !bytes.Equal(bytes.TrimSpace(fc), []byte("null")) {
											audit.LegacyFunctionCall = true
										}
										if tcRaw, hasTC := subObj["tool_calls"]; hasTC {
											auditDeepSeekToolCalls(tcRaw, subKey == "delta", seenToolIndices, seenToolFuncType, seenToolID, rawToolArgs, indexRawToolArgs, &completedArgs, &audit)
										}
									}
								}
							}
						}
					}
					if rawUsage, ok := obj["usage"]; ok && !bytes.Equal(bytes.TrimSpace(rawUsage), []byte("null")) {
						obs, pu, _, faults := parseDeepSeekUsageStrict(rawUsage)
						if obs != nil && obs.Reasoning != nil && *obs.Reasoning != 0 {
							audit.NonZeroReasoningUsage = true
						}
						if len(faults) > 0 || pu == nil {
							audit.EarlierUsageInvalid = true
							if len(audit.OffendingRawUsage) == 0 {
								audit.OffendingRawUsage = slices.Clone(rawUsage)
							}
						} else {
							if prevUsage != nil {
								regressed := pu.Prompt < prevUsage.Prompt ||
									pu.Completion < prevUsage.Completion ||
									pu.Extra < prevUsage.Extra ||
									pu.Total < prevUsage.Total ||
									pu.Cached < prevUsage.Cached ||
									pu.Reasoning < prevUsage.Reasoning
								contradicted := pu.Prompt == prevUsage.Prompt && pu.Completion == prevUsage.Completion && *pu != *prevUsage
								if regressed || contradicted {
									audit.ConflictingUsageEvents = true
									if len(audit.OffendingRawUsage) == 0 {
										audit.OffendingRawUsage = slices.Clone(prevRawUsage)
									}
								}
							}
							uCopy := *pu
							prevUsage = &uCopy
							prevRawUsage = slices.Clone(rawUsage)
						}
						audit.RawUsage = slices.Clone(rawUsage)
						audit.UsageSeenAtOrAfterFinish = audit.SawFinishReason
					}
				}
			default:
				// Unexpected non-SSE payload line in a text/event-stream response.
				audit.MalformedChunk = true
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			audit.MalformedChunk = true
			break
		}
	}
	for idx := range seenToolIndices {
		if !seenToolFuncType[idx] {
			audit.InvalidToolCallType = true
		}
	}
	for _, args := range completedArgs {
		if hasHiddenToolArgKeyAny(args) {
			audit.HiddenToolArgKey = true
		}
		if credential != "" && (strings.Contains(args, credential) || jsonStringsContain([]byte(args), credential)) {
			audit.CredentialReflected = true
		}
	}
	for _, sb := range rawToolArgs {
		s := sb.String()
		if hasHiddenToolArgKeyAny(s) {
			audit.HiddenToolArgKey = true
		}
		if credential != "" && (strings.Contains(s, credential) || jsonStringsContain([]byte(s), credential)) {
			audit.CredentialReflected = true
		}
	}
	for _, sb := range indexRawToolArgs {
		s := sb.String()
		if hasHiddenToolArgKeyAny(s) {
			audit.HiddenToolArgKey = true
		}
		if credential != "" && (strings.Contains(s, credential) || jsonStringsContain([]byte(s), credential)) {
			audit.CredentialReflected = true
		}
	}
	if credential != "" {
		credBytes := []byte(credential)
		if bytes.Contains(joinedReasoning, credBytes) ||
			bytes.Contains(joinedDeltaContent, credBytes) ||
			bytes.Contains(joinedMessageContent, credBytes) {
			audit.CredentialReflected = true
		}
	}
	if modelMismatch {
		audit.ModelMatched = false
	}
	return audit
}

func auditDeepSeekRawJSON(raw []byte, expectedModel, credential string, thinkingEnabled bool) deepSeekWireAudit {
	audit := deepSeekWireAudit{UsedSSE: false}
	if credential != "" && (bytes.Contains(raw, []byte(credential)) || jsonStringsContain(raw, credential)) {
		audit.CredentialReflected = true
	}
	top, err := parseObject(raw)
	if err != nil {
		audit.MalformedChunk = true
		return audit
	}
	audit.ChunkCount = 1
	if errField, ok := top["error"]; ok && !bytes.Equal(bytes.TrimSpace(errField), []byte("null")) {
		audit.StreamErrorEvent = true
	}
	var m string
	if json.Unmarshal(top["model"], &m) == nil {
		if haikuSafeMetadata.MatchString(m) {
			audit.ReportedModel = m
		}
		audit.ModelMatched = (m == expectedModel)
	}
	if hidden := inspectDeepSeekHiddenFields(top); len(hidden) > 0 {
		audit.StrippedHiddenFields = append(audit.StrippedHiddenFields, hidden...)
	}
	if rawUsage, ok := top["usage"]; ok && !bytes.Equal(bytes.TrimSpace(rawUsage), []byte("null")) {
		audit.RawUsage = slices.Clone(rawUsage)
	}
	var choices []json.RawMessage
	if json.Unmarshal(top["choices"], &choices) != nil || len(choices) != 1 {
		audit.MalformedChunk = true
		return audit
	}
	cObj, err := parseObject(choices[0])
	if err != nil {
		audit.MalformedChunk = true
		return audit
	}
	if hidden := inspectDeepSeekHiddenFields(cObj); len(hidden) > 0 {
		audit.StrippedHiddenFields = append(audit.StrippedHiddenFields, hidden...)
	}
	if idx, ok := nonNegInt(cObj["index"]); !ok || idx != 0 {
		audit.MalformedChunk = true
		return audit
	}
	var fr string
	if json.Unmarshal(cObj["finish_reason"], &fr) != nil || fr == "" {
		audit.MalformedChunk = true
		return audit
	}
	audit.SawFinishReason = true
	audit.FinishReason = fr
	audit.SawDone = true
	audit.UsageSeenAtOrAfterFinish = len(audit.RawUsage) > 0

	msgObj, err := parseObject(cObj["message"])
	if err != nil {
		audit.MalformedChunk = true
		return audit
	}
	if hidden := inspectDeepSeekHiddenFieldsWithMode(msgObj, thinkingEnabled); len(hidden) > 0 {
		audit.StrippedHiddenFields = append(audit.StrippedHiddenFields, hidden...)
	}
	if thinkingEnabled {
		if rawRC, hasRC := msgObj["reasoning_content"]; hasRC && !bytes.Equal(bytes.TrimSpace(rawRC), []byte("null")) {
			var s string
			if json.Unmarshal(rawRC, &s) != nil {
				audit.MalformedChunk = true
			}
		}
	}
	if rawContent, hasContent := msgObj["content"]; hasContent && !bytes.Equal(bytes.TrimSpace(rawContent), []byte("null")) {
		var s string
		if json.Unmarshal(rawContent, &s) != nil {
			audit.MalformedChunk = true
		}
	}
	if rawRole, hasRole := msgObj["role"]; hasRole && !bytes.Equal(bytes.TrimSpace(rawRole), []byte("null")) {
		var s string
		if json.Unmarshal(rawRole, &s) != nil {
			audit.MalformedChunk = true
		}
	}
	if fc, ok := msgObj["function_call"]; ok && !bytes.Equal(bytes.TrimSpace(fc), []byte("null")) {
		audit.LegacyFunctionCall = true
	}
	if tcRaw, ok := msgObj["tool_calls"]; ok {
		auditDeepSeekToolCalls(tcRaw, false, nil, nil, nil, nil, nil, nil, &audit)
	}
	return audit
}

type deepSeekBridgeResult struct {
	HTTPStatus           int
	ResponseMedia        string
	UsedSSE              bool
	ResponseMetadata     map[string]string
	ReportedModel        string
	FinishReason         string
	ProjectedBody        []byte
	Usage                *ProviderUsage
	ObservedUsage        *DeepSeekPreflightUsage
	UsageKeys            []string
	UsageFaults          []string
	UsageAnomalyFlags    []string
	StrippedHiddenFields []PreflightStrippedField
	Message              OpenAIMessage
	ToolCallCount        int
	OutboundRequestBytes []byte
	Echo                 protocol.Echo `json:"-"` // in-memory run memory ONLY; never persisted or logged
	EchoObserved         bool
	EchoBytes            int
}

// executeDeepSeekViaCoreProvider executes one DeepSeek OpenAI Chat Completions
// request through LC Core's production provider/openai.Client (SSE streaming
// with stream_options.include_usage=true and Core Echo replay when thinking is
// enabled, plus audited JSON fallback), enforcing every EXP-002-R security,
// completeness, hidden-reasoning boundary, usage, and L1/L2/L3 invariant.
func executeDeepSeekViaCoreProvider(
	ctx context.Context,
	endpoint *url.URL,
	transport http.RoundTripper,
	credential string,
	expectedModel string,
	projectedModel string,
	reqID string,
	expTag string,
	in OpenAIChatRequest,
	reqEcho []protocol.Echo,
	allowedTools []string,
	maxOutputTokens int,
	timeout time.Duration,
) (out deepSeekBridgeResult, err error) {
	var coreResp protocol.ProviderResponse
	var coreErr error
	defer func() {
		if err != nil {
			clearProtocolEcho(&out.Echo)
			clearProtocolEcho(&coreResp.Echo)
		}
	}()
	if endpoint == nil || transport == nil || credential == "" {
		return out, ErrUntrustedUpstream
	}
	if len(allowedTools) == 0 {
		allowedTools = StandardToolNames()
	}
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	thinkingEnabled := in.Thinking.Type == ThinkingEnabled

	auditRT := &deepSeekAuditingRoundTripper{
		transport:        transport,
		credential:       credential,
		maxResponseBytes: MaxBodyBytes,
	}
	headers := map[string]string{}
	if reqID != "" {
		headers["X-Request-ID"] = reqID
	}
	if expTag != "" {
		headers["X-Exp-Tag"] = expTag
	}
	httpClient := &http.Client{
		Transport: auditRT,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return ErrUntrustedUpstream
		},
	}
	coreClient, err := coreopenai.New(coreopenai.Config{
		Endpoint:         endpoint.String(),
		APIKey:           credential,
		Model:            in.Model,
		HTTPClient:       httpClient,
		Headers:          headers,
		DisableStreaming: false,
		MaxResponseBytes: MaxBodyBytes,
		ReasoningFormat:  config.ReasoningDeepSeek,
		ReasoningEcho:    config.ReasoningEchoContent,
		RequestTimeout:   timeout,
	})
	if err != nil {
		return out, err
	}

	protoReq := openAIChatRequestToCoreProtocol(in, reqEcho)
	coreResp, coreErr = coreClient.Complete(ctx, protoReq)

	auditRT.mu.Lock()
	out.HTTPStatus = auditRT.httpStatus
	out.ResponseMedia = auditRT.responseMedia
	out.ResponseMetadata = auditRT.responseMeta
	out.OutboundRequestBytes = auditRT.reqBody
	rawResp := auditRT.rawRespBody
	redirectRefused := auditRT.redirectRefused
	oversized := auditRT.oversized
	credReflected := auditRT.credentialReflected
	mediaUnsupported := auditRT.mediaUnsupported
	nonStreamingJSON := auditRT.nonStreamingJSON
	readErr := auditRT.readErr
	transportErr := auditRT.transportErr
	auditRT.mu.Unlock()

	if credReflected {
		return out, errors.New("DEEPSEEK_RESPONSE_CREDENTIAL_REFLECTION")
	}
	if redirectRefused {
		return out, errors.New("REDIRECT_REFUSED")
	}
	if oversized {
		return out, errors.New("UPSTREAM_RESPONSE_OVERSIZED")
	}
	if transportErr != nil {
		return out, transportErr
	}
	if readErr != nil {
		return out, readErr
	}
	if out.HTTPStatus != http.StatusOK {
		// Best-effort non-fatal usage extraction if error response happens to carry JSON usage.
		if len(rawResp) > 0 && out.ResponseMedia == "application/json" {
			if top, perr := parseObject(rawResp); perr == nil && top["usage"] != nil {
				obs, u, keys, faults := parseDeepSeekUsageStrict(top["usage"])
				out.ObservedUsage, out.Usage, out.UsageKeys, out.UsageFaults = obs, u, keys, faults
			}
		}
		return out, errors.New("DEEPSEEK_HTTP_BILLING_UNCONFIRMED")
	}
	if mediaUnsupported {
		return out, errors.New("DEEPSEEK_RESPONSE_UNSUPPORTED_MEDIA_TYPE")
	}

	// If server replied with application/json, decode the exact captured bytes
	// through LC Core's provider/openai.Client non-streaming path (zero network).
	if nonStreamingJSON {
		jsonClient, jerr := coreopenai.New(coreopenai.Config{
			Endpoint:         endpoint.String(),
			APIKey:           credential,
			Model:            in.Model,
			HTTPClient:       &http.Client{Transport: staticResponseRoundTripper{status: http.StatusOK, contentType: "application/json", body: rawResp}},
			DisableStreaming: true,
			MaxResponseBytes: MaxBodyBytes,
			ReasoningFormat:  config.ReasoningDeepSeek,
			ReasoningEcho:    config.ReasoningEchoContent,
		})
		if jerr != nil {
			return out, jerr
		}
		coreResp, coreErr = jsonClient.Complete(ctx, protoReq)
	}

	// Audit the exact captured wire bytes for EXP-002-R invariants.
	var wireAudit deepSeekWireAudit
	if nonStreamingJSON {
		wireAudit = auditDeepSeekRawJSON(rawResp, expectedModel, credential, thinkingEnabled)
	} else {
		wireAudit = auditDeepSeekRawSSE(rawResp, expectedModel, credential, thinkingEnabled)
	}
	if wireAudit.CredentialReflected || assembledResponseContainsCredential(coreResp, credential) {
		return out, errors.New("DEEPSEEK_RESPONSE_CREDENTIAL_REFLECTION")
	}
	out.UsedSSE = wireAudit.UsedSSE
	out.ReportedModel = wireAudit.ReportedModel
	out.FinishReason = wireAudit.FinishReason
	out.StrippedHiddenFields = wireAudit.StrippedHiddenFields
	out.ToolCallCount = len(coreResp.Message.ToolCalls)
	// Safe non-sensitive Echo metadata is populated before usage/protocol early
	// returns so diagnostics still observe Echo presence/size on usage faults,
	// while out.Echo itself is ONLY assigned after all security checks pass and
	// defer zeroes coreResp.Echo on any error.
	if thinkingEnabled && !coreResp.Echo.IsZero() && coreResp.Echo.Kind() == config.ReasoningEchoContent && len(coreResp.Echo.Data()) > 0 {
		out.EchoObserved = true
		out.EchoBytes = len(coreResp.Echo.Data())
	}

	// Usage audit runs early so confirmed usage is preserved on arm-local faults.
	if len(wireAudit.RawUsage) > 0 {
		obs, pu, keys, faults := parseDeepSeekUsageStrict(wireAudit.RawUsage)
		if pu != nil {
			pu.UsedSSE = wireAudit.UsedSSE
		}
		out.ObservedUsage = obs
		out.Usage = pu
		out.UsageKeys = keys
		out.UsageFaults = faults
		if obs != nil {
			out.UsageAnomalyFlags = slices.Clone(obs.UsageAnomalyFlags)
		}
	}
	if wireAudit.ConflictingUsageEvents {
		if !slices.Contains(out.UsageFaults, "conflicting_sse_usage_events") {
			out.UsageFaults = append(out.UsageFaults, "conflicting_sse_usage_events")
		}
		if len(wireAudit.OffendingRawUsage) > 0 {
			if offObs, _, offKeys, _ := parseDeepSeekUsageStrict(wireAudit.OffendingRawUsage); offObs != nil {
				out.ObservedUsage = offObs
				out.UsageKeys = offKeys
				out.UsageAnomalyFlags = slices.Clone(offObs.UsageAnomalyFlags)
			}
		}
		out.Usage = nil
	}
	if wireAudit.EarlierUsageInvalid {
		if !slices.Contains(out.UsageFaults, "earlier_sse_usage_invalid") {
			out.UsageFaults = append(out.UsageFaults, "earlier_sse_usage_invalid")
		}
		if len(wireAudit.OffendingRawUsage) > 0 {
			offObs, _, offKeys, offFaults := parseDeepSeekUsageStrict(wireAudit.OffendingRawUsage)
			if offObs != nil {
				out.ObservedUsage = offObs
				out.UsageAnomalyFlags = slices.Clone(offObs.UsageAnomalyFlags)
			}
			if len(offKeys) > 0 {
				out.UsageKeys = offKeys
			}
			for _, f := range offFaults {
				if !slices.Contains(out.UsageFaults, f) {
					out.UsageFaults = append(out.UsageFaults, f)
				}
			}
		}
		out.Usage = nil
	}
	if len(out.UsageFaults) > 0 {
		out.Usage = nil
	}

	// Strict fail-closed protocol/security checks (NEVER settled as arm-local):
	if wireAudit.StreamErrorEvent {
		return out, errors.New("DEEPSEEK_STREAM_ERROR_EVENT")
	}
	if wireAudit.MalformedChunk || wireAudit.ChunkCount == 0 {
		return out, errors.New("DEEPSEEK_STREAM_MALFORMED")
	}
	if wireAudit.UsedSSE && (!wireAudit.SawDone || !wireAudit.SawFinishReason) {
		return out, errors.New("DEEPSEEK_STREAM_INCOMPLETE_MISSING_TERMINATOR")
	}
	if !wireAudit.ModelMatched {
		return out, errMeterModel
	}
	if !thinkingEnabled && wireAudit.NonZeroReasoningUsage {
		return out, errors.New("DEEPSEEK_THINKING_NOT_DISABLED")
	}
	if wireAudit.EarlierUsageInvalid || wireAudit.ConflictingUsageEvents || len(out.UsageFaults) > 0 || out.ObservedUsage == nil || out.Usage == nil {
		out.Usage = nil
		return out, errMeterUsage
	}
	if wireAudit.UsedSSE && !wireAudit.UsageSeenAtOrAfterFinish {
		return out, errors.New("DEEPSEEK_STREAM_INCOMPLETE_MISSING_TERMINATOR")
	}
	if !thinkingEnabled && out.ObservedUsage.Reasoning != nil && *out.ObservedUsage.Reasoning != 0 {
		return out, errors.New("DEEPSEEK_THINKING_NOT_DISABLED")
	}
	if len(wireAudit.StrippedHiddenFields) > 0 {
		return out, errors.New("DEEPSEEK_HIDDEN_REASONING_DETECTED")
	}
	if !thinkingEnabled {
		if !coreResp.Echo.IsZero() || coreResp.Echo.Kind() != "" || len(coreResp.Echo.Data()) > 0 {
			out.StrippedHiddenFields = []PreflightStrippedField{{Name: "reasoning_content", Bytes: len(coreResp.Echo.Data())}}
			return out, errors.New("DEEPSEEK_HIDDEN_REASONING_DETECTED")
		}
	} else if !coreResp.Echo.IsZero() || coreResp.Echo.Kind() != "" || len(coreResp.Echo.Data()) > 0 {
		if coreResp.Echo.Kind() != config.ReasoningEchoContent {
			return out, errors.New("DEEPSEEK_HIDDEN_REASONING_DETECTED")
		}
		out.Echo = coreResp.Echo
		out.EchoObserved = true
		out.EchoBytes = len(coreResp.Echo.Data())
	}
	if wireAudit.HiddenToolArgKey {
		return out, errors.New("DEEPSEEK_HIDDEN_REASONING_DETECTED")
	}
	if maxOutputTokens > 0 && out.Usage.Completion > int64(maxOutputTokens) {
		return out, errors.New("OBSERVED_OUTPUT_EXCEEDED_MAX_TOKENS")
	}
	if maxOutputTokens > 0 && out.Usage.Extra > int64(deepseekExtraReserveMax) {
		return out, errors.New("OBSERVED_EXTRA_TOKENS_EXCEEDED_RESERVATION")
	}

	if coreErr != nil {
		var pErr *protocol.ProviderError
		if errors.As(coreErr, &pErr) && pErr.Reason == protocol.ReasonMalformedResponse {
			if strings.Contains(pErr.Error(), "malformed tool-call delimiters") {
				return out, deepSeekContentFault(DeepSeekFaultMalformedDSMLStop)
			}
			if wireAudit.InvalidToolCallType {
				return out, deepSeekContentFault(DeepSeekFaultToolCallTypeInvalid)
			}
		}
		return out, errors.New("DEEPSEEK_CORE_PROVIDER_ERROR")
	}

	// Cross-check Core wire usage against strict EXP-002-R usage audit.
	if coreResp.Usage.PromptTokens != out.Usage.Prompt || coreResp.Usage.CompletionTokens != out.Usage.Completion {
		return out, errMeterUsage
	}

	// Pass 1 (whole-response fail-closed pre-scan): inspect every tool call's
	// arguments for hidden/private keys at any nesting depth before any
	// arm-local content fault can settle.
	for _, tc := range coreResp.Message.ToolCalls {
		if hasHiddenToolArgKey(tc.Arguments) {
			return out, errors.New("DEEPSEEK_HIDDEN_REASONING_DETECTED")
		}
	}
	if wireAudit.LegacyFunctionCall {
		return out, deepSeekContentFault(DeepSeekFaultLegacyFunctionCall)
	}
	if wireAudit.InvalidToolCallType {
		return out, deepSeekContentFault(DeepSeekFaultToolCallTypeInvalid)
	}

	// Pass 2 (L1 structural validation on Core-assembled tool calls; L2 schema
	// validation happens in IsolatedToolRuntime.Execute with zero side effects).
	schemas := openAIToolSchemas(StandardOpenAITools(allowedTools))
	seen := make(map[string]bool, len(coreResp.Message.ToolCalls))
	wireCalls := make([]OpenAIToolCall, 0, len(coreResp.Message.ToolCalls))
	for _, tc := range coreResp.Message.ToolCalls {
		if !toolCallIDPattern.MatchString(tc.ID) {
			return out, deepSeekContentFault(DeepSeekFaultToolIDInvalid)
		}
		if seen[tc.ID] {
			return out, deepSeekContentFault(DeepSeekFaultToolIDDuplicate)
		}
		if _, enabled := schemas[tc.Name]; !enabled {
			return out, deepSeekContentFault(DeepSeekFaultToolDisabled)
		}
		canonicalArgs, l1Fault, protoErr := validateToolArgsObjectL1(tc.Arguments)
		if protoErr {
			return out, errors.New("DEEPSEEK_HIDDEN_REASONING_DETECTED")
		}
		if l1Fault != "" {
			return out, deepSeekContentFault(mapL1ToolArgFaultToDeepSeek(l1Fault))
		}
		seen[tc.ID] = true
		wireCalls = append(wireCalls, OpenAIToolCall{
			ID:   tc.ID,
			Type: "function",
			Function: OpenAIFunctionCall{
				Name:      tc.Name,
				Arguments: string(canonicalArgs),
			},
		})
	}

	content := coreResp.Message.Content
	if len(wireCalls) > 0 && strings.TrimSpace(content) == "" {
		content = ""
	}
	finish := coreResp.FinishReason
	out.FinishReason = finish
	switch finish {
	case "tool_calls":
		if len(wireCalls) == 0 {
			return out, deepSeekContentFault(DeepSeekFaultToolCallsEmpty)
		}
	case "stop", "length":
		if len(wireCalls) > 0 {
			return out, deepSeekContentFault(DeepSeekFaultUnexpectedToolCalls)
		}
		if strings.TrimSpace(content) == "" {
			return out, deepSeekContentFault(DeepSeekFaultEmptyFinalText)
		}
	default:
		return out, deepSeekContentFault(DeepSeekFaultInvalidFinishReason)
	}

	out.Message = OpenAIMessage{
		Role:      "assistant",
		Content:   content,
		ToolCalls: wireCalls,
	}
	projectedUsage := map[string]any{
		"prompt_tokens":     out.Usage.Prompt,
		"completion_tokens": out.Usage.Completion,
		"total_tokens":      out.Usage.Total,
	}
	if out.Usage.Extra > 0 {
		projectedUsage["extra_tokens"] = out.Usage.Extra
	}
	if out.Usage.CacheCounterObserved {
		projectedUsage["cached_tokens"] = out.Usage.Cached
		projectedUsage["prompt_tokens_details"] = map[string]int64{
			"cached_tokens": out.Usage.Cached,
		}
	}
	if out.ObservedUsage != nil && out.ObservedUsage.Reasoning != nil {
		projectedUsage["completion_tokens_details"] = map[string]int64{
			"reasoning_tokens": *out.ObservedUsage.Reasoning,
		}
	}
	body, err := json.Marshal(map[string]any{
		"model": projectedModel,
		"choices": []map[string]any{{
			"index":         0,
			"finish_reason": finish,
			"message":       out.Message,
		}},
		"usage": projectedUsage,
	})
	if err != nil || len(body) > MaxBodyBytes {
		return out, ErrProtocolViolation
	}
	out.ProjectedBody = body
	return out, nil
}

func assembledResponseContainsCredential(resp protocol.ProviderResponse, credential string) bool {
	if credential == "" {
		return false
	}
	if strings.Contains(resp.Message.Content, credential) || bytes.Contains(resp.Echo.Data(), []byte(credential)) {
		return true
	}
	for _, tc := range resp.Message.ToolCalls {
		if strings.Contains(tc.ID, credential) || strings.Contains(tc.Name, credential) ||
			bytes.Contains(tc.Arguments, []byte(credential)) || jsonStringsContain(tc.Arguments, credential) {
			return true
		}
	}
	return false
}

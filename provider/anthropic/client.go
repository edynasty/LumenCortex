package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/edynasty/LumenCortex/internal/diag"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/provider/internal/retryafter"
	"github.com/edynasty/LumenCortex/provider/internal/sessioncache"
	"github.com/edynasty/LumenCortex/provider/internal/sse"
	"github.com/edynasty/LumenCortex/provider/internal/wireerror"
)

const (
	defaultMaxResponseBytes          = int64(8 << 20)
	defaultPostTerminalDrainTimeout  = 250 * time.Millisecond
	defaultPostTerminalDrainMaxBytes = int64(4 << 10)
)

var errPostTerminalDrainTimeout = errors.New("post-terminal EOF drain timed out")

type Config struct {
	Endpoint string
	BaseURL  string
	APIKey   string
	Model    string
	// HTTPClient replaces the default client. Its Timeout is the caller's business: the factory
	// sets none, because the request and idle timeouts live in the adapter and classify as
	// availability.
	HTTPClient       *http.Client
	Headers          map[string]string
	DisableStreaming bool
	MaxResponseBytes int64
	// MaxTokensDefault is the max_tokens sent when a request carries none (the API requires the
	// field): the model's resolved output limit. 0 means config.DefaultOutput.
	MaxTokensDefault int
	// ReasoningFormat is the model's reasoning.format: "" (the package default) is the budget
	// encoding, config.ReasoningAdaptive is adaptive thinking. Any other value is refused when a
	// request is built.
	ReasoningFormat string
	// PromptCache is the explicit off/5m/1h cache policy for this client.
	PromptCache string
	// RequestTimeout caps each HTTP attempt from send to the last byte; 0 means no cap.
	RequestTimeout time.Duration
	// IdleTimeout ends an attempt that receives nothing for this long: before the headers and
	// between body reads during Phase 0. 0 means no idle cap.
	IdleTimeout time.Duration
	// PostTerminalDrainTimeout bounds Phase 2 EOF drain after message_stop.
	// Non-resettable absolute timer; 0 uses defaultPostTerminalDrainTimeout (250ms).
	PostTerminalDrainTimeout time.Duration
	// PostTerminalDrainMaxBytes bounds Phase 2 EOF drain bytes (including framer-buffered bytes).
	// 0 uses defaultPostTerminalDrainMaxBytes (4 KiB).
	PostTerminalDrainMaxBytes int64
}

type Client struct {
	endpoint                  string
	apiKey                    string
	model                     string
	httpClient                *http.Client
	headers                   map[string]string
	stream                    bool
	maxResponseBytes          int64
	maxTokensDefault          int
	reasoningFormat           string
	cacheTTL                  string
	cacheOff                  bool
	requestTimeout            time.Duration
	idleTimeout               time.Duration
	postTerminalDrainTimeout  time.Duration
	postTerminalDrainMaxBytes int64
	// secrets are the credential values this client sends, redacted from every error text built
	// from what the server returned.
	secrets []string
	// outputLimit is the model's configured limit.output, 0 when unconfigured: a request asking for
	// more is refused before it is sent, and the unconfigured default is never treated as a limit.
	outputLimit int
}

// TimeoutError reports an attempt that outlived its request or idle timeout. It deliberately has
// no Unwrap: it must never be taken for the run's own cancellation, which is what a derived
// context's context.Canceled would look like (design F2).
type TimeoutError struct {
	// Kind is "idle" or "request".
	Kind  string
	After time.Duration
}

func (e *TimeoutError) Error() string {
	return fmt.Sprintf("provider %s timeout after %s", e.Kind, e.After)
}

// ErrNoEndpoint is returned by New when neither Endpoint nor BaseURL is set.
var ErrNoEndpoint = errors.New("provider has no endpoint or baseURL: set providers.<id>.settings.baseURL or endpoint")

type HTTPError struct {
	StatusCode int
	Status     string
	Body       string
	RetryAfter time.Duration
	rejection  protocol.Reason
}

func (e *HTTPError) Error() string {
	if strings.TrimSpace(e.Body) == "" {
		return fmt.Sprintf("provider HTTP %d: %s", e.StatusCode, e.Status)
	}
	return fmt.Sprintf("provider HTTP %d: %s: %s", e.StatusCode, e.Status, e.Body)
}

func New(cfg Config) (*Client, error) {
	if strings.TrimSpace(cfg.Model) == "" {
		return nil, errors.New("model is required")
	}
	endpoint := strings.TrimSpace(cfg.Endpoint)
	if endpoint == "" {
		base := strings.TrimSpace(cfg.BaseURL)
		if strings.Trim(base, "/") == "" {
			// There is no default URL: a client without a destination would otherwise send its
			// credential and the transcript to a host the operator never named.
			return nil, ErrNoEndpoint
		}
		u, err := url.Parse(base)
		if err != nil || u.Host == "" {
			return nil, errors.New("invalid provider baseURL: expected http or https URL")
		}
		endpoint = u.JoinPath("v1/messages").String()
	}
	if !strings.HasPrefix(endpoint, "http://") && !strings.HasPrefix(endpoint, "https://") {
		return nil, errors.New("endpoint must use http or https")
	}
	maxResponseBytes := cfg.MaxResponseBytes
	if maxResponseBytes <= 0 {
		maxResponseBytes = defaultMaxResponseBytes
	}
	postTerminalDrainTimeout := cfg.PostTerminalDrainTimeout
	if postTerminalDrainTimeout <= 0 {
		postTerminalDrainTimeout = defaultPostTerminalDrainTimeout
	}
	postTerminalDrainMaxBytes := cfg.PostTerminalDrainMaxBytes
	if postTerminalDrainMaxBytes <= 0 {
		postTerminalDrainMaxBytes = defaultPostTerminalDrainMaxBytes
	}
	cacheTTL, err := normalizeCacheTTL(cfg.PromptCache)
	if err != nil {
		return nil, err
	}
	maxTokensDefault := cfg.MaxTokensDefault
	headers := map[string]string{}
	for key, value := range cfg.Headers {
		headers[key] = value
	}
	return &Client{
		endpoint:                  endpoint,
		apiKey:                    cfg.APIKey,
		model:                     cfg.Model,
		httpClient:                sessioncache.NoRedirect(cfg.HTTPClient),
		headers:                   headers,
		stream:                    !cfg.DisableStreaming,
		maxResponseBytes:          maxResponseBytes,
		maxTokensDefault:          maxTokensDefault,
		reasoningFormat:           strings.TrimSpace(cfg.ReasoningFormat),
		cacheTTL:                  cacheTTL,
		cacheOff:                  strings.EqualFold(strings.TrimSpace(cfg.PromptCache), "off"),
		requestTimeout:            cfg.RequestTimeout,
		idleTimeout:               cfg.IdleTimeout,
		postTerminalDrainTimeout:  postTerminalDrainTimeout,
		postTerminalDrainMaxBytes: postTerminalDrainMaxBytes,
		secrets:                   errorSecrets(cfg.APIKey, headers),
	}, nil
}

// errorSecrets lists the credentials a client sends, longest first: the API key and the value of
// every configured header whose name is secret-shaped (diag.IsSecretKey: Authorization, x-api-key,
// …), with the credential after its scheme ("Bearer <token>"). anthropic-version, content-type and
// other headers are not credentials and are left alone.
func errorSecrets(apiKey string, headers map[string]string) []string {
	var secrets []string
	add := func(value string) {
		if value = strings.TrimSpace(value); value != "" {
			secrets = append(secrets, value)
		}
	}
	add(apiKey)
	for name, value := range headers {
		if !diag.IsSecretKey(name) && !sessioncache.IsAffinityHeader(name) {
			continue
		}
		add(value)
		if _, credential, ok := strings.Cut(strings.TrimSpace(value), " "); ok {
			add(credential)
		}
	}
	// A whole value goes before the token inside it, so "Bearer <token>" is redacted in one piece.
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
	return secrets
}

// redact replaces every credential the client sends in text a server returned: a gateway or a
// logging proxy may echo the request's key back in an error body or a stream error event.
func (c *Client) redact(text string) string {
	for _, secret := range c.secrets {
		text = strings.ReplaceAll(text, secret, diag.Redacted)
	}
	return text
}

func (c *Client) Model() string { return c.model }

// Complete sends one request: one HTTP attempt. It never retries; the agent loop owns retrying, so
// every attempt is admitted, recorded and logged there. Every error it returns is a
// *protocol.ProviderError: the adapter classifies, the loop only reads the class.
func (c *Client) Complete(ctx context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	if err := ctx.Err(); err != nil {
		return protocol.ProviderResponse{}, &protocol.ProviderError{Class: protocol.ClassCancelled, PreSend: true, Err: err}
	}
	response, err := c.completeOnce(ctx, req)
	if err == nil {
		return response, nil
	}
	failure := classify(ctx, err)
	if len(req.Echo) > 0 {
		// Reflected request bodies may include entire signed thinking blocks.
		var timeout *TimeoutError
		if ctx.Err() != nil {
			failure.Err = ctx.Err()
		} else if !errors.As(err, &timeout) {
			failure.Err = errors.New("Messages request failed; upstream detail withheld")
		}
	}
	return protocol.ProviderResponse{}, failure
}

// capacityMarkers are the fragments of a 400 body that say the request exceeded the model's
// context: the phrases the API uses, and the generic ones a gateway in front of it may use.
var capacityMarkers = []string{
	"prompt is too long",
	"input length and `max_tokens` exceed context limit",
	"context_length_exceeded", "maximum context length", "context length exceeded", "too many tokens",
}

func classify(ctx context.Context, err error) *protocol.ProviderError {
	observedOut := 0
	var obs *observedOutputError
	if errors.As(err, &obs) {
		observedOut = obs.observedOutEst
	}
	// Non-success headers settle the HTTP outcome. A later deadline while
	// draining its diagnostic body must not turn a refusal into failover.
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) && ctx.Err() != nil {
		var bad *badRequestError
		return &protocol.ProviderError{
			Class:                        protocol.ClassCancelled,
			PreSend:                      errors.As(err, &bad) && bad.preSend,
			ObservedOutputTokensEstimate: observedOut,
			Err:                          err,
		}
	}
	out := &protocol.ProviderError{
		ObservedOutputTokensEstimate: observedOut,
		Err:                          err,
	}
	if httpErr != nil {
		out.Status, out.RetryAfter = httpErr.StatusCode, httpErr.RetryAfter
		code, body := httpErr.StatusCode, strings.ToLower(httpErr.Body)
		switch {
		case code == http.StatusRequestEntityTooLarge:
			out.Class = protocol.ClassCapacity
		case code == http.StatusBadRequest && httpErr.rejection != "":
			out.Class, out.Reason = protocol.ClassBadRequest, httpErr.rejection
		case code == http.StatusBadRequest && containsAny(body, capacityMarkers):
			out.Class = protocol.ClassCapacity
		case code == http.StatusUnauthorized || code == http.StatusForbidden:
			out.Class = protocol.ClassAuth
		case code == http.StatusRequestTimeout:
			out.Class, out.Reason = protocol.ClassAvailability, protocol.ReasonTimeout
		case code == http.StatusConflict:
			out.Class, out.Reason = protocol.ClassAvailability, protocol.ReasonConflict
		case code == http.StatusTooManyRequests:
			out.Class, out.Reason = protocol.ClassAvailability, protocol.ReasonRateLimited
		case code == http.StatusServiceUnavailable || code == statusOverloaded:
			out.Class, out.Reason = protocol.ClassAvailability, protocol.ReasonOverloaded
		case code >= 500:
			out.Class, out.Reason = protocol.ClassAvailability, protocol.ReasonServerError
		default:
			out.Class = protocol.ClassBadRequest
		}
		return out
	}
	var (
		bodyErr   *bodyClassError
		streamErr *streamError
		bad       *badRequestError
		timeout   *TimeoutError
		malformed *malformedError
	)
	switch {
	case errors.As(err, &bodyErr):
		out.Class = bodyErr.class
		out.Reason = bodyErr.reason
		out.Diagnostic = bodyErr.diagnostic
	case errors.As(err, &streamErr):
		out.Diagnostic = streamErr.diagnostic
		switch streamErr.errType {
		case "overloaded_error":
			out.Class, out.Reason = protocol.ClassAvailability, protocol.ReasonOverloaded
		case "rate_limit_error":
			out.Class, out.Reason = protocol.ClassAvailability, protocol.ReasonRateLimited
		case "api_error":
			out.Class, out.Reason = protocol.ClassAvailability, protocol.ReasonServerError
		case "timeout_error":
			out.Class, out.Reason = protocol.ClassAvailability, protocol.ReasonTimeout
		case "authentication_error", "permission_error":
			out.Class = protocol.ClassAuth
		default:
			if containsAny(strings.ToLower(streamErr.message), capacityMarkers) {
				out.Class = protocol.ClassCapacity
			} else {
				out.Class = protocol.ClassBadRequest
			}
		}
	case errors.As(err, &bad):
		out.Class = protocol.ClassBadRequest
		out.PreSend = bad.preSend
	case errors.As(err, &timeout):
		out.Class, out.Reason = protocol.ClassAvailability, protocol.ReasonTimeout
		out.TimeoutKind = timeout.Kind
	case errors.Is(err, errStreamCut):
		out.Class, out.Reason = protocol.ClassAvailability, protocol.ReasonStreamIncomplete
	case errors.As(err, &malformed):
		out.Class, out.Reason = protocol.ClassAvailability, protocol.ReasonMalformedResponse
		out.Diagnostic = malformed.diagnostic
		out.RejectedToolUsage = malformed.rejectedToolUsage
	default:
		out.Class, out.Reason = protocol.ClassAvailability, protocol.ReasonTransport
	}
	return out
}

// statusOverloaded is the API's "overloaded" status.
const statusOverloaded = 529

type bodyClassError struct {
	class      protocol.ErrorClass
	reason     protocol.Reason
	diagnostic string
	err        error
}

func (e *bodyClassError) Error() string { return e.err.Error() }
func (e *bodyClassError) Unwrap() error { return e.err }

type observedOutputError struct {
	err            error
	observedOutEst int
}

func (e *observedOutputError) Error() string { return e.err.Error() }
func (e *observedOutputError) Unwrap() error { return e.err }

func wrapObservedOutput(err error, observedBytes int64) error {
	if err == nil || observedBytes <= 0 {
		return err
	}
	return &observedOutputError{
		err:            err,
		observedOutEst: observedOutputTokens(observedBytes),
	}
}

// malformedError is a 2xx body that is not a response: undecodable JSON, a body past the byte limit,
// a nameless tool_use block.
type malformedError struct {
	err               error
	diagnostic        string
	rejectedToolUsage *protocol.Usage
}

func (e *malformedError) Error() string { return e.err.Error() }
func (e *malformedError) Unwrap() error { return e.err }

// malformed marks err as a malformed body unless it already says more: a withheld reply stays
// bad_request and a stream error event keeps its own class.
func malformed(err error) error {
	var (
		bad    *badRequestError
		stream *streamError
		body   *bodyClassError
		malf   *malformedError
	)
	if errors.As(err, &bad) || errors.As(err, &stream) || errors.As(err, &body) || errors.As(err, &malf) {
		return err
	}
	return &malformedError{err: err}
}

func containsAny(s string, needles []string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}

// badRequestError is a request the adapter could not build or a withheld reply; retrying or failing
// over cannot help. preSend is true ONLY for local failures before httpClient.Do.
type badRequestError struct {
	err     error
	preSend bool
}

func (e *badRequestError) Error() string { return e.err.Error() }
func (e *badRequestError) Unwrap() error { return e.err }

// activityReader reports every read that returned bytes during Phase 0, which resets the idle timer.
// Once paused is set (entering Phase 2 drain), reads no longer reset idleTimeout.
type activityReader struct {
	r      io.Reader
	touch  func()
	paused *atomic.Bool
}

func (a activityReader) Read(p []byte) (int, error) {
	n, err := a.r.Read(p)
	if n > 0 && (a.paused == nil || !a.paused.Load()) {
		a.touch()
	}
	return n, err
}

// countingReader enforces maxResponseBytes across the entire streaming body.
type countingReader struct {
	r        io.Reader
	maxBytes int64
	read     int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 {
		c.read += int64(n)
		if c.read > c.maxBytes {
			return 0, malformed(fmt.Errorf("provider stream exceeded %d bytes", c.maxBytes))
		}
	}
	return n, err
}

func (c *Client) completeOnce(ctx context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	if c.outputLimit > 0 && req.MaxTokens > c.outputLimit {
		return protocol.ProviderResponse{}, &badRequestError{
			err:     fmt.Errorf("request max_tokens %d exceeds the model's configured output limit %d", req.MaxTokens, c.outputLimit),
			preSend: true,
		}
	}
	wireReq, err := requestFromProtocol(c.model, req, c.stream, c.maxTokensDefault, c.reasoningFormat)
	if err != nil {
		return protocol.ProviderResponse{}, err
	}
	cacheEnabled := !req.DisablePromptCache && !c.cacheOff
	ttl := c.cacheTTL
	if ttl == "1h" && req.OmitCacheRetention {
		ttl = "5m"
	}
	if !cacheEnabled || req.CacheAffinityOnly || !markCache(&wireReq, ttl) {
		ttl = ""
	}
	body, err := json.Marshal(wireReq)
	if err != nil {
		return protocol.ProviderResponse{}, &badRequestError{err: err, preSend: true}
	}
	// The attempt gets its own cancellable context so a timeout can cancel it with a cause. The
	// cause is read back below; the run context itself is never cancelled from here.
	attemptCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	if c.requestTimeout > 0 {
		timer := time.AfterFunc(c.requestTimeout, func() {
			cancel(&TimeoutError{Kind: "request", After: c.requestTimeout})
		})
		defer timer.Stop()
	}
	var idlePaused atomic.Bool
	touch := func() {}
	stopIdle := func() { idlePaused.Store(true) }
	if c.idleTimeout > 0 {
		idle := time.AfterFunc(c.idleTimeout, func() {
			cancel(&TimeoutError{Kind: "idle", After: c.idleTimeout})
		})
		defer idle.Stop()
		touch = func() {
			if !idlePaused.Load() {
				idle.Reset(c.idleTimeout)
			}
		}
		stopIdle = func() {
			idlePaused.Store(true)
			idle.Stop()
		}
	}
	// timeoutOr turns the error of a cancelled attempt into the timeout that cancelled it,
	// preserving any observedOutputError wrapper.
	timeoutOr := func(err error) error {
		var timeout *TimeoutError
		if ctx.Err() == nil && errors.As(context.Cause(attemptCtx), &timeout) {
			var obs *observedOutputError
			if errors.As(err, &obs) {
				return &observedOutputError{err: timeout, observedOutEst: obs.observedOutEst}
			}
			return timeout
		}
		return err
	}

	httpReq, err := http.NewRequestWithContext(attemptCtx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return protocol.ProviderResponse{}, &badRequestError{err: errors.New("invalid provider endpoint"), preSend: true}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	if c.stream {
		httpReq.Header.Set("Accept", "text/event-stream")
	}
	// The Messages API authenticates with x-api-key, never a Bearer token; configured headers are
	// applied last so a gateway in front can override any of the defaults, the version included.
	if c.apiKey != "" {
		httpReq.Header.Set("x-api-key", c.apiKey)
	}
	httpReq.Header.Set("anthropic-version", defaultAnthropicVersion)
	for key, value := range c.headers {
		if strings.EqualFold(key, "anthropic-beta") {
			httpReq.Header.Add(key, value)
		} else {
			httpReq.Header.Set(key, value)
		}
	}
	setFastMode(httpReq.Header, wireReq.Speed == "fast")
	if cacheEnabled {
		sessioncache.SetHeaders(httpReq.Header, req.CacheAffinity, "X-Claude-Code-Session-Id", "X-Session-ID")
	}

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return protocol.ProviderResponse{}, ctx.Err()
		}
		// url.Error includes the full endpoint, potentially including a gateway key.
		if ue, ok := err.(*url.Error); ok {
			err = ue.Err
		}
		text := err.Error()
		if safe := c.redact(text); safe != text {
			err = errors.New(safe)
		}
		return protocol.ProviderResponse{}, timeoutOr(err)
	}
	defer resp.Body.Close()
	touch()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return protocol.ProviderResponse{}, c.readHTTPError(resp, &wireReq, ttl)
	}
	if err := c.validateContentType(resp); err != nil {
		return protocol.ProviderResponse{}, timeoutOr(err)
	}
	reader := activityReader{r: resp.Body, touch: touch, paused: &idlePaused}
	var out protocol.ProviderResponse
	if c.stream {
		out, err = c.readStream(ctx, attemptCtx, cancel, stopIdle, reader, req.OnDelta)
	} else {
		out, err = c.readJSON(reader)
	}
	if err != nil {
		return protocol.ProviderResponse{}, timeoutOr(err)
	}
	// Models that check a thinking block against what precedes it take no thinking budget. A budgeted
	// model has no such check and needs the blocks of an open tool loop back whatever precedes them.
	if wireReq.Thinking == nil || wireReq.Thinking.Type != "enabled" {
		out.Echo = out.Echo.BoundToPrefix()
	}
	return out, nil
}

func (c *Client) validateContentType(resp *http.Response) error {
	rawCT := strings.TrimSpace(resp.Header.Get("Content-Type"))
	if rawCT == "" {
		return &malformedError{
			err:        errors.New("provider 2xx response missing Content-Type header"),
			diagnostic: protocol.DiagnosticMissingContentTypeHeader,
		}
	}
	mediaType, _, err := mime.ParseMediaType(rawCT)
	if err != nil {
		return &malformedError{
			err:        errors.New("provider 2xx response malformed Content-Type header"),
			diagnostic: protocol.DiagnosticMalformedContentTypeHeader,
		}
	}
	// ParseMediaType lowercases the type. Never echo it: case folding defeats exact credential redaction.
	isJSON := mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")
	if c.stream && mediaType == "text/event-stream" || !c.stream && isJSON {
		return nil
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if isJSON {
		if se := c.parseJSONErrorEnvelope(raw, protocol.DiagnosticWrongContentTypeJSONError); se != nil {
			return se
		}
		return &malformedError{
			err:        errors.New("provider returned non-streaming JSON for streaming request"),
			diagnostic: protocol.DiagnosticWrongContentTypeNonStreamJSON,
		}
	}
	return c.classifyNonSSEBody(string(raw), mediaType, protocol.DiagnosticWrongContentType)
}

func (c *Client) parseJSONErrorEnvelope(raw []byte, diagnostic string) *streamError {
	var wrapped struct {
		Type  string     `json:"type"`
		Error *wireError `json:"error"`
	}
	if json.Unmarshal(raw, &wrapped) == nil && wrapped.Error != nil {
		return &streamError{
			errType:    c.redact(wrapped.Error.Type),
			message:    c.redact(wrapped.Error.Message),
			diagnostic: diagnostic,
		}
	}
	return nil
}

func (c *Client) classifyNonSSEBody(snippet, mediaType, diagnostic string) error {
	redacted := c.redact(strings.TrimSpace(snippet))
	if len(redacted) > 512 {
		redacted = redacted[:512]
	}
	lower := strings.ToLower(redacted)
	reason := protocol.ReasonMalformedResponse
	switch {
	case strings.Contains(lower, "429") || strings.Contains(lower, "too many requests") || strings.Contains(lower, "rate limit"):
		reason = protocol.ReasonRateLimited
	case strings.Contains(lower, "502") || strings.Contains(lower, "503") || strings.Contains(lower, "504") ||
		strings.Contains(lower, "bad gateway") || strings.Contains(lower, "service unavailable") || strings.Contains(lower, "gateway timeout"):
		reason = protocol.ReasonServerError
	case mediaType == "text/html":
		reason = protocol.ReasonServerError
	}
	msg := fmt.Sprintf("provider returned unexpected %s body", diagnostic)
	if redacted != "" {
		msg += ": " + redacted
	}
	return &bodyClassError{
		class:      protocol.ClassAvailability,
		reason:     reason,
		diagnostic: diagnostic,
		err:        errors.New(msg),
	}
}

func (c *Client) readJSON(body io.Reader) (protocol.ProviderResponse, error) {
	limited := io.LimitReader(body, c.maxResponseBytes+1)
	raw, err := io.ReadAll(limited)
	if err != nil {
		return protocol.ProviderResponse{}, err
	}
	if int64(len(raw)) > c.maxResponseBytes {
		return protocol.ProviderResponse{}, malformed(fmt.Errorf("provider response exceeded %d bytes", c.maxResponseBytes))
	}
	var decoded struct {
		messagesResponse
		Error *wireError `json:"error"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return protocol.ProviderResponse{}, malformed(err)
	}
	if decoded.Error != nil {
		return protocol.ProviderResponse{}, &streamError{errType: c.redact(decoded.Error.Type), message: c.redact(decoded.Error.Message)}
	}
	if decoded.Content == nil {
		return protocol.ProviderResponse{}, malformed(errors.New("provider response missing message content"))
	}
	out, err := responseToProtocol(decoded.messagesResponse)
	if err != nil {
		return protocol.ProviderResponse{}, malformed(err)
	}
	return out, nil
}

// readStream reads the SSE stream via the shared bounded WHATWG SSE framer.
// message_stop ends the stream, followed by a bounded non-resettable Phase 2 EOF drain
// (250ms / 4 KiB including framer-buffered bytes). A stream ending before message_stop
// fails closed as availability/stream_incomplete. Parent cancellation is always authoritative.
func (c *Client) readStream(
	ctx context.Context,
	attemptCtx context.Context,
	cancel context.CancelCauseFunc,
	stopIdle func(),
	body io.Reader,
	onDelta func(protocol.StreamDelta),
) (protocol.ProviderResponse, error) {
	cr := &countingReader{r: body, maxBytes: c.maxResponseBytes}
	sseReader := sse.NewReader(cr, sse.Config{})
	builder := streamBuilder{maxBytes: c.maxResponseBytes, onDelta: onDelta}
	stopped := false
	eofWithoutBlankLine := false

	for !stopped {
		ev, err := sseReader.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			if ctx.Err() != nil {
				return protocol.ProviderResponse{}, wrapObservedOutput(ctx.Err(), builder.observedOutputBytes)
			}
			if errors.Is(err, sse.ErrLineTooLong) || errors.Is(err, sse.ErrEventTooLarge) {
				return protocol.ProviderResponse{}, wrapObservedOutput(malformed(err), builder.observedOutputBytes)
			}
			return protocol.ProviderResponse{}, wrapObservedOutput(err, builder.observedOutputBytes)
		}
		if !ev.HadTerminatingBlankLine {
			eofWithoutBlankLine = true
		}
		payload := strings.TrimSpace(ev.Data)
		if payload == "" {
			continue
		}
		var event streamEvent
		if decodeErr := json.Unmarshal([]byte(payload), &event); decodeErr != nil {
			if !ev.HadTerminatingBlankLine {
				return protocol.ProviderResponse{}, wrapObservedOutput(fmt.Errorf("%w: %v", errStreamCut, decodeErr), builder.observedOutputBytes)
			}
			return protocol.ProviderResponse{}, wrapObservedOutput(malformed(decodeErr), builder.observedOutputBytes)
		}
		if event.Type == "" {
			event.Type = ev.Type
		}
		if strings.EqualFold(ev.Type, "error") || event.Error != nil {
			event.Type = "error"
		}
		if event.Error != nil {
			event.Error.Type = c.redact(event.Error.Type)
			event.Error.Message = c.redact(event.Error.Message)
		}
		if applyErr := builder.apply(event); applyErr != nil {
			return protocol.ProviderResponse{}, wrapObservedOutput(malformed(applyErr), builder.observedOutputBytes)
		}
		if event.Type == "message_stop" {
			stopped = true
		}
	}

	if ctx.Err() != nil {
		return protocol.ProviderResponse{}, wrapObservedOutput(ctx.Err(), builder.observedOutputBytes)
	}
	if !stopped {
		if !sseReader.SawSSEField() && strings.TrimSpace(sseReader.NonSSEBody()) != "" {
			return protocol.ProviderResponse{}, wrapObservedOutput(
				c.classifyNonSSEBody(sseReader.NonSSEBody(), "", protocol.DiagnosticMislabeledSSEBodyError),
				builder.observedOutputBytes,
			)
		}
		return protocol.ProviderResponse{}, wrapObservedOutput(errStreamCut, builder.observedOutputBytes)
	}

	stopIdle()
	drainStatus, drainDiag := c.drainAfterTerminal(ctx, attemptCtx, cancel, sseReader)
	if ctx.Err() != nil {
		return protocol.ProviderResponse{}, wrapObservedOutput(ctx.Err(), builder.observedOutputBytes)
	}
	var extraDiags []string
	if drainDiag != "" {
		extraDiags = append(extraDiags, drainDiag)
	}
	if eofWithoutBlankLine {
		extraDiags = append(extraDiags, protocol.DiagnosticEOFWithoutTrailingBlankLine)
	}
	out, err := builder.resultWithMeta(drainStatus, extraDiags...)
	if err != nil {
		return protocol.ProviderResponse{}, wrapObservedOutput(malformed(err), builder.observedOutputBytes)
	}
	return out, nil
}

func (c *Client) drainAfterTerminal(
	ctx context.Context,
	attemptCtx context.Context,
	cancel context.CancelCauseFunc,
	sseReader *sse.Reader,
) (drainStatus string, diagnostic string) {
	if ctx.Err() != nil {
		return "", ""
	}
	drainTimer := time.AfterFunc(c.postTerminalDrainTimeout, func() {
		cancel(errPostTerminalDrainTimeout)
	})
	defer drainTimer.Stop()

	err := sseReader.Drain(c.postTerminalDrainMaxBytes)
	if ctx.Err() != nil {
		return "", ""
	}
	if err == nil {
		return protocol.DrainStatusEOFClean, ""
	}
	if errors.Is(err, sse.ErrByteLimitExceeded) {
		return protocol.DrainStatusCapExceeded, protocol.DiagnosticPostTerminalDrainCapExceeded
	}
	if errors.Is(context.Cause(attemptCtx), errPostTerminalDrainTimeout) {
		return protocol.DrainStatusTimeoutClosed, protocol.DiagnosticPostTerminalDrainTimeout
	}
	return protocol.DrainStatusTimeoutClosed, protocol.DiagnosticPostTerminalDrainTimeout
}

// readHTTPError reads the API's {type:"error",error:{type,message}} body. No credential the client
// sent reaches the error: every occurrence of one in the status or the body is redacted before the
// error is built.
func (c *Client) readHTTPError(resp *http.Response, req *messagesRequest, sentTTL string) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	// Classify before redaction: a short credential can also occur in an error code.
	var rejection protocol.Reason
	if resp.StatusCode == http.StatusBadRequest {
		if sentTTL != "" {
			field := rejectedCacheField(raw)
			if req.sentCacheField(field, sentTTL) {
				rejection = protocol.ReasonCacheUnsupported
				if field == "ttl" || strings.HasSuffix(field, ".ttl") {
					rejection = protocol.ReasonRetentionUnsupported
				}
			}
		}
		if rejection == "" && req.Speed == "fast" {
			rejection = wireerror.Sent{FastMode: true}.Rejected(raw)
		}
	}
	return &HTTPError{
		rejection:  rejection,
		StatusCode: resp.StatusCode,
		Status:     c.redact(resp.Status),
		Body:       c.redact(strings.TrimSpace(string(raw))),
		RetryAfter: retryafter.Parse(resp.Header, time.Now()),
	}
}

// The speed field and its beta token belong to the same attempt. A downgraded
// request must not reintroduce a refused token through configured headers.
func setFastMode(header http.Header, fast bool) {
	const name = "anthropic-beta"
	values := header.Values(name)
	if len(values) == 0 {
		if fast {
			header.Set(name, wireerror.FastModeBeta)
		}
		return
	}
	if !fast && len(values) == 1 && !strings.Contains(strings.ToLower(values[0]), wireerror.FastModeBeta) {
		return
	}
	var tokens []string
	for _, value := range values {
		for part := range strings.SplitSeq(value, ",") {
			token := strings.TrimSpace(part)
			if token != "" && !strings.EqualFold(token, wireerror.FastModeBeta) {
				tokens = append(tokens, token)
			}
		}
	}
	if fast {
		tokens = append(tokens, wireerror.FastModeBeta)
	}
	if len(tokens) == 0 {
		header.Del(name)
	} else {
		header.Set(name, strings.Join(tokens, ","))
	}
}

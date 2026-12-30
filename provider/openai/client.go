package openai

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
	"unicode"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/diag"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/provider/internal/retryafter"
	"github.com/edynasty/LumenCortex/provider/internal/sessioncache"
	"github.com/edynasty/LumenCortex/provider/internal/sse"
	"github.com/edynasty/LumenCortex/provider/internal/wireerror"
)

const (
	defaultMaxResponseBytes          = int64(8 << 20)
	defaultPostFinishGraceTimeout    = 1500 * time.Millisecond
	defaultPostFinishMaxBytes        = int64(64 << 10)
	defaultPostTerminalDrainTimeout  = 250 * time.Millisecond
	defaultPostTerminalDrainMaxBytes = int64(4 << 10)
)

var (
	errPostFinishGraceExpired   = errors.New("post-finish grace window expired")
	errPostTerminalDrainTimeout = errors.New("post-terminal EOF drain timed out")
)

type Config struct {
	// Responses selects the stateless Responses API instead of Chat Completions.
	Responses        bool
	PromptCache      string
	Endpoint         string
	BaseURL          string
	APIKey           string
	Model            string
	HTTPClient       *http.Client
	Headers          map[string]string
	DisableStreaming bool
	MaxResponseBytes int64
	ReasoningFormat  string
	// ReasoningEcho is config reasoning.echo: "reasoning_content" returns the model's reasoning_content
	// as the response's Echo and sends a request's Echo back on its assistant messages; anything else
	// drops it (design §4.6).
	ReasoningEcho string
	// RequestTimeout caps each HTTP attempt from send to the last byte; 0 means no cap.
	RequestTimeout time.Duration
	// IdleTimeout ends an attempt that receives nothing for this long: before the headers and
	// between body reads during Phase 0. 0 means no idle cap.
	IdleTimeout time.Duration
	// PostFinishGraceTimeout bounds Phase 1 waiting for trailing usage/[DONE] after finish_reason.
	// Non-resettable absolute timer; 0 uses defaultPostFinishGraceTimeout (1500ms).
	PostFinishGraceTimeout time.Duration
	// PostFinishMaxBytes bounds Phase 1 bytes after finish_reason (including framer-buffered bytes).
	// 0 uses defaultPostFinishMaxBytes (64 KiB).
	PostFinishMaxBytes int64
	// PostTerminalDrainTimeout bounds Phase 2 EOF drain after [DONE].
	// Non-resettable absolute timer; 0 uses defaultPostTerminalDrainTimeout (250ms).
	PostTerminalDrainTimeout time.Duration
	// PostTerminalDrainMaxBytes bounds Phase 2 EOF drain bytes (including framer-buffered bytes).
	// 0 uses defaultPostTerminalDrainMaxBytes (4 KiB).
	PostTerminalDrainMaxBytes int64
}

type Client struct {
	responses                 bool
	promptCache               string
	endpoint                  string
	apiKey                    string
	model                     string
	httpClient                *http.Client
	headers                   map[string]string
	stream                    bool
	maxResponseBytes          int64
	reasoningFormat           string
	echo                      string
	requestTimeout            time.Duration
	idleTimeout               time.Duration
	postFinishGraceTimeout    time.Duration
	postFinishMaxBytes        int64
	postTerminalDrainTimeout  time.Duration
	postTerminalDrainMaxBytes int64
	// secrets are the credential values this client sends, redacted from every error text built
	// from what the server returned.
	secrets []string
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
	rejection  protocol.Reason
	StatusCode int
	Status     string
	Body       string
	RetryAfter time.Duration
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
	switch cfg.PromptCache {
	case "", "off", "5m", "24h":
	default:
		return nil, fmt.Errorf("invalid OpenAI promptCache %q: expected off, 5m or 24h", cfg.PromptCache)
	}
	if cfg.Responses {
		switch strings.ToLower(strings.TrimSpace(cfg.ReasoningFormat)) {
		case "", config.ReasoningEffortField, config.ReasoningObject:
			cfg.ReasoningFormat = config.ReasoningObject
		default:
			return nil, fmt.Errorf("invalid Responses reasoning format %q", cfg.ReasoningFormat)
		}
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
		if cfg.Responses {
			if !strings.HasSuffix(strings.TrimRight(u.Path, "/"), "/v1") {
				u = u.JoinPath("v1")
			}
			endpoint = u.JoinPath("responses").String()
		} else {
			endpoint = u.JoinPath("chat/completions").String()
		}
	}
	if !strings.HasPrefix(endpoint, "http://") && !strings.HasPrefix(endpoint, "https://") {
		return nil, errors.New("endpoint must use http or https")
	}
	maxResponseBytes := cfg.MaxResponseBytes
	if maxResponseBytes <= 0 {
		maxResponseBytes = defaultMaxResponseBytes
	}
	postFinishGraceTimeout := cfg.PostFinishGraceTimeout
	if postFinishGraceTimeout <= 0 {
		postFinishGraceTimeout = defaultPostFinishGraceTimeout
	}
	postFinishMaxBytes := cfg.PostFinishMaxBytes
	if postFinishMaxBytes <= 0 {
		postFinishMaxBytes = defaultPostFinishMaxBytes
	}
	postTerminalDrainTimeout := cfg.PostTerminalDrainTimeout
	if postTerminalDrainTimeout <= 0 {
		postTerminalDrainTimeout = defaultPostTerminalDrainTimeout
	}
	postTerminalDrainMaxBytes := cfg.PostTerminalDrainMaxBytes
	if postTerminalDrainMaxBytes <= 0 {
		postTerminalDrainMaxBytes = defaultPostTerminalDrainMaxBytes
	}
	headers := map[string]string{}
	for key, value := range cfg.Headers {
		headers[key] = value
	}
	return &Client{
		endpoint:                  endpoint,
		apiKey:                    cfg.APIKey,
		model:                     cfg.Model,
		httpClient:                sessioncache.NoRedirect(cfg.HTTPClient),
		responses:                 cfg.Responses,
		promptCache:               cfg.PromptCache,
		headers:                   headers,
		stream:                    !cfg.DisableStreaming,
		maxResponseBytes:          maxResponseBytes,
		reasoningFormat:           strings.TrimSpace(cfg.ReasoningFormat),
		echo:                      strings.TrimSpace(cfg.ReasoningEcho),
		requestTimeout:            cfg.RequestTimeout,
		idleTimeout:               cfg.IdleTimeout,
		postFinishGraceTimeout:    postFinishGraceTimeout,
		postFinishMaxBytes:        postFinishMaxBytes,
		postTerminalDrainTimeout:  postTerminalDrainTimeout,
		postTerminalDrainMaxBytes: postTerminalDrainMaxBytes,
		secrets:                   errorSecrets(cfg.APIKey, headers),
	}, nil
}

// errorSecrets lists the credentials a client sends, longest first: the API key and the value of
// every configured header whose name is secret-shaped (diag.IsSecretKey: Authorization, x-api-key,
// …), with the credential after its scheme ("Bearer <token>"). A version or content-type header is
// not a credential and is left alone.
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
	if c.responses || len(req.Echo) > 0 {
		// A gateway can echo any rejected input, including signed reasoning.
		// Only dispatch classification is safe to carry out of this adapter.
		var timeout *TimeoutError
		switch {
		case ctx.Err() != nil:
			failure.Err = ctx.Err()
		case errors.As(err, &timeout):
			failure.Err = timeout
		default:
			failure.Err = errors.New("OpenAI request failed; upstream detail withheld")
		}
	}
	return protocol.ProviderResponse{}, failure
}

// capacityMarkers are the fragments of a 400 body that say the request exceeded the model's context.
// "content too long" is the wording of the sub2api gateway in front of DeepSeek (measured 2026-10-26:
// 649,063 prompt tokens passed, 675K was refused with it).
var capacityMarkers = []string{"context_length_exceeded", "maximum context length", "context length exceeded", "prompt is too long", "too many tokens", "content too long"}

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
	if httpErr != nil {
		out := &protocol.ProviderError{
			Status:                       httpErr.StatusCode,
			RetryAfter:                   httpErr.RetryAfter,
			ObservedOutputTokensEstimate: observedOut,
			Err:                          err,
		}
		code, body := httpErr.StatusCode, strings.ToLower(httpErr.Body)
		switch {
		case code == http.StatusRequestEntityTooLarge:
			out.Class = protocol.ClassCapacity
		case code == http.StatusBadRequest && containsAny(body, capacityMarkers):
			out.Class = protocol.ClassCapacity
		case code == http.StatusBadRequest && httpErr.rejection != "":
			out.Class, out.Reason = protocol.ClassBadRequest, httpErr.rejection
		case code == http.StatusUnauthorized || code == http.StatusForbidden:
			out.Class = protocol.ClassAuth
		case code == http.StatusRequestTimeout:
			out.Class, out.Reason = protocol.ClassAvailability, protocol.ReasonTimeout
		case code == http.StatusConflict:
			out.Class, out.Reason = protocol.ClassAvailability, protocol.ReasonConflict
		case code == http.StatusTooManyRequests:
			out.Class, out.Reason = protocol.ClassAvailability, protocol.ReasonRateLimited
		case code == http.StatusServiceUnavailable:
			out.Class, out.Reason = protocol.ClassAvailability, protocol.ReasonOverloaded
		case code >= 500:
			out.Class, out.Reason = protocol.ClassAvailability, protocol.ReasonServerError
		default:
			out.Class = protocol.ClassBadRequest
		}
		return out
	}

	out := &protocol.ProviderError{
		ObservedOutputTokensEstimate: observedOut,
		Err:                          err,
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
		out.Class, out.Reason = classifyStreamError(streamErr)
		out.Diagnostic = streamErr.diagnostic
	case errors.As(err, &bad):
		out.Class = protocol.ClassBadRequest
		out.PreSend = bad.preSend
	case errors.As(err, &timeout):
		out.Class, out.Reason = protocol.ClassAvailability, protocol.ReasonTimeout
		out.TimeoutKind = timeout.Kind
	case errors.Is(err, errStreamCut), errors.Is(err, errInterrupted):
		out.Class, out.Reason = protocol.ClassAvailability, protocol.ReasonStreamIncomplete
	case errors.As(err, &malformed):
		out.Class, out.Reason = protocol.ClassAvailability, protocol.ReasonMalformedResponse
		out.Diagnostic = malformed.diagnostic
		out.RejectedToolUsage = malformed.rejectedToolUsage
	case errors.Is(err, errMalformedDSMLToolStop):
		out.Class, out.Reason = protocol.ClassAvailability, protocol.ReasonMalformedResponse
	default:
		out.Class, out.Reason = protocol.ClassAvailability, protocol.ReasonTransport
	}
	return out
}

func classifyStreamError(se *streamError) (protocol.ErrorClass, protocol.Reason) {
	t := strings.ToLower(strings.TrimSpace(se.Type))
	c := strings.ToLower(strings.TrimSpace(se.Code))
	m := strings.ToLower(strings.TrimSpace(se.Message))
	for _, key := range []string{t, c} {
		switch key {
		case "authentication_error", "permission_error", "invalid_api_key":
			return protocol.ClassAuth, ""
		case "context_length_exceeded":
			return protocol.ClassCapacity, ""
		case "rate_limit_error", "rate_limit_exceeded":
			return protocol.ClassAvailability, protocol.ReasonRateLimited
		case "overloaded_error", "overloaded":
			return protocol.ClassAvailability, protocol.ReasonOverloaded
		case "server_error", "api_error", "internal_error":
			return protocol.ClassAvailability, protocol.ReasonServerError
		case "timeout_error", "timeout":
			return protocol.ClassAvailability, protocol.ReasonTimeout
		case "invalid_request_error", "insufficient_quota", "model_not_found":
			if containsAny(m, capacityMarkers) {
				return protocol.ClassCapacity, ""
			}
			return protocol.ClassBadRequest, ""
		}
	}
	if containsAny(m, capacityMarkers) {
		return protocol.ClassCapacity, ""
	}
	// upstream_error, empty {}, and unknown mid-stream errors retain legacy
	// ClassAvailability / ReasonStreamIncomplete compatibility.
	return protocol.ClassAvailability, protocol.ReasonStreamIncomplete
}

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
// a reply with no choices or a nameless tool call.
type malformedError struct {
	err               error
	diagnostic        string
	rejectedToolUsage *protocol.Usage
}

func (e *malformedError) Error() string { return e.err.Error() }
func (e *malformedError) Unwrap() error { return e.err }

// malformed marks err as a malformed body unless it already says more: a withheld reply stays
// bad_request, and a stream error event or an interrupted generation stays stream_incomplete.
func malformed(err error) error {
	var (
		bad    *badRequestError
		stream *streamError
		body   *bodyClassError
		malf   *malformedError
	)
	if errors.As(err, &bad) || errors.As(err, &stream) || errors.As(err, &body) || errors.As(err, &malf) || errors.Is(err, errInterrupted) {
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
// Once paused is set (entering Phase 1 grace or Phase 2 drain), reads no longer reset idleTimeout.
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
	if req.ReasoningEffort != "" && c.EffortEncoding(req.ReasoningEffort) == "" {
		return protocol.ProviderResponse{}, &badRequestError{
			err:     fmt.Errorf("reasoning effort %q is not supported by this wire encoding", req.ReasoningEffort),
			preSend: true,
		}
	}
	cache := c.cacheFields(req)
	var body []byte
	var err error
	if c.responses {
		body, err = c.marshalResponses(req, cache)
	} else {
		var wireReq chatRequest
		wireReq, err = requestFromProtocol(c.model, req, c.stream, c.reasoningFormat, c.echo)
		if err == nil {
			wireReq.cacheFields = cache
			body, err = json.Marshal(wireReq)
		}
	}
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
		return protocol.ProviderResponse{}, &badRequestError{err: errors.New("invalid OpenAI endpoint"), preSend: true}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	if c.stream {
		httpReq.Header.Set("Accept", "text/event-stream")
	}
	if c.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	for key, value := range c.headers {
		httpReq.Header.Set(key, value)
	}
	if !req.DisablePromptCache && c.promptCache != "off" {
		sessioncache.SetHeaders(httpReq.Header, req.CacheAffinity, "X-Session-ID", "session_id")
	}

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		// net/http prefixes transport errors with the full URL, which may
		// include a gateway key even when no HTTP header value is exposed.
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
		return protocol.ProviderResponse{}, c.readHTTPError(resp, wireerror.Sent{
			CacheKey:       cache.PromptCacheKey != "",
			CacheRetention: cache.PromptCacheRetention != "",
			ServiceTier:    wireServiceTier(req.ServiceTier),
		})
	}
	if err := c.validateContentType(resp); err != nil {
		return protocol.ProviderResponse{}, timeoutOr(err)
	}
	reader := activityReader{r: resp.Body, touch: touch, paused: &idlePaused}
	if c.responses {
		out, err := c.readResponses(reader, req)
		if err != nil {
			return protocol.ProviderResponse{}, timeoutOr(err)
		}
		return out, nil
	}
	var out protocol.ProviderResponse
	var output streamOutput
	if c.stream {
		output.send = req.OnDelta
		out, err = c.readStream(ctx, attemptCtx, cancel, stopIdle, reader, &output)
	} else {
		out, err = c.readJSON(reader)
	}
	if err != nil {
		return protocol.ProviderResponse{}, timeoutOr(err)
	}
	// Some OpenAI-compatible DeepSeek gateways return a successful `stop`
	// with proprietary tool-call closing tags in plain text instead of a
	// structured tool call. That is not an agent final answer. Reject only
	// the distinctive complete closing sequence, never synthesize or run
	// a tool from the text. Availability classification lets the agent loop's
	// retry and failover handle the malformed upstream answer.
	if malformedDSMLToolStop(out, req) {
		return protocol.ProviderResponse{}, errMalformedDSMLToolStop
	}
	// Direct callers historically keep literal tags in no-tool deliverables.
	// A live request, including its JSON fallback, must settle to exactly the
	// same safe content as its callback, even when it did not call a tool.
	if len(out.Message.ToolCalls) != 0 || req.OnDelta != nil {
		leaked := output.settle(&out)
		if output.prefix != nil && c.echo == echoReasoningContent {
			// DeepSeek requires the native value verbatim. A gateway may also
			// put a tagged copy in content; filter it but never append it twice.
			if out.Echo.IsZero() {
				out.Echo = responseEcho(c.echo, leaked)
			} else if !strings.EqualFold(c.reasoningFormat, config.ReasoningDeepSeek) {
				out.Echo = responseEcho(c.echo, string(out.Echo.Data())+"\n"+leaked)
			}
		}
	}
	return out, nil
}

// streamOutput observes the existing wire builder, never a second copy of the
// stream. The same parser handles single-shot replies and arbitrary SSE cuts.
type streamOutput struct {
	send        func(protocol.StreamDelta)
	plain       bool
	start, seen int
	prefix      *reasoningPrefix
}

func (o *streamOutput) consume(text string, final bool) {
	if !o.plain && o.prefix == nil {
		// Skip only new spacing and formatting marks (including BOMs). Keep the
		// original bytes until we know whether this is ordinary prose.
		head := strings.TrimLeftFunc(text[o.start:], func(r rune) bool {
			return unicode.IsSpace(r) || unicode.Is(unicode.Cf, r)
		})
		o.start = len(text) - len(head)
		const marker = "<think"
		if !final && len(head) < len(marker) && strings.EqualFold(head, marker[:len(head)]) {
			return
		}
		if hasTagPrefix(head, marker) {
			o.prefix = &reasoningPrefix{pos: o.start, end: o.start}
			o.seen = o.start
		} else {
			o.plain = true
		}
	}
	if o.plain {
		if o.send != nil && o.seen < len(text) {
			o.send(protocol.StreamDelta{Text: text[o.seen:]})
		}
	} else {
		p := o.prefix
		// Match TrimSpace on the complete tagged input without rescanning a
		// growing tail of whitespace on each chunk.
		if n := len(strings.TrimRightFunc(text[o.seen:], unicode.IsSpace)); n != 0 {
			p.end = o.seen + n
		}
		p.consume(text[:p.end], final)
		if o.send != nil && !final {
			// A closing tag can reclassify ALL text between blocks as hidden.
			// Only the definite thought prefix is safe to publish before EOF.
			n := p.from
			if p.ambiguous || p.from == p.to {
				n = p.bare.Len()
			}
			if n > p.sent {
				o.send(protocol.StreamDelta{Thought: p.bare.String()[p.sent:n], LiveOnly: true})
				p.sent = n
			}
		}
	}
	o.seen = len(text)
}

// settle isolates a tagged prefix from visible output. Only Chat may use
// the returned text as a fallback for reasoning_content.
func (o *streamOutput) settle(out *protocol.ProviderResponse) string {
	o.consume(out.Message.Content, true)
	p := o.prefix
	if p == nil {
		return ""
	}
	// Keep the original output size for missing-usage accounting, not the
	// original content. Reported usage remains authoritative.
	out.ObservedOutputTokensEstimate = window.Estimate(out.Message)
	said, leaked := p.result()
	out.Message.Content = strings.TrimSpace(said)
	if o.send != nil {
		if p.sent < len(leaked) {
			o.send(protocol.StreamDelta{Thought: leaked[p.sent:], LiveOnly: true})
		}
		if out.Message.Content != "" {
			o.send(protocol.StreamDelta{Text: out.Message.Content})
		}
	}
	out.Meta.AppendDiagnostic(protocol.DiagnosticPrefixThinkingCandidate)
	return leaked
}

// A block ends when every tag opened in it was closed by its own closing
// tag, innermost first. A damaged or unmatched close makes all text hidden.
type reasoningPrefix struct {
	pos, end  int             // unparsed range in the original content
	bare      strings.Builder // text without its tags
	open      []string        // names of open tags, outermost first
	from, to  int             // possible visible span in bare; -1 means open-ended
	ambiguous bool
	sent      int // bytes of bare already sent as thought
}

func (p *reasoningPrefix) consume(text string, final bool) {
	for p.pos < len(text) {
		at, tag := nextReasoningTag(text[p.pos:], final)
		p.bare.WriteString(text[p.pos : p.pos+at])
		p.pos += at
		if tag.size == 0 {
			break
		}
		p.pos += tag.size
		switch last := len(p.open) - 1; {
		case !tag.closes:
			if last < 0 && p.to < 0 {
				p.to = p.bare.Len()
			}
			p.open = append(p.open, tag.name)
		case last < 0 || tag.damaged || p.open[last] != tag.name:
			p.ambiguous = true
		default:
			p.open = p.open[:last]
			if last == 0 {
				p.from, p.to = p.bare.Len(), -1
			}
		}
	}
}

func (p *reasoningPrefix) result() (said, leaked string) {
	all := p.bare.String()
	if p.ambiguous {
		return "", all
	}
	if p.to < 0 {
		p.to = len(all)
	}
	return all[p.from:p.to], all[:p.from] + all[p.to:]
}

// reasoningTag is a thinking or think tag. Gateways also send tags without their closing bracket, which
// is damaged.
type reasoningTag struct {
	name            string
	closes, damaged bool
	size            int
}

// Match the same spellings at the boundary and at every nesting level without folding the payload.
func hasTagPrefix(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

// Leave a partial tag for the next chunk, including a complete name whose
// closing bracket may still arrive. At EOF apply the damaged-tag rules.
func nextReasoningTag(text string, final bool) (int, reasoningTag) {
	for at := 0; at < len(text); at++ {
		if text[at] != '<' {
			continue
		}
		rest, closes := strings.CutPrefix(text[at+1:], "/")
		for _, name := range []string{"thinking", "think"} {
			if !final && len(rest) <= len(name) && strings.EqualFold(rest, name[:len(rest)]) {
				return at, reasoningTag{}
			}
			if hasTagPrefix(rest, name) {
				after, whole := strings.CutPrefix(rest[len(name):], ">")
				return at, reasoningTag{name: name, closes: closes, damaged: !whole, size: len(text) - at - len(after)}
			}
		}
	}
	return len(text), reasoningTag{}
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
		Error *streamErrorPayload `json:"error"`
	}
	if json.Unmarshal(raw, &wrapped) == nil && wrapped.Error != nil {
		p := c.redactErrorPayload(*wrapped.Error)
		return &streamError{streamErrorPayload: p, diagnostic: diagnostic}
	}
	return nil
}

func (c *Client) redactErrorPayload(p streamErrorPayload) streamErrorPayload {
	p.Type = c.redact(p.Type)
	p.Code = c.redact(p.Code)
	p.Param = c.redact(p.Param)
	p.Message = c.redact(p.Message)
	return p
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

var errMalformedDSMLToolStop = errors.New("provider returned malformed tool-call delimiters as assistant text without structured tool_calls")

func malformedDSMLToolStop(response protocol.ProviderResponse, request protocol.ProviderRequest) bool {
	if len(request.Tools) == 0 || len(response.Message.ToolCalls) != 0 || response.FinishReason != "stop" {
		return false
	}
	content := strings.TrimSpace(response.Message.Content)
	return strings.HasSuffix(content, "</｜｜DSML｜｜ calls>") &&
		strings.Contains(content, "</｜｜DSML｜｜ parameter>") &&
		strings.Contains(content, "</｜｜DSML｜｜ invoke>")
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
	var decoded chatResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return protocol.ProviderResponse{}, malformed(err)
	}
	out, err := decoded.toProtocol(c.echo)
	if err != nil {
		return protocol.ProviderResponse{}, malformed(err)
	}
	return out, nil
}

// readStream folds the SSE chunks via the shared bounded WHATWG SSE framer.
// Phase 0 reads until finish_reason or [DONE]. After finish_reason without [DONE],
// Phase 1 runs a non-resettable wall-clock and byte-bounded grace window (1500ms / 64 KiB)
// to capture trailing usage and reject pre-terminal errors. After [DONE], Phase 2 runs
// a non-resettable bounded EOF drain (250ms / 4 KiB) to let clean proxies finish without
// premature close. Parent cancellation is authoritative in every phase.
func (c *Client) readStream(
	ctx context.Context,
	attemptCtx context.Context,
	cancel context.CancelCauseFunc,
	stopIdle func(),
	body io.Reader,
	output *streamOutput,
) (protocol.ProviderResponse, error) {
	cr := &countingReader{r: body, maxBytes: c.maxResponseBytes}
	sseReader := sse.NewReader(cr, sse.Config{})
	builder := streamBuilder{maxBytes: c.maxResponseBytes}

	var (
		done                bool
		graceActive         bool
		graceCapped         bool
		graceTimer          *time.Timer
		drainStatus         string
		extraDiags          []string
		eofWithoutBlankLine bool
	)
	defer func() {
		if graceTimer != nil {
			graceTimer.Stop()
		}
	}()

	for {
		ev, err := sseReader.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			if ctx.Err() != nil {
				return protocol.ProviderResponse{}, wrapObservedOutput(ctx.Err(), builder.observedOutputBytes)
			}
			if graceActive {
				if errors.Is(err, sse.ErrByteLimitExceeded) {
					graceCapped = true
					drainStatus = protocol.DrainStatusCapExceeded
					extraDiags = append(extraDiags, protocol.DiagnosticPostFinishGraceCapExceeded)
					break
				}
				if errors.Is(context.Cause(attemptCtx), errPostFinishGraceExpired) {
					graceCapped = true
					drainStatus = protocol.DrainStatusTimeoutClosed
					extraDiags = append(extraDiags, protocol.DiagnosticPostFinishGraceTimeout)
					break
				}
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
		if payload == "[DONE]" {
			done = true
			break
		}
		if strings.EqualFold(ev.Type, "error") {
			return protocol.ProviderResponse{}, wrapObservedOutput(c.parseSSEErrorEvent(payload), builder.observedOutputBytes)
		}
		var event streamResponse
		if decodeErr := json.Unmarshal([]byte(payload), &event); decodeErr != nil {
			if !ev.HadTerminatingBlankLine && !builder.finished {
				return protocol.ProviderResponse{}, wrapObservedOutput(fmt.Errorf("%w: %v", errStreamCut, decodeErr), builder.observedOutputBytes)
			}
			return protocol.ProviderResponse{}, wrapObservedOutput(malformed(decodeErr), builder.observedOutputBytes)
		}
		if event.Error != nil {
			redacted := c.redactErrorPayload(*event.Error)
			event.Error = &redacted
		}
		if applyErr := builder.apply(event); applyErr != nil {
			return protocol.ProviderResponse{}, wrapObservedOutput(malformed(applyErr), builder.observedOutputBytes)
		}
		if output.send != nil {
			for _, choice := range event.Choices {
				if thought := choice.Delta.ReasoningContent; thought != "" {
					// A compatible gateway's raw reasoning is not a public
					// summary, whether or not the route also needs an Echo.
					output.send(protocol.StreamDelta{Thought: thought, LiveOnly: true})
				}
			}
			output.consume(builder.content.String(), false)
			for _, choice := range event.Choices {
				if n := len(choice.Delta.ToolCalls); n != 0 {
					call := builder.toolCalls[choice.Delta.ToolCalls[n-1].Index]
					output.send(protocol.StreamDelta{Tool: call.name.String(), ToolBytes: call.arguments.Len()})
				}
			}
		}
		if builder.finished && !graceActive {
			graceActive = true
			stopIdle()
			sseReader.SetByteLimit(c.postFinishMaxBytes)
			graceTimer = time.AfterFunc(c.postFinishGraceTimeout, func() {
				cancel(errPostFinishGraceExpired)
			})
		}
	}

	if graceTimer != nil {
		graceTimer.Stop()
	}
	if ctx.Err() != nil {
		return protocol.ProviderResponse{}, wrapObservedOutput(ctx.Err(), builder.observedOutputBytes)
	}
	if !done && !builder.finished {
		if !sseReader.SawSSEField() && strings.TrimSpace(sseReader.NonSSEBody()) != "" {
			return protocol.ProviderResponse{}, wrapObservedOutput(
				c.classifyNonSSEBody(sseReader.NonSSEBody(), "", protocol.DiagnosticMislabeledSSEBodyError),
				builder.observedOutputBytes,
			)
		}
		return protocol.ProviderResponse{}, wrapObservedOutput(errStreamCut, builder.observedOutputBytes)
	}

	var termination string
	switch {
	case graceCapped:
		termination = protocol.TerminationFinishReasonGraceCapped
	case done:
		termination = protocol.TerminationDoneSentinel
		stopIdle()
		var drainDiag string
		drainStatus, drainDiag = c.drainAfterTerminal(ctx, attemptCtx, cancel, sseReader)
		if ctx.Err() != nil {
			return protocol.ProviderResponse{}, wrapObservedOutput(ctx.Err(), builder.observedOutputBytes)
		}
		if drainDiag != "" {
			extraDiags = append(extraDiags, drainDiag)
		}
	default:
		termination = protocol.TerminationFinishReasonEOF
		drainStatus = protocol.DrainStatusEOFClean
	}
	if eofWithoutBlankLine {
		extraDiags = append(extraDiags, protocol.DiagnosticEOFWithoutTrailingBlankLine)
	}
	out, err := builder.result(c.echo, termination, drainStatus, extraDiags...)
	if err != nil {
		return protocol.ProviderResponse{}, wrapObservedOutput(malformed(err), builder.observedOutputBytes)
	}
	return out, nil
}

func (c *Client) parseSSEErrorEvent(payload string) error {
	if se := c.parseJSONErrorEnvelope([]byte(payload), ""); se != nil {
		return se
	}
	var direct streamErrorPayload
	if json.Unmarshal([]byte(payload), &direct) == nil && (direct.Type != "" || direct.Message != "" || direct.Code != "") {
		return &streamError{streamErrorPayload: c.redactErrorPayload(direct)}
	}
	return &streamError{
		streamErrorPayload: streamErrorPayload{
			Type:    "upstream_error",
			Message: c.redact(payload),
		},
	}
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

// readHTTPError reads a failed response. No credential the client sent reaches the error: every
// occurrence of one in the status or the body is redacted before the error is built.
func (c *Client) readHTTPError(resp *http.Response, sent wireerror.Sent) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var rejection protocol.Reason
	if resp.StatusCode == http.StatusBadRequest {
		rejection = sent.Rejected(raw)
	}
	return &HTTPError{
		rejection:  rejection,
		StatusCode: resp.StatusCode,
		Status:     c.redact(resp.Status),
		Body:       c.redact(strings.TrimSpace(string(raw))),
		RetryAfter: retryafter.Parse(resp.Header, time.Now()),
	}
}

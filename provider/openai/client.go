package openai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/internal/diag"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/provider/internal/retryafter"
)

const defaultMaxResponseBytes = int64(8 << 20)

type Config struct {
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
	// between body reads. 0 means no idle cap.
	IdleTimeout time.Duration
}

type Client struct {
	endpoint         string
	apiKey           string
	model            string
	httpClient       *http.Client
	headers          map[string]string
	stream           bool
	maxResponseBytes int64
	reasoningFormat  string
	echo             string
	requestTimeout   time.Duration
	idleTimeout      time.Duration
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
	endpoint := strings.TrimSpace(cfg.Endpoint)
	if endpoint == "" {
		base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
		if base == "" {
			// There is no default URL: a client without a destination would otherwise send its
			// credential and the transcript to a host the operator never named.
			return nil, ErrNoEndpoint
		}
		endpoint = base + "/chat/completions"
	}
	if !strings.HasPrefix(endpoint, "http://") && !strings.HasPrefix(endpoint, "https://") {
		return nil, errors.New("endpoint must use http or https")
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 0}
	}
	maxResponseBytes := cfg.MaxResponseBytes
	if maxResponseBytes <= 0 {
		maxResponseBytes = defaultMaxResponseBytes
	}
	headers := map[string]string{}
	for key, value := range cfg.Headers {
		headers[key] = value
	}
	return &Client{
		endpoint:         endpoint,
		apiKey:           cfg.APIKey,
		model:            cfg.Model,
		httpClient:       httpClient,
		headers:          headers,
		stream:           !cfg.DisableStreaming,
		maxResponseBytes: maxResponseBytes,
		reasoningFormat:  strings.TrimSpace(cfg.ReasoningFormat),
		echo:             strings.TrimSpace(cfg.ReasoningEcho),
		requestTimeout:   cfg.RequestTimeout,
		idleTimeout:      cfg.IdleTimeout,
		secrets:          errorSecrets(cfg.APIKey, headers),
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
		if !diag.IsSecretKey(name) {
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
		return protocol.ProviderResponse{}, &protocol.ProviderError{Class: protocol.ClassCancelled, Err: err}
	}
	response, err := c.completeOnce(ctx, req)
	if err == nil {
		return response, nil
	}
	return protocol.ProviderResponse{}, classify(ctx, err)
}

// capacityMarkers are the fragments of a 400 body that say the request exceeded the model's context.
// "content too long" is the wording of the sub2api gateway in front of DeepSeek (measured 2026-10-26:
// 649,063 prompt tokens passed, 675K was refused with it).
var capacityMarkers = []string{"context_length_exceeded", "maximum context length", "context length exceeded", "prompt is too long", "too many tokens", "content too long"}

// classify maps one failed attempt to a class and a reason (design §4.5, in this order):
//
//  1. the run context is done → cancelled;
//  2. a request the adapter could not build, or a reply the provider withheld → bad_request;
//  3. a TimeoutError → availability/timeout; a cut stream, a stream error event or an interrupted
//     generation → availability/stream_incomplete; an undecodable 2xx body or leaked tool-call
//     delimiters → availability/malformed_response; any other error → availability/transport;
//  4. HTTP 413, or 400 whose body names a capacity marker → capacity;
//  5. HTTP 401, 403 → auth;
//  6. HTTP 408 (timeout), 409 (conflict), 429 (rate_limited), 503 (overloaded), other 5xx
//     (server_error) → availability;
//  7. any other status → bad_request.
//
// The error carries the provider's Retry-After, 0 when there is none, and the HTTP status.
func classify(ctx context.Context, err error) *protocol.ProviderError {
	if ctx.Err() != nil {
		return &protocol.ProviderError{Class: protocol.ClassCancelled, Err: err}
	}
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) {
		return &protocol.ProviderError{Class: classOf(err), Reason: reasonOf(err), Err: err}
	}
	out := &protocol.ProviderError{Status: httpErr.StatusCode, RetryAfter: httpErr.RetryAfter, Err: err}
	code, body := httpErr.StatusCode, strings.ToLower(httpErr.Body)
	switch {
	case code == http.StatusRequestEntityTooLarge:
		out.Class = protocol.ClassCapacity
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
	case code == http.StatusServiceUnavailable:
		out.Class, out.Reason = protocol.ClassAvailability, protocol.ReasonOverloaded
	case code >= 500:
		out.Class, out.Reason = protocol.ClassAvailability, protocol.ReasonServerError
	default:
		out.Class = protocol.ClassBadRequest
	}
	return out
}

// classOf is the class of an error that is not an HTTP status: bad_request when the request could not
// be built or the reply was withheld, availability otherwise.
func classOf(err error) protocol.ErrorClass {
	var bad *badRequestError
	if errors.As(err, &bad) {
		return protocol.ClassBadRequest
	}
	return protocol.ClassAvailability
}

// reasonOf refines an availability error that is not an HTTP status.
func reasonOf(err error) protocol.Reason {
	var (
		bad       *badRequestError
		timeout   *TimeoutError
		stream    *streamError
		malformed *malformedError
	)
	switch {
	case errors.As(err, &bad):
		return ""
	case errors.As(err, &timeout):
		return protocol.ReasonTimeout
	case errors.Is(err, errStreamCut), errors.Is(err, errInterrupted), errors.As(err, &stream):
		return protocol.ReasonStreamIncomplete
	case errors.As(err, &malformed), errors.Is(err, errMalformedDSMLToolStop):
		return protocol.ReasonMalformedResponse
	default:
		return protocol.ReasonTransport
	}
}

// malformedError is a 2xx body that is not a response: undecodable JSON, a body past the byte limit,
// a reply with no choices or a nameless tool call.
type malformedError struct{ err error }

func (e *malformedError) Error() string { return e.err.Error() }
func (e *malformedError) Unwrap() error { return e.err }

// malformed marks err as a malformed body unless it already says more: a withheld reply stays
// bad_request, and a stream error event or an interrupted generation stays stream_incomplete.
func malformed(err error) error {
	var (
		bad    *badRequestError
		stream *streamError
	)
	if errors.As(err, &bad) || errors.As(err, &stream) || errors.Is(err, errInterrupted) {
		return err
	}
	return &malformedError{err}
}

func containsAny(s string, needles []string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}

// badRequestError is a request the adapter could not even build; retrying or failing over cannot help.
type badRequestError struct{ err error }

func (e *badRequestError) Error() string { return e.err.Error() }
func (e *badRequestError) Unwrap() error { return e.err }

// activityReader reports every read that returned bytes, which resets the idle timer.
type activityReader struct {
	r     io.Reader
	touch func()
}

func (a activityReader) Read(p []byte) (int, error) {
	n, err := a.r.Read(p)
	if n > 0 {
		a.touch()
	}
	return n, err
}

func (c *Client) completeOnce(ctx context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	if req.ReasoningEffort != "" && c.EffortEncoding(req.ReasoningEffort) == "" {
		return protocol.ProviderResponse{}, &badRequestError{fmt.Errorf("reasoning effort %q is not supported by this wire encoding", req.ReasoningEffort)}
	}
	wireReq := requestFromProtocol(c.model, req, c.stream, c.reasoningFormat, c.echo)
	body, err := json.Marshal(wireReq)
	if err != nil {
		return protocol.ProviderResponse{}, &badRequestError{err}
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
	touch := func() {}
	if c.idleTimeout > 0 {
		idle := time.AfterFunc(c.idleTimeout, func() {
			cancel(&TimeoutError{Kind: "idle", After: c.idleTimeout})
		})
		defer idle.Stop()
		touch = func() { idle.Reset(c.idleTimeout) }
	}
	// timeoutOr turns the error of a cancelled attempt into the timeout that cancelled it.
	timeoutOr := func(err error) error {
		var timeout *TimeoutError
		if ctx.Err() == nil && errors.As(context.Cause(attemptCtx), &timeout) {
			return timeout
		}
		return err
	}

	httpReq, err := http.NewRequestWithContext(attemptCtx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return protocol.ProviderResponse{}, &badRequestError{err}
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

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return protocol.ProviderResponse{}, timeoutOr(err)
	}
	defer resp.Body.Close()
	touch()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return protocol.ProviderResponse{}, timeoutOr(c.readHTTPError(resp))
	}
	reader := activityReader{r: resp.Body, touch: touch}
	var out protocol.ProviderResponse
	if c.stream {
		out, err = c.readStream(reader)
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
	return out, nil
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

// readStream folds the SSE chunks into one response. The stream is complete at a finish_reason or
// at [DONE]; one that ends with neither, or carries an error event, is an error (design §4.5:
// availability), so a partial response never reaches the loop.
func (c *Client) readStream(body io.Reader) (protocol.ProviderResponse, error) {
	reader := bufio.NewReader(io.LimitReader(body, c.maxResponseBytes+1))
	builder := streamBuilder{maxBytes: c.maxResponseBytes}
	var consumed int64
	done := false
	for {
		line, err := reader.ReadString(10)
		consumed += int64(len(line))
		if consumed > c.maxResponseBytes {
			return protocol.ProviderResponse{}, malformed(fmt.Errorf("provider stream exceeded %d bytes", c.maxResponseBytes))
		}
		if len(line) > 0 {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "data:") {
				payload := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
				if payload == "[DONE]" {
					done = true
					break
				}
				if payload != "" {
					var event streamResponse
					if decodeErr := json.Unmarshal([]byte(payload), &event); decodeErr != nil {
						return protocol.ProviderResponse{}, malformed(decodeErr)
					}
					if event.Error != nil {
						event.Error.Type = c.redact(event.Error.Type)
						event.Error.Message = c.redact(event.Error.Message)
					}
					if applyErr := builder.apply(event); applyErr != nil {
						return protocol.ProviderResponse{}, malformed(applyErr)
					}
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return protocol.ProviderResponse{}, err
		}
	}
	if !done && !builder.finished {
		return protocol.ProviderResponse{}, errStreamCut
	}
	return builder.result(c.echo), nil
}

// readHTTPError reads a failed response. No credential the client sent reaches the error: every
// occurrence of one in the status or the body is redacted before the error is built.
func (c *Client) readHTTPError(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return &HTTPError{
		StatusCode: resp.StatusCode,
		Status:     c.redact(resp.Status),
		Body:       c.redact(strings.TrimSpace(string(raw))),
		RetryAfter: retryafter.Parse(resp.Header, time.Now()),
	}
}

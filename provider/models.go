package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/diag"
	"github.com/edynasty/LumenCortex/provider/internal/sessioncache"
)

// ModelListTimeout bounds one ListModels call, body included.
const ModelListTimeout = 12 * time.Second

const (
	maxModelListBytes = 4 << 20
	maxListedModels   = 500
	maxModelIDBytes   = 256
	// minMaskedSecret keeps a short header value from hiding every model id that contains it.
	minMaskedSecret = 8
)

// ListFailure classifies a model-list request that produced no list.
type ListFailure string

const (
	ListUnauthorized    ListFailure = "unauthorized"
	ListUpstreamStatus  ListFailure = "upstream_status"
	ListTimeout         ListFailure = "timeout"
	ListUnreachable     ListFailure = "unreachable"
	ListInvalidResponse ListFailure = "invalid_response"
)

// ModelList is the outcome of ListModels. It holds no upstream error text: a provider or a proxy may
// echo the credential, whole or masked, and no redactor catches every form.
type ModelList struct {
	IDs        []string
	Truncated  bool
	Failure    ListFailure // "" when the provider returned a list
	HTTPStatus int         // set with ListUnauthorized and ListUpstreamStatus
}

// Redirects are refused: Go forwards custom credential headers to the redirect target.
var modelListClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// ListModels requests the provider's model list in its own wire protocol, with the headers a run
// would send. Failures of the provider are part of ModelList; the error is ctx's own, or
// config.ErrInvalidConfig for an address that cannot be requested. timeout is normally
// ModelListTimeout.
func ListModels(ctx context.Context, p config.ResolvedProvider, key string, timeout time.Duration) (ModelList, error) {
	target, err := modelListURL(p)
	if err != nil {
		return ModelList{}, err
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, target, nil)
	if err != nil {
		return ModelList{}, errModelListURL
	}
	for name, value := range p.Headers {
		req.Header.Set(name, value)
	}
	req.Header.Set("Accept", "application/json")
	if p.Package == config.PackageAnthropicMessages {
		if key != "" && req.Header.Get("x-api-key") == "" {
			req.Header.Set("x-api-key", key)
		}
		if req.Header.Get("anthropic-version") == "" {
			req.Header.Set("anthropic-version", "2023-06-01")
		}
	} else if key != "" && req.Header.Get("Authorization") == "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}

	// transportFailure separates the caller's cancellation, the probe's own timeout and the rest.
	transportFailure := func(err error) (ModelList, error) {
		if ctx.Err() != nil {
			return ModelList{}, ctx.Err()
		}
		var timed interface{ Timeout() bool }
		if probeCtx.Err() != nil || (errors.As(err, &timed) && timed.Timeout()) {
			return ModelList{Failure: ListTimeout}, nil
		}
		return ModelList{Failure: ListUnreachable}, nil
	}
	resp, err := modelListClient.Do(req)
	if err != nil {
		return transportFailure(err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return ModelList{Failure: ListUnauthorized, HTTPStatus: resp.StatusCode}, nil
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return ModelList{Failure: ListUpstreamStatus, HTTPStatus: resp.StatusCode}, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxModelListBytes+1))
	if err != nil {
		return transportFailure(err)
	}
	var payload struct {
		Data json.RawMessage `json:"data"` // null is an empty list, absent is not a model list
	}
	var items []struct {
		ID string `json:"id"`
	}
	if len(body) > maxModelListBytes || json.Unmarshal(body, &payload) != nil || payload.Data == nil || json.Unmarshal(payload.Data, &items) != nil {
		return ModelList{Failure: ListInvalidResponse}, nil
	}

	secrets := make([]string, 0, 1+len(p.Headers))
	if key != "" {
		secrets = append(secrets, key)
	}
	for name, value := range p.Headers {
		if !diag.IsSecretKey(name) && !sessioncache.IsAffinityHeader(name) {
			continue
		}
		// The bare credential of "Bearer <token>" also covers an echo of the whole value.
		value = strings.TrimSpace(value)
		if _, credential, ok := strings.Cut(value, " "); ok {
			value = strings.TrimSpace(credential)
		}
		if len(value) >= minMaskedSecret {
			secrets = append(secrets, value)
		}
	}
	out := ModelList{IDs: make([]string, 0, min(len(items), maxListedModels))}
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		id := strings.TrimSpace(item.ID)
		if id == "" || len(id) > maxModelIDBytes || !utf8.ValidString(id) || seen[id] || containsAny(id, secrets) {
			continue
		}
		if len(out.IDs) == maxListedModels {
			out.Truncated = true
			break
		}
		seen[id] = true
		out.IDs = append(out.IDs, id)
	}
	return out, nil
}

func containsAny(s string, secrets []string) bool {
	for _, secret := range secrets {
		if strings.Contains(s, secret) {
			return true
		}
	}
	return false
}

// errModelListURL never quotes the address: it may carry a token.
var errModelListURL = fmt.Errorf("%w: the provider address names no http(s) model list", config.ErrInvalidConfig)

// modelListURL derives the model list address on the host a run sends the key to: endpoint when it is
// set, else baseURL. A baseURL on another host than endpoint is never asked.
func modelListURL(p config.ResolvedProvider) (string, error) {
	chatPath, modelsPath := "/chat/completions", "/models"
	switch p.Package {
	case config.PackageAnthropicMessages:
		chatPath, modelsPath = "/v1/messages", "/v1/models"
	case config.PackageOpenAIResponses:
		chatPath = "/responses"
	}
	listAt := func(base *url.URL) string {
		if p.Package == config.PackageOpenAIResponses && !strings.HasSuffix(strings.TrimRight(base.Path, "/"), "/v1") {
			return base.JoinPath("v1/models").String()
		}
		return base.JoinPath(modelsPath).String()
	}
	parse := func(raw string) (*url.URL, error) {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
			return nil, errModelListURL
		}
		u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = "", false, "", ""
		return u, nil
	}
	if strings.TrimSpace(p.Endpoint) == "" {
		base, err := parse(p.BaseURL)
		if err != nil {
			return "", err
		}
		return listAt(base), nil
	}
	endpoint, err := parse(p.Endpoint)
	if err != nil {
		return "", err
	}
	// A bare authority may itself be named "responses". Never replace a
	// suffix of the serialized URL: that could send the key to another host.
	if root, ok := strings.CutSuffix(strings.TrimRight(endpoint.EscapedPath(), "/"), chatPath); ok {
		endpoint.RawPath = root + modelsPath
		endpoint.Path, _ = url.PathUnescape(endpoint.RawPath)
		return endpoint.String(), nil
	}
	base, err := parse(p.BaseURL)
	if err != nil || base.Scheme != endpoint.Scheme || base.Host != endpoint.Host {
		return "", errModelListURL
	}
	return listAt(base), nil
}

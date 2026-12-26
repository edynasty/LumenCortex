// Package sessioncache contains the transport rules shared by prompt-cache routes.
package sessioncache

import (
	"net/http"
	"strings"
)

// IsAffinityHeader includes operator overrides from any supported transport.
func IsAffinityHeader(name string) bool {
	return strings.EqualFold(name, "X-Session-ID") || strings.EqualFold(name, "session_id") || strings.EqualFold(name, "X-Claude-Code-Session-Id")
}

// SetHeaders adds affinity only after all operator-supplied headers have been
// applied with Header.Set. An explicitly empty value is also an override.
func SetHeaders(h http.Header, key string, names ...string) {
	if key == "" {
		return
	}
	for _, name := range names {
		if _, set := h[http.CanonicalHeaderKey(name)]; !set {
			h.Set(name, key)
		}
	}
}

// NoRedirect keeps credentials, session identifiers and transcript bodies on
// the configured endpoint. Do not mutate an injected shared HTTP client.
func NoRedirect(client *http.Client) *http.Client {
	var safe http.Client
	if client != nil {
		safe = *client
	}
	safe.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &safe
}

package openai

import (
	"fmt"
	"net/http"

	"github.com/edynasty/LumenCortex/config"
)

// Options are the construction choices a host makes that are not part of the model's configuration.
type Options struct {
	// HTTPClient replaces the default client. Its Timeout is the caller's business: the factory sets
	// none, because the request and idle timeouts live in the adapter and classify as availability.
	HTTPClient       *http.Client
	DisableStreaming bool
	// Credentials resolves {secret:NAME} apiKey references. A nil Credentials leaves the factory
	// environment-only, the CLI's mode.
	Credentials config.CredentialResolver
}

// FromModel builds the client for one resolved catalog model. It is the only place that reads the
// API key, from the environment for {env:NAME} references and from the Credentials resolver for
// {secret:NAME} references.
func FromModel(m config.ResolvedModel, o Options) (*Client, error) {
	key, err := m.ResolveAPIKey(o.Credentials)
	if err != nil {
		return nil, err
	}
	client, err := New(Config{
		Endpoint:         m.Endpoint,
		BaseURL:          m.BaseURL,
		APIKey:           key,
		Model:            m.ModelID,
		Responses:        m.Package == config.PackageOpenAIResponses,
		PromptCache:      m.PromptCache,
		Headers:          m.Headers,
		HTTPClient:       o.HTTPClient,
		ReasoningFormat:  m.ReasoningFormat,
		ReasoningEcho:    m.ReasoningEcho,
		DisableStreaming: o.DisableStreaming,
		RequestTimeout:   m.RequestTimeout,
		IdleTimeout:      m.IdleTimeout,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: model %s (provider %s): %w", config.ErrInvalidConfig, m.Ref, m.ProviderID, err)
	}
	return client, nil
}

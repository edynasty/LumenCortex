package backend

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"

	"github.com/edynasty/LumenCortex/config"
)

// This file owns the Desktop side of {secret:NAME} provider credentials: Core's file-backed
// credential store (config.FileCredentialStore, one 0600 credentials.json in the global
// configuration directory, shared with the CLI), the resolver the Desktop builds on top of it,
// and the three Wails-facing lifecycle APIs. The secret value crosses this boundary exactly
// once, as SaveProviderCredential's argument; it is never returned, logged, exported or written
// into lumencortex.json, which stores only the {secret:NAME} reference (the same rule AGENTS.md
// states for {env:NAME}). The store is not a secrets manager — it is not encrypted at rest; it is
// protected by file permissions and the user account, the trust level of an environment variable.

// CredentialStatus is the Wails-facing answer of the three credential APIs: it names the
// configured reference and whether a value is resolvable, never the value itself.
type CredentialStatus struct {
	ProviderID string `json:"providerId"`
	Scope      string `json:"scope"`
	Source     string `json:"source"` // "none" | "env" | "stored"
	// Ref is the configured reference ({env:X} / {secret:Y}); never a value.
	Ref string `json:"ref,omitempty"`
	// Set reports whether a value is resolvable right now.
	Set bool `json:"set"`
}

// Credential source values of CredentialStatus.Source.
const (
	credentialSourceNone   = "none"
	credentialSourceEnv    = "env"
	credentialSourceStored = "stored"
	credentialRefPrefix    = "{secret:"
)

// credentialName derives the store's secret name of one provider in one scope. It is
// deterministic (the scope and provider id are the identity), collision-free for any provider id
// the schema allows (the sanitized id carries the readable part, the hash suffix separates ids
// that sanitize alike), and matches Core's NAME pattern ^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$.
func credentialName(scope, providerID string) string {
	scope = normalizedScope(scope)
	sum := sha256.Sum256([]byte(scope + "\x00" + providerID))
	id := sanitizeSecretNamePart(providerID)
	// "provider." + scope + "." + id + "." + 8 hex must stay within the NAME pattern's 128 bytes.
	const fixed = len("provider.") + len("workspace") + len(".") + len(".") + 8
	if max := 128 - fixed; len(id) > max {
		id = id[:max]
	}
	return "provider." + scope + "." + id + "." + hex.EncodeToString(sum[:4])
}

// sanitizeSecretNamePart maps a provider id onto the secret-name alphabet: allowed characters
// stay, every other byte becomes '-'.
func sanitizeSecretNamePart(id string) string {
	var b strings.Builder
	for i := range len(id) {
		c := id[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '_', c == '-':
			b.WriteByte(c)
		default:
			b.WriteByte('-')
		}
	}
	if b.Len() == 0 {
		return "x"
	}
	return b.String()
}

func (r *Runtime) GetProviderCredentialStatus(scope, providerID string) (CredentialStatus, error) {
	return r.daemonCredentialStatus(context.Background(), scope, providerID)
}

// SaveProviderCredential stores what the user typed into the single API key field, classified
// first: a ${NAME} or {env:NAME} environment placeholder becomes the provider's {env:NAME}
// reference (nothing is stored, and any stored key of the provider is deleted after the
// configuration write); anything else is a literal key, stored in the credential store with the
// provider pointing at its {secret:NAME} reference. Both paths save through the same config.Save
// as the provider panel (digest conflict included) and roll their first write back when the
// second one fails, so the file and the store never disagree. A value that starts like a
// placeholder or a {secret:..} reference but is not a valid one is refused. The key value itself
// is never returned, logged or written to the config file.
func (r *Runtime) SaveProviderCredential(scope, providerID, apiKey string) (CredentialStatus, error) {
	return r.daemonSaveProviderCredential(context.Background(), scope, providerID, apiKey)
}

// dollarEnv matches a Spring-style ${NAME} placeholder; the NAME alphabet is Core's env
// reference alphabet.
var dollarEnv = regexp.MustCompile(`^\$\{([A-Za-z_][A-Za-z0-9_]*)\}$`)

// classifyCredentialValue sorts one typed API key value into an environment placeholder name or
// a literal key. A value that starts like a placeholder or a {secret:..} reference but is not a
// valid one is refused with an error that names only the shape, never the typed text:
// Spring-style defaults (${NAME:default}) are unsupported because a default would be a literal
// secret in the configuration, and {secret:..} references are created only by storing a key,
// never typed. A key that merely contains '$' or '{' elsewhere stays a literal key.
func classifyCredentialValue(value string) (envName string, isEnv bool, err error) {
	if m := dollarEnv.FindStringSubmatch(value); m != nil {
		return m[1], true, nil
	}
	if strings.HasPrefix(value, "${") {
		return "", false, errors.New("not a valid ${NAME} environment placeholder (defaults such as ${NAME:value} are not supported)")
	}
	if name, ok := config.EnvName(value); ok {
		return name, true, nil
	}
	if strings.HasPrefix(value, "{env:") {
		return "", false, errors.New("not a valid {env:NAME} reference")
	}
	if strings.HasPrefix(value, "{secret:") {
		return "", false, errors.New("a {secret:NAME} reference cannot be typed; paste the key itself or use ${NAME}")
	}
	return "", false, nil
}

// RemoveProviderCredential deletes the stored item and clears the provider's apiKey reference in
// the scope's file, but only when the reference is a {secret:NAME} one: an {env:NAME} reference
// is the user's own configuration and is left alone.
func (r *Runtime) RemoveProviderCredential(scope, providerID string) (CredentialStatus, error) {
	return r.daemonRemoveProviderCredential(context.Background(), scope, providerID)
}

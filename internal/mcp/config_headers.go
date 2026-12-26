package mcp

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"

	"github.com/edynasty/LumenCortex/config"
)

// HTTP field names are RFC 9110 tokens. Reject duplicates before net/http
// folds their case; otherwise map iteration decides which credential is sent.
var headerFieldName = regexp.MustCompile("^[a-zA-Z0-9!#$%&'*+.^_`|~-]+$")
var headerReferenceStart = regexp.MustCompile(`\{(?:env|secret):`)

func validHeaders(headers map[string]string) bool {
	seen := make(map[string]bool, len(headers))
	for name, value := range headers {
		name = http.CanonicalHeaderKey(name)
		if seen[name] || !headerFieldName.MatchString(name) || !validHeaderValue(value) {
			return false
		}
		seen[name] = true
	}
	return true
}

func validHeaderValue(value string) bool {
	for i := range len(value) {
		if b := value[i]; (b < ' ' && b != '\t') || b == 0x7f {
			return false
		}
	}
	return true
}

func resolveMCPSecret(name string) (string, error) {
	path, err := config.DefaultCredentialStorePath()
	if err != nil {
		return "", errors.New("MCP credential store unavailable")
	}
	value, err := config.NewFileCredentialStore(path).Resolve(name)
	if errors.Is(err, config.ErrCredentialNotFound) {
		return "", fmt.Errorf("MCP secret %q: %w", name, config.ErrCredentialNotFound)
	}
	if err != nil || strings.ContainsRune(value, '\x00') {
		return "", fmt.Errorf("MCP secret %q could not be resolved", name)
	}
	return value, nil
}

func resolveHeader(value string) (string, error) {
	return resolveHeaderValues(value, nil)
}

// Scan only the configured text. A resolved value containing another reference
// is opaque data, never a second lookup. Keep bare substitutions for detecting
// replies which echo just the token, without the surrounding header text.
func resolveHeaderValues(value string, sensitive *credentials) (string, error) {
	var out strings.Builder
	for {
		start := headerReferenceStart.FindStringIndex(value)
		if start == nil {
			break
		}
		out.WriteString(value[:start[0]])
		ref, rest, ok := strings.Cut(value[start[0]:], "}")
		if !ok {
			return "", errors.New("invalid MCP header credential reference")
		}
		ref += "}"
		var resolved string
		if name, ok := config.EnvName(ref); ok {
			resolved = os.Getenv(name)
			if resolved == "" {
				return "", &ErrMissingEnv{Name: name}
			}
		} else if name, ok := config.SecretName(ref); ok {
			var err error
			resolved, err = resolveMCPSecret(name)
			if err != nil {
				return "", err
			}
		} else {
			return "", errors.New("invalid MCP header credential reference")
		}
		if sensitive != nil {
			sensitive.add(resolved)
		}
		out.WriteString(resolved)
		value = rest
	}
	if out.Len() != 0 {
		out.WriteString(value)
		value = out.String()
	}
	if !validHeaderValue(value) {
		return "", errors.New("invalid MCP header value")
	}
	return value, nil
}

// Package wireroute resolves the destination shared by provider adapters and route evidence.
package wireroute

import (
	"errors"
	"net/url"
	"strings"

	"github.com/edynasty/LumenCortex/config"
)

// Endpoint returns the adapter's request URL, or an empty string when no
// destination is configured. An explicit endpoint supersedes the base URL.
// The result may contain credentials: never log it or persist it as evidence.
func Endpoint(pkg, base, endpoint string) (string, error) {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		base = strings.TrimSpace(base)
		if strings.Trim(base, "/") == "" {
			return "", nil
		}
		u, err := url.Parse(base)
		if err != nil || u.Host == "" {
			return "", errors.New("invalid provider baseURL: expected http or https URL")
		}
		switch pkg {
		case config.PackageAnthropicMessages:
			endpoint = u.JoinPath("v1/messages").String()
		case config.PackageOpenAIResponses:
			if !strings.HasSuffix(strings.TrimRight(u.Path, "/"), "/v1") {
				u = u.JoinPath("v1")
			}
			endpoint = u.JoinPath("responses").String()
		default:
			endpoint = u.JoinPath("chat/completions").String()
		}
	}
	if !strings.HasPrefix(endpoint, "http://") && !strings.HasPrefix(endpoint, "https://") {
		return "", errors.New("endpoint must use http or https")
	}
	return endpoint, nil
}

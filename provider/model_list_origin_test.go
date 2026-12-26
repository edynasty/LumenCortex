package provider

import (
	"github.com/edynasty/LumenCortex/config"
	"testing"
)

func TestResponsesListCannotReplaceAuthority(t *testing.T) {
	for _, host := range []string{"https://responses", "http://responses/"} {
		if addr, err := modelListURL(config.ResolvedProvider{Package: config.PackageOpenAIResponses, Endpoint: host}); err == nil {
			t.Fatalf("bare host became a list URL %s", addr)
		}
	}
	addr, err := modelListURL(config.ResolvedProvider{Package: config.PackageOpenAIResponses, Endpoint: "https://responses/team%2Fa/v1/responses?key=private"})
	if err != nil || addr != "https://responses/team%2Fa/v1/models" {
		t.Fatalf("bad derived URL %q, %v", addr, err)
	}
}

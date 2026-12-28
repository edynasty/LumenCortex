package hostapi_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

var v18DTOs = map[string]bool{}

var v18WireSamples = map[string]string{
	"ProvidersTestConnectionRequest": `{"scope":{"workspaceId":"example","sessionId":"example"},"providerId":"example","draft":{"package":"example","baseUrl":"example","apiKey":"example"}}`,
	"ProvidersDiscoverModelsRequest": `{"scope":{"workspaceId":"example","sessionId":"example"},"providerId":"example","draft":{"package":"example","baseUrl":"example","apiKey":"example"}}`,
	"ProviderProbeDraft":             `{"package":"example","baseUrl":"example","apiKey":"example"}`,
	"ProviderProbeFailure":           `{"reason":"upstream_status","httpStatus":500}`,
	"ProvidersTestConnectionView":    `{"ok":true,"modelCount":2,"failure":{"reason":"unauthorized","httpStatus":401}}`,
	"ProvidersDiscoverModelsView":    `{"models":["example"],"truncated":true,"failure":{"reason":"timeout"}}`,
}

func init() {
	for _, value := range []any{
		hostapi.ProvidersTestConnectionRequest{}, hostapi.ProvidersTestConnectionView{},
		hostapi.ProvidersDiscoverModelsRequest{}, hostapi.ProvidersDiscoverModelsView{},
		hostapi.ProviderProbeDraft{}, hostapi.ProviderProbeFailure{},
	} {
		register(value)
		v18DTOs[reflect.TypeOf(value).Name()] = true
	}
	openEnums[reflect.TypeOf(hostapi.ProviderProbeReason(""))] = []string{
		string(hostapi.ProviderProbeCredentialMissing), string(hostapi.ProviderProbeUnauthorized),
		string(hostapi.ProviderProbeUpstreamStatus), string(hostapi.ProviderProbeTimeout),
		string(hostapi.ProviderProbeUnreachable), string(hostapi.ProviderProbeInvalidResponse),
	}
}

// 1.8 appends exactly two methods and one capability that no frozen schema names.
func TestV18AddsOnlyTheProviderProbe(t *testing.T) {
	for _, m := range hostapi.Catalog()[206:208] {
		if m.Since != "1.8" || m.Capability != hostapi.CapProvidersProbe || hostapi.MethodAvailableAt(m, 7) || !hostapi.MethodAvailableAt(m, 8) {
			t.Errorf("bad negotiation for %+v", m)
		}
	}
	before := schemaCapabilityNames(t, "schema/host-api-v1.7.json")
	for _, name := range schemaCapabilityNames(t, "schema/host-api-v1.8.json") {
		if hostapi.IsV18AddedCapability(name) == slices.Contains(before, name) {
			t.Errorf("IsV18AddedCapability(%q) does not match the frozen 1.7 schema", name)
		}
	}
}

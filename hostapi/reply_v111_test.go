package hostapi_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

var v111DTOs = map[string]bool{}

// isV111Field names the fields 1.11 added to views that older schemas already describe.
func isV111Field(dto, field string) bool {
	switch dto {
	case "MessageViewEntry":
		return field == "toolOutcome" || field == "toolExitCode" || field == "toolDurationMs"
	case "MessageToolCallView":
		return field == "target" || field == "moreTargets"
	}
	return false
}

var v111WireSamples = map[string]string{
	"WatchReplyRequest": `{"scope":{"workspaceId":"example","sessionId":"example"}}`,
	"ReplyItem":         `{"kind":"append","attempt":7,"text":"example","thought":"example","truncated":true,"tool":"example","toolBytes":42,"seq":9}`,
}

func init() {
	for _, value := range []any{hostapi.WatchReplyRequest{}, hostapi.ReplyItem{}} {
		register(value)
		v111DTOs[reflect.TypeOf(value).Name()] = true
	}
	openEnums[reflect.TypeOf(hostapi.ReplyItemKind(""))] = []string{
		string(hostapi.ReplyOpen), string(hostapi.ReplyAppend), string(hostapi.ReplyReset), string(hostapi.ReplyStored),
	}
}

// 1.11 appends exactly one stream and one capability that no frozen schema names.
func TestV111AddsOnlyTheLiveReply(t *testing.T) {
	added := slices.DeleteFunc(hostapi.Catalog()[211:], func(m hostapi.Method) bool { return !hostapi.MethodAvailableAt(m, 11) })
	if len(added) != 1 || added[0].Name != hostapi.MethodWatchReply || added[0].Kind != hostapi.KindStream || added[0].Capability != hostapi.CapReplyWatch ||
		hostapi.MethodAvailableAt(added[0], 10) || !hostapi.MethodAvailableAt(added[0], 11) {
		t.Fatalf("bad 1.11 catalog: %+v", added)
	}
	before := schemaCapabilityNames(t, "schema/host-api-v1.10.json")
	for _, name := range schemaCapabilityNames(t, "schema/host-api-v1.11.json") {
		if hostapi.IsV111AddedCapability(name) == slices.Contains(before, name) {
			t.Errorf("IsV111AddedCapability(%q) does not match the frozen 1.10 schema", name)
		}
	}
}

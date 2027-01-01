package hostclient

import (
	"slices"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestDispatchBatchSDKAuthority(t *testing.T) {
	const method = hostapi.MethodDispatchStartBatch
	caps := append(hostapi.DispatchRequired(method), hostapi.CapDispatchExecute)
	client := func(v string, grants []string) *Client {
		return p3cSDKClient(&p3cSDKTransport{}, v, hostapi.TransportDaemon, grants...)
	}
	if err := client("1.24", caps).requireBot(method); err != nil {
		t.Fatal(err)
	}
	if err := client("1.23", caps).requireBot(method); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatal("batch exposed to 1.23", err)
	}
	for i, missing := range caps {
		if err := client("1.24", slices.Concat(caps[:i], caps[i+1:])).requireBot(method); err == nil {
			t.Fatal("missing grant", missing)
		}
	}
	if _, _, err := client("1.24", caps).DispatchStartBatch(t.Context(), hostapi.IPCCommandMeta{}, hostapi.DispatchStartBatchRequest{External: true}); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
		t.Fatal("external authority", err)
	}
}

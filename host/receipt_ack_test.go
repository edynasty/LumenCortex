package host

import (
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

// P2INC-OPUS-F03: the acknowledgement's command identity must name the acknowledged receipt. The
// daemon transport also checks params/meta equality; this proves the facade-level check on its own.
func TestValidateAcknowledgeTargetBindsCommandIdentity(t *testing.T) {
	ok := hostapi.AcknowledgeReceiptRequest{CommandNamespace: "gns_a", CommandID: "c-1"}
	cases := []struct {
		name string
		req  hostapi.AcknowledgeReceiptRequest
		meta *hostapi.IPCCommandMeta
		want hostapi.Code
	}{
		{"matching meta", ok, &hostapi.IPCCommandMeta{CommandNamespace: "gns_a", CommandID: "c-1"}, ""},
		{"no meta", ok, nil, ""},
		{"other command id", ok, &hostapi.IPCCommandMeta{CommandNamespace: "gns_a", CommandID: "c-2"}, hostapi.CodeInvalidArgument},
		{"other namespace", ok, &hostapi.IPCCommandMeta{CommandNamespace: "gns_b", CommandID: "c-1"}, hostapi.CodeInvalidArgument},
		{"empty id", hostapi.AcknowledgeReceiptRequest{CommandNamespace: "gns_a"}, nil, hostapi.CodeInvalidArgument},
		{"padded id", hostapi.AcknowledgeReceiptRequest{CommandNamespace: "gns_a", CommandID: " c-1"}, nil, hostapi.CodeInvalidArgument},
		{"too long", hostapi.AcknowledgeReceiptRequest{CommandNamespace: "gns_a", CommandID: strings.Repeat("x", 129)}, nil, hostapi.CodeInvalidArgument},
	}
	for _, c := range cases {
		err := ValidateAcknowledgeTarget(c.req, c.meta)
		if got := hostapi.CodeOf(err); got != c.want {
			t.Errorf("%s: code %q, want %q (%v)", c.name, got, c.want, err)
		}
	}
}

package anthropic

import (
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

// A legacy budget client reports the output each effort needs: none needs one token, a level needs its budget
// plus 1024 output tokens. An adaptive client and an unknown level report no requirement.
func TestPlannedOutputForLegacyEffort(t *testing.T) {
	legacy, err := FromModel(config.ResolvedModel{Ref: "p/m", ProviderID: "p", ModelID: "m", BaseURL: "https://example.test"}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var planner protocol.EffortOutputPlanner = legacy
	cases := []struct {
		effort string
		want   int
		known  bool
	}{
		{"", 1, true},
		{"none", 1, true},
		{"minimal", 2048, true},
		{"low", 2048, true},
		{"medium", 5120, true},
		{"high", 9216, true},
		{"xhigh", 13312, true},
		{"max", 17408, true},
		{"ultra", 0, false},
	}
	for _, c := range cases {
		got, known := planner.MinimumOutputForEffort(c.effort)
		if got != c.want || known != c.known {
			t.Errorf("legacy %q: got (%d, %v), want (%d, %v)", c.effort, got, known, c.want, c.known)
		}
	}

	adaptive, err := FromModel(config.ResolvedModel{Ref: "p/m", ProviderID: "p", ModelID: "m", BaseURL: "https://example.test", ReasoningFormat: config.ReasoningAdaptive}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, effort := range []string{"", "high"} {
		if got, known := adaptive.MinimumOutputForEffort(effort); got != 0 || known {
			t.Errorf("adaptive %q: got (%d, %v), want (0, false)", effort, got, known)
		}
	}
}

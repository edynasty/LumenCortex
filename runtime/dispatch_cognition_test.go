package runtime

import (
	"slices"
	"testing"
)

func TestDispatchCognitionCeiling(t *testing.T) {
	for _, tc := range []struct {
		mode  string
		tools []string
	}{{"disabled", nil}, {"invalid", nil}, {"read_only", []string{"recall_experiences", "assess_cognition"}}, {"read_propose", []string{"recall_experiences", "assess_cognition", "adopt_experience", "propose_experience"}}} {
		if len(dispatchCognitionTools(tc.mode, false)) != 0 || !slices.Equal(dispatchCognitionTools(tc.mode, true), tc.tools) {
			t.Fatal("project switch or mask expanded", tc.mode)
		}
	}
}

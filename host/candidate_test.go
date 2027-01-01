package host

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestCandidateRejectsAmbiguousWire(t *testing.T) {
	body := `{"botId":"bot","spec":{"specVersion":2,"goalId":"g","bindingId":"b","harness":"lcx","activation":"ready_only","objective":"report","paths":[],"candidate":{"mode":"report_keys","requiredKeys":["result"],"targetBranch":"refs/heads/main","baseOid":"` + strings.Repeat("a", 40) + `"},"limits":{"maxRequests":1,"maxTools":0,"maxWallMs":500,"verifyMs":0,"maxChangedFiles":0,"maxChangeBytes":0,"maxPatchBytes":0,"deadlineMs":2000000000000}}}`
	decode := func(s string) error {
		_, err := DecodeDispatchRequest(hostapi.MethodDispatchPrepareOrderV2, json.RawMessage(s))
		return err
	}
	if err := decode(body); err != nil {
		t.Fatal(err)
	}
	for from, to := range map[string]string{`"specVersion":2`: `"specVersion":3`, `"verifyMs":0`: `"verifyMs":0,"verify\u004ds":1`, `"maxWallMs":500`: `"maxWallMs":5e2`, `"candidate":`: `"unknown":true,"candidate":`, `"objective":`: `"baselineAcceptance":{"status":"not_green"},"objective":`, `"lcx"`: `"omp"`, `"report_keys"`: `"checks"`} {
		if err := decode(strings.Replace(body, from, to, 1)); err == nil {
			t.Fatalf("accepted %s", to)
		}
	}
}

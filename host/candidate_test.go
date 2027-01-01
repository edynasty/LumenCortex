package host

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestDeliveryGoalModeIsExplicit(t *testing.T) {
	check := `[{"id":"unit","specDigest":"sha256:` + strings.Repeat("b", 64) + `","approvalEpoch":1}]`
	common := `{"botId":"bot","bindingId":"binding","mode":"continuous","objective":"fix","limits":{"maxRequests":2,"maxAttempts":2,"maxTools":0,"maxActiveMs":1000,"deadlineMs":1},"acceptance":{"baseOid":"` + strings.Repeat("a", 40) + `","targetBranch":"refs/heads/main",`
	report := common + `"mode":"report_keys","requiredKeys":["result"]}}`
	checks := common + `"mode":"checks","guardChecks":` + check + `,"allowedChecks":` + check + `}}`
	for _, method := range []string{hostapi.MethodGoalCreateV2, "goal.createDelivery"} {
		got, err := DecodeGoalRequest(method, json.RawMessage(checks))
		if p, ok := got.(*hostapi.GoalCreateRequestV2); err != nil || !ok || p.Acceptance.Mode != "checks" {
			t.Fatalf("%s: %T %v", method, got, err)
		}
		if _, err := DecodeGoalRequest(method, json.RawMessage(strings.Replace(checks, `"botId"`, `"delivery":true,"botId"`, 1))); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
			t.Fatalf("%s: mode field changed frozen contract: %v", method, err)
		}
	}
	if _, err := DecodeGoalRequest(hostapi.MethodGoalCreateV2, json.RawMessage(report)); err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeGoalRequest("goal.createDelivery", json.RawMessage(report)); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Fatalf("report-only delivery: %v", err)
	}
}

func TestDeliveryDispatchPreflight(t *testing.T) {
	oid := strings.Repeat("a", 40)
	const prefix = `{"botId":"bot","goalId":"g",`
	source := prefix + `"dispatchId":"d","sourceCommit":"` + oid + `","expectedRevision":2,`
	merge := source + `"targetRef":"refs/lcx/delivery/g","expectedOldOid":"` + oid + `","verifyMs":15,"expiryMs":1}`
	resolution := prefix + `"mergeId":"m","actualOid":"` + oid + `","expectedFence":1,"evidenceDigest":"sha256:` + strings.Repeat("b", 64) + `"}`
	for _, tc := range []struct{ method, good, from, to string }{
		{"merge", merge, "refs/lcx/delivery/g", "refs/lcx/delivery/other"},
		{"merge", merge, `"expectedOldOid":"` + oid, `"expectedOldOid":"HEAD`},
		{"merge", merge, `"verifyMs":15`, `"verifyMs":0`},
		{"merge", merge, `"verifyMs":15`, `"verifyMs":86400001`},
		{"merge", merge, `"expiryMs":1`, `"expiryMs":0`},
		{"merge", merge, `"expiryMs":1`, `"expiryMs":1,"resolution":"applied"`},
		{"merges", prefix + `"limit":50}`, `50`, `51`},
		{"cancelMerge", source + `"expectedFence":0}`, `"expectedFence":0`, `"expectedFence":1`},
		{"cancelMerge", source + `"mergeId":"m","expectedFence":0}`, `,"expectedFence":0`, ``},
		{"resolveMerge", resolution, `"expectedFence":1`, `"expectedFence":0`},
		{"resolveMerge", resolution, `sha256:`, `md5:`},
		{"resolveMerge", resolution, `"actualOid":`, `"resolution":"applied","actualOid":`},
	} {
		method := "bot.dispatch." + tc.method
		if _, err := DecodeDispatchRequest(method, json.RawMessage(tc.good)); err != nil {
			t.Fatalf("%s valid replay: %v", method, err)
		}
		bad := strings.Replace(tc.good, tc.from, tc.to, 1)
		if _, err := DecodeDispatchRequest(method, json.RawMessage(bad)); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
			t.Fatalf("%s accepted %q: %v", method, bad, err)
		}
	}
}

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

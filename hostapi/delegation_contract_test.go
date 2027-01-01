package hostapi_test

import (
	"github.com/edynasty/LumenCortex/hostapi"
	"reflect"
)

var v123DTOs = map[string]bool{}

func init() {
	for _, dto := range []any{
		hostapi.BudgetCeiling{},
		hostapi.GoalBudgetUpdateRequestV2{},
		hostapi.EnvelopeSpec{},
		hostapi.PrepareEnvelopeRequest{},
		hostapi.EnvelopeCAS{},
		hostapi.EnvelopeQuery{},
		hostapi.EnvelopeResult{},
		hostapi.EnvelopeView{},
		hostapi.EnvelopePage{},
		hostapi.DispatchHoldQuery{},
		hostapi.DispatchHoldView{},
		hostapi.DispatchHoldPage{},
		hostapi.DispatchHoldResolution{},
		hostapi.DispatchHoldReceipt{},
		hostapi.HubRespawnDriftedRequest{},
	} {
		register(dto)
		v123DTOs[reflect.TypeOf(dto).Name()] = true
	}
}
func v123Constraints(dto, name string, p map[string]any) {
	switch name {
	case "scope":
		if dto != "HubRespawnDriftedRequest" {
			p["not"] = map[string]any{"required": []string{"sessionId"}}
		}
	case "expectedRevision", "expectedFence", "expectedContractRev", "expiresMs":
		p["minimum"] = 1
	case "limit":
		p["minimum"], p["maximum"] = 1, 50
	case "after":
		if dto == "DispatchHoldQuery" {
			p["minimum"] = 0
		}
	case "expectedDigest", "digest":
		p["pattern"] = `^sha256:[0-9a-f]{64}$`
	case "processTreeStopped", "checkoutClean", "externalSessionClosed":
		p["const"] = true
	case "networkPolicy", "maxCognitionMode":
		p["const"] = "disabled"
	case "allowedPaths":
		p["maxItems"] = 32
	case "attachmentId", "home", "envelopeId", "incarnation", "dispatchId", "taskId", "goalId", "botId", "bindingId", "workUnitId", "childSessionId":
		p["minLength"], p["x-max-utf8-bytes"] = 1, 128
	}
}

var v123WireSamples = map[string]string{
	"BudgetCeiling":             `{"limits":{"maxAttempts":4,"maxRequests":4,"maxTools":4,"maxActiveMs":6000,"deadlineMs":100000},"maxExtDispatches":1,"maxExtWallMs":1}`,
	"GoalBudgetUpdateRequestV2": `{"botId":"fixture","goalId":"g","expectedRevision":1,"expectedDigest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","routineId":"fixture","routineDigest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","routineRevision":1,"grantId":"fixture","grantRevision":1,"before":{"limits":{"maxAttempts":4,"maxRequests":4,"maxTools":4,"maxActiveMs":6000,"deadlineMs":100000},"maxExtDispatches":1,"maxExtWallMs":1},"after":{"limits":{"maxAttempts":4,"maxRequests":4,"maxTools":4,"maxActiveMs":6000,"deadlineMs":100000},"maxExtDispatches":1,"maxExtWallMs":1}}`,
	"EnvelopeSpec":              `{"goalId":"g","bindingId":"fixture","targetRef":"refs/lcx/delivery/g","allowedPaths":["src"],"readOnlyPaths":["docs"],"protectedPaths":["config"],"allowedHarnesses":["lcx"],"allowedProfiles":["default"],"candidate":{"mode":"checks","baseOid":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","targetBranch":"refs/heads/main","guardChecks":[{"id":"unit","specDigest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","approvalEpoch":1}],"allowedChecks":[{"id":"unit","specDigest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","approvalEpoch":1}]},"maxPerOrderLimits":{"maxRequests":1,"maxTools":1,"maxWallMs":1000,"deadlineMs":100000,"maxChangedFiles":1,"maxChangeBytes":128,"maxPatchBytes":1256,"verifyMs":2000},"externalFallback":false,"maxPublishVerifyMs":1,"allowAutoMerge":true,"activation":"ready_only","maxCognitionMode":"disabled","networkPolicy":"disabled","expiresMs":100000}`,
	"PrepareEnvelopeRequest":    `{"botId":"fixture","expectedRevision":1,"spec":{"goalId":"g","bindingId":"fixture","targetRef":"refs/lcx/delivery/g","allowedPaths":["src"],"readOnlyPaths":["docs"],"protectedPaths":["config"],"allowedHarnesses":["lcx"],"allowedProfiles":["default"],"candidate":{"mode":"checks","baseOid":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","targetBranch":"refs/heads/main","guardChecks":[{"id":"unit","specDigest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","approvalEpoch":1}],"allowedChecks":[{"id":"unit","specDigest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","approvalEpoch":1}]},"maxPerOrderLimits":{"maxRequests":1,"maxTools":1,"maxWallMs":1000,"deadlineMs":100000,"maxChangedFiles":1,"maxChangeBytes":128,"maxPatchBytes":1256,"verifyMs":2000},"externalFallback":false,"maxPublishVerifyMs":1,"allowAutoMerge":true,"activation":"ready_only","maxCognitionMode":"disabled","networkPolicy":"disabled","expiresMs":100000}}`,
	"EnvelopeCAS":               `{"botId":"fixture","envelopeId":"fixture","expectedRevision":1,"expectedDigest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","external":false}`,
	"EnvelopeQuery":             `{"botId":"fixture","goalId":"g","cursor":"fixture","limit":2}`,
	"EnvelopeResult":            `{"botId":"fixture","goalId":"g","envelopeId":"fixture","revision":1,"digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","state":"active","expiresMs":100000}`,
	"EnvelopeView":              `{"receipt":{"botId":"fixture","goalId":"g","envelopeId":"fixture","revision":1,"digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","state":"active","expiresMs":100000},"workspaceId":"fixture","incarnation":"fixture","scopeGeneration":1,"authorityRevision":1,"clientId":"fixture","generation":"fixture","spec":{"goalId":"g","bindingId":"fixture","targetRef":"refs/lcx/delivery/g","allowedPaths":["src"],"readOnlyPaths":["docs"],"protectedPaths":["config"],"allowedHarnesses":["lcx"],"allowedProfiles":["default"],"candidate":{"mode":"checks","baseOid":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","targetBranch":"refs/heads/main","guardChecks":[{"id":"unit","specDigest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","approvalEpoch":1}],"allowedChecks":[{"id":"unit","specDigest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","approvalEpoch":1}]},"maxPerOrderLimits":{"maxRequests":1,"maxTools":1,"maxWallMs":1000,"deadlineMs":100000,"maxChangedFiles":1,"maxChangeBytes":128,"maxPatchBytes":1256,"verifyMs":2000},"externalFallback":false,"maxPublishVerifyMs":1,"allowAutoMerge":true,"activation":"ready_only","maxCognitionMode":"disabled","networkPolicy":"disabled","expiresMs":100000},"configDigest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","deliveryPolicy":"fixture","noBusinessAcceptanceCriterion":true}`,
	"EnvelopePage":              `{"items":[],"nextCursor":"fixture"}`,
	"DispatchHoldQuery":         `{"scope":{"workspaceId":"w"},"attachmentId":"fixture","after":0,"limit":2}`,
	"DispatchHoldView":          `{"home":"fixture","dispatchId":"fixture","incarnation":"fixture","checkoutId":"fixture","harness":"fixture","state":"active","fence":1,"untilMs":1,"digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","executorUnconfirmed":true,"effectUnconfirmed":true}`,
	"DispatchHoldPage":          `{"items":[],"nextCursor":1}`,
	"DispatchHoldResolution":    `{"scope":{"workspaceId":"w"},"attachmentId":"fixture","home":"fixture","dispatchId":"fixture","incarnation":"fixture","checkoutId":"fixture","expectedFence":1,"digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","processTreeStopped":true,"checkoutClean":true,"externalSessionClosed":true}`,
	"DispatchHoldReceipt":       `{"home":"fixture","dispatchId":"fixture","fence":1,"state":"active","proofDigest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`,
	"HubRespawnDriftedRequest":  `{"scope":{"workspaceId":"w","sessionId":"parent"},"attachmentId":"fixture","taskId":"fixture","childSessionId":"fixture","workUnitId":"fixture","expectedContractRev":1,"expectedRevision":1}`,
}

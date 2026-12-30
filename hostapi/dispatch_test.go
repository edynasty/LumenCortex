package hostapi_test

import (
	"github.com/edynasty/LumenCortex/hostapi"
	"reflect"
)

func v118Constraints(field string, p map[string]any) {
	switch field {
	case "botId", "orderId", "goalId", "bindingId", "dispatchId", "workOrderRef", "instructionRef", "sessionId", "runId", "permissionId":
		p["pattern"] = `^[A-Za-z0-9._:-]{1,128}$`
	case "expectedDigest", "finalSha256":
		p["pattern"] = `^sha256:[0-9a-f]{64}$`
	case "expectedControlRevision", "expectedOrderRevision", "fence", "epoch", "deadlineMs", "maxWallMs":
		p["minimum"] = 1
	case "maxTools", "maxRequests", "maxChangedFiles", "maxChangeBytes", "maxPatchBytes":
		p["minimum"] = 0
	case "activation":
		p["enum"] = []string{"ready_only", "managed"}
	case "decision":
		p["enum"] = []string{"allow_once", "reject_once"}
	case "harness":
		p["enum"] = []string{"lcx", "omp"}
	case "limit":
		p["minimum"], p["maximum"] = 1, 50
	}
}

var v118DTOs = map[string]bool{}

func init() {
	for _, dto := range []any{
		hostapi.DispatchPageRequest{},
		hostapi.DispatchHarnessRequest{},
		hostapi.DispatchGetRequest{},
		hostapi.WorkOrderRequest{},
		hostapi.PrepareOrderRequest{},
		hostapi.OrderDecisionRequest{},
		hostapi.DispatchInstructionRequest{},
		hostapi.DispatchStartRequest{},
		hostapi.DispatchSteerRequest{},
		hostapi.DispatchStopRequest{},
		hostapi.DispatchPermissionRequest{},
		hostapi.DispatchLimits{},
		hostapi.WorkOrderSpec{},
		hostapi.WorkOrderView{},
		hostapi.WorkOrderPage{},
		hostapi.BoundWorkspace{},
		hostapi.BoundWorkspaces{},
		hostapi.DispatchHarnessView{},
		hostapi.DispatchHarnessesView{},
		hostapi.DispatchResult{},
		hostapi.DispatchRunRef{},
		hostapi.DispatchPermission{},
		hostapi.DispatchView{},
		hostapi.DispatchListView{},
		hostapi.DispatchChanges{},
		hostapi.DispatchEvidenceView{},
		hostapi.DispatchEffectsView{},
		hostapi.DispatchEvent{},
		hostapi.DispatchHistoryView{},
	} {
		register(dto)
		v118DTOs[reflect.TypeOf(dto).Name()] = true
	}
}

var v118WireSamples = map[string]string{
	"DispatchPageRequest":        `{"botId":"muse","cursor":"example","limit":1,"includeBlocked":true}`,
	"DispatchHarnessRequest":     `{"botId":"muse","bindingId":"b1","model":"local/offline","mode":"plan"}`,
	"DispatchGetRequest":         `{"botId":"muse","dispatchId":"d1"}`,
	"WorkOrderRequest":           `{"botId":"muse","orderId":"order_1","goalId":"goal_1","cursor":"example","limit":1}`,
	"PrepareOrderRequest":        `{"botId":"muse","spec":{"goalId":"goal_1","bindingId":"b1","harness":"omp","objective":"example","paths":["src"],"finalSha256":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","model":"local/offline","mode":"plan","activation":"ready_only","limits":{"maxRequests":1,"maxTools":1,"maxWallMs":1,"deadlineMs":1800000000000,"maxChangedFiles":1,"maxChangeBytes":1,"maxPatchBytes":1,"externalFallback":true}}}`,
	"OrderDecisionRequest":       `{"botId":"muse","orderId":"order_1","expectedOrderRevision":1,"expectedDigest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`,
	"DispatchInstructionRequest": `{"botId":"muse","dispatchId":"d1","expectedControlRevision":1,"instruction":"example"}`,
	"DispatchStartRequest":       `{"botId":"muse","bindingId":"b1","workOrderRef":"order_1","expectedOrderRevision":1,"harness":"omp"}`,
	"DispatchSteerRequest":       `{"botId":"muse","dispatchId":"d1","expectedControlRevision":1,"instructionRef":"i1"}`,
	"DispatchStopRequest":        `{"botId":"muse","dispatchId":"d1","expectedControlRevision":1,"reason":"no_longer_needed"}`,
	"DispatchPermissionRequest":  `{"botId":"muse","dispatchId":"d1","sessionId":"example","runId":"example","epoch":1,"fence":1,"permissionId":"example","decision":"allow_once"}`,
	"DispatchLimits":             `{"maxRequests":1,"maxTools":1,"maxWallMs":1,"deadlineMs":1800000000000,"maxChangedFiles":1,"maxChangeBytes":1,"maxPatchBytes":1,"externalFallback":true}`,
	"WorkOrderSpec":              `{"goalId":"goal_1","bindingId":"b1","harness":"omp","objective":"example","paths":["src"],"finalSha256":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","model":"local/offline","mode":"plan","activation":"ready_only","limits":{"maxRequests":1,"maxTools":1,"maxWallMs":1,"deadlineMs":1800000000000,"maxChangedFiles":1,"maxChangeBytes":1,"maxPatchBytes":1,"externalFallback":true}}`,
	"WorkOrderView":              `{"orderId":"order_1","revision":1,"state":"running","digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","grantId":"example","configDigest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","routineId":"example","episodeId":"example","spec":{"goalId":"goal_1","bindingId":"b1","harness":"omp","objective":"example","paths":["src"],"finalSha256":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","model":"local/offline","mode":"plan","activation":"ready_only","limits":{"maxRequests":1,"maxTools":1,"maxWallMs":1,"deadlineMs":1800000000000,"maxChangedFiles":1,"maxChangeBytes":1,"maxPatchBytes":1,"externalFallback":true}}}`,
	"WorkOrderPage":              `{"orders":[{"orderId":"order_1","revision":1,"state":"running","digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","grantId":"example","configDigest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","routineId":"example","episodeId":"example","spec":{"goalId":"goal_1","bindingId":"b1","harness":"omp","objective":"example","paths":["src"],"finalSha256":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","model":"local/offline","mode":"plan","activation":"ready_only","limits":{"maxRequests":1,"maxTools":1,"maxWallMs":1,"deadlineMs":1800000000000,"maxChangedFiles":1,"maxChangeBytes":1,"maxPatchBytes":1,"externalFallback":true}}}],"nextCursor":"example"}`,
	"BoundWorkspace":             `{"bindingId":"b1","workspaceId":"example","availability":"example","allowedHarnesses":["lcx","omp"],"blockedReason":"example"}`,
	"BoundWorkspaces":            `{"items":[{"bindingId":"b1","workspaceId":"example","availability":"example","allowedHarnesses":["lcx","omp"],"blockedReason":"example"}],"nextCursor":"example"}`,
	"DispatchHarnessView":        `{"harness":"omp","configDigest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","reason":"no_longer_needed","model":"local/offline","mode":"plan","registered":true,"probed":true,"confirmed":true,"admissible":true,"steer":true,"probedMs":1}`,
	"DispatchHarnessesView":      `{"harnesses":[{"harness":"omp","configDigest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","reason":"no_longer_needed","model":"local/offline","mode":"plan","registered":true,"probed":true,"confirmed":true,"admissible":true,"steer":true,"probedMs":1}]}`,
	"DispatchResult":             `{"botId":"muse","orderId":"order_1","dispatchId":"d1","instructionId":"example","state":"running","harness":"omp","digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","revision":1,"controlRevision":1}`,
	"DispatchRunRef":             `{"workspaceId":"example","incarnation":"example","sessionId":"example","runId":"example","checkoutId":"example","epoch":1}`,
	"DispatchPermission":         `{"permissionId":"example","title":"example","options":["allow_once","reject_once"],"fence":1,"target":{"workspaceId":"example","incarnation":"example","sessionId":"example","runId":"example","checkoutId":"example","epoch":1}}`,
	"DispatchView":               `{"dispatchId":"d1","goalId":"goal_1","bindingId":"b1","orderId":"order_1","harness":"omp","state":"running","reason":"no_longer_needed","controlRevision":1,"startedMs":1,"deadlineMs":1800000000000,"target":{"workspaceId":"example","incarnation":"example","sessionId":"example","runId":"example","checkoutId":"example","epoch":1},"permission":{"permissionId":"example","title":"example","options":["allow_once","reject_once"],"fence":1,"target":{"workspaceId":"example","incarnation":"example","sessionId":"example","runId":"example","checkoutId":"example","epoch":1}},"resultId":"example","instructionId":"example"}`,
	"DispatchListView":           `{"items":[{"dispatchId":"d1","goalId":"goal_1","bindingId":"b1","orderId":"order_1","harness":"omp","state":"running","reason":"no_longer_needed","controlRevision":1,"startedMs":1,"deadlineMs":1800000000000,"target":{"workspaceId":"example","incarnation":"example","sessionId":"example","runId":"example","checkoutId":"example","epoch":1},"permission":{"permissionId":"example","title":"example","options":["allow_once","reject_once"],"fence":1,"target":{"workspaceId":"example","incarnation":"example","sessionId":"example","runId":"example","checkoutId":"example","epoch":1}},"resultId":"example","instructionId":"example"}],"nextCursor":"example"}`,
	"DispatchChanges":            `{"files":1,"bytes":1,"patchBytes":1,"complete":true,"withinScope":true,"withinLimits":true,"baseline":"example","digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`,
	"DispatchEvidenceView":       `{"dispatchId":"d1","resultId":"example","orderDigest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","harness":"omp","state":"running","reason":"no_longer_needed","stopReason":"example","finalSha256":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","target":{"workspaceId":"example","incarnation":"example","sessionId":"example","runId":"example","checkoutId":"example","epoch":1},"requests":1,"tools":1,"wallMs":1,"settingsConfirmed":true,"cleanupConfirmed":true,"forced":true,"verified":true,"exitCode":1,"changes":{"files":1,"bytes":1,"patchBytes":1,"complete":true,"withinScope":true,"withinLimits":true,"baseline":"example","digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"accounting":"unknown"}`,
	"DispatchEffectsView":        `{"dispatchId":"d1","state":"running","reason":"no_longer_needed","requiresReview":true,"resolution":"example"}`,
	"DispatchEvent":              `{"state":"running","reason":"no_longer_needed","atMs":1,"revision":1}`,
	"DispatchHistoryView":        `{"events":[{"state":"running","reason":"no_longer_needed","atMs":1,"revision":1}]}`,
}

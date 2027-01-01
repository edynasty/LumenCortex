package hostapi_test

import (
	"reflect"

	"github.com/edynasty/LumenCortex/hostapi"
)

var v122DTOs = map[string]bool{}

func init() {
	for _, dto := range []any{
		hostapi.DispatchMergeRequest{}, hostapi.MergeQuery{}, hostapi.MergeDecision{}, hostapi.MergeResolution{},
		hostapi.DispatchMergeView{}, hostapi.MergePage{}, hostapi.WorktreesVerifyApplyRequest{},
		hostapi.ApplyResolution{}, hostapi.WorktreesVerifyApplyView{}, hostapi.WorktreesPendingApplyRequest{},
	} {
		register(dto)
		v122DTOs[reflect.TypeOf(dto).Name()] = true
	}
}

func v122Constraints(dto, field string, p map[string]any) {
	switch field {
	case "scope":
		p["not"] = map[string]any{"required": []string{"sessionId"}}
	case "attachmentId", "commandId", "namespace":
		p["minLength"], p["x-max-utf8-bytes"] = 1, 128
	case "targetRef":
		p["pattern"] = `^refs/lcx/delivery/[A-Za-z0-9._:-]{1,128}$`
	case "targetBranch":
		p["pattern"], p["x-max-utf8-bytes"] = `^refs/heads/.+$`, 512
	case "mergeId", "cursor":
		p["pattern"] = `^[A-Za-z0-9._:-]{1,128}$`
	case "sourceCommit", "expectedOldOid", "actualOid", "deliveryOid", "expectedHead":
		p["pattern"] = `^(?:[a-f0-9]{40}|[a-f0-9]{64})$`
	case "evidenceDigest", "proofDigest":
		p["pattern"] = `^sha256:[a-f0-9]{64}$`
	case "expectedState":
		p["enum"] = []string{"partial", "outcome_unknown"}
	case "expectedRevision", "expiryMs":
		p["minimum"] = 1
	case "expectedFence":
		p["minimum"] = 0
		if dto == "MergeResolution" {
			p["minimum"] = 1
		}
	case "verifyMs":
		p["minimum"], p["maximum"] = 1, 86_400_000
	default:
		v118Constraints(field, p)
	}
}

const mergeViewFixture = `{"botId":"muse","goalId":"g","dispatchId":"d","mergeId":"m","sourceCommit":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","targetRef":"refs/lcx/delivery/g","expectedOldOid":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","candidateOid":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","candidateTree":"cccccccccccccccccccccccccccccccccccccccc","state":"outcome_unknown","reason":"missing_ref","evidenceDigest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","fence":2,"revision":3,"verifyMs":2000,"expiryMs":1800000000000}`

var v122WireSamples = map[string]string{
	"WorktreesPendingApplyRequest": `{"scope":{"workspaceId":"w"},"attachmentId":"a"}`,
	"DispatchMergeRequest":         `{"botId":"muse","goalId":"g","dispatchId":"d","sourceCommit":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","targetRef":"refs/lcx/delivery/g","expectedOldOid":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","expectedRevision":3,"verifyMs":2000,"expiryMs":1800000000000}`,
	"MergeQuery":                   `{"botId":"muse","goalId":"g","cursor":"pending","limit":20}`,
	"MergeDecision":                `{"botId":"muse","goalId":"g","dispatchId":"d","mergeId":"m","sourceCommit":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","expectedRevision":3,"expectedFence":0}`,
	"MergeResolution":              `{"botId":"muse","goalId":"g","mergeId":"m","actualOid":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","evidenceDigest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","expectedFence":2}`,
	"DispatchMergeView":            mergeViewFixture,
	"MergePage":                    `{"items":[` + mergeViewFixture + `],"nextCursor":"m"}`,
	"WorktreesVerifyApplyRequest":  `{"scope":{"workspaceId":"w"},"attachmentId":"a","goalId":"g","deliveryOid":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","targetBranch":"refs/heads/main","expectedHead":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}`,
	"ApplyResolution":              `{"scope":{"workspaceId":"w"},"attachmentId":"a","namespace":"original","commandId":"apply","expectedState":"partial","proofDigest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`,
	"WorktreesVerifyApplyView":     `{"namespace":"ns","commandId":"apply","state":"partial","reason":"reconciliation_required","deliveryOid":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","proofDigest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`,
}

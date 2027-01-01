package hostapi_test

import (
	"reflect"

	"github.com/edynasty/LumenCortex/hostapi"
)

var v124DTOs = map[string]bool{}

func init() {
	for _, dto := range []any{hostapi.DispatchBatchSlot{}, hostapi.DispatchStartBatchRequest{}, hostapi.DispatchBatchMember{}, hostapi.DispatchBatchResult{}} {
		register(dto)
		v124DTOs[reflect.TypeOf(dto).Name()] = true
	}
}
func v124Constraints(name string, p map[string]any) {
	switch name {
	case "slotNo":
		p["minimum"], p["maximum"] = 1, 8
	case "slots":
		p["minItems"], p["maxItems"] = 1, 8
	case "expectedRevision":
		p["minimum"] = 1
	case "expectedDigest":
		p["pattern"] = `^sha256:[0-9a-f]{64}$`
	case "botId", "bindingId", "orderId", "batchId", "dispatchId":
		p["minLength"], p["x-max-utf8-bytes"] = 1, 128
	case "state":
		p["const"] = "queued"
	}
}

var v124WireSamples = map[string]string{
	"DispatchBatchSlot":         `{"slotNo":7,"orderId":"order-a","expectedRevision":2,"expectedDigest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`,
	"DispatchStartBatchRequest": `{"botId":"bot","bindingId":"binding","slots":[{"slotNo":7,"orderId":"order-a","expectedRevision":2,"expectedDigest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},{"slotNo":2,"orderId":"order-b","expectedRevision":2,"expectedDigest":"sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}]}`,
	"DispatchBatchMember":       `{"slotNo":7,"dispatchId":"batch_7"}`,
	"DispatchBatchResult":       `{"botId":"bot","batchId":"batch","state":"queued","slots":[{"slotNo":7,"dispatchId":"batch_7"},{"slotNo":2,"dispatchId":"batch_2"}]}`,
}

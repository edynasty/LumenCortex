package hostapi_test

import (
	"reflect"

	"github.com/edynasty/LumenCortex/hostapi"
)

var v125DTOs = map[string]bool{}

func init() {
	for _, dto := range []any{hostapi.RosterSeatSpec{}, hostapi.RosterSeatAppointRequest{}, hostapi.SeatCAS{}, hostapi.SeatQuery{}, hostapi.SeatReceipt{}, hostapi.SeatView{}, hostapi.SeatPage{}} {
		register(dto)
		v125DTOs[reflect.TypeOf(dto).Name()] = true
	}
}
func v125Constraints(dto, name string, p map[string]any) {
	switch name {
	case "botId", "seatId", "bindingId", "originSessionId":
		p["minLength"], p["x-max-utf8-bytes"] = 1, 128
	case "paths":
		p["maxItems"] = 32
	case "displayName":
		p["x-max-utf8-bytes"] = 160
	case "expectedRevision", "revision":
		p["minimum"] = 1
	case "limit":
		p["minimum"], p["maximum"] = 1, 50
	case "maxRequests", "maxTools", "maxActiveMs", "maxExtDispatches", "maxExtWallMs":
		p["minimum"] = 0
	case "state":
		p["enum"] = []string{"active", "paused", "archived"}
		if dto == "SeatCAS" {
			p["enum"] = []string{"active", "paused"}
		}
	}
}

var v125WireSamples = map[string]string{
	"RosterSeatSpec":           `{"bindingId":"b","originSessionId":"source","displayName":"API","profileId":"default","paths":["src"],"maxRequests":2,"maxTools":1,"maxActiveMs":1000,"maxExtDispatches":0,"maxExtWallMs":0}`,
	"RosterSeatAppointRequest": `{"botId":"bot","spec":{"bindingId":"b","originSessionId":"source","displayName":"API","profileId":"default","paths":["src"],"maxRequests":2,"maxTools":1,"maxActiveMs":1000,"maxExtDispatches":0,"maxExtWallMs":0}}`,
	"SeatCAS":                  `{"botId":"bot","bindingId":"b","seatId":"seat","expectedRevision":1,"state":"paused","spec":{"bindingId":"b","originSessionId":"source","displayName":"API","profileId":"default","paths":["src"],"maxRequests":2,"maxTools":1,"maxActiveMs":1000,"maxExtDispatches":0,"maxExtWallMs":0}}`,
	"SeatQuery":                `{"botId":"bot","bindingId":"b","cursor":"a","limit":10}`,
	"SeatReceipt":              `{"botId":"bot","seatId":"seat","revision":1,"state":"active"}`,
	"SeatView":                 `{"receipt":{"botId":"bot","seatId":"seat","revision":1,"state":"active"},"spec":{"bindingId":"b","originSessionId":"source","displayName":"API","profileId":"default","paths":["src"],"maxRequests":2,"maxTools":1,"maxActiveMs":1000,"maxExtDispatches":0,"maxExtWallMs":0}}`,
	"SeatPage":                 `{"items":[{"receipt":{"botId":"bot","seatId":"seat","revision":1,"state":"active"},"spec":{"bindingId":"b","originSessionId":"source","displayName":"API","profileId":"default","paths":["src"],"maxRequests":2,"maxTools":1,"maxActiveMs":1000,"maxExtDispatches":0,"maxExtWallMs":0}}],"nextCursor":"seat"}`,
}

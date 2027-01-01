package hostapi

const MethodDispatchStartBatch = "bot.dispatch.startBatch"

var v124Catalog = []Method{
	{MethodDispatchStartBatch, KindCommand, CapDispatchExecute, "DispatchStartBatchRequest", "DispatchBatchResult", false, "1.24"},
}

// Each slot names a separately approved order, not a new authority source.
type DispatchBatchSlot struct {
	SlotNo           int    `json:"slotNo"`
	OrderID          string `json:"orderId"`
	ExpectedRevision int64  `json:"expectedRevision"`
	ExpectedDigest   string `json:"expectedDigest"`
}

type DispatchStartBatchRequest struct {
	BotID     string              `json:"botId"`
	BindingID string              `json:"bindingId"`
	Slots     []DispatchBatchSlot `json:"slots"`
	External  bool                `json:"external,omitempty"`
}

type DispatchBatchMember struct {
	SlotNo     int    `json:"slotNo"`
	DispatchID string `json:"dispatchId"`
}

type DispatchBatchResult struct {
	BotID   string                `json:"botId"`
	BatchID string                `json:"batchId"`
	State   string                `json:"state"`
	Slots   []DispatchBatchMember `json:"slots"`
}

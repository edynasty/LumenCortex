package hostapi

const (
	MethodRosterAppoint = "bot.roster.appoint"
	MethodRosterClone   = "bot.roster.clone"
	MethodRosterUpdate  = "bot.roster.update"
	MethodRosterArchive = "bot.roster.archive"
	MethodRosterList    = "bot.roster.list"
)

var v125Catalog = []Method{
	{MethodRosterAppoint, KindCommand, CapDispatchExecute, "RosterSeatAppointRequest", "SeatReceipt", false, "1.25"},
	{MethodRosterClone, KindCommand, CapDispatchExecute, "SeatCAS", "SeatReceipt", false, "1.25"},
	{MethodRosterUpdate, KindCommand, CapDispatchExecute, "SeatCAS", "SeatReceipt", false, "1.25"},
	{MethodRosterArchive, KindCommand, CapDispatchExecute, "SeatCAS", "SeatReceipt", false, "1.25"},
	{MethodRosterList, KindQuery, CapDispatchInspect, "SeatQuery", "SeatPage", true, "1.25"},
}

func IsRosterMethod(name string) bool {
	for _, m := range v125Catalog {
		if m.Name == name {
			return true
		}
	}
	return false
}

type RosterSeatSpec struct {
	BindingID       string   `json:"bindingId"`
	OriginSessionID string   `json:"originSessionId,omitempty"`
	DisplayName     string   `json:"displayName"`
	ProfileID       string   `json:"profileId"`
	Paths           []string `json:"paths"`
	MaxRequests     int64    `json:"maxRequests"`
	MaxTools        int64    `json:"maxTools"`
	MaxActiveMS     int64    `json:"maxActiveMs"`
	MaxExternal     int64    `json:"maxExtDispatches"`
	MaxExternalMS   int64    `json:"maxExtWallMs"`
}
type RosterSeatAppointRequest struct {
	BotID string         `json:"botId"`
	Spec  RosterSeatSpec `json:"spec"`
}
type SeatCAS struct {
	BotID            string          `json:"botId"`
	BindingID        string          `json:"bindingId"`
	SeatID           string          `json:"seatId"`
	ExpectedRevision int64           `json:"expectedRevision"`
	State            string          `json:"state,omitempty"`
	Spec             *RosterSeatSpec `json:"spec,omitempty"`
}
type SeatQuery struct {
	BotID     string `json:"botId"`
	BindingID string `json:"bindingId"`
	Cursor    string `json:"cursor,omitempty"`
	Limit     int    `json:"limit"`
}
type SeatReceipt struct {
	BotID    string `json:"botId"`
	SeatID   string `json:"seatId"`
	Revision int64  `json:"revision"`
	State    string `json:"state"`
}
type SeatView struct {
	Receipt SeatReceipt    `json:"receipt"`
	Spec    RosterSeatSpec `json:"spec"`
}
type SeatPage struct {
	Items      []SeatView `json:"items"`
	NextCursor string     `json:"nextCursor,omitempty"`
}

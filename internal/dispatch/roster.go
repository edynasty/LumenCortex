package dispatch

import (
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/internal/bot"
)

type SeatSpec struct {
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

type Seat struct {
	SeatSpec
	ID, BotID, State            string
	AuthorityRevision, Revision int64
}
type SeatCommand struct {
	Action, OperationID, Actor, IntentDigest, BotID, ID, State string
	AuthorityRevision, Revision                                int64
	Spec                                                       SeatSpec
}
type SeatReceipt struct {
	ID, State string
	Revision  int64
}

func (p SeatSpec) Valid() bool {
	if !idPattern.MatchString(p.BindingID) || p.OriginSessionID != "" && !idPattern.MatchString(p.OriginSessionID) || p.ProfileID != "" && !idPattern.MatchString(p.ProfileID) || len(p.DisplayName) > 160 || strings.TrimSpace(p.DisplayName) == "" || !bot.SafeText(p.DisplayName) || len(p.Paths) > 32 || min(p.MaxRequests, p.MaxTools, p.MaxActiveMS, p.MaxExternal, p.MaxExternalMS) < 0 {
		return false
	}
	for i, path := range p.Paths {
		if !validPath(path) || slices.Contains(p.Paths[:i], path) {
			return false
		}
	}
	return true
}
func CognitionRank(mode string) int {
	switch mode {
	case "", "disabled":
		return 0
	case "read_only":
		return 1
	case "read_propose":
		return 2
	}
	return -1
}
func (s Spec) Cognition() string {
	if s.CognitionMode == "" {
		return "disabled"
	}
	return s.CognitionMode
}
func (s Spec) validPosture() bool {
	if s.SeatID == "" && s.SeatRevision == 0 && s.ProfileID == "" && s.ProfileDigest == "" && s.CognitionMode == "" {
		return true
	}
	if s.SpecVersion != 2 || s.EnvelopeID == "" || CognitionRank(s.CognitionMode) < 0 || s.Harness != Native && (CognitionRank(s.CognitionMode) > 0 || s.ProfileID != "") {
		return false
	}
	if s.SeatID == "" {
		return s.SeatRevision == 0 && s.ProfileID == "" && s.ProfileDigest == ""
	}
	return idPattern.MatchString(s.SeatID) && s.SeatRevision > 0 && (s.ProfileID == "" && s.ProfileDigest == "" || idPattern.MatchString(s.ProfileID) && digestPattern.MatchString(s.ProfileDigest))
}
func (p EnvelopeSpec) validProfiles() bool {
	if len(p.AllowedProfiles) == 0 || len(p.AllowedProfiles) > 16 || p.MaxCognitionMode == "" || CognitionRank(p.MaxCognitionMode) < 0 {
		return false
	}
	for i, id := range p.AllowedProfiles {
		if !idPattern.MatchString(id) || slices.Contains(p.AllowedProfiles[:i], id) || id != "default" && (!p.AllowSeatManagement || !digestPattern.MatchString(p.ProfileDigests[id])) {
			return false
		}
	}
	return true
}

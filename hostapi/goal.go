package hostapi

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Host API 1.16. Even session.continuous.* addresses a private Bot Goal,
// never an attached project session. All mutations use global receipts.
const (
	MethodGoalCreate           = "goal.create"
	MethodGoalAuthorize        = "goal.authorize"
	MethodGoalPause            = "goal.pause"
	MethodGoalResume           = "goal.resume"
	MethodGoalCancel           = "goal.cancel"
	MethodGoalGet              = "goal.get"
	MethodGoalList             = "goal.list"
	MethodGoalAttempts         = "goal.attempts"
	MethodGoalEvidence         = "goal.evidence"
	MethodGoalDecisions        = "goal.decisions"
	MethodGoalBudgetGet        = "goal.budget.get"
	MethodGoalBudgetUpdate     = "goal.budget.update"
	MethodGoalEffects          = "goal.effects"
	MethodGoalEffectInspect    = "goal.effect.inspect"
	MethodGoalEffectResolve    = "goal.effect.resolve"
	MethodSessionContinuousGet = "session.continuous.get"
	MethodSessionContinuousSet = "session.continuous.set"

	CapGoalInspect   = "goal.inspect.v1"
	CapGoalManage    = "goal.manage.v1"
	CapGoalAuthorize = "goal.authorize.v1"
)

var v116Catalog = []Method{
	{MethodGoalCreate, KindCommand, CapGoalManage, "GoalCreateRequest", "GoalResult", false, "1.16"},
	{MethodGoalAuthorize, KindCommand, CapGoalAuthorize, "GoalControlRequest", "GoalResult", false, "1.16"},
	{MethodGoalPause, KindCommand, CapGoalManage, "GoalControlRequest", "GoalResult", false, "1.16"},
	{MethodGoalResume, KindCommand, CapGoalManage, "GoalControlRequest", "GoalResult", false, "1.16"},
	{MethodGoalCancel, KindCommand, CapGoalManage, "GoalControlRequest", "GoalResult", false, "1.16"},
	{MethodGoalGet, KindQuery, CapGoalInspect, "GoalGetRequest", "GoalView", true, "1.16"},
	{MethodGoalList, KindQuery, CapGoalInspect, "GoalListRequest", "GoalListView", true, "1.16"},
	{MethodGoalAttempts, KindQuery, CapGoalInspect, "GoalHistoryRequest", "GoalHistoryView", true, "1.16"},
	{MethodGoalEvidence, KindQuery, CapGoalInspect, "GoalHistoryRequest", "GoalHistoryView", true, "1.16"},
	{MethodGoalDecisions, KindQuery, CapGoalInspect, "GoalHistoryRequest", "GoalHistoryView", true, "1.16"},
	{MethodGoalBudgetGet, KindQuery, CapGoalInspect, "GoalGetRequest", "GoalBudgetView", true, "1.16"},
	{MethodGoalBudgetUpdate, KindCommand, CapGoalAuthorize, "GoalBudgetUpdateRequest", "GoalResult", false, "1.16"},
	{MethodGoalEffects, KindQuery, CapGoalInspect, "GoalGetRequest", "GoalEffectsView", true, "1.16"},
	{MethodGoalEffectInspect, KindCommand, CapGoalManage, "GoalControlRequest", "GoalResult", false, "1.16"},
	{MethodGoalEffectResolve, KindCommand, CapGoalAuthorize, "GoalEffectResolveRequest", "GoalResult", false, "1.16"},
	{MethodSessionContinuousGet, KindQuery, CapGoalInspect, "GoalGetRequest", "GoalPolicyView", true, "1.16"},
	{MethodSessionContinuousSet, KindCommand, CapGoalManage, "GoalPolicyRequest", "GoalResult", false, "1.16"},
}

func IsGoalMethod(name string) bool {
	switch name {
	case MethodGoalCreateV2, MethodGoalGetV2, MethodGoalBudgetGetV2, MethodGoalCreateDelivery, MethodGoalBudgetUpdateV2:
		return true
	}
	for _, m := range v116Catalog {
		if m.Name == name {
			return true
		}
	}
	return false
}

func IsGoalCapability(name string) bool {
	return name == CapGoalInspect || name == CapGoalManage || name == CapGoalAuthorize
}

type GoalAcceptance struct {
	FinalSHA256  string   `json:"finalSha256,omitempty"`
	RequiredKeys []string `json:"requiredKeys,omitempty"`
	Verification bool     `json:"verification,omitempty"`
	Delivery     bool     `json:"delivery,omitempty"`
}

// CampaignLimits binds all Attempts and Episodes. DeadlineMS is absolute Unix
// time in milliseconds. Zero Tools denies tools; no zero means unlimited.
type CampaignLimits struct {
	Attempts   int64 `json:"maxAttempts"`
	Requests   int64 `json:"maxRequests"`
	Tools      int64 `json:"maxTools"`
	ActiveMS   int64 `json:"maxActiveMs"`
	DeadlineMS int64 `json:"deadlineMs"`
}

type GoalCreateRequest struct {
	BotID      string         `json:"botId"`
	BindingID  string         `json:"bindingId,omitempty"`
	Mode       string         `json:"mode"`
	Objective  string         `json:"objective"`
	Source     string         `json:"source,omitempty"`
	EventType  string         `json:"eventType,omitempty"`
	Acceptance GoalAcceptance `json:"acceptance"`
	Limits     CampaignLimits `json:"limits"`
}

var goalIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

// ValidGoalID checks the wire alphabet for Goal identifiers, event types and acceptance keys.
func ValidGoalID(value string) bool { return goalIDPattern.MatchString(value) }

// Valid checks only static bounds. Expiry is checked at admission, never before receipt replay.
func (l CampaignLimits) Valid() bool {
	return l.Attempts > 0 && l.Attempts <= 10_000 && l.Requests > 0 && l.Requests <= 1_000_000 &&
		l.Tools >= 0 && l.Tools <= 1_000_000 && l.ActiveMS > 0 && l.ActiveMS <= 365*86_400_000 && l.DeadlineMS > 0
}

// Valid requires at least one effective check and unambiguous, distinct keys.
func (a GoalAcceptance) Valid() bool {
	if a.FinalSHA256 != "" && !ValidP4Digest(a.FinalSHA256) || len(a.RequiredKeys) > 32 {
		return false
	}
	if len(a.RequiredKeys) == 0 {
		return a.FinalSHA256 != "" || a.Verification || a.Delivery
	}
	seen := make(map[string]bool, len(a.RequiredKeys))
	for _, key := range a.RequiredKeys {
		if !ValidGoalID(key) || seen[key] {
			return false
		}
		seen[key] = true
	}
	return true
}

// Valid checks a draft before encoding or reserving a command identity. In particular,
// encoding/json must not silently replace invalid UTF-8 in an owner's objective.
func (p *GoalCreateRequest) Valid() bool {
	if !ValidGoalID(p.BotID) || p.BindingID != "" && !ValidGoalID(p.BindingID) ||
		len(p.Objective) > 8192 || !utf8.ValidString(p.Objective) || strings.TrimSpace(p.Objective) == "" || strings.ContainsRune(p.Objective, 0) ||
		!p.Limits.Valid() || !p.Acceptance.Valid() {
		return false
	}
	switch p.Mode {
	case "continuous":
		return p.Source == "" && p.EventType == ""
	case "watch":
		return ValidGoalID(p.Source) && ValidGoalID(p.EventType)
	}
	return false
}

type GoalControlRequest struct {
	BotID    string `json:"botId"`
	GoalID   string `json:"goalId"`
	Revision int64  `json:"revision"`
}

type GoalGetRequest struct {
	BotID  string `json:"botId"`
	GoalID string `json:"goalId"`
}

type GoalListRequest struct {
	BotID string `json:"botId"`
	After string `json:"after,omitempty"`
	Limit int    `json:"limit,omitempty"`
}

type GoalHistoryRequest struct {
	BotID  string `json:"botId"`
	GoalID string `json:"goalId"`
	After  int64  `json:"after,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

type GoalBudgetUpdateRequest struct {
	BotID    string         `json:"botId"`
	GoalID   string         `json:"goalId"`
	Revision int64          `json:"revision"`
	Limits   CampaignLimits `json:"limits"`
}

type GoalEffectResolveRequest struct {
	BotID       string `json:"botId"`
	GoalID      string `json:"goalId"`
	AttemptID   string `json:"attemptId"`
	ExecutionID string `json:"executionId"`
	Resolution  string `json:"resolution"`
	Revision    int64  `json:"revision"`
}

// Revision compares the Goal, not the policy. Enabling never authorizes work.
type GoalPolicyRequest struct {
	BotID    string `json:"botId"`
	GoalID   string `json:"goalId"`
	Revision int64  `json:"revision"`
	Enabled  bool   `json:"enabled"`
}

// GoalResult is the only command result safe to persist in global receipts.
// The objective and any accepted answer require a fresh authorized query.
type GoalResult struct {
	BotID    string `json:"botId"`
	GoalID   string `json:"goalId"`
	State    string `json:"state"`
	Revision int64  `json:"revision"`
}

type GoalBudgetView struct {
	Limits           CampaignLimits `json:"limits"`
	Attempts         int64          `json:"attempts"`
	Requests         int64          `json:"requests"`
	Tools            int64          `json:"tools"`
	ActiveMS         int64          `json:"activeMs"`
	UnknownRequests  int64          `json:"unknownRequests"`
	UnknownMS        int64          `json:"unknownMs"`
	ReservedRequests int64          `json:"reservedRequests"`
	ReservedTools    int64          `json:"reservedTools"`
	ReservedMS       int64          `json:"reservedMs"`
}

type GoalView struct {
	BotID            string         `json:"botId"`
	GoalID           string         `json:"goalId"`
	ControlSessionID string         `json:"controlSessionId"`
	BindingID        string         `json:"bindingId,omitempty"`
	Mode             string         `json:"mode"`
	Objective        string         `json:"objective"`
	Source           string         `json:"source,omitempty"`
	EventType        string         `json:"eventType,omitempty"`
	State            string         `json:"state"`
	Desired          string         `json:"desired"`
	Reason           string         `json:"reason,omitempty"`
	EpisodeID        string         `json:"episodeId,omitempty"`
	ActiveAttempt    string         `json:"activeAttempt,omitempty"`
	SpecDigest       string         `json:"specDigest"`
	Revision         int64          `json:"revision"`
	Fence            int64          `json:"fence"`
	PolicyRevision   int64          `json:"policyRevision"`
	Enabled          bool           `json:"enabled"`
	Acceptance       GoalAcceptance `json:"acceptance"`
	Budget           GoalBudgetView `json:"budget"`
	Final            string         `json:"final,omitempty"`
}

type GoalListView struct {
	Goals []GoalResult `json:"goals"`
	Next  string       `json:"next,omitempty"`
}

type GoalAttemptView struct {
	AttemptID string `json:"attemptId"`
	SessionID string `json:"sessionId"`
	RunID     string `json:"runId,omitempty"`
	EpisodeID string `json:"episodeId"`
	State     string `json:"state"`
	Decision  string `json:"decision,omitempty"`
	Reason    string `json:"reason,omitempty"`
	Fence     int64  `json:"fence"`
	Epoch     int64  `json:"epoch"`
	Ordinal   int64  `json:"ordinal"`
	StartedMS int64  `json:"startedMs"`
	SettledMS int64  `json:"settledMs,omitempty"`
	Evidence  int64  `json:"evidence"`
	Stalls    int64  `json:"stalls"`
}

type GoalHistoryView struct {
	Attempts []GoalAttemptView `json:"attempts"`
	Next     int64             `json:"next,omitempty"`
}

type GoalEffectView struct {
	AttemptID   string `json:"attemptId"`
	ExecutionID string `json:"executionId"`
	Outcome     string `json:"outcome"`
	Disposition string `json:"disposition"`
	Resolution  string `json:"resolution,omitempty"`
}

type GoalEffectsView struct {
	Effects []GoalEffectView `json:"effects"`
}

type GoalPolicyView struct {
	SessionID string `json:"sessionId"`
	Enabled   bool   `json:"enabled"`
	Revision  int64  `json:"revision"`
}

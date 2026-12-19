package pluginapi

import "context"

const (
	CapabilityDeclarative  = "ui.contributions"
	ContributionAPIVersion = 1

	DeclarativeDataKind   = "data"
	DeclarativeActionKind = "action"
)

// DeclarativeContributor is optional for API1. Like SessionImportSource it is
// implemented only by trusted code compiled into Core or supplied by the host.
// Descriptors are read once at registration. They convey no execution grant.
type DeclarativeContributor interface {
	Plugin
	DeclarativeContributions(context.Context) ([]DeclarativeContribution, error)
	DeclarativeData(context.Context, DeclarativeDataRequest) (DeclarativePage, error)
	DeclarativeAction(context.Context, DeclarativeActionRequest) error
}

type DeclarativeContribution struct {
	ID                          string
	ContributionAPIVersion      int
	RequiredContributionVersion int
	Renderer                    string // table, key_value or status_list
	Actions                     []DeclarativeAction
}

type DeclarativeAction struct {
	ID         string
	Kind       string
	Parameters []string // permitted plain-text parameter names; none for data
}

// Data is read-only. Offset and Limit come from Core, never an opaque client
// cursor. Snapshot is zero for a fresh read, otherwise the revision to resume.
type DeclarativeDataRequest struct {
	ContributionID string
	ActionID       string
	Snapshot       uint64
	Offset         int
	Limit          int
}

// DeclarativePage describes an immutable, ordered snapshot. Use a positive
// revision and increase it on any change, including a same-size replacement.
// Return exactly min(Limit, Total-Offset) rows at the requested offset.
type DeclarativePage struct {
	Snapshot uint64
	Offset   int
	Total    int
	Rows     []map[string]string
}

// A nil action error means the action was applied. No plugin-defined payload
// forms part of the durable result.
type DeclarativeActionRequest struct {
	ContributionID string
	ActionID       string
	Params         map[string]string
}

package hostapi

import "regexp"

// Host 1.10: local daemon only. External agents run as the user, not under
// native tool policy. This capability must be granted explicitly.
const (
	CapExternalHarness            = "execution.external-harness.v1"
	MethodListHarnesses           = "execution.harness.list"
	MethodHarnessCatalog          = "execution.harness.catalog"
	MethodProbeHarness            = "execution.harness.probe"
	MethodHarnessState            = "execution.harness.state"
	MethodAnswerHarnessPermission = "execution.harness.answerPermission"
)

var v110Catalog = []Method{
	{MethodProbeHarness, KindQuery, CapExternalHarness, "ProbeHarnessRequest", "HarnessView", true, "1.10"},
	{MethodHarnessState, KindQuery, CapExternalHarness, "HarnessStateRequest", "HarnessView", true, "1.10"},
	{MethodAnswerHarnessPermission, KindCommand, CapExternalHarness, "AnswerHarnessPermissionRequest", "HarnessView", false, "1.10"},
}

var v112Catalog = []Method{
	{MethodListHarnesses, KindQuery, CapExternalHarness, "ListHarnessesRequest", "ListHarnessesResponse", true, "1.12"},
}

var v119Catalog = []Method{
	{MethodHarnessCatalog, KindQuery, CapExternalHarness, "HarnessCatalogRequest", "HarnessCatalogResponse", true, "1.19"},
}

// HarnessDescriptor is display metadata from Core, never an agent's proposed
// command or launch configuration. Listing the registry does not run a probe.
type HarnessDescriptor struct {
	ID           string `json:"id"`
	Label        string `json:"label"`
	LoginCommand string `json:"loginCommand,omitempty"`
}

type ListHarnessesRequest struct {
	Scope Scope `json:"scope"`
}

type ListHarnessesResponse struct {
	Harnesses []HarnessDescriptor `json:"harnesses"`
}

// HarnessCatalogRequest defaults to a cache-only read. Both "stale" (missing
// or expired entries) and "all" may start agents and require execution intent.
type HarnessCatalogRequest struct {
	Scope   Scope  `json:"scope"`
	Refresh string `json:"refresh,omitempty"`
}

func (r HarnessCatalogRequest) Validate() error {
	if !ValidP4ID(r.Scope.WorkspaceID) || r.Scope.SessionID != "" {
		return NewError(CodeInvalidArgument, "workspace scope required")
	}
	switch r.Refresh {
	case "", "stale", "all":
		return nil
	default:
		return NewError(CodeInvalidArgument, "unknown harness catalog refresh mode")
	}
}

// HarnessCatalogEntry contains discovery metadata only, not launch authority,
// session state or a transcript. Only a ready entry offers selectable options.
type HarnessCatalogEntry struct {
	Harness       string          `json:"harness"`
	Label         string          `json:"label"`
	Status        string          `json:"status"`
	Version       string          `json:"version,omitempty"`
	UpdatedAt     string          `json:"updatedAt,omitempty"`
	ConfigOptions []HarnessOption `json:"configOptions,omitempty"`
}

type HarnessCatalogResponse struct {
	Entries []HarnessCatalogEntry `json:"entries"`
}

var externalHarnessID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)

// CheckExternalHarnessID checks wire syntax and version only. The daemon
// checks membership against its trusted registry before any launch or create.
func CheckExternalHarnessID(id string, minor int) error {
	if id == "lcx" || !externalHarnessID.MatchString(id) {
		return NewError(CodeInvalidArgument, "invalid external harness ID")
	}
	if minor < 10 || (minor < 12 && id != "omp" && id != "agy") {
		return NewError(CodeNotSupported, "harness unavailable at this Host API version")
	}
	return nil
}

// HarnessRequiredCapabilities gives the fixed grants shared by IPC admission
// and the SDK. Catalog refreshes additionally require CapExecutionIntent.
func HarnessRequiredCapabilities(method string, session bool) []string {
	caps := []string{CapExternalHarness, CapWorkspace, CapDaemonDetach}
	if method == MethodListHarnesses || method == MethodHarnessCatalog {
		return caps
	}
	if session {
		caps = append(caps, CapSessionsRead)
	}
	if method != MethodProbeHarness {
		caps = append(caps, CapMessageViews)
	}
	if method != MethodHarnessState {
		caps = append(caps, CapExecutionIntent)
	}
	return caps
}

type ProbeHarnessRequest struct {
	Scope    Scope            `json:"scope"`
	Harness  string           `json:"harness"`
	Settings []HarnessSetting `json:"settings,omitempty"`
}

type HarnessStateRequest struct {
	Scope Scope `json:"scope"`
}

// AnswerHarnessPermissionRequest is bound to one pending callback. An empty
// OptionID cancels. After an ambiguous outcome read state, never replay it.
type AnswerHarnessPermissionRequest struct {
	Scope        Scope  `json:"scope"`
	RunID        string `json:"runId"`
	PermissionID string `json:"permissionId"`
	OptionID     string `json:"optionId,omitempty"`
}

// HarnessSetting selects one opaque value from the current agent catalog.
type HarnessSetting struct {
	ID    string `json:"id"`
	Value string `json:"value"`
}

type HarnessChoice struct {
	Value string `json:"value"`
	Name  string `json:"name"`
}

type HarnessOption struct {
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	Category     string          `json:"category,omitempty"`
	CurrentValue string          `json:"currentValue"`
	Options      []HarnessChoice `json:"options,omitempty"`
}

type HarnessPermissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

type HarnessPermission struct {
	ID      string                    `json:"id"`
	Title   string                    `json:"title"`
	Options []HarnessPermissionOption `json:"options,omitempty"`
}

type HarnessActivity struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Title  string `json:"title,omitempty"`
	Status string `json:"status,omitempty"`
	Text   string `json:"text,omitempty"`
}

// HarnessView is a bounded snapshot, never a receipt or transcript. Live
// text and display thoughts are superseded by accepted message history.
type HarnessView struct {
	Harness       string             `json:"harness"`
	Status        string             `json:"status"`
	Version       string             `json:"version,omitempty"`
	RunID         string             `json:"runId,omitempty"`
	Text          string             `json:"text,omitempty"`
	Thought       string             `json:"thought,omitempty"`
	ConfigOptions []HarnessOption    `json:"configOptions,omitempty"`
	Settings      []HarnessSetting   `json:"settings,omitempty"`
	Activities    []HarnessActivity  `json:"activities,omitempty"`
	Permission    *HarnessPermission `json:"permission,omitempty"`
}

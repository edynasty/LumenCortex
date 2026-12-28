package hostapi

const (
	MethodStartIntent      = "execution.startIntent"
	CapExecutionIntent     = "execution.intent.v1"
	ModeInteractive        = "interactive"
	ModeNonInteractive     = "non_interactive"
	MaxIntentToolIDs       = 512
	MaxIntentToolIDBytes   = 128
	MaxIntentCount         = 1_000_000
	MaxIntentTokenBudget   = 1_000_000_000
	MaxIntentCostMicrosUSD = 1_000_000_000_000
)

// ExecutionLimits only narrows Core limits. Omission inherits. CostLimit is in micro-USD;
// token and cost budgets control request admission, not the final provider bill.
type ExecutionLimits struct {
	MaxSteps            *int   `json:"maxSteps,omitempty"`
	MaxTokens           *int   `json:"maxTokens,omitempty"`
	MaxToolCallsPerStep *int   `json:"maxToolCallsPerStep,omitempty"`
	MaxToolCalls        *int   `json:"maxToolCalls,omitempty"`
	MaxModelRequests    *int   `json:"maxModelRequests,omitempty"`
	TokenBudget         *int64 `json:"tokenBudget,omitempty"`
	CostLimit           *int64 `json:"costLimit,omitempty"`
}

type StartIntentRequest struct {
	Scope                Scope            `json:"scope"`
	CommandNamespace     string           `json:"commandNamespace"`
	CommandID            string           `json:"commandId"`
	Input                string           `json:"input,omitempty"`
	AgentID              string           `json:"agentId,omitempty"`
	ModelRef             string           `json:"modelRef,omitempty"`
	Effort               string           `json:"effort,omitempty"`
	Mode                 string           `json:"mode"`
	Policy               Policy           `json:"policy,omitempty"`
	Delegation           string           `json:"delegation,omitempty"`
	Limits               *ExecutionLimits `json:"limits,omitempty"`
	DeniedToolIDs        []string         `json:"deniedToolIds,omitempty"`
	RequiredCapabilities []string         `json:"requiredCapabilities,omitempty"`
	Harness              string           `json:"harness,omitempty"`
	HarnessSettings      []HarnessSetting `json:"harnessSettings,omitempty"`
	HarnessPaths         []string         `json:"harnessPaths,omitempty"`
}

// EffectiveIntent describes admission-time bounds. Actual Auto and failover effort are
// decided and recorded per request by Core, not predicted by the receipt.
type EffectiveIntent struct {
	Mode            string          `json:"mode"`
	Policy          Policy          `json:"policy"`
	Delegation      string          `json:"delegation"`
	AgentID         string          `json:"agentId"`
	ModelRef        string          `json:"modelRef"`
	RequestedEffort string          `json:"requestedEffort,omitempty"`
	Effort          string          `json:"effort,omitempty"`
	Limits          ExecutionLimits `json:"limits"`
	DeniedToolIDs   []string        `json:"deniedToolIds,omitempty"`
	Reductions      []string        `json:"reductions,omitempty"`
}

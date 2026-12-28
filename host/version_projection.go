package host

import (
	"encoding/json"

	"github.com/edynasty/LumenCortex/hostapi"
)

var capabilitySince = func() map[string]int {
	out := make(map[string]int)
	for _, method := range hostapi.Catalog() {
		_, minor, _ := hostapi.ParseVersion(method.Since)
		if previous, found := out[method.Capability]; !found || minor < previous {
			out[method.Capability] = minor
		}
	}
	out[hostapi.CapStartRefusals] = 2 // Opt-in capability, not a method.
	// These capabilities existed as unsupported placeholders before they gained a method.
	out[hostapi.CapDaemonDetach] = 0
	out[hostapi.CapReceiptsDurable] = 0
	out[hostapi.CapConfiguration] = 0
	out[hostapi.CapFilesWriteCAS] = 0
	return out
}()

func capabilityAvailableAt(name string, minor int) bool {
	return (minor >= 5 || !hostapi.IsV15AddedCapability(name)) &&
		(minor >= 6 || !hostapi.IsV16AddedCapability(name)) &&
		(minor >= 3 || !hostapi.IsV13AddedCapability(name)) &&
		(minor >= 4 || !hostapi.IsV14AddedCapability(name)) &&
		minor >= capabilitySince[name]
}

// ProjectResponse returns the wire view of a result for the effective Host API minor. The
// current result must be stored before projection so later replay can use the caller's version.
// For an attached IPC envelope receipt, pass MethodCommandReceipt as the method.
func ProjectResponse(minor int, method string, raw json.RawMessage) (json.RawMessage, error) {
	if minor < 9 && method == hostapi.MethodMessageViews && len(raw) != 0 {
		return projectSliceFields(raw, "messages", "displayThought")
	}
	if minor < 8 && method == hostapi.MethodRecoveryChildPlan && len(raw) != 0 {
		return projectSliceFields(raw, "entries", "worktreeDigest")
	}
	if minor >= 10 || len(raw) == 0 {
		return raw, nil
	}
	m, ok := hostapi.LookupMethod(method)
	if !ok {
		return raw, nil
	}
	sessionFields := []string{"harness"}
	if minor < 4 {
		if err := requireCompleteLegacySession(m.Response, raw); err != nil {
			return nil, err
		}
		sessionFields = append(sessionFields, "resourceRevision", "contentOmitted", "omittedFields", "originalBytes")
	}
	switch m.Response {
	case "SessionView":
		return projectObjectFields(raw, sessionFields...)
	case "SessionPage":
		return projectSliceFields(raw, "sessions", sessionFields...)
	case "SessionRow":
		return projectNestedField(raw, "session", sessionFields...)
	case "SessionRowPage":
		return projectNestedSliceField(raw, "sessions", "session", sessionFields...)
	}
	if minor >= 4 {
		return raw, nil
	}
	var remove []string
	switch m.Response {
	case "CommandReceipt":
		if minor < 3 {
			return projectReceipt(minor, raw)
		}
		return raw, nil
	case "DeleteSessionResult":
		if minor < 3 {
			remove = []string{"ignoredFiles", "quarantined", "quarantineId"}
		}
	case "CheckApprovalView":
		if minor < 1 {
			remove = []string{"approvalRevision"}
		}
	case "TaskStateView":
		remove = []string{"resourceRevision"}
		if minor < 1 {
			remove = append(remove, "notificationsTruncated")
		}
	case "TaskView":
		remove = []string{"resourceRevision"}
	case "WorkspaceView":
		remove = []string{"resourceRevision"}
	case "RunView":
		remove = []string{"owner", "resourceRevision"}
	case "HandshakeResponse", "WorkspaceOpenView":
		return projectNestedField(raw, "workspace", "resourceRevision")
	case "WorkspaceListView", "DaemonDrainResult":
		return projectNestedSliceField(raw, "workspaces", "workspace", "resourceRevision")
	case "EventPage", "EventsHistoryPage":
		return projectSliceFields(raw, "events", "resourceRevision")
	case "EventDetailView":
		return projectNestedField(raw, "event", "resourceRevision")
	case "ActiveRunsView":
		return projectSliceFields(raw, "runs", "activeHere", "owner")
	}
	if len(remove) == 0 {
		return raw, nil
	}
	return projectObjectFields(raw, remove...)
}

func projectObjectFields(raw json.RawMessage, remove ...string) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	for _, key := range remove {
		delete(fields, key)
	}
	return json.Marshal(fields)
}

func requireCompleteLegacySession(response string, raw json.RawMessage) error {
	type sessionShape struct {
		ContentOmitted bool `json:"contentOmitted"`
	}
	var omitted bool
	switch response {
	case "SessionView":
		var v sessionShape
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		omitted = v.ContentOmitted
	case "SessionRow":
		var v struct {
			Session sessionShape `json:"session"`
		}
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		omitted = v.Session.ContentOmitted
	case "SessionPage":
		var v struct {
			Sessions []sessionShape `json:"sessions"`
		}
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		for _, s := range v.Sessions {
			omitted = omitted || s.ContentOmitted
		}
	case "SessionRowPage":
		var v struct {
			Sessions []struct {
				Session sessionShape `json:"session"`
			} `json:"sessions"`
		}
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		for _, s := range v.Sessions {
			omitted = omitted || s.Session.ContentOmitted
		}
	}
	if omitted {
		return hostapi.NewError(hostapi.CodePayloadTooLarge, "complete Session response exceeds the negotiated API limit")
	}
	return nil
}

func projectNestedField(raw json.RawMessage, nestedKey string, removeKeys ...string) (json.RawMessage, error) {
	if string(raw) == "null" {
		return raw, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, err
	}
	nestedRaw, ok := obj[nestedKey]
	if !ok || string(nestedRaw) == "null" {
		return raw, nil
	}
	var nested map[string]json.RawMessage
	if err := json.Unmarshal(nestedRaw, &nested); err != nil {
		return nil, err
	}
	for _, k := range removeKeys {
		delete(nested, k)
	}
	encoded, err := json.Marshal(nested)
	if err != nil {
		return nil, err
	}
	obj[nestedKey] = encoded
	return json.Marshal(obj)
}

func projectSliceFields(raw json.RawMessage, sliceKey string, removeKeys ...string) (json.RawMessage, error) {
	if string(raw) == "null" {
		return raw, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, err
	}
	sliceRaw, ok := obj[sliceKey]
	if !ok || string(sliceRaw) == "null" {
		return raw, nil
	}
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(sliceRaw, &items); err != nil {
		return nil, err
	}
	for i := range items {
		for _, k := range removeKeys {
			delete(items[i], k)
		}
	}
	encoded, err := json.Marshal(items)
	if err != nil {
		return nil, err
	}
	obj[sliceKey] = encoded
	return json.Marshal(obj)
}

func projectNestedSliceField(raw json.RawMessage, sliceKey, nestedKey string, removeKeys ...string) (json.RawMessage, error) {
	if string(raw) == "null" {
		return raw, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, err
	}
	sliceRaw, ok := obj[sliceKey]
	if !ok || string(sliceRaw) == "null" {
		return raw, nil
	}
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(sliceRaw, &items); err != nil {
		return nil, err
	}
	for i := range items {
		nestedRaw, ok := items[i][nestedKey]
		if !ok || string(nestedRaw) == "null" {
			continue
		}
		var nested map[string]json.RawMessage
		if err := json.Unmarshal(nestedRaw, &nested); err != nil {
			return nil, err
		}
		for _, k := range removeKeys {
			delete(nested, k)
		}
		encoded, err := json.Marshal(nested)
		if err != nil {
			return nil, err
		}
		items[i][nestedKey] = encoded
	}
	encodedSlice, err := json.Marshal(items)
	if err != nil {
		return nil, err
	}
	obj[sliceKey] = encodedSlice
	return json.Marshal(obj)
}

func projectReceipt(minor int, raw json.RawMessage) (json.RawMessage, error) {
	if string(raw) == "null" {
		return raw, nil
	}
	var receipt hostapi.CommandReceipt
	if err := json.Unmarshal(raw, &receipt); err != nil {
		return nil, err
	}
	if receipt.Durability == hostapi.ReceiptDurabilityDurable {
		// Old clients can rely on no more than the process-lifetime guarantee they understand.
		receipt.Durability = hostapi.ReceiptDurabilityProcess
	}
	switch receipt.DispositionRef {
	case hostapi.ReceiptDispositionOutcomeUnknownAcknowledged:
		// Acknowledgement is not supported on the legacy contract. Keep the uncertainty visible.
		receipt.DispositionRef = "outcome_unknown"
		fallthrough
	case "outcome_unknown", "cleanup_pending":
		if receipt.Phase == hostapi.PhaseSettled {
			receipt.Outcome = hostapi.OutcomeUnknown
		}
	}
	if minor < 1 {
		receipt.SessionEpoch = ""
		receipt.EffectiveIntent = nil
		receipt.SettlementKind = ""
	}
	if receipt.Error != nil {
		projected := ProjectError(minor, receipt.Error)
		receipt.Error, _ = hostapi.AsError(projected)
	}
	return json.Marshal(receipt)
}

// ProjectError removes newer opt-in detail shapes and projects reconciliation receipts carried in
// error details. It never changes the original error or its stable code, retry, or diagnostic ID.
func ProjectError(minor int, err error) error {
	if minor >= 3 || err == nil {
		return err
	}
	he, ok := hostapi.AsError(err)
	if !ok || len(he.Details) == 0 {
		return err
	}
	var detail struct {
		CommandID string `json:"commandId"`
		Namespace string `json:"commandNamespace"`
		Reason    string `json:"reason"`
	}
	if json.Unmarshal(he.Details, &detail) != nil {
		return err
	}
	copy := *he
	switch {
	case detail.CommandID != "" && detail.Namespace != "":
		copy.Details, _ = projectReceipt(minor, he.Details)
	case isWorktreeRefusalReason(hostapi.WorktreeRefusalReason(detail.Reason)),
		minor < 2 && isStartRefusalReason(hostapi.StartRefusalReason(detail.Reason)):
		copy.Details = nil
	default:
		return err
	}
	return &copy
}

func isWorktreeRefusalReason(reason hostapi.WorktreeRefusalReason) bool {
	switch reason {
	case hostapi.WorktreeRefusalDirty, hostapi.WorktreeRefusalUnapplied, hostapi.WorktreeRefusalIgnored,
		hostapi.WorktreeRefusalOwnership, hostapi.WorktreeRefusalBorrowed, hostapi.WorktreeRefusalChanged,
		hostapi.WorktreeRefusalDiscardStale, hostapi.WorktreeRefusalUnbindable, hostapi.WorktreeRefusalDependents,
		hostapi.WorktreeRefusalVaultFull, hostapi.WorktreeRefusalVaultUnaccountable,
		hostapi.WorktreeRefusalAutoMoveUnsupported, hostapi.WorktreeRefusalRegistrationPending:
		return true
	}
	return false
}

func isStartRefusalReason(reason hostapi.StartRefusalReason) bool {
	switch reason {
	case hostapi.StartUnknownModel, hostapi.StartModelWithoutTools, hostapi.StartUnknownAgent,
		hostapi.StartAgentIneligible, hostapi.StartInvalidEffort, hostapi.StartIntentUnsupported,
		hostapi.StartPolicyChanged, hostapi.StartInvalidConfig, hostapi.StartCredentialMissing, hostapi.StartRetiredConfig:
		return true
	}
	return false
}

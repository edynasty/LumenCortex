package taskstate

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

type WorkUnitStatus string

const (
	WorkPending   WorkUnitStatus = "pending"
	WorkActive    WorkUnitStatus = "active"
	WorkBlocked   WorkUnitStatus = "blocked"
	WorkVerifying WorkUnitStatus = "verifying"
	WorkCompleted WorkUnitStatus = "completed"
	WorkFailed    WorkUnitStatus = "failed"
	WorkCancelled WorkUnitStatus = "cancelled"
)

type EvidenceRef struct {
	Requirement string `json:"requirement"`
	Ref         string `json:"ref,omitempty"`
	Summary     string `json:"summary,omitempty"`
}

// UnitCheck is the evaluator's verdict on one of a unit's checks, written by the runtime when the unit
// was last asked to complete (design §4.4, I8). Seq is the eval_results row that decided it.
type UnitCheck struct {
	Check      string `json:"check"`
	Status     string `json:"status"`
	Provenance string `json:"provenance,omitempty"`
	Seq        int64  `json:"seq,omitempty"`
}

type WorkUnit struct {
	ID               string         `json:"id"`
	Goal             string         `json:"goal"`
	Description      string         `json:"description,omitempty"`
	Status           WorkUnitStatus `json:"status"`
	Risk             string         `json:"risk"`
	RequiredEvidence []string       `json:"requiredEvidence,omitempty"`
	// Checks are ids of configured checks. Completing the unit decides each of them through the
	// evaluator; the unit completes only if all pass.
	Checks    []string      `json:"checks,omitempty"`
	DependsOn []string      `json:"dependsOn,omitempty"`
	Evidence  []EvidenceRef `json:"evidence,omitempty"`
	// CheckResults are the evaluator's verdicts on Checks. Only the runtime writes them; no tool
	// argument or seed can.
	CheckResults []UnitCheck `json:"checkResults,omitempty"`
	Summary      string      `json:"summary,omitempty"`
	CreatedAt    time.Time   `json:"createdAt"`
	UpdatedAt    time.Time   `json:"updatedAt"`
	CompletedAt  *time.Time  `json:"completedAt,omitempty"`
}

type WorkUnitState struct {
	Version  int                 `json:"version"`
	Order    []string            `json:"order"`
	Items    map[string]WorkUnit `json:"items"`
	ActiveID string              `json:"activeId,omitempty"`
}

type WorkUnitManager struct {
	State WorkUnitState
	now   func() time.Time
}

func NewWorkUnitManager(state *WorkUnitState) *WorkUnitManager {
	m := &WorkUnitManager{now: time.Now}
	if state == nil {
		m.State = WorkUnitState{Version: 1, Items: map[string]WorkUnit{}}
	} else {
		m.State = cloneWorkUnitState(*state)
		if m.State.Version == 0 {
			m.State.Version = 1
		}
		if m.State.Items == nil {
			m.State.Items = map[string]WorkUnit{}
		}
	}
	return m
}

func ParseWorkUnits(raw []byte) ([]WorkUnit, error) {
	var payload any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	var rows []any
	switch value := payload.(type) {
	case []any:
		rows = value
	case map[string]any:
		list, ok := value["workUnits"].([]any)
		if !ok {
			return nil, errors.New("work unit payload must contain workUnits array")
		}
		rows = list
	default:
		return nil, errors.New("work unit payload must be an array or object")
	}
	out := make([]WorkUnit, 0, len(rows))
	for _, row := range rows {
		obj, ok := row.(map[string]any)
		if !ok {
			return nil, errors.New("work unit entry must be an object")
		}
		for _, forbidden := range []string{"model", "models", "provider", "category", "reasoningEffort", "reasoning_effort"} {
			if _, exists := obj[forbidden]; exists {
				return nil, fmt.Errorf("work units cannot select %s", forbidden)
			}
		}
		// Check results come only from the evaluator (I8); a unit lists configured check ids in checks.
		for _, forbidden := range []string{"checkResults", "check_results", "verificationResults", "verification_results", "verification"} {
			if _, exists := obj[forbidden]; exists {
				return nil, fmt.Errorf("work units cannot set %s: list configured check ids in checks; the evaluator decides them", forbidden)
			}
		}
		normalized, err := json.Marshal(normalizeWorkUnitJSON(obj))
		if err != nil {
			return nil, err
		}
		var unit WorkUnit
		if err := json.Unmarshal(normalized, &unit); err != nil {
			return nil, err
		}
		out = append(out, unit)
	}
	return out, nil
}

func (m *WorkUnitManager) Seed(units []WorkUnit) error {
	if len(m.State.Order) != 0 {
		return errors.New("work units are already initialized")
	}
	seen := map[string]bool{}
	now := m.now().UTC()
	for i := range units {
		unit := units[i]
		if strings.TrimSpace(unit.ID) == "" {
			unit.ID = fmt.Sprintf("wu_%d", i+1)
		}
		if strings.TrimSpace(unit.Goal) == "" {
			return errors.New("work unit goal is required")
		}
		if seen[unit.ID] {
			return fmt.Errorf("duplicate work unit id: %s", unit.ID)
		}
		seen[unit.ID] = true
		if unit.Status == "" {
			unit.Status = WorkPending
		}
		if unit.Risk == "" {
			unit.Risk = "medium"
		}
		if !validWorkStatus(unit.Status) {
			return fmt.Errorf("invalid work unit status: %s", unit.Status)
		}
		if !validRisk(unit.Risk) {
			return fmt.Errorf("invalid work unit risk: %s", unit.Risk)
		}
		if unit.CreatedAt.IsZero() {
			unit.CreatedAt = now
		}
		if unit.UpdatedAt.IsZero() {
			unit.UpdatedAt = now
		}
		units[i] = unit
	}
	status := make(map[string]WorkUnitStatus, len(units))
	for i := range units {
		unit := &units[i]
		unit.DependsOn = uniqueStrings(unit.DependsOn)
		unit.RequiredEvidence = uniqueStrings(unit.RequiredEvidence)
		unit.Checks = uniqueStrings(unit.Checks)
		unit.CheckResults = nil
		status[unit.ID] = unit.Status
	}
	for _, unit := range units {
		// A new seed has no evaluator verdicts. Restoring a persisted unit does not use Seed.
		if unit.Status == WorkCompleted {
			if len(unit.Checks) > 0 {
				return fmt.Errorf("work unit %s cannot start completed: its checks must run first", unit.ID)
			}
			if err := unit.validateEvidence(); err != nil {
				return err
			}
		}
		for _, dep := range unit.DependsOn {
			if dep == unit.ID {
				return fmt.Errorf("work unit %s cannot depend on itself", unit.ID)
			}
			if !seen[dep] {
				return fmt.Errorf("work unit %s depends on unknown unit: %s", unit.ID, dep)
			}
			// Every completed unit is held to this, so what a dependency rests on is completed too.
			if unit.Status == WorkCompleted && status[dep] != WorkCompleted {
				return fmt.Errorf("work unit %s cannot complete before its dependencies: %s (%s)", unit.ID, dep, status[dep])
			}
		}
	}
	if err := detectWorkCycles(units); err != nil {
		return err
	}
	for _, unit := range units {
		m.State.Order = append(m.State.Order, unit.ID)
		m.State.Items[unit.ID] = unit
	}
	_, _ = m.EnsureActive()
	return nil
}

func (m *WorkUnitManager) List() []WorkUnit {
	out := make([]WorkUnit, 0, len(m.State.Order))
	for _, id := range m.State.Order {
		if unit, ok := m.State.Items[id]; ok {
			out = append(out, unit)
		}
	}
	return out
}

func (m *WorkUnitManager) Current() *WorkUnit {
	if m.State.ActiveID == "" {
		return nil
	}
	unit, ok := m.State.Items[m.State.ActiveID]
	if !ok || terminalWorkStatus(unit.Status) {
		return nil
	}
	copy := unit
	return &copy
}

func (m *WorkUnitManager) Add(unit WorkUnit) (WorkUnit, error) {
	if strings.TrimSpace(unit.Goal) == "" {
		return WorkUnit{}, errors.New("work unit goal is required")
	}
	if strings.TrimSpace(unit.ID) == "" {
		unit.ID = fmt.Sprintf("wu_%d", len(m.State.Order)+1)
	}
	if _, exists := m.State.Items[unit.ID]; exists {
		return WorkUnit{}, fmt.Errorf("work unit already exists: %s", unit.ID)
	}
	if unit.Status == "" {
		unit.Status = WorkPending
	}
	if unit.Risk == "" {
		unit.Risk = "medium"
	}
	if !validWorkStatus(unit.Status) {
		return WorkUnit{}, fmt.Errorf("invalid work unit status: %s", unit.Status)
	}
	if !validRisk(unit.Risk) {
		return WorkUnit{}, fmt.Errorf("invalid work unit risk: %s", unit.Risk)
	}
	unit.DependsOn = uniqueStrings(unit.DependsOn)
	for _, dep := range unit.DependsOn {
		if dep == unit.ID {
			return WorkUnit{}, fmt.Errorf("work unit %s cannot depend on itself", unit.ID)
		}
		if _, ok := m.State.Items[dep]; !ok {
			return WorkUnit{}, fmt.Errorf("work unit %s depends on unknown unit: %s", unit.ID, dep)
		}
	}
	if terminalWorkStatus(unit.Status) {
		return WorkUnit{}, fmt.Errorf("work unit %s cannot be created %s", unit.ID, unit.Status)
	}
	unit.RequiredEvidence = uniqueStrings(unit.RequiredEvidence)
	unit.Checks = uniqueStrings(unit.Checks)
	unit.CheckResults = nil
	now := m.now().UTC()
	if unit.CreatedAt.IsZero() {
		unit.CreatedAt = now
	}
	unit.UpdatedAt = now

	candidate := m.List()
	candidate = append(candidate, unit)
	if err := detectWorkCycles(candidate); err != nil {
		return WorkUnit{}, err
	}
	m.State.Items[unit.ID] = unit
	m.State.Order = append(m.State.Order, unit.ID)
	_, _ = m.EnsureActive()
	return unit, nil
}

func (m *WorkUnitManager) EnsureActive() (*WorkUnit, error) {
	if m.State.ActiveID != "" {
		if unit, ok := m.State.Items[m.State.ActiveID]; ok && !terminalWorkStatus(unit.Status) {
			copy := unit
			return &copy, nil
		}
		m.State.ActiveID = ""
	}
	for _, id := range m.State.Order {
		unit := m.State.Items[id]
		if unit.Status != WorkPending {
			continue
		}
		ready := true
		for _, dep := range unit.DependsOn {
			if m.State.Items[dep].Status != WorkCompleted {
				ready = false
				break
			}
		}
		if ready {
			unit.Status = WorkActive
			unit.UpdatedAt = m.now().UTC()
			m.State.Items[id] = unit
			m.State.ActiveID = id
			copy := unit
			return &copy, nil
		}
	}
	return nil, nil
}

// ValidateCompletion checks what can be decided before running any check commands.
// A supplied evidence list replaces the stored list rather than extending it.
func (m *WorkUnitManager) ValidateCompletion(id string, evidence *[]EvidenceRef) error {
	unit, ok := m.State.Items[id]
	if !ok {
		return fmt.Errorf("unknown work unit: %s", id)
	}
	if unit.Status != WorkCompleted {
		if err := m.DependenciesCompleted(id); err != nil {
			return err
		}
		if !allowedWorkTransition(unit.Status, WorkCompleted) {
			return fmt.Errorf("work unit %s cannot transition %s -> completed: only active or verifying units can complete", id, unit.Status)
		}
	}
	if evidence != nil {
		unit.Evidence = *evidence
	}
	return unit.validateEvidence()
}

func (m *WorkUnitManager) Update(id string, patch WorkUnitPatch) (WorkUnit, error) {
	unit, ok := m.State.Items[id]
	if !ok {
		return WorkUnit{}, fmt.Errorf("unknown work unit: %s", id)
	}
	changing := patch.Status != nil && *patch.Status != unit.Status
	completing := changing && *patch.Status == WorkCompleted
	if changing && !completing && !allowedWorkTransition(unit.Status, *patch.Status) {
		return WorkUnit{}, fmt.Errorf("work unit %s cannot transition %s -> %s", id, unit.Status, *patch.Status)
	}
	if patch.CheckResults != nil {
		unit.CheckResults = slices.Clone(*patch.CheckResults)
	}
	// A later evidence edit cannot strip the basis of a completed unit.
	if completing || unit.Status == WorkCompleted && (patch.Evidence != nil || patch.CheckResults != nil) {
		if err := m.ValidateCompletion(id, patch.Evidence); err != nil {
			return WorkUnit{}, err
		}
		if failing := unit.FailingChecks(); len(failing) > 0 {
			return WorkUnit{}, fmt.Errorf("work unit %s has checks that did not pass: %s", id, strings.Join(failing, ", "))
		}
	}
	if patch.Summary != nil {
		unit.Summary = strings.TrimSpace(*patch.Summary)
	}
	if patch.Evidence != nil {
		unit.Evidence = slices.Clone(*patch.Evidence)
	}
	if changing {
		if completing {
			now := m.now().UTC()
			unit.CompletedAt = &now
		}
		unit.Status = *patch.Status
		if terminalWorkStatus(unit.Status) && m.State.ActiveID == id {
			m.State.ActiveID = ""
		}
	}
	unit.UpdatedAt = m.now().UTC()
	m.State.Items[id] = unit
	if m.State.ActiveID == "" {
		_, _ = m.EnsureActive()
	}
	return unit, nil
}

// HasIncomplete checks the completion gate without copying the open units.
func (s *WorkUnitState) HasIncomplete() bool {
	for _, id := range s.Order {
		if !terminalWorkStatus(s.Items[id].Status) {
			return true
		}
	}
	return false
}

func (m *WorkUnitManager) Incomplete() []WorkUnit {
	out := []WorkUnit{}
	for _, id := range m.State.Order {
		unit := m.State.Items[id]
		if !terminalWorkStatus(unit.Status) {
			out = append(out, unit)
		}
	}
	return out
}

func (m *WorkUnitManager) Snapshot() WorkUnitState {
	return cloneWorkUnitState(m.State)
}

// WorkUnitPatch changes a unit. CheckResults is set by the runtime from evaluator verdicts only; the
// work_unit_update tool never fills it from its arguments.
type WorkUnitPatch struct {
	Status       *WorkUnitStatus
	Summary      *string
	Evidence     *[]EvidenceRef
	CheckResults *[]UnitCheck
}

// UnmetDependencies returns, in declaration order, the units that id rests on and done does not
// accept. An accepted dependency is followed to its own: a unit completed before dependencies gated
// completion, or a Hub worker resumed after it completed, does not hide what it rests on. An id
// dependsOn does not know is judged by done alone. Each unit is visited once, so a cycle ends.
func UnmetDependencies(id string, dependsOn func(string) []string, done func(string) bool) []string {
	var unmet []string
	seen := map[string]bool{id: true}
	queue := slices.Clone(dependsOn(id))
	for i := 0; i < len(queue); i++ { // the queue grows while it is walked
		dep := queue[i]
		if seen[dep] {
			continue
		}
		seen[dep] = true
		if !done(dep) {
			unmet = append(unmet, dep)
			continue
		}
		queue = append(queue, dependsOn(dep)...)
	}
	return unmet
}

// DependenciesCompleted is the completion gate of DependsOn. A dependency orders completion, not work:
// a unit may be active while its dependencies are open, so exploration runs in parallel, but it
// completes only once every one of them has. A failed dependency must be reopened and completed; a
// cancelled one is terminal and never counts, so its dependents can only be cancelled. The gate reads
// status alone: a dependency whose checks went stale since stays completed, because later units are
// expected to change the workspace, and the runtime's validity index reports it for revalidation.
func (m *WorkUnitManager) DependenciesCompleted(id string) error {
	items := m.State.Items
	unmet := UnmetDependencies(id, func(id string) []string { return items[id].DependsOn },
		func(id string) bool { return items[id].Status == WorkCompleted })
	if len(unmet) == 0 {
		return nil
	}
	for i, dep := range unmet {
		status := items[dep].Status
		if status == "" {
			status = "missing"
		}
		unmet[i] = fmt.Sprintf("%s (%s)", dep, status)
	}
	return fmt.Errorf("work unit %s cannot complete before its dependencies: %s", id, strings.Join(unmet, ", "))
}

// The requirement identifies the question, not its answer. Model-supplied references
// and summaries document it; neither is an evaluator verdict.
func (u WorkUnit) validateEvidence() error {
	if len(u.RequiredEvidence) == 0 {
		return nil
	}
	recorded := make(map[string]bool, len(u.Evidence))
	for _, item := range u.Evidence {
		if strings.TrimSpace(item.Ref) != "" || strings.TrimSpace(item.Summary) != "" {
			recorded[strings.TrimSpace(item.Requirement)] = true
		}
	}
	var missing []string
	for _, required := range u.RequiredEvidence {
		if !recorded[required] {
			missing = append(missing, required)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("work unit %s missing required evidence: %s; provide each requirement with a nonblank ref or summary", u.ID, strings.Join(missing, ", "))
	}
	return nil
}

// FailingChecks lists the unit's checks without a passed verdict, as "id: status" ("id: pending" when
// the check was never decided for the unit).
func (u WorkUnit) FailingChecks() []string {
	status := map[string]string{}
	for _, r := range u.CheckResults {
		status[r.Check] = r.Status
	}
	var out []string
	for _, check := range u.Checks {
		s := status[check]
		if s == "" {
			s = "pending"
		}
		if s != "passed" {
			out = append(out, check+": "+s)
		}
	}
	return out
}

func allowedWorkTransition(from, to WorkUnitStatus) bool {
	allowed := map[WorkUnitStatus]map[WorkUnitStatus]bool{
		WorkPending:   {WorkActive: true, WorkBlocked: true, WorkCancelled: true},
		WorkActive:    {WorkBlocked: true, WorkVerifying: true, WorkCompleted: true, WorkFailed: true, WorkCancelled: true},
		WorkBlocked:   {WorkPending: true, WorkActive: true, WorkFailed: true, WorkCancelled: true},
		WorkVerifying: {WorkActive: true, WorkCompleted: true, WorkFailed: true, WorkCancelled: true},
		WorkFailed:    {WorkPending: true, WorkActive: true, WorkCancelled: true},
	}
	return allowed[from][to]
}

func validWorkStatus(status WorkUnitStatus) bool {
	switch status {
	case WorkPending, WorkActive, WorkBlocked, WorkVerifying, WorkCompleted, WorkFailed, WorkCancelled:
		return true
	default:
		return false
	}
}

func terminalWorkStatus(status WorkUnitStatus) bool {
	return status == WorkCompleted || status == WorkCancelled
}

func validRisk(risk string) bool {
	switch risk {
	case "low", "medium", "high", "critical":
		return true
	default:
		return false
	}
}

func detectWorkCycles(units []WorkUnit) error {
	byID := map[string]WorkUnit{}
	for _, unit := range units {
		byID[unit.ID] = unit
	}
	visiting := map[string]bool{}
	visited := map[string]bool{}
	var visit func(string) error
	visit = func(id string) error {
		if visited[id] {
			return nil
		}
		if visiting[id] {
			return fmt.Errorf("work unit dependency cycle detected at %s", id)
		}
		visiting[id] = true
		for _, dep := range byID[id].DependsOn {
			if err := visit(dep); err != nil {
				return err
			}
		}
		delete(visiting, id)
		visited[id] = true
		return nil
	}
	for id := range byID {
		if err := visit(id); err != nil {
			return err
		}
	}
	return nil
}

func normalizeWorkUnitJSON(obj map[string]any) map[string]any {
	out := map[string]any{}
	for key, value := range obj {
		switch key {
		case "required_evidence":
			out["requiredEvidence"] = value
		case "depends_on":
			out["dependsOn"] = value
		default:
			out[key] = value
		}
	}
	return out
}

func uniqueStrings(values []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func cloneWorkUnitState(state WorkUnitState) WorkUnitState {
	raw, _ := json.Marshal(state)
	var out WorkUnitState
	_ = json.Unmarshal(raw, &out)
	if out.Items == nil {
		out.Items = map[string]WorkUnit{}
	}
	return out
}

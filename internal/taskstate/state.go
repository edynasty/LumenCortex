// Package taskstate is the durable task memory beside the transcript (design §4.4, ADR-0006 D1′/D2):
// the user's brief and references, the thread resolution, the host workflow, work units, progress and
// the window start. It holds pure state and rules; internal/session stores the versions and the inbox.
//
// Task State never holds provider reasoning: every field has a runtime or user writer named here, and
// none of them reads a model's hidden reasoning.
package taskstate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/edynasty/LumenCortex/internal/verify"
	"github.com/edynasty/LumenCortex/internal/workflow"
)

// Reasons recorded with a Task State version.
const (
	ReasonMigrated       = "migrated"
	ReasonStart          = "start"
	ReasonStep           = "step"
	ReasonUser           = "user"
	ReasonContextReset   = "context_reset"
	ReasonContextCompact = "context_compact"
	ReasonAutomaticShake = "automatic_shake"
	ReasonApply          = "apply"
	// ReasonToolPrefix is followed by the tool whose result changed the state.
	ReasonToolPrefix = "tool:"
)

// MaxBriefBytes bounds the brief, which replaces the goal in the Task State block.
const MaxBriefBytes = 4096

// State is one version of a session's Task State. The goal is not part of it: sessions.goal, written
// once when the session is created, is its only store; Brief overrides it in the Task State block.
type State struct {
	// Version is the stored version this state was read as (0: none stored yet). It is the base of
	// the next write and is not part of the JSON.
	Version    int64       `json:"-"`
	Brief      string      `json:"brief,omitempty"`
	References []Reference `json:"references,omitempty"`
	Resolution Resolution  `json:"resolution"`
	// Delivery contains only host-selected, mechanically checked obligations.
	Delivery *DeliveryContract `json:"delivery,omitempty"`
	// DeliveryResult records the latest verification attempt, never the Agent's execution status.
	DeliveryResult *DeliveryResult `json:"deliveryResult,omitempty"`
	// WorkUnits is nil until the host seeds units or the model creates one.
	WorkUnits *WorkUnitState `json:"workUnits,omitempty"`
	// Workflow is the host workflow's snapshot, nil when the session has none.
	Workflow *workflow.Snapshot `json:"workflow,omitempty"`
	Progress Progress           `json:"progress"`
	// WindowStartSeq is the lowest transcript seq a request may use. Only migration 0003,
	// compaction and a context reset move it, and never backwards.
	WindowStartSeq int64 `json:"windowStartSeq"`
	// Private maintenance state is stored by Encode, never by host JSON or RenderBlock.
	Handoff        *Handoff `json:"-"`
	ShakeBeforeSeq int64    `json:"-"`
	WorkingTokens  int      `json:"-"` // session aperture in upstream tokens; zero selects the model limit
	// Tasks are the execution tasks the thread proposed or started (tasks.go).
	Tasks []Task `json:"tasks,omitempty"`
	// TaskResults is the task_result delivery cursor: the delivered mark of each execution child.
	TaskResults map[string]TaskMark `json:"taskResults,omitempty"`
	// Notifications are a read projection of runtime-owned TaskMarks in the same Task State inbox.
	// Not part of a version write: another Engine can commit a child while this parent is running.
	Notifications []TaskMark `json:"-"`
	// Notes are the thread's notes, oldest first (ADR-0010 D1); NoteSeq numbers them.
	Notes   []Note `json:"notes,omitempty"`
	NoteSeq int64  `json:"noteSeq,omitempty"`
	// Constraints are the constraints the host selected for the thread and how a run last decided
	// each (constraints.go, plan T4-S3). Only host edits add or remove them; only a Start decides them.
	Constraints []ConstraintUse `json:"constraints,omitempty"`
	// Claims are the explicit basis records of the thread (spec §23): contracts, observed facts,
	// inferred assumptions and validation evidence, with their sources and statuses. They are typed
	// state, never a summary of a model's reasoning.
	Claims []verify.Claim `json:"claims,omitempty"`
	// ClaimSeq numbers model and host claims so an id is never reused.
	ClaimSeq int64 `json:"claimSeq,omitempty"`
	// Verification is the last completion gate's durable outcome and its bounded repair attempts
	// (spec §24). It never changes the thread's resolution by itself.
	Verification *VerificationRecord `json:"verification,omitempty"`
}

// Handoff is derived from visible messages in the inclusive source range.
// It is neither a user brief nor verified evidence.
type Handoff struct {
	FirstSeq int64  `json:"firstSeq"`
	LastSeq  int64  `json:"lastSeq"`
	Text     string `json:"text"`
}

type storedState struct {
	State
	Handoff        *Handoff `json:"handoff,omitempty"`
	ShakeBeforeSeq int64    `json:"shakeBeforeSeq,omitempty"`
	WorkingTokens  int      `json:"workingTokens,omitempty"`
}

// Decode reads one stored version. Empty raw is the empty state of a session without a version.
func Decode(version int64, raw []byte) (State, error) {
	var stored storedState
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &stored); err != nil {
			return State{}, fmt.Errorf("decode task state v%d: %w", version, err)
		}
	}
	s := stored.State
	s.Handoff, s.ShakeBeforeSeq = stored.Handoff, stored.ShakeBeforeSeq
	// Recover imported or corrupt undersized targets as automatic sizing.
	if stored.WorkingTokens >= MinWorkingTokens {
		s.WorkingTokens = stored.WorkingTokens
	}
	s.Version = version
	if s.Resolution.State == "" {
		s.Resolution.State = ResolutionOpen
	}
	return s, nil
}

// Encode is the stored JSON of s.
func (s State) Encode() (json.RawMessage, error) {
	return json.Marshal(storedState{State: s, Handoff: s.Handoff, ShakeBeforeSeq: s.ShakeBeforeSeq, WorkingTokens: s.WorkingTokens})
}

// Clone returns a deep copy of s.
func (s State) Clone() State {
	raw, err := s.Encode()
	if err != nil {
		panic(fmt.Sprintf("task state is not serializable: %v", err))
	}
	out, err := Decode(s.Version, raw)
	if err != nil {
		panic(fmt.Sprintf("task state does not round-trip: %v", err))
	}
	return out
}

// SameContent reports whether a and b store the same JSON, ignoring Version.
func SameContent(a, b State) bool {
	left, errA := a.Encode()
	right, errB := b.Encode()
	return errA == nil && errB == nil && bytes.Equal(left, right)
}

// Objective is the text the Task State block leads with: the brief when the user set one, else the goal.
func (s State) Objective(goal string) string {
	if s.Brief != "" {
		return s.Brief
	}
	return goal
}

// RestoreWorkflow rebuilds the host workflow runtime from the snapshot; nil when there is none.
func (s State) RestoreWorkflow() (*workflow.Runtime, error) {
	if s.Workflow == nil {
		return nil, nil
	}
	if s.Workflow.Definition == nil {
		return nil, errors.New("stored workflow has no definition")
	}
	return workflow.New(s.Workflow.Definition, &workflow.State{
		CurrentAction: s.Workflow.CurrentAction,
		Facts:         s.Workflow.Facts,
		FactSources:   s.Workflow.FactSources,
		History:       s.Workflow.History,
		Status:        s.Workflow.Status,
	})
}

// SetWorkflow stores the runtime's snapshot; nil leaves the state without a workflow.
func (s *State) SetWorkflow(wf *workflow.Runtime) {
	if wf == nil {
		return
	}
	snap := wf.Snapshot()
	s.Workflow = &snap
}

// Units returns a work-unit manager over the stored units (empty when there are none).
func (s State) Units() *WorkUnitManager {
	return NewWorkUnitManager(s.WorkUnits)
}

// SetUnits stores the manager's units. A session that never had units keeps none while the manager is
// empty, so a run that creates no unit writes no unit state.
func (s *State) SetUnits(m *WorkUnitManager) {
	if m == nil || (s.WorkUnits == nil && len(m.State.Order) == 0) {
		return
	}
	snap := m.Snapshot()
	s.WorkUnits = &snap
}

// Seed applies a Start's workflow and work-unit seeds (design §4.4): each only while the state holds
// none. A supplied workflow whose definition differs from the stored one is an error; supplied units are
// otherwise ignored. It reports whether s changed.
func (s *State) Seed(workflowJSON, workUnitsJSON []byte) (bool, error) {
	changed := false
	if len(workflowJSON) > 0 {
		def, err := workflow.Parse(workflowJSON)
		if err != nil {
			return false, err
		}
		if s.Workflow != nil {
			if s.Workflow.Definition == nil {
				return false, errors.New("stored workflow has no definition")
			}
			left, _ := json.Marshal(s.Workflow.Definition)
			right, _ := json.Marshal(def)
			if !bytes.Equal(left, right) {
				return false, errors.New("workflow definition differs from the contract persisted in this session")
			}
		} else {
			wf, err := workflow.New(def, nil)
			if err != nil {
				return false, err
			}
			s.SetWorkflow(wf)
			changed = true
		}
	} else if _, err := s.RestoreWorkflow(); err != nil {
		return false, err
	}
	if len(workUnitsJSON) > 0 && s.WorkUnits == nil {
		units, err := ParseWorkUnits(workUnitsJSON)
		if err != nil {
			return false, err
		}
		manager := NewWorkUnitManager(nil)
		if err := manager.Seed(units); err != nil {
			return false, err
		}
		snap := manager.Snapshot()
		s.WorkUnits = &snap
		changed = true
	}
	return changed, nil
}

package backend

import (
	"context"
	"strconv"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

type HubView struct {
	Root        string               `json:"root"`
	GeneratedAt time.Time            `json:"generatedAt"`
	Agents      []HubViewAgent       `json:"agents"`
	Tasks       []HubViewTask        `json:"tasks"`
	Leases      *[]HubTaskLease      `json:"leases,omitempty"`
	LeasesState string               `json:"leasesState"`
	EventCursor hostapi.WP8HubCursor `json:"eventCursor"`
	Incomplete  bool                 `json:"incomplete"`
}

type HubViewAgent struct {
	SessionID       string              `json:"sessionId"`
	ParentSessionID string              `json:"parentSessionId,omitempty"`
	RunID           string              `json:"runId,omitempty"`
	Role            string              `json:"role"`
	Agent           string              `json:"agent,omitempty"`
	Model           string              `json:"model,omitempty"`
	State           string              `json:"state"`
	Live            bool                `json:"live"`
	Boundary        HubViewBoundary     `json:"boundary"`
	Revision        uint64              `json:"revision"`
	PausedAt        *time.Time          `json:"pausedAt,omitempty"`
	Spend           *lcx.HubSpend       `json:"spend,omitempty"`
	Jobs            []hostapi.WP8HubJob `json:"jobs,omitempty"`
	JobsState       string              `json:"jobsState"`
	DebugState      string              `json:"debugState"`
	EvalState       string              `json:"evalState"`
	Holdings        []HubTaskLease      `json:"holdings,omitempty"`
}

type HubViewBoundary struct {
	Event string `json:"event"`
}

type HubViewTask struct {
	HubTask
	Withheld bool `json:"withheld,omitempty"`
}

func (r *Runtime) HubView(ctx context.Context, id string) (HubView, error) {
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		return HubView{}, err
	}
	v, err := h.client.WP8HubView(ctx, hostapi.WP8HubViewRequest{Scope: h.client.Session(id)})
	if err != nil {
		return HubView{}, err
	}
	out := HubView{Root: v.Root, GeneratedAt: v.GeneratedAt, LeasesState: v.LeasesState, EventCursor: v.EventCursor,
		Incomplete: v.Incomplete, Agents: make([]HubViewAgent, 0, len(v.Agents)), Tasks: make([]HubViewTask, 0, len(v.Tasks))}
	for _, a := range v.Agents {
		agent, err := hubViewAgent(a)
		if err != nil {
			return HubView{}, err
		}
		out.Agents = append(out.Agents, agent)
	}
	if v.Leases != nil {
		byHolder := make(map[string][]HubTaskLease)
		leases := make([]HubTaskLease, 0, len(*v.Leases))
		for _, l := range *v.Leases {
			lease := hubLeaseFromHost(v.Root, l)
			leases = append(leases, lease)
			byHolder[l.Holder] = append(byHolder[l.Holder], lease)
		}
		out.Leases = &leases
		for i := range out.Agents {
			out.Agents[i].Holdings = byHolder[out.Agents[i].SessionID]
		}
	}
	for _, t := range v.Tasks {
		task := HubViewTask{HubTask: HubTask{ID: t.ID, TaskID: t.TaskID, Goal: t.Goal, DependsOn: t.DependsOn,
			State: t.State, WorkerID: t.WorkerID, Agent: t.Agent, Verification: t.Verification}, Withheld: t.Withheld}
		if t.Lease != nil {
			lease := hubLeaseFromHost(v.Root, *t.Lease)
			task.Lease = &lease
		}
		out.Tasks = append(out.Tasks, task)
	}
	return out, nil
}

// hubViewAgent maps one projected agent. Revisions travel as decimal strings; hub.control takes the
// number back as ExpectedRevision.
func hubViewAgent(a hostapi.WP8HubAgent) (HubViewAgent, error) {
	var revision uint64
	if a.Revision != "" {
		var err error
		revision, err = strconv.ParseUint(a.Revision, 10, 64)
		if err != nil {
			return HubViewAgent{}, hostapi.NewError(hostapi.CodeInternal, "invalid Hub revision")
		}
	}
	agent := HubViewAgent{SessionID: a.SessionID, ParentSessionID: a.ParentSessionID, RunID: a.RunID,
		Role: a.Role, Agent: a.Agent, Model: a.Model, State: a.State, Live: a.Active,
		Boundary: HubViewBoundary{Event: a.Boundary}, Revision: revision, PausedAt: a.PausedAt,
		Jobs: a.Jobs, JobsState: a.JobsState, DebugState: a.DebugState, EvalState: a.EvalState}
	if a.Usage != nil {
		u := a.Usage
		agent.Spend = &lcx.HubSpend{Requests: u.Requests, PromptTokens: u.PromptTokens, CompletionTokens: u.CompletionTokens, TotalTokens: u.TotalTokens}
	}
	return agent, nil
}

func hubLeaseFromHost(root string, l hostapi.WP8Lease) HubTaskLease {
	return HubTaskLease{RootID: root, UnitID: l.UnitID, Holder: l.Holder, LeaseID: l.LeaseID, ExpiresAt: l.ExpiresAt, UpdatedAt: l.UpdatedAt}
}

type WorkerMessagePage struct {
	Messages []WorkerMessage `json:"messages"`
	Cursor   string          `json:"cursor,omitempty"`
	HasMore  bool            `json:"hasMore"`
}

// WorkerMessages returns the Host's continuation as-is. The last page has no successor token.
func (r *Runtime) WorkerMessages(ctx context.Context, root, after string) (WorkerMessagePage, error) {
	r.mu.RLock()
	h, err := r.hostLocked()
	r.mu.RUnlock()
	if err != nil {
		return WorkerMessagePage{}, err
	}
	v, err := h.client.WP8HubMessages(ctx, hostapi.WP8HubMessagesRequest{Scope: h.client.Session(root), After: after})
	if err != nil {
		return WorkerMessagePage{}, err
	}
	out := WorkerMessagePage{Messages: make([]WorkerMessage, 0, len(v.Messages)), Cursor: v.Next, HasMore: v.HasMore}
	for _, m := range v.Messages {
		out.Messages = append(out.Messages, WorkerMessage{RootID: v.Root, Seq: m.Seq, SenderID: m.SenderID, RecipientID: m.RecipientID,
			ID: m.ID, Body: m.Body, CreatedAt: m.CreatedAt, ReceivedAt: m.ReceivedAt, Withdrawn: m.Withdrawn, Delivery: m.Delivery,
			DeliveredSeq: m.DeliveredSeq, DeliveredRun: m.DeliveredRun, DeliveredAt: m.DeliveredAt, AckedAt: m.AckedAt, Attempts: m.Attempts})
	}
	return out, nil
}

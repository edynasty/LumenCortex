package runtime

import (
	"context"
	"fmt"
	"github.com/edynasty/LumenCortex/protocol"
	"sync/atomic"
	"testing"
)

type driftProvider struct {
	reports atomic.Int32
	t       *testing.T
}

func (*driftProvider) Model() string { return "drift-fixture" }
func (p *driftProvider) Complete(_ context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	for _, m := range req.Messages {
		if m.Role == "tool" {
			p.t.Errorf("worker proceeded after drift: %s", m.Content)
			return protocol.ProviderResponse{}, fmt.Errorf("worker must stop after drift")
		}
	}
	for _, m := range req.Messages {
		if m.Role == "user" && m.Content == "HUB:drift" {
			for _, spec := range req.Tools {
				if spec.Name == "report_contract_drift" {
					p.reports.Add(1)
					return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{call("drift", "report_contract_drift", `{}`)}}, FinishReason: "tool_calls"}, nil
				}
			}
			names := []string{}
			for _, t := range req.Tools {
				names = append(names, t.Name)
			}
			p.t.Errorf("missing drift tool: %v", names)
			return protocol.ProviderResponse{}, fmt.Errorf("missing drift tool")
		}
	}
	return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "unverified"}, FinishReason: "stop"}, nil
}
func TestContractDriftParentCASAndStop(t *testing.T) {
	useGlobalConfig(t, withConcurrency(4, 1))
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	p := &driftProvider{t: t}
	parent := newParentSession(t, e, p)
	ctx := t.Context()
	if err := e.ConfigureHub(ctx, parent, []HubTaskSpec{{ID: "unit", Goal: "HUB:drift"}}); err != nil {
		t.Fatal(err)
	}
	hub, err := s.Hub(ctx, parent)
	if err != nil {
		t.Fatal(err)
	}
	id := hub.Tasks[0].TaskID
	child, err := s.StartProposedTask(ctx, parent, id)
	if err != nil {
		t.Fatal(err)
	}
	for rev := int64(1); rev <= 2; rev++ {
		link, linkErr := e.store.ParentRelation(ctx, child.SessionID)
		if linkErr != nil || contractOf(link).Revision != rev {
			t.Fatalf("wrong contract: %s %v", link.Metadata, linkErr)
		}
		waitInactive(t, s, child.SessionID)
		view, err := s.Hub(ctx, parent)
		if err != nil || view.Tasks[0].State != "blocked_contract_drift" || view.Tasks[0].WorkerID != child.SessionID || int64(p.reports.Load()) != rev {
			t.Fatalf("rev %d: %+v reports=%d err=%v", rev, view.Tasks, p.reports.Load(), err)
		}
		row, err := e.store.LatestTaskState(ctx, parent)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.RespawnDriftedTask(ctx, parent, id, child.SessionID, "unit", rev, row.Version-1); err == nil {
			t.Fatal("stale parent version")
		}
		if _, err = s.RespawnDriftedTask(ctx, parent, id, child.SessionID, "another", rev, row.Version); err == nil {
			t.Fatal("worker-selected unit")
		}
		next, err := s.RespawnDriftedTask(ctx, parent, id, child.SessionID, "unit", rev, row.Version)
		if rev == 2 {
			if err == nil {
				t.Fatal("two consecutive drifts must require a human")
			}
			break
		}
		if err != nil || next.SessionID == child.SessionID || next.TaskID != id {
			t.Fatal(next, err)
		}
		if _, err = s.RespawnDriftedTask(ctx, parent, id, child.SessionID, "unit", rev, row.Version); err == nil {
			t.Fatal("duplicate respawn")
		}
		child = next
	}
	links, err := e.store.AllChildRelations(ctx, parent)
	if err != nil || len(links) != 2 {
		t.Fatalf("duplicate worker: %v %v", links, err)
	}
}

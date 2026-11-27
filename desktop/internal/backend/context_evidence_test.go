package backend

import (
	"context"
	"testing"

	"github.com/edynasty/LumenCortex/evalapi"
)

func TestExecutionResourcesResetAndSessionIsolation(t *testing.T) {
	t.Setenv("LCX_EVAL_ENABLED", "1")
	r, id := openNotebookRuntime(t)
	ctx := context.Background()
	e, err := r.currentEngine()
	if err != nil {
		t.Fatal(err)
	}
	kernel, err := e.CreateEvalSession(ctx, id, "python")
	if err != nil {
		t.Fatal(err)
	}
	result, err := e.ExecuteEval(ctx, id, evalapi.Request{SessionID: kernel.ID, Code: "print('MEASURED_RESOURCE')"})
	if err != nil || !result.Succeeded() {
		t.Fatalf("execute %+v %v", result, err)
	}
	before, err := r.ExecutionResources(ctx, id)
	if err != nil || len(before) != 1 {
		t.Fatalf("before %+v %v", before, err)
	}
	if before[0].LastUsage == nil || before[0].LastUsage.OutputBytes != result.Usage.OutputBytes || before[0].Limits.MemoryBytes != kernel.Budget.MemoryBytes {
		t.Fatalf("usage/budget %+v", before[0])
	}
	other, err := r.CreateSession(ctx, "other")
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := r.ExecutionResources(ctx, other.ID)
	if err != nil || len(foreign) != 0 {
		t.Fatalf("foreign leak %+v %v", foreign, err)
	}
	if err = e.EvalReset(ctx, id, kernel.ID); err != nil {
		t.Fatal(err)
	}
	after, err := r.ExecutionResources(ctx, id)
	if err != nil || len(after) != 1 {
		t.Fatalf("after %+v %v", after, err)
	}
	if after[0].Health.Generation <= before[0].Health.Generation || after[0].LastUsage != nil {
		t.Fatalf("stale generation usage %+v", after[0])
	}
	if err = e.EvalClose(ctx, id, kernel.ID); err != nil {
		t.Fatal(err)
	}
	closed, err := r.ExecutionResources(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, resource := range closed {
		if resource.Health.WorkerAlive {
			t.Fatalf("closed worker alive %+v", resource)
		}
	}
}

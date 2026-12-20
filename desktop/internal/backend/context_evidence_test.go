package backend

import (
	"context"
	"testing"
)

func TestExecutionResourcesResetAndSessionIsolation(t *testing.T) {
	t.Setenv("LCX_EVAL_ENABLED", "1")
	r, id := openNotebookRuntime(t)
	ctx := context.Background()
	kernel, err := r.CreateEvalKernel(ctx, id, "python")
	if err != nil {
		t.Fatal(err)
	}
	result, err := r.ExecuteEvalKernel(ctx, id, kernel.ID, "print('MEASURED_RESOURCE')", nil, kernel.Generation)
	if err != nil || result.Status != "completed" {
		t.Fatalf("execute %+v %v", result, err)
	}
	before, err := r.ExecutionResources(ctx, id)
	if err != nil || len(before) != 1 {
		t.Fatalf("before %+v %v", before, err)
	}
	// The Host's resource view carries the usage of the current generation, not the kernel's limits.
	if before[0].LastUsage == nil {
		t.Fatalf("usage %+v", before[0])
	}
	other, err := r.CreateSession(ctx, "other")
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := r.ExecutionResources(ctx, other.ID)
	if err != nil || len(foreign) != 0 {
		t.Fatalf("foreign leak %+v %v", foreign, err)
	}
	if _, err = r.ResetEvalKernel(ctx, id, kernel.ID); err != nil {
		t.Fatal(err)
	}
	after, err := r.ExecutionResources(ctx, id)
	if err != nil || len(after) != 1 {
		t.Fatalf("after %+v %v", after, err)
	}
	if after[0].Health.Generation <= before[0].Health.Generation || after[0].LastUsage != nil {
		t.Fatalf("stale generation usage %+v", after[0])
	}
	if err = r.CloseEvalKernel(ctx, id, kernel.ID); err != nil {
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

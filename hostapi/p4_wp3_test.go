package hostapi_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

// wp3Constraint pins the explicit WP3 request keys only; historical schemas are never overridden.
func wp3Constraint(name, property string) map[string]any {
	enum := func(values ...string) map[string]any {
		return map[string]any{"type": "string", "enum": values}
	}
	generation := map[string]any{"type": "string", "pattern": "^[1-9][0-9]{0,19}$"}
	switch name + "." + property {
	case "NotebooksKernelControlRequest.action", "EvalKernelLifecycleRequest.action":
		return enum("reset", "close")
	case "NotebookCellInput.cellType":
		return enum("code", "markdown", "raw")
	case "NotebooksCellAddRequest.expectedVersion", "NotebooksCellUpdateRequest.expectedVersion",
		"NotebooksCellDeleteRequest.expectedVersion", "NotebooksCellMoveRequest.expectedVersion":
		return map[string]any{"type": "integer", "minimum": 1}
	case "NotebooksCellAddRequest.index", "NotebooksCellMoveRequest.index":
		return map[string]any{"type": "integer", "minimum": 0, "maximum": 199}
	case "EvalKernelExecuteRequest.expectedGeneration", "EvalKernelInterruptRequest.generation":
		return generation
	case "EvalKernelInspectRequest.limit":
		return map[string]any{"type": "integer", "minimum": 0, "maximum": 1000}
	case "EvalKernelInspectRequest.names":
		return map[string]any{"type": "array", "maxItems": 1000,
			"items": map[string]any{"type": "string", "minLength": 1, "maxLength": 128}}
	case "EvalKernelExecuteRequest.inputs":
		return map[string]any{"type": "array", "maxItems": 64, "items": map[string]any{"$ref": "#/$defs/EvalInput"}}
	case "NotebookCellInput.cellId", "NotebooksCellRunRequest.cellId", "NotebooksCellDeleteRequest.cellId", "NotebooksCellMoveRequest.cellId":
		return map[string]any{"type": "string", "pattern": "^[A-Za-z0-9_-]{1,64}$"}
	case "NotebooksArtifactStoredRequest.artifactId":
		return map[string]any{"type": "string", "pattern": "^(sha256:)?[a-fA-F0-9]{64}$"}
	case "EvalInput.name":
		return map[string]any{"type": "string", "minLength": 1, "maxLength": 120}
	case "NotebooksImportRequest.data":
		return map[string]any{"type": "string", "minLength": 1, "maxLength": 262144}
	case "NotebookCellInput.source", "EvalKernelExecuteRequest.code":
		return map[string]any{"type": "string", "maxLength": 65536}
	case "NotebooksCreateRequest.title", "NotebooksImportRequest.title":
		return map[string]any{"type": "string", "minLength": 1, "maxLength": 96}
	}
	return nil
}

func TestP4WP3Contract(t *testing.T) {
	// Hash the exact frozen WP2-inclusive catalog prefix, not a list rebuilt from the new catalog.
	catalog := hostapi.Catalog()
	if len(catalog) != 206 {
		t.Fatalf("catalog size: %d", len(catalog))
	}
	prefix, err := json.Marshal(catalog[:148])
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(prefix)) != "96336d1f368383583a57883203e59a3685f551d969099ca2aa1fc0616fa49e36" {
		t.Fatal("SubWP2 catalog prefix changed")
	}
	names := strings.Fields(`
notebooks.runtimes notebooks.list notebooks.get notebooks.create notebooks.delete notebooks.import
notebooks.export notebooks.cell.add notebooks.cell.update notebooks.cell.delete notebooks.cell.move
notebooks.cell.run notebooks.run notebooks.interrupt notebooks.kernels notebooks.runs notebooks.resources
notebooks.kernel.control notebooks.artifact.live notebooks.artifact.stored eval.config eval.kernels.list
eval.kernel.create eval.kernel.execute eval.kernel.inspect eval.kernel.interrupt eval.kernel.restart
eval.kernel.lifecycle processes.census`)
	if len(names) != 29 {
		t.Fatalf("test rows: %d", len(names))
	}
	queries := map[int]bool{}
	for _, i := range []int{1, 2, 3, 7, 15, 16, 17, 19, 20, 21, 22, 25, 29} {
		queries[i] = true
	}
	for i, row := range catalog[148:177] {
		kind, mutation := hostapi.KindCommand, hostapi.MutationDurableReceipt
		if queries[i+1] {
			kind, mutation = hostapi.KindQuery, hostapi.MutationNone
		}
		spec, ok := hostapi.LookupIPCMethod(row.Name)
		if row.Name != names[i] || row.Kind != kind || row.Since != "1.6" || !hostapi.IsV16WP3Method(row.Name) ||
			hostapi.MethodAvailableAt(row, 5) || !hostapi.MethodAvailableAt(row, 6) ||
			!hostapi.IsDaemonOnlyCapability(row.Capability) || !ok || spec.Exposure != hostapi.ExposureIPC ||
			spec.Mutation != mutation || spec.RequiresCommandID != (kind == hostapi.KindCommand) ||
			(kind == hostapi.KindCommand && !row.Idempotent) {
			t.Errorf("row %d: %+v, IPC %+v", i+1, row, spec)
		}
	}
	for _, cap := range []string{
		hostapi.CapNotebooksRead, hostapi.CapNotebooksWrite, hostapi.CapNotebooksExecute,
		hostapi.CapEvalRead, hostapi.CapEvalManage, hostapi.CapEvalExecute, hostapi.CapProcessesCensusRead,
	} {
		if !hostapi.IsV16AddedCapability(cap) || !hostapi.IsV16ExplicitCapability(cap) {
			t.Errorf("capability %s not an explicit 1.6 addition", cap)
		}
	}
}

package evalruntime

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/edynasty/LumenCortex/evalapi"
)

func TestP4WP3EvalInspectDoesNotInvokeUserCode(t *testing.T) {
	for _, tc := range []struct{ runtime, setup, want string }{
		{"python", `
class Trap(type):
    def __getattribute__(self, name):
        if name == '__name__':
            open('inspected', 'w').close()
        return super().__getattribute__(name)
class Value(metaclass=Trap):
    def __repr__(self):
        open('inspected', 'w').close()
        return 'rendered'
trap = Value()
`, "Value"},
		{"javascript", `
var fs = await import('node:fs');
Object.defineProperty(__lc_state, 'trap', { enumerable:true, configurable:true,
 get:()=>{ fs.writeFileSync('inspected','1'); return 1; } });
void 0
`, "unknown"},
	} {
		t.Run(tc.runtime, func(t *testing.T) {
			var h *harness
			if tc.runtime == "python" {
				h, _ = newPythonHarness(t, nil)
			} else {
				h = newJavaScriptHarness(t, nil)
			}
			k := h.create(tc.runtime, "owner", "owner")
			h.expectCompleted(k, "owner", tc.setup)
			marker := filepath.Join(k.Workspace, "work", "inspected")
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("fixture accessed value before inspection: %v", err)
			}
			got, err := h.m.Inspect(testContext(t), k.ID, "owner", evalapi.InspectOptions{Names: []string{"trap"}})
			if err != nil || !got.Alive || got.Total != 1 || len(got.Entries) != 1 || got.Entries[0].Type != tc.want || got.Generation != k.Generation {
				t.Fatalf("inspection: %+v, %v", got, err)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("inspection invoked user code: %v", err)
			}
			if len(h.events.byType(evalapi.EventExecutionStarted)) != 1 {
				t.Fatal("inspection ran an extra cell")
			}
		})
	}
}

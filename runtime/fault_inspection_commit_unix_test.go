//go:build darwin || linux

package runtime

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
)

// R-11's second cut is after commit, before the caller receives or saves the
// inspection result. The helper exits abruptly without closing its Engine.
func TestInspectionReceiptSurvivesLostResponse(t *testing.T) {
	const helper = "LCX_T07_COMMIT_INSPECTION_ROOT"
	const crashed = 91
	cmd := processInspectCommand()
	if root := os.Getenv(helper); root != "" {
		e := openEngineAt(t, root)
		receipt, err := e.InspectNativeChildEffect(context.Background(), os.Getenv(helper+"_PARENT"), inspectWorker, cmd)
		if err != nil || receipt.Observation != "unchanged" {
			t.Fatalf("commit boundary: %+v, %v", receipt, err)
		}
		os.Exit(crashed)
	}
	root, parent, path, original := managedInspectionFixture(t)
	if err := original.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	p := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestInspectionReceiptSurvivesLostResponse$")
	p.Env = append(os.Environ(), helper+"="+root, helper+"_PARENT="+parent)
	output, err := p.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != crashed {
		t.Fatalf("did not reach post-commit crash: %v %s", err, output)
	}
	// A fresh observation on these bytes would now report changed.
	if err := os.WriteFile(filepath.Join(path, "README.md"), []byte("external change after inspector crash"), 0600); err != nil {
		t.Fatal(err)
	}
	e := openEngineAt(t, root)
	got, err := e.InspectNativeChildEffect(ctx, parent, inspectWorker, cmd)
	if err != nil || got.Observation != "unchanged" || got.EvidenceDigest == "" {
		t.Fatalf("lost or repeated observation: %+v %v", got, err)
	}
	page, err := e.ListNativeChildInspections(ctx, parent, inspectWorker, ChildInspectionQuery{RunID: cmd.RunID, RunEpoch: cmd.RunEpoch})
	if err != nil || len(page.Inspections) != 1 || page.Inspections[0] != got {
		t.Fatalf("duplicate or different receipt: %+v %v", page, err)
	}
	x, err := e.store.Execution(ctx, cmd.ExecutionID)
	if err != nil || x.Outcome != session.OutcomeUnknown || len(envelopeRows(t, e, inspectWorker)) != 1 {
		t.Fatalf("inspection replay rewrote execution or sent a request: %+v %v", x, err)
	}
}

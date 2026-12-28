//go:build uiprobe

package backend

import (
	"context"

	"github.com/edynasty/LumenCortex/hostapi"
)

// ProbeStartWithWorkflow would start a run of a session seeded with a workflow definition, as
// `lcx agent` does with LCX_WORKFLOW. Host API 1.7 has no Start with a workflow, and Desktop opens no
// in-process Core (DT-08), so the probe build refuses it as NOT_SUPPORTED instead of faking a gate.
func (r *Runtime) ProbeStartWithWorkflow(ctx context.Context, sessionID string, workflow []byte) (Session, error) {
	return Session{}, hostapi.NewError(hostapi.CodeNotSupported, "Host API 1.7 has no Start with a workflow")
}

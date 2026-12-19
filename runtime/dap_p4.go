package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/edynasty/LumenCortex/internal/debugger"
	"github.com/edynasty/LumenCortex/internal/debugger/dap"
)

type DebugHostGuard = debugger.HostGuard
type DebugOutputFrame = dap.OutputFrame

// Match the Host p4Checkout binding even for targets launched by a run
// before any Host observer was attached. A path alone survives replacement.
func (e *Engine) debugCheckoutDigest(root, id string) string {
	identity := wp8CheckoutRootIdentity(root)
	if identity == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(e.state.DBIncarnation + "\x00" + e.state.Workspace + "\x00" + identity + "\x00" + id))
	return hex.EncodeToString(sum[:])
}

func (e *Engine) HostSetDebugGrant(ctx context.Context, id string, grant DebugGrant, enter func() (func(), error)) error {
	return e.setDebugGrant(ctx, id, grant, enter)
}

// HostDebugTarget is intentionally independent of the grant, control epoch
// and stop epoch. Admission must settle resource ownership before any of them.
func (e *Engine) HostDebugTarget(ctx context.Context, c DebugControl) (DebugSnapshot, error) {
	if e.dapManager == nil || c.Host == nil || ctx.Err() != nil {
		return DebugSnapshot{}, debugger.ErrNotFound
	}
	return e.dapManager.HostTarget(c)
}

func (e *Engine) HostDebugSessions(ctx context.Context, id string, guard *DebugHostGuard) ([]DebugSnapshot, error) {
	if err := e.runtimeEventAccess(ctx, id); err != nil {
		return nil, err
	}
	if e.dapManager == nil {
		return []DebugSnapshot{}, nil
	}
	return e.dapManager.HostSessions(id, guard), nil
}

func (e *Engine) CheckDebugOutput(ctx context.Context, c DebugControl, offset uint64) error {
	if _, err := e.debugAccess(ctx, c.SessionID); err != nil {
		return err
	}
	return e.dapManager.CheckOutput(c, offset)
}

func (e *Engine) ReadDebugOutput(ctx context.Context, c DebugControl, offset uint64) (DebugOutputFrame, error) {
	if _, err := e.debugAccess(ctx, c.SessionID); err != nil {
		return DebugOutputFrame{}, err
	}
	return e.dapManager.ReadOutput(ctx, c, offset)
}

package host

import (
	"context"
	"encoding/json"

	"github.com/edynasty/LumenCortex/hostapi"
)

func p4CoordinatorMethod(method string) bool {
	switch method {
	case hostapi.MethodEvalConfig, hostapi.MethodDebugDAPHost, hostapi.MethodDebugDAPDiscoverySet,
		hostapi.MethodMCPConfigScopeGet, hostapi.MethodMCPConfigRecordUpsert, hostapi.MethodMCPConfigRecordDelete:
		return true
	}
	return false
}

// P4Coordinator pins the preflight generation and, only for scoped calls,
// the same live facade and checkout used by ordinary workspace commands.
type P4Coordinator struct{ env *callEnv }

func AdmitP4Coordinator(ctx context.Context, cc *CallContext, m hostapi.Method, raw json.RawMessage, facade *WorkspaceFacade) (*P4Coordinator, error) {
	pf, ok := ctx.Value(p4PreflightKey{}).(*p4Preflight)
	if !ok || cc == nil || pf.gate != cc.Gate || pf.method != m.Name || (!p4CoordinatorMethod(m.Name) && !(hostapi.IsV17Skill(m.Name) && GlobalSkillRequest(ctx))) {
		return nil, hostapi.NewError(hostapi.CodePermissionDenied, "")
	}
	explicit, err := canonicalCommandRequiredCaps(cc.CommandMeta)
	if err != nil {
		return nil, err
	}
	h := &callEnv{WorkspaceFacade: facade, cc: cc}
	if err := h.admitP4(ctx, m, raw, pf.generation, explicit); err != nil {
		return nil, err
	}
	if h.p4.v17 != nil && h.quiescing.Load() {
		return nil, hostapi.NewError(hostapi.CodeServerDraining, "")
	}
	return &P4Coordinator{env: h}, nil
}

func (c *P4Coordinator) Generation() uint64 { return c.env.p4.generation }
func (c *P4Coordinator) Method() string     { return c.env.p4.method.Name }

// The daemon stores the same private authority binding as workspace receipts.
// Never require a live attachment just to look up an already committed effect.
func (c *P4Coordinator) ReceiptBinding() (hostapi.Scope, string, []string) {
	p := c.env.p4
	return p.scope, p.checkoutDigest, p.required
}

func (f *WorkspaceFacade) CheckP4ReceiptCheckout(ctx context.Context, scope hostapi.Scope, expected string) error {
	h := &callEnv{WorkspaceFacade: f}
	if f == nil || f.closed.Load() || scope.WorkspaceID != f.workspaceID {
		return hostapi.NewError(hostapi.CodeNotFound, "")
	}
	digest, err := h.p4BoundCheckout(ctx, scope, expected)
	if err != nil || digest != expected {
		return hostapi.NewError(hostapi.CodeNotFound, "")
	}
	return nil
}

func (c *P4Coordinator) Intent(raw json.RawMessage) []byte {
	p := c.env.p4
	pre := canonicalIntentPreimage(p.method.Name, raw, p.required)
	return append(pre, []byte("\ncheckout:"+p.checkoutDigest)...)
}

func (c *P4Coordinator) Hold(ctx context.Context) (func(), error) {
	h := c.env
	p := h.p4
	release, err := h.cc.Gate.HoldGeneration(ctx, p.method.Capability, p.generation, p.required...)
	if err != nil {
		return nil, wp8MapHoldError(err)
	}
	if p.scope.WorkspaceID != "" {
		if err := h.recheckP4(ctx); err != nil {
			release()
			return nil, err
		}
	}
	return release, nil
}

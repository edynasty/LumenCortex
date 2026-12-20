package daemon

import (
	"context"
	"encoding/json"

	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
)

func boundGlobalMethod(name string) bool {
	return hostapi.IsV16WP2Method(name) || hostapi.IsV17Skill(name)
}

type p4GlobalKey struct{}

type p4GlobalBinding struct {
	Scope    hostapi.Scope   `json:"scope"`
	Checkout string          `json:"checkout"`
	Required []string        `json:"required"`
	Reply    json.RawMessage `json:"reply,omitempty"`
}

func (b p4GlobalBinding) seal(reply json.RawMessage) string {
	b.Reply = reply
	raw, _ := json.Marshal(b)
	return string(raw)
}

type p4ReceiptDeliveryKey struct{}

// One generation spans database admission and delivery. Keep the first
// hold alive while acquiring the final one: SetGrants advances before drain.
type p4ReceiptDelivery struct {
	client     *AuthenticatedClient
	capability string
	generation uint64
	required   []string
	checkout   func(context.Context) error
	release    func()
}

func (a *p4ReceiptDelivery) hold(ctx context.Context) (func(), error) {
	release, err := a.client.Gate.HoldGeneration(ctx, a.capability, a.generation, a.required...)
	if err != nil {
		return nil, err
	}
	if a.checkout != nil {
		if err := a.checkout(ctx); err != nil {
			release()
			return nil, err
		}
	}
	return release, nil
}

func (a *p4ReceiptDelivery) close() {
	if a.release != nil {
		a.release()
	}
}

func (d *Daemon) holdP4GlobalReceipt(ctx context.Context, client *AuthenticatedClient, rec session.HostCommandReceipt) error {
	m, known := hostapi.LookupMethod(rec.Method)
	if !known || !hostapi.MethodAvailableAt(m, effectiveIPCMinor(ctx)) {
		return hostapi.NewError(hostapi.CodeNotSupported, "")
	}
	a, ok := ctx.Value(p4ReceiptDeliveryKey{}).(*p4ReceiptDelivery)
	if !ok || a.client != client || a.release != nil {
		return hostapi.NewError(hostapi.CodePermissionDenied, "")
	}
	var binding p4GlobalBinding
	if json.Unmarshal([]byte(rec.ResultJSON), &binding) != nil || len(binding.Required) == 0 {
		return hostapi.NewError(hostapi.CodeNotFound, "")
	}
	a.required = append(a.required, m.Capability)
	a.required = append(a.required, binding.Required...)
	if ws := binding.Scope.WorkspaceID; ws != "" {
		a.checkout = func(ctx context.Context) error {
			f, path, err := d.workspaces.ResolveWorkspace(ws)
			if err != nil || !client.WorkspaceAllowed(path, ws) || f.CheckP4ReceiptCheckout(ctx, binding.Scope, binding.Checkout) != nil {
				return hostapi.NewError(hostapi.CodeNotFound, "")
			}
			return nil
		}
	}
	var err error
	a.release, err = a.hold(ctx)
	return err
}

func (s *IPCServer) admitP4Global(ctx context.Context, client *AuthenticatedClient, m hostapi.Method, req hostapi.IPCRequest) (*host.P4Coordinator, error) {
	cc := &host.CallContext{ClientID: client.ClientID, Principal: client.Principal, Gate: client.Gate,
		HostAPIMinor: effectiveIPCMinor(ctx), TransportKind: hostapi.TransportDaemon, CommandMeta: req.Command}
	ws, err := extractWorkspaceID(req.Params)
	if err != nil {
		return nil, err
	}
	var facade *host.WorkspaceFacade
	if ws != "" {
		checker, ok := s.cfg.Workspaces.(interface {
			CheckAttachment(string, string, string) (<-chan struct{}, error)
		})
		if !ok {
			return nil, hostapi.NewError(hostapi.CodeNotFound, "")
		}
		var path string
		facade, path, err = s.cfg.Workspaces.ResolveWorkspace(ws)
		if err != nil || !client.WorkspaceAllowed(path, ws) {
			return nil, hostapi.NewError(hostapi.CodeNotFound, "")
		}
		cc.CheckAttachment = func(id, att string) (<-chan struct{}, error) {
			return checker.CheckAttachment(client.ClientID, id, att)
		}
	}
	return host.AdmitP4Coordinator(ctx, cc, m, req.Params, facade)
}

func holdP4Global(ctx context.Context) (func(), error) {
	a, ok := ctx.Value(p4GlobalKey{}).(*host.P4Coordinator)
	if !ok {
		return nil, hostapi.NewError(hostapi.CodePermissionDenied, "")
	}
	return a.Hold(ctx)
}

func (d *Daemon) runP4Global(ctx context.Context, client *AuthenticatedClient, req hostapi.IPCRequest, fn func(*GlobalEffect) (any, error)) (any, *hostapi.CommandReceipt, error) {
	a, ok := ctx.Value(p4GlobalKey{}).(*host.P4Coordinator)
	if !ok {
		return nil, nil, hostapi.NewError(hostapi.CodePermissionDenied, "")
	}
	if d.globalReceipts == nil || len(d.globalReceipts.hmacKey) == 0 {
		return nil, nil, hostapi.NewError(hostapi.CodeNotSupported, "")
	}
	release, err := a.Hold(ctx)
	if err != nil {
		return nil, nil, err
	}
	release()
	digest := d.globalReceipts.SensitiveIntentDigest(a.Method(), client.ClientID, string(a.Intent(req.Params)))
	return d.RunGlobalDurable(ctx, client, a.Method(), req, digest, fn)
}

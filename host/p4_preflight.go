package host

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"

	"github.com/edynasty/LumenCortex/hostapi"
)

// Host API 1.6 front-door preflight. Exactly like WP8, the daemon validates and authorizes every
// 1.6 method BEFORE any workspace resolution: no workspace probe, no namespace creation and no
// authority acquisition happens for a request that fails here. The captured grant generation and
// exact capability conjunction travel in the typed context; admission compares them and never
// recaptures a changed generation.

type p4PreflightKey struct{}

type p4Preflight struct {
	method     string
	gate       *GrantGate
	generation uint64
	required   []string
}

// PreflightP4 implements the shared method-aware front door for Host API 1.6 over daemon IPC.
// Order: version/kind availability, command-identity shape by kind, strict typed validation of the
// exact request shape, full capability conjunction (fixed + explicit) captured at one grant
// generation. It never resolves a workspace, never creates a command namespace and never blocks.
func PreflightP4(ctx context.Context, minor int, gate *GrantGate, method string, raw json.RawMessage, meta *hostapi.IPCCommandMeta) (context.Context, error) {
	m, known := hostapi.LookupMethod(method)
	if !known || !hostapi.IsV16Method(method) || minor < 6 {
		return ctx, hostapi.NewError(hostapi.CodeNotSupported, "this method requires a negotiated Host API 1.6")
	}
	// Kind shape: queries and streams never carry command identity; commands require it.
	switch m.Kind {
	case hostapi.KindCommand:
		if meta == nil || meta.CommandNamespace == "" || meta.CommandID == "" {
			return ctx, hostapi.NewError(hostapi.CodeInvalidArgument, "commandNamespace and commandId are required")
		}
		// Reject aliases before the legacy receipt stores trim their keys.
		if (hostapi.IsV16WP2Method(method) || hostapi.IsV16WP3Method(method)) && (!hostapi.ValidP4ID(meta.CommandNamespace) || !hostapi.ValidP4ID(meta.CommandID)) {
			return ctx, p3Invalid()
		}
	default:
		if meta != nil {
			return ctx, hostapi.NewError(hostapi.CodeInvalidArgument, "queries and streams do not carry command identity")
		}
	}
	scope, _, err := validateP4Wire(m, raw)
	if err != nil {
		return ctx, err
	}
	required, err := canonicalCommandRequiredCaps(meta)
	if err != nil {
		return ctx, err
	}
	supported := hostapi.SupportedCapabilities()
	for _, name := range required {
		if !slices.Contains(supported, name) || !capabilityAvailableAt(name, minor) || hostapi.IsEmbeddedOnlyCapability(name) {
			return ctx, hostapi.NewError(hostapi.CodeNotSupported, "required capabilities are not supported")
		}
	}
	required = append(required, hostapi.V16RequiredCapabilities(method, scope.SessionID != "", scope.WorkspaceID != "")...)
	slices.Sort(required)
	required = slices.Compact(required)
	required = slices.Clone(required)
	if gate == nil {
		return ctx, hostapi.NewError(hostapi.CodeNotAuthenticated, "")
	}
	generation, err := gate.Capture(m.Capability)
	if err != nil {
		return ctx, err
	}
	if previous, ok := ctx.Value(p4PreflightKey{}).(*p4Preflight); ok &&
		(previous.gate != gate || previous.method != method || previous.generation != generation) {
		return ctx, hostapi.NewError(hostapi.CodePermissionDenied, "authorization changed")
	}
	release, err := gate.HoldGeneration(ctx, m.Capability, generation, required...)
	if err != nil {
		return ctx, wp8MapHoldError(err)
	}
	defer release()
	return context.WithValue(ctx, p4PreflightKey{}, &p4Preflight{
		method: method, gate: gate, generation: generation, required: required,
	}), nil
}

// p4Checkout computes the stable checkout binding every 1.6 admission, effect, return-path and
// receipt decision shares: a SHA-256 over the database incarnation, the canonical workspace root,
// the exact WP8 open-checkout identity (root, owner and checkout resolution) and the session.
// Every absence — unknown, fenced, hidden or borrowed-out session or workspace — maps to the same
// uniform NOT_FOUND, indistinguishable from a missing resource.
func (h *callEnv) p4Checkout(ctx context.Context, scope hostapi.Scope) (string, error) {
	absent := func() (string, error) {
		return "", hostapi.NewError(hostapi.CodeNotFound, "")
	}
	sessionID := scope.SessionID
	if sessionID != "" {
		if err := h.engine.WP8SessionAccess(ctx, sessionID); err != nil {
			return absent()
		}
	}
	co, err := h.engine.WP8OpenCheckout(ctx, sessionID)
	if err != nil {
		return absent()
	}
	identity := co.Identity()
	root := h.WorkspacePath()
	if identity == "" || root == "" {
		return absent()
	}
	sum := sha256.Sum256([]byte(h.engine.StateInfo().DBIncarnation + "\x00" + root + "\x00" + identity + "\x00" + sessionID))
	return hex.EncodeToString(sum[:]), nil
}

// p4EffectBarrier is the shared guard immediately before every irreversible 1.6 effect: it
// revalidates the full admission (attachment, session, trust, checkout, incarnation) and holds
// the exact grant generation and conjunction across the bounded effect, so a concurrent revoke,
// release, rotation or shutdown fence lands before the effect — never silently after it.
func (h *callEnv) p4EffectBarrier(ctx context.Context) (func(), error) {
	if err := h.recheckP4(ctx); err != nil {
		return nil, err
	}
	// Starts respect the quiesce fence at the effect point too, not only at admission: a drain
	// declared mid-call still blocks the irreversible spawn.
	if isQuiesceBlockedMethod(h.p4.method.Name) && h.quiescing.Load() {
		return nil, hostapi.NewError(hostapi.CodeServerDraining, "workspace is quiescing; new top-level work is paused")
	}
	p := h.p4
	unlock, err := h.cc.Gate.HoldGeneration(ctx, p.method.Capability, p.generation, p.required...)
	if err != nil {
		return nil, wp8MapHoldError(err)
	}
	return unlock, nil
}

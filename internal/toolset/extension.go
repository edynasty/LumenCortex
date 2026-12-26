package toolset

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/edynasty/LumenCortex/protocol"
)

const ToolUseExtension = "use_extension"

// Only these pre-dispatch refusals are known to have no effects. Propagate
// cancellation and backend errors unchanged to execution settlement.
var (
	ErrExtensionInactive = errors.New("describe this extension before calling it")
	ErrExtensionDisabled = errors.New("extension is disabled or not authorized")
)

// Only validation before a method calls its controller can prove no effect.
// Direct tools retain their error contract; the gateway settles a refusal.
type methodArgumentError string

func (e methodArgumentError) Error() string { return string(e) }

func rejectedToolCall(reason string) (protocol.ToolResult, error) {
	r, err := jsonResult(map[string]string{"error": reason})
	r.OK, r.Denied = false, true
	return r, err
}

func extensionAccessFailure(domain string, err error) (protocol.ToolResult, error) {
	switch {
	case errors.Is(err, ErrExtensionInactive):
		// Activation is deliberately process-local. Give a resumed session the
		// exact discovery request, never infer authority from old transcripts.
		return rejectedToolCall(fmt.Sprintf(`%s: use_extension({"action":"describe","extension":%q})`, err, domain))
	case errors.Is(err, ErrExtensionDisabled):
		return rejectedToolCall(err.Error())
	}
	return protocol.ToolResult{}, err
}

// ExtensionOptions binds only automatic domains. Access is owned by the host:
// describe activates the bound session and every call checks it again.
type ExtensionOptions struct {
	Notebook    NotebookStore
	Debugger    DebugController
	AdapterIDs  []string
	Access      func(ctx context.Context, extension string, describe bool) error
	Allow, Deny []string
}

type extensionGateway struct {
	methods  *Set
	allowed  []string
	access   func(context.Context, string, bool) error
	adapters []string
}

// BindExtensions keeps the original handlers in a private set. Neither Specs,
// Catalog nor direct Execute can see them, even after a successful describe.
func (s *Set) BindExtensions(opts ExtensionOptions) error {
	if opts.Notebook == nil && opts.Debugger == nil {
		return nil
	}
	if opts.Access == nil {
		return errors.New("extension access controller required")
	}
	if _, ok := s.tools[ToolUseExtension]; ok {
		return fmt.Errorf("duplicate tool %s", ToolUseExtension)
	}
	g := &extensionGateway{
		methods: &Set{policy: s.policy, notebooks: opts.Notebook, tools: make(map[string]tool)},
		access:  opts.Access, adapters: slices.Clone(opts.AdapterIDs),
	}
	var domains, hints []string
	if opts.Notebook != nil {
		g.methods.registerNotebookTools()
		domains = append(domains, "notebook")
		hints = append(hints, "notebook: keep working notes across steps")
	}
	if opts.Debugger != nil {
		if err := g.methods.BindDebugger(opts.Debugger); err != nil {
			return err
		}
		domains = append(domains, "debugger")
		hints = append(hints, "debugger: launch and inspect a program at breakpoints")
	}
	if ExtensionAllowed(ToolUseExtension, opts.Allow, opts.Deny) {
		for name, t := range g.methods.tools {
			if g.methods.policyAllows(t.spec) && ExtensionAllowed(name, opts.Allow, opts.Deny) {
				g.allowed = append(g.allowed, name)
			}
		}
		slices.Sort(g.allowed)
	}
	s.extensions = g
	s.add(protocol.ToolSpec{
		Name: ToolUseExtension, Permission: "read",
		Description: "Describe to activate, then call with the returned method name and params object. " + strings.Join(hints, "; ") + ".",
		Parameters: obj(map[string]any{
			"action":    map[string]any{"type": "string", "enum": []string{"describe", "call"}},
			"extension": map[string]any{"type": "string", "enum": domains},
			"method":    str(),
			"params":    map[string]any{"type": "object"},
		}, "action", "extension"),
	}, g.execute)
	return nil
}

// ExtensionAllowed applies the admission ceiling to a gateway or method name.
func ExtensionAllowed(name string, allow, deny []string) bool {
	return (allow == nil || slices.Contains(allow, name)) && !slices.ContainsFunc(deny, func(n string) bool {
		return strings.TrimSpace(n) == name
	})
}

// ExtensionSpec is for method-level preflight and audit, not authorization.
func (s *Set) ExtensionSpec(name string) (protocol.ToolSpec, bool) {
	if s.extensions == nil {
		return protocol.ToolSpec{}, false
	}
	t, ok := s.extensions.methods.tools[name]
	return t.spec, ok
}

// ExtensionMethods includes only callable names for admission and recovery
// ceilings, never provider schemas. Activation is separate from admission.
func (s *Set) ExtensionMethods() []string {
	if s.extensions == nil {
		return nil
	}
	return slices.Clone(s.extensions.allowed)
}

func extensionMethod(domain, name string) bool {
	// Only canonical method IDs may become hook, audit or lineage identities.
	switch name {
	case "notebook_list", "notebook_read", "notebook_update":
		return domain == "notebook"
	case "debug_start", "debug_attach", "debug_set_breakpoint", "debug_continue", "debug_step",
		"debug_pause", "debug_stack", "debug_variables", "debug_evaluate", "debug_stop":
		return domain == "debugger"
	}
	return false
}

type extensionAllowlistKey struct{}

// WithExtensionAllowlist narrows a dispatch to the current workflow step. It
// cannot widen the run's frozen admission set; nil and empty remain distinct.
func WithExtensionAllowlist(ctx context.Context, allow []string) context.Context {
	if allow == nil {
		return ctx
	}
	return context.WithValue(ctx, extensionAllowlistKey{}, allow)
}

// ResolveExtension shares the exact envelope parser between the agent (hooks,
// lineage and policy) and dispatch. Only a registered method can be executed.
func ResolveExtension(name string, args map[string]any) (string, map[string]any) {
	if name == ToolUseExtension && args["action"] == "call" {
		domain, _ := args["extension"].(string)
		method, _ := args["method"].(string)
		if extensionMethod(domain, method) {
			raw, present := args["params"]
			if !present && len(args) == 3 {
				return method, map[string]any{}
			}
			if params, _ := raw.(map[string]any); params != nil && len(args) == 4 {
				return method, params
			}
		}
	}
	return name, args
}

func (g *extensionGateway) execute(ctx context.Context, args map[string]any, out func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	if err := ctx.Err(); err != nil {
		return protocol.ToolResult{}, err
	}
	domain, _ := args["extension"].(string)
	denied := protocol.ToolResult{Denied: true, Content: `{"error":"extension or method not allowed"}`}
	allow, _ := ctx.Value(extensionAllowlistKey{}).([]string)
	if allow != nil && !slices.Contains(allow, ToolUseExtension) {
		return denied, nil
	}
	if args["action"] == "describe" && len(args) == 2 {
		var specs []protocol.ToolSpec
		for _, name := range g.allowed {
			if extensionMethod(domain, name) && (allow == nil || slices.Contains(allow, name)) {
				specs = append(specs, g.methods.tools[name].spec)
			}
		}
		if len(specs) == 0 {
			return denied, nil
		}
		if err := g.access(ctx, domain, true); err != nil {
			return extensionAccessFailure(domain, err)
		}
		result := map[string]any{"extension": domain, "methods": specs}
		if domain == "debugger" {
			result["adapters"] = g.adapters
		}
		return jsonResult(result)
	}
	method, params := ResolveExtension(ToolUseExtension, args)
	if method == ToolUseExtension {
		return rejectedToolCall("use_extension requires describe with extension only, or call with extension, method and optional params object")
	}
	if !slices.Contains(g.allowed, method) || (allow != nil && !slices.Contains(allow, method)) {
		return denied, nil
	}
	if err := ValidateToolArgs(g.methods.tools[method].spec, params); err != nil {
		return rejectedToolCall(err.Error())
	}
	if err := g.access(ctx, domain, false); err != nil {
		return extensionAccessFailure(domain, err)
	}
	result, err := g.methods.Execute(ctx, method, params, out)
	if invalid, ok := err.(methodArgumentError); ok {
		return rejectedToolCall(invalid.Error())
	}
	return result, err
}

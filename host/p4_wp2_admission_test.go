package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/runtime"
)

// This is a client-side list of required grants, independent of the server's
// conjunction builder. Each body must be accepted before any denial counts.
func TestP4WP2Admission(t *testing.T) {
	const (
		ws      = `"scope":{"workspaceId":"ws"},"attachmentId":"att"`
		session = `"scope":{"workspaceId":"ws","sessionId":"s"},"attachmentId":"att"`
		target  = session + `,"target":{"serverInstanceId":"srv","debugId":"d","controlEpoch":"1"}`
		plugin  = ws + `,"pluginId":"p","pluginInstanceGeneration":"1","contributionId":"c","actionId":"a"`
	)
	type row struct {
		method, fields string
		caps           []string
	}
	dap := []string{hostapi.CapDebugDAP}
	control := []string{hostapi.CapDebugDAPControl, hostapi.CapDebugDAP}
	admin := []string{hostapi.CapDebugDAPAdmin, hostapi.CapDebugDAP}
	agent := []string{hostapi.CapAgentDebugRead}
	config := []string{hostapi.CapConfigMCPWrite, hostapi.CapConfiguration}
	live := []string{hostapi.CapMCPLiveManage, hostapi.CapMCPLiveRead}
	read := []string{hostapi.CapSessionImportRead}
	rows := []row{
		{hostapi.MethodDebugDAPHost, "", dap},
		{hostapi.MethodDebugDAPDiscoverySet, `"discover":false,"expectedRevision":""`, admin},
		{hostapi.MethodDebugDAPGrantSet, session + `,"enabled":true,"allowAttach":false,"allowEvaluate":false`, admin},
		{hostapi.MethodDebugDAPState, session, dap},
		{hostapi.MethodDebugDAPStart, session + `,"program":"bin/myprog","adapterId":"fake"`, append(slices.Clone(control), hostapi.CapFilesRead)},
		{hostapi.MethodDebugDAPControlAndWait, target + `,"action":"configure"`, control},
		{hostapi.MethodDebugDAPStop, target + `,"terminateDebuggee":false`, control},
		{hostapi.MethodDebugDAPTakeover, target + `,"owner":"human"`, control},
		{hostapi.MethodDebugDAPSetBreakpoints, target + `,"path":"main.go","breakpoints":[]`, append(slices.Clone(control), hostapi.CapFilesRead)},
		{hostapi.MethodDebugDAPSetExceptionBreakpoints, target + `,"filters":[]`, control},
		{hostapi.MethodDebugDAPInspect, target + `,"stopEpoch":"1","kind":"threads"`, dap},
		{hostapi.MethodDebugDAPEvaluate, target + `,"stopEpoch":"1","frameId":1,"expression":"x","sideEffects":false`, []string{hostapi.CapDebugDAPEvaluate, hostapi.CapDebugDAPControl, hostapi.CapDebugDAP}},
		{hostapi.MethodDebugDAPOutput, target + `,"offset":"0"`, dap},
		{hostapi.MethodDebugAgentStart, session + `,"intent":{"mode":"interactive","input":"start"},"debug":{"pauseOnStart":true}`, []string{hostapi.CapAgentDebugStart, hostapi.CapAgentDebugRead, hostapi.CapExecutionIntent}},
		{hostapi.MethodDebugAgentSnapshot, session, agent},
		{hostapi.MethodDebugAgentControl, session + `,"runId":"r","revision":"1","action":"pause"`, []string{hostapi.CapAgentDebugControl, hostapi.CapAgentDebugRead}},
		{hostapi.MethodDebugAgentWatch, session, agent},
		{hostapi.MethodPluginsRuntimeStatus, ws, []string{hostapi.CapPluginsManage, hostapi.CapPluginsCatalog}},
		{hostapi.MethodPluginsDeclarativeCatalog, ws, []string{hostapi.CapPluginsDeclarative, hostapi.CapPluginsCatalog}},
		{hostapi.MethodPluginsDeclarativeData, plugin, []string{hostapi.CapPluginsDeclarative}},
		{hostapi.MethodPluginsDeclarativeAction, plugin, []string{hostapi.CapPluginsDeclarative, hostapi.CapPluginsManage}},
		{hostapi.MethodMCPConfigScopeGet, `"scopeKind":"global"`, []string{hostapi.CapConfiguration}},
		{hostapi.MethodMCPConfigRecordUpsert, `"scopeKind":"global","expectedDigest":"","record":{"serverId":"m"}`, config},
		{hostapi.MethodMCPConfigRecordDelete, `"scopeKind":"global","expectedDigest":"","serverId":"m"`, config},
		{hostapi.MethodMCPLiveStatuses, ws, []string{hostapi.CapMCPLiveRead}},
		{hostapi.MethodMCPLiveTools, session, []string{hostapi.CapMCPLiveRead}},
		{hostapi.MethodMCPLiveRefreshTools, session + `,"serverId":"m"`, live},
		{hostapi.MethodMCPLiveStart, ws + `,"serverId":"m"`, live},
		{hostapi.MethodMCPLiveStop, session + `,"serverId":"m"`, live},
		{hostapi.MethodSessionImportSources, ws, read},
		{hostapi.MethodSessionImportList, ws + `,"source":"s"`, read},
		{hostapi.MethodSessionImportPreview, ws + `,"source":"s","entryId":"e"`, read},
		{hostapi.MethodSessionImportCommit, ws + `,"source":"s","entryId":"e"`, []string{hostapi.CapSessionImportWrite, hostapi.CapSessionImportRead, hostapi.CapSessionsWrite}},
	}
	ctx := context.Background()
	f := newP4Fixture(t, true)
	seen := map[string]bool{}
	for _, r := range rows {
		seen[r.method] = true
		t.Run(r.method, func(t *testing.T) {
			m, ok := hostapi.LookupMethod(r.method)
			if !ok {
				t.Fatal("absent from catalog")
			}
			raw := json.RawMessage("{" + r.fields + "}")
			var envelope struct {
				Scope hostapi.Scope `json:"scope"`
			}
			if err := json.Unmarshal(raw, &envelope); err != nil {
				t.Fatal(err)
			}
			caps := append(slices.Clone(r.caps), hostapi.CapDaemonDetach)
			if envelope.Scope.WorkspaceID != "" {
				caps = append(caps, hostapi.CapWorkspace)
			}
			if envelope.Scope.SessionID != "" {
				caps = append(caps, hostapi.CapSessionsRead)
			}
			command := &hostapi.IPCCommandMeta{CommandNamespace: "ns", CommandID: "cmd"}
			var meta *hostapi.IPCCommandMeta
			if m.Kind == hostapi.KindCommand {
				caps = append(caps, hostapi.CapReceiptsDurable, hostapi.CapExecutionRead)
				meta = command
			}
			gate := NewGrantGate(caps, nil)
			pre, err := PreflightP4(ctx, 6, gate, r.method, raw, meta)
			if err != nil {
				t.Fatalf("positive baseline: %v", err)
			}
			for i, name := range caps {
				g := NewGrantGate(slices.Delete(slices.Clone(caps), i, i+1), nil)
				if _, err := PreflightP4(ctx, 6, g, r.method, raw, meta); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
					t.Errorf("omitted grant %s: %v", name, err)
				}
			}
			if _, err := PreflightP4(ctx, 5, gate, r.method, raw, meta); hostapi.CodeOf(err) != hostapi.CodeNotSupported {
				t.Errorf("minor: %v", err)
			}
			gate.SetGrants([]string{})
			gate.SetGrants(caps)
			if _, err := PreflightP4(pre, 6, gate, r.method, raw, meta); hostapi.CodeOf(err) != hostapi.CodePermissionDenied {
				t.Errorf("reacquired revoked generation: %v", err)
			}
			wrong := command
			if meta != nil {
				wrong = nil
			}
			if _, err := PreflightP4(ctx, 6, gate, r.method, raw, wrong); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
				t.Errorf("accepted wrong command shape: %v", err)
			}
			prefix := `"unsupportedConstraint":true`
			if r.fields != "" {
				prefix += ","
			}
			if _, err := PreflightP4(ctx, 6, NewGrantGate([]string{}, nil), r.method, json.RawMessage("{"+prefix+r.fields+"}"), meta); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
				t.Errorf("decoder must precede grants: %v", err)
			}
			cc := f.cc("")
			cc.TransportKind = hostapi.TransportEmbedded
			cc.CommandMeta = meta
			if m.Kind == hostapi.KindStream {
				_, err = f.facade.OpenStream(ctx, cc, r.method, raw)
			} else {
				_, err = f.facade.Call(ctx, cc, r.method, raw)
			}
			if hostapi.CodeOf(err) != hostapi.CodeNotSupported {
				t.Errorf("embedded accepted daemon-only method: %v", err)
			}
		})
	}
	if len(seen) != 33 {
		t.Fatalf("only %d distinct methods exercised", len(seen))
	}
	for _, name := range embeddedGrants(nil) {
		if hostapi.IsV16ExplicitCapability(name) || hostapi.IsV15AddedCapability(name) || name == hostapi.CapRecoveryChild {
			t.Errorf("implicit grant %s", name)
		}
	}
}

func TestP4WP2AdmissionCommandIdentity(t *testing.T) {
	ctx := context.Background()
	m := hostapi.MethodDebugDAPDiscoverySet
	raw := json.RawMessage(`{"discover":true,"expectedRevision":""}`)
	gate := NewGrantGate(hostapi.V16RequiredCapabilities(m, false, false), nil)
	check := func(ns, id string, want hostapi.Code, extra ...string) {
		t.Helper()
		meta := &hostapi.IPCCommandMeta{CommandNamespace: ns, CommandID: id, RequiredCapabilities: extra}
		_, err := PreflightP4(ctx, 6, gate, m, raw, meta)
		if want == "" && err != nil || want != "" && hostapi.CodeOf(err) != want {
			t.Errorf("identity %q/%q capabilities %q: want %s, got %v", ns, id, extra, want, err)
		}
	}
	check("ns", "id", "", hostapi.CapDebugDAP, hostapi.CapDebugDAP)
	for _, invalid := range []string{"", " id", "id ", "id\x00", strings.Repeat("a", 129)} {
		check("ns", invalid, hostapi.CodeInvalidArgument)
		check(invalid, "id", hostapi.CodeInvalidArgument)
	}
	check("ns", "id", hostapi.CodePermissionDenied, hostapi.CapSessionsWrite)
	check("ns", "id", hostapi.CodeInvalidArgument, " "+hostapi.CapDebugDAP)
	check("ns", "id", hostapi.CodeNotSupported, "future.unknown.v1")
}

// Exercise the real observation registry and delivery barrier with a
// deterministic source. No run or adapter needs to produce another event
// after the client loses the right to receive a frame.
func TestP4WP2AdmissionDelivery(t *testing.T) {
	for _, method := range []string{hostapi.MethodDebugDAPOutput, hostapi.MethodDebugAgentWatch} {
		t.Run(method, func(t *testing.T) {
			f := newP4Fixture(t, true)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			s, err := f.engine.NewSession(ctx, runtime.SessionOptions{Goal: "observe"})
			if err != nil {
				t.Fatal(err)
			}
			scope := f.scope()
			scope.SessionID = s.ID
			m, _ := hostapi.LookupMethod(method)
			cc := f.cc("")
			// Admission is covered by the 33 typed requests. Pin the same
			// checkout here without needing a real debuggee to time a revoke.
			h := &callEnv{WorkspaceFacade: f.facade, cc: cc}
			co, err := h.p4Checkout(ctx, scope)
			if err != nil {
				t.Fatal(err)
			}
			for _, cut := range []string{"grant", "attachment"} {
				h.p4 = &p4Call{method: m, scope: scope, sessionID: s.ID, generation: f.gate.Generation(),
					required: hostapi.V16RequiredCapabilities(method, true), trusted: true, requiresTrust: true,
					attachment: f.attachment, release: f.releaseCh, checkoutDigest: co, incarnation: f.engine.StateInfo().DBIncarnation}
				sub, stop := context.WithCancel(ctx)
				stream := &p4DebugStream{env: h, ctx: sub, cancel: stop, next: func(context.Context) (any, bool, error) {
					return struct {
						Kind string `json:"kind"`
					}{"open"}, false, nil
				}}
				if _, err := stream.Recv(ctx); err != nil {
					stop()
					t.Fatalf("positive %s: %v", cut, err)
				}
				if cut == "grant" {
					f.gate.SetGrants([]string{m.Capability})
				} else {
					close(f.releaseCh)
				}
				if release, err := stream.HoldDelivery(ctx); err == nil {
					release()
					t.Errorf("%s: authorized buffered delivery", cut)
				}
				stop()
				f.gate.SetGrants(hostapi.SupportedCapabilities())
			}
		})
	}
}

// These methods all use the same durable wrapper. Even when a domain
// handler would accept the operation, lack of a digest must stop it before
// reservation. Agent starts use the separate execution admission path.
func TestP4WP2CrashReceiptHMAC(t *testing.T) {
	f := newP4Fixture(t, true)
	ctx := context.Background()
	for _, method := range []string{
		hostapi.MethodDebugDAPStart, hostapi.MethodDebugDAPSetBreakpoints, hostapi.MethodDebugDAPEvaluate,
		hostapi.MethodDebugAgentControl, hostapi.MethodPluginsDeclarativeAction, hostapi.MethodSessionImportCommit,
		hostapi.MethodDebugAgentStart,
	} {
		t.Run(method, func(t *testing.T) {
			m, _ := hostapi.LookupMethod(method)
			cc := f.cc("digest-" + method)
			generation := f.gate.Generation()
			caps := hostapi.V16RequiredCapabilities(method, false)
			h := &callEnv{WorkspaceFacade: f.facade, cc: cc, p4: &p4Call{method: m, generation: generation, required: caps}}
			entered := false
			handler := func(context.Context, *callEnv, json.RawMessage) (any, error) {
				entered = true
				return nil, p3Invalid()
			}
			for _, empty := range []bool{false, true} {
				cc.SensitiveDigest = nil
				if empty {
					cc.SensitiveDigest = func(string, []byte) string { return "" }
				}
				var err error
				if method == hostapi.MethodDebugAgentStart {
					_, err = startHostIntent(ctx, h, hostapi.StartIntentRequest{Mode: hostapi.ModeInteractive}, &runtime.AgentDebugOptions{}, json.RawMessage(`{}`))
				} else {
					err = f.facade.callDurableWorkspaceMutation(ctx, h, m, json.RawMessage(`{}`), handler, generation, caps, nil)
				}
				if hostapi.CodeOf(err) != hostapi.CodeNotSupported || entered {
					t.Fatalf("unavailable digest (empty=%v): entered=%v %v", empty, entered, err)
				}
			}
		})
	}
}

func TestP4WP2AdmissionCursor(t *testing.T) {
	f := newP4Fixture(t, true)
	m, _ := hostapi.LookupMethod(hostapi.MethodPluginsDeclarativeData)
	h := &callEnv{WorkspaceFacade: f.facade, cc: f.cc(""), p4: &p4Call{method: m, checkoutDigest: "co", incarnation: "db"}}
	scope := func() string { return p4PageScope(h, "p", "contribution", "action") }
	token := p4PageCursor(h, scope(), "v1", 7)
	if n, err := p4PageIndex(h, token, scope(), "v1"); err != nil || n != 7 {
		t.Fatalf("page=%d: %v", n, err)
	}
	for _, field := range []*string{&h.cc.ClientID, &h.cc.Principal.Name, &h.p4.method.Name, &h.p4.sessionID, &h.p4.incarnation, &h.p4.checkoutDigest} {
		want := hostapi.CodeCursorScopeMismatch
		if field == &h.p4.incarnation || field == &h.p4.checkoutDigest {
			want = hostapi.CodeCursorExpired
		}
		old := *field
		*field += "other"
		_, err := p4PageIndex(h, token, scope(), "v1")
		*field = old
		if hostapi.CodeOf(err) != want {
			t.Fatalf("cursor expected %s: %v", want, err)
		}
	}
	if _, err := p4PageIndex(h, token, scope(), "v2"); hostapi.CodeOf(err) != hostapi.CodeCursorExpired {
		t.Fatalf("moved generation: %v", err)
	}
	if _, err := p4PageIndex(h, token, p4PageScope(h, "p", "contribution", "different"), "v1"); hostapi.CodeOf(err) != hostapi.CodeCursorScopeMismatch {
		t.Fatalf("different target: %v", err)
	}
}

func TestP4WP2AdmissionEffectAndReturn(t *testing.T) {
	for _, stage := range []string{"before-effect", "before-return", "attachment", "encode"} {
		t.Run(stage, func(t *testing.T) {
			ctx := context.Background()
			f := newP4FixtureOptions(t, true, func(opts *runtime.Options) { opts.Debug = &runtime.DebugOptions{} })
			s, err := f.engine.NewSession(ctx, runtime.SessionOptions{Goal: "grant fixture"})
			if err != nil {
				t.Fatal(err)
			}
			scope := f.scope()
			scope.SessionID = s.ID
			cc := f.cc("change-grant")
			method := hostapi.MethodDebugDAPGrantSet
			req := p4MustJSON(t, hostapi.DebugDAPGrantSetRequest{Scope: scope, AttachmentID: f.attachment, Enabled: true})
			injected := false
			if stage == "before-effect" {
				check := cc.CheckAttachment
				cc.CheckAttachment = func(ws, att string) (<-chan struct{}, error) {
					ch, err := check(ws, att)
					// Admission has completed; a reserved receipt proves this
					// is an effect recheck, not the earlier workspace probe.
					if !injected {
						row, readErr := f.engine.GetHostReceipt(ctx, f.ns, "change-grant", cc.ClientID, scope.WorkspaceID)
						if readErr == nil && row.Phase == session.HostReceiptReserved {
							injected = true
							f.gate.SetGrants([]string{hostapi.CapDebugDAPAdmin})
						}
					}
					return ch, err
				}
			} else {
				f.facade.testEncodeHook = func(name string, _ any) error {
					if name != method {
						return nil
					}
					injected = true
					switch stage {
					case "attachment":
						close(f.releaseCh)
					case "encode":
						return errors.New("synthetic encoding failure")
					default:
						f.gate.SetGrants([]string{hostapi.CapDebugDAPAdmin})
					}
					return nil
				}
			}
			delivered := false
			err = f.facade.CallWithReceiptWriter(ctx, cc, method, req, func(json.RawMessage, *hostapi.CommandReceipt) error {
				delivered = true
				return nil
			})
			want := hostapi.CodePermissionDenied
			if stage == "attachment" {
				want = hostapi.CodeNotFound
			} else if stage == "encode" {
				want = hostapi.CodeOutcomeUnknown
			}
			if !injected || delivered || hostapi.CodeOf(err) != want {
				t.Fatalf("injected=%v delivered=%v: want %s, got %v", injected, delivered, want, err)
			}
			actual, err := f.engine.DebugGrant(ctx, s.ID)
			if err != nil || actual.Enabled != (stage != "before-effect") {
				t.Fatalf("unexpected effective grant: %+v %v", actual, err)
			}
			if stage == "encode" {
				r, err := f.engine.GetHostReceipt(ctx, f.ns, "change-grant", cc.ClientID, scope.WorkspaceID)
				if err != nil || r.Phase != session.HostReceiptSettled || r.Disposition != session.HostDispositionOutcomeUnknown {
					t.Fatalf("committed effect not recorded as unknown: phase=%s disposition=%s %v", r.Phase, r.Disposition, err)
				}
				f.facade.testEncodeHook = nil
				if _, err := f.facade.Call(ctx, cc, method, req); hostapi.CodeOf(err) != hostapi.CodeOutcomeUnknown {
					t.Fatalf("retry lost unknown disposition: %v", err)
				}
			}
		})
	}
}

func TestP4WP2R2StaticAdmission(t *testing.T) {
	for _, name := range []string{"visible-file", "missing-session", "missing-resource", "untrusted"} {
		t.Run(name, func(t *testing.T) {
			f := newP4Fixture(t, name != "untrusted")
			other, err := f.engine.NewSession(context.Background(), runtime.SessionOptions{Goal: "preflight"})
			if err != nil {
				t.Fatal(err)
			}
			s := f.scope()
			s.SessionID = other.ID
			if name == "missing-session" {
				s.SessionID = "missing"
			}
			path := "main.go"
			if name == "missing-resource" {
				path = "missing.go"
			}
			if v, err := f.facade.workspaceView(); err != nil || v.Trusted != (name != "untrusted") {
				t.Fatal("incorrect trust fixture")
			}
			checkP4WP2R2Static(t, f, s, hostapi.DebugDAPRef{DebugID: "missing", ServerInstanceID: f.serverInstance, ControlEpoch: "1"}, path)
		})
	}
}

// checkP4WP2R2Static exercises every static admission rule against one fixture: each malformed
// body must fail with INVALID_ARGUMENT before grant, resource or trust resolution, reserve no
// continuity slot, and write no SQLite receipt.
func checkP4WP2R2Static(t *testing.T, f *p4Fixture, s hostapi.Scope, ref hostapi.DebugDAPRef, path string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	args := make([]string, 129)
	points := make([]hostapi.DebugDAPBreakpointSpec, 129)
	for i := range points {
		points[i].Line = i + 1
	}
	filters := make([]string, 17)
	for i := range filters {
		filters[i] = "caught"
	}
	seq := 0
	check := func(method string, body any) {
		t.Helper()
		seq++
		cmd := fmt.Sprintf("bad-%d", seq)
		if method == hostapi.MethodDebugDAPInspect {
			cmd = ""
		}
		raw := p4MustJSON(t, body)
		cc := f.cc(cmd)
		if _, err := PreflightP4(ctx, 6, NewGrantGate([]string{}, nil), method, raw, cc.CommandMeta); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
			t.Errorf("%s #%d empty grants: %s", method, seq, hostapi.CodeOf(err))
		}
		before := *f.continuity.ns[f.ns]
		if _, err := f.facade.Call(ctx, cc, method, raw); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
			t.Errorf("%s #%d resource-dependent code: %s", method, seq, hostapi.CodeOf(err))
		}
		if *f.continuity.ns[f.ns] != before {
			t.Errorf("%s #%d reserved a slot", method, seq)
		}
		if cmd != "" {
			_, err := f.engine.GetHostReceipt(ctx, f.ns, cmd, cc.ClientID, s.WorkspaceID)
			if !errors.Is(err, session.ErrHostReceiptNotFound) && !errors.Is(err, session.ErrHostNamespaceUnknown) {
				t.Errorf("%s #%d unexpected receipt: %v", method, seq, err)
			}
		}
	}
	for _, a := range [][]string{args, {strings.Repeat("a", 8193)}, {"a\x00"}} {
		check(hostapi.MethodDebugDAPStart, hostapi.DebugDAPStartRequest{
			Scope: s, AttachmentID: f.attachment, Program: path, AdapterID: "fake", Args: a,
		})
	}
	breakpointSets := [][]hostapi.DebugDAPBreakpointSpec{
		points,
		{{Line: 1, Condition: strings.Repeat("c", 1025)}},
		{{Line: 1, HitCondition: strings.Repeat("h", 65)}},
		{{Line: 1, Condition: "a\x00"}},
		{{Line: 1, HitCondition: "a\x00"}},
	}
	for _, b := range breakpointSets {
		check(hostapi.MethodDebugDAPSetBreakpoints, hostapi.DebugDAPSetBreakpointsRequest{
			Scope: s, AttachmentID: f.attachment, Target: ref, Path: path, Breakpoints: b,
		})
	}
	check(hostapi.MethodDebugDAPSetExceptionBreakpoints, hostapi.DebugDAPSetExceptionBreakpointsRequest{
		Scope: s, AttachmentID: f.attachment, Target: ref, Filters: filters,
	})
	for _, kind := range []string{"threads", "scopes", "variables", "stackTrace"} {
		check(hostapi.MethodDebugDAPInspect, hostapi.DebugDAPInspectRequest{
			Scope: s, AttachmentID: f.attachment, Target: ref, StopEpoch: "1", Kind: kind, Reference: 1, Count: 101,
		})
	}
	check(hostapi.MethodDebugDAPEvaluate, hostapi.DebugDAPEvaluateRequest{
		Scope: s, AttachmentID: f.attachment, Target: ref, StopEpoch: "1", FrameID: 1, Expression: strings.Repeat("x", 1025),
	})
	start := hostapi.DebugAgentStartRequest{
		Scope:        s,
		AttachmentID: f.attachment,
		Intent:       hostapi.AgentDebugStartIntent{Mode: hostapi.ModeInteractive, Input: "test"},
		Debug:        hostapi.AgentDebugStartOptions{PauseOnStart: true},
	}
	for _, id := range []string{"", strings.Repeat("a", hostapi.MaxIntentToolIDBytes+1), "a b", "a\tb", "a\nb", "a\rb", "a\x00b"} {
		start.Intent.DeniedToolIDs = []string{id}
		check(hostapi.MethodDebugAgentStart, start)
	}
	start.Intent.DeniedToolIDs = nil
	n, high := -1, hostapi.MaxIntentCount+1
	tokens, cost := int64(hostapi.MaxIntentTokenBudget+1), int64(hostapi.MaxIntentCostMicrosUSD+1)
	limitSets := []hostapi.ExecutionLimits{
		{MaxSteps: &n}, {MaxTokens: &high}, {MaxToolCalls: &high}, {MaxToolCallsPerStep: &high},
		{MaxModelRequests: &high}, {TokenBudget: &tokens}, {CostLimit: &cost},
	}
	for _, l := range limitSets {
		start.Intent.Limits = &l
		check(hostapi.MethodDebugAgentStart, start)
	}
}

func TestP4WP2R2ActionText(t *testing.T) {
	raw := json.RawMessage(`{"scope":{"workspaceId":"ws"},"attachmentId":"att","pluginId":"p","pluginInstanceGeneration":"1","contributionId":"c","actionId":"a","params":{"arg":"<markup>"}}`)
	_, err := PreflightP4(context.Background(), 6, NewGrantGate([]string{}, nil), hostapi.MethodPluginsDeclarativeAction, raw, &hostapi.IPCCommandMeta{CommandNamespace: "n", CommandID: "cmd"})
	if hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
		t.Errorf("static action text: %v", err)
	}
}

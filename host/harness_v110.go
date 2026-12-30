package host

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

// A field added to an existing request is a constraint even when empty. Check
// presence after strict decoding, including escaped JSON member names.
func rejectLegacyHarnessFields(minor int, raw json.RawMessage, id string) error {
	if minor >= 10 {
		if id != "" && id != "lcx" {
			return hostapi.CheckExternalHarnessID(id, minor)
		}
		return nil
	}
	var fields struct {
		Harness  json.RawMessage `json:"harness"`
		Settings json.RawMessage `json:"harnessSettings"`
		Paths    json.RawMessage `json:"harnessPaths"`
	}
	if json.Unmarshal(raw, &fields) != nil || fields.Harness != nil || fields.Settings != nil || fields.Paths != nil {
		return hostapi.NewError(hostapi.CodeNotSupported, "harness fields require Host API 1.10")
	}
	return nil
}

func externalHarness(name string) bool { return config.ValidExternalHarnessID(name) }

// Never omit a new executor ID and let a legacy caller mistake it for lcx.
func legacyExecutor(id string) bool { return id == "" || id == "lcx" || id == "omp" || id == "agy" }

func (h *callEnv) executionAccess(ctx context.Context, sid string) error {
	if err := h.engine.HostSessionAccess(ctx, sid); err != nil {
		return err
	}
	return h.executorAccess(ctx, sid, h.cc.HostAPIMinor)
}

func (f *WorkspaceFacade) executorAccess(ctx context.Context, sid string, minor int) error {
	if minor < 12 {
		id, err := f.engine.SessionHarness(ctx, sid)
		if err != nil {
			return err
		}
		if !legacyExecutor(id) {
			return hostapi.NewError(hostapi.CodeNotSupported, "session requires Host API 1.12")
		}
	}
	return nil
}

func validHarnessSettings(settings []hostapi.HarnessSetting) bool {
	if len(settings) > 128 {
		return false
	}
	seen := make(map[string]bool, len(settings))
	for _, s := range settings {
		if s.ID == "" || len(s.ID) > 4096 || s.Value == "" || len(s.Value) > 4096 || strings.ContainsRune(s.ID, 0) || strings.ContainsRune(s.Value, 0) || seen[s.ID] {
			return false
		}
		seen[s.ID] = true
	}
	return true
}

func harnessSettings(settings []hostapi.HarnessSetting) []runtime.HarnessSetting {
	if len(settings) == 0 {
		return nil
	}
	out := make([]runtime.HarnessSetting, len(settings))
	for i, s := range settings {
		out[i] = runtime.HarnessSetting{ID: s.ID, Value: s.Value}
	}
	return out
}

type harnessAdmission struct {
	scope    hostapi.Scope
	refresh  string
	probe    *hostapi.ProbeHarnessRequest
	decision *hostapi.AnswerHarnessPermissionRequest
}

func decodeHarness(minor int, method string, raw json.RawMessage, meta *hostapi.IPCCommandMeta) (*harnessAdmission, error) {
	var a harnessAdmission
	switch method {
	case hostapi.MethodListHarnesses:
		var r hostapi.ListHarnessesRequest
		if err := decode(raw, &r); err != nil {
			return nil, err
		}
		if r.Scope.SessionID != "" {
			return nil, p3Invalid()
		}
		a.scope = r.Scope
	case hostapi.MethodHarnessCatalog:
		var r hostapi.HarnessCatalogRequest
		if err := decode(raw, &r); err != nil {
			return nil, err
		}
		if err := r.Validate(); err != nil {
			return nil, err
		}
		a.scope, a.refresh = r.Scope, r.Refresh
	case hostapi.MethodProbeHarness:
		var r hostapi.ProbeHarnessRequest
		if err := decode(raw, &r); err != nil {
			return nil, err
		}
		if err := hostapi.CheckExternalHarnessID(r.Harness, minor); err != nil {
			return nil, err
		}
		if !validHarnessSettings(r.Settings) {
			return nil, p3Invalid()
		}
		a.scope, a.probe = r.Scope, &r
	case hostapi.MethodHarnessState:
		var r hostapi.HarnessStateRequest
		if err := decode(raw, &r); err != nil {
			return nil, err
		}
		a.scope = r.Scope
	case hostapi.MethodAnswerHarnessPermission:
		var r hostapi.AnswerHarnessPermissionRequest
		if err := decode(raw, &r); err != nil {
			return nil, err
		}
		if meta == nil || !hostapi.ValidP4ID(meta.CommandNamespace) || meta.CommandID != r.PermissionID || !hostapi.ValidP4ID(r.RunID) || !hostapi.ValidP4ID(r.PermissionID) || len(r.OptionID) > 4096 || strings.ContainsRune(r.OptionID, 0) {
			return nil, p3Invalid()
		}
		a.scope, a.decision = r.Scope, &r
	default:
		return nil, p3Invalid()
	}
	if !hostapi.ValidP4ID(a.scope.WorkspaceID) || (a.scope.SessionID != "" || method == hostapi.MethodHarnessState || a.decision != nil) && !p3ID.MatchString(a.scope.SessionID) {
		return nil, p3Invalid()
	}
	return &a, nil
}

func handleExternalHarness(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	pf := ctx.Value(p4PreflightKey{}).(*p4Preflight)
	a := pf.harness
	if err := h.scope(a.scope, pf.method == hostapi.MethodHarnessState || a.decision != nil); err != nil {
		return nil, err
	}
	if pf.method == hostapi.MethodListHarnesses {
		entries, err := h.engine.HarnessRegistry(ctx)
		if err != nil {
			return nil, err
		}
		result := hostapi.ListHarnessesResponse{Harnesses: make([]hostapi.HarnessDescriptor, len(entries))}
		for i, e := range entries {
			result.Harnesses[i] = hostapi.HarnessDescriptor{ID: e.ID, Label: e.Label, LoginCommand: e.LoginCommand}
		}
		return result, nil
	}
	sid := a.scope.SessionID
	if sid != "" && h.engine.WP8SessionAccess(ctx, sid) != nil {
		return nil, p3Hidden()
	}
	if a.probe != nil || a.refresh != "" || a.decision != nil {
		// Hold the exact grant generation across every launch and live reply.
		// Engine bounds discovery and owns children until they have been reaped.
		release, err := h.holdGrantGeneration(ctx, hostapi.CapExternalHarness, pf.generation, pf.required...)
		if err != nil {
			return nil, err
		}
		defer release()
	}
	if pf.method == hostapi.MethodHarnessCatalog {
		entries, err := h.engine.HarnessCatalog(ctx, a.refresh)
		if err != nil {
			return nil, err
		}
		out := hostapi.HarnessCatalogResponse{Entries: make([]hostapi.HarnessCatalogEntry, len(entries))}
		for i, entry := range entries {
			out.Entries[i] = hostapi.HarnessCatalogEntry{
				Harness: entry.Harness, Label: entry.Label, Status: entry.Status,
				Version: entry.Version, UpdatedAt: entry.UpdatedAt, ConfigOptions: publicHarnessOptions(entry.ConfigOptions),
			}
		}
		return out, nil
	}
	var view runtime.HarnessView
	var err error
	switch {
	case a.probe != nil:
		view, err = h.engine.ProbeHarness(ctx, sid, a.probe.Harness, harnessSettings(a.probe.Settings))
	case a.decision != nil:
		r := a.decision
		if h.cc.HostAPIMinor < 12 {
			// The callback ID is bound to immutable options. A client cannot
			// guess a hidden persistent choice or cancel an invisible session.
			live, err := h.engine.HarnessState(ctx, sid)
			if err != nil {
				return nil, err
			}
			if err := legacyDecision(live, r); err != nil {
				return nil, err
			}
		}
		view, err = h.engine.AnswerHarnessPermission(ctx, sid, r.RunID, r.PermissionID, r.OptionID)
	default:
		view, err = h.engine.HarnessState(ctx, sid)
	}
	if err != nil {
		return nil, err
	}
	return publicHarnessView(view), nil
}

func legacyDecision(live runtime.HarnessView, r *hostapi.AnswerHarnessPermissionRequest) error {
	if !legacyExecutor(live.Harness) {
		return hostapi.NewError(hostapi.CodeNotSupported, "session requires Host API 1.12")
	}
	p := live.Permission
	if p == nil || live.RunID != r.RunID || p.ID != r.PermissionID {
		return hostapi.NewError(hostapi.CodeStaleEpoch, "")
	}
	if r.OptionID == "" {
		return nil
	}
	for _, choice := range p.Options {
		if choice.OptionID == r.OptionID && oneShot(choice.Kind) {
			return nil
		}
	}
	return hostapi.NewError(hostapi.CodePreconditionFailed, "")
}

func oneShot(kind string) bool { return kind == "allow_once" || kind == "reject_once" }

func publicHarnessView(v runtime.HarnessView) hostapi.HarnessView {
	out := hostapi.HarnessView{Harness: v.Harness, Status: v.Status, Version: v.Version, RunID: v.RunID}
	if len(v.Settings) != 0 {
		out.Settings = make([]hostapi.HarnessSetting, len(v.Settings))
		for i, s := range v.Settings {
			out.Settings[i] = hostapi.HarnessSetting{ID: s.ID, Value: s.Value}
		}
	}
	if v.Status == "running" {
		out.Text, out.Thought = v.Text, v.Thought
		if p := v.Permission; p != nil {
			out.Permission = &hostapi.HarnessPermission{ID: p.ID, Title: p.Title, Options: make([]hostapi.HarnessPermissionOption, 0, len(p.Options))}
			for _, o := range p.Options {
				if oneShot(o.Kind) || o.Kind == "allow_always" || o.Kind == "reject_always" {
					out.Permission.Options = append(out.Permission.Options, hostapi.HarnessPermissionOption{OptionID: o.OptionID, Name: o.Name, Kind: o.Kind})
				}
			}
		}
	}
	out.ConfigOptions = publicHarnessOptions(v.ConfigOptions)
	out.Activities = make([]hostapi.HarnessActivity, len(v.Activities))
	for i, a := range v.Activities {
		out.Activities[i] = hostapi.HarnessActivity{ID: a.ID, Kind: a.Kind, Title: a.Title, Status: a.Status, Text: a.Text}
	}
	return out
}

func publicHarnessOptions(options []runtime.HarnessOption) []hostapi.HarnessOption {
	out := make([]hostapi.HarnessOption, len(options))
	for i, o := range options {
		dst := hostapi.HarnessOption{ID: o.ID, Name: o.Name, Category: o.Category, CurrentValue: o.CurrentValue, Options: make([]hostapi.HarnessChoice, len(o.Options))}
		for j, c := range o.Options {
			dst.Options[j] = hostapi.HarnessChoice{Value: c.Value, Name: c.Name}
		}
		out[i] = dst
	}
	return out
}

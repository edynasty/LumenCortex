package host

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

// A field added to an existing request is a constraint even when empty. Check
// presence after strict decoding, including escaped JSON member names.
func rejectLegacyHarnessFields(minor int, raw json.RawMessage) error {
	if minor >= 10 {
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

func externalHarness(name string) bool { return name == "omp" || name == "agy" }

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
	probe    *hostapi.ProbeHarnessRequest
	decision *hostapi.AnswerHarnessPermissionRequest
}

func decodeHarness(method string, raw json.RawMessage, meta *hostapi.IPCCommandMeta) (*harnessAdmission, error) {
	var a harnessAdmission
	switch method {
	case hostapi.MethodProbeHarness:
		var r hostapi.ProbeHarnessRequest
		if err := decode(raw, &r); err != nil {
			return nil, err
		}
		if !externalHarness(r.Harness) || !validHarnessSettings(r.Settings) {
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
	if !hostapi.ValidP4ID(a.scope.WorkspaceID) || (a.scope.SessionID != "" || a.probe == nil) && !p3ID.MatchString(a.scope.SessionID) {
		return nil, p3Invalid()
	}
	return &a, nil
}

func handleExternalHarness(ctx context.Context, h *callEnv, _ json.RawMessage) (any, error) {
	pf := ctx.Value(p4PreflightKey{}).(*p4Preflight)
	a := pf.harness
	if err := h.scope(a.scope, a.probe == nil); err != nil {
		return nil, err
	}
	sid := a.scope.SessionID
	if sid != "" && h.engine.WP8SessionAccess(ctx, sid) != nil {
		return nil, p3Hidden()
	}
	var view runtime.HarnessView
	var err error
	switch {
	case a.probe != nil:
		// Engine bounds discovery and owns the child until it has been reaped.
		release, e := h.holdGrantGeneration(ctx, hostapi.CapExternalHarness, pf.generation, pf.required...)
		if e != nil {
			return nil, e
		}
		defer release()
		view, err = h.engine.ProbeHarness(ctx, sid, a.probe.Harness, harnessSettings(a.probe.Settings))
	case a.decision != nil:
		release, e := h.holdGrantGeneration(ctx, hostapi.CapExternalHarness, pf.generation, pf.required...)
		if e != nil {
			return nil, e
		}
		defer release()
		r := a.decision
		view, err = h.engine.AnswerHarnessPermission(ctx, sid, r.RunID, r.PermissionID, r.OptionID)
	default:
		view, err = h.engine.HarnessState(ctx, sid)
	}
	if err != nil {
		return nil, err
	}
	return publicHarnessView(view), nil
}

func publicHarnessView(v runtime.HarnessView) hostapi.HarnessView {
	out := hostapi.HarnessView{Harness: v.Harness, Status: v.Status, Version: v.Version, RunID: v.RunID}
	if v.Status == "running" {
		out.Text, out.Thought = v.Text, v.Thought
		if p := v.Permission; p != nil {
			out.Permission = &hostapi.HarnessPermission{ID: p.ID, Title: p.Title, Options: make([]hostapi.HarnessPermissionOption, 0, len(p.Options))}
			for _, o := range p.Options {
				if o.Kind == "allow_once" || o.Kind == "reject_once" {
					out.Permission.Options = append(out.Permission.Options, hostapi.HarnessPermissionOption{OptionID: o.OptionID, Name: o.Name, Kind: o.Kind})
				}
			}
		}
	}
	out.ConfigOptions = make([]hostapi.HarnessOption, len(v.ConfigOptions))
	for i, o := range v.ConfigOptions {
		dst := hostapi.HarnessOption{ID: o.ID, Name: o.Name, Category: o.Category, CurrentValue: o.CurrentValue, Options: make([]hostapi.HarnessChoice, len(o.Options))}
		for j, c := range o.Options {
			dst.Options[j] = hostapi.HarnessChoice{Value: c.Value, Name: c.Name}
		}
		out.ConfigOptions[i] = dst
	}
	out.Activities = make([]hostapi.HarnessActivity, len(v.Activities))
	for i, a := range v.Activities {
		out.Activities[i] = hostapi.HarnessActivity{ID: a.ID, Kind: a.Kind, Title: a.Title, Status: a.Status, Text: a.Text}
	}
	return out
}

package hostapi_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

var v110DTOs = map[string]bool{}
var v112DTOs = map[string]bool{}
var v119DTOs = map[string]bool{}

var v119WireSamples = map[string]string{
	"HarnessCatalogRequest":  `{"scope":{"workspaceId":"ws"},"refresh":"stale"}`,
	"HarnessCatalogEntry":    `{"harness":"sample-agent","label":"Sample Agent","status":"ready","version":"fixture","updatedAt":"2026-01-01T00:00:00Z","configOptions":[{"id":"peer-model","name":"Model","category":"model","currentValue":"m","options":[{"name":"Example","value":"m"}]}]}`,
	"HarnessCatalogResponse": `{"entries":[{"harness":"sample-agent","label":"Sample Agent","status":"registered"},{"harness":"omp","label":"OMP","status":"missing"}]}`,
}

var v112WireSamples = map[string]string{
	"HarnessDescriptor":     `{"id":"sample-agent","label":"Sample Agent","loginCommand":"sample-agent login"}`,
	"ListHarnessesRequest":  `{"scope":{"workspaceId":"ws"}}`,
	"ListHarnessesResponse": `{"harnesses":[{"id":"sample-agent","label":"Sample Agent","loginCommand":"sample-agent login"},{"id":"opencode","label":"OpenCode"}]}`,
}

func init() {
	for _, value := range []any{hostapi.HarnessCatalogRequest{}, hostapi.HarnessCatalogEntry{}, hostapi.HarnessCatalogResponse{}} {
		register(value)
		v119DTOs[reflect.TypeOf(value).Name()] = true
	}
	for _, value := range []any{hostapi.HarnessDescriptor{}, hostapi.ListHarnessesRequest{}, hostapi.ListHarnessesResponse{}} {
		register(value)
		v112DTOs[reflect.TypeOf(value).Name()] = true
	}
	for _, value := range []any{
		hostapi.ProbeHarnessRequest{}, hostapi.HarnessStateRequest{}, hostapi.AnswerHarnessPermissionRequest{},
		hostapi.HarnessSetting{}, hostapi.HarnessChoice{}, hostapi.HarnessOption{}, hostapi.HarnessPermissionOption{},
		hostapi.HarnessPermission{}, hostapi.HarnessActivity{}, hostapi.HarnessView{},
	} {
		register(value)
		v110DTOs[reflect.TypeOf(value).Name()] = true
	}
}

var v110WireSamples = map[string]string{
	"ProbeHarnessRequest":            `{"scope":{"workspaceId":"ws","sessionId":"s"},"harness":"omp","settings":[{"id":"mode","value":"plan"}]}`,
	"HarnessStateRequest":            `{"scope":{"workspaceId":"ws","sessionId":"s"}}`,
	"AnswerHarnessPermissionRequest": `{"scope":{"workspaceId":"ws","sessionId":"s"},"runId":"r","permissionId":"p","optionId":"once"}`,
	"HarnessSetting":                 `{"id":"mode","value":"plan"}`,
	"HarnessChoice":                  `{"value":"plan","name":"Plan"}`,
	"HarnessOption":                  `{"id":"mode","name":"Mode","category":"mode","currentValue":"plan","options":[{"value":"plan","name":"Plan"}]}`,
	"HarnessPermissionOption":        `{"optionId":"once","name":"Allow once","kind":"allow_once"}`,
	"HarnessPermission":              `{"id":"p","title":"Read","options":[{"optionId":"once","name":"Allow once","kind":"allow_once"}]}`,
	"HarnessActivity":                `{"id":"call","kind":"tool_call","title":"Read","status":"pending","text":"notes"}`,
	"HarnessView":                    `{"harness":"agy","status":"running","version":"1","runId":"r","text":"hello","thought":"summary","configOptions":[{"id":"mode","name":"Mode","category":"mode","currentValue":"plan","options":[{"value":"plan","name":"Plan"}]}],"activities":[{"id":"call","kind":"tool_call","title":"Read","status":"pending","text":"notes"}],"permission":{"id":"p","title":"Read","options":[{"optionId":"once","name":"Allow once","kind":"allow_once"}]}}`,
}

// Supplemental fixtures exercise the extensions without ever rewriting their
// original 1.0, 1.1 and 1.7 samples.
func TestHarnessWireExtensions(t *testing.T) {
	for name, fixture := range map[string]string{
		"HarnessView":                     `{"harness":"sample-agent","status":"running","settings":[{"id":"fast","value":"true"}],"permission":{"id":"p","title":"Read","options":[{"optionId":"allow","name":"Always","kind":"allow_always"},{"optionId":"deny","name":"Never","kind":"reject_always"}]}}`,
		"SessionView":                     `{"sessionId":"s","status":"created","createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z","goal":"review","kind":"thread","harness":"omp"}`,
		"SessionCreateWithContextRequest": `{"scope":{"workspaceId":"ws"},"attachmentId":"a","goal":"review","contextPaths":["main.go"],"harness":"agy"}`,
		"StartIntentRequest":              `{"scope":{"workspaceId":"ws","sessionId":"s"},"commandNamespace":"ns","commandId":"cmd","mode":"interactive","harness":"agy","harnessSettings":[{"id":"model","value":"model-a"}],"harnessPaths":["main.go"]}`,
	} {
		dto := reflect.New(dtos[name]).Interface()
		if err := json.Unmarshal([]byte(fixture), dto); err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(dto)
		var got, want any
		if err != nil || json.Unmarshal(raw, &got) != nil || json.Unmarshal([]byte(fixture), &want) != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %s, want %s: %v", name, raw, fixture, err)
		}
	}
}

func TestExternalHarnessIDWireBoundary(t *testing.T) {
	for _, id := range []string{"omp", "agy", "opencode", "x", "my-agent-2", strings.Repeat("x", 64)} {
		for _, minor := range []int{9, 10, 11, 12} {
			err := hostapi.CheckExternalHarnessID(id, minor)
			if minor >= 12 || minor >= 10 && (id == "omp" || id == "agy") {
				if err != nil {
					t.Errorf("1.%d rejected %q: %v", minor, id, err)
				}
			} else if hostapi.CodeOf(err) != hostapi.CodeNotSupported {
				t.Errorf("1.%d allowed %q: %v", minor, id, err)
			}
		}
	}
	for _, id := range []string{"", "lcx", "-a", "1job", "é", "job_name", "OMP", "job\n", "a/b", strings.Repeat("x", 65)} {
		if err := hostapi.CheckExternalHarnessID(id, 12); hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
			t.Errorf("accepted malformed external executor %q: %v", id, err)
		}
	}
}

func isV110Field(dto, name string) bool {
	switch dto {
	case "SessionCreateWithContextRequest", "SessionView":
		return name == "harness"
	case "StartIntentRequest":
		return name == "harness" || name == "harnessSettings" || name == "harnessPaths"
	}
	return false
}

func v110Constraints(minor int, dto, name string, p map[string]any) {
	switch dto + "." + name {
	case "HarnessCatalogRequest.refresh":
		p["enum"] = []string{"", "stale", "all"}
	case "HarnessCatalogRequest.scope":
		p["properties"] = map[string]any{
			"workspaceId": map[string]any{"minLength": 1, "x-max-utf8-bytes": 128},
			"sessionId":   map[string]any{"const": ""},
		}
	case "ProbeHarnessRequest.harness":
		if minor >= 12 {
			p["pattern"] = `^[a-z][a-z0-9-]{0,63}$`
			p["not"] = map[string]any{"const": "lcx"}
		} else {
			p["enum"] = []string{"omp", "agy"}
		}
	case "SessionCreateWithContextRequest.harness", "StartIntentRequest.harness":
		if minor >= 12 {
			p["pattern"] = `^([a-z][a-z0-9-]{0,63})?$`
		} else {
			p["enum"] = []string{"", "lcx", "omp", "agy"}
		}
	case "StartIntentRequest.harnessPaths":
		p["maxItems"] = 32
		p["items"] = map[string]any{"type": "string", "x-max-utf8-bytes": 4096}
	case "StartIntentRequest.harnessSettings", "ProbeHarnessRequest.settings":
		p["maxItems"] = 128
	case "HarnessSetting.id", "HarnessSetting.value":
		p["minLength"], p["x-max-utf8-bytes"] = 1, 4096
	case "AnswerHarnessPermissionRequest.optionId":
		p["x-max-utf8-bytes"] = 4096
	case "AnswerHarnessPermissionRequest.permissionId", "AnswerHarnessPermissionRequest.runId":
		p["minLength"], p["x-max-utf8-bytes"] = 1, 128
	}
}

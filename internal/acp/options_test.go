package acp

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

func pickerFixture() config.Effective {
	return config.Effective{
		Model: "p/z", EffortDefault: config.EffortHigh,
		Catalog: []config.ModelInfo{
			{Ref: "p/no-tools", ModelName: "Secret disabled model"},
			{Ref: "p/b", ToolCalling: true, Context: 8000},
			{Ref: "p/z", ModelName: "Zed", ToolCalling: true, Context: 16000,
				APIKeyEnv: "SecretKey", APIKeySet: true, Efforts: []config.Effort{config.EffortHigh, config.EffortLow}},
			{Ref: "p/a", ToolCalling: true, Context: 32000, Efforts: []config.Effort{config.EffortLow}},
		},
	}
}

func TestSelectionMirrorsPickerStateWithoutCredentials(t *testing.T) {
	c, err := newSelection(pickerFixture(), "workspace", "", "")
	if err != nil {
		t.Fatal(err)
	}
	d := c.describe()
	raw, err := json.Marshal(d)
	if err != nil || strings.Contains(string(raw), "Secret") || strings.Contains(string(raw), "apiKey") {
		t.Fatalf("unsafe picker response: %s, %v", raw, err)
	}
	modes := d["modes"].(map[string]any)
	if modes["currentModeId"] != "workspace" || !reflect.DeepEqual(modes["availableModes"], []map[string]any{
		{"id": "full", "name": "Full Access"},
		{"id": "workspace", "name": "Workspace Write"},
		{"id": "read-only", "name": "Read Only"},
	}) {
		t.Fatalf("unexpected modes: %v", modes)
	}
	models := d["models"].(map[string]any)
	available := models["availableModels"].([]map[string]any)
	options := d["configOptions"].([]map[string]any)
	if models["currentModelId"] != "p/z" || len(available) != 3 || len(options) != 4 {
		t.Fatalf("unexpected pickers: %s", raw)
	}
	for i, want := range []struct{ id, value string }{{"mode", "workspace"}, {"model", "p/z"}, {"thought_level", "high"}} {
		o := options[i]
		if o["type"] != "select" || o["id"] != want.id || o["category"] != want.id || o["currentValue"] != want.value {
			t.Errorf("unexpected option: %v", o)
		}
	}
	if o := options[3]; o["type"] != "select" || o["id"] != "service_tier" || o["category"] != "model_config" || o["currentValue"] != "none" {
		t.Fatalf("expected model_config service tier option: %v", o)
	}
	tierMeta, ok := options[3]["_meta"].(map[string]any)
	if !ok || tierMeta["fastValue"] != "priority" || tierMeta["standardValue"] != "none" || tierMeta["supportsFastMode"] != true {
		t.Fatalf("unexpected service_tier _meta: %v", options[3]["_meta"])
	}
	modelOptions := options[1]["options"].([]map[string]any)
	for i, ref := range []string{"p/z", "p/a", "p/b"} {
		if available[i]["modelId"] != ref || modelOptions[i]["value"] != ref || modelOptions[i]["name"] != available[i]["name"] {
			t.Errorf("model %d: %v, %v", i, available[i], modelOptions[i])
		}
	}
	meta := available[0]["_meta"].(map[string]any)
	if meta["supportsReasoningEffort"] != true || !reflect.DeepEqual(meta["reasoningEfforts"], []map[string]any{
		{"id": "auto", "label": "Auto"}, {"id": "low", "label": "Low"}, {"id": "high", "label": "High"},
	}) {
		t.Fatalf("unexpected reasoning metadata: %v", meta)
	}
	if !reflect.DeepEqual(meta["serviceTiers"], config.ServiceTiers("")) || meta["defaultServiceTier"] != "none" || meta["supportsFastMode"] != true {
		t.Fatalf("unexpected model service tier metadata: %v", meta)
	}
	if available[2]["_meta"].(map[string]any)["supportsReasoningEffort"] != false {
		t.Fatal("advertised manual reasoning for a model without efforts")
	}
}

func TestSelectionChangesRetainOnlySupportedEffort(t *testing.T) {
	c, err := newSelection(pickerFixture(), "full", "p/a", "")
	if err != nil || c.model != "p/a" || c.effort != config.EffortAuto {
		t.Fatalf("pin or incompatible default ignored: %q %q, %v", c.model, c.effort, err)
	}
	if c.contextSize(c.model) != 32000 || c.contextSize("p/z") != 16000 || c.contextSize("unknown") != 0 {
		t.Fatal("wrong context window for selected or alternate model")
	}
	for _, change := range [][2]string{{"mode", "read-only"}, {"thought_level", "low"}, {"model", "p/z"}} {
		if err := c.set(change[0], change[1]); err != nil {
			t.Fatal(err)
		}
	}
	if c.effort != config.EffortLow || c.mode != "read-only" || c.model != "p/z" {
		t.Fatalf("supported settings lost: %v", c.describe())
	}
	before := c.describe()
	for _, invalid := range [][2]string{{"mode", "secret"}, {"model", "p/no-tools"}, {"model", "secret"}, {"thought_level", "max"}, {"thought_level", ""}, {"secret", "auto"}} {
		err := c.set(invalid[0], invalid[1])
		if err == nil || strings.Contains(err.Error(), "secret") || !reflect.DeepEqual(before, c.describe()) {
			t.Errorf("invalid change %v did not fail safely: %v", invalid, err)
		}
	}
	if err := c.set("model", "p/b"); err != nil {
		t.Fatal(err)
	}
	o := c.describe()["configOptions"].([]map[string]any)[2]
	if c.effort != config.EffortAuto || o["currentValue"] != "auto" || !reflect.DeepEqual(o["options"], []map[string]any{{"value": "auto", "name": "Auto"}}) {
		t.Fatalf("stale thought levels: %v", o)
	}
}

func TestSelectionOmitsUnavailableServiceTier(t *testing.T) {
	eff := pickerFixture()
	eff.Catalog[2].Package = "unknown-protocol"
	c, err := newSelection(eff, "workspace", "p/z", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, model := range []string{"p/z", "p/a", "p/z"} {
		if err := c.set("model", model); err != nil {
			t.Fatal(err)
		}
		var tier, effort bool
		for _, o := range c.describe()["configOptions"].([]map[string]any) {
			switch o["id"] {
			case "service_tier":
				tier = true
			case "thought_level":
				effort = true
			}
		}
		if tier != (model == "p/a") || !effort {
			t.Fatalf("%s: invalid picker after model switch: %v", model, c.describe())
		}
	}
}

func TestSelectionTierFollowsProtocolAndExplicitModelOnly(t *testing.T) {
	eff := pickerFixture()
	eff.Catalog[2].ServiceTier = "scale"
	eff.Catalog = append(eff.Catalog, config.ModelInfo{Ref: "other/msg", Package: config.PackageAnthropicMessages, ToolCalling: true, ServiceTier: "priority"})
	c, err := newSelection(eff, "full", "p/z", "")
	if err != nil || c.tier != "scale" || c.tierOverride != "" || c.manual {
		t.Fatalf("initial model tier or automatic route: %+v, %v", c, err)
	}
	if err := c.set("service_tier", "flex"); err != nil || c.manual || c.tierOverride != "flex" {
		t.Fatalf("changing tier pinned the model or lost the override: %+v, %v", c, err)
	}
	if err := c.set("model", "other/msg"); err != nil || !c.manual || c.tierOverride != "" || c.tier != "priority" {
		t.Fatalf("protocol change did not restore configured tier: %+v, %v", c, err)
	}
	d := c.describe()
	option := d["configOptions"].([]map[string]any)[3]
	values := option["options"].([]map[string]any)
	if option["category"] != "model_config" || option["currentValue"] != "priority" || len(values) != 2 || values[0]["value"] != "none" || values[1]["value"] != "priority" {
		t.Fatalf("wrong Anthropic options: %v", option)
	}
	if tierMeta, ok := option["_meta"].(map[string]any); !ok || tierMeta["fastValue"] != "priority" || tierMeta["standardValue"] != "none" || tierMeta["supportsFastMode"] != true {
		t.Fatalf("unexpected Anthropic service_tier _meta: %v", option["_meta"])
	}
	currentModelMeta := d["models"].(map[string]any)["availableModels"].([]map[string]any)[0]["_meta"].(map[string]any)
	if !reflect.DeepEqual(currentModelMeta["serviceTiers"], []string{"none", "priority"}) || currentModelMeta["defaultServiceTier"] != "priority" || currentModelMeta["supportsFastMode"] != true {
		t.Fatalf("unexpected Anthropic model tier metadata: %v", currentModelMeta)
	}
	for _, invalid := range []string{"", "flex", "default", "secret"} {
		if err := c.set("service_tier", invalid); err == nil || strings.Contains(err.Error(), "secret") || c.tier != "priority" || c.tierOverride != "" {
			t.Fatalf("accepted or leaked invalid tier: %+v, %v", c, err)
		}
	}
	if err := c.set("service_tier", "none"); err != nil {
		t.Fatal(err)
	}
	if err := c.set("service_tier", "fast"); err != nil || c.tier != "priority" || c.tierOverride != "priority" {
		t.Fatalf("fast alias did not map to priority: %+v, %v", c, err)
	}
	if err := c.set("service_tier", "none"); err != nil {
		t.Fatal(err)
	}
	if err := c.set("model", "p/z"); err != nil || c.tier != "none" || c.tierOverride != "none" {
		t.Fatalf("explicit off lost across compatible model switch: %+v, %v", c, err)
	}
}

func TestSelectionTierMetadataNormalizesUnsupportedProtocol(t *testing.T) {
	eff := config.Effective{
		Model: "custom/no-tier",
		Catalog: []config.ModelInfo{
			{Ref: "custom/no-tier", Package: "grpc", ToolCalling: true, Context: 8000},
		},
	}
	c, err := newSelection(eff, "full", "", "")
	if err != nil {
		t.Fatal(err)
	}
	d := c.describe()
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"serviceTiers":null`) {
		t.Fatalf("serviceTiers serialized as null: %s", raw)
	}
	modelMeta := d["models"].(map[string]any)["availableModels"].([]map[string]any)[0]["_meta"].(map[string]any)
	if !reflect.DeepEqual(modelMeta["serviceTiers"], []string{}) || modelMeta["defaultServiceTier"] != "none" || modelMeta["supportsFastMode"] != false {
		t.Fatalf("unexpected unsupported-protocol model tier metadata: %v", modelMeta)
	}
	options := d["configOptions"].([]map[string]any)
	if len(options) != 3 || options[0]["id"] != "mode" || options[1]["id"] != "model" || options[2]["id"] != "thought_level" {
		t.Fatalf("unexpected controls for a protocol without service tiers: %v", options)
	}
	if err := c.set("service_tier", "fast"); err == nil || c.tier != "none" || c.tierOverride != "" {
		t.Fatalf("accepted fast alias when protocol does not support priority: %+v, %v", c, err)
	}
}

func TestSelectionRestoreRevalidatesOverridesAndPin(t *testing.T) {
	eff := pickerFixture()
	prev, err := newSelection(eff, "workspace", "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range [][2]string{{"model", "p/z"}, {"service_tier", "flex"}, {"thought_level", "high"}} {
		if err := prev.set(change[0], change[1]); err != nil {
			t.Fatal(err)
		}
	}
	eff.Catalog[2].Package = config.PackageAnthropicMessages
	eff.Catalog[2].Efforts = []config.Effort{config.EffortLow}
	eff.Catalog[2].ServiceTier = "priority"
	eff.EffortDefault = config.EffortLow
	fresh, err := newSelection(eff, "full", "p/b", "")
	if err != nil {
		t.Fatal(err)
	}
	fresh.restore(prev)
	if !fresh.manual || fresh.model != "p/z" || fresh.tierOverride != "" || fresh.override != "" || fresh.tier != "priority" || fresh.effort != "low" || fresh.mode != "workspace" {
		t.Fatalf("stale override or lost manual route: %+v", fresh)
	}
	eff.Catalog[2].ToolCalling = false
	fallback, err := newSelection(eff, "full", "p/b", "")
	if err != nil {
		t.Fatal(err)
	}
	fallback.restore(fresh)
	if fallback.model != "p/b" || fallback.manual || fallback.mode != "workspace" {
		t.Fatalf("unavailable manual route pinned an unrelated model: %+v", fallback)
	}
}

func TestHarnessPickerIsolationAndOpaqueSelectors(t *testing.T) {
	eff := pickerFixture()
	eff.Catalog = append(eff.Catalog, config.ModelInfo{Ref: "acp:one/same", ModelName: "Native", ToolCalling: true})
	c, err := newSelection(eff, "read-only", "", "")
	if err != nil {
		t.Fatal(err)
	}
	options := []lcx.HarnessOption{
		{ID: "route", Name: "Engine", Category: "model", CurrentValue: "same", Options: []lcx.HarnessChoice{{Value: "same", Name: "Same"}, {Value: "vendor/x:y", Name: "X"}}},
		{ID: "rules", Name: "Rules", Category: "mode", CurrentValue: "full", Options: []lcx.HarnessChoice{{Value: "full", Name: "Allow"}, {Value: "plan", Name: "Plan"}}},
		{ID: "compute", Name: "Compute", Category: "thought_level", CurrentValue: "small", Options: []lcx.HarnessChoice{{Value: "small", Name: "Small"}, {Value: "big", Name: "Big"}}},
	}
	peers := harnessPickers([]lcx.HarnessCatalogEntry{
		{Harness: "one", Label: "One", Status: "ready", ConfigOptions: options},
		{Harness: "two", Label: "Two", Status: "ready", ConfigOptions: options},
		{Harness: "offline", Label: "Not Ready", Status: "missing", ConfigOptions: options},
	})
	c.replacePeers(peers)
	d := c.describe()
	models := d["models"].(map[string]any)["availableModels"].([]map[string]any)
	choices := d["configOptions"].([]map[string]any)[1]["options"].([]map[string]any)
	seen := make(map[string]bool)
	var collision string
	for i, model := range models {
		id := model["modelId"].(string)
		if seen[id] || choices[i]["value"] != id || choices[i]["name"] != model["name"] {
			t.Fatalf("ambiguous model route: %v", model)
		}
		seen[id] = true
		if model["name"] == "[One] Same" {
			collision = id
		}
		if strings.HasPrefix(model["name"].(string), "[") && model["_meta"].(map[string]any)["supportsImageInput"] != false {
			t.Fatal("external agent advertised image input")
		}
	}
	if collision == "" || collision == "acp:one/same" || !seen["acp:one/vendor/x:y"] || !seen["acp:two/same"] || seen["acp:offline/same"] {
		t.Fatalf("bad namespace or availability: %v", seen)
	}
	change := func(key, value string) {
		t.Helper()
		if err := c.set(key, value); err != nil {
			t.Fatal(err)
		}
	}
	change("service_tier", "priority")
	change("thought_level", "high")
	change("model", collision)
	if c.acceptsImages(nil, eff, "") || c.set("service_tier", "priority") == nil || c.set("mode", "workspace") == nil {
		t.Fatal("external route inherited LCX controls")
	}
	if got, ok := c.harnessSettings(); !ok || !reflect.DeepEqual(got, []lcx.HarnessSetting{{ID: "route", Value: "same"}}) {
		t.Fatalf("adopted another session's mode or effort: %v", got)
	}
	if c.describe()["modes"].(map[string]any)["currentModeId"] == "full" {
		t.Fatal("cached full-access mode presented as a new grant")
	}
	change("mode", "plan")
	change("thought_level", "big")
	change("model", "acp:one/vendor/x:y")
	if got, ok := c.harnessSettings(); !ok || !reflect.DeepEqual(got, []lcx.HarnessSetting{{ID: "route", Value: "vendor/x:y"}, {ID: "rules", Value: "plan"}}) {
		t.Fatalf("lost restriction or retained model-specific effort: %v", got)
	}
	change("model", "acp:two/same")
	if got, ok := c.harnessSettings(); !ok || len(got) != 1 || got[0].ID != "route" {
		t.Fatalf("leaked an unrelated agent's settings: %v", got)
	}
	change("model", "acp:one/same")
	if c.external.id != "" || c.mode != "read-only" || c.override != "" || c.tierOverride != "" {
		t.Fatalf("elevated native policy or retained stale overrides: %v", c.describe())
	}
	change("model", "acp:one/vendor/x:y")
	c.pinned = "one"
	c.replacePeers(peers)
	if c.set("model", "acp:two/same") == nil || c.set("model", "p/a") == nil {
		t.Fatal("changed an already committed executor")
	}
	c.replacePeers(nil)
	if _, ok := c.harnessSettings(); ok || c.describe()["models"] != nil {
		t.Fatal("revoked catalog fell back to native settings")
	}
}

func TestSelectionProbeAndStalePin(t *testing.T) {
	if _, err := newSelection(config.Effective{}, "bad-mode", "", ""); err == nil {
		t.Fatal("accepted invalid default permission mode")
	}
	c, err := newSelection(config.Effective{}, "full", "removed/model", "")
	if err != nil || c.model != "" || c.describe()["models"] != nil || len(c.describe()["configOptions"].([]map[string]any)) != 1 {
		t.Fatalf("probe without models: %v, %v", c.describe(), err)
	}
	if c.set("thought_level", "auto") == nil || c.set("service_tier", "none") == nil {
		t.Fatal("accepted effort or tier without a model")
	}
	eff := pickerFixture()
	c, err = newSelection(eff, "full", "removed/model", "")
	if err != nil || c.model != eff.Model {
		t.Fatalf("stale pin: %q, %v", c.model, err)
	}
	eff.Model = "p/no-tools"
	c, err = newSelection(eff, "full", "", "")
	if err != nil || c.model != "p/a" {
		t.Fatalf("expected first tool-capable model: %q, %v", c.model, err)
	}
}

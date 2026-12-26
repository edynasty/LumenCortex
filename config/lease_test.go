package config

import "testing"

func TestLeaseAndExtensionSettings(t *testing.T) {
	cfg, err := loadedGlobal(t, `{"providers":{"p":{"models":{"a":{}}}},"execution":{"shellTimeoutSeconds":300,"shellMaxTimeoutSeconds":180,"watchdog":{"maxRenewals":0}},"features":{"dap":"auto"}}`, trustSelf, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	e := cfg.Execution
	w := e.Watchdog
	if e.SoftTimeoutSeconds != 60 || e.LeaseSeconds != 180 || !Enabled(w.Enabled, false) || *w.MaxRenewals != 0 || w.Model != "@smol" || w.TimeoutSeconds != 15 || cfg.Features.Notebooks != "auto" || cfg.Features.DAP != "auto" {
		t.Fatalf("settings %+v %+v %+v", e, w, cfg.Features)
	}
	cfg, err = loadedGlobal(t, `{"execution":{"leaseSeconds":45,"softTimeoutSeconds":3,"watchdog":{"enabled":false}},"features":{"notebooks":true}}`, nil, `{"execution":{"softTimeoutSeconds":1},"features":{"dap":"auto"}}`)
	if err != nil || cfg.Execution.SoftTimeoutSeconds != 3 || cfg.Execution.LeaseSeconds != 45 || cfg.Features.Notebooks != "on" || cfg.Features.DAP != "off" {
		t.Fatalf("project gained authority: %+v %v", cfg, err)
	}
	for _, src := range []string{`{"execution":{"leaseSeconds":0}}`, `{"execution":{"watchdog":{"maxRenewals":-1}}}`, `{"features":{"notebooks":"on"}}`} {
		if _, err := Parse([]byte(src)); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
}

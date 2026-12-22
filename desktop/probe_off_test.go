//go:build !uiprobe

package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// The default build has no probe: no Probe methods are bound and --version has no probe key.
func TestDefaultBuildHasNoProbe(t *testing.T) {
	typ := reflect.TypeOf(&App{})
	for i := 0; i < typ.NumMethod(); i++ {
		if name := typ.Method(i).Name; strings.HasPrefix(name, "Probe") {
			t.Fatalf("default build exposes %s", name)
		}
	}
	raw, err := json.Marshal(currentBuildInfo())
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields["probe"]; ok {
		t.Fatal("default --version reports a probe key")
	}
}

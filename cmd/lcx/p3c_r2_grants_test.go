package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/daemon"
)

func TestP3CR2AllGrantsRequireExplicitV15Selection(t *testing.T) {
	base := t.TempDir()
	runtimeDir, stateDir := filepath.Join(base, "runtime"), filepath.Join(base, "state")
	// Registration issues a fixture token on stdout. Don't retain it as test evidence.
	sink, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer sink.Close()
	err = func() error {
		original := os.Stdout
		os.Stdout = sink
		defer func() { os.Stdout = original }()
		return runDaemonClient([]string{"register", "--runtime-dir", runtimeDir, "--state-dir", stateDir, "--client-id", "fixture-r2", "--principal", "fixture-r2", "--grants", "all"})
	}()
	if err != nil {
		t.Fatal(err)
	}
	store, err := daemon.OpenClientStore(stateDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	views, err := store.List()
	if err != nil || len(views) != 1 || views[0].ClientID != "fixture-r2" {
		t.Fatalf("expected one persisted CLI registration: entries=%d err=%v", len(views), err)
	}
	all := views[0].Grants
	if !slices.Contains(all, hostapi.CapSessionsRead) || !slices.Contains(all, hostapi.CapExecutionIntent) {
		t.Fatalf("existing grants not preserved: %v", all)
	}
	added := 0
	v15Added := 0
	for _, cap := range hostapi.SupportedCapabilities() {
		isV15 := hostapi.IsV15AddedCapability(cap)
		if cap != hostapi.CapRecoveryChild && !isV15 {
			continue
		}
		if isV15 {
			v15Added++
		}
		added++
		if slices.Contains(all, cap) || !slices.Equal(parseGrantsFlag(cap), []string{cap}) {
			t.Errorf("v1.5 grant %s must be explicit", cap)
		}
	}
	if v15Added != 28 {
		t.Fatalf("expected 28 IsV15AddedCapability entries (11 Sub-WP1 + 17 Sub-WP2 WP8), got %d", v15Added)
	}
	if added != 29 {
		t.Fatalf("expected 29 explicit-only v1.5 capabilities (28 IsV15AddedCapability + CapRecoveryChild), got %d", added)
	}

	err = func() error {
		original := os.Stdout
		os.Stdout = sink
		defer func() { os.Stdout = original }()
		return runDaemonClient([]string{"grants", "--runtime-dir", runtimeDir, "--state-dir", stateDir, "--grants", "all", "fixture-r2"})
	}()
	if err != nil {
		t.Fatal(err)
	}
	views, err = store.List()
	if err != nil || len(views) != 1 {
		t.Fatalf("expected one persisted CLI registration after grants update: entries=%d err=%v", len(views), err)
	}
	for _, cap := range hostapi.SupportedCapabilities() {
		if cap != hostapi.CapRecoveryChild && !hostapi.IsV15AddedCapability(cap) {
			continue
		}
		if slices.Contains(views[0].Grants, cap) {
			t.Errorf("grants --grants all must exclude v1.5 capability %s", cap)
		}
	}
}

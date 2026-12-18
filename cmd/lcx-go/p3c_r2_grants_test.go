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
	for _, cap := range hostapi.SupportedCapabilities() {
		if cap != hostapi.CapRecoveryChild && !hostapi.IsV15AddedCapability(cap) {
			continue
		}
		added++
		if slices.Contains(all, cap) || !slices.Equal(parseGrantsFlag(cap), []string{cap}) {
			t.Errorf("v1.5 grant %s must be explicit", cap)
		}
	}
	if added != 12 {
		t.Fatalf("expected 12 v1.5 additions, got %d", added)
	}
}

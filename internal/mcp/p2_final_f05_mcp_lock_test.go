package mcp

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// TestOpusF05MCPLegacyWritersCoordinateWithCASNoLostUpdate verifies Opus F05:
// Legacy Registry.UpsertScope and DeleteScope hold the shared advisory file lock, read fresh disk
// state, apply only their server delta, and write atomically via unique temp files so concurrent
// Daemon SaveConfigCAS updates to other servers are never lost or corrupted.
func TestOpusF05MCPLegacyWritersCoordinateWithCASNoLostUpdate(t *testing.T) {
	dir := t.TempDir()
	globalPath := filepath.Join(dir, "global_mcp.json")
	projectPath := filepath.Join(dir, "project_mcp.json")
	if err := os.WriteFile(globalPath, []byte(`{"servers":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	reg, err := NewLayeredRegistry(dir, globalPath, projectPath)
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()

	// Step 1: External Daemon CAS writes server "cas-srv" AFTER reg already loaded an empty global map!
	_, digest0, err := ReadConfigDocument(globalPath)
	if err != nil {
		t.Fatal(err)
	}
	casCfg := Config{ID: "cas-srv", Command: "echo", Args: []string{"cas"}}
	if _, err := SaveConfigCAS(globalPath, map[string]Config{"cas-srv": casCfg}, digest0); err != nil {
		t.Fatalf("SaveConfigCAS: %v", err)
	}

	// Step 2: Legacy UpsertScope writes "legacy-srv" — MUST preserve "cas-srv" on disk (zero lost update!).
	if err := reg.UpsertScope(ScopeGlobal, Config{ID: "legacy-srv", Command: "echo", Args: []string{"legacy"}}); err != nil {
		t.Fatalf("UpsertScope: %v", err)
	}
	diskAfterUpsert, err := loadConfigFile(globalPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := diskAfterUpsert["cas-srv"]; !ok {
		t.Fatalf("lost update: UpsertScope clobbered cas-srv! disk=%+v", diskAfterUpsert)
	}
	if _, ok := diskAfterUpsert["legacy-srv"]; !ok {
		t.Fatalf("legacy-srv missing after UpsertScope: disk=%+v", diskAfterUpsert)
	}

	// Step 3: External CAS adds "cas-srv-2", then legacy DeleteScope deletes "legacy-srv" — MUST preserve BOTH CAS servers!
	servers1, digest1, err := ReadConfigDocument(globalPath)
	if err != nil {
		t.Fatal(err)
	}
	servers1["cas-srv-2"] = Config{ID: "cas-srv-2", Command: "echo", Args: []string{"cas2"}}
	if _, err := SaveConfigCAS(globalPath, servers1, digest1); err != nil {
		t.Fatalf("SaveConfigCAS #2: %v", err)
	}
	if err := reg.DeleteScope(ScopeGlobal, "legacy-srv"); err != nil {
		t.Fatalf("DeleteScope: %v", err)
	}
	diskAfterDel, err := loadConfigFile(globalPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := diskAfterDel["legacy-srv"]; ok {
		t.Fatalf("legacy-srv still present after DeleteScope: %+v", diskAfterDel)
	}
	if _, ok := diskAfterDel["cas-srv"]; !ok || diskAfterDel["cas-srv-2"].ID != "cas-srv-2" {
		t.Fatalf("DeleteScope clobbered concurrent CAS servers: %+v", diskAfterDel)
	}

	// Step 4: Concurrent UpsertScope + SaveConfigCAS under -race (zero deadlock, valid JSON).
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 8; i++ {
			_ = reg.UpsertScope(ScopeGlobal, Config{ID: "legacy-conc", Command: "echo", Args: []string{"a"}})
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 8; i++ {
			sv, dig, derr := ReadConfigDocument(globalPath)
			if derr == nil {
				sv["cas-conc"] = Config{ID: "cas-conc", Command: "echo", Args: []string{"b"}}
				_, _ = SaveConfigCAS(globalPath, sv, dig)
			}
		}
	}()
	wg.Wait()
	if _, _, err := ReadConfigDocument(globalPath); err != nil {
		t.Fatalf("mcp.json corrupted after concurrent writers: %v", err)
	}
}

package lsp

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestP4WP1R2SyncLRU proves true LRU eviction of disk-sync bindings: the 256-entry cap and the
// 1 MiB path-byte budget evict oldest-used, reads and overwrites refresh, evicted bindings become
// absent (never-published), and a wrong generation never touches the cache.
func TestP4WP1R2SyncLRU(t *testing.T) {
	root := t.TempDir()
	writeWorkspaceFile(t, root, "main.go", "package main\n")
	_, svc := newHostTestService(t, root, goServer())
	view := hostStartForTest(t, svc, "go")
	gen := view.Generation

	// Fill beyond the entry cap: oldest evicted, newest retained, exact bound.
	for i := 0; i < maxHostSyncEntries+20; i++ {
		svc.RecordSync("go", gen, fmt.Sprintf("f%03d.go", i), i+1, "d")
	}
	// The oldest entries must be gone (evicted, not refused): f000 fell out.
	if _, ok := svc.SyncedVersion("go", gen, "f000.go"); ok {
		t.Fatal("oldest entry retained beyond cap — eviction did not happen")
	}
	newest := fmt.Sprintf("f%03d.go", maxHostSyncEntries+19)
	if _, ok := svc.SyncedVersion("go", gen, newest); !ok {
		t.Fatal("newest entry missing — overflow was refused instead of evicting")
	}
	// Exactly bounded.
	count := 0
	for i := 0; i < maxHostSyncEntries+20; i++ {
		if _, ok := svc.SyncedVersion("go", gen, fmt.Sprintf("f%03d.go", i)); ok {
			count++
		}
	}
	if count > maxHostSyncEntries {
		t.Fatalf("entries = %d > cap %d", count, maxHostSyncEntries)
	}

	// Read refresh: touching a middle entry protects it while an untouched newer-at-write entry evicts.
	protected := fmt.Sprintf("f%03d.go", maxHostSyncEntries+5)
	if _, ok := svc.SyncedVersion("go", gen, protected); !ok {
		t.Fatal("protected entry missing before refresh test")
	}
	victim := fmt.Sprintf("f%03d.go", maxHostSyncEntries+6)
	// Refresh every surviving entry except the victim, oldest-first: afterwards the victim is the
	// unique least-recently-used binding and must be the first eviction.
	for i := 20; i < maxHostSyncEntries+20; i++ {
		p := fmt.Sprintf("f%03d.go", i)
		if p == victim {
			continue
		}
		svc.SyncedVersion("go", gen, p)
	}
	for i := 0; i < 30; i++ {
		svc.RecordSync("go", gen, fmt.Sprintf("x%02d.go", i), 1, "d")
	}
	if _, ok := svc.SyncedVersion("go", gen, protected); !ok {
		t.Fatal("read-refreshed entry evicted — not true LRU")
	}
	if _, ok := svc.SyncedVersion("go", gen, victim); ok {
		t.Fatal("unrefreshed entry survived — eviction not ordered by use")
	}

	// Overwrite refreshes: rewriting an old key protects it.
	svc.RecordSync("go", gen, victim, 99, "d2")
	for i := 0; i < 30; i++ {
		svc.RecordSync("go", gen, fmt.Sprintf("y%02d.go", i), 1, "d")
	}
	if d, ok := svc.SyncedVersion("go", gen, victim); !ok || d.Version != 99 {
		t.Fatalf("overwritten entry lost or stale: %+v ok=%v", d, ok)
	}

	// Wrong generation never reads nor writes.
	if _, ok := svc.SyncedVersion("go", gen+999, victim); ok {
		t.Fatal("wrong generation read a binding")
	}
	before, _ := svc.SyncedVersion("go", gen, victim)
	svc.RecordSync("go", gen+999, victim, 100, "evil")
	after, _ := svc.SyncedVersion("go", gen, victim)
	if before != after {
		t.Fatal("wrong generation mutated a binding")
	}
}

// TestP4WP1R2SyncLRUPathBytes proves the path-byte budget evicts under true LRU accounting with
// long synthetic paths.
func TestP4WP1R2SyncLRUPathBytes(t *testing.T) {
	root := t.TempDir()
	writeWorkspaceFile(t, root, "main.go", "package main\n")
	_, svc := newHostTestService(t, root, goServer())
	view := hostStartForTest(t, svc, "go")
	gen := view.Generation
	// A handful of very long paths: each ~256KiB of the 1MiB budget.
	long := func(tag string) string { return tag + "/" + strings.Repeat("p", 200<<10) + ".go" }
	first := long("first")
	svc.RecordSync("go", gen, first, 1, "d")
	for i := 0; i < 6; i++ {
		svc.RecordSync("go", gen, long(fmt.Sprintf("n%d", i)), 1, "d")
	}
	if _, ok := svc.SyncedVersion("go", gen, first); ok {
		t.Fatal("oldest long-path entry retained beyond byte budget")
	}
	if _, ok := svc.SyncedVersion("go", gen, long("n5")); !ok {
		t.Fatal("newest long-path entry missing")
	}
}

func hostStartForTest(t *testing.T, svc *HostService, language string) HostServerView {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	view, err := svc.Start(ctx, language)
	if err != nil {
		t.Fatal(err)
	}
	return view
}

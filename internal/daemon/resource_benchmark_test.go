package daemon

import (
	"context"
	"testing"
)

func TestWorkspaceResourceSnapshotIsIndependentOfAdmission(t *testing.T) {
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME"} {
		t.Setenv(key, t.TempDir())
	}
	var admissionReads int
	m := NewWorkspaceManager(WorkspaceManagerConfig{IdleTimeout: -1, MemoryUsage: func() uint64 {
		admissionReads++
		return 1
	}})
	defer m.StopAll(context.Background())
	client := &AuthenticatedClient{ClientID: "observer", WorkspaceScopes: []string{"*"}}
	var ids []string
	for range 2 {
		v, err := m.Open(t.Context(), client, t.TempDir(), false)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, v.Workspace.WorkspaceID)
	}
	before := admissionReads
	stats := m.ResourceSnapshot(t.Context())
	if admissionReads != before || stats.Process.HeapInuseBytes <= 1 || len(stats.Workspaces) != len(ids) {
		t.Fatalf("admission reads %d -> %d, snapshot: %+v", before, admissionReads, stats)
	}
	for _, id := range ids {
		if size := stats.Workspaces[id].SQLite.DatabaseBytes; size == nil || *size <= 0 {
			t.Fatalf("missing live workspace database for %s", id)
		}
	}
}

// Keep activation and migration outside the sample. The admission counter and
// the more expensive on-demand observation must never share a hot path.
func BenchmarkWorkspaceMemory(b *testing.B) {
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME"} {
		b.Setenv(key, b.TempDir())
	}
	m := NewWorkspaceManager(WorkspaceManagerConfig{IdleTimeout: -1})
	defer m.StopAll(context.Background())
	client := &AuthenticatedClient{ClientID: "observer", WorkspaceScopes: []string{"*"}}
	for range 4 {
		if _, err := m.Open(b.Context(), client, b.TempDir(), false); err != nil {
			b.Fatal(err)
		}
	}
	b.Run("admission", func(b *testing.B) {
		var stats WorkspaceBudgetStats
		for b.Loop() {
			stats = m.BudgetStats()
		}
		b.ReportMetric(float64(stats.MemoryBytes), "heapInuse-B")
	})
	b.Run("observation", func(b *testing.B) {
		var snapshot ResourceSnapshot
		for b.Loop() {
			snapshot = m.ResourceSnapshot(b.Context())
		}
		b.ReportMetric(float64(snapshot.Process.HeapInuseBytes), "heapInuse-B")
		if rss := snapshot.Process.RSSBytes; rss != nil {
			b.ReportMetric(float64(*rss), "rss-B")
		}
		if footprint := snapshot.Process.PhysFootprintBytes; footprint != nil {
			b.ReportMetric(float64(*footprint), "footprint-B")
		}
		var db, wal int64
		for _, workspace := range snapshot.Workspaces {
			if size := workspace.SQLite.DatabaseBytes; size != nil {
				db += *size
			}
			if size := workspace.SQLite.WALBytes; size != nil {
				wal += *size
			}
		}
		b.ReportMetric(float64(db), "db-B")
		b.ReportMetric(float64(wal), "wal-B")
	})
}

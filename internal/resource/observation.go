package resource

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"runtime"
	"time"
)

// ProcessStats is process-wide, even when requested through a single workspace.
// Nil means not measured; RSS, Go heap and physical footprint overlap.
type ProcessStats struct {
	HeapAllocBytes     uint64     `json:"heapAllocBytes"`
	HeapInuseBytes     uint64     `json:"heapInuseBytes"`
	SysBytes           uint64     `json:"sysBytes"`
	RSSBytes           *uint64    `json:"rssBytes"`
	PhysFootprintBytes *uint64    `json:"physFootprintBytes"`
	Children           ChildStats `json:"children"`
}

// ObserveProcess is for explicit diagnostics, not admission or per-turn polling.
func ObserveProcess(ctx context.Context) ProcessStats {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	rss, footprint := processMemory(os.Getpid())
	return ProcessStats{
		HeapAllocBytes: ms.HeapAlloc, HeapInuseBytes: ms.HeapInuse, SysBytes: ms.Sys,
		RSSBytes: rss, PhysFootprintBytes: footprint, Children: observeChildren(ctx),
	}
}

// SQLiteStats separates file lengths from live connection settings. The driver
// does not expose sqlite3_db_status; a configured cache size is not usage.
type SQLiteStats struct {
	DatabaseBytes *int64     `json:"databaseBytes"`
	WALBytes      *int64     `json:"walBytes"`
	Pages         *PageStats `json:"pages"`
}

type PageStats struct {
	PageSizeBytes int64 `json:"pageSizeBytes"`
	PageCount     int64 `json:"pageCount"`
	FreelistCount int64 `json:"freelistCount"`
	// Positive values are pages; negative values are KiB, per PRAGMA cache_size.
	CacheSize int64 `json:"cacheSize"`
}

// ObserveSQLite never opens another pool, changes a pragma or checkpoints a WAL.
// The store has a single connection; don't queue behind a busy transaction.
func ObserveSQLite(ctx context.Context, db *sql.DB, path string) SQLiteStats {
	var out SQLiteStats
	if ctx.Err() != nil {
		return out
	}
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		size := info.Size()
		out.DatabaseBytes = &size
	}
	if info, err := os.Stat(path + "-wal"); err == nil && info.Mode().IsRegular() {
		size := info.Size()
		out.WALBytes = &size
	} else if errors.Is(err, os.ErrNotExist) && out.DatabaseBytes != nil {
		out.WALBytes = new(int64)
	}
	if db.Stats().Idle == 0 {
		return out
	}
	// A writer can take the idle connection between Stats and QueryRowContext.
	ctx, cancel := context.WithTimeout(ctx, 25*time.Millisecond)
	defer cancel()
	var pages PageStats
	if err := db.QueryRowContext(ctx, `SELECT page_size, page_count, freelist_count, cache_size
		FROM pragma_page_size, pragma_page_count, pragma_freelist_count, pragma_cache_size`).Scan(
		&pages.PageSizeBytes, &pages.PageCount, &pages.FreelistCount, &pages.CacheSize); err == nil {
		out.Pages = &pages
	}
	return out
}

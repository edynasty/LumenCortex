package session

import (
	"context"

	"github.com/edynasty/LumenCortex/internal/resource"
)

// SQLiteStats samples the same connection and files used by the live store.
func (s *Store) SQLiteStats(ctx context.Context) resource.SQLiteStats {
	return resource.ObserveSQLite(ctx, s.db, s.path)
}

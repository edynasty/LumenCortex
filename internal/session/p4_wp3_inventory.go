package session

import "context"

// InventorySessionIDs includes inactive and fenced owners. A remote eval host
// lists kernels per owner; do not hydrate session contents or hold a database
// connection across those calls.
func (s *Store) InventorySessionIDs(ctx context.Context) ([]string, error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	return selectStrings(ctx, conn, "SELECT id FROM sessions")
}

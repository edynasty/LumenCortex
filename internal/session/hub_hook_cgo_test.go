//go:build cgo

package session

import (
	"context"

	"github.com/mattn/go-sqlite3"
)

func setLeaseUpdateHook(ctx context.Context, store *Store, onUpdate func()) error {
	conn, err := store.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	return conn.Raw(func(driverConn any) error {
		sc := driverConn.(*sqlite3.SQLiteConn)
		if onUpdate == nil {
			sc.RegisterUpdateHook(nil)
			return nil
		}
		sc.RegisterUpdateHook(func(op int, _ string, table string, _ int64) {
			if op == sqlite3.SQLITE_UPDATE && table == "work_unit_leases" {
				onUpdate()
			}
		})
		return nil
	})
}

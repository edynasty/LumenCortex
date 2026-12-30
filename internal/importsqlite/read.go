// Package importsqlite opens existing local session indexes without creating a
// database or journal sidecars. Callers supply only fixed queries over session data.
package importsqlite

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"

	"github.com/edynasty/LumenCortex/internal/safefs"
	_ "github.com/mattn/go-sqlite3"
)

// Read confines the database and its sidecars to a pinned source root. SQLite
// reopens by filename, so also check that name against the descriptor before
// and after the read transaction. Never ignore an uncheckpointed WAL.
func Read(ctx context.Context, root *safefs.Root, dir, name string, read func(*sql.Tx) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f, info, err := root.OpenRegular(name, 64<<30)
	if err != nil {
		return err
	}
	defer f.Close()
	path := filepath.Join(dir, name)
	unchanged := func() bool {
		current, err := os.Lstat(path)
		return err == nil && os.SameFile(info, current)
	}
	if !unchanged() {
		return errors.New("session database was replaced")
	}
	var wal, shm bool
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		side, stat, err := root.OpenRegular(name+suffix, 4<<30)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		side.Close()
		switch suffix {
		case "-wal":
			wal = stat.Size() > 0
		case "-shm":
			shm = true
		case "-journal":
			if stat.Size() > 0 {
				return errors.New("session database has an outstanding rollback journal")
			}
		}
	}
	// SQLite's mode=ro alone can create or update shared memory. A closed
	// WAL-mode database without sidecars needs immutable to open read-only.
	options := "mode=ro&_query_only=1&_busy_timeout=250&readonly_shm=1"
	if !wal {
		options += "&immutable=1"
	} else if !shm {
		return errors.New("session database WAL has no read-only shared index")
	}
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: options}
	db, err := sql.Open("sqlite3", uri.String())
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "PRAGMA trusted_schema=OFF"); err != nil {
		return err
	}
	if err := read(tx); err != nil {
		return err
	}
	if !unchanged() {
		return errors.New("session database was replaced")
	}
	return ctx.Err()
}

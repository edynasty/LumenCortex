//go:build darwin

package safefs

import (
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestD5OwnedDarwinCatalogSyncPrimitive(t *testing.T) {
	d, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	f, e := os.OpenFile(filepath.Join(d, "owned"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	if _, e = f.WriteString("owned-catalog-sync-sample"); e != nil {
		t.Fatal(e)
	}
	if e = f.Sync(); e != nil {
		t.Fatal(e)
	}
	var fs unix.Statfs_t
	if e = unix.Fstatfs(int(f.Fd()), &fs); e != nil {
		t.Fatal(e)
	}
	s := strings.TrimRight(string(fs.Fstypename[:]), "\x00")
	_, full := unix.FcntlInt(f.Fd(), unix.F_FULLFSYNC, 0)
	pd, e := os.Open(d)
	if e != nil {
		t.Fatal(e)
	}
	defer pd.Close()
	dirSync := pd.Sync()
	t.Logf("owned Darwin filesystem=%s file fsync=OK F_FULLFSYNC=%v parent fsync=%v; successful syscalls are not power-loss qualification", s, full, dirSync)
	if dirSync != nil {
		t.Fatal(dirSync)
	}
}

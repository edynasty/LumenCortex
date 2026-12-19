//go:build !unix

package host

import "os"

// Platforms without anchored openat semantics cannot prove symlink-free resolution; controlled
// reads are refused closed rather than falling back to raceable path walking.
func p4OpenControlledFile(_, _ string) (*os.File, error) {
	return nil, errP4FileUnsupported
}

func p4ReadOpenedFile(f *os.File, _ int64) ([]byte, error) {
	f.Close()
	return nil, errP4FileUnsupported
}

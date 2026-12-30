package appswap

import "golang.org/x/sys/unix"

// Exercise the same atomic state transitions in Linux tests without enabling
// Desktop update handoff outside macOS.
func (p *plan) exchange() error {
	return unix.Renameat2(int(p.files[parentDir].Fd()), bundle, int(p.files[stageDir].Fd()), bundle, unix.RENAME_EXCHANGE)
}

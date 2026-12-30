package bot

import (
	"os"

	"golang.org/x/sys/unix"
)

func installStage(parent *os.File, stage, id string) error {
	fd := int(parent.Fd())
	return unix.Renameat2(fd, stage, fd, id, unix.RENAME_NOREPLACE)
}

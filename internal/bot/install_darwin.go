package bot

import (
	"os"

	"golang.org/x/sys/unix"
)

func installStage(parent *os.File, stage, id string) error {
	fd := int(parent.Fd())
	return unix.RenameatxNp(fd, stage, fd, id, unix.RENAME_EXCL)
}

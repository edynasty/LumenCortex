//go:build darwin || linux

package repository

import (
	"context"
	"strings"

	"github.com/edynasty/LumenCortex/internal/commandeffect"
	"golang.org/x/sys/unix"
)

// Pin each parent while walking it. A concurrent symlink swap must not turn
// reverting an untracked file into an unlink outside the authorized checkout.
func removeUntrackedGitFile(ctx context.Context, root, path string) error {
	if !isValidGitRepoPath(path) {
		return ErrGitDiffPairForbiddenPath
	}
	const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	fd, err := unix.Open(root, flags, 0)
	if err != nil {
		return err
	}
	for {
		part, rest, more := strings.Cut(path, "/")
		if !more {
			break
		}
		next, err := unix.Openat(fd, part, flags, 0)
		unix.Close(fd)
		if err != nil {
			return err
		}
		fd, path = next, rest
	}
	defer unix.Close(fd)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := unix.Unlinkat(fd, path, 0); err != nil {
		return err
	}
	commandeffect.Mark(ctx)
	return nil
}

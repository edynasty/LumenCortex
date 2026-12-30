//go:build linux || darwin

package bot

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func fileID(st *unix.Stat_t) string {
	return fmt.Sprintf("%x:%x", uint64(st.Dev), uint64(st.Ino))
}

func directoryID(d *os.File, private bool) (string, error) {
	var st unix.Stat_t
	if err := unix.Fstat(int(d.Fd()), &st); err != nil {
		return "", err
	}
	if st.Uid != uint32(os.Geteuid()) || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Mode&0022 != 0 || private && st.Mode&0777 != 0700 {
		return "", ErrInvalid
	}
	return fileID(&st), nil
}

func privateFile(st *unix.Stat_t) bool {
	return st.Mode&unix.S_IFMT == unix.S_IFREG && st.Nlink == 1 && st.Uid == uint32(os.Geteuid()) && st.Mode&0777 == 0600
}

func checkFile(f *os.File) error {
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return err
	}
	if !privateFile(&st) {
		return ErrInvalid
	}
	return nil
}

// Do not open and close a live SQLite inode here: that would drop process-wide
// POSIX record locks. Include the fixed sidecars SQLite and migrations may use.
func databaseID(d *os.File) (string, error) {
	const db = "lumencortex.db"
	var id string
	for _, name := range []string{db, db + "-wal", db + "-shm", db + "-journal", "db.lock", "bind.lock", "checkpoint.lock", "checkpoint.pending", "checkpoint.pending.tmp", "backups", "runs"} {
		var st unix.Stat_t
		err := unix.Fstatat(int(d.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW)
		if name != db && errors.Is(err, unix.ENOENT) {
			continue
		}
		if err != nil {
			return "", err
		}
		if name == "backups" || name == "runs" {
			if st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != uint32(os.Geteuid()) || st.Mode&0022 != 0 {
				return "", ErrInvalid
			}
			continue
		}
		if !privateFile(&st) {
			return "", ErrInvalid
		}
		if name == db {
			id = fileID(&st)
		}
	}
	return id, nil
}

func mkdirStage(parent *os.File, name, id string) error {
	var st unix.Stat_t
	fd := int(parent.Fd())
	if err := unix.Fstatat(fd, id, &st, unix.AT_SYMLINK_NOFOLLOW); err == nil {
		return ErrConflict
	} else if !errors.Is(err, unix.ENOENT) {
		return err
	}
	return unix.Mkdirat(fd, name, 0700)
}

func openSkillFile(d *os.File) (*os.File, string, error) {
	fd, err := unix.Openat(int(d.Fd()), skillFile, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, "", err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		unix.Close(fd)
		return nil, "", err
	}
	return os.NewFile(uintptr(fd), skillFile), fileID(&st), nil
}

// Unlink only the checked leaf on its pinned parent. Never recursively delete
// a directory: it may contain independently owned supplemental resources.
func removeSkill(parent, d *os.File, name, dirID, inode string) error {
	var st unix.Stat_t
	if err := unix.Fstatat(int(parent.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil || fileID(&st) != dirID {
		return ErrConflict
	}
	if err := unix.Fstatat(int(d.Fd()), skillFile, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil || fileID(&st) != inode || !privateFile(&st) {
		return ErrConflict
	}
	if err := unix.Unlinkat(int(d.Fd()), skillFile, 0); err != nil || d.Sync() != nil {
		return ErrUnknown
	}
	if err := unix.Fstatat(int(parent.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil || fileID(&st) != dirID {
		return ErrUnknown
	}
	if err := unix.Unlinkat(int(parent.Fd()), name, unix.AT_REMOVEDIR); err != nil {
		if errors.Is(err, unix.ENOTEMPTY) || errors.Is(err, unix.EEXIST) {
			return nil
		}
		return ErrUnknown
	}
	if err := parent.Sync(); err != nil {
		return ErrUnknown
	}
	return nil
}

func lockHome(d *os.File, write bool) error {
	op := unix.LOCK_SH
	if write {
		op = unix.LOCK_EX
	}
	return unix.Flock(int(d.Fd()), op)
}

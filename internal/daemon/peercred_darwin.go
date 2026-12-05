//go:build darwin

package daemon

import (
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

const maxUnixSocketPathBytes = 104

// verifyUnixPeerCred verifies on macOS that the connected Unix socket peer has the same effective
// UID as the daemon using LOCAL_PEERCRED (and fetches LOCAL_PEERPID for diagnostics).
func verifyUnixPeerCred(conn net.Conn) (PeerCredentials, error) {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return PeerCredentials{}, fmt.Errorf("%w: non-unix connection %T", ErrPeerMismatch, conn)
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return PeerCredentials{}, fmt.Errorf("%w: syscall conn: %v", ErrPeerMismatch, err)
	}
	var (
		creds   PeerCredentials
		sockErr error
	)
	if err := raw.Control(func(fd uintptr) {
		xu, err := unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
		if err != nil {
			sockErr = err
			return
		}
		pid, _ := unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID)
		gid := -1
		if xu.Ngroups > 0 {
			gid = int(xu.Groups[0])
		}
		creds = PeerCredentials{
			UID: int(xu.Uid),
			GID: gid,
			PID: pid,
		}
	}); err != nil {
		return PeerCredentials{}, fmt.Errorf("%w: control: %v", ErrPeerMismatch, err)
	}
	if sockErr != nil {
		return PeerCredentials{}, fmt.Errorf("%w: getsockopt LOCAL_PEERCRED: %v", ErrPeerMismatch, sockErr)
	}
	if creds.UID != os.Geteuid() {
		return PeerCredentials{}, fmt.Errorf("%w: peer uid %d != euid %d", ErrPeerMismatch, creds.UID, os.Geteuid())
	}
	return creds, nil
}

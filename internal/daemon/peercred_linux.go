//go:build linux

package daemon

import (
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

const maxUnixSocketPathBytes = 108

// verifyUnixPeerCred verifies on Linux that the connected Unix socket peer has the same effective
// UID as the daemon using SO_PEERCRED.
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
		ucred, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		if err != nil {
			sockErr = err
			return
		}
		creds = PeerCredentials{
			UID: int(ucred.Uid),
			GID: int(ucred.Gid),
			PID: int(ucred.Pid),
		}
	}); err != nil {
		return PeerCredentials{}, fmt.Errorf("%w: control: %v", ErrPeerMismatch, err)
	}
	if sockErr != nil {
		return PeerCredentials{}, fmt.Errorf("%w: getsockopt SO_PEERCRED: %v", ErrPeerMismatch, sockErr)
	}
	if creds.UID != os.Geteuid() {
		return PeerCredentials{}, fmt.Errorf("%w: peer uid %d != euid %d", ErrPeerMismatch, creds.UID, os.Geteuid())
	}
	return creds, nil
}

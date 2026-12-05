//go:build !darwin && !linux && !windows

package daemon

import (
	"fmt"
	"net"
	"runtime"
)

const maxUnixSocketPathBytes = 104

func verifyUnixPeerCred(net.Conn) (PeerCredentials, error) {
	return PeerCredentials{}, fmt.Errorf("%w: unsupported platform %s", ErrPeerMismatch, runtime.GOOS)
}

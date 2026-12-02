//go:build windows

package daemon

import "net"

const maxUnixSocketPathBytes = 0

func verifyUnixPeerCred(net.Conn) (PeerCredentials, error) {
	return PeerCredentials{}, ErrWindowsIPCNotAuthorized
}

// Package daemon implements the HP-P2 Local Go Daemon host over LumenCortex Core: local Unix
// domain socket IPC with peer-credential authentication, per-client token and capability storage,
// bounded outbound revocation (P2-ENG-03), single-instance lifecycle, canonical workspace pool,
// durable command receipts (P2-ENG-02), and single-writer configuration coordination.
//
// The daemon is a host over the existing runtime.Engine and runtime.RunSupervisor; it never owns a
// second runtime, session store, or recovery system.
package daemon

import (
	"errors"
	"net"
)

// PeerCredentials identifies the local OS peer connected over a Unix domain socket.
type PeerCredentials struct {
	UID int
	GID int
	PID int
}

var (
	// ErrPeerMismatch reports that the connected Unix socket peer does not match this daemon's
	// effective UID or could not be authenticated by the OS kernel.
	ErrPeerMismatch = errors.New("daemon: peer credentials do not match daemon effective uid")
	// ErrWindowsIPCNotAuthorized reports that Windows named-pipe IPC is intentionally disabled in
	// HP-P2 until separately authorized and natively verified.
	ErrWindowsIPCNotAuthorized = errors.New("daemon: Windows named-pipe IPC is not authorized in HP-P2")
)

// peerCredListener wraps a net.Listener and verifies kernel peer credentials on every accepted
// Unix socket connection before any HTTP bytes are parsed.
type peerCredListener struct {
	net.Listener
	verify func(net.Conn) (PeerCredentials, error)
}

type peerAuthedConn struct {
	net.Conn
	creds PeerCredentials
}

func (l *peerCredListener) Close() error {
	if l == nil || l.Listener == nil {
		return nil
	}
	return l.Listener.Close()
}

func (l *peerCredListener) Accept() (net.Conn, error) {
	if l == nil || l.Listener == nil {
		return nil, net.ErrClosed
	}
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		fn := l.verify
		if fn == nil {
			fn = verifyUnixPeerCred
		}
		creds, err := fn(c)
		if err != nil {
			_ = c.Close()
			continue
		}
		return &peerAuthedConn{Conn: c, creds: creds}, nil
	}
}

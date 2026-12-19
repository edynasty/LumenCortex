package runtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"

	"github.com/edynasty/LumenCortex/internal/terminal"
)

// Host terminal management (CORE-P4-SubWP1): the Engine owns exactly one terminal manager per
// workspace instance. This layer resolves scope and canonical working directories through the
// same checkout machinery a run uses; it exposes no wire types and imports no host contract.

var ErrTerminalUnsupported = errors.New("terminal hosting is unavailable in this runtime state")

// HostTerminalManager returns the Engine's terminal manager, creating it on first use pinned to
// serverInstanceID: the daemon's handshake instance identity in production, or a random ephemeral
// identity in embedded/tests. The identity is NEVER the database incarnation or the workspace
// path — neither is a server instance, and both are guessable or stable across restarts in ways
// that would make stale-reference confusion possible.
func (e *Engine) HostTerminalManager(serverInstanceID string) (*terminal.Manager, error) {
	e.terminalsMu.Lock()
	defer e.terminalsMu.Unlock()
	if e.terminalsClosed {
		return nil, ErrTerminalUnsupported
	}
	if serverInstanceID == "" {
		serverInstanceID = e.ephemeralInstanceID()
	}
	if e.terminals == nil {
		e.terminals = terminal.NewManager(serverInstanceID)
		e.terminalInstanceIDPinned = serverInstanceID
	}
	return e.terminals, nil
}

// ephemeralInstanceID is the random per-Engine fallback identity of embedded and test transports.
// It is generated once, never derived from durable state.
func (e *Engine) ephemeralInstanceID() string {
	if e.terminalInstanceIDPinned != "" {
		return e.terminalInstanceIDPinned
	}
	e.terminalInstanceIDPinned = "eng_" + randomHex(12)
	return e.terminalInstanceIDPinned
}

// HostTerminalCwd resolves and validates the real working directory a terminal of this scope
// starts in, using the same checkout resolution a run uses. The symbolic kind is all the wire may
// ever carry; the path itself never leaves the process.
func (e *Engine) HostTerminalCwd(ctx context.Context, sessionID string) (cwd string, kind terminal.CwdKind, err error) {
	if sessionID == "" {
		return e.workspace, terminal.CwdWorkspace, nil
	}
	identity, err := e.SessionRuntime(ctx, sessionID)
	if err != nil {
		return "", "", err
	}
	path, err := e.agentWorkspace(ctx, sessionID)
	if err != nil {
		return "", "", err
	}
	if identity.Kind == RuntimeLocal {
		return path, terminal.CwdSessionLocal, nil
	}
	return path, terminal.CwdSessionWorktree, nil
}

// Manager.Close bounds its reap wait. A timeout is not proof of process exit;
// keep an unresolved manager visible to inventory and never certify cleanup.
func (e *Engine) closeTerminals() error {
	e.terminalsMu.Lock()
	e.terminalsClosed = true
	manager := e.terminals
	e.terminalsMu.Unlock()
	if manager == nil {
		return nil
	}
	manager.Close()
	if live, pending := manager.Snapshot(); live != 0 || pending != 0 {
		return errors.New("terminal cleanup not confirmed")
	}
	e.terminalsMu.Lock()
	e.terminals = nil
	e.terminalsMu.Unlock()
	return nil
}

// HostServerInstanceID resolves the server-instance identity embedded in terminal and language
// server references: the pinned manager identity when it exists, the caller-supplied daemon
// instance otherwise, or the random ephemeral fallback.
func (e *Engine) HostServerInstanceID(serverInstanceID string) string {
	if serverInstanceID != "" {
		return serverInstanceID
	}
	// The ephemeral fallback is minted once under the terminal mutex: concurrent embedded or
	// test callers never race the pinning field, and HostTerminalManager — already holding the
	// same mutex when it calls the helper — never recurses because the helper never locks.
	e.terminalsMu.Lock()
	defer e.terminalsMu.Unlock()
	return e.ephemeralInstanceID()
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

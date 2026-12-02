package daemon

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/runlock"
)

const (
	DefaultProfileName = "default"
	endpointFileName   = "endpoint.json"
	socketFileName     = "daemon.sock"
	daemonLockID       = "daemon"
)

var (
	ErrDaemonAlreadyRunning = errors.New("daemon: another daemon instance already holds this profile")
	ErrSocketPathTooLong    = errors.New("daemon: Unix domain socket path exceeds OS sun_path limit")
	ErrInsecureRuntimePath  = errors.New("daemon: runtime or state path failed ownership/permission verification")
)

var validProfileName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,31}$`)

// ProfilePaths holds the resolved, profile-isolated runtime and durable state paths for one local
// daemon instance.
type ProfilePaths struct {
	Profile      string
	RuntimeDir   string
	StateDir     string
	SocketPath   string
	EndpointPath string
}

// ResolveProfilePaths computes profile-scoped runtime and state paths. Explicit runtimeDir or
// stateDir overrides are honored directly (used by CLI flags and tests).
func ResolveProfilePaths(profile, runtimeDir, stateDir string) (ProfilePaths, error) {
	if strings.TrimSpace(profile) == "" {
		profile = DefaultProfileName
	}
	if !validProfileName.MatchString(profile) {
		return ProfilePaths{}, fmt.Errorf("daemon: invalid profile name %q", profile)
	}
	if runtimeDir == "" {
		var err error
		runtimeDir, err = defaultRuntimeDir(profile)
		if err != nil {
			return ProfilePaths{}, err
		}
	}
	if stateDir == "" {
		var err error
		stateDir, err = defaultStateDir(profile)
		if err != nil {
			return ProfilePaths{}, err
		}
	}
	rtAbs, err := filepath.Abs(runtimeDir)
	if err != nil {
		return ProfilePaths{}, err
	}
	stAbs, err := filepath.Abs(stateDir)
	if err != nil {
		return ProfilePaths{}, err
	}
	sockPath := filepath.Join(rtAbs, socketFileName)
	return ProfilePaths{
		Profile:      profile,
		RuntimeDir:   rtAbs,
		StateDir:     stAbs,
		SocketPath:   sockPath,
		EndpointPath: filepath.Join(rtAbs, endpointFileName),
	}, nil
}

func defaultRuntimeDir(profile string) (string, error) {
	if xdg := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(xdg) {
		return filepath.Join(xdg, "lumencortex", profile), nil
	}
	// Keep Unix socket path short enough for macOS sun_path (104 bytes).
	uid := os.Geteuid()
	if uid < 0 {
		uid = 0
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("lcx-d-%d-%s", uid, profile)), nil
}

func defaultStateDir(profile string) (string, error) {
	if xdg := os.Getenv("XDG_STATE_HOME"); filepath.IsAbs(xdg) {
		return filepath.Join(xdg, "lumencortex", "daemon", profile), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("daemon: state dir: %w", err)
	}
	return filepath.Join(home, ".local", "state", "lumencortex", "daemon", profile), nil
}

// EndpointInfo is the rendezvous document published atomically to <runtimeDir>/endpoint.json while
// the daemon holds its single-instance lock.
type EndpointInfo struct {
	ServerInstanceID string    `json:"serverInstanceId"`
	Profile          string    `json:"profile"`
	PID              int       `json:"pid"`
	SocketPath       string    `json:"socketPath"`
	HostAPI          string    `json:"hostApi"`
	WireProtocol     string    `json:"wireProtocol"`
	StartedAt        time.Time `json:"startedAt"`
}

// Instance holds the exclusive single-instance daemon lock, the bound Unix domain socket listener,
// and the published endpoint.json rendezvous metadata.
type Instance struct {
	Paths    ProfilePaths
	Endpoint EndpointInfo
	Listener net.Listener
	lock     *runlock.Lock
}

// AcquireInstance acquires the single-instance daemon lock, validates private directory ownership
// and Unix sun_path length (zero TCP fallback), safely cleans up any stale socket left by a dead
// process, binds the 0600 Unix domain socket, and atomically writes endpoint.json.
func AcquireInstance(paths ProfilePaths) (*Instance, error) {
	if runtime.GOOS == "windows" {
		return nil, ErrWindowsIPCNotAuthorized
	}
	if maxUnixSocketPathBytes > 0 && len(paths.SocketPath) >= maxUnixSocketPathBytes {
		return nil, fmt.Errorf("%w: %q is %d bytes (limit < %d); set --runtime-dir to a shorter path",
			ErrSocketPathTooLong, paths.SocketPath, len(paths.SocketPath), maxUnixSocketPathBytes)
	}
	if err := ensurePrivateDirOwned(paths.RuntimeDir); err != nil {
		return nil, err
	}
	if err := ensurePrivateDirOwned(paths.StateDir); err != nil {
		return nil, err
	}

	lock, err := runlock.TryAcquire(paths.RuntimeDir, daemonLockID)
	if err != nil {
		if errors.Is(err, runlock.ErrHeld) {
			return nil, ErrDaemonAlreadyRunning
		}
		return nil, fmt.Errorf("daemon: acquire instance lock: %w", err)
	}
	releaseLock := true
	defer func() {
		if releaseLock {
			_ = lock.Release()
		}
	}()

	// Safe stale socket cleanup ONLY while holding the exclusive daemon lock: verify it is a
	// socket owned by our effective UID before unlinking, never unlinking a regular file/symlink.
	if err := removeStaleSocketSafe(paths.SocketPath); err != nil {
		return nil, err
	}

	ln, err := net.Listen("unix", paths.SocketPath)
	if err != nil {
		return nil, fmt.Errorf("daemon: listen unix %q: %w", paths.SocketPath, err)
	}
	closeListener := true
	defer func() {
		if closeListener {
			_ = ln.Close()
			_ = os.Remove(paths.SocketPath)
		}
	}()
	if err := os.Chmod(paths.SocketPath, 0o600); err != nil {
		return nil, fmt.Errorf("daemon: chmod 0600 socket: %w", err)
	}

	var rnd [16]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return nil, err
	}
	ep := EndpointInfo{
		ServerInstanceID: "dmn_" + hex.EncodeToString(rnd[:]),
		Profile:          paths.Profile,
		PID:              os.Getpid(),
		SocketPath:       paths.SocketPath,
		HostAPI:          hostapi.APIVersion,
		WireProtocol:     hostapi.WireProtocolVersion,
		StartedAt:        time.Now().UTC(),
	}
	encoded, err := json.MarshalIndent(ep, "", "  ")
	if err != nil {
		return nil, err
	}
	encoded = append(encoded, '\n')
	if err := writeFileAtomicPrivate(paths.EndpointPath, encoded, 0o600); err != nil {
		return nil, fmt.Errorf("daemon: write endpoint.json: %w", err)
	}

	closeListener = false
	releaseLock = false
	return &Instance{
		Paths:    paths,
		Endpoint: ep,
		Listener: ln,
		lock:     lock,
	}, nil
}

// Close closes the socket listener, removes endpoint.json and daemon.sock owned by this instance,
// and releases the kernel single-instance lock.
func (i *Instance) Close() error {
	if i == nil {
		return nil
	}
	var errs []error
	if i.Listener != nil {
		if err := i.Listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			errs = append(errs, err)
		}
		i.Listener = nil
	}
	if err := os.Remove(i.Paths.EndpointPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, err)
	}
	if err := os.Remove(i.Paths.SocketPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, err)
	}
	if i.lock != nil {
		errs = append(errs, i.lock.Release())
		i.lock = nil
	}
	return errors.Join(errs...)
}

// ReadEndpoint reads <runtimeDir>/endpoint.json if present.
func ReadEndpoint(paths ProfilePaths) (EndpointInfo, error) {
	raw, err := os.ReadFile(paths.EndpointPath)
	if err != nil {
		return EndpointInfo{}, err
	}
	var ep EndpointInfo
	if err := json.Unmarshal(raw, &ep); err != nil {
		return EndpointInfo{}, fmt.Errorf("daemon: parse endpoint.json: %w", err)
	}
	return ep, nil
}

// IsRunning reports whether a live daemon currently holds the profile lock and exposes a reachable
// endpoint.
func IsRunning(paths ProfilePaths) (EndpointInfo, bool, error) {
	held, err := runlock.ExclusiveHeld(paths.RuntimeDir, daemonLockID)
	if err != nil {
		return EndpointInfo{}, false, err
	}
	if !held {
		return EndpointInfo{}, false, nil
	}
	ep, err := ReadEndpoint(paths)
	if err != nil {
		return EndpointInfo{}, true, err
	}
	return ep, true, nil
}

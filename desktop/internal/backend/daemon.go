package backend

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

// Daemon session (DESK-W3 DT-08, the only mode). Desktop reaches Core only through the local lcx
// daemon over its Unix socket: it opens no Engine or RunSupervisor of its own, so the daemon is the
// single holder of each workspace store. A Host refusal is the answer; nothing falls back to an
// in-process Engine.
const (
	// DaemonBinaryEnv names the lcx executable; without it, the lcx next to the running
	// executable (Contents/MacOS/lcx in the app bundle) and then lcx on PATH are used.
	DaemonBinaryEnv = "LCX_WAVE0_DAEMON"
	// daemonExecutableName is the companion executable shipped beside the app binary.
	daemonExecutableName = "lcx"
	// daemonTokenEnv supplies an already registered client token (the CLI reads the same name).
	daemonTokenEnv = "LCX_DAEMON_TOKEN"
	// daemonClientFileEnv overrides where Desktop keeps its registered client identity (tests).
	daemonClientFileEnv = "LCX_DESKTOP_DAEMON_CLIENT_FILE"
	// daemonRuntimeDirEnv and daemonStateDirEnv select a non-default daemon instance (tests).
	daemonRuntimeDirEnv = "LCX_DESKTOP_DAEMON_RUNTIME_DIR"
	daemonStateDirEnv   = "LCX_DESKTOP_DAEMON_STATE_DIR"
)

// Registration covers the interactive Desktop, never private Bot, Goal,
// Sentinel or dispatch capabilities. The owner grants those separately.
func desktopDaemonGrants() []string {
	grants := []string{}
	for _, c := range hostapi.SupportedCapabilities() {
		if hostapi.IsEmbeddedOnlyCapability(c) || hostapi.IsBotCapability(c) {
			continue
		}
		if c == hostapi.CapSessionContextExperience && !cognitionEnabled() {
			continue
		}
		grants = append(grants, c)
	}
	return grants
}

type daemonEndpoint struct {
	ServerInstanceID string    `json:"serverInstanceId"`
	PID              int       `json:"pid"`
	SocketPath       string    `json:"socketPath"`
	HostAPI          string    `json:"hostApi"`
	StartedAt        time.Time `json:"startedAt"`
	Commit           string    `json:"commit"`
	CommitTime       string    `json:"commitTime"`
	Modified         bool      `json:"modified"`
}

type daemonBuild struct {
	Version    string `json:"version"`
	Commit     string `json:"commit"`
	CommitTime string `json:"commitTime"`
	Modified   bool   `json:"modified"`
}

type daemonDiscovery struct {
	Running         *bool          `json:"running,omitempty"` // status only; absence is not proof of a stopped daemon
	RuntimeDir      string         `json:"runtimeDir,omitempty"`
	Endpoint        daemonEndpoint `json:"endpoint"`
	Companion       daemonBuild    `json:"companion"`
	Started         bool           `json:"started"`
	VerifiedDefault bool           `json:"verifiedDefault"`
}

type daemonClientRecord struct {
	ClientID string `json:"clientId"`
	Token    string `json:"token"`
}

// daemonConn is the process's one connection to the local daemon. It is independent of the open
// workspace, so configuration and credentials work on the Welcome screen.
type daemonConn struct {
	bin        string
	flags      []string
	file       string
	managed    bool         // only the bundled companion on the unmodified default profile
	updating   atomic.Bool  // also observed by already-issued workspace transports
	submitting atomic.Int64 // dispatches not necessarily visible in Core's inventory yet

	mu        sync.Mutex
	transport *hostclient.IPCTransport
	// execTransport carries only the blocking execution commands (longExecutionMethod), under
	// daemonExecutionCallTimeout; it is handshaken with transport and closed with it.
	execTransport  *hostclient.IPCTransport
	control        *hostclient.Client
	controlEpoch   string // opaque, replaced on each successful dial
	endpoint       daemonEndpoint
	record         daemonClientRecord
	companion      daemonBuild
	started        bool
	verified       bool
	restartReason  string
	restartBlocked string
	connectErr     error
	// run executes the daemon CLI; tests replace it.
	run func(ctx context.Context, args ...string) ([]byte, error)
	// initErr is why the connection could not be set up (no lcx executable). Every client call
	// answers it: a daemon session that cannot reach its daemon refuses instead of using Embedded.
	initErr error
}

// newDaemonConn sets up the daemon session's connection. It never returns nil: when the executable
// cannot be found the connection carries that UNAVAILABLE refusal, which is also returned.
func newDaemonConn() (*daemonConn, error) {
	bin, err := daemonExecutable()
	if err != nil {
		return &daemonConn{initErr: err}, err
	}
	var flags []string
	if dir := os.Getenv(daemonRuntimeDirEnv); dir != "" {
		flags = append(flags, "--runtime-dir", dir)
	}
	if dir := os.Getenv(daemonStateDirEnv); dir != "" {
		flags = append(flags, "--state-dir", dir)
	}
	file := os.Getenv(daemonClientFileEnv)
	if file == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			initErr := hostapi.NewError(hostapi.CodeUnavailable, "daemon session: "+err.Error())
			return &daemonConn{initErr: initErr}, initErr
		}
		file = filepath.Join(dir, "LumenCortex", "desktop-daemon-client.json")
	}
	d := &daemonConn{bin: bin, flags: flags, file: file}
	if len(flags) == 0 && os.Getenv(DaemonBinaryEnv) == "" && os.Getenv(daemonTokenEnv) == "" && os.Getenv(daemonClientFileEnv) == "" {
		info, statErr := os.Lstat(bin)
		d.managed = statErr == nil && info.Mode().IsRegular() && bin == bundledDaemonPath() &&
			strings.HasSuffix(bin, ".app/Contents/MacOS/"+daemonExecutableName)
	}
	d.run = func(ctx context.Context, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, d.bin, args...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("lcx %s: %w: %s", args[0]+" "+args[1], err, strings.TrimSpace(stderr.String()))
		}
		return out, nil
	}
	return d, nil
}

// daemonExecutable resolves the lcx executable: LCX_WAVE0_DAEMON, then the lcx beside the running
// executable (os.Executable with symlinks resolved: Contents/MacOS/lcx inside the app bundle), then
// lcx on PATH. None found is an UNAVAILABLE refusal.
func daemonExecutable() (string, error) {
	if bin := os.Getenv(DaemonBinaryEnv); bin != "" {
		return bin, nil
	}
	if sibling := bundledDaemonPath(); sibling != "" {
		if info, err := os.Stat(sibling); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return sibling, nil
		}
	}
	if found, err := exec.LookPath(daemonExecutableName); err == nil {
		return found, nil
	}
	return "", hostapi.NewError(hostapi.CodeUnavailable, fmt.Sprintf("daemon session: no %s executable (set %s, ship it beside the app or put it on PATH)", daemonExecutableName, DaemonBinaryEnv))
}

func bundledDaemonPath() string {
	self, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(self); err == nil {
		self = resolved
	}
	return filepath.Join(filepath.Dir(self), daemonExecutableName)
}

// cli runs one lcx daemon subcommand. The instance flags (--runtime-dir, --state-dir) go right
// after the subcommand words, ahead of its own flags and positional arguments: flag.FlagSet stops
// parsing at the first positional one, so a flag after `<clientId>` would be refused (NEON-W3S2-02).
func (d *daemonConn) cli(ctx context.Context, subcommand []string, args ...string) ([]byte, error) {
	argv := make([]string, 0, len(subcommand)+len(d.flags)+len(args))
	argv = append(argv, subcommand...)
	argv = append(argv, d.flags...)
	return d.run(ctx, append(argv, args...)...)
}

// client returns the control client, starting the daemon (daemon ensure) and dialing it when there is
// no healthy connection. A daemon that restarted answers with a new server instance; callers compare
// it with the instance their workspace attachment belongs to.
func (d *daemonConn) client(ctx context.Context) (*hostclient.Client, daemonEndpoint, error) {
	if d.initErr != nil {
		return nil, daemonEndpoint{}, d.initErr
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.updating.Load() {
		return nil, daemonEndpoint{}, updateInProgress()
	}
	if d.control != nil {
		if health, err := d.control.DaemonHealth(ctx); err == nil && health.ServerInstanceID == d.endpoint.ServerInstanceID {
			return d.control, d.endpoint, nil
		} else if err != nil && !isHostCode(err, hostapi.CodeUnavailable) && !isHostCode(err, hostapi.CodeNotAuthenticated) {
			return nil, daemonEndpoint{}, err
		}
		d.closeTransportsLocked()
	}
	d.connectErr = d.ensureLocked(ctx)
	if d.connectErr == nil && d.restartReason != "" && d.restartBlocked == "" {
		_, d.connectErr = d.restartLocked(ctx, newCommandMeta(d.control, "upgrade").CommandID)
	}
	if d.connectErr != nil {
		return nil, daemonEndpoint{}, d.connectErr
	}
	return d.control, d.endpoint, nil
}

func (d *daemonConn) ensureLocked(ctx context.Context) error {
	out, err := d.cli(ctx, []string{"daemon", "ensure"})
	if err != nil {
		return err
	}
	var ensured daemonDiscovery
	if err := json.Unmarshal(out, &ensured); err != nil || ensured.Endpoint.SocketPath == "" || ensured.Endpoint.ServerInstanceID == "" {
		return errors.New("daemon session: daemon ensure returned no endpoint")
	}
	if d.endpoint.ServerInstanceID != ensured.Endpoint.ServerInstanceID {
		d.restartReason, d.restartBlocked = "", ""
	}
	d.endpoint, d.companion = ensured.Endpoint, ensured.Companion
	d.started, d.verified = ensured.Started, ensured.VerifiedDefault
	if err := d.dialLocked(ctx); err != nil {
		return err
	}
	if d.managed && d.restartReason == "" {
		d.restartReason, d.restartBlocked = d.buildMismatch(d.control.Handshake().ProductVersion)
	}
	return nil
}

// A handshake describes the owner's grants. It is not authorization to repair
// a partial client by replacing its grants (including any private grants).
func (d *daemonConn) dialLocked(ctx context.Context) error {
	envToken := os.Getenv(daemonTokenEnv)
	if envToken != "" {
		d.record = daemonClientRecord{Token: envToken}
	} else if d.record.Token == "" {
		d.record = d.loadRecord()
	}
	for attempt := 0; ; attempt++ {
		if d.record.Token == "" {
			if envToken != "" {
				return errors.New("daemon session: the supplied daemon token is empty")
			}
			if err := d.registerLocked(ctx); err != nil {
				return err
			}
		}
		t, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: d.endpoint.SocketPath, Token: d.record.Token, CallTimeout: daemonCallTimeout})
		if err != nil {
			return err
		}
		c, err := hostclient.Dial(ctx, t, hostClientName, HostClientVersion)
		if err != nil {
			t.Close()
			if isHostCode(err, hostapi.CodeNotAuthenticated) && envToken == "" && attempt == 0 {
				d.record = daemonClientRecord{} // revoked or another state directory: register afresh
				continue
			}
			return err
		}
		if c.Handshake().ServerInstanceID != d.endpoint.ServerInstanceID {
			t.Close()
			return hostapi.NewError(hostapi.CodeUnavailable, "daemon instance changed during connection")
		}
		execT, err := d.dialExecution(ctx)
		if err != nil {
			t.Close()
			return err
		}
		d.transport, d.execTransport, d.control = t, execT, c
		d.controlEpoch = rand.Text()
		return nil
	}
}

// dialExecution opens the execution transport with the same identity and handshakes it at once: the
// transport sends the negotiated Host API version only after its own handshake, so an unhandshaken
// one would be answered as a pre-1.6 client. The same client against the same daemon negotiates the
// same version as the control connection dialed just before.
func (d *daemonConn) dialExecution(ctx context.Context) (*hostclient.IPCTransport, error) {
	t, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: d.endpoint.SocketPath, Token: d.record.Token, CallTimeout: daemonExecutionCallTimeout})
	if err != nil {
		return nil, err
	}
	c, err := hostclient.Dial(ctx, t, hostClientName, HostClientVersion)
	if err != nil {
		t.Close()
		return nil, err
	}
	if c.Handshake().ServerInstanceID != d.endpoint.ServerInstanceID {
		t.Close()
		return nil, hostapi.NewError(hostapi.CodeUnavailable, "daemon instance changed during execution handshake")
	}
	return t, nil
}

// closeTransportsLocked drops both transports and the control client. The caller holds d.mu.
func (d *daemonConn) closeTransportsLocked() {
	d.transport.Close()
	d.execTransport.Close()
	d.control, d.transport, d.execTransport = nil, nil, nil
}

func (d *daemonConn) registerLocked(ctx context.Context) error {
	var suffix [6]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	id := "lumencortex-desktop-" + hex.EncodeToString(suffix[:])
	out, err := d.cli(ctx, []string{"daemon", "client", "register"}, "--principal", hostPrincipal, "--client-id", id,
		"--policy", "full", "--delegation", "isolated", "--grants", strings.Join(desktopDaemonGrants(), ","))
	if err != nil {
		return err
	}
	var view struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(out, &view); err != nil || view.Token == "" {
		return errors.New("daemon session: client registration returned no token")
	}
	d.record = daemonClientRecord{ClientID: id, Token: view.Token}
	return d.saveRecord()
}

func (d *daemonConn) loadRecord() daemonClientRecord {
	var rec daemonClientRecord
	if raw, err := os.ReadFile(d.file); err == nil {
		_ = json.Unmarshal(raw, &rec)
	}
	return rec
}

func (d *daemonConn) saveRecord() error {
	if err := os.MkdirAll(filepath.Dir(d.file), 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(d.record)
	if err != nil {
		return err
	}
	tmp := d.file + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, d.file)
}

// current is the connected control client, or nil. It never starts the daemon.
func (d *daemonConn) current() *hostclient.Client {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.control
}

// live is the connected control client while the daemon it was dialed to still answers. It starts and
// dials nothing: work the user did not ask for leaves a daemon the user stopped alone.
func (d *daemonConn) live(ctx context.Context) (*hostclient.Client, daemonEndpoint, error) {
	if d.initErr != nil {
		return nil, daemonEndpoint{}, d.initErr
	}
	d.mu.Lock()
	control, endpoint := d.control, d.endpoint
	d.mu.Unlock()
	if control == nil {
		return nil, daemonEndpoint{}, hostapi.NewError(hostapi.CodeUnavailable, "the background service is not connected")
	}
	health, err := control.DaemonHealth(ctx)
	if err != nil {
		return nil, daemonEndpoint{}, err
	}
	if health.ServerInstanceID != endpoint.ServerInstanceID {
		return nil, daemonEndpoint{}, hostapi.NewError(hostapi.CodeUnavailable, "the background service was replaced")
	}
	return control, endpoint, nil
}

// close drops the connection; the daemon and everything it admitted keep running (LIFE-01).
func (d *daemonConn) close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closeTransportsLocked()
}

// workspaceTransport presents one daemon workspace to the typed client: the handshake answer carries
// the attached workspace, so Workspace() and Session() scope every request to it. Everything else
// passes through, receipts included; the blocking execution commands go over exec (NEON-W3S2-01).
type workspaceTransport struct {
	conn  *daemonConn
	inner *hostclient.IPCTransport
	exec  *hostclient.IPCTransport
	view  hostapi.WorkspaceView
}

// longExecutionMethod reports the durable commands whose answer arrives only when the code they run
// has finished: an execution may legitimately take the whole of Core's wall budget, so it must not be
// cut off by daemonCallTimeout. Interrupts, reads and other commands stay on the bounded transport.
func longExecutionMethod(method string) bool {
	switch method {
	case hostapi.MethodEvalKernelExecute, hostapi.MethodNotebooksCellRun, hostapi.MethodNotebooksRun, hostapi.MethodExecutionRunShell:
		return true
	}
	return false
}

// route is the transport that carries method.
func (w workspaceTransport) route(method string) *hostclient.IPCTransport {
	if w.exec != nil && longExecutionMethod(method) {
		return w.exec
	}
	return w.inner
}

// Already attached clients bypass daemonConn.client. Fence new work here too, including
// on custom endpoints where Desktop has no authority to quiesce the daemon itself.
// Leave inspection, replies, interrupts and cleanup available to existing turns.
func startsWork(method string) bool {
	switch method {
	case hostapi.MethodCreateSession, hostapi.MethodSessionCreateWithContext, hostapi.MethodStartExecution,
		hostapi.MethodStartIntent, hostapi.MethodDebugAgentStart, hostapi.MethodRecoveryChildRecover,
		hostapi.MethodTaskProposedStart, hostapi.MethodHubControl, hostapi.MethodProbeHarness,
		hostapi.MethodTerminalStart, hostapi.MethodLSPStart, hostapi.MethodDebugDAPStart, hostapi.MethodMCPLiveStart,
		hostapi.MethodEvalKernelCreate, hostapi.MethodEvalKernelRestart, hostapi.MethodSessionImportCommit,
		hostapi.MethodPluginsDeclarativeAction:
		return true
	}
	return longExecutionMethod(method)
}

func (w workspaceTransport) Call(ctx context.Context, method string, request json.RawMessage) (json.RawMessage, error) {
	if w.conn != nil && startsWork(method) {
		w.conn.submitting.Add(1)
		defer w.conn.submitting.Add(-1)
		if w.conn.updating.Load() {
			return nil, updateInProgress()
		}
	}
	out, err := w.route(method).Call(ctx, method, request)
	if err != nil || method != hostapi.MethodHandshake {
		return out, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(out, &fields); err != nil {
		return nil, hostapi.NewError(hostapi.CodeInternal, "cannot decode IPC handshake response")
	}
	view, err := json.Marshal(w.view)
	if err != nil {
		return nil, hostapi.NewError(hostapi.CodeInternal, "")
	}
	fields["workspace"] = view
	return json.Marshal(fields)
}

func (w workspaceTransport) CallWithReceipt(ctx context.Context, method string, request json.RawMessage) (json.RawMessage, *hostapi.CommandReceipt, error) {
	if w.conn != nil && startsWork(method) {
		w.conn.submitting.Add(1)
		defer w.conn.submitting.Add(-1)
		if w.conn.updating.Load() {
			return nil, nil, updateInProgress()
		}
	}
	return w.route(method).CallWithReceipt(ctx, method, request)
}

func (w workspaceTransport) Stream(ctx context.Context, method string, request json.RawMessage) (hostapi.Stream, error) {
	return w.inner.Stream(ctx, method, request)
}

// daemonCallTimeout bounds one unary daemon call: above the longest Host wait Desktop asks for
// (debug.dap.controlAndWait up to 30s) so a legitimate wait never turns into a transport timeout,
// which for a durable command would read as an unknown outcome.
const daemonCallTimeout = 35 * time.Second

// daemonExecutionCallTimeout bounds one blocking execution command (longExecutionMethod). It must be
// positive (zero means the transport's 30s default) and above any wall budget Core enforces for the
// code it runs: Core's default per-cell budget is 300s and notebooks.run runs every cell in one call.
// Core's budget ends the execution; this only stops a hung connection. The caller's ctx still
// cancels at once, and an interrupt is a separate bounded command.
const daemonExecutionCallTimeout = 4 * time.Hour

// ReleaseTimeout bounds letting one attachment go, so an app that closes does not wait for a daemon that
// does not answer.
const ReleaseTimeout = 3 * time.Second

// daemonAttachment is the open workspace's daemon attachment.
type daemonAttachment struct {
	ServerInstanceID string `json:"serverInstanceId"`
	WorkspaceID      string `json:"workspaceId"`
	AttachmentID     string `json:"attachmentId"`
	DBIncarnation    string `json:"dbIncarnation,omitempty"`
}

// openDaemonHostAdapter serves one attached workspace through the shared daemon transport.
func openDaemonHostAdapter(ctx context.Context, d *daemonConn, view hostapi.WorkspaceView) (*hostAdapter, error) {
	d.mu.Lock()
	t, execT := d.transport, d.execTransport
	d.mu.Unlock()
	if t == nil || execT == nil {
		return nil, hostapi.NewError(hostapi.CodeUnavailable, "the daemon connection closed")
	}
	client, err := hostclient.Dial(ctx, workspaceTransport{inner: t, exec: execT, view: view, conn: d}, hostClientName, HostClientVersion)
	if err != nil {
		return nil, err
	}
	selected := client.Handshake().HostAPI
	_, minor, _ := hostapi.ParseVersion(selected)
	return &hostAdapter{client: client, apiVersion: selected, apiMinor: minor}, nil
}

// command is a fresh caller-chosen identity for one durable daemon command: the daemon-issued
// namespace and a unique ID. A command is sent once with it; an unknown outcome is reported, never
// resent under a new ID.
func (h *hostAdapter) command(op string) hostapi.IPCCommandMeta {
	return newCommandMeta(h.client, op)
}

func newCommandMeta(c *hostclient.Client, op string) hostapi.IPCCommandMeta {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hostapi.IPCCommandMeta{CommandNamespace: c.Handshake().CommandNamespace, CommandID: "lcxd-" + op + "-" + hex.EncodeToString(b[:])}
}

// daemonHostLocked returns the open workspace's daemon adapter and attachment. The caller holds r.mu
// (read).
func (r *Runtime) daemonHostLocked() (*hostAdapter, daemonAttachment, error) {
	if r.daemonInitErr != nil {
		return nil, daemonAttachment{}, r.daemonInitErr
	}
	if r.host == nil {
		return nil, daemonAttachment{}, ErrNoWorkspace
	}
	return r.host, r.attachment, nil
}

// daemonHost is daemonHostLocked for a caller that does not hold r.mu.
func (r *Runtime) daemonHost() (*hostAdapter, daemonAttachment, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.daemonHostLocked()
}

// openDaemonWorkspace attaches to path in the daemon (workspace.open) and switches to it. The same
// project on the same daemon instance is not re-attached. The previous attachment is released only
// (workspace.release): runs, terminals, language servers, debug sessions and MCP servers the daemon
// admitted for it keep running (LIFE-01/02, TAB-01). The lifecycle lock is held by the caller.
func (r *Runtime) openDaemonWorkspace(ctx context.Context, path string) (WorkspaceState, error) {
	control, endpoint, err := r.daemon.client(ctx)
	if err != nil {
		return WorkspaceState{}, err
	}
	r.mu.RLock()
	current, open, attached := r.workspace, r.host != nil, r.attachment
	r.mu.RUnlock()
	if open && attached.ServerInstanceID == endpoint.ServerInstanceID && sameDirectory(path, current) {
		return r.State(ctx)
	}
	opened, err := control.WorkspaceOpen(hostclient.WithCommand(ctx, newCommandMeta(control, "workspace-open")), hostapi.WorkspaceOpenRequest{Path: path})
	// Only a definitive pre-attachment schema refusal can be retried. A lost workspace.open
	// answer must be reconciled, never replayed as a new command. The fresh companion cannot
	// trigger this recovery again, even when the database really is from a newer release.
	if isHostCode(err, hostapi.CodeSchemaTooNew) {
		replaced, recoverErr := r.daemon.recoverSchema(ctx, control, err)
		if replaced {
			if open {
				if err := r.reattachDaemonWorkspace(ctx); err != nil {
					return WorkspaceState{}, err
				}
			}
			return r.openDaemonWorkspace(ctx, path)
		}
		if open && r.daemon.current() == nil {
			r.detachRetiredWorkspace()
		}
		return WorkspaceState{}, recoverErr
	}
	if err != nil {
		return WorkspaceState{}, err
	}
	release := func() {
		_, _ = control.WorkspaceRelease(hostclient.WithCommand(context.WithoutCancel(ctx), newCommandMeta(control, "workspace-release")),
			hostapi.WorkspaceReleaseRequest{Scope: hostclient.WorkspaceScope(opened.Workspace.WorkspaceID), AttachmentID: opened.AttachmentID})
	}
	adapter, err := openDaemonHostAdapter(ctx, r.daemon, opened.Workspace)
	if err != nil {
		release()
		return WorkspaceState{}, err
	}
	state, err := adapter.state(ctx, stateSessionPage)
	if err != nil {
		release()
		return WorkspaceState{}, err
	}
	r.mu.Lock()
	previous := r.attachment
	r.cancelCatalogRefreshesLocked()
	r.host = adapter
	r.workspace = state.Workspace
	r.attachment = daemonAttachment{ServerInstanceID: endpoint.ServerInstanceID, WorkspaceID: opened.Workspace.WorkspaceID, AttachmentID: opened.AttachmentID, DBIncarnation: opened.DBIncarnation}
	r.generation++
	state.WorkspaceGeneration = r.generation
	r.clearWorktreeInspections()
	r.mu.Unlock()
	r.releaseAttachment(context.WithoutCancel(ctx), previous, endpoint.ServerInstanceID)
	return state, nil
}

// releaseAttachment detaches one earlier attachment before ctx ends. An attachment of an earlier daemon
// instance is already gone. A failed release is kept for the daemon status and never fails the caller.
func (r *Runtime) releaseAttachment(ctx context.Context, a daemonAttachment, instance string) {
	if a.AttachmentID == "" || a.ServerInstanceID != instance {
		return
	}
	control := r.daemon.current()
	err := error(hostapi.NewError(hostapi.CodeUnavailable, "the daemon connection closed"))
	if control != nil {
		_, err = control.WorkspaceRelease(hostclient.WithCommand(ctx, newCommandMeta(control, "workspace-release")),
			hostapi.WorkspaceReleaseRequest{Scope: hostclient.WorkspaceScope(a.WorkspaceID), AttachmentID: a.AttachmentID})
	}
	r.daemonStatusMu.Lock()
	r.lastReleaseError = ""
	if err != nil {
		r.lastReleaseError = err.Error()
	}
	r.daemonStatusMu.Unlock()
}

// closeDaemonSession releases the open attachment and drops the connection. It never closes the
// workspace or stops what the daemon admitted.
func (r *Runtime) closeDaemonSession() {
	r.mu.Lock()
	a := r.attachment
	r.cancelCatalogRefreshesLocked()
	r.host, r.attachment, r.workspace = nil, daemonAttachment{}, ""
	r.clearWorktreeInspections()
	r.mu.Unlock()
	if a.AttachmentID != "" {
		ctx, cancel := context.WithTimeout(context.Background(), ReleaseTimeout)
		defer cancel()
		r.releaseAttachment(ctx, a, a.ServerInstanceID)
	}
	r.daemon.close()
}

package daemon

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

// Config configures a complete HP-P2 Local Go Daemon host.
type Config struct {
	Profile            string
	RuntimeDir         string
	StateDir           string
	ProductVersion     string
	ProviderFactory    func(config.ResolvedModel) (protocol.Provider, error)
	CredentialResolver config.CredentialResolver
	// OpenEngine overrides runtime.Open in tests when needed.
	OpenEngine func(ctx context.Context, canonicalPath string) (*runtime.Engine, error)
	// PeerVerifier overrides OS peer-credential verification in tests.
	PeerVerifier func(net.Conn) (PeerCredentials, error)
}

// Daemon is the single-instance local Go daemon hosting shared canonical workspace Engines and
// serving Host API 1.3 over a local Unix domain socket.
type Daemon struct {
	paths      ProfilePaths
	instance   *Instance
	tracker    *ConnTracker
	clients    *ClientStore
	workspaces *WorkspaceManager
	ipc        *IPCServer

	mu               sync.Mutex
	quiescing        bool
	stopping         bool
	configGeneration atomic.Uint64

	serveDone chan struct{}
	stopOnce  sync.Once
	stopCh    chan struct{}
}

// Start acquires the single-instance profile lock, opens ClientStore, wires WorkspaceManager and
// IPCServer, and starts serving on the Unix domain socket.
func Start(cfg Config) (*Daemon, error) {
	paths, err := ResolveProfilePaths(cfg.Profile, cfg.RuntimeDir, cfg.StateDir)
	if err != nil {
		return nil, err
	}
	inst, err := AcquireInstance(paths)
	if err != nil {
		return nil, err
	}

	tracker := NewConnTracker()
	clients, err := OpenClientStore(paths.StateDir, tracker)
	if err != nil {
		_ = inst.Close()
		return nil, err
	}

	version := cfg.ProductVersion
	if version == "" {
		version = "dev"
	}
	wsMgr := NewWorkspaceManager(WorkspaceManagerConfig{
		ProductVersion:     version,
		ProviderFactory:    cfg.ProviderFactory,
		CredentialResolver: cfg.CredentialResolver,
		OpenEngine:         cfg.OpenEngine,
	})

	d := &Daemon{
		paths:      paths,
		instance:   inst,
		tracker:    tracker,
		clients:    clients,
		workspaces: wsMgr,
		serveDone:  make(chan struct{}),
		stopCh:     make(chan struct{}),
	}

	d.ipc = NewIPCServer(IPCServerConfig{
		ServerInstanceID: inst.Endpoint.ServerInstanceID,
		ProductVersion:   version,
		Clients:          clients,
		Tracker:          tracker,
		Workspaces:       wsMgr,
		PeerVerifier:     cfg.PeerVerifier,
		DaemonHandlers: map[string]DaemonMethodHandler{
			hostapi.MethodWorkspaceOpen:    d.handleWorkspaceOpen,
			hostapi.MethodWorkspaceRelease: d.handleWorkspaceRelease,
			hostapi.MethodWorkspaceClose:   d.handleWorkspaceClose,
			hostapi.MethodWorkspaceList:    d.handleWorkspaceList,
			hostapi.MethodDaemonHealth:     d.handleDaemonHealth,
			hostapi.MethodDaemonDrain:      d.handleDaemonDrain,
		},
	})

	go func() {
		defer close(d.serveDone)
		if err := d.ipc.Serve(inst.Listener); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
			// Listener exited unexpectedly; trigger shutdown cleanup.
			_ = d.Shutdown(context.Background())
		}
	}()

	return d, nil
}

// Endpoint returns the published rendezvous endpoint info for this running daemon.
func (d *Daemon) Endpoint() EndpointInfo { return d.instance.Endpoint }

// Paths returns the resolved profile paths.
func (d *Daemon) Paths() ProfilePaths { return d.paths }

// Clients returns the daemon's live ClientStore.
func (d *Daemon) Clients() *ClientStore { return d.clients }

// Workspaces returns the daemon's WorkspaceManager.
func (d *Daemon) Workspaces() *WorkspaceManager { return d.workspaces }

// IPC returns the underlying IPCServer (used by C7 to register config/credentials/MCP/plugin handlers).
func (d *Daemon) IPC() *IPCServer { return d.ipc }

// ConfigGeneration returns the daemon's monotonic config coordinator generation.
func (d *Daemon) ConfigGeneration() uint64 { return d.configGeneration.Load() }

// BumpConfigGeneration increments and returns the daemon's monotonic config generation.
func (d *Daemon) BumpConfigGeneration() uint64 { return d.configGeneration.Add(1) }

// Done is closed once the daemon has finished shutting down.
func (d *Daemon) Done() <-chan struct{} { return d.stopCh }

// State reports the daemon's current lifecycle state: ready, degraded, quiescing, or stopping.
func (d *Daemon) State() string {
	d.mu.Lock()
	quiescing := d.quiescing
	stopping := d.stopping
	d.mu.Unlock()
	if stopping {
		return hostapi.DaemonStateStopping
	}
	if quiescing {
		return hostapi.DaemonStateQuiescing
	}
	_, degraded := d.workspaces.Counts()
	if degraded > 0 {
		return hostapi.DaemonStateDegraded
	}
	return hostapi.DaemonStateReady
}

// Shutdown irreversibly stops the daemon: refuses new admissions, drains HTTP/IPC, shuts down all
// managed workspaces cleanly (releasing db.lock), closes all client GrantGates, removes endpoint &
// socket, and releases the single-instance lock.
func (d *Daemon) Shutdown(ctx context.Context) error {
	var shutErr error
	d.stopOnce.Do(func() {
		defer close(d.stopCh)
		d.mu.Lock()
		d.stopping = true
		d.quiescing = true
		d.mu.Unlock()

		d.ipc.SetDraining(true)
		d.clients.CloseAllGates()

		if ctx == nil {
			ctx = context.Background()
		}
		httpCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_ = d.ipc.Shutdown(httpCtx)
		cancel()

		d.workspaces.StopAll(ctx)
		shutErr = d.instance.Close()
		<-d.serveDone
	})
	return shutErr
}

func (d *Daemon) handleWorkspaceOpen(ctx context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.WorkspaceOpenRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	view, err := d.workspaces.Open(ctx, client, p.Path, p.KeepOpen)
	if err != nil {
		return nil, nil, err
	}
	return view, nil, nil
}

func (d *Daemon) handleWorkspaceRelease(_ context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.WorkspaceReleaseRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	res, err := d.workspaces.Release(client, p.Scope.WorkspaceID, p.AttachmentID)
	if err != nil {
		return nil, nil, err
	}
	return res, nil, nil
}

func (d *Daemon) handleWorkspaceClose(ctx context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.WorkspaceCloseRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	res, err := d.workspaces.Close(ctx, client, p.Scope.WorkspaceID, p.Confirm)
	if err != nil {
		return nil, nil, err
	}
	return res, nil, nil
}

func (d *Daemon) handleWorkspaceList(ctx context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.WorkspaceListRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	return hostapi.WorkspaceListView{
		Workspaces: d.workspaces.List(ctx, client),
	}, nil, nil
}

func (d *Daemon) handleDaemonHealth(_ context.Context, _ *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.DaemonHealthRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	total, degraded := d.workspaces.Counts()
	return hostapi.DaemonHealthView{
		ServerInstanceID: d.instance.Endpoint.ServerInstanceID,
		HostAPI:          hostapi.APIVersion,
		WireProtocol:     hostapi.WireProtocolVersion,
		ProductVersion:   d.workspaces.cfg.ProductVersion,
		State:            d.State(),
		StartedAt:        d.instance.Endpoint.StartedAt,
		WorkspaceCount:   total,
		DegradedCount:    degraded,
		ActiveStreams:    d.tracker.ActiveStreams(),
		ConfigGeneration: d.configGeneration.Load(),
	}, nil, nil
}

func (d *Daemon) handleDaemonDrain(ctx context.Context, client *AuthenticatedClient, req hostapi.IPCRequest) (any, *hostapi.CommandReceipt, error) {
	var p hostapi.DaemonDrainRequest
	if err := host.DecodeStrict(req.Params, &p); err != nil {
		return nil, nil, err
	}
	switch p.Action {
	case hostapi.DrainActionQuiesce:
		d.mu.Lock()
		if d.stopping {
			d.mu.Unlock()
			return nil, nil, hostapi.NewError(hostapi.CodeServerDraining, "daemon is already stopping")
		}
		d.quiescing = true
		d.mu.Unlock()
		d.workspaces.SetQuiescing(true)
		return hostapi.DaemonDrainResult{
			State:      d.State(),
			Workspaces: d.workspaces.List(ctx, client),
		}, nil, nil

	case hostapi.DrainActionCancelQuiesce:
		d.mu.Lock()
		if d.stopping {
			d.mu.Unlock()
			return nil, nil, hostapi.NewError(hostapi.CodePreconditionFailed, "cannot cancel quiesce: daemon is already stopping")
		}
		d.quiescing = false
		d.mu.Unlock()
		d.workspaces.SetQuiescing(false)
		return hostapi.DaemonDrainResult{
			State:      d.State(),
			Workspaces: d.workspaces.List(ctx, client),
		}, nil, nil

	case hostapi.DrainActionStop:
		if d.workspaces.HasActiveExecutionWork(ctx) && !p.Confirm {
			// Automatically enter reversible quiesce so no new work starts while caller decides.
			d.mu.Lock()
			if !d.stopping {
				d.quiescing = true
			}
			d.mu.Unlock()
			d.workspaces.SetQuiescing(true)
			return hostapi.DaemonDrainResult{
				State:       d.State(),
				Unconfirmed: true,
				Workspaces:  d.workspaces.List(ctx, client),
			}, nil, nil
		}
		d.mu.Lock()
		d.stopping = true
		d.quiescing = true
		d.mu.Unlock()
		wsSnap := d.workspaces.List(ctx, client)
		// Trigger asynchronous shutdown right after returning the stopping confirmation so the
		// caller receives a clean response before the listener closes.
		go func() {
			time.Sleep(20 * time.Millisecond)
			_ = d.Shutdown(context.Background())
		}()
		return hostapi.DaemonDrainResult{
			State:      hostapi.DaemonStateStopping,
			Workspaces: wsSnap,
		}, nil, nil

	default:
		return nil, nil, hostapi.NewError(hostapi.CodeInvalidArgument, "action must be quiesce, cancel_quiesce, or stop")
	}
}

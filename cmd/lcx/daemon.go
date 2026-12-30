package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	"github.com/edynasty/LumenCortex/internal/daemon"
)

func runDaemonCommand(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: lcx daemon <serve|ensure|status|stop|client> [flags]")
	}
	switch args[0] {
	case "--help", "-h", "help":
		fmt.Println("usage: lcx daemon <serve|ensure|status|stop|client> [flags]")
		return nil
	case "serve":
		return runDaemonServe(ctx, args[1:])
	case "status":
		return runDaemonStatus(args[1:])
	case "ensure":
		return runDaemonEnsure(ctx, args[1:])
	case "stop":
		return runDaemonStop(ctx, args[1:])
	case "client":
		return runDaemonClient(args[1:])
	default:
		return fmt.Errorf("unknown daemon subcommand %q (want serve|ensure|status|stop|client)", args[0])
	}
}

type daemonPathFlags struct {
	profile    string
	runtimeDir string
	stateDir   string
}

func bindDaemonPathFlags(fs *flag.FlagSet) *daemonPathFlags {
	f := &daemonPathFlags{}
	fs.StringVar(&f.profile, "profile", daemon.DefaultProfileName, "daemon profile name")
	fs.StringVar(&f.runtimeDir, "runtime-dir", "", "override daemon runtime directory")
	fs.StringVar(&f.stateDir, "state-dir", "", "override daemon state directory")
	return f
}

func runDaemonServe(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("daemon serve", flag.ContinueOnError)
	pf := bindDaemonPathFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	build := currentBuild()
	d, err := daemon.Start(daemon.Config{
		Profile:            pf.profile,
		RuntimeDir:         pf.runtimeDir,
		StateDir:           pf.stateDir,
		ProductVersion:     build.Version,
		BuildRevision:      daemon.BuildRevision{Commit: build.Commit, CommitTime: build.CommitTime, Modified: build.Modified},
		ProviderFactory:    providerFactory,
		CredentialResolver: cliCredentials(),
		Eval:               evalOptionsFromEnv(),
	})
	if err != nil {
		return err
	}
	if err := printJSON(d.Endpoint()); err != nil {
		_ = d.Shutdown(context.Background())
		return err
	}
	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return d.Shutdown(shutCtx)
	case <-d.Done():
		return d.Shutdown(context.Background())
	}
}

func runDaemonStatus(args []string) error {
	fs := flag.NewFlagSet("daemon status", flag.ContinueOnError)
	pf := bindDaemonPathFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	paths, err := daemon.ResolveProfilePaths(pf.profile, pf.runtimeDir, pf.stateDir)
	if err != nil {
		return err
	}
	ep, running, err := daemon.IsRunning(paths)
	if err != nil && !running {
		return err
	}
	out := map[string]any{
		"running":    running,
		"profile":    paths.Profile,
		"runtimeDir": paths.RuntimeDir,
		"stateDir":   paths.StateDir,
	}
	if running {
		out["endpoint"] = ep
		out["companion"] = currentBuild()
		out["verifiedDefault"] = daemon.VerifiedDefault(paths, ep)
	}
	return printJSON(out)
}

// The build of the ensuring executable can differ from the resident daemon even at the same
// product version. Return both in one invocation; do not infer a resident revision from its path.
func printEnsured(paths daemon.ProfilePaths, ep daemon.EndpointInfo, started bool) error {
	return printJSON(map[string]any{
		"started":         started,
		"endpoint":        ep,
		"companion":       currentBuild(),
		"verifiedDefault": daemon.VerifiedDefault(paths, ep),
	})
}

func runDaemonEnsure(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("daemon ensure", flag.ContinueOnError)
	pf := bindDaemonPathFlags(fs)
	wait := fs.Duration("wait", 5*time.Second, "max time to wait for daemon readiness")
	if err := fs.Parse(args); err != nil {
		return err
	}
	paths, err := daemon.ResolveProfilePaths(pf.profile, pf.runtimeDir, pf.stateDir)
	if err != nil {
		return err
	}
	if ep, running, err := daemon.IsRunning(paths); err == nil && running && probeUnixSocket(ep.SocketPath) {
		return printEnsured(paths, ep, false)
	}

	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable: %w", err)
	}
	childArgs := []string{"daemon", "serve", "--profile", pf.profile}
	if pf.runtimeDir != "" {
		childArgs = append(childArgs, "--runtime-dir", pf.runtimeDir)
	}
	if pf.stateDir != "" {
		childArgs = append(childArgs, "--state-dir", pf.stateDir)
	}
	cmd := exec.Command(exe, childArgs...)
	configureDetachedDaemonProcess(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start daemon process: %w", err)
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()

	deadline := time.Now().Add(*wait)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if ep, running, err := daemon.IsRunning(paths); err == nil && running && probeUnixSocket(ep.SocketPath) {
			return printEnsured(paths, ep, ep.PID == pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("daemon did not become ready within %v", *wait)
}

func runDaemonStop(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("daemon stop", flag.ContinueOnError)
	pf := bindDaemonPathFlags(fs)
	token := fs.String("token", "", "admin bearer token for IPC daemon.drain (or LCX_DAEMON_TOKEN)")
	confirm := fs.Bool("confirm", false, "confirm stopping active workspaces/runs")
	if err := fs.Parse(args); err != nil {
		return err
	}
	paths, err := daemon.ResolveProfilePaths(pf.profile, pf.runtimeDir, pf.stateDir)
	if err != nil {
		return err
	}
	ep, running, err := daemon.IsRunning(paths)
	if err != nil && !running {
		return err
	}
	if !running {
		return printJSON(map[string]any{"stopped": true, "wasRunning": false})
	}
	result, err := stopDaemon(ctx, paths, ep, *token, *confirm)
	if err != nil {
		return err
	}
	return printJSON(result)
}

// Signal fallback and authenticated drain have different receipts. Preserve
// the latter in full: successful RPC delivery does not confirm a clean stop.
func stopDaemon(ctx context.Context, paths daemon.ProfilePaths, ep daemon.EndpointInfo, token string, confirm bool) (any, error) {
	if err := daemon.VerifyEndpointPeer(paths, ep); err != nil {
		return nil, fmt.Errorf("refusing to stop an unverified daemon: %w", err)
	}
	tok := strings.TrimSpace(token)
	if tok == "" {
		tok = strings.TrimSpace(os.Getenv("LCX_DAEMON_TOKEN"))
	}
	if tok != "" {
		tr, err := hostclient.NewIPCTransport(hostclient.IPCConfig{SocketPath: ep.SocketPath, Token: tok})
		if err != nil {
			return nil, err
		}
		defer tr.Close()
		cli, err := hostclient.Dial(ctx, tr, "lcx-cli", currentBuild().Version, hostapi.CapDaemonAdmin)
		if err != nil {
			return nil, err
		}
		return cli.DaemonDrain(ctx, hostapi.DaemonDrainRequest{Action: hostapi.DrainActionStop, Confirm: confirm})
	}
	if !confirm {
		return nil, errors.New("daemon stop without --token requires --confirm to signal the local daemon PID")
	}
	if err := signalDaemonTerminate(ep.PID); err != nil {
		return nil, err
	}
	return map[string]any{"signaled": true, "pid": ep.PID}, nil
}

func runDaemonClient(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: lcx daemon client <register|list|revoke|grants> [flags]")
	}
	switch args[0] {
	case "register":
		fs := flag.NewFlagSet("daemon client register", flag.ContinueOnError)
		pf := bindDaemonPathFlags(fs)
		clientID := fs.String("client-id", "", "optional explicit client ID")
		principal := fs.String("principal", "", "principal actor name (1-40 bytes, required)")
		grantsFlag := fs.String("grants", "", "comma-separated capability names or 'all'")
		scopesFlag := fs.String("workspaces", "*", "comma-separated workspace paths, workspaceIds, or '*'")
		policyFlag := fs.String("policy", string(hostapi.PolicyReadOnly), "intent policy ceiling: read-only|workspace|full")
		delegationFlag := fs.String("delegation", "none", "intent delegation ceiling: none|propose|isolated")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		paths, err := daemon.ResolveProfilePaths(pf.profile, pf.runtimeDir, pf.stateDir)
		if err != nil {
			return err
		}
		store, err := daemon.OpenClientStore(paths.StateDir, nil)
		if err != nil {
			return err
		}
		grants := parseGrantsFlag(*grantsFlag)
		scopes := splitCSV(*scopesFlag)
		view, token, err := store.Register(daemon.RegisterOptions{
			ClientID:        *clientID,
			PrincipalName:   *principal,
			Grants:          grants,
			WorkspaceScopes: scopes,
			IntentAuthority: &host.IntentAuthority{
				Policy:     hostapi.Policy(*policyFlag),
				Delegation: *delegationFlag,
			},
		})
		if err != nil {
			return err
		}
		return printJSON(map[string]any{
			"client": view,
			"token":  token,
		})

	case "list":
		fs := flag.NewFlagSet("daemon client list", flag.ContinueOnError)
		pf := bindDaemonPathFlags(fs)
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		paths, err := daemon.ResolveProfilePaths(pf.profile, pf.runtimeDir, pf.stateDir)
		if err != nil {
			return err
		}
		store, err := daemon.OpenClientStore(paths.StateDir, nil)
		if err != nil {
			return err
		}
		list, err := store.List()
		if err != nil {
			return err
		}
		return printJSON(map[string]any{"clients": list})

	case "revoke":
		fs := flag.NewFlagSet("daemon client revoke", flag.ContinueOnError)
		pf := bindDaemonPathFlags(fs)
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: lcx daemon client revoke [flags] <clientId>")
		}
		paths, err := daemon.ResolveProfilePaths(pf.profile, pf.runtimeDir, pf.stateDir)
		if err != nil {
			return err
		}
		store, err := daemon.OpenClientStore(paths.StateDir, nil)
		if err != nil {
			return err
		}
		if err := store.Revoke(fs.Arg(0)); err != nil {
			return err
		}
		// Opus O05 / SOL-P2-INC-03: retire ONLY the revoked principal's active command namespace
		// directly in global_receipts.db using the non-exclusive admin open path so offline/cross-process
		// revocations persist immediately WITHOUT running full-store orphan recovery against other live
		// clients' in-flight reservations.
		gstore, gerr := daemon.OpenGlobalReceiptStoreForAdmin(context.Background(), paths.StateDir)
		if gerr != nil {
			return gerr
		}
		rerr := gstore.RetireActiveForPrincipal(context.Background(), fs.Arg(0))
		_ = gstore.Close()
		if rerr != nil {
			return rerr
		}
		return printJSON(map[string]any{"revoked": fs.Arg(0)})

	case "grants":
		fs := flag.NewFlagSet("daemon client grants", flag.ContinueOnError)
		pf := bindDaemonPathFlags(fs)
		grantsFlag := fs.String("grants", "", "comma-separated capability names or 'all'")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: lcx daemon client grants [flags] <clientId>")
		}
		paths, err := daemon.ResolveProfilePaths(pf.profile, pf.runtimeDir, pf.stateDir)
		if err != nil {
			return err
		}
		store, err := daemon.OpenClientStore(paths.StateDir, nil)
		if err != nil {
			return err
		}
		gen, err := store.SetGrants(fs.Arg(0), parseGrantsFlag(*grantsFlag))
		if err != nil {
			return err
		}
		return printJSON(map[string]any{"clientId": fs.Arg(0), "grantGeneration": gen})

	default:
		return fmt.Errorf("unknown daemon client subcommand %q (want register|list|revoke|grants)", args[0])
	}
}

func parseGrantsFlag(raw string) []string {
	if strings.EqualFold(strings.TrimSpace(raw), "all") {
		var out []string
		for _, c := range hostapi.SupportedCapabilities() {
			// v1.5 also activates the legacy advertised recovery placeholder.
			if !hostapi.IsBotCapability(c) && c != hostapi.CapGitHistory && c != hostapi.CapExternalHarness && !hostapi.EmbeddedOnlyAt(c, 6) && !hostapi.IsV17ExplicitCapability(c) && c != hostapi.CapRecoveryChild && !hostapi.IsV15AddedCapability(c) && !hostapi.IsV16ExplicitCapability(c) {
				out = append(out, c)
			}
		}
		return out
	}
	return splitCSV(raw)
}

func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return []string{}
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func probeUnixSocket(path string) bool {
	if path == "" {
		return false
	}
	c, err := net.DialTimeout("unix", path, 500*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

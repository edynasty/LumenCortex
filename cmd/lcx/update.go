package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/daemon"
	"github.com/edynasty/LumenCortex/internal/repository"
)

const updateHelp = `Usage: lcx update [--check] [--release | --source [dir]] [--version vX.Y.Z]
                  [--release-url URL] [--pull] [--restart-daemon] [--json]

  --check           Compare only; do not download assets, pull, build or restart
  --release         Require a GitHub release for this OS and architecture
  --release-url URL Trusted public repository mirror (overrides LCX_RELEASE_URL)
  --version vX.Y.Z  Pin a release, including an explicit downgrade
  --source [dir]    Build a trusted checkout (default LCX_SOURCE_DIR or current repo)
  --pull            Fast-forward the source checkout before building (implies --source)
  --restart-daemon  Stop and re-ensure the default daemon if it was running
  --json            Print one JSON result

Without a channel, prefer a GitHub release; use source only if no matching asset exists.
Network, checksum and installation failures never trigger a source build.`

type updateOptions struct {
	check, release, source, pull, restart, json bool
	dir, tag, releaseURL                        string
}

func parseUpdate(args []string) (updateOptions, error) {
	var o updateOptions
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch arg {
		case "--check":
			o.check = true
		case "--release":
			o.release = true
		case "--source":
			o.source = true
			if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
				o.dir, args = args[0], args[1:]
			}
		case "--pull":
			o.pull = true
			o.source = true
		case "--restart-daemon":
			o.restart = true
		case "--json":
			o.json = true
		case "--release-url":
			if len(args) == 0 || args[0] == "" || strings.HasPrefix(args[0], "-") {
				return o, errors.New("--release-url requires a repository URL")
			}
			o.releaseURL, args = args[0], args[1:]
		case "--version":
			if len(args) == 0 || !stableTag.MatchString(args[0]) {
				return o, errors.New("--version requires a release tag vX.Y.Z")
			}
			o.release = true
			o.tag, args = args[0], args[1:]
		default:
			return o, fmt.Errorf("unknown update argument %q; see lcx update --help", arg)
		}
	}
	if o.source && (o.release || o.releaseURL != "") {
		return o, errors.New("--source/--pull and --release/--version/--release-url are mutually exclusive")
	}
	if o.check && (o.pull || o.restart) {
		return o, errors.New("--check cannot pull or restart the daemon")
	}
	return o, nil
}

type updateResult struct {
	Channel   string `json:"channel"`
	Current   string `json:"current"`
	Target    string `json:"target"`
	Available bool   `json:"updateAvailable"`
	Updated   bool   `json:"updated"`
	Notice    string `json:"notice,omitempty"`
}

func runUpdate(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		_, err := fmt.Fprintln(out, updateHelp)
		return err
	}
	opts, err := parseUpdate(args)
	if err != nil {
		return err
	}
	result, err := updateCLI(ctx, currentBuild(), opts)
	if result.Channel != "" {
		if opts.json {
			err = errors.Join(err, json.NewEncoder(out).Encode(result))
		} else {
			status := "up to date"
			switch {
			case result.Updated:
				status = "updated"
			case err != nil:
				status = "update failed"
			case result.Available:
				status = "update available"
			}
			_, writeErr := fmt.Fprintf(out, "%s: %s -> %s (%s)\n", result.Channel, result.Current, result.Target, status)
			if writeErr == nil && result.Notice != "" {
				_, writeErr = fmt.Fprintln(out, result.Notice)
			}
			err = errors.Join(err, writeErr)
		}
	}
	return err
}

func updateCLI(ctx context.Context, b buildInfo, o updateOptions) (updateResult, error) {
	var r updateResult
	target, err := filepath.EvalSymlinks(b.Executable)
	if err != nil {
		return r, fmt.Errorf("resolve executable: %w", err)
	}
	if strings.Contains(strings.ToLower(filepath.ToSlash(target)), ".app/contents/") {
		return r, errors.New("lcx belongs to a signed Desktop bundle; update the LumenCortex Desktop app instead")
	}
	original, err := os.Stat(target)
	if err != nil {
		return r, err
	}
	if !o.source {
		r, err = updateRelease(ctx, b, o, target, original)
		if err != nil && (o.release || !errors.Is(err, errNoAsset) && !errors.Is(err, errUnpublished)) {
			return r, err
		}
	}
	if o.source || err != nil {
		r = updateResult{}
		dir, head, dirty, sourceErr := sourceRevision(ctx, o)
		if sourceErr != nil {
			if err != nil && os.Getenv("LCX_SOURCE_DIR") == "" && ctx.Err() == nil {
				return r, err
			}
			return r, fmt.Errorf("source: %w", sourceErr)
		}
		current := b.Commit
		if current == "" {
			current = b.Version
		}
		r = updateResult{Channel: "source:" + dir, Current: current, Target: head, Available: head != b.Commit || dirty || b.Modified}
		if b.Modified {
			r.Current += "+dirty"
		}
		if dirty {
			r.Target += "+dirty"
		}
		if o.check || !r.Available {
			return r, nil
		}
		err = installCLI(ctx, target, original, "", func(file string) error {
			cmd := exec.CommandContext(ctx, "go", "build", "-mod=readonly", "-buildvcs=true", "-o", file, "./cmd/lcx")
			cmd.Dir = dir
			cmd.Env = append(checkoutEnv(cmd), "GOWORK=off", "CGO_ENABLED=1", "GOFLAGS=")
			cmd.Stderr = os.Stderr
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("build ./cmd/lcx: %w", err)
			}
			return nil
		})
		if err != nil {
			return r, err
		}
	}
	if o.check || !r.Available {
		return r, nil
	}
	r.Updated = true
	r.Notice, err = afterSwap(ctx, target, o.restart)
	if err != nil {
		return r, fmt.Errorf("lcx updated; check the default daemon manually: %w", err)
	}
	return r, nil
}

// Only a checkout of this module is an implicit build source. Do not run
// go tooling during --check: even module inspection can fetch a toolchain.
var coreModule = regexp.MustCompile(`(?m)^\s*module[ \t]+(?:github\.com/edynasty/LumenCortex|"github\.com/edynasty/LumenCortex")[ \t]*(?://[^\n]*)?\r?$`)

// Git invoked by go build must see the selected checkout too, never a
// caller's alternate repository, work tree, object store or private index.
func checkoutEnv(cmd *exec.Cmd) []string {
	env := cmd.Environ()
	out := env[:0]
	for _, e := range env {
		if len(e) < 4 || !strings.EqualFold(e[:4], "GIT_") {
			out = append(out, e)
		}
	}
	return out
}

func sourceRevision(ctx context.Context, o updateOptions) (string, string, bool, error) {
	dir := o.dir
	if dir == "" {
		dir = os.Getenv("LCX_SOURCE_DIR")
	}
	if dir == "" {
		dir = "."
	}
	selected, err := repository.New(dir)
	if err != nil {
		return "", "", false, err
	}
	dir, err = selected.GitRoot(ctx)
	if err != nil {
		return "", "", false, fmt.Errorf("set LCX_SOURCE_DIR to a trusted LumenCortex checkout: %w", err)
	}
	validate := func() error {
		mod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
		if err != nil || !coreModule.Match(mod) {
			return fmt.Errorf("%s is not the LumenCortex Core module", dir)
		}
		return nil
	}
	if err := validate(); err != nil {
		return "", "", false, err
	}
	if o.pull {
		pull := exec.CommandContext(ctx, "git", "-C", dir, "pull", "--ff-only")
		pull.Env = checkoutEnv(pull)
		pull.Stderr = os.Stderr
		if err := pull.Run(); err != nil {
			return "", "", false, fmt.Errorf("git pull --ff-only: %w", err)
		}
		if err := validate(); err != nil {
			return "", "", false, err
		}
	}
	if fi, err := os.Stat(filepath.Join(dir, "cmd", "lcx", "main.go")); err != nil || !fi.Mode().IsRegular() {
		return "", "", false, errors.New("checkout does not contain cmd/lcx/main.go")
	}
	// SnapshotWorkspace disables optional index updates, lazy fetches,
	// fsmonitor, hooks and checkout-specific clean/process filters.
	repo, err := repository.New(dir)
	if err != nil {
		return "", "", false, err
	}
	snapshot := repo.SnapshotWorkspace(ctx)
	if !snapshot.OK || snapshot.Head == "" {
		return "", "", false, errors.New("cannot read source checkout revision")
	}
	return dir, snapshot.Head, snapshot.Dirty(), nil
}

func installCLI(ctx context.Context, target string, original os.FileInfo, wantVersion string, stage func(string) error) error {
	pattern := ".lcx-update-*"
	if runtime.GOOS == "windows" {
		pattern += ".exe"
	}
	f, err := os.CreateTemp(filepath.Dir(target), pattern)
	if err != nil {
		return err
	}
	path := f.Name()
	defer os.Remove(path)
	if err := f.Close(); err != nil {
		return err
	}
	if err := stage(path); err != nil {
		return err
	}
	if err := os.Chmod(path, 0755); err != nil {
		return err
	}
	probe, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(probe, path, "--version").Output()
	if err != nil {
		return fmt.Errorf("staged lcx --version: %w", err)
	}
	line := strings.TrimSpace(string(out))
	parts := strings.Fields(line)
	if len(parts) < 2 || parts[0] != "lcx" || strings.ContainsAny(line, "\r\n") || wantVersion != "" && parts[1] != wantVersion {
		return errors.New("staged executable did not report the expected lcx version")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if now, err := os.Lstat(target); err != nil || !os.SameFile(now, original) {
		return errors.New("installed executable changed during update; retry")
	}
	return os.Rename(path, target)
}

// Stop only the verified original instance. Start through the newly installed
// pathname: the updater is still executing the old inode after a Mach-O swap.
func afterSwap(ctx context.Context, exe string, restart bool) (string, error) {
	paths, err := daemon.ResolveProfilePaths(daemon.DefaultProfileName, "", "")
	if err != nil {
		return "", err
	}
	ep, running, err := daemon.IsRunning(paths)
	if err != nil || !running {
		return "", err
	}
	if ep.StateDir != paths.StateDir {
		const msg = "Cannot verify the default daemon state directory. Restart manually with its original --state-dir."
		if restart {
			return "", errors.New(msg)
		}
		return msg, nil
	}
	if !restart {
		return "The default daemon is running the previous build. Restart it with lcx daemon stop --confirm, then lcx daemon ensure.", nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	result, err := stopDaemon(ctx, paths, ep, "", true)
	if err != nil {
		return "", err
	}
	if drain, ok := result.(hostapi.DaemonDrainResult); ok && (drain.Unconfirmed || drain.State != hostapi.DaemonStateStopping) {
		return "", errors.New("daemon drain unconfirmed; reconcile pending work before restarting")
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		live, running, err := daemon.IsRunning(paths)
		if running && err == nil && live.ServerInstanceID != ep.ServerInstanceID {
			return "", errors.New("another daemon took over the default profile during restart")
		}
		if !running {
			if err != nil {
				return "", err
			}
			break
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-ticker.C:
		}
	}
	ensure := exec.CommandContext(ctx, exe, "daemon", "ensure")
	ensure.Stderr = os.Stderr
	raw, err := ensure.Output()
	if err != nil {
		return "", fmt.Errorf("daemon ensure: %w", err)
	}
	var started struct {
		Started  bool                `json:"started"`
		Endpoint daemon.EndpointInfo `json:"endpoint"`
	}
	if json.Unmarshal(raw, &started) != nil || !started.Started || started.Endpoint.StateDir != paths.StateDir || started.Endpoint.ServerInstanceID == ep.ServerInstanceID {
		return "", errors.New("could not confirm replacement daemon identity")
	}
	return "Default daemon restarted.", nil
}

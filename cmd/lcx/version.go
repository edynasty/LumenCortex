package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"runtime/debug"

	lcx "github.com/edynasty/LumenCortex/runtime"
)

// Optional -ldflags -X main.<name>=... overrides for builds outside a Git checkout.
var version, commit, buildTime string

type buildInfo struct {
	Version    string `json:"version"`
	Commit     string `json:"commit"`
	CommitTime string `json:"commitTime"`
	Modified   bool   `json:"modified"`
	GoVersion  string `json:"goVersion"`
	OS         string `json:"os"`
	Arch       string `json:"arch"`
	Executable string `json:"executable"`
}

func currentBuild() buildInfo {
	exe, _ := os.Executable()
	info, _ := debug.ReadBuildInfo()
	b := buildInfo{Version: lcx.GoRuntimePreviewVersion, Executable: exe, GoVersion: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH}
	if info != nil {
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				b.Commit = s.Value
			case "vcs.time":
				b.CommitTime = s.Value
			case "vcs.modified":
				b.Modified = s.Value == "true"
			}
		}
	}
	if version != "" {
		b.Version = version
	}
	if commit != "" {
		b.Commit = commit
	}
	if buildTime != "" {
		b.CommitTime = buildTime
	}
	return b
}

func (b buildInfo) concise() string {
	s := "lcx " + b.Version
	detail := b.Commit[:min(len(b.Commit), 10)]
	if b.CommitTime != "" {
		if detail != "" {
			detail += ", "
		}
		detail += b.CommitTime
	}
	if detail != "" {
		s += " (" + detail + ")"
	}
	if b.Modified {
		s += "+dirty"
	}
	return s
}

func printVersion(w io.Writer, args []string) error {
	b := currentBuild()
	switch {
	case len(args) == 1 && args[0] != "version":
		_, err := fmt.Fprintln(w, b.concise())
		return err
	case len(args) == 1:
		_, err := fmt.Fprintf(w, "lcx %s\nCommit: %s\nCommit time: %s\nModified: %t\nGo: %s\nPlatform: %s/%s\nExecutable: %s\n",
			b.Version, b.Commit, b.CommitTime, b.Modified, b.GoVersion, b.OS, b.Arch, b.Executable)
		return err
	case len(args) == 2 && args[0] == "version" && args[1] == "--json":
		return json.NewEncoder(w).Encode(b)
	default:
		return errors.New("usage: lcx version [--json] | lcx -v | lcx --version")
	}
}

const commandHelp = `Usage: lcx <command> [arguments]

  agent [--worktree] <goal>   Start an agent run; resume <session-id> continues it
  acp                         Serve Agent Client Protocol over stdio
  models [--probe]            List native and cached external models; --probe refreshes trusted agents
  harness <id>                Run OMP, Antigravity, OpenCode or a registered ACP agent (--probe, --session, --set, --context)
  daemon                      Serve, ensure, inspect or stop the local daemon
  health [--resources]        Show workspace health or this CLI process's resource snapshot
  bot                         Manage private bots and manual turns via the local daemon (bot --help)
  goal                        Control bounded bot campaigns via the local daemon (goal --help)
  dispatch                    Manage reviewed cross-workspace orders (dispatch --help)
  card                        Review and answer private decisions (card --help)
  routine                     Review, approve or control bot routines (routine --help)
  notification                Inspect deliveries and manage channels (notification --help)
  sessions                    List sessions; session-new and session-delete manage them
  worktree                    Inspect and manage session worktrees
  checks                      Inspect or approve required checks
  db                          Administer the local database schema
  plugins                     List and manage plugins and MCP templates
  provider [check]            Check the default model configuration without sending a request
  version [--json]            Show build details; -v or --version prints one line
  update                      Check or install a release or local build (update --help)

Also: agents, skills, mcp, import, approve, delivery-verify, shell,
      eval, cognition, governor, recovery. No command prints workspace health.`

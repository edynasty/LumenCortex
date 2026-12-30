package main

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/edynasty/LumenCortex/config"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

const harnessUsage = "usage: lcx harness <id> [--probe] [--session ID | --worktree] [--set ID=VALUE] [--context PATH] [--] <message>"

// Keep query syntax separate from `harness <id>`: even "models" is a valid
// registry ID. The common read-only path needs no database or daemon lease.
func runModelsCommand(ctx context.Context, workspace string, args []string) error {
	if len(args) > 1 || len(args) == 1 && args[0] != "--probe" {
		return errors.New("usage: lcx models [--probe]")
	}
	cfg, err := config.Load(workspace)
	if err != nil {
		return err
	}
	eff := cfg.Effective()
	var catalogs []lcx.HarnessCatalogEntry
	if len(args) > 0 && eff.Trusted {
		e, err := lcx.OpenContext(ctx, lcx.Options{Workspace: workspace, DeferScheduler: true})
		if err != nil {
			return err
		}
		catalogs, err = e.HarnessCatalog(ctx, "all")
		if err = errors.Join(err, e.Close()); err != nil {
			return err
		}
	} else {
		catalogs = lcx.CachedHarnessCatalog(eff)
	}
	type model struct {
		Harness string `json:"harness"`
		Label   string `json:"label"`
		ID      string `json:"modelId"`
		Name    string `json:"name"`
	}
	type source struct {
		Harness   string `json:"harness"`
		Label     string `json:"label"`
		Status    string `json:"status"`
		UpdatedAt string `json:"updatedAt,omitempty"`
	}
	models := make([]model, 0, len(eff.Catalog))
	for _, m := range eff.Catalog {
		models = append(models, model{"lcx", m.ProviderName, string(m.Ref), cmp.Or(m.ModelName, string(m.Ref))})
	}
	sources := make([]source, 0, len(catalogs))
	for _, entry := range catalogs {
		sources = append(sources, source{entry.Harness, entry.Label, entry.Status, entry.UpdatedAt})
		for _, option := range entry.ConfigOptions {
			if option.Category == "model" {
				for _, choice := range option.Options {
					models = append(models, model{entry.Harness, entry.Label, choice.Value, choice.Name})
				}
			}
		}
	}
	return printJSON(map[string]any{"models": models, "harnesses": sources})
}

// An external executor does not inherit the native provider, tool grants,
// cognitive maintenance, or the native CLI's default read-only policy.
func runHarnessCommand(ctx context.Context, engine *lcx.Engine, args []string) error {
	if len(args) == 0 || !config.ValidExternalHarnessID(args[0]) {
		return errors.New(harnessUsage)
	}
	name := args[0]
	fs := flag.NewFlagSet("harness", flag.ContinueOnError)
	probe := fs.Bool("probe", false, "discover available settings without sending a message")
	id := fs.String("session", "", "continue a session from the same harness")
	worktree := fs.Bool("worktree", false, "create a Git worktree before running")
	var settings []lcx.HarnessSetting
	var paths []string
	fs.Func("set", "set an option from --probe (repeatable)", func(raw string) error {
		key, value, ok := strings.Cut(raw, "=")
		if !ok || key == "" || value == "" {
			return errors.New("expected ID=VALUE")
		}
		settings = append(settings, lcx.HarnessSetting{ID: key, Value: value})
		return nil
	})
	fs.Func("context", "attach a checkout-relative file or directory (repeatable)", func(path string) error {
		paths = append(paths, path)
		return nil
	})
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *probe {
		if *id != "" && len(settings) > 0 {
			return errors.New("--probe with --session is read-only; use --set on the next turn")
		}
		if fs.NArg() != 0 || *worktree || len(paths) > 0 {
			return errors.New(harnessUsage)
		}
		view, err := engine.ProbeHarness(ctx, *id, name, settings)
		if err != nil {
			return err
		}
		if err := printJSON(view); err != nil {
			return err
		}
		if view.Status != "ready" {
			return fmt.Errorf("%s: %s", name, view.Status)
		}
		return nil
	}
	text := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if text == "" || *worktree && *id != "" {
		return errors.New(harnessUsage)
	}
	deadline, err := deadlineFromEnv(processStart)
	if err != nil {
		return err
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	opts := lcx.AgentOptions{Harness: name, HarnessSettings: settings, Interactive: true, Deadline: deadline}
	opts.ApproveHarness = harnessApprover(ctx, os.Stdin)
	if *id == "" {
		handle, err := engine.NewSession(ctx, lcx.SessionOptions{Harness: name, Goal: text, HarnessPaths: paths})
		if err != nil {
			return err
		}
		*id = handle.ID
		if *worktree {
			if _, err := engine.AttachWorktree(ctx, *id, "HEAD"); err != nil {
				return fmt.Errorf("session %s: %w", *id, err)
			}
		}
	} else {
		opts.Input, opts.HarnessPaths = text, paths
	}
	result, runErr := engine.RunAgent(ctx, *id, opts)
	if result.SessionID != "" {
		// External usage and spend are unknown, not LCX's zero-valued counters.
		if err := printJSON(struct {
			SessionID string `json:"sessionId"`
			Harness   string `json:"harness"`
			Status    string `json:"status"`
			Final     string `json:"final,omitempty"`
			ExitKind  string `json:"exitKind,omitempty"`
		}{result.SessionID, name, result.Status, result.Final, result.ExitKind}); err != nil && runErr == nil {
			return err
		}
	}
	return runErr
}

// One demand-driven reader per CLI invocation. Keep any pasted lines buffered
// for the next challenge, and never start another read after a cancelled ask.
// A terminal read can outlive a disconnect; this command then exits without
// closing or changing the blocking mode of the caller's standard input.
func harnessApprover(ctx context.Context, in *os.File) func(context.Context, lcx.HarnessPermission) string {
	stat, err := in.Stat()
	if err != nil || stat.Mode()&os.ModeCharDevice == 0 {
		return func(context.Context, lcx.HarnessPermission) string { return "" }
	}
	requests := make(chan struct{})
	answers := make(chan int)
	go func() {
		defer close(answers)
		reader := bufio.NewReader(in)
		for {
			select {
			case <-ctx.Done():
				return
			case <-requests:
			}
			line, err := reader.ReadSlice('\n')
			if err != nil {
				return
			}
			n, err := strconv.Atoi(strings.TrimSpace(string(line)))
			if err != nil {
				n = 0
			}
			select {
			case answers <- n:
			case <-ctx.Done():
				return
			}
		}
	}()
	return func(ask context.Context, p lcx.HarnessPermission) string {
		fmt.Fprintf(os.Stderr, "External agent requests permission: %q\n", p.Title)
		for i, option := range p.Options {
			fmt.Fprintf(os.Stderr, "%d. %s: %q\n", i+1, option.Kind, option.Name)
		}
		fmt.Fprint(os.Stderr, "Choose a number (Enter to cancel the turn): ")
		select {
		case <-ask.Done():
			return ""
		case requests <- struct{}{}:
		}
		select {
		case <-ask.Done():
			return ""
		case n := <-answers:
			if n > 0 && n <= len(p.Options) {
				return p.Options[n-1].OptionID
			}
			return ""
		}
	}
}

// exp002r-haiku-preflight checks one approved Haiku endpoint with synthetic
// data (describe|run) and, under a separate single-use Owner approval that
// names a passed preflight, runs the frozen Stage 1 queue once
// (stage1-describe|stage1-run). One binary, so one executable SHA-256 binds
// both approvals.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/edynasty/LumenCortex/internal/cogevo/exp002r"
)

const usage = "usage: exp002r-haiku-preflight describe|run|stage1-canary-describe <canary-corpus-root>|stage1-canary-run <canary-corpus-root>|stage1-describe <corpus-root>|stage1-run <corpus-root>"

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, usage)
		return 64
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	switch {
	case args[0] == "describe" && len(args) == 1:
		if err := exp002r.DescribeHaikuPreflight(os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "cannot describe this executable")
			return 1
		}
		return 0
	case args[0] == "run" && len(args) == 1:
		dir, err := exp002r.RunHaikuPreflight(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v; journal=%q\n", err, dir)
			return 1
		}
		fmt.Fprintf(os.Stdout, "PROTOCOL_PASS; actual cost pending reconciliation; journal=%q\n", dir)
		return 0
	case args[0] == "stage1-canary-describe" && len(args) == 2:
		if err := exp002r.DescribeHaikuCanary(os.Stdout, args[1]); err != nil {
			fmt.Fprintf(os.Stderr, "cannot describe Haiku canary: %v\n", err)
			return 1
		}
		return 0
	case args[0] == "stage1-canary-run" && len(args) == 2:
		dir, err := exp002r.RunHaikuCanary(ctx, args[1])
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v; journal=%q\n", err, dir)
			return 1
		}
		fmt.Fprintf(os.Stdout, "CANARY_FULL_CHAIN_PASS; actual cost pending reconciliation; journal=%q\n", dir)
		return 0
	case args[0] == "stage1-describe" && len(args) == 2:
		if err := exp002r.DescribeHaikuStage1(os.Stdout, args[1]); err != nil {
			fmt.Fprintf(os.Stderr, "cannot describe Stage 1: %v\n", err)
			return 1
		}
		return 0
	case args[0] == "stage1-run" && len(args) == 2:
		dir, err := exp002r.RunHaikuStage1(ctx, args[1])
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v; journal=%q\n", err, dir)
			return 1
		}
		fmt.Fprintf(os.Stdout, "STAGE1_COMPLETED; actual cost pending reconciliation; journal=%q\n", dir)
		return 0
	default:
		fmt.Fprintln(os.Stderr, usage)
		return 64
	}
}

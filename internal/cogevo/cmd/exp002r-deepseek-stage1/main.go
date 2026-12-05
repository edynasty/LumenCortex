// exp002r-deepseek-stage1 checks one approved DeepSeek OpenAI Chat Completions
// endpoint with synthetic data (describe|run) and, under a separate single-use
// Owner approval that names a passed preflight, runs the frozen Stage 1 queue
// once (stage1-describe|stage1-run). One binary, so one executable SHA-256
// binds both approvals.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/edynasty/LumenCortex/internal/cogevo/exp002r"
)

const usage = "usage: exp002r-deepseek-stage1 describe|run|stage1-describe <corpus-root>|stage1-run <corpus-root>|stage1b-eligibility <corpus-root>|stage1b-canary-describe <canary-root>|stage1b-canary-run <canary-root>|stage1b-describe <corpus-root>|stage1b-run <corpus-root>|stage1b-subset-describe <corpus-root>|stage1b-subset-run <corpus-root>"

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
		if err := exp002r.DescribeDeepSeekPreflight(os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "cannot describe this executable: %v\n", err)
			return 1
		}
		return 0
	case args[0] == "run" && len(args) == 1:
		dir, err := exp002r.RunDeepSeekPreflight(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v; journal=%q\n", err, dir)
			return 1
		}
		verdict := readTerminalVerdict(dir)
		fmt.Fprintf(os.Stdout, "%s; actual cost pending reconciliation; journal=%q\n", verdict, dir)
		return 0
	case args[0] == "stage1-describe" && len(args) == 2:
		if err := exp002r.DescribeDeepSeekStage1(os.Stdout, args[1]); err != nil {
			fmt.Fprintf(os.Stderr, "cannot describe Stage 1: %v\n", err)
			return 1
		}
		return 0
	case args[0] == "stage1-run" && len(args) == 2:
		dir, err := exp002r.RunDeepSeekStage1(ctx, args[1])
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v; journal=%q\n", err, dir)
			return 1
		}
		fmt.Fprintf(os.Stdout, "STAGE1_COMPLETED; actual cost pending reconciliation; journal=%q\n", dir)
		return 0
	case args[0] == "stage1b-eligibility" && len(args) == 2:
		if err := exp002r.WriteStage1BBaselineEligibility(ctx, os.Stdout, args[1]); err != nil {
			fmt.Fprintf(os.Stderr, "cannot evaluate Stage 1B baseline eligibility: %v\n", err)
			return 1
		}
		return 0
	case args[0] == "stage1b-canary-describe" && len(args) == 2:
		if err := exp002r.DescribeDeepSeekStage1BCanary(os.Stdout, args[1]); err != nil {
			fmt.Fprintf(os.Stderr, "cannot describe Stage 1B Canary: %v\n", err)
			return 1
		}
		return 0
	case args[0] == "stage1b-canary-run" && len(args) == 2:
		dir, err := exp002r.RunDeepSeekStage1BCanary(ctx, args[1])
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v; journal=%q\n", err, dir)
			return 1
		}
		fmt.Fprintf(os.Stdout, "CANARY_FULL_CHAIN_PASS; actual cost pending reconciliation; journal=%q\n", dir)
		return 0
	case args[0] == "stage1b-describe" && len(args) == 2:
		if err := exp002r.DescribeDeepSeekStage1B(os.Stdout, args[1]); err != nil {
			fmt.Fprintf(os.Stderr, "cannot describe Stage 1B: %v\n", err)
			return 1
		}
		return 0
	case args[0] == "stage1b-run" && len(args) == 2:
		dir, err := exp002r.RunDeepSeekStage1B(ctx, args[1])
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v; journal=%q\n", err, dir)
			return 1
		}
		fmt.Fprintf(os.Stdout, "STAGE1B_COMPLETED; actual cost pending reconciliation; journal=%q\n", dir)
		return 0
	case args[0] == "stage1b-subset-describe" && len(args) == 2:
		if err := exp002r.DescribeDeepSeekStage1BSubset(os.Stdout, args[1]); err != nil {
			fmt.Fprintf(os.Stderr, "cannot describe Stage 1B Subset: %v\n", err)
			return 1
		}
		return 0
	case args[0] == "stage1b-subset-run" && len(args) == 2:
		dir, err := exp002r.RunDeepSeekStage1BSubset(ctx, args[1])
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v; journal=%q\n", err, dir)
			return 1
		}
		fmt.Fprintf(os.Stdout, "STAGE1B_SUBSET_COMPLETED; actual cost pending reconciliation; journal=%q\n", dir)
		return 0
	default:
		fmt.Fprintln(os.Stderr, usage)
		return 64
	}
}

func readTerminalVerdict(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, "terminal.json"))
	if err != nil {
		return "UNKNOWN"
	}
	var t struct {
		Verdict string `json:"verdict"`
	}
	if json.Unmarshal(b, &t) != nil || t.Verdict == "" {
		return "UNKNOWN"
	}
	return t.Verdict
}

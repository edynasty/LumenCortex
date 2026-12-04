// exp002r-haiku-preflight checks one approved Haiku endpoint with synthetic data.
// It does not enable or use the Stage 1 live runner.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/edynasty/LumenCortex/internal/cogevo/exp002r"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: exp002r-haiku-preflight describe|run")
		return 64
	}
	switch args[0] {
	case "describe":
		if err := exp002r.DescribeHaikuPreflight(os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "cannot describe this executable")
			return 1
		}
		return 0
	case "run":
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		dir, err := exp002r.RunHaikuPreflight(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v; journal=%q\n", err, dir)
			return 1
		}
		fmt.Fprintf(os.Stdout, "PROTOCOL_PASS; actual cost pending reconciliation; journal=%q\n", dir)
		return 0
	default:
		fmt.Fprintln(os.Stderr, "usage: exp002r-haiku-preflight describe|run")
		return 64
	}
}

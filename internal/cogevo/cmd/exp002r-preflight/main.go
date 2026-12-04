// Command exp002r-preflight is the standalone, locked-by-default EXP-002-R
// provider preflight (at most two serial requests). It is not the Stage 1 live
// runner. Without an Owner authorization record matching the frozen config it
// refuses with zero network dials. See
// docs/cognitive-evolution/experiments/EXP-002-R/PROVIDER-PREFLIGHT-RUNBOOK.md.
//
//	exp002r-preflight -config CONFIG -print-frozen [-request1-out FILE]
//	exp002r-preflight -config CONFIG -authorization AUTH -evidence-out FILE
//	exp002r-preflight -config CONFIG -verify-evidence FILE
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/edynasty/LumenCortex/internal/cogevo/exp002r"
)

const (
	exitOK      = 0
	exitStopped = 1
	exitRefused = 2
	exitUsage   = 64
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("exp002r-preflight", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", "", "frozen preflight config JSON (required)")
	printFrozen := fs.Bool("print-frozen", false, "offline: print request-1/template/config SHA-256 and exit")
	request1Out := fs.String("request1-out", "", "with -print-frozen: write the exact request-1 bytes to this new file")
	authPath := fs.String("authorization", "", "Owner authorization record JSON; without it the run is refused (locked)")
	evidenceOut := fs.String("evidence-out", "", "new evidence JSON file to create (never overwritten)")
	verifyPath := fs.String("verify-evidence", "", "offline: re-verify an evidence file against the config")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *configPath == "" {
		fmt.Fprintln(stderr, "usage: exp002r-preflight -config CONFIG (-print-frozen | -verify-evidence FILE | -authorization AUTH -evidence-out FILE)")
		return exitUsage
	}
	modes := 0
	for _, on := range []bool{*printFrozen, *verifyPath != "", *authPath != "" || *evidenceOut != ""} {
		if on {
			modes++
		}
	}
	if modes > 1 || (*request1Out != "" && !*printFrozen) {
		fmt.Fprintln(stderr, "exp002r-preflight: choose exactly one of -print-frozen, -verify-evidence, or a run")
		return exitUsage
	}
	rawCfg, err := os.ReadFile(*configPath)
	if err != nil {
		fmt.Fprintf(stderr, "exp002r-preflight: read config: %v\n", err)
		return exitRefused
	}
	cfg, err := exp002r.LoadProviderPreflightConfig(rawCfg)
	if err != nil {
		fmt.Fprintf(stderr, "exp002r-preflight: REFUSED %v\n", err)
		return exitRefused
	}
	switch {
	case *printFrozen:
		return printFrozenIdentity(cfg, *request1Out, stdout, stderr)
	case *verifyPath != "":
		raw, err := os.ReadFile(*verifyPath)
		if err != nil {
			fmt.Fprintf(stderr, "exp002r-preflight: read evidence: %v\n", err)
			return exitRefused
		}
		ev, err := exp002r.VerifyProviderPreflightEvidence(cfg, raw)
		if err != nil {
			fmt.Fprintf(stderr, "exp002r-preflight: EVIDENCE_INVALID %v\n", err)
			return exitRefused
		}
		fmt.Fprintf(stdout, "EVIDENCE_VERIFIED verdict=%s stop_reason=%q requests=%d authorization_id=%s\n", ev.Verdict, ev.StopReason, len(ev.Requests), ev.AuthorizationID)
		return exitOK
	}
	if *authPath == "" {
		fmt.Fprintf(stderr, "exp002r-preflight: REFUSED %v (zero requests sent)\n", exp002r.ErrPreflightLocked)
		return exitRefused
	}
	if *evidenceOut == "" {
		fmt.Fprintln(stderr, "exp002r-preflight: REFUSED -evidence-out is required (zero requests sent)")
		return exitRefused
	}
	rawAuth, err := os.ReadFile(*authPath)
	if err != nil {
		fmt.Fprintf(stderr, "exp002r-preflight: REFUSED read authorization: %v (zero requests sent)\n", err)
		return exitRefused
	}
	auth, err := exp002r.LoadProviderPreflightAuthorization(rawAuth)
	if err != nil {
		fmt.Fprintf(stderr, "exp002r-preflight: REFUSED %v (zero requests sent)\n", err)
		return exitRefused
	}
	// Reserve the evidence file before any dial: an existing file (for example a
	// previous run under the same authorization) refuses the run.
	out, err := os.OpenFile(*evidenceOut, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		fmt.Fprintf(stderr, "exp002r-preflight: REFUSED evidence file: %v (zero requests sent)\n", err)
		return exitRefused
	}
	ev, runErr := exp002r.RunProviderPreflight(context.Background(), cfg, &auth)
	if errors.Is(runErr, exp002r.ErrPreflightEvidenceCredentialLeak) {
		out.Close()
		os.Remove(*evidenceOut)
		fmt.Fprintf(stderr, "exp002r-preflight: STOPPED %v: requests were sent but evidence is withheld; report to the Owner\n", runErr)
		return exitStopped
	}
	if len(ev.Requests) == 0 {
		out.Close()
		os.Remove(*evidenceOut)
		fmt.Fprintf(stderr, "exp002r-preflight: REFUSED %v (zero requests sent)\n", runErr)
		return exitRefused
	}
	b, err := json.MarshalIndent(ev, "", "  ")
	if err == nil {
		_, err = out.Write(append(b, '\n'))
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		fmt.Fprintf(stderr, "exp002r-preflight: write evidence: %v\n", err)
		return exitRefused
	}
	fmt.Fprintf(stdout, "PREFLIGHT verdict=%s stop_reason=%q requests_sent=%d evidence=%s\n", ev.Verdict, ev.StopReason, len(ev.Requests), *evidenceOut)
	if errors.Is(runErr, exp002r.ErrPreflightStopped) {
		return exitStopped
	}
	return exitOK
}

func printFrozenIdentity(cfg exp002r.ProviderPreflightConfig, request1Out string, stdout, stderr io.Writer) int {
	f, err := exp002r.ComputeProviderPreflightFrozen(cfg)
	if err != nil {
		fmt.Fprintf(stderr, "exp002r-preflight: REFUSED %v\n", err)
		return exitRefused
	}
	if request1Out != "" {
		if err := writeNew(request1Out, f.Request1Body); err != nil {
			fmt.Fprintf(stderr, "exp002r-preflight: write request-1 bytes: %v\n", err)
			return exitRefused
		}
	}
	b, _ := json.MarshalIndent(f, "", "  ")
	fmt.Fprintf(stdout, "%s\n", b)
	if !f.PinsMatch {
		fmt.Fprintln(stderr, "exp002r-preflight: config pins (request1_sha256/template_sha256) do not match the computed values; a run would be refused")
		return exitRefused
	}
	return exitOK
}

func writeNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

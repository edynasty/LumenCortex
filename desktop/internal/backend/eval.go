package backend

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/edynasty/LumenCortex/evalapi"
	"github.com/edynasty/LumenCortex/evalruntime"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// Execution is disabled unless the host explicitly enables it. Interpreter paths
// alone are not permission to launch a kernel. Linux hosts additionally require
// the existing independent-UID broker; this adapter never falls back in-process.
const (
	envEvalPython     = "LCX_EVAL_PYTHON"
	envEvalJavaScript = "LCX_EVAL_JAVASCRIPT"
	envEvalEnabled    = "LCX_EVAL_ENABLED"
	envEvalBroker     = "LCX_EVAL_BROKER_SOCKET"
	envEvalGrant      = "LCX_EVAL_BROKER_GRANT"
)

// EvalConfig is the execution configuration the Desktop host resolved, for Settings and for the
// notebook's empty state. It names what is configured, never what a kernel contains.
type EvalConfig struct {
	Enabled    bool   `json:"enabled"`
	Python     string `json:"python"`
	JavaScript string `json:"javascript"`
	// PythonExplicit and JavaScriptExplicit report whether the executable came from the host
	// environment rather than from discovery.
	PythonExplicit     bool `json:"pythonExplicit"`
	JavaScriptExplicit bool `json:"javascriptExplicit"`
	// Daemon reports that the daemon answered: Python and JavaScript are then empty (the executables
	// stay the daemon's), and Runtimes lists what the daemon resolved.
	Daemon   bool               `json:"daemon,omitempty"`
	Runtimes []ExecutionRuntime `json:"runtimes,omitempty"`
}

// EvalOptions resolves explicit host opt-in and preserves Core's nil/off contract.
func EvalOptions() (*lcx.EvalOptions, error) {
	enabled := strings.TrimSpace(os.Getenv(envEvalEnabled))
	if enabled == "" || enabled == "0" {
		return nil, nil
	}
	if enabled != "1" {
		return nil, errors.New("LCX_EVAL_ENABLED must be 0 or 1")
	}
	options := &lcx.EvalOptions{Python: strings.TrimSpace(os.Getenv(envEvalPython)), JavaScript: strings.TrimSpace(os.Getenv(envEvalJavaScript)), Budget: evalBudget()}
	if runtime.GOOS == "linux" {
		socket, grant := strings.TrimSpace(os.Getenv(envEvalBroker)), strings.TrimSpace(os.Getenv(envEvalGrant))
		if !filepath.IsAbs(socket) || len(grant) != 32 {
			return nil, errors.New("Linux Eval requires an absolute LCX_EVAL_BROKER_SOCKET and one-use LCX_EVAL_BROKER_GRANT")
		}
		options.Broker = &evalruntime.BrokerOptions{Socket: socket, GrantID: grant}
		options.RequireCallerIsolation = true
	}
	return options, nil
}

// EvalConfig reports the execution configuration of the session: the daemon's own opt-in in the
// daemon session, this process's environment in the Embedded one.
func (r *Runtime) EvalConfig(ctx context.Context) (EvalConfig, error) {
	if r.daemonRequested {
		return r.daemonEvalConfig(ctx)
	}
	return EvalConfiguration(), nil
}

// EvalConfiguration reports the resolved host configuration for the UI.
func EvalConfiguration() EvalConfig {
	return EvalConfig{
		Enabled:            strings.TrimSpace(os.Getenv(envEvalEnabled)) == "1",
		Python:             strings.TrimSpace(os.Getenv(envEvalPython)),
		JavaScript:         strings.TrimSpace(os.Getenv(envEvalJavaScript)),
		PythonExplicit:     strings.TrimSpace(os.Getenv(envEvalPython)) != "",
		JavaScriptExplicit: strings.TrimSpace(os.Getenv(envEvalJavaScript)) != "",
	}
}

// evalBudget is the default resource budget of one execution session. It is explicit rather than zero
// so a host that never configures limits still cannot ask for an unbounded run: two workers, so a
// Python cell and a JavaScript cell of one notebook can hold live kernels at the same time; one
// callback depth; two minutes of wall clock; 2 GiB of memory; and bounded output, artifacts and disk.
func evalBudget() evalapi.Budget {
	return evalapi.Budget{
		WallSeconds:   120,
		CPUSeconds:    120,
		MemoryBytes:   2 << 30,
		OutputBytes:   1 << 20,
		ArtifactBytes: 64 << 20,
		DiskBytes:     512 << 20,
		MaxWorkers:    2,
		MaxCallbacks:  32,
		MaxDepth:      1,
	}
}

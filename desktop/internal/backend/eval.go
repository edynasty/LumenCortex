package backend

import (
	"context"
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

// EvalConfig reports the execution configuration of the session: the daemon's own opt-in in the
// daemon session, this process's environment in the Embedded one.
func (r *Runtime) EvalConfig(ctx context.Context) (EvalConfig, error) {
	return r.daemonEvalConfig(ctx)
}

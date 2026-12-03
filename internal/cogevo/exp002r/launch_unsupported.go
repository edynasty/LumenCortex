//go:build !darwin || !cgo

package exp002r

import "context"

const launchBackend = "unavailable"

func sandboxLauncherPath() (string, error) { return "", ErrSandboxUnavailable }

func runOwnedSandboxJob(context.Context, string, []string, string, string, []string) ProcessRunResult {
	return ProcessRunResult{ExitCode: -1, JobEmpty: true, LaunchErr: ErrSandboxUnavailable}
}

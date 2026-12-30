package notify

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
)

const displayScript = `on run argv
 display notification (item 1 of argv) with title "LumenCortex"
end run`

// Run only a fixed system executable. No shell, PATH lookup, response output,
// inherited provider credentials or platform action tokens.
func system(ctx context.Context, text string) Result {
	return submit(ctx, runtime.GOOS, text, os.Getenv, func(ctx context.Context, path string, args, env []string) error {
		cmd := exec.CommandContext(ctx, path, args...)
		cmd.Dir = "/"
		cmd.Env = env
		return cmd.Run()
	})
}

type runCommand func(context.Context, string, []string, []string) error

func submit(ctx context.Context, platform, text string, getenv func(string) string, run runCommand) Result {
	env := []string{"PATH=/usr/bin:/bin"}
	var err error
	switch platform {
	case "darwin":
		if err = run(ctx, "/bin/launchctl", []string{"print", "gui/" + strconv.Itoa(os.Getuid())}, env); err != nil {
			return Result{State: "unavailable", Reason: "no_user_session"}
		}
		err = run(ctx, "/usr/bin/osascript", []string{"-e", displayScript, "--", text}, env)
	case "linux":
		bus := getenv("DBUS_SESSION_BUS_ADDRESS")
		if getenv("DISPLAY") == "" && getenv("WAYLAND_DISPLAY") == "" || bus == "" && getenv("XDG_RUNTIME_DIR") == "" {
			return Result{State: "unavailable", Reason: "no_user_session"}
		}
		// Never let a session address start an external command or use TCP.
		if bus != "" && (!strings.HasPrefix(bus, "unix:") || strings.Contains(bus, ";")) {
			return Result{State: "unavailable", Reason: "backend_unavailable"}
		}
		for _, key := range []string{"DISPLAY", "WAYLAND_DISPLAY", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"} {
			if v := getenv(key); v != "" {
				env = append(env, key+"="+v)
			}
		}
		err = run(ctx, "/usr/bin/notify-send", []string{"--app-name=LumenCortex", "--", "LumenCortex", text}, env)
	default:
		return Result{State: "unavailable", Reason: "unsupported"}
	}
	switch {
	case err == nil:
		return Result{State: "accepted", Reason: "accepted_by_os"}
	case errors.Is(err, os.ErrPermission):
		return Result{State: "unavailable", Reason: "permission_denied"}
	case ctx.Err() != nil:
		return Result{State: "delivery_unknown", Reason: "possibly_sent"}
	default:
		return Result{State: "unavailable", Reason: "backend_unavailable"}
	}
}

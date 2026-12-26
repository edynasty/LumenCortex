//go:build !windows

package runtime

import (
	"strings"
	"testing"
)

func TestHostShellDoesNotInheritOnBrokenReload(t *testing.T) {
	skipWithoutSh(t)
	t.Setenv("LCX_CUSTOM_BOUND", "sensitive-host-value")
	useGlobalConfig(t, strings.Replace(boundCatalog("test/b0"), `"baseURL":`, `"apiKey":"{env:LCX_CUSTOM_BOUND}","baseURL":`, 1))
	e := openEngineAt(t, t.TempDir())
	h := newTestSession(t, e, "launch hygiene")
	for _, broken := range []bool{false, true} {
		if broken {
			useGlobalConfig(t, `{"providers":`)
		}
		out, err := h.RunShell(t.Context(), `if test -n "$LCX_CUSTOM_BOUND"; then exit 51; fi; printf filtered`)
		if err != nil || out.ExitCode != 0 || out.Stdout.Total != 8 {
			t.Fatalf("broken reload=%v: exit=%d bytes=%d err=%v", broken, out.ExitCode, out.Stdout.Total, err)
		}
	}
}

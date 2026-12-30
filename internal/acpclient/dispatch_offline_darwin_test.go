//go:build darwin

package acpclient

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Opt-in because this uses a locally installed CLI. The agent gets neither the
// real HOME nor inherited provider variables, and the OS sandbox permits only
// this test's HTTP listener. Never run an unsandboxed fallback on setup error.
func TestDispatchOMPInstalledOffline(t *testing.T) {
	if os.Getenv("LCX_TEST_OMP_OFFLINE") != "1" {
		t.Skip("set LCX_TEST_OMP_OFFLINE=1 on macOS with omp installed")
	}
	bin, err := exec.LookPath("omp")
	if err != nil {
		t.Fatal(err)
	}
	bin, err = filepath.EvalSymlinks(bin)
	if err != nil || !filepath.IsAbs(bin) {
		t.Fatal("expected absolute installed omp")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	agent, workspace := filepath.Join(home, ".omp", "agent"), filepath.Join(home, "project")
	for _, d := range []string{agent, workspace} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	var prompts atomic.Int32
	const task = "Answer the offline sample with the requested value."
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var req struct {
			Model    string
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
		}
		if json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req) != nil || req.Model != "offline-sample" {
			http.Error(w, "unexpected request", 400)
			return
		}
		for _, m := range req.Messages {
			if m.Role == "user" && strings.Contains(string(m.Content), task) {
				prompts.Add(1)
				break
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: "+`{"id":"chatcmpl-local","object":"chat.completion.chunk","created":1,"model":"offline-sample","choices":[{"index":0,"delta":{"role":"assistant","content":"offline-accepted"},"finish_reason":null}]}`+"\n\n")
		fmt.Fprint(w, "data: "+`{"id":"chatcmpl-local","object":"chat.completion.chunk","created":1,"model":"offline-sample","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":8,"completion_tokens":1,"total_tokens":9}}`+"\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	endpoint, err := url.Parse(server.URL)
	if err != nil || endpoint.Hostname() != "127.0.0.1" || endpoint.Port() == "" {
		t.Fatal("expected loopback server")
	}
	const model = "lcx-test/offline-sample"
	models := `providers:
  lcx-test:
    baseUrl: ` + server.URL + `/v1
    api: openai-completions
    apiKey: offline-test-only
    models:
      - id: offline-sample
        name: Offline sample
        reasoning: false
        input: [text]
        contextWindow: 128000
        maxTokens: 2048
        cost: {input: 0, output: 0, cacheRead: 0, cacheWrite: 0}
`
	settings := "modelRoles:\n  default: " + model + "\n  smol: " + model + "\nenabledModels: [" + model + "]\n"
	for name, contents := range map[string]string{"models.yml": models, "config.yml": settings} {
		if err := os.WriteFile(filepath.Join(agent, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Darwin 27 dyld opens the root directory itself (not its descendants).
	// JavaScriptCore reads the system zone database behind /etc/localtime.
	profile := fmt.Sprintf(`(version 1)
(allow default)
(deny network*)
(allow network-outbound (remote tcp "localhost:%s"))
(deny file-read-data)
(allow file-read-data (literal %q) (subpath %q) (literal "/") (subpath "/System") (subpath "/usr") (subpath "/bin") (subpath "/dev") (subpath "/private/etc/ssl") (literal "/private/etc/hosts") (literal "/private/etc/localtime") (subpath "/private/var/db/timezone"))
(deny file-write*)
(allow file-write* (subpath %q) (literal "/dev/null"))
(deny mach-lookup (global-name "com.apple.securityd") (global-name "com.apple.securityd.xpc") (global-name "com.apple.keychainaccess"))`, endpoint.Port(), bin, home, home)
	launch := Launch{Harness: "omp", Path: "/usr/bin/sandbox-exec", Args: []string{"-p", profile, bin, "acp"}, Dir: workspace,
		Env: []string{"HOME=" + home, "TMPDIR=" + home, "PI_CODING_AGENT_DIR=" + agent, "PATH=/usr/bin:/bin", "LANG=en_US.UTF-8", "NO_PROXY=127.0.0.1,localhost", "CI=1"}}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	probe, err := RunDispatch(ctx, launch, model, "", "", nil, Callbacks{})
	if err != nil || !probe.Confirmed || probe.Model != model || probe.Mode == "" || prompts.Load() != 0 {
		t.Fatalf("isolated probe: %+v err=%v", probe, err)
	}
	var text strings.Builder
	var writes int
	observer := DispatchObserver{Issue: func(_ context.Context, effect string, write func() error) error {
		if effect == EffectPrompt {
			writes++
		}
		return write()
	}, Opened: func(info Info) error {
		if info.SessionID == "" {
			return ErrProtocol
		}
		return nil
	}}
	out, err := RunDispatch(ctx, launch, model, probe.Mode, task, &observer, Callbacks{Ready: func(info Info) error {
		if len(Confirmed(info.ConfigOptions)) < 2 {
			return ErrSetup
		}
		return nil
	}, Text: func(s string) { text.WriteString(s) }})
	if err != nil || !out.Confirmed || out.StopReason != "end_turn" || !out.Exit.CleanupConfirmed || out.Exit.ExitCode == nil || *out.Exit.ExitCode != 0 || out.Forced || strings.TrimSpace(text.String()) != "offline-accepted" || prompts.Load() != 1 || writes != 1 {
		t.Fatalf("isolated turn: %+v err=%v writes=%d prompts=%d expectedText=%t", out, err, writes, prompts.Load(), strings.TrimSpace(text.String()) == "offline-accepted")
	}
}

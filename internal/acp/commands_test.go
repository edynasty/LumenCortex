package acp

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

func textAnswer(text string) protocol.ProviderResponse {
	return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: text}}
}
func commandTurn(p *peer, id, cmd string) string {
	p.t.Helper()
	p.ask(id, fmt.Sprintf(`{"type":"text","text":%q}`, cmd))
	return p.finish("end_turn")
}

func (p testProvider) EffortEncoding(level string) string {
	if level == "high" || level == "low" {
		return "named:" + level
	}
	return ""
}

func TestFastSwitchAndBindingIsolation(t *testing.T) {
	p := testPeer(t, func(req protocol.ProviderRequest) protocol.ProviderResponse {
		return textAnswer("effort=" + req.ReasoningEffort + " tier=" + req.ServiceTier + ".")
	})
	setConfig(t, `{"roles":{"default":["local/a:low","local/b:high"]},"providers":{"local":{"settings":{"serviceTier":"flex"},"models":{
		"a":{"reasoning":{"format":"reasoning-effort","efforts":["low"]}},
		"b":{"reasoning":{"format":"reasoning-effort","efforts":["high"]}}
	}}},"agents":{"agent":{"serviceTier":"default"}}}`)
	first := p.newSession(`[]`)
	second := p.newSession(`[]`)
	if got := commandTurn(p, first, "/fast"); !strings.Contains(got, "service tier: default") || strings.Contains(got, "config_option_update") {
		t.Fatal(got)
	}
	for _, tc := range [][2]string{{"flex", "flex"}, {"default", "default"}, {"off", "none"}, {"on", "priority"}} {
		got := commandTurn(p, first, "/fast "+tc[0])
		if !strings.Contains(got, "config_option_update") || !strings.Contains(got, `"currentValue":"`+tc[1]+`"`) || !strings.Contains(got, `"currentValue":"low"`) || strings.Contains(got, `"id":"source"`) {
			t.Fatal(got)
		}
	}
	p.send(`{"jsonrpc":"2.0","id":2,"method":"session/list"}`)
	p.read(`"sessions":[]`)
	if got := commandTurn(p, first, "check"); !strings.Contains(got, "effort=low tier=priority.") {
		t.Fatal(got)
	}
	if got := commandTurn(p, second, "check"); !strings.Contains(got, "effort=low tier=default.") {
		t.Fatal(got)
	}
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":3,"method":"session/set_config_option","params":{"sessionId":%q,"configId":"service_tier","value":"none"}}`, first))
	p.read(`"config_option_update"`)
	r := p.read(`"currentValue":"none"`)
	if !strings.Contains(string(r.Result), `"currentValue":"low"`) || !strings.Contains(string(r.Result), `"currentValue":"local/a"`) {
		t.Fatal(string(r.Result))
	}
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":4,"method":"session/set_config_option","params":{"sessionId":%q,"configId":"model","value":"local/b"}}`, first))
	p.read(`"config_option_update"`)
	p.read(`"sessionUpdate":"usage_update"`)
	p.read(`"currentValue":"high"`)
	if got := commandTurn(p, first, "check again"); !strings.Contains(got, "effort=high tier=.") {
		t.Fatal(got)
	}
	p.ask(first, `{"type":"text","text":"/fast missing"}`)
	p.read(`"code":-32602`)
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":5,"method":"session/set_config_option","params":{"sessionId":%q,"configId":"source","value":"old"}}`, first))
	p.read(`"code":-32602`)
	if got := commandTurn(p, first, "/fast status"); !strings.Contains(got, "Fast: off (service tier: none)") || !strings.Contains(got, "Model: local/b") {
		t.Fatal(got)
	}
}

func TestOnDemandDebugCommand(t *testing.T) {
	p := testPeer(t, func(req protocol.ProviderRequest) protocol.ProviderResponse {
		if slices.ContainsFunc(req.Tools, func(s protocol.ToolSpec) bool { return s.Name == "debug_start" }) {
			return textAnswer("adapter-enabled")
		}
		return textAnswer("adapter-hidden")
	})
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	setConfig(t, fmt.Sprintf(`{"model":"local/m","providers":{"local":{"models":{"m":{}}}},"features":{"dap":"on-demand"},"trustedWorkspaces":[%q],"dap":{"discover":false,"adapters":[{"id":"test-local","command":%q,"launch":{"mode":"exec"}}]}}`, p.cwd, exe))
	id := p.newSession(`[]`)
	for _, tc := range [][2]string{{"/debug status", "test-local: available"}, {"check", "adapter-hidden"}, {"/debug on", "Debug: on"}, {"check", "adapter-enabled"}, {"/debug off", "Debug: off"}, {"check", "adapter-hidden"}} {
		if got := commandTurn(p, id, tc[0]); !strings.Contains(got, tc[1]) {
			t.Fatalf("%s want %s, got %s", tc[0], tc[1], got)
		}
	}
	t.Setenv("LCX_ACP_DEFAULT_MODE", config.PolicyWorkspace)
	restricted := p.newSession(`[]`)
	p.ask(restricted, `{"type":"text","text":"/debug on"}`)
	p.read(`"code":-32602`)
}

func TestReviewUsesProtectedReadOnlyDiff(t *testing.T) {
	p := testPeer(t, func(req protocol.ProviderRequest) protocol.ProviderResponse {
		if req.ServiceTier != "priority" {
			t.Errorf("review lost session service tier: %q", req.ServiceTier)
		}
		if len(req.Tools) == 0 {
			t.Error("no inspection tools")
		}
		for _, s := range req.Tools {
			if !slices.Contains([]string{"read_file", "search_text", "find_files", "list_dir"}, s.Name) {
				t.Errorf("unsafe tool: %s", s.Name)
			}
		}
		data, _ := json.Marshal(req.Messages)
		for _, want := range []string{"+staged-change", "+unstaged-change", "extra.txt", "severity order"} {
			if !strings.Contains(string(data), want) {
				t.Errorf("missing %q", want)
			}
		}
		return textAnswer("Findings: none. Coverage: diff only.")
	})
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = p.cwd
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git: %s %v", b, err)
		}
	}
	write := func(path, content string) {
		if err := os.WriteFile(filepath.Join(p.cwd, path), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	write("a.txt", "initial\n")
	git("add", "a.txt")
	git("-c", "user.name=Test", "-c", "user.email=t@example.test", "-c", "commit.gpgsign=false", "commit", "-qm", "fixture")
	write("a.txt", "staged-change\n")
	git("add", "a.txt")
	write("a.txt", "unstaged-change\n")
	write("extra.txt", "untracked\n")
	id := p.newSession(`[{"name":"blocked","command":"never-launch"}]`)
	commandTurn(p, id, "/fast on")
	if got := commandTurn(p, id, "/review"); !strings.Contains(got, "Findings: none.") {
		t.Fatal(got)
	}
	if raw, err := os.ReadFile(filepath.Join(p.cwd, "a.txt")); err != nil || string(raw) != "unstaged-change\n" {
		t.Fatal("review mutated the worktree")
	}
}

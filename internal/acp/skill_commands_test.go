package acp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

func writeCommandSkill(t *testing.T, root, id, description string) {
	t.Helper()
	dir := filepath.Join(root, id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	text := fmt.Sprintf("---\nname: Display name\ndescription: %q\n---\nPRIVATE-BODY", description)
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func readCommandMenu(p *peer, id string, skills ...string) map[string]string {
	p.t.Helper()
	f := p.read(`"available_commands_update"`)
	var msg struct {
		SessionID string
		Update    struct {
			AvailableCommands []struct {
				Name, Description string
				Input             struct{ Hint string }
			}
		}
	}
	if f.Method != "session/update" || json.Unmarshal(f.Params, &msg) != nil || msg.SessionID != id || strings.Contains(string(f.Params), "PRIVATE") {
		p.t.Fatal("invalid or sensitive command update")
	}
	builtins := []string{"fast", "debug", "review", "compact", "space"}
	want := append(builtins, skills...)
	if len(msg.Update.AvailableCommands) != len(want) {
		p.t.Fatalf("want %v, got %s", want, f.Params)
	}
	descriptions := map[string]string{}
	for i, cmd := range msg.Update.AvailableCommands {
		if cmd.Name != want[i] || cmd.Description == "" || (i >= len(builtins) && cmd.Input.Hint != "[instructions]") {
			p.t.Fatalf("unexpected command %d: %+v", i, cmd)
		}
		descriptions[cmd.Name] = cmd.Description
	}
	return descriptions
}

func TestSkillMenuTracksTrustAcrossPromptsAndRebinds(t *testing.T) {
	p := testPeer(t, func(req protocol.ProviderRequest) protocol.ProviderResponse {
		for i := len(req.Messages) - 1; i >= 0; i-- {
			if msg := req.Messages[i]; msg.Role == "user" {
				return textAnswer("received: " + msg.Content)
			}
		}
		return textAnswer("no user input")
	})
	dir, err := config.GlobalDir()
	if err != nil {
		t.Fatal(err)
	}
	global := filepath.Join(dir, "skills")
	project := filepath.Join(p.cwd, ".agents", "skills")
	writeCommandSkill(t, global, "lcx-demo", "Global\n\tchoice\u202e")
	writeCommandSkill(t, filepath.Join(os.Getenv("HOME"), ".agents", "skills"), "lcx-demo", "PRIVATE-shadowed")
	writeCommandSkill(t, project, "lcx-demo", "Project choice")
	writeCommandSkill(t, project, "lcx-project", "Project only")
	writeCommandSkill(t, filepath.Join(os.Getenv("HOME"), ".claude", "skills"), "lcx-optional", "Explicit root")
	writeCommandSkill(t, filepath.Join(p.cwd, ".claude", "skills"), "lcx-ignored", "PRIVATE-workspace")
	writeCommandSkill(t, global, "lcx-disabled", "PRIVATE-disabled")
	writeCommandSkill(t, global, "invalid name", "PRIVATE-invalid")
	writeCommandSkill(t, global, "lcx-private", strings.Repeat("x", 148)+" API_KEY=PRIVATE")
	writeCommandSkill(t, global, "lcx-long", strings.Repeat("文", 200))
	writeCommandSkill(t, global, "tmp", "Root directory collision")
	for _, id := range []string{"fast", "debug", "review", "compact", "space"} {
		writeCommandSkill(t, global, id, "PRIVATE-builtin")
	}
	if err := os.WriteFile(filepath.Join(dir, "skills-state.json"), []byte(`{"skills":{"lcx-disabled":{"enabled":false}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"session/new","params":{"cwd":%q,"mcpServers":[]}}`, p.cwd))
	var session struct{ SessionID string }
	if json.Unmarshal(p.read(`"id":1`).Result, &session) != nil || session.SessionID == "" {
		t.Fatal("missing draft ID")
	}
	id := session.SessionID
	untrusted := []string{"lcx-demo", "lcx-long", "lcx-private", "tmp"}
	desc := readCommandMenu(p, id, untrusted...)
	if desc["lcx-demo"] != "Global choice" || len(desc["lcx-long"]) > 165 || !strings.HasSuffix(desc["lcx-long"], "…") {
		t.Fatalf("unsafe or shadowed descriptions: %v", desc)
	}
	if got := commandTurn(p, id, "/fast"); !strings.Contains(got, "Fast: ") || strings.Contains(got, "available_commands_update") {
		t.Fatalf("shadowed built-in or duplicate menu: %s", got)
	}
	if _, err := os.Stat(filepath.Join(p.cwd, ".lumencortex")); !os.IsNotExist(err) {
		t.Fatal("command discovery created workspace state")
	}
	setConfig(t, fmt.Sprintf(`{"model":"local/m","providers":{"local":{"models":{"m":{}}}},"trustedWorkspaces":[%q],"skills":{"roots":["~/.claude/skills"],"disabled":["lcx-long"]}}`, p.cwd))
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"session/set_mode","params":{"sessionId":%q,"modeId":"read-only"}}`, id))
	p.read("current_mode_update")
	p.read("config_option_update")
	if got := readCommandMenu(p, id, "lcx-demo", "lcx-optional", "lcx-private", "lcx-project", "tmp"); got["lcx-demo"] != "Project choice" {
		t.Fatal("trusted project did not shadow global")
	}
	p.read(`"id":2`)
	setConfig(t, `{"model":"local/m","providers":{"local":{"models":{"m":{}}}}}`)
	p.ask(id, `{"type":"text","text":"/lcx-project inspect"}`)
	readCommandMenu(p, id, untrusted...)
	if got := p.finish("end_turn"); !strings.Contains(got, "received: /lcx-project inspect") || strings.Contains(got, "available_commands_update") {
		t.Fatalf("revoked project command expanded or notified twice: %s", got)
	}
	prompts := []string{"/lcx-disabled run", "/unknown arg", "/lcx-demo/folder read", "later /lcx-demo"}
	if _, err := os.Lstat("/tmp"); err == nil {
		prompts = append(prompts, "/tmp inspect")
	}
	for _, text := range prompts {
		if got := commandTurn(p, id, text); !strings.Contains(got, "received: "+text) || strings.Contains(got, "available_commands_update") {
			t.Fatalf("changed plain input or resent unchanged menu: %s", got)
		}
	}
	for _, method := range []string{"session/load", "session/resume"} {
		p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":3,"method":%q,"params":{"sessionId":%q,"cwd":%q,"mcpServers":[]}}`, method, id, p.cwd))
		for {
			f := p.read(`"jsonrpc":"2.0"`)
			if method == "session/load" && f.Method == "session/update" && !strings.Contains(string(f.Params), "available_commands_update") {
				continue
			}
			if string(f.ID) != "3" || len(f.Error) != 0 {
				t.Fatalf("expected %s response before commands", method)
			}
			break
		}
		readCommandMenu(p, id, untrusted...)
	}
}

func TestSkillCommandsHonorWorkspaceToolPolicy(t *testing.T) {
	p := testPeer(t, func(req protocol.ProviderRequest) protocol.ProviderResponse {
		if slices.ContainsFunc(req.Tools, func(tool protocol.ToolSpec) bool { return tool.Name == "read_skill" }) {
			t.Error("read_skill reached model despite denial")
		}
		for i := len(req.Messages) - 1; i >= 0; i-- {
			if msg := req.Messages[i]; msg.Role == "user" {
				return textAnswer("received: " + msg.Content)
			}
		}
		return textAnswer("no user input")
	})
	writeCommandSkill(t, filepath.Join(os.Getenv("HOME"), ".agents", "skills"), "lcx-off", "Not available")
	path := filepath.Join(p.cwd, lcx.ToolPolicyLegacyPath)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"disabled":["read_skill"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"session/new","params":{"cwd":%q,"mcpServers":[]}}`, p.cwd))
	var draft struct{ SessionID string }
	if json.Unmarshal(p.read(`"id":1`).Result, &draft) != nil || draft.SessionID == "" {
		t.Fatal("missing draft ID")
	}
	id := draft.SessionID
	readCommandMenu(p, id)
	if _, err := os.Stat(filepath.Join(os.Getenv("XDG_STATE_HOME"), "lumencortex", "workspaces")); !os.IsNotExist(err) {
		t.Fatal("policy preview created workspace state")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	p.ask(id, `{"type":"text","text":"/fast"}`)
	readCommandMenu(p, id, "lcx-off")
	p.finish("end_turn")
	e, err := lcx.Open(lcx.Options{Workspace: p.cwd, DeferScheduler: true})
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.UpdateToolPolicy(t.Context(), 0, []string{"read_skill"})
	if closeErr := e.Close(); err != nil || closeErr != nil {
		t.Fatalf("write Core policy: %v, close: %v", err, closeErr)
	}
	p.ask(id, `{"type":"text","text":"/lcx-off task"}`)
	readCommandMenu(p, id)
	if got := p.finish("end_turn"); !strings.Contains(got, "received: /lcx-off task") {
		t.Fatalf("disabled command expanded: %s", got)
	}
}

func TestSkillPromptKeepsInstructionsAttachmentsAndTitle(t *testing.T) {
	p := testPeer(t, func(req protocol.ProviderRequest) protocol.ProviderResponse {
		if !slices.ContainsFunc(req.Tools, func(tool protocol.ToolSpec) bool { return tool.Name == "read_skill" }) {
			t.Error("read_skill not offered")
		}
		for i := len(req.Messages) - 1; i >= 0; i-- {
			msg := req.Messages[i]
			if msg.Role != "user" {
				continue
			}
			if !strings.Contains(msg.Content, "read_skill") || !strings.Contains(msg.Content, `"id":"lcx-vision"`) || strings.Contains(msg.Content, "PRIVATE-BODY") {
				t.Errorf("skill must be requested through read_skill: %q", msg.Content)
			}
			if len(msg.Images) == 1 && msg.Images[0].Data == pngData && strings.HasSuffix(msg.Content, "inspect this\n\n  extra\n  detail") {
				return textAnswer("image and instructions")
			}
			return textAnswer("skill only")
		}
		return textAnswer("no user input")
	})
	setConfig(t, visionConfig)
	id := p.newSession(`[]`)
	writeCommandSkill(t, filepath.Join(os.Getenv("HOME"), ".agents", "skills"), "lcx-vision", "Inspect screenshots")
	p.ask(id, `{"type":"image","mimeType":"image/png","data":"`+pngData+`"},{"type":"text","text":"/lcx-vision inspect this"},{"type":"text","text":"  extra\n  detail"}`)
	readCommandMenu(p, id, "lcx-vision")
	if got := p.finish("end_turn"); !strings.Contains(got, "image and instructions") || !strings.Contains(got, `"title":"/lcx-vision inspect this"`) {
		t.Fatalf("lost attachment, task or friendly title: %s", got)
	}
	if got := commandTurn(p, id, "/lcx-vision"); !strings.Contains(got, "skill only") || strings.Contains(got, "available_commands_update") {
		t.Fatalf("skill-only follow-up: %s", got)
	}
}

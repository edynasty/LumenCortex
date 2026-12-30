//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/internal/daemon"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestBotCLIArgumentsAndFailClosed(t *testing.T) {
	digest := strings.Repeat("ab", 32)
	for _, tc := range []struct{ args, method string }{
		{"create --name Muse muse", hostapi.MethodBotCreate},
		{"status muse", hostapi.MethodBotGet},
		{"enable muse", hostapi.MethodBotSetEnabled},
		{"disable muse", hostapi.MethodBotSetEnabled},
		{"ask --profile test muse --binding bind-1 --command-namespace ns --command-id op-1 hi there", hostapi.MethodBotTurnStart},
		{"turn muse turn-1", hostapi.MethodBotTurnGet},
		{"cancel muse turn-1", hostapi.MethodBotTurnCancel},
		{"memory get muse", hostapi.MethodBotMemoryGet},
		{"memory update muse --file notes --expect-digest digest", hostapi.MethodBotMemoryUpdate},
		{"soul get muse", hostapi.MethodBotSoulGet},
		{"soul update muse --file style --expect-digest " + digest, hostapi.MethodBotSoulUpdate},
		{"skill list muse", hostapi.MethodBotSkillList},
		{"skill get muse review.v1", hostapi.MethodBotSkillGet},
		{"skill put --profile test muse review.v1 --file guide --create", hostapi.MethodBotSkillPut},
		{"skill put muse review.v1 --file guide --expect-digest " + digest, hostapi.MethodBotSkillPut},
		{"skill delete muse review.v1 --expect-digest " + digest, hostapi.MethodBotSkillDelete},
		{"binding list muse", hostapi.MethodBotBindingList},
		{"binding add --workspace ws muse", hostapi.MethodBotBindingPut},
		{"binding revoke muse bind-1", hostapi.MethodBotBindingRevoke},
	} {
		b, err := parseBotCommand(strings.Fields(tc.args))
		if err != nil || b.method.Name != tc.method || b.botID != "muse" || (b.method.Kind == hostapi.KindCommand) != (b.commandID != "") {
			t.Fatalf("%s: wrong target or command identity: %v", tc.args, err)
		}
		switch tc.method {
		case hostapi.MethodBotTurnStart:
			if b.input != "hi there" || b.bindingID != "bind-1" || b.commandID != "op-1" || b.commandNamespace != "ns" {
				t.Fatal("ask lost input, binding or explicit command identity")
			}
		case hostapi.MethodBotSetEnabled:
			if b.enabled != strings.HasPrefix(tc.args, "enable") {
				t.Fatal("enable and disable must remain distinct")
			}
		case hostapi.MethodBotBindingPut:
			if b.workspaceID != "ws" {
				t.Fatal("binding lost managed workspace ID")
			}
		}
	}
	for _, args := range []string{
		"", "list muse", "list --command-id id", "create --command-id= muse", "ask muse", "ask muse --binding= hello",
		"ask muse --command-id op-1 hi", "ask muse --command-namespace ns hi", "enable muse --command-namespace=/tmp --command-id op-1",
		"turn muse", "cancel muse", "memory update muse --file notes", "memory update --expect-digest digest muse",
		"memory update muse --content secret", "binding add muse", "binding add muse --workspace /tmp/path", "binding revoke muse",
		"soul get muse --file secret", "soul update muse --file secret", "soul update muse --expect-digest " + digest,
		"soul update muse --file secret --create", "soul update muse --file secret --expect-digest sha256:" + digest,
		"skill list muse extra", "skill get muse", "skill get muse ../secret", "skill get muse review --command-id id",
		"skill put muse review --file secret", "skill put muse review --create", "skill put muse review --file secret --expect-digest=",
		"skill put muse review --file secret --create --expect-digest " + digest,
		"skill put muse review --file secret --create --command-id op-1", "skill put muse review --file secret --create --expect-digest=",
		"skill delete muse review", "skill delete muse review --create", "skill delete muse review --expect-digest " + strings.ToUpper(digest),
		"skill delete muse review --file secret --expect-digest " + digest,
	} {
		if _, err := parseBotCommand(strings.Fields(args)); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("accepted invalid args or exposed their content: %s", args)
		}
	}
	t.Setenv("LCX_DAEMON_TOKEN", "")
	if err := runBotCommand(t.Context(), []string{"ask", "muse", "secret"}, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "LCX_DAEMON_TOKEN") || strings.Contains(err.Error(), "secret") {
		t.Fatal("missing token must stop before any fallback or disclosure")
	}
}

func TestBotCLIMemoryFileIsExactAndBounded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private-memory")
	for _, content := range []string{"Preference: concise replies\n", "", "\xff", strings.Repeat("x", hostapi.MaxBotMemoryBytes+1)} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := readBotDocumentFile(path, hostapi.MaxBotMemoryBytes)
		if content == "\xff" || len(content) > hostapi.MaxBotMemoryBytes {
			if err == nil || got != "" || strings.Contains(err.Error(), path) {
				t.Fatal("invalid document was converted, truncated or exposed")
			}
		} else if err != nil || got != content {
			t.Fatal("memory clear or trailing newline did not survive the CLI")
		}
	}
}

func TestBotCLIDocumentErrorsArePrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private-path")
	if _, err := readBotDocumentFile(path, hostapi.MaxBotSkillBytes); err == nil || strings.Contains(err.Error(), "private-") {
		t.Fatal("missing file was accepted or its path exposed")
	}
	full := "private-body" + strings.Repeat("x", hostapi.MaxBotSkillBytes-len("private-body"))
	for _, body := range []string{full, full + "x", "private-body\xff"} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := readBotDocumentFile(path, hostapi.MaxBotSkillBytes)
		if body == full {
			if err != nil || got != body {
				t.Fatal("skill at the byte limit was rejected or truncated")
			}
		} else if err == nil || got != "" || strings.Contains(err.Error(), "private-") {
			t.Fatal("invalid skill was accepted or exposed")
		}
	}
}

type cliBotProvider struct{ release chan struct{} }

func (*cliBotProvider) Model() string { return "local" }
func (p *cliBotProvider) Complete(ctx context.Context, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	select {
	case <-ctx.Done():
		return protocol.ProviderResponse{}, ctx.Err()
	case <-p.release:
		return protocol.ProviderResponse{Message: protocol.Message{Content: "still here"}, FinishReason: "stop"}, nil
	}
}

func newBotCLIDaemon(t *testing.T) (*daemon.Daemon, *cliBotProvider, func([]string) string) {
	t.Helper()
	base, err := os.MkdirTemp("/tmp", "lc-bot-cli-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	t.Setenv("HOME", base)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(base, "run"))
	for _, key := range []string{"LCX_MODEL", "LCX_ENDPOINT", "LCX_BASE_URL", "LCX_API_KEY", "LCX_REASONING_FORMAT"} {
		t.Setenv(key, "")
		os.Unsetenv(key)
	}
	dir := filepath.Join(base, "config", "lumencortex")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	doc := `{"model":"local/m","providers":{"local":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"m":{"modelID":"m"}}}}}`
	if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(doc), 0600); err != nil {
		t.Fatal(err)
	}
	p := &cliBotProvider{release: make(chan struct{})}
	d, err := daemon.Start(daemon.Config{Profile: "bot-cli", ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) { return p, nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := d.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	})
	register := func(grants []string) string {
		t.Helper()
		client, token, err := d.Clients().Register(daemon.RegisterOptions{PrincipalName: "bot-fixture", Grants: grants, WorkspaceScopes: []string{"*"}})
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("LCX_DAEMON_TOKEN", token)
		return client.ClientID
	}
	return d, p, register
}

func TestBotCLIDocumentsRoundTrip(t *testing.T) {
	_, _, register := newBotCLIDaemon(t)
	register([]string{hostapi.CapBotManage, hostapi.CapBotMemoryRead, hostapi.CapBotMemoryWrite})
	path := filepath.Join(t.TempDir(), "private-path")
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var out, refs bytes.Buffer
	call := func(args ...string) error {
		t.Helper()
		out.Reset()
		refs.Reset()
		err := runBotCommand(t.Context(), append(args, "--profile", "bot-cli"), &out, &refs)
		if err != nil {
			message := err.Error() + refs.String()
			if out.Len() != 0 || strings.Contains(message, "private-") || strings.Contains(message, os.Getenv("LCX_DAEMON_TOKEN")) {
				t.Fatal("failed command exposed private data")
			}
		}
		return err
	}
	read := func(result any, args ...string) {
		t.Helper()
		if err := call(args...); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(out.Bytes(), result); err != nil {
			t.Fatal(err)
		}
	}
	if err := call("create", "muse"); err != nil {
		t.Fatal(err)
	}
	var before, after hostapi.BotMemoryView
	read(&before, "soul", "get", "muse")
	write(strings.Repeat("x", hostapi.MaxBotMemoryBytes+1))
	if err := call("soul", "update", "muse", "--file", path, "--expect-digest", before.Digest); err == nil || !strings.Contains(err.Error(), "8 KiB") {
		t.Fatal("oversize soul was not refused locally")
	}
	const soul = "# Muse\nBe brief and kind.\n"
	write(soul)
	var saved hostapi.BotMemoryUpdateResult
	read(&saved, "soul", "update", "muse", "--file", path, "--expect-digest", before.Digest)
	read(&after, "soul", "get", "muse")
	if after.Content != soul || after.Digest != saved.Digest || after.Revision != before.Revision+1 || saved.Revision != after.Revision {
		t.Fatal("soul content or revision did not round-trip")
	}
	write("private-body")
	if err := call("soul", "update", "muse", "--file", path, "--expect-digest", before.Digest); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatal("stale soul update was not rejected")
	}
	const name = "review.v1"
	put := []string{"skill", "put", "muse", name, "--file", path, "--create"}
	var created, replay, changed, deleted hostapi.BotSkillResult
	read(&created, put...)
	ref := strings.Fields(refs.String())
	if len(ref) != 4 || strings.Contains(out.String(), "private-body") {
		t.Fatal("skill create lost its identity or exposed the document in its receipt")
	}
	read(&replay, append(put, ref...)...)
	if replay != created || refs.Len() != 0 {
		t.Fatal("retry did not reuse the skill command identity")
	}
	revised := "# Revised guide\n" + strings.Repeat("Keep examples short.\n", 500)
	write(revised)
	if err := call(append(put, ref...)...); hostapi.CodeOf(err) != hostapi.CodeIdempotencyConflict {
		t.Fatal("a retry accepted different skill content")
	}
	read(&changed, "skill", "put", "muse", name, "--file", path, "--expect-digest", created.Digest)
	if err := call("skill", "delete", "muse", name, "--expect-digest", created.Digest); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatal("stale delete was not rejected")
	}
	var list hostapi.BotSkillListView
	read(&list, "skill", "list", "muse")
	if len(list.Skills) != 1 || list.Skills[0].Name != name || list.Skills[0].Digest != changed.Digest {
		t.Fatal("skill inventory did not reflect the replacement")
	}
	var skill hostapi.BotSkillView
	read(&skill, "skill", "get", "muse", name)
	if skill.Name != name || skill.Digest != changed.Digest || skill.Content != revised {
		t.Fatal("skill content or digest did not round-trip")
	}
	read(&deleted, "skill", "delete", "muse", name, "--expect-digest", skill.Digest)
	read(&list, "skill", "list", "muse")
	if deleted != changed || len(list.Skills) != 0 {
		t.Fatal("skill delete did not remove the selected version")
	}
}

func TestBotCLIUsesVerifiedDaemonAndDurableIdentity(t *testing.T) {
	d, p, register := newBotCLIDaemon(t)
	var out, refs bytes.Buffer
	call := func(action string, args ...string) error {
		out.Reset()
		refs.Reset()
		return runBotCommand(t.Context(), append([]string{action, "--profile", "bot-cli"}, args...), &out, &refs)
	}
	register(parseGrantsFlag("all"))
	if err := call("list"); hostapi.CodeOf(err) != hostapi.CodePermissionDenied || out.Len() != 0 {
		t.Fatalf("legacy all authorized bot inspection: %v", err)
	}
	register([]string{hostapi.CapBotInspect, hostapi.CapBotManage})
	var createRef []string
	for i := range 2 {
		if err := call("create", append(createRef, "--name", "Study partner", "muse")...); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			createRef = strings.Fields(refs.String())
			if len(createRef) != 4 {
				t.Fatal("missing command identity")
			}
		}
		var got hostapi.BotView
		if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.BotID != "muse" || got.Enabled || got.DisplayName != "Study partner" || got.Revision != 1 {
			t.Fatalf("unexpected create or replay: %+v (%v)", got, err)
		}
	}
	if err := call("create", append(createRef, "another")...); hostapi.CodeOf(err) != hostapi.CodeIdempotencyConflict || out.Len() != 0 {
		t.Fatalf("changed intent reused a command identity: %v", err)
	}
	if err := call("list"); err != nil {
		t.Fatal(err)
	}
	var list hostapi.BotListView
	if err := json.Unmarshal(out.Bytes(), &list); err != nil || len(list.Bots) != 1 || list.Bots[0].BotID != "muse" {
		t.Fatalf("unexpected bot inventory: %+v (%v)", list, err)
	}
	if err := call("ask", "muse", "private-input"); hostapi.CodeOf(err) != hostapi.CodePermissionDenied || strings.Contains(err.Error(), "private-input") || out.Len() != 0 {
		t.Fatalf("management granted interaction or exposed input: %v", err)
	}
	owner := register([]string{hostapi.CapBotManage, hostapi.CapBotInteract, hostapi.CapBotMemoryRead})
	if err := call("enable", "muse"); err != nil {
		t.Fatal(err)
	}
	if err := call("ask", "muse", "hello"); err != nil {
		t.Fatal(err)
	}
	var first hostapi.BotTurnResult
	askRef := strings.Fields(refs.String())
	if err := json.Unmarshal(out.Bytes(), &first); err != nil || first.State != "admitted" || first.TurnID == "" || len(askRef) != 4 {
		t.Fatalf("unexpected admission: %+v (%v)", first, err)
	}
	// The CLI transport has already closed. The daemon still owns the Run.
	close(p.release)
	deadline := time.After(5 * time.Second)
	for {
		if err := call("turn", "muse", first.TurnID); err != nil {
			t.Fatal(err)
		}
		var v hostapi.BotTurnView
		if err := json.Unmarshal(out.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		if v.State != "running" {
			if v.State != "completed" || v.Text != "still here" || v.TurnID != first.TurnID {
				t.Fatalf("disconnected CLI lost native turn: %+v", v)
			}
			break
		}
		select {
		case <-deadline:
			t.Fatal("native turn did not settle")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if _, err := d.GlobalReceipts().RotateNamespace(t.Context(), owner); err != nil {
		t.Fatal(err)
	}
	if err := call("ask", append(askRef, "muse", "hello")...); err != nil {
		t.Fatal(err)
	}
	var replay hostapi.BotTurnResult
	if err := json.Unmarshal(out.Bytes(), &replay); err != nil || replay != first {
		t.Fatalf("fresh handshake repeated the turn: %+v (%v)", replay, err)
	}
	if err := call("disable", "muse"); err != nil {
		t.Fatal(err)
	}
}

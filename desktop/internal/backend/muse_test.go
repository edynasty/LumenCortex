package backend

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestMuseGlobalAccessAndReceipts(t *testing.T) {
	f := newDaemonFixture(t)
	ctx := t.Context()
	a, err := f.r.MuseAccess(ctx)
	if err != nil || a.ClientID == "" || len(a.Missing["BotList"]) == 0 || len(a.Missing["DispatchStart"]) == 0 {
		t.Fatalf("implicit authority: %+v %v", a, err)
	}
	call := func(gen, op, id, body string) MuseResponse {
		t.Helper()
		r, err := f.r.MuseCall(ctx, MuseRequest{Generation: gen, Operation: op, CommandID: id, Body: json.RawMessage(body)})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := call(a.Generation, "BotList", "", "{}"); r.Code != "PERMISSION_DENIED" || r.Data != nil {
		t.Fatal("private list before grant", r.Code)
	}
	grant := func(caps ...string) {
		t.Helper()
		args := append([]string{"daemon", "client", "grants"}, f.flags...)
		args = append(args, "--grants", strings.Join(append(desktopDaemonGrants(), caps...), ","), a.ClientID)
		if err := exec.CommandContext(ctx, os.Getenv(DaemonBinaryEnv), args...).Run(); err != nil {
			t.Fatal(err)
		}
	}
	grant(hostapi.CapBotInspect, hostapi.CapBotManage)
	b, err := f.r.MuseAccess(ctx)
	if err != nil || a.Generation == b.Generation || len(b.Missing["BotList"]) != 0 || len(b.Missing["DispatchStart"]) == 0 {
		t.Fatal("stale capabilities", err)
	}
	if r := call(a.Generation, "BotCreate", "stale", `{"botId":"other","displayName":"Other"}`); r.Code != "CONNECTION_CHANGED" {
		t.Fatal("stale generation", r.Code)
	}
	const create = `{"botId":"global","displayName":"Global"}`
	for range 2 {
		r := call(b.Generation, "BotCreate", "create", create)
		var bot hostapi.BotView
		if r.Code != "" || json.Unmarshal(r.Data, &bot) != nil || bot.BotID != "global" || bot.Enabled {
			t.Fatalf("durable creation: %s %s", r.Code, r.Data)
		}
	}
	id, _ := json.Marshal(museIdentity{Namespace: b.Namespace, ID: "create"})
	var settled museSettlement
	if r := call(b.Generation, "Receipt", "", string(id)); r.Code != "" || json.Unmarshal(r.Data, &settled) != nil || settled.Outcome != "succeeded" {
		t.Fatalf("unconfirmed receipt %s: %+v", r.Code, settled)
	}
	if r := call(b.Generation, "BotCreate", "create", `{"botId":"other","displayName":"Other"}`); r.Code != string(hostapi.CodeIdempotencyConflict) {
		t.Fatal("identity changed intent", r.Code)
	}
	if r := call(b.Generation, "DaemonShutdown", "", "{}"); r.Code != "INVALID_ARGUMENT" {
		t.Fatal("arbitrary method accepted", r.Code)
	}
	if r := call(b.Generation, "BotList", "", `{"workspaceId":"x"}`); r.Code != string(hostapi.CodeInvalidArgument) {
		t.Fatal("attachment injected", r.Code)
	}
	if len(b.Missing["BotChatSend"]) == 0 || len(b.Missing["BotSoulGet"]) == 0 || len(b.Missing["NotificationChannelTest"]) == 0 {
		t.Fatal("implicit private capabilities")
	}
	grant(hostapi.CapBotInspect, hostapi.CapBotManage, hostapi.CapBotMemoryRead, hostapi.CapBotMemoryWrite, hostapi.CapBotInteract, hostapi.CapNotificationRead)
	current, err := f.r.MuseAccess(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"BotSkillList", "BotSoulGet", "BotChatHistory", "NotificationList"} {
		if len(current.Missing[op]) != 0 {
			t.Fatalf("missing %s", op)
		}
	}
	for _, body := range []string{`{"botId":"global","name":"item","content":"abc"}`, `{"botId":"global","name":"item","content":null,"expectedDigest":""}`} {
		if r := call(current.Generation, "BotSkillPut", "invalid", body); r.Code != "INVALID_ARGUMENT" {
			t.Fatal("implicit CAS", r.Code)
		}
	}
	if r := call(current.Generation, "BotSkillPut", "new-skill", `{"botId":"global","name":"item","content":"Summarize files","expectedDigest":""}`); r.Code != "" {
		t.Fatal("create skill", r.Code)
	}
	var skill hostapi.BotSkillView
	if r := call(current.Generation, "BotSkillGet", "", `{"botId":"global","name":"item"}`); r.Code != "" || json.Unmarshal(r.Data, &skill) != nil || skill.Content != "Summarize files" || skill.Digest == "" {
		t.Fatal("read private skill", r.Code)
	}
	grant()
	if r := call(b.Generation, "BotList", "", "{}"); r.Code != "CONNECTION_CHANGED" || r.Data != nil {
		t.Fatal("revoked client received private state", r.Code)
	}
}

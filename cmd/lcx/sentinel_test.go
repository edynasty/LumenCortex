package main

import (
	"bytes"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestSentinelCLIRequiresReviewedContractAndSafeChannel(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	for _, args := range [][]string{
		{"card", "answer", "c", "--revision", "1", "--choice", "confirm"},
		{"card", "answer", "c", "--revision", "1", "--expect-digest", digest, "--choice", "cancel"},
		{"card", "cancel", "c", "--revision", "1", "--expect-digest", digest, "--choice", "confirm"},
		{"card", "decision", "c", "--command-id", "unexpected"},
		{"routine", "approve", "r", "--revision", "1", "--expect-digest", digest, "--enable"},
		{"routine", "enable", "r", "--expect-digest", digest},
		{"routine", "revoke", "r", "--revision", "2", "--expect-digest", "wrong"},
		{"routine", "proposal", "r", "--after", "15"},
		{"routine", "history", "r", "--limit", "101"},
		{"routine", "history", "r", "--after", "-1"},
		{"notification", "retry", "d", "--revision", "0"},
		{"notification", "channel", "test", "ch", "--revision", "1", "--command-id", "op"},
		{"notification", "channel", "put", "ch", "--kind", "system"},
		{"notification", "channel", "put", "ch", "--kind", "webhook", "--revision", "0", "--endpoint", "https://private.example/notify?token=secret-value", "--secret-env", "LCX_NOTIFY_ALERTS"},
		{"notification", "channel", "put", "ch", "--kind", "webhook", "--revision", "0", "--endpoint", "https://private.example/notify", "--secret-env", "secret-value"},
		{"notification", "channel", "put", "ch", "--kind", "system", "--revision", "0", "--secret", "secret-value"},
	} {
		var out, refs bytes.Buffer
		err := runSentinelCommand(t.Context(), append(args, "--bot", "muse"), &out, &refs)
		if err == nil || !strings.HasPrefix(err.Error(), "usage:") || strings.Contains(err.Error(), "secret-value") || strings.Contains(err.Error(), "private.example") || out.Len() != 0 || refs.Len() != 0 {
			t.Errorf("%s %s: unsafe input reached daemon or leaked into output", args[0], args[1])
		}
	}
	answer, err := parseSentinelCommand([]string{"card", "answer", "--bot", "muse", "c", "--revision", "7", "--choice", "confirm", "--expect-digest", digest, "--command-id", "chosen", "--command-namespace", "issued"})
	if err != nil || answer.id != "c" || answer.choice != "confirm" || answer.revision != 7 || answer.digest != digest || answer.commandID != "chosen" || answer.commandNamespace != "issued" {
		t.Fatalf("lost original decision or command identity: %v", err)
	}
	history, err := parseSentinelCommand([]string{"routine", "history", "r", "--bot", "muse", "--after", "102", "--limit", "15"})
	if err != nil || history.afterFence != 102 || history.limit != 15 || history.commandID != "" {
		t.Fatalf("lost history cursor: %v", err)
	}
	for _, action := range []string{"approve", "reject", "enable", "pause", "disable", "revoke"} {
		s, err := parseSentinelCommand([]string{"routine", action, "r", "--bot", "muse", "--revision", "2", "--expect-digest", digest})
		if err != nil || s.id != "r" || s.digest != digest || s.revision != 2 || s.commandID == "" || s.method.Name != "routine."+action {
			t.Errorf("routine %s lost reviewed revision or action: %v", action, err)
		}
	}
}

func TestSentinelCLIUsesVerifiedDaemonAndDurableIdentity(t *testing.T) {
	d, _, register := newBotCLIDaemon(t)
	var out, refs bytes.Buffer
	call := func(args ...string) error {
		out.Reset()
		refs.Reset()
		return runSentinelCommand(t.Context(), append(args, "--bot", "muse", "--profile", "bot-cli"), &out, &refs)
	}
	register(parseGrantsFlag("all"))
	if err := call("card", "list"); hostapi.CodeOf(err) != hostapi.CodePermissionDenied || out.Len() != 0 {
		t.Fatalf("legacy grants opened inbox: %v", err)
	}
	owner := register([]string{hostapi.CapBotManage, hostapi.CapBotInspect, hostapi.CapBotInteract, hostapi.CapBotMemoryRead, hostapi.CapCardRead, hostapi.CapRoutineRead, hostapi.CapNotificationManage, hostapi.CapNotificationRead})
	for _, action := range []string{"create", "enable"} {
		if err := runBotCommand(t.Context(), []string{action, "--profile", "bot-cli", "muse"}, io.Discard, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ family, action, key string }{{"card", "list", "cards"}, {"routine", "proposals", "routines"}, {"routine", "list", "routines"}, {"notification", "list", "deliveries"}, {"notification", "channels", "channels"}} {
		if err := call(tc.family, tc.action); err != nil || refs.Len() != 0 || !strings.Contains(out.String(), `"`+tc.key+`":[]`) {
			t.Fatalf("%s %s did not return an empty, typed Home inventory: %v", tc.family, tc.action, err)
		}
	}
	// Configuration alone must not send a test notification. No secrets,
	// delivery requests or provider calls are needed for this round trip.
	put := []string{"notification", "channel", "put", "ch", "--revision", "0", "--kind", "webhook", "--endpoint", "https://private.example/notify", "--secret-env", "LCX_NOTIFY_ALERTS"}
	if err := call(put...); err != nil {
		t.Fatal(err)
	}
	var created hostapi.SentinelResult
	identity := strings.Fields(refs.String())
	if err := json.Unmarshal(out.Bytes(), &created); err != nil || created.ID != "ch" || created.State != "enabled" || created.Revision != 1 || len(identity) != 4 || strings.Contains(out.String(), "private.example") || strings.Contains(out.String(), "LCX_NOTIFY_ALERTS") {
		t.Fatal("missing recoverable identity or unsafe channel receipt")
	}
	if _, err := d.GlobalReceipts().RotateNamespace(t.Context(), owner); err != nil {
		t.Fatal(err)
	}
	retry := append(slices.Clone(put), identity...)
	var replay hostapi.SentinelResult
	if err := call(retry...); err != nil || json.Unmarshal(out.Bytes(), &replay) != nil || replay != created || refs.Len() != 0 {
		t.Fatalf("configuration replay lost identity or repeated a mutation: %v", err)
	}
	retry[9] = "https://other.example/notify"
	if err := call(retry...); hostapi.CodeOf(err) != hostapi.CodeIdempotencyConflict || strings.Contains(err.Error(), "other.example") || out.Len() != 0 {
		t.Fatal("changed destination did not conflict safely")
	}
	if err := call("notification", "channel", "disable", "ch", "--revision", "1"); err != nil {
		t.Fatal(err)
	}
	var channels hostapi.NotificationChannelsView
	if err := call("notification", "channels"); err != nil || json.Unmarshal(out.Bytes(), &channels) != nil || len(channels.Channels) != 1 || channels.Channels[0].State != "disabled" || channels.Channels[0].Revision != 2 || strings.Contains(out.String(), "private.example") || strings.Contains(out.String(), "LCX_NOTIFY_ALERTS") {
		t.Fatalf("channel state missing or leaked configuration: %v", err)
	}
}

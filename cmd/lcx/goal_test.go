//go:build darwin || linux

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestGoalCLIRequiresExplicitAuthorityAndLimits(t *testing.T) {
	for _, args := range []string{
		"authorize goal1 --bot muse", "resume goal1 --bot muse --revision 0",
		"pause goal1 --bot muse --revision 1 --command-id retry",
		"cancel goal1 --bot muse --revision 1 --command-namespace ns",
		"status goal1 --bot muse --command-namespace ns --command-id retry",
		"continuous set goal1 --bot muse --revision 1", "continuous set goal1 --bot muse --revision 1 --enabled yes",
		"effect resolve goal1 --bot muse --revision 1 --attempt a --execution e --resolution retry",
		"list --bot muse --limit 101", "attempts goal1 --bot muse --after -1",
		"status goal? --bot muse", "list --bot muse --after goal?",
		"budget update goal1 --bot muse --revision 1 --max-attempts 10001 --max-requests 1 --max-tools 0 --max-active-time 1m --deadline 1h",
		"budget update goal1 --bot muse --revision 1 --max-attempts 1 --max-requests 1 --max-tools 0 --max-active-time 1m --deadline 2029-01-02T03:04:05.123456Z",
		"budget update goal1 --bot muse --revision 1 --max-attempts 1 --max-requests 1 --max-active-time 1m --deadline 1h",
		"budget update goal1 --bot muse --revision 1 --max-attempts 1 --max-requests 1 --max-tools 0 --max-active-time 1m --deadline 1h --command-namespace ns --command-id custom",
	} {
		if _, err := parseGoalCommand(strings.Fields(args)); err == nil {
			t.Errorf("accepted invalid arguments: %s", args)
		}
	}
	g, err := parseGoalCommand(strings.Fields("effect resolve goal1 --bot muse --revision 7 --attempt a --execution e --resolution not_applied"))
	if err != nil || g.executionID != "e" || g.attemptID != "a" || g.revision != 7 || g.resolution != "not_applied" {
		t.Fatalf("lost effect acknowledgement: %v", err)
	}
	t.Setenv("LCX_DAEMON_TOKEN", "")
	if err := runGoalCommand(t.Context(), []string{"list", "--bot", "muse"}, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "LCX_DAEMON_TOKEN") {
		t.Fatal("a missing token must not fall back to a local workspace")
	}
}

func TestGoalCLIWatchContractAndStrictAcceptance(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private-checks")
	args := []string{"create", "--bot", "muse", "--mode", "watch", "--objective", "private-objective", "--acceptance", path,
		"--max-attempts", "2", "--max-requests", "3", "--max-tools", "0", "--max-active-time", "1m30s", "--deadline", "2035-02-03T12:00:00+01:00",
		"--command-namespace", "ns", "--command-id", "custom", "--binding", "b", "--session", "s", "--event", "run.stopped"}
	for _, body := range []string{
		`{}`, `{"private-key":true}`, `{"delivery":true,"delivery":false}`, `{"verification":true} {}`, `{"requiredKeys":["test"]}` + "\xff",
		`{"finalSha256":"private-digest"}`, `{"requiredKeys":["result","result"]}`, `{"verification":true,"requiredKeys":["bad key"]}`,
	} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := parseGoalCommand(args); err == nil || strings.Contains(err.Error(), "private-") {
			t.Fatal("invalid acceptance file was accepted or exposed")
		}
	}
	if err := os.WriteFile(path, []byte(`{"requiredKeys":["result"],"verification":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	g, err := parseGoalCommand(args)
	if err != nil {
		t.Fatal(err)
	}
	p := g.create
	if p.BindingID != "b" || p.Source != "s" || p.EventType != "run.stopped" || p.Limits.Tools != 0 || p.Limits.ActiveMS != 90000 ||
		p.Limits.DeadlineMS != time.Date(2035, 2, 3, 11, 0, 0, 0, time.UTC).UnixMilli() || !p.Acceptance.Verification || !slices.Equal(p.Acceptance.RequiredKeys, []string{"result"}) {
		t.Fatal("watch lost its target, exact acceptance or limits")
	}
	if _, err = parseGoalCommand(args[:len(args)-2]); err == nil {
		t.Fatal("accepted a Watch without an exact event type")
	}
	args[4] = "continuous"
	if _, err = parseGoalCommand(args); err == nil {
		t.Fatal("silently ignored a Watch source for a continuous Goal")
	}
}

func TestGoalCLIUsesVerifiedDaemonAndDurableIdentity(t *testing.T) {
	d, provider, register := newBotCLIDaemon(t)
	close(provider.release) // the injected provider answers only "still here"
	var out, refs bytes.Buffer
	call := func(args ...string) error {
		out.Reset()
		refs.Reset()
		return runGoalCommand(t.Context(), append(args, "--profile", "bot-cli", "--bot", "muse"), &out, &refs)
	}
	read := func(dst any, args ...string) {
		t.Helper()
		if err := call(args...); err != nil {
			t.Fatalf("%s: %v", args[0], err)
		}
		if err := json.Unmarshal(out.Bytes(), dst); err != nil {
			t.Fatal(err)
		}
	}
	mutate := func(args ...string) hostapi.GoalResult {
		t.Helper()
		var result hostapi.GoalResult
		read(&result, args...)
		if result.GoalID == "" || result.BotID != "muse" || result.Revision <= 0 || strings.Contains(out.String(), "private-objective") || strings.Contains(out.String(), "still here") || strings.Contains(out.String(), "acceptance") {
			t.Fatal("missing Goal identity or private content in command result")
		}
		return result
	}
	register(parseGrantsFlag("all"))
	if err := call("list"); hostapi.CodeOf(err) != hostapi.CodePermissionDenied || out.Len() != 0 {
		t.Fatalf("legacy all authorized Goal inspection: %v", err)
	}
	owner := register([]string{hostapi.CapBotManage, hostapi.CapBotInspect, hostapi.CapBotInteract, hostapi.CapBotMemoryRead,
		hostapi.CapGoalInspect, hostapi.CapGoalManage, hostapi.CapGoalAuthorize})
	for _, action := range []string{"create", "enable"} {
		if err := runBotCommand(t.Context(), []string{action, "--profile", "bot-cli", "muse"}, io.Discard, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "checks")
	checks := fmt.Sprintf(`{"finalSha256":"sha256:%x"}`, sha256.Sum256([]byte("still here")))
	if err := os.WriteFile(path, []byte(checks), 0600); err != nil {
		t.Fatal(err)
	}
	limits := []string{"--max-attempts", "2", "--max-requests", "2", "--max-tools", "0", "--max-active-time", "1m", "--deadline", "1h"}
	create := append([]string{"create", "--mode", "continuous", "--objective", "private-objective", "--acceptance", path}, limits...)
	draft := mutate(create...)
	identity := strings.Fields(refs.String())
	if draft.State != "draft" || len(identity) != 4 {
		t.Fatal("creation must return a draft and recoverable retry identity")
	}
	if _, err := d.GlobalReceipts().RotateNamespace(t.Context(), owner); err != nil {
		t.Fatal(err)
	}
	retry := append(slices.Clone(create), identity...)
	if replay := mutate(retry...); replay != draft {
		t.Fatal("relative deadline changed across reconnect or the command was repeated")
	}
	retry[len(create)-1] = "2h"
	if err := call(retry...); hostapi.CodeOf(err) != hostapi.CodeIdempotencyConflict || out.Len() != 0 || strings.Contains(err.Error(), "private-objective") {
		t.Fatalf("changed duration did not conflict safely: %v", err)
	}
	rev := func(g hostapi.GoalResult) string { return strconv.FormatInt(g.Revision, 10) }
	mutate("authorize", draft.GoalID, "--revision", rev(draft))
	var view hostapi.GoalView
	deadline := time.Now().Add(8 * time.Second)
	for {
		read(&view, "status", draft.GoalID)
		if view.State == "completed" {
			break
		}
		if time.Now().After(deadline) || view.State == "blocked" || view.State == "failed" || view.State == "budget_exhausted" {
			t.Fatalf("campaign did not complete: %s / %s", view.State, view.Reason)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if view.Final != "still here" || view.ControlSessionID == "" || view.Budget.Requests != 1 || view.Budget.Attempts != 1 {
		t.Fatal("accepted answer, session identity or cumulative usage lost after CLI disconnect")
	}
	for _, action := range []string{"attempts", "evidence", "decisions"} {
		var history hostapi.GoalHistoryView
		read(&history, action, draft.GoalID, "--limit", "1", "--after", "0")
		if len(history.Attempts) != 1 || history.Attempts[0].Fence < 1 || strings.Contains(out.String(), "still here") {
			t.Fatalf("%s lost the attempt or exposed the transcript", action)
		}
	}
	var effects hostapi.GoalEffectsView
	read(&effects, "effects", draft.GoalID)
	if effects.Effects == nil || len(effects.Effects) != 0 {
		t.Fatal("completed read-only Goal must have an empty effect inventory")
	}
	for _, args := range [][]string{
		{"effect", "inspect", draft.GoalID, "--revision", strconv.FormatInt(view.Revision, 10)},
		{"effect", "resolve", draft.GoalID, "--revision", strconv.FormatInt(view.Revision, 10), "--attempt", "a", "--execution", "x", "--resolution", "abandon"},
	} {
		if err := call(args...); hostapi.CodeOf(err) != hostapi.CodePreconditionFailed || out.Len() != 0 {
			t.Fatalf("%s on a completed Goal: %v", args[1], err)
		}
	}
	// The completed Continuous Goal is an unbound same-issuer Watch source.
	watchArgs := slices.Clone(create)
	watchArgs[2] = "watch"
	watch := mutate(append(watchArgs, "--session", view.ControlSessionID, "--event", "run.stopped")...)
	waiting := mutate("authorize", watch.GoalID, "--revision", rev(watch))
	if waiting.State != "waiting_event" {
		t.Fatalf("unexpected Watch state %s", waiting.State)
	}
	if err := call("pause", watch.GoalID, "--revision", rev(watch)); err == nil || out.Len() != 0 {
		t.Fatal("stale revision changed a live Goal")
	}
	paused := mutate("pause", watch.GoalID, "--revision", rev(waiting))
	limits[1], limits[len(limits)-1] = "3", "2h"
	updated := mutate(append([]string{"budget", "update", watch.GoalID, "--revision", rev(paused)}, limits...)...)
	var budget hostapi.GoalBudgetView
	read(&budget, "budget", watch.GoalID)
	if paused.State != "paused" || updated.State != "paused" || budget.Limits.Attempts != 3 || budget.Requests != 0 {
		t.Fatal("idle Watch spent budget or budget increase implied resume")
	}
	off := mutate("continuous", "set", watch.GoalID, "--revision", rev(updated), "--enabled", "false")
	var policy hostapi.GoalPolicyView
	read(&policy, "continuous", "get", watch.GoalID)
	if policy.Enabled || policy.SessionID == "" || policy.SessionID == view.ControlSessionID {
		t.Fatal("continuous policy did not target the Watch's own control session")
	}
	on := mutate("continuous", "set", watch.GoalID, "--revision", rev(off), "--enabled", "true")
	resumed := mutate("resume", watch.GoalID, "--revision", rev(on))
	cancelled := mutate("cancel", watch.GoalID, "--revision", rev(resumed))
	if on.State != "paused" || resumed.State != "waiting_event" || cancelled.State != "cancelled" {
		t.Fatal("policy change authorized work or Watch controls lost intent")
	}
}

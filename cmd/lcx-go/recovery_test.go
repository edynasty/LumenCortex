package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

type recoveryCLITestTransport struct {
	t         *testing.T
	calls     []string
	planError error
	onWrite   func(json.RawMessage)
}

func (tr *recoveryCLITestTransport) Call(_ context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
	tr.calls = append(tr.calls, method)
	switch method {
	case hostapi.MethodHandshake:
		hs := hostapi.HandshakeResponse{HostAPI: "1.5", Transport: hostapi.TransportDaemon, ServerInstanceID: "test-daemon"}
		for _, name := range []string{
			hostapi.CapRecoveryChildRead, hostapi.CapSessionsRead, hostapi.CapSubagentsRead,
			hostapi.CapExecutionRead, hostapi.CapRecoveryChild, hostapi.CapRecoveryChildReview,
			hostapi.CapReceiptsDurable, hostapi.CapVerificationRead,
		} {
			hs.Capabilities = append(hs.Capabilities, hostapi.CapabilityStatus{
				Name: name, Supported: true, Permitted: true, Available: true,
			})
		}
		return json.Marshal(hs)
	case hostapi.MethodRecoveryChildPlan:
		if tr.planError != nil {
			return nil, tr.planError
		}
		return json.RawMessage("{\"entries\":[]}"), nil
	case hostapi.MethodVerificationGet:
		return json.RawMessage("{\"scope\":{\"workspaceId\":\"w\",\"sessionId\":\"session\"},\"recordStatus\":\"unknown\",\"freshness\":\"unknown\",\"verifiedNow\":null,\"claims\":{\"required\":0,\"confirmed\":0,\"stale\":0,\"unsettled\":0,\"rejected\":0,\"complete\":false}}"), nil
	case hostapi.MethodRecoveryChildDecision:
		return json.RawMessage("{\"state\":\"unknown\"}"), nil
	default:
		tr.t.Fatalf("unexpected RPC or implicit workspace open: %s", method)
		return nil, errors.New("unexpected RPC")
	}
}

func (tr *recoveryCLITestTransport) CallWithReceipt(_ context.Context, method string, body json.RawMessage) (json.RawMessage, *hostapi.CommandReceipt, error) {
	tr.calls = append(tr.calls, method)
	if method != hostapi.MethodRecoveryChildReview || tr.onWrite == nil {
		tr.t.Fatalf("unexpected mutation: %s", method)
	}
	tr.onWrite(body)
	return json.RawMessage("{\"record\":{}}"), &hostapi.CommandReceipt{
		CommandNamespace: "ns", CommandID: "review1", Phase: hostapi.PhaseSettled,
		Outcome: hostapi.OutcomeSucceeded, Durability: hostapi.ReceiptDurabilityDurable,
	}, nil
}

func (tr *recoveryCLITestTransport) Stream(context.Context, string, json.RawMessage) (hostapi.Stream, error) {
	panic("recovery CLI must never open a stream")
}

func (tr *recoveryCLITestTransport) dial(ctx context.Context, _ daemonPathFlags) (*hostclient.Client, func(), error) {
	c, err := hostclient.Dial(ctx, tr, "test recovery", "1")
	return c, func() {}, err
}

func TestRecoveryCLIValidationBeforeDial(t *testing.T) {
	badDial := func(context.Context, daemonPathFlags) (*hostclient.Client, func(), error) {
		t.Fatal("malformed or unconfirmed request contacted the daemon")
		return nil, nil, nil
	}
	digest := "sha256:" + strings.Repeat("a", 64)
	base := []string{"recover", "--workspace", "w", "--parent", "pa", "--child", "ch",
		"--run", "rn", "--epoch", "2", "--revision", digest, "--action", "resume",
		"--command-namespace", "ns", "--command-id", "id", "--intent-file", "intent.json", "--json"}
	for name, args := range map[string][]string{
		"missing-workspace":            {"plan", "--parent", "pa", "--json"},
		"unknown-actor":                append(slices.Clone(base), "--actor", "private-input"),
		"missing-confirmation":         base,
		"malformed-command-id":         append(slices.Clone(base), "--command-id", "not a command", "--confirm"),
		"malformed-command-namespace":  append(slices.Clone(base), "--command-namespace", "not a namespace", "--confirm"),
		"malformed-authorization-id":   append(slices.Clone(base), "--authorization-namespace", "ns", "--authorization-id", "not an id", "--confirm"),
		"invalid-action":               append(slices.Clone(base), "--action", "rerun"),
		"leading-zero-epoch":           append(slices.Clone(base), "--epoch", "02"),
		"int64-overflow-epoch":         append(slices.Clone(base), "--epoch", "9223372036854775808"),
		"half-authorization-reference": append(slices.Clone(base), "--authorization-namespace", "ns"),
		"done-not-live-target":         {"decision", "--workspace", "w", "--parent", "pa", "--child", "ch", "--namespace", "ns", "--id", "old", "--run", "new", "--json"},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			err := runRecoveryCLI(context.Background(), args, strings.NewReader(""), &out, io.Discard, false, badDial)
			if hostapi.CodeOf(err) != hostapi.CodeInvalidArgument || !json.Valid(out.Bytes()) || strings.Contains(out.String(), "private-input") {
				t.Fatalf("expected a typed, sanitized refusal: err=%v, output=%s", err, out.String())
			}
		})
	}
}

func TestRecoveryCLIVerificationAndUnattachedWorkspace(t *testing.T) {
	tr := &recoveryCLITestTransport{t: t}
	var out bytes.Buffer
	err := runRecoveryCLI(context.Background(), []string{"verification", "--workspace", "w", "--session", "session", "--json"},
		strings.NewReader(""), &out, io.Discard, false, tr.dial)
	if err != nil || !slices.Equal(tr.calls, []string{hostapi.MethodHandshake, hostapi.MethodVerificationGet}) {
		t.Fatalf("verification did not use only the negotiated read: %v, %v", err, tr.calls)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || string(got["verifiedNow"]) != "null" || string(got["recordStatus"]) != "\"unknown\"" {
		t.Fatalf("inconsistent public JSON DTO: %v, %s", err, out.String())
	}

	tr.calls = nil
	tr.planError = hostapi.NewError(hostapi.CodeNotFound, "sensitive fake internal detail")
	out.Reset()
	err = runRecoveryCLI(context.Background(), []string{"plan", "--workspace", "unattached", "--parent", "pa", "--json"},
		strings.NewReader(""), &out, io.Discard, false, tr.dial)
	if hostapi.CodeOf(err) != hostapi.CodeNotFound || !slices.Equal(tr.calls, []string{hostapi.MethodHandshake, hostapi.MethodRecoveryChildPlan}) ||
		strings.Contains(out.String(), "sensitive fake internal detail") || !strings.Contains(out.String(), "NOT_FOUND") {
		t.Fatalf("unattached request attempted fallback or disclosed a detail: %v, %v, %s", err, tr.calls, out.String())
	}
}

func TestRecoveryCLIDecisionDoesNotRetargetOrReadGenericReceipts(t *testing.T) {
	tr := &recoveryCLITestTransport{t: t}
	var out bytes.Buffer
	err := runRecoveryCLI(context.Background(), []string{"decision", "--workspace", "w", "--parent", "pa", "--child", "ch",
		"--namespace", "old-namespace", "--id", "old-command", "--json"}, strings.NewReader(""), &out, io.Discard, false, tr.dial)
	if err != nil || !slices.Equal(tr.calls, []string{hostapi.MethodHandshake, hostapi.MethodRecoveryChildDecision}) ||
		strings.TrimSpace(out.String()) != "{\"state\":\"unknown\"}" {
		t.Fatalf("decision must preserve scoped indeterminacy without fallback: %v %v %s", err, tr.calls, out.String())
	}
}

func TestRecoveryCLIReviewPersistsExactIntentBeforeSend(t *testing.T) {
	tr := &recoveryCLITestTransport{t: t}
	var out bytes.Buffer
	dir := t.TempDir()
	if runtime.GOOS != "windows" {
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "review.json")
	digest := "sha256:" + strings.Repeat("a", 64)
	args := []string{"review", "--workspace", "w", "--parent", "pa", "--child", "ch",
		"--run", "rn", "--epoch", "9007199254740993", "--revision", digest,
		"--command-namespace", "ns", "--command-id", "review1", "--intent-file", path,
		"--execution", "exec", "--inspection", "inspection", "--evidence", digest,
		"--previous-review", "none", "--disposition", "acknowledge", "--confirm", "--json"}
	if runtime.GOOS == "windows" {
		// Windows has no supported daemon recovery transport and POSIX mode bits cannot
		// establish a private intent directory. In a fake daemon path we still fail closed.
		err := runRecoveryCLI(context.Background(), args, strings.NewReader(""), &out, io.Discard, false, tr.dial)
		if hostapi.CodeOf(err) != hostapi.CodeUnavailable || !slices.Equal(tr.calls, []string{hostapi.MethodHandshake}) {
			t.Fatalf("did not fail closed on unavailable journal semantics: %v %v", err, tr.calls)
		}
		return
	}
	tr.onWrite = func(body json.RawMessage) {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("command sent before intent was preserved: %v", err)
		}
		var previous struct {
			Params  json.RawMessage            `json:"params"`
			Receipt hostapi.RecoveryCommandRef `json:"receiptReference"`
		}
		if err := json.Unmarshal(raw, &previous); err != nil || !bytes.Equal(body, previous.Params) ||
			previous.Receipt.CommandNamespace != "ns" || previous.Receipt.CommandID != "review1" ||
			!bytes.Contains(body, []byte("\"expectedReviewId\":null")) || !bytes.Contains(body, []byte("\"runEpoch\":\"9007199254740993\"")) {
			t.Fatalf("the preserved command is not the dispatched typed intent: %s", raw)
		}
		info, statErr := os.Stat(path)
		if statErr != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("expected a private journal: %v, %v", info, statErr)
		}
	}
	err := runRecoveryCLI(context.Background(), args, strings.NewReader(""), &out, io.Discard, false, tr.dial)
	if err != nil || !strings.Contains(out.String(), "\"durability\":\"durable\"") ||
		!slices.Equal(tr.calls, []string{hostapi.MethodHandshake, hostapi.MethodRecoveryChildReview}) {
		t.Fatalf("explicit review not dispatched once with receipt: %v %v %s", err, tr.calls, out.String())
	}
	out.Reset()
	tr.calls = nil
	err = runRecoveryCLI(context.Background(), args, strings.NewReader(""), &out, io.Discard, false, tr.dial)
	if hostapi.CodeOf(err) != hostapi.CodeUnavailable || !slices.Equal(tr.calls, []string{hostapi.MethodHandshake}) {
		t.Fatalf("a prior intent was overwritten or replayed automatically: %v %v", err, tr.calls)
	}
}

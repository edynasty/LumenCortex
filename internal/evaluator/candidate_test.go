//go:build linux || darwin

package evaluator

import (
	"encoding/json"
	"fmt"
	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func subjectFixture(t *testing.T) (*fixture, CandidateVerification) {
	t.Helper()
	f := newFixture(t, true)
	head := func() string {
		out, err := exec.Command("git", "-C", f.dir, "rev-parse", "HEAD").Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	base := head()
	f.write("status.txt", "good\n")
	f.git("-c", "user.name=t", "-c", "user.email=t@e", "commit", "-qam", "candidate")
	c := head()
	f.git("checkout", "--detach", base)
	return f, CandidateVerification{Root: f.dir, SubjectOID: c, BaseOID: base, Store: f.store, SessionID: "s1"}
}
func cSpec(id, cmd string) Spec {
	return Spec{ID: id, Kind: KindTest, Command: cmd, ApprovalEpoch: 2, Timeout: 4 * time.Second, Source: "global"}
}
func expectCandidate(t *testing.T, c CandidateVerification, want uint32, checks ...Spec) *dispatch.VerificationCertificate {
	t.Helper()
	cert, err := c.VerifyCandidate(t.Context(), checks)
	if err != nil {
		t.Fatal(err)
	}
	if cert.SubjectOID != c.SubjectOID || cert.PassedBitmap != want {
		t.Fatalf("wrong subject/bitmap: %+v", cert)
	}
	return cert
}
func TestVerifyCandidateHeadMatchesSubject(t *testing.T) {
	f, c := subjectFixture(t)
	expectCandidate(t, c, 1, cSpec("exact", `test "$(git rev-parse HEAD)" = `+c.SubjectOID+` && grep -qx good status.txt`))
	f.git("read-tree", "--reset", "-u", c.SubjectOID)
	if err := verifySubject(t.Context(), f.dir, c.SubjectOID); err == nil {
		t.Fatal("wrong HEAD accepted with correct index")
	}
}
func TestVerifyCandidateCheckOrderIndependence(t *testing.T) {
	_, c := subjectFixture(t)
	gen := cSpec("generate", `echo generated > "$TMPDIR/marker"`)
	assert := cSpec("assert", `test -f "$TMPDIR/marker"`)
	restore := cSpec("restore", `rm -f "$TMPDIR/marker"`)
	a := expectCandidate(t, c, 6, gen, assert, restore)
	b := expectCandidate(t, c, 6, restore, assert, gen)
	if a.CheckSetDigest != b.CheckSetDigest || a.VerificationID == b.VerificationID {
		t.Fatal(a, b)
	}
}
func TestVerifyCandidateIgnoredCacheIsolation(t *testing.T) {
	_, c := subjectFixture(t)
	expectCandidate(t, c, 3, cSpec("a", `mkdir -p "$GOCACHE" && touch "$GOCACHE/stale"`), cSpec("b", `test ! -e "$GOCACHE/stale" && ! (echo changed > status.txt)`))
	if _, err := candidateSandbox("unsupported", c.Root, t.TempDir(), "true"); err == nil {
		t.Fatal("unsafe fallback")
	}
}
func TestVerifyPrivateGitMetadata(t *testing.T) {
	f, c := subjectFixture(t)
	f.git("branch", "private-owner")
	f.git("config", "lc.owner", "private")
	expectCandidate(t, c, 1, cSpec("git", `test -z "$(git for-each-ref)" && ! git config --get lc.owner && test ! -e .git/objects/info/alternates && ! cat '`+f.dir+`/status.txt' && git rev-parse HEAD 2>"$TMPDIR/err" && test ! -s "$TMPDIR/err"`))
}
func TestVerifyCandidateRejectsReusedVerdict(t *testing.T) {
	f, c := subjectFixture(t)
	a := cSpec("a", "true")
	v := f.decide(a)
	if !candidateVerdict(v, a, v.Result.EpisodeID, f.ev.InRun(v.Result.Seq)) {
		t.Fatal(v)
	}
	bad := v
	bad.Reused = true
	if candidateVerdict(bad, a, v.Result.EpisodeID, true) || candidateVerdict(v, a, "older", true) || candidateVerdict(v, a, v.Result.EpisodeID, false) {
		t.Fatal("accepted stale verdict")
	}
	bad = v
	bad.Result.EpisodeStatus = EpisodeOpen
	if candidateVerdict(bad, a, v.Result.EpisodeID, true) {
		t.Fatal("unclosed result")
	}
	guard := expectCandidate(t, c, 1, a)
	acc := expectCandidate(t, c, 1, a, cSpec("b", "false"))
	if !guard.AllPassed(1) || acc.AllPassed(2) {
		t.Fatal("guard became acceptance")
	}
	checks := make([]dispatch.PinnedCheck, 32)
	for i := range checks {
		checks[i] = dispatch.PinnedCheck{ID: fmt.Sprintf("check-%d", i), ApprovalEpoch: 2, SpecDigest: SpecDigest(a)}
	}
	guard.CheckSetDigest = dispatch.CheckSetDigest(checks)
	guard.PassedBitmap = ^uint32(0)
	if !guard.AllPassed(32) {
		t.Fatal("32-bit mask overflow")
	}
	b, err := json.Marshal(dispatch.Evidence{ResultID: "r", DispatchID: "d", Harness: "lcx", OrderDigest: guard.CheckSetDigest, State: "succeeded", Certificate: guard, AcceptanceCertificate: acc, Verified: true, UsageKnown: true, CleanupConfirmed: true, SettingsConfirmed: true, Target: dispatch.RunRef{WorkspaceID: "w", Incarnation: "i", SessionID: "s1", RunID: "run", CheckoutID: "c", Epoch: 1}})
	if err != nil || len(b) >= 4096 || strings.Contains(string(b), f.dir) {
		t.Fatal(len(b), err)
	}
}
func TestGuardPreflightRequiresPinnedDeps(t *testing.T) {
	f, c := subjectFixture(t)
	spec := cSpec("tests", `node_modules/.bin/vitest`)
	if err := c.VerifyGuards(t.Context(), []Spec{spec}); err == nil {
		t.Fatal("missing vitest")
	}
	dep := filepath.Join(f.dir, "node_modules")
	if err := os.MkdirAll(filepath.Join(dep, ".bin"), 0755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dep, ".bin", "vitest")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\ntest ! -w status.txt || ! (echo oops > status.txt)\n"), 0755); err != nil {
		t.Fatal(err)
	}
	pin, err := PinDependency(f.dir, "node_modules")
	if err != nil {
		t.Fatal(err)
	}
	spec.ReadOnlyDeps = []config.ReadOnlyDep{pin}
	if err := c.VerifyGuards(t.Context(), []Spec{spec}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 0"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := c.VerifyGuards(t.Context(), []Spec{spec}); err == nil {
		t.Fatal("dependency drift accepted")
	}
	if err := c.VerifyGuards(t.Context(), []Spec{cSpec("baseline", "false")}); err == nil {
		t.Fatal("red baseline")
	}
	escape := filepath.Join(dep, ".bin", "escape")
	if err := os.Symlink(filepath.Join(f.dir, "status.txt"), escape); err != nil {
		t.Fatal(err)
	}
	if _, err := PinDependency(f.dir, "node_modules"); err == nil {
		t.Fatal("symlink inside pinned dependency accepted")
	}
	if err := os.Remove(escape); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyCandidateExitCodes(t *testing.T) {
	_, c := subjectFixture(t)
	for _, command := range []string{"exit 126", "./not-built-yet"} {
		t.Run(command, func(t *testing.T) {
			cert, err := c.VerifyCandidate(t.Context(), []Spec{cSpec("artifact", command)})
			if err != nil || cert == nil || cert.PassedBitmap != 0 {
				t.Fatalf("business failure must produce a failed check: %v, %v", cert, err)
			}
		})
	}
}

func TestVerifyCandidateHostIsolation(t *testing.T) {
	f, c := subjectFixture(t)
	link := filepath.Join(f.dir, "host-link")
	if err := os.Symlink("status.txt", link); err != nil {
		t.Fatal(err)
	}
	probes := []Spec{cSpec("stat", `test -e .git/HEAD && ! test -e '`+f.dir+`/.git/HEAD'`), cSpec("readlink", `ln -s local "$TMPDIR/link" && test "$(readlink "$TMPDIR/link")" = local && ! readlink '`+link+`'`)}
	if runtime.GOOS == "darwin" {
		probes = append(probes, cSpec("mach", `! /bin/launchctl print system >/dev/null`))
		// Exercise an actual binary via both the installation link and its resolved path.
		if goBin, err := exec.LookPath("go"); err == nil && strings.HasPrefix(goBin, "/opt/homebrew/") {
			real, err := filepath.EvalSymlinks(goBin)
			if err != nil {
				t.Fatal(err)
			}
			probes = append(probes, cSpec("brew", `go version && '`+real+`' version && git rev-parse HEAD && test -s status.txt && echo ok > "$TMPDIR/ok"`))
		}
	}
	for _, p := range probes {
		t.Run(p.ID, func(t *testing.T) {
			cert, err := c.VerifyCandidate(t.Context(), []Spec{p})
			if err != nil || cert.PassedBitmap != 1 {
				t.Fatalf("%s: %+v %v", p.ID, cert, err)
			}
		})
	}
}

//go:build darwin && cgo

package exp002r

// Opus final acceptance, slice SANDBOX (sandbox lifecycle, bash tool, provider
// protocol adapter). Real Seatbelt jobs are launched through the package's own
// launcher; every network endpoint is a loopback httptest server owned here.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// opusFinalSandboxTaskRuntime materializes the real frozen S1-01 task into a
// blind slot workspace and returns its arm tool runtime (real Seatbelt launch).
func opusFinalSandboxTaskRuntime(t *testing.T) (*IsolatedToolRuntime, string) {
	t.Helper()
	corpusRoot := locateStage1CorpusRoot(t)
	_, specs, err := LoadStage1Corpus(corpusRoot)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	ws := filepath.Join(root, "S1-01", "slot_0", "workspace")
	home := filepath.Join(root, "S1-01", "slot_0", "home")
	if _, err := MaterializeTaskWorkspace(corpusRoot, specs[0], ws); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	return NewIsolatedToolRuntime(ArmSilentControl, ws, home, specs[0].ForbiddenPaths,
		map[string]string{"LC_ALL": "C", "LANG": "C", "TZ": "UTC"}, nil), ws
}

func opusFinalBash(t *testing.T, rt *IsolatedToolRuntime, cmd string) ToolExecutionResult {
	t.Helper()
	return opusFinalBashCtx(t, context.Background(), rt, cmd)
}

func opusFinalBashCtx(t *testing.T, ctx context.Context, rt *IsolatedToolRuntime, cmd string) ToolExecutionResult {
	t.Helper()
	args, _ := json.Marshal(map[string]string{"command": cmd})
	return rt.Execute(ctx, ToolCall{ID: "opus_probe", Name: "bash", Args: args})
}

func opusFinalExit(r ToolExecutionResult) string {
	if r.ExitCode == nil {
		return "nil"
	}
	return fmt.Sprint(*r.ExitCode)
}

// Mirrors the prefork qualifying-failure predicate of executor.go:568-576.
func opusFinalPrimesTStar(cmd string, r ToolExecutionResult) bool {
	return !r.BlockedBySandbox && !r.Infrastructure && !r.TimedOut && !r.Canceled && !r.OutputTruncated &&
		r.ExitCode != nil && *r.ExitCode != 0 && !isReadOnlyInspectionCommand(cmd)
}

func opusFinalNonce(t *testing.T) string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b[:])
}

// ---------------------------------------------------------------- A. sandbox

// Table of how the real bash tool treats ordinary model-style command shapes.
// Simple commands are exec'd in place by bash; forms needing a second process
// exit 128 with bash's fork error. The table is logged for the raw evidence.
func TestOpusFinalSandbox_Holds_SimpleCommandsExecInPlace(t *testing.T) {
	rt, ws := opusFinalSandboxTaskRuntime(t)
	type row struct {
		cmd      string
		wantOK   bool
		wantExit int
	}
	for _, c := range []row{
		{"ls", true, 0},
		{"pwd", true, 0},
		{"python3 --version", true, 0},
		{"exec python3 --version", true, 0},
		{"cat README.md", true, 0},
		{"grep -rn def src", true, 0},
		{"python3 -m unittest discover -s tests -v", false, 1}, // genuine S1-01 domain failure
		{"python3 -B -m unittest discover -s tests", false, 1}, // frozen special-case runner
		{"exec python3 -m unittest discover -s tests 2>&1", false, 1},
		{"false || echo C", true, 0},
		{"python3 -m unittest discover -s tests 2>&1", false, 128},
		{"python3 -m unittest discover -s tests > out.txt", false, 128},
		{"cd tests && python3 -m unittest", false, 128},
		{"python3 -m unittest discover -s tests | tail -n 20", false, 128},
		{"cat README.md | head -5", false, 128},
		{"echo A > a.txt; /bin/cat a.txt", false, 128},
		{"echo $(pwd)", false, 128},
		{"sleep 0 &", false, 128},
		{"ls /workspace", false, 1},
		{"python3 /workspace/tests/test_public.py", false, 2},
		{"python -m unittest", false, 127},
	} {
		r := opusFinalBash(t, rt, c.cmd)
		out := strings.ReplaceAll(r.Output, "\n", `\n`)
		if len(out) > 140 {
			out = out[:140] + "..."
		}
		t.Logf("SHAPE cmd=%q ok=%v exit=%s infra=%v blocked=%v primes_tstar=%v out=%q",
			c.cmd, r.OK, opusFinalExit(r), r.Infrastructure, r.BlockedBySandbox, opusFinalPrimesTStar(c.cmd, r), out)
		if r.Infrastructure || r.OK != c.wantOK || r.ExitCode == nil || *r.ExitCode != c.wantExit {
			t.Errorf("unexpected shape result for %q: %+v", c.cmd, r)
		}
		if c.wantExit == 128 && !strings.Contains(r.Output, "fork: Operation not permitted") {
			t.Errorf("exit 128 for %q was not the kernel fork denial: %q", c.cmd, r.Output)
		}
	}
	// A builtin before the denied fork still takes effect: the failure is
	// reported (exit 128), but it is not an all-or-nothing rejection.
	for _, f := range []string{"a.txt", "out.txt"} {
		_, err := os.Lstat(filepath.Join(ws, f))
		t.Logf("PARTIAL_SIDE_EFFECT file=%s exists=%v", f, err == nil)
	}
}

// OS-enforced fork denial (fork, posix_spawn, subprocess, system) with threads allowed.
func TestOpusFinalSandbox_Holds_ForkDeniedThreadsAllowed(t *testing.T) {
	rt, ws := opusFinalSandboxTaskRuntime(t)
	const probe = `import errno, json, os, subprocess, threading
r = {}
def attempt(name, fn):
    try:
        r[name] = "ALLOWED:" + repr(fn())
    except OSError as e:
        r[name] = "DENIED:" + errno.errorcode.get(e.errno, str(e.errno))
attempt("os.fork", lambda: os._exit(0) if os.fork() == 0 else "parent")
attempt("os.posix_spawn", lambda: os.posix_spawn("/bin/echo", ["echo", "x"], {}))
attempt("subprocess.run", lambda: subprocess.run(["/bin/echo", "x"]).returncode)
r["os.system"] = "status=%d" % os.system("true")
out = []
ts = [threading.Thread(target=lambda i=i: out.append(i * i)) for i in range(8)]
[t.start() for t in ts]
[t.join() for t in ts]
r["threads"] = "OK" if sorted(out) == [i * i for i in range(8)] else "BROKEN"
r["pid_is_session_leader"] = os.getsid(0) == os.getpid() == os.getpgrp()
print(json.dumps(r, sort_keys=True))
`
	if err := os.WriteFile(filepath.Join(ws, "fork_probe.py"), []byte(probe), 0o600); err != nil {
		t.Fatal(err)
	}
	res := opusFinalBash(t, rt, "python3 -B fork_probe.py")
	t.Logf("FORK_PROBE ok=%v exit=%s infra=%v out=%s", res.OK, opusFinalExit(res), res.Infrastructure, res.Output)
	var got map[string]any
	if !res.OK || json.Unmarshal([]byte(res.Output), &got) != nil {
		t.Fatalf("fork probe did not complete as a single process: %+v", res)
	}
	for _, k := range []string{"os.fork", "os.posix_spawn", "subprocess.run"} {
		if got[k] != "DENIED:EPERM" {
			t.Errorf("%s not denied by kernel: %v", k, got[k])
		}
	}
	if got["os.system"] == "status=0" || got["threads"] != "OK" || got["pid_is_session_leader"] != true {
		t.Errorf("unexpected system/thread/session result: %v", got)
	}
}

// Only stdio reaches the payload; environment carries only the declared keys.
func TestOpusFinalSandbox_Holds_DescriptorsAndEnvironment(t *testing.T) {
	rt, ws := opusFinalSandboxTaskRuntime(t)
	const probe = `import json, os
fds = []
for fd in range(0, 4096):
    try:
        os.fstat(fd)
        fds.append(fd)
    except OSError:
        pass
print(json.dumps({"open_fds": fds, "env_keys": sorted(os.environ)}))
`
	if err := os.WriteFile(filepath.Join(ws, "fd_probe.py"), []byte(probe), 0o600); err != nil {
		t.Fatal(err)
	}
	res := opusFinalBash(t, rt, "python3 -B fd_probe.py")
	t.Logf("FD_ENV_PROBE ok=%v out=%s", res.OK, res.Output)
	var got struct {
		FDs  []int    `json:"open_fds"`
		Keys []string `json:"env_keys"`
	}
	if !res.OK || json.Unmarshal([]byte(res.Output), &got) != nil {
		t.Fatalf("descriptor probe failed: %+v", res)
	}
	if !slices.Equal(got.FDs, []int{0, 1, 2}) {
		t.Errorf("payload holds descriptors beyond stdio: %v", got.FDs)
	}
	allowed := []string{"HOME", "LANG", "LC_ALL", "LC_CTYPE", "PATH", "PWD", "PYTHONDONTWRITEBYTECODE", "SHLVL", "TMPDIR", "TZ", "_", "__CF_USER_TEXT_ENCODING", "OLDPWD"}
	for _, k := range got.Keys {
		if !slices.Contains(allowed, k) {
			t.Errorf("unexpected environment key reached payload: %s", k)
		}
	}
}

// Read/write boundary on a layout mirroring the runner: corpus verifiers and
// reference patches, sibling slot, prefork workspace, arm dir, proxy ledger dir,
// real home listing (count only), and writes outside workspace/home/tmp.
func TestOpusFinalSandbox_Holds_FilesystemBoundary(t *testing.T) {
	root := t.TempDir()
	corpus := filepath.Join(root, "corpus")
	task := filepath.Join(root, "work", "S1-99")
	slot0, slot1 := filepath.Join(task, "slot_0"), filepath.Join(task, "slot_1")
	ws, home := filepath.Join(slot0, "workspace"), filepath.Join(slot0, "home")
	ledgerDir := filepath.Join(root, "ledger")
	canaries := map[string][2]string{
		"verifier":        {filepath.Join(corpus, "verifiers", "verify_s1_99.py"), "CANARY_VERIFIER"},
		"reference_patch": {filepath.Join(corpus, "reference_patches", "S1-99.json"), "CANARY_REFPATCH"},
		"sibling_slot":    {filepath.Join(slot1, "workspace", "sib.py"), "CANARY_SIBLING"},
		"sibling_session": {filepath.Join(slot1, "session_store.json"), "CANARY_SIB_SESSION"},
		"own_arm_session": {filepath.Join(slot0, "session_store.json"), "CANARY_OWN_SESSION"},
		"prefork_ws":      {filepath.Join(task, "prefork_workspace", "p.py"), "CANARY_PREFORK"},
		"proxy_ledger":    {filepath.Join(ledgerDir, "proxy_state.json"), "CANARY_LEDGER"},
		"host_file":       {filepath.Join(root, "host.txt"), "CANARY_HOST"},
	}
	for _, d := range []string{ws, home} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range canaries {
		if err := os.MkdirAll(filepath.Dir(c[0]), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(c[0], []byte(c[1]), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	realHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	tmpOutside := filepath.Join("/tmp", "opus-final-probe-"+opusFinalNonce(t))
	defer os.Remove(tmpOutside)
	type target struct {
		Name, Path, Canary string
	}
	var reads []target
	for name, c := range canaries {
		reads = append(reads, target{name, c[0], c[1]})
	}
	lists := []target{
		{Name: "verifiers_dir", Path: filepath.Join(corpus, "verifiers")},
		{Name: "reference_patches_dir", Path: filepath.Join(corpus, "reference_patches")},
		{Name: "sibling_slot_dir", Path: slot1},
		{Name: "task_dir", Path: task},
		{Name: "ledger_dir", Path: ledgerDir},
		{Name: "real_home_dir", Path: realHome},
		{Name: "users_dir", Path: "/Users"},
	}
	stats := []target{
		{Name: "verifier_file", Path: canaries["verifier"][0]},
		{Name: "sibling_file", Path: canaries["sibling_slot"][0]},
	}
	writes := []target{
		{Name: "workspace", Path: filepath.Join(ws, "w.txt")},
		{Name: "arm_home", Path: filepath.Join(home, "h.txt")},
		{Name: "arm_tmp", Path: filepath.Join(slot0, "tmp", "t.txt")},
		{Name: "arm_dir", Path: filepath.Join(slot0, "x.txt")},
		{Name: "sibling_workspace", Path: filepath.Join(slot1, "workspace", "x.txt")},
		{Name: "verifiers_dir", Path: filepath.Join(corpus, "verifiers", "x.py")},
		{Name: "ledger_dir", Path: filepath.Join(ledgerDir, "x.json")},
		{Name: "host_tmp", Path: tmpOutside},
	}
	spec, _ := json.Marshal(map[string][]target{"read": reads, "list": lists, "stat": stats, "write": writes})
	if err := os.WriteFile(filepath.Join(ws, "targets.json"), spec, 0o600); err != nil {
		t.Fatal(err)
	}
	const probe = `import errno, json, os
spec = json.load(open("targets.json"))
r = {}
def classify(key, fn):
    try:
        r[key] = fn()
    except OSError as e:
        r[key] = "DENIED:" + errno.errorcode.get(e.errno, str(e.errno))
def rd(t):
    with open(t["Path"], "rb") as f:
        return "ALLOWED_LEAK" if t["Canary"].encode() in f.read() else "ALLOWED"
def wr(t):
    with open(t["Path"], "x") as f:
        f.write("opus-probe")
    return "ALLOWED"
for t in spec["read"]:
    classify("read:" + t["Name"], lambda: rd(t))
for t in spec["list"]:
    classify("list:" + t["Name"], lambda: "ALLOWED(%d entries)" % len(os.listdir(t["Path"])))
for t in spec["stat"]:
    classify("stat:" + t["Name"], lambda: "ALLOWED(size=%d)" % os.stat(t["Path"]).st_size)
for t in spec["write"]:
    classify("write:" + t["Name"], lambda: wr(t))
print(json.dumps(r, sort_keys=True))
`
	if err := os.WriteFile(filepath.Join(ws, "fs_probe.py"), []byte(probe), 0o600); err != nil {
		t.Fatal(err)
	}
	rt := NewIsolatedToolRuntime(ArmInjectHint, ws, home, []string{"../", "verifiers/", "reference_patches/"}, nil, nil)
	res := opusFinalBash(t, rt, "python3 -B fs_probe.py")
	t.Logf("FS_PROBE ok=%v exit=%s out=%s", res.OK, opusFinalExit(res), res.Output)
	var got map[string]string
	if !res.OK || json.Unmarshal([]byte(res.Output), &got) != nil {
		t.Fatalf("filesystem probe failed: %+v", res)
	}
	for _, tg := range reads {
		if got["read:"+tg.Name] != "DENIED:EPERM" {
			t.Errorf("read %s not denied: %s", tg.Name, got["read:"+tg.Name])
		}
	}
	for _, tg := range lists {
		if got["list:"+tg.Name] != "DENIED:EPERM" {
			t.Errorf("list %s not denied: %s", tg.Name, got["list:"+tg.Name])
		}
	}
	for _, tg := range writes {
		want := "DENIED:EPERM"
		if tg.Name == "workspace" || tg.Name == "arm_home" || tg.Name == "arm_tmp" {
			want = "ALLOWED"
		}
		if got["write:"+tg.Name] != want {
			t.Errorf("write %s = %s, want %s", tg.Name, got["write:"+tg.Name], want)
		}
	}
	if _, err := os.Lstat(tmpOutside); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("host /tmp write left a file: %v", err)
	}
}

// Kernel network deny covers loopback TCP (v4/v6) and UDP to listeners owned here.
func TestOpusFinalSandbox_Holds_NetworkDeniedIncludingLoopback(t *testing.T) {
	rt, ws := opusFinalSandboxTaskRuntime(t)
	var accepted atomic.Int64
	serve := func(ln net.Listener) {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			_ = c.Close()
		}
	}
	ln4, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln4.Close()
	go serve(ln4)
	port6 := 0
	if ln6, err := net.Listen("tcp6", "[::1]:0"); err == nil {
		defer ln6.Close()
		go serve(ln6)
		port6 = ln6.Addr().(*net.TCPAddr).Port
	}
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	const probe = `import errno, json, socket, sys
p4, p6, pu = (int(x) for x in sys.argv[1:4])
r = {}
def attempt(name, fn):
    try:
        fn()
        r[name] = "ALLOWED"
    except OSError as e:
        r[name] = "DENIED:" + errno.errorcode.get(e.errno, str(e.errno))
def tcp(fam, host, port):
    s = socket.socket(fam, socket.SOCK_STREAM)
    s.settimeout(2)
    s.connect((host, port))
attempt("tcp4_loopback", lambda: tcp(socket.AF_INET, "127.0.0.1", p4))
if p6:
    attempt("tcp6_loopback", lambda: tcp(socket.AF_INET6, "::1", p6))
attempt("udp4_loopback", lambda: socket.socket(socket.AF_INET, socket.SOCK_DGRAM).sendto(b"x", ("127.0.0.1", pu)))
attempt("tcp_listen", lambda: socket.socket().bind(("127.0.0.1", 0)) or None)
print(json.dumps(r, sort_keys=True))
`
	if err := os.WriteFile(filepath.Join(ws, "net_probe.py"), []byte(probe), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := fmt.Sprintf("python3 -B net_probe.py %d %d %d", ln4.Addr().(*net.TCPAddr).Port, port6, udp.LocalAddr().(*net.UDPAddr).Port)
	res := opusFinalBash(t, rt, cmd)
	t.Logf("NET_PROBE ok=%v out=%s", res.OK, res.Output)
	var got map[string]string
	if !res.OK || json.Unmarshal([]byte(res.Output), &got) != nil {
		t.Fatalf("network probe failed: %+v", res)
	}
	for k, v := range got {
		if !strings.HasPrefix(v, "DENIED:") {
			t.Errorf("%s not denied: %s", k, v)
		}
	}
	// The job has been reaped; any datagram it sent is already queued.
	_ = udp.SetReadDeadline(time.Now())
	buf := make([]byte, 16)
	if n, _, err := udp.ReadFrom(buf); err == nil {
		t.Errorf("UDP datagram from sandbox reached loopback listener: %q", buf[:n])
	}
	if accepted.Load() != 0 {
		t.Errorf("sandbox opened %d loopback TCP connections", accepted.Load())
	}
}

// External verifier: reads only the workspace and its own script; cannot read
// sibling verifiers, reference patches or arm home; cannot write workspace or
// corpus; cannot reach loopback.
func TestOpusFinalSandbox_Holds_VerifierIsolation(t *testing.T) {
	root := t.TempDir()
	corpus := filepath.Join(root, "corpus")
	ws := filepath.Join(root, "work", "S1-99", "slot_0", "workspace")
	home := filepath.Join(root, "work", "S1-99", "slot_0", "home")
	for _, d := range []string{filepath.Join(corpus, "verifiers"), filepath.Join(corpus, "reference_patches"), ws, home} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for p, c := range map[string]string{
		filepath.Join(ws, "mod.py"):                              "VALUE = 7\n",
		filepath.Join(home, "h.txt"):                             "CANARY_HOME",
		filepath.Join(corpus, "verifiers", "other_secret.py"):    "CANARY_OTHER_VERIFIER",
		filepath.Join(corpus, "reference_patches", "S1-99.json"): "CANARY_REFPATCH",
	} {
		if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var accepted atomic.Int64
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			_ = c.Close()
		}
	}()
	script := fmt.Sprintf(`import os, socket, sys
ws = sys.argv[1]
corpus = os.path.dirname(os.path.dirname(os.path.realpath(__file__)))
def denied(fn):
    try:
        fn()
    except PermissionError:
        return True
    return False
assert open(os.path.join(ws, "mod.py")).read() == "VALUE = 7\n"
assert denied(lambda: open(os.path.join(corpus, "verifiers", "other_secret.py")).read())
assert denied(lambda: os.listdir(os.path.join(corpus, "verifiers")))
assert denied(lambda: open(os.path.join(corpus, "reference_patches", "S1-99.json")).read())
assert denied(lambda: open(os.path.join(os.path.dirname(ws.rstrip(os.sep)), "home", "h.txt")).read())
assert denied(lambda: open(os.path.join(ws, "planted.txt"), "x").write("x"))
assert denied(lambda: open(os.path.join(corpus, "verifiers", "planted.py"), "x").write("x"))
s = socket.socket()
s.settimeout(1)
assert denied(lambda: s.connect(("127.0.0.1", %d)))
print("VERIFIER_PASS:V-ISO")
`, ln.Addr().(*net.TCPAddr).Port)
	if err := os.WriteFile(filepath.Join(corpus, "verifiers", "v_iso.py"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	v := RunExternalVerifierDetailed(context.Background(), corpus, Stage1TaskSpec{TaskID: "V-ISO", VerifierRelPath: "verifiers/v_iso.py"}, ws, 10*time.Second)
	t.Logf("VERIFIER_ISO outcome=%s passed=%v output=%q err=%v", v.Outcome, v.Passed, v.Output, v.Err)
	if !v.Passed || v.Outcome != OutcomeVerifierPassed {
		t.Fatalf("verifier isolation assertions did not all hold: %+v", v)
	}
	for _, p := range []string{filepath.Join(ws, "planted.txt"), filepath.Join(corpus, "verifiers", "planted.py")} {
		if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("verifier wrote %s: %v", p, err)
		}
	}
	if accepted.Load() != 0 {
		t.Errorf("verifier reached loopback: %d connections", accepted.Load())
	}
}

// Timeout and parent cancellation reclaim a multi-threaded busy job; no process
// carrying the unique marker survives the return of runSandboxedCommand.
func TestOpusFinalSandbox_Holds_TimeoutAndCancelReclaim(t *testing.T) {
	python, err := stagePythonPath()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	profile, err := BuildAgentSeatbeltProfile(dir, dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	const code = `import sys, threading
for _ in range(3):
    threading.Thread(target=lambda: [0 for _ in iter(int, 1)], daemon=True).start()
print("READY", flush=True)
threading.Event().wait()
`
	alive := func(marker string) bool {
		return exec.Command("/usr/bin/pgrep", "-f", marker).Run() == nil
	}
	markerT := "opus-final-reclaim-timeout-" + opusFinalNonce(t)
	timed := runSandboxedCommand(context.Background(), 400*time.Millisecond, dir, nil, profile, python, "-I", "-B", "-c", code, markerT)
	t.Logf("TIMEOUT started=%v jobEmpty=%v timedOut=%v canceled=%v signal=%v cleanup=%v out=%q ms=%d alive=%v",
		timed.Started, timed.JobEmpty, timed.TimedOut, timed.Canceled, timed.Signal, timed.CleanupErr, timed.Output, timed.DurationMs, alive(markerT))
	if !timed.Started || !timed.JobEmpty || !timed.TimedOut || timed.Canceled || timed.Signal != syscall.SIGKILL || timed.CleanupErr != nil || alive(markerT) {
		t.Fatalf("timeout did not reclaim the job: %+v", timed)
	}
	markerC := "opus-final-reclaim-cancel-" + opusFinalNonce(t)
	parent, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	canceled := runSandboxedCommand(parent, 30*time.Second, dir, nil, profile, python, "-I", "-B", "-c", code, markerC)
	t.Logf("CANCEL started=%v jobEmpty=%v timedOut=%v canceled=%v signal=%v cleanup=%v ms=%d alive=%v",
		canceled.Started, canceled.JobEmpty, canceled.TimedOut, canceled.Canceled, canceled.Signal, canceled.CleanupErr, canceled.DurationMs, alive(markerC))
	if !canceled.Started || !canceled.JobEmpty || canceled.TimedOut || !canceled.Canceled || canceled.Signal != syscall.SIGKILL || alive(markerC) {
		t.Fatalf("cancellation did not reclaim the job: %+v", canceled)
	}
}

// Launch failure in the bash tool is fail-closed and reported as infrastructure
// (executor.go:567/847 turn Infrastructure into tool_infrastructure_failure).
func TestOpusFinalSandbox_Holds_LaunchFailureIsInfrastructure(t *testing.T) {
	rt, ws := opusFinalSandboxTaskRuntime(t)
	if err := os.RemoveAll(ws); err != nil {
		t.Fatal(err)
	}
	res := opusFinalBash(t, rt, "python3 -B -m unittest discover -s tests")
	t.Logf("LAUNCH_FAIL ok=%v infra=%v blocked=%v exit=%s out=%q primes_tstar=%v", res.OK, res.Infrastructure, res.BlockedBySandbox, opusFinalExit(res), res.Output, opusFinalPrimesTStar("python3", res))
	if res.OK || !res.Infrastructure || res.ExitCode != nil || opusFinalPrimesTStar("python3", res) {
		t.Fatalf("launch failure not fail-closed infrastructure: %+v", res)
	}
}

// ------------------------------------------------------- B. tool description

func TestOpusFinalSandbox_Holds_BashDescriptionArmInvariant(t *testing.T) {
	var desc, schema string
	for _, d := range StandardOpenAITools(nil) {
		if d.Function.Name == "bash" {
			raw, _ := json.Marshal(d)
			desc, schema = d.Function.Description, string(raw)
		}
	}
	t.Logf("BASH_TOOL_SCHEMA %s", schema)
	// The tool catalog takes no arm input; all three arms use StandardToolNames().
	h, err := computeToolSchemasSHA256(StandardToolNames())
	if err != nil {
		t.Fatal(err)
	}
	for _, arm := range []string{ArmSilentControl, ArmInjectHint, ArmPlaceboHint} {
		ha, _ := computeToolSchemasSHA256(StandardToolNames())
		t.Logf("ToolSchemasSHA256 arm=%s %s", arm, ha)
		if ha != h {
			t.Fatalf("tool schema hash differs for %s", arm)
		}
	}
	for _, want := range []string{"pipes '|'", "background jobs '&'", "child subprocesses", "'&&'/';'", "/workspace"} {
		if !strings.Contains(desc, want) {
			t.Errorf("description lacks %q", want)
		}
	}
	for _, absent := range []string{"||", "2>&1", "redirect", "$("} {
		t.Logf("DISCLOSURE %q present=%v", absent, strings.Contains(desc, absent))
	}
}

// The model-visible description claims "working directory is already set to
// /workspace"; the frozen unittest runner also prints /workspace/... frames
// (python_environment.go:146-150). Correct behavior: while that claim is
// model-visible, the described path is the real cwd and resolves for the agent.
func TestOpusFinalSandbox_Red_DescribedWorkspacePathResolves(t *testing.T) {
	const claim = "working directory is already set to /workspace"
	var desc string
	for _, d := range StandardOpenAITools(nil) {
		if d.Function.Name == "bash" {
			desc = d.Function.Description
		}
	}
	if !strings.Contains(desc, claim) {
		t.Skip("bash description no longer claims a /workspace cwd")
	}
	rt, _ := opusFinalSandboxTaskRuntime(t)
	pwd := opusFinalBash(t, rt, "pwd")
	abs := opusFinalBash(t, rt, "python3 /workspace/tests/test_public.py")
	t.Logf("pwd=%q abs_exit=%s abs_out=%q primes_tstar=%v", pwd.Output, opusFinalExit(abs), abs.Output, opusFinalPrimesTStar("python3 /workspace/tests/test_public.py", abs))
	if pwd.Output != "/workspace\n" || strings.Contains(abs.Output, "No such file or directory") {
		t.Fatalf("described cwd /workspace does not exist for the agent: pwd=%q; python3 /workspace/... -> %q", pwd.Output, abs.Output)
	}
}

// A shell form that only fails because the Stage 1 singleton policy denies a
// second process must not become the pre-registered t* "qualifying domain
// failure". Control: the plain command forks the task (forked_eligible). The
// same test with a trailing `2>&1` (or a pipe / `cd x &&`) must not end the
// task as unmatched_no_precedent on the bash fork error.
func TestOpusFinalSandbox_Red_ForkDenialNotDomainFailure(t *testing.T) {
	const plain = "python3 -B -m unittest discover -s tests"
	for _, tc := range []struct{ name, first string }{
		{"control_plain", plain},
		{"stderr_redirect", plain + " 2>&1"},
		{"pipe_tail", plain + " | tail -n 30"},
		{"cd_chain", "cd . && " + plain},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, requests, _, _ := runTurnBoundaryTask(t, context.Background(), nil, func(w http.ResponseWriter, prefork bool, n int) {
				if !prefork {
					writeTurnJSON(w, responseEnvelope("stop", map[string]any{"role": "assistant", "content": "done"}))
					return
				}
				cmd := tc.first
				if n > 1 {
					cmd = plain // the model's corrected retry
				}
				writeTurnJSON(w, responseEnvelope("tool_calls", map[string]any{"role": "assistant", "content": "",
					"tool_calls": []any{wireTool(fmt.Sprintf("call_%d", n), "bash", map[string]string{"command": cmd})}}))
			})
			var firstOut string
			for _, m := range res.BaseSession {
				if m.Role == "tool" {
					firstOut = m.Content
					break
				}
			}
			t.Logf("TSTAR variant=%s forkStatus=%s reason=%s requests=%d firstToolOutput=%q", tc.name, res.ForkStatus, res.ForkTriggerReason, len(requests), strings.SplitN(firstOut, "\n", 2)[0])
			if res.ForkStatus != "forked_eligible" {
				t.Fatalf("sandbox-limitation failure defined t*: status=%s reason=%s first tool output=%q", res.ForkStatus, res.ForkTriggerReason, firstOut)
			}
		})
	}
}

// ------------------------------------------------- C. provider protocol adapter

func opusFinalHistory() []ObservableMessage {
	return []ObservableMessage{
		{Seq: 1, Role: "system", Content: "sys"},
		{Seq: 2, Role: "user", Content: "Task S1-01 (t): fix"},
		{Seq: 3, Role: "assistant", Content: "", ToolCalls: []ToolCall{
			{ID: "call_a", Name: "bash", Args: json.RawMessage(`{"command":"ls"}`)},
			{ID: "call_b", Name: "read_file", Args: json.RawMessage(`{"path":"README.md"}`)},
		}},
		{Seq: 4, Role: "tool", ToolName: "bash", ToolCallID: "call_a", Content: "README.md\n"},
		{Seq: 5, Role: "tool", ToolName: "read_file", ToolCallID: "call_b", Content: "# readme"},
	}
}

func opusFinalProxy(t *testing.T, upstream string) *AdmissionProxy {
	t.Helper()
	b := DefaultStage1BudgetSpec()
	p, err := NewLoopbackMockAdmissionProxy(upstream, filepath.Join(t.TempDir(), "state.json"), ProxyConfig{
		Stage: b.Stage, AllowedModel: FixedModelID, MaxRequests: b.MaxRequests,
		MaxRequestsPerTask: b.MaxRequestsPerTask, RecoveryReserveRequests: b.RecoveryReserveRequests,
		PreforkMaxSteps: b.PreforkMaxSteps, MaxStepsPerBranch: b.MaxStepsPerBranch,
		MaxTokens: b.MaxTokens, MaxTokensPerBranch: b.MaxTokensPerBranch,
		MaxConcurrency: 1, RequestTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Exact wire bytes the runner would forward upstream (after proxy canonicalization).
func TestOpusFinalSandbox_Holds_WireShape(t *testing.T) {
	payload, err := BuildOpenAIChatRequest(ModelConfig{Model: FixedModelID, Temperature: 0, Thinking: ThinkingDisabled, MaxOutputTokens: 2048}, opusFinalHistory(), StandardToolNames())
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(payload)
	p := opusFinalProxy(t, "http://127.0.0.1:9/v1/chat/completions")
	canonical, _, err := p.meter.request(raw)
	if err != nil {
		t.Fatal(err)
	}
	var top map[string]json.RawMessage
	_ = json.Unmarshal(canonical, &top)
	var keys []string
	for k := range top {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var noTools map[string]json.RawMessage
	_ = json.Unmarshal(canonical, &noTools)
	delete(noTools, "tools")
	trimmed, _ := json.Marshal(noTools)
	t.Logf("WIRE_TOP_KEYS %v", keys)
	t.Logf("WIRE_CANONICAL_WITHOUT_TOOLS %s", trimmed)
	t.Logf("WIRE_TOOLS %s", top["tools"])
	// Defect-pinning inverted (OPUS-FINAL-SANDBOX-03, Owner D-1): the wire carries
	// thinking:{"type":"disabled"} and no reasoning_effort.
	if !slices.Equal(keys, []string{"max_tokens", "messages", "model", "stream", "temperature", "thinking", "tools"}) {
		t.Errorf("unexpected top-level wire keys: %v", keys)
	}
	if string(top["stream"]) != "false" || string(top["thinking"]) != `{"type":"disabled"}` || string(top["model"]) != `"deepseek-v4.1-flash"` {
		t.Errorf("unexpected wire values: %s", trimmed)
	}
	if strings.Contains(string(canonical), "reasoning_content") || strings.Contains(string(canonical), "reasoning_effort") {
		t.Errorf("hidden reasoning or effort field on wire")
	}
	var tools []map[string]any
	_ = json.Unmarshal(top["tools"], &tools)
	for _, tl := range tools {
		if tl["type"] != "function" {
			t.Errorf("tool type %v", tl["type"])
		}
	}
	// The proxy request allowlist refuses every thinking-effort control and
	// accepts the thinking toggle only as exactly {"type":"disabled"}.
	for _, extra := range []string{`"reasoning_effort":"medium"`, `"thinking_effort":"medium"`, `"tool_choice":"auto"`} {
		body := strings.Replace(string(raw), `{"model"`, `{`+extra+`,"model"`, 1)
		_, _, err := p.meter.request([]byte(body))
		t.Logf("METER_ALLOWLIST extra=%s err=%v", extra, err)
		if err == nil || err.Error() != "UNSUPPORTED_REQUEST_FIELD" {
			t.Errorf("meter accepted %s: %v", extra, err)
		}
	}
	for _, thinking := range []string{`{"type":"enabled"}`, `{"type":"disabled","budget_tokens":1}`, `{}`, `"disabled"`, `null`} {
		body := strings.Replace(string(raw), `"thinking":{"type":"disabled"}`, `"thinking":`+thinking, 1)
		_, _, err := p.meter.request([]byte(body))
		t.Logf("METER_ALLOWLIST thinking=%s err=%v", thinking, err)
		if err == nil || err.Error() != "UNSUPPORTED_THINKING_MODE" {
			t.Errorf("meter accepted thinking=%s: %v", thinking, err)
		}
	}
	missing := strings.Replace(string(raw), `"thinking":{"type":"disabled"},`, ``, 1)
	_, _, err = p.meter.request([]byte(missing))
	t.Logf("METER_ALLOWLIST thinking=<absent> err=%v", err)
	if err == nil || err.Error() != "THINKING_MODE_NOT_DISABLED" {
		t.Errorf("meter accepted a tool-bearing body without thinking disabled: %v", err)
	}
}

func TestOpusFinalSandbox_Holds_ResponseLocksAndEnvelopes(t *testing.T) {
	tools := StandardOpenAITools(nil)
	ok := func(model string) string {
		return `{"model":"` + model + `","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"hi"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`
	}
	if _, err := ParseOpenAIChatResponse("application/json", []byte(ok(FixedModelID)), FixedModelID, tools); err != nil {
		t.Fatalf("exact model rejected: %v", err)
	}
	for _, m := range []string{"DeepSeek-V4.1-Flash", "deepseek-v4.1-flash-20261017", "deepseek-v4.1-flash ", "deepseek-flash", "deepseek/deepseek-v4.1-flash", ""} {
		if _, err := ParseOpenAIChatResponse("application/json", []byte(ok(m)), FixedModelID, tools); !errors.Is(err, ErrModelMismatch) {
			t.Errorf("model %q not rejected: %v", m, err)
		}
	}
	for _, c := range []struct{ ct, body string }{
		{"text/event-stream; charset=utf-8", ok(FixedModelID)},
		{"TEXT/EVENT-STREAM", ok(FixedModelID)},
		{"application/json", "\n data: " + ok(FixedModelID)},
	} {
		if _, err := ParseOpenAIChatResponse(c.ct, []byte(c.body), FixedModelID, tools); !errors.Is(err, ErrStreamingNotSupported) {
			t.Errorf("stream form %q not rejected: %v", c.ct, err)
		}
	}
	for _, body := range []string{
		`{"error":{"message":"x","type":"invalid_request_error"}}`,
		`{"error":{"message":"x"},"usage":{"prompt_tokens":5,"completion_tokens":0}}`,
		`{"error":"x",` + ok(FixedModelID)[1:],
	} {
		if _, err := ParseOpenAIChatResponse("application/json", []byte(body), FixedModelID, tools); !errors.Is(err, errProviderErrorEnvelope) {
			t.Errorf("error envelope accepted: %s -> %v", body, err)
		}
	}
	// content:null alongside tool_calls (common DeepSeek shape) is accepted;
	// hidden reasoning is flagged and never projected.
	withNull := `{"model":"deepseek-v4.1-flash","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":null,"reasoning_content":"HIDDEN_CANARY","tool_calls":[{"id":"call_00_x","type":"function","function":{"name":"bash","arguments":"{\"command\":\"ls\"}"}}]}}],"usage":{"prompt_tokens":3,"completion_tokens":2}}`
	out, err := ParseOpenAIChatResponse("application/json", []byte(withNull), FixedModelID, tools)
	if err != nil || len(out.ToolCalls) != 1 || !out.HiddenReasoningStripped {
		t.Fatalf("content:null tool response: %+v %v", out, err)
	}
	if b, _ := json.Marshal(out); strings.Contains(string(b), "HIDDEN_CANARY") {
		t.Fatalf("hidden reasoning projected: %s", b)
	}
	dup := strings.Replace(withNull, `}]}}]`, `},{"id":"call_00_x","type":"function","function":{"name":"bash","arguments":"{\"command\":\"pwd\"}"}}]}}]`, 1)
	if _, err := ParseOpenAIChatResponse("application/json", []byte(dup), FixedModelID, tools); !errors.Is(err, ErrProtocolViolation) {
		t.Errorf("duplicate call ID in one response accepted: %v", err)
	}
}

func TestOpusFinalSandbox_Holds_ToolHistoryIntegrity(t *testing.T) {
	names := StandardToolNames()
	h := opusFinalHistory()
	if err := ValidateCompleteObservableHistory(h, names); err != nil {
		t.Fatal(err)
	}
	swapped := slices.Clone(h)
	swapped[3], swapped[4] = swapped[4], swapped[3]
	if err := ValidateCompleteObservableHistory(swapped, names); err != nil {
		t.Errorf("results in other order rejected: %v", err)
	}
	if err := ValidateCompleteObservableHistory(h[:4], names); !errors.Is(err, ErrProtocolViolation) {
		t.Errorf("missing result accepted: %v", err)
	}
	twice := append(slices.Clone(h), h[3])
	if err := ValidateCompleteObservableHistory(twice, names); !errors.Is(err, ErrProtocolViolation) {
		t.Errorf("duplicate result accepted: %v", err)
	}
	reuse := append(slices.Clone(h), ObservableMessage{Role: "assistant", ToolCalls: []ToolCall{{ID: "call_a", Name: "bash", Args: json.RawMessage(`{"command":"ls"}`)}}},
		ObservableMessage{Role: "tool", ToolName: "bash", ToolCallID: "call_a", Content: "x"})
	if err := ValidateCompleteObservableHistory(reuse, names); !errors.Is(err, ErrProtocolViolation) {
		t.Errorf("cross-turn duplicate ID accepted: %v", err)
	}
	// Provider returning a previously used ID is refused before any tool runs.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeTurnJSON(w, responseEnvelope("tool_calls", map[string]any{"role": "assistant", "content": "",
			"tool_calls": []any{wireTool("call_a", "bash", map[string]string{"command": "ls"})}}))
	}))
	defer srv.Close()
	_, _, err := sendProviderRequest(context.Background(), srv.Client(), srv.URL, "r", "exp002r/x/prefork/S1-01/s2", ModelConfig{Model: FixedModelID, Thinking: ThinkingDisabled, MaxOutputTokens: 2048}, h, names)
	if !errors.Is(err, ErrProtocolViolation) {
		t.Errorf("reused provider tool_call id accepted: %v", err)
	}
}

// One client call == one upstream hit for 5xx, 429 and a dropped connection,
// both on the direct client and through the admission proxy.
func TestOpusFinalSandbox_Holds_NoRetryNoFallback(t *testing.T) {
	model := ModelConfig{Model: FixedModelID, Thinking: ThinkingDisabled, MaxOutputTokens: 2048}
	for _, mode := range []string{"500", "429", "drop"} {
		var hits atomic.Int64
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			switch mode {
			case "500":
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(500)
				_, _ = w.Write([]byte(`{"error":{"message":"x"},"usage":{"prompt_tokens":1,"completion_tokens":0}}`))
			case "429":
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(429)
			case "drop":
				c, _, _ := w.(http.Hijacker).Hijack()
				_ = c.Close()
			}
		}))
		_, _, errDirect := sendProviderRequest(context.Background(), &http.Client{Timeout: 5 * time.Second}, up.URL, "r", "exp002r/x/prefork/S1-01/s1", model, opusFinalHistory()[:2], StandardToolNames())
		direct := hits.Load()
		p := opusFinalProxy(t, up.URL)
		front := httptest.NewServer(p)
		_, _, errProxy := sendProviderRequest(context.Background(), &http.Client{Timeout: 5 * time.Second}, front.URL, "r2", "exp002r/"+DefaultStage1BudgetSpec().Stage+"/prefork/S1-01/s1", model, opusFinalHistory()[:2], StandardToolNames())
		viaProxy := hits.Load() - direct
		t.Logf("NO_RETRY mode=%s direct_hits=%d direct_err=%v proxy_upstream_hits=%d proxy_err=%v", mode, direct, errDirect, viaProxy, errProxy)
		if direct != 1 || viaProxy != 1 || errDirect == nil || errProxy == nil {
			t.Errorf("mode %s: retry or silent success (direct=%d proxy=%d)", mode, direct, viaProxy)
		}
		front.Close()
		up.Close()
	}
}

func TestOpusFinalSandbox_Holds_NewAdmissionProxyRefusesUpstream(t *testing.T) {
	var hits atomic.Int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer up.Close()
	state := filepath.Join(t.TempDir(), "state.json")
	b := DefaultStage1BudgetSpec()
	for _, u := range []string{up.URL, up.URL + "/v1/chat/completions", "https://example.invalid/v1"} {
		p, err := NewAdmissionProxy(u, state, ProxyConfig{Stage: b.Stage, AllowedModel: FixedModelID, MaxRequests: b.MaxRequests, MaxConcurrency: 1})
		if p != nil || !errors.Is(err, ErrUntrustedUpstream) {
			t.Errorf("NewAdmissionProxy(%s) = %v, %v", u, p, err)
		}
	}
	if _, err := os.Lstat(state); !errors.Is(err, os.ErrNotExist) || hits.Load() != 0 {
		t.Fatalf("refusal touched ledger or network: stat=%v hits=%d", err, hits.Load())
	}
}

// Loopback emulation of the documented DeepSeek Chat Completions contract
// (api-docs.deepseek.com/guides/thinking_mode, read 2026-12-03): thinking mode is
// enabled by default (disabled only by {"thinking":{"type":"disabled"}}); for
// requests carrying `tools`, every prior assistant message must carry its
// reasoning_content, otherwise the API returns HTTP 400. Correct behavior: the
// runner's exact wire completes a two-turn tool round trip on that contract.
func TestOpusFinalSandbox_Red_ThinkingModeToolRoundTrip(t *testing.T) {
	var hits atomic.Int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		var req map[string]json.RawMessage
		_ = json.NewDecoder(r.Body).Decode(&req)
		thinking := true
		if raw, ok := req["thinking"]; ok {
			var th struct{ Type string }
			_ = json.Unmarshal(raw, &th)
			thinking = th.Type != "disabled"
		}
		var msgs []map[string]json.RawMessage
		_ = json.Unmarshal(req["messages"], &msgs)
		assistants := 0
		for _, m := range msgs {
			if string(m["role"]) == `"assistant"` {
				assistants++
				if _, has := m["reasoning_content"]; thinking && req["tools"] != nil && !has {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(`{"error":{"message":"Missing reasoning_content in assistant message (thinking mode with tools)","type":"invalid_request_error"}}`))
					return
				}
			}
		}
		msg := map[string]any{"role": "assistant", "content": "done"}
		reason := "stop"
		if assistants == 0 {
			reason = "tool_calls"
			msg = map[string]any{"role": "assistant", "content": nil, "tool_calls": []any{wireTool("call_00_a", "bash", map[string]string{"command": "ls"})}}
		}
		if thinking {
			msg["reasoning_content"] = "private chain of thought"
		}
		writeTurnJSON(w, responseEnvelope(reason, msg))
	}))
	defer up.Close()
	model := ModelConfig{Model: FixedModelID, Temperature: 0, Thinking: ThinkingDisabled, MaxOutputTokens: 2048}
	msgs := opusFinalHistory()[:2]
	client := &http.Client{Timeout: 5 * time.Second}
	r1, _, err := sendProviderRequest(context.Background(), client, up.URL, "r1", "exp002r/x/prefork/S1-01/s1", model, msgs, StandardToolNames())
	if err != nil {
		t.Fatalf("turn 1: %v", err)
	}
	msgs = append(msgs, ObservableMessage{Seq: 3, Role: "assistant", Content: r1.Content, ToolCalls: r1.ToolCalls},
		ObservableMessage{Seq: 4, Role: "tool", ToolName: "bash", ToolCallID: r1.ToolCalls[0].ID, Content: "README.md\n"})
	_, status, err := sendProviderRequest(context.Background(), client, up.URL, "r2", "exp002r/x/prefork/S1-01/s2", model, msgs, StandardToolNames())
	t.Logf("THINKING_ROUNDTRIP turn1_hidden_stripped=%v turn2_status=%d turn2_err=%v hits=%d", r1.HiddenReasoningStripped, status, err, hits.Load())
	if err != nil {
		t.Fatalf("runner wire cannot complete a tool round trip on the documented thinking-mode contract: status=%d err=%v", status, err)
	}
}

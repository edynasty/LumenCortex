"""CI receipt collection for one frozen ordinary HB02-A slot. No local execution in prep."""
import datetime
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import shutil
import subprocess
import time
from urllib.parse import urlencode

C1 = "1cd44291acb9d66ff15bdbe2fe481cb87e0cc6f9"
C1_TREE = "5883463c4fd562b4f1367e6c3a0843daba75e41f"
C2 = "f46065fa0d1b84a02976ece021445994704045e7"
C2_TREE = "1800390131ab96f0d4a22cced8c5c547fe167d3d"
REPO = "edynasty/LumenCortex"
REPO_ID = "1336806354"
WORKFLOW_ID = 363094615
REF = "qualification/core-v9-ta4-hb02-a-native-redacted-20261215"
WORKFLOW_PATH = ".github/workflows/go-runtime.yml"
CARRIER_PATHS = [
    ".github/actions/ta4-hb02-a/action.yml",
    ".github/actions/ta4-hb02-a/collect.py",
    WORKFLOW_PATH,
]
TEST_BLOBS = {
    "host/p1c_lifecycle_test.go": "8c3e91ad1d6de7e7ae06c83a13784805d504f37e",
    "host/harness_test.go": "93696e11e5d49e85375300d67947f852fbd9e8d8",
}
SLOTS = {
    "linux-normal": ("linux", "Linux", "ubuntu-26.04", "Normal"),
    "linux-race": ("linux", "Linux", "ubuntu-26.04", "Race"),
    "windows-normal": ("windows", "Windows", "windows-2022", "Normal"),
}
TEST = "TestReceiptSurvivesFirstLookupAfterSuccessorAndDeletion"
PACKAGE = "github.com/edynasty/LumenCortex/host"
env = os.environ
root = Path(env["GITHUB_WORKSPACE"]).resolve()
tested = root / "hb02-tested-c2"
tmp = Path(env["RUNNER_TEMP"]).resolve()
out = tmp / "hb02-a-evidence"
out.mkdir(exist_ok=False)

def utc():
    return datetime.datetime.now(datetime.timezone.utc).isoformat()

def write_json(name, value):
    (out / name).write_text(json.dumps(value, indent=2, sort_keys=True) + "\n",
                            encoding="utf-8")

def require(check, reason):
    if not check:
        raise RuntimeError(reason)

safe = {key: env[key] for key in (
    "PATH", "SYSTEMROOT", "SystemRoot", "SystemDrive", "COMSPEC", "ComSpec",
    "PATHEXT", "WINDIR", "ProgramFiles", "ProgramFiles(x86)", "ProgramData",
    "GIT_CONFIG_COUNT", "GIT_CONFIG_KEY_0", "GIT_CONFIG_VALUE_0",
) if key in env}
safe.update(LC_ALL="C", TZ="UTC", GIT_TERMINAL_PROMPT="0",
            GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull)

def git(where, *args):
    return subprocess.check_output(["git", "-C", str(where), *args],
                                   env=safe, stderr=subprocess.STDOUT,
                                   timeout=20).decode("utf-8").strip()

def source_identity():
    rec = {
        "c2_and_all_parents": git(tested, "rev-list", "--parents", "-n", "1", "HEAD"),
        "c2_tree": git(tested, "rev-parse", "HEAD^{tree}"),
        "c1_tree": git(tested, "rev-parse", C1 + "^{tree}"),
        "porcelain": git(tested, "status", "--porcelain=v1", "--untracked-files=all"),
        "blobs": {name: [git(tested, "rev-parse", "HEAD:" + name),
                         git(tested, "hash-object", "--no-filters", "--", name)]
                  for name in TEST_BLOBS},
    }
    return rec

def check_source(rec):
    require(rec["c2_and_all_parents"] == C2 + " " + C1, "wrong C2/C1 ancestry")
    require(rec["c2_tree"] == C2_TREE and rec["c1_tree"] == C1_TREE, "wrong C2/C1 tree")
    require(rec["porcelain"] == "", "C2 worktree not clean")
    require(all(pair == [TEST_BLOBS[name]] * 2 for name, pair in rec["blobs"].items()),
            "test fixture bytes differ from frozen blobs")

def api(endpoint):
    result = subprocess.run(["gh", "api", "--method", "GET", f"repos/{REPO}/actions/{endpoint}"],
                            text=True, capture_output=True, timeout=20,
                            env={**safe, "GH_TOKEN": env["GH_TOKEN"]})
    require(result.returncode == 0, f"read-only GitHub API query failed ({result.returncode})")
    return json.loads(result.stdout)

def bind_remote(meta):
    rid = meta["run_id"]
    query = urlencode({"event": "workflow_dispatch", "branch": REF, "per_page": 10})
    result = api(f"workflows/{WORKFLOW_ID}/runs?{query}")
    require(result["total_count"] == 1 and len(result["workflow_runs"]) == 1,
            "not the unique one-time workflow dispatch on this branch")
    run = result["workflow_runs"][0]
    keys = ("id", "run_attempt", "workflow_id", "event", "head_sha", "head_branch", "status",
            "created_at", "html_url")
    run_rec = {key: run.get(key) for key in keys}
    run_rec["actor"] = (run.get("actor") or {}).get("login")
    run_rec["triggering_actor"] = (run.get("triggering_actor") or {}).get("login")
    write_json("run-api.json", run_rec)
    require(run["id"] == rid and run["run_attempt"] == 1 and run["workflow_id"] == WORKFLOW_ID
            and run["event"] == "workflow_dispatch" and run["head_branch"] == REF
            and run["head_sha"] == meta["head_sha"] and run_rec["actor"] and run_rec["triggering_actor"],
            "API run binding mismatch")
    for _ in range(5):  # Poll metadata only, never retry behavior.
        reply = api(f"runs/{rid}/attempts/1/jobs?per_page=12")
        found = [job for job in reply["jobs"] if job["name"] == "hb02-a-" + meta["slot"]]
        require(len(found) <= 1, "duplicate numerical job claiming the approved slot")
        if found and found[0].get("runner_name"):
            job = found[0]
            break
        time.sleep(2)
    else:
        raise RuntimeError("current bound numerical job is missing")
    job_rec = {key: job.get(key) for key in (
        "id", "run_id", "run_attempt", "head_sha", "name", "runner_id",
        "runner_name", "runner_group_id", "runner_group_name", "labels", "started_at", "html_url",
    )}
    write_json("job-api.json", job_rec)
    require(job_rec["run_id"] == rid and job_rec["run_attempt"] == 1
            and job_rec["head_sha"] == meta["head_sha"]
            and job_rec["runner_name"] == meta["runner_name"]
            and meta["runner_label"] in job_rec["labels"], "API job binding mismatch")

def capture(label, command, process_env, timeout):
    rec = {"argv": [str(x) for x in command], "cwd": str(tested), "started_at": utc(),
           "exit_code": None, "timeout_seconds": timeout}
    write_json(label + ".invocation.json", rec)
    stdout = out / ("raw.jsonl" if label == "test" else label + ".stdout")
    stderr = out / (label + ".stderr")
    try:
        with stdout.open("xb") as so, stderr.open("xb") as se:
            result = subprocess.run(command, stdout=so, stderr=se, cwd=tested,
                                    env=process_env, timeout=timeout, check=False)
            rec["exit_code"] = result.returncode
    except (subprocess.TimeoutExpired, OSError) as error:
        rec["exception_type"] = type(error).__name__
    finally:
        rec["ended_at"] = utc()
        write_json(label + ".exit.json", rec)
    return rec

def census():
    got = []
    text = (out / "raw.jsonl").read_bytes()
    for row, line in enumerate(text.splitlines(), 1):
        entry = json.loads(line)
        require(entry.get("Package") == PACKAGE, "unexpected Go event package")
        require(entry.get("Test", TEST) == TEST, "unexpected executed test or subtest")
        action = entry["Action"]
        require(action in {"start", "run", "output", "pass"}, "unexpected Go event action")
        if action in {"start", "run", "pass"}:
            got.append({"line": row, "action": action, "test": entry.get("Test")})
    pattern = b"DATA RACE"
    require(pattern not in text and pattern not in (out / "test.stderr").read_bytes(),
            "Race diagnostic present")
    require([(item["action"], item["test"]) for item in got] ==
            [("start", None), ("run", TEST), ("pass", TEST), ("pass", None)],
            "exact single passing test/package terminal sequence missing")
    return dict(events=len(text.splitlines()), terminals=got, skips=0, failures=0,
                race_diagnostics=0)

def main():
    slot = env["HB02_SLOT"]
    goos, runner_os, label, mode = SLOTS[slot]
    head = env["GITHUB_SHA"]
    # Event inputs are never put in a shell step environment or dumped. Reject
    # invalid input before writing identity fields, with no rejected-value echo.
    payload = json.loads(Path(env["GITHUB_EVENT_PATH"]).read_bytes())
    inputs = payload.get("inputs")
    require(isinstance(inputs, dict) and set(inputs) == {"candidate_sha", "public_correlation"},
            "wrong dispatch input schema")
    binding = inputs["candidate_sha"]
    correlation = inputs["public_correlation"]
    require(re.fullmatch("[a-f0-9]{40}", head) and binding == C2 + ":" + head,
            "missing exact carrier SHA or dispatch identity")
    require(isinstance(correlation, str) and
            re.fullmatch(r"hb02pub1-[a-f0-9]{64}", correlation) is not None,
            "invalid public correlation format")
    # Never treat correlation as authorization; approval/actor binding is
    # established by the private operator and reviewed outside public CI.
    meta = {
        "repository": env["GITHUB_REPOSITORY"], "repository_id": env["GITHUB_REPOSITORY_ID"],
        "event": env["GITHUB_EVENT_NAME"], "git_ref": env["GITHUB_REF"], "head_sha": head,
        "workflow_sha": env["GITHUB_WORKFLOW_SHA"], "workflow_ref": env["GITHUB_WORKFLOW_REF"],
        "workflow_id": WORKFLOW_ID, "run_attempt": int(env["GITHUB_RUN_ATTEMPT"]),
        "run_id": int(env["GITHUB_RUN_ID"]), "actor": env["GITHUB_ACTOR"],
        "triggering_actor": env["GITHUB_TRIGGERING_ACTOR"],
        "public_correlation": correlation, "dispatch_binding": binding,
        "slot": slot, "mode": mode, "runner_name": env["RUNNER_NAME"], "runner_label": label,
        "runner_os": env["RUNNER_OS"], "runner_arch": env["RUNNER_ARCH"],
        "runner_environment": env["RUNNER_ENVIRONMENT"], "image_version": env.get("ImageVersion"),
        "image_os": env.get("ImageOS"), "platform": platform.platform(), "machine": platform.machine(),
        "record_started_at": utc(), "c1": C1, "c1_tree": C1_TREE, "c2": C2, "c2_tree": C2_TREE,
    }
    write_json("identity-and-dispatch.json", meta)
    require(meta["repository"] == REPO and meta["repository_id"] == REPO_ID
            and meta["event"] == "workflow_dispatch" and meta["git_ref"] == "refs/heads/" + REF
            and meta["workflow_sha"] == head and meta["run_attempt"] == 1
            and meta["workflow_ref"] == f"{REPO}/{WORKFLOW_PATH}@refs/heads/{REF}"
            and meta["dispatch_binding"] == C2 + ":" + head, "dispatch/ref identity mismatch")
    require(meta["runner_os"] == runner_os and meta["runner_arch"] == "X64"
            and meta["machine"].lower() in {"amd64", "x86_64"}
            and platform.system() == runner_os and meta["runner_environment"] == "github-hosted"
            and meta["image_version"], "not the pinned native hosted platform")
    require(git(root, "rev-list", "--parents", "-n", "1", "HEAD") == head + " " + C2,
            "carrier is not the exact head with sole C2 parent")
    require(git(root, "diff", "--name-only", C2, head).splitlines() == CARRIER_PATHS,
            "carrier changed unexpected paths")
    require(git(root, "status", "--porcelain=v1", "--untracked-files=no") == "",
            "carrier tracked working tree dirty")
    write_json("transport.json", {
        "commit": head, "sole_parent": C2, "tree": git(root, "rev-parse", "HEAD^{tree}"),
        "paths": {name: {"blob": git(root, "rev-parse", "HEAD:" + name),
                         "sha256": hashlib.sha256((root / name).read_bytes()).hexdigest()}
                  for name in CARRIER_PATHS},
    })
    pre = source_identity()
    write_json("candidate-pre.json", pre)
    check_source(pre)
    bind_remote(meta)

    state = tmp / "hb02-a-state"
    state.mkdir(exist_ok=False)
    for directory in ("home", "tmp", "build", "mod", "config", "data", "cache"):
        (state / directory).mkdir()
    safe.update(HOME=str(state / "home"), USERPROFILE=str(state / "home"),
                TMPDIR=str(state / "tmp"), TMP=str(state / "tmp"), TEMP=str(state / "tmp"),
                XDG_CONFIG_HOME=str(state / "config"), XDG_DATA_HOME=str(state / "data"),
                XDG_CACHE_HOME=str(state / "cache"), GOCACHE=str(state / "build"),
                GOMODCACHE=str(state / "mod"), GOENV="off", GOTOOLCHAIN="local", GOWORK="off",
                GOAUTH="off", GOVCS="*:off", GOTELEMETRY="off", CGO_ENABLED="1",
                GOFLAGS="-mod=readonly", GOPROXY="https://proxy.golang.org", GOSUMDB="sum.golang.org")
    go = shutil.which("go", path=safe["PATH"])
    gcc = shutil.which("gcc", path=safe["PATH"])
    require(go and gcc, "pinned setup-go or native hosted GCC missing")
    safe.update(CC=gcc)
    write_json("toolchain.json", {
        "go_binary": go, "go_sha256": hashlib.sha256(Path(go).read_bytes()).hexdigest(),
        "cc_binary": gcc,
    })
    require(capture("go-env", [go, "env", "-json", "GOVERSION", "GOOS", "GOARCH", "GOHOSTOS",
                               "GOHOSTARCH", "GOTOOLCHAIN", "CGO_ENABLED", "CC"], safe, 20)["exit_code"] == 0,
            "Go preflight failed")
    g = json.loads((out / "go-env.stdout").read_bytes())
    require(g["GOVERSION"] == "go1.27.4" and g["CGO_ENABLED"] == "1"
            and g["GOOS"] == g["GOHOSTOS"] == goos and g["GOARCH"] == g["GOHOSTARCH"] == "amd64"
            and g["GOTOOLCHAIN"] == "local" and g["CC"] == gcc, "wrong actual native Go/CGO/compiler")
    require(capture("compiler", [gcc, "--version"], safe, 20)["exit_code"] == 0,
            "native compiler version missing")
    require(capture("compiler-target", [gcc, "-dumpmachine"], safe, 20)["exit_code"] == 0,
            "native compiler target missing")
    triplet = (out / "compiler-target.stdout").read_text(encoding="ascii").strip().lower()
    require(triplet.startswith("x86_64-") and
            ("mingw" in triplet if goos == "windows" else "linux" in triplet),
            "mismatched compiler target")
    require(capture("modules-download", [go, "mod", "download"], safe, 120)["exit_code"] == 0,
            "frozen module fetch failed")
    safe.update(GOPROXY="off", GOSUMDB="off")
    require(capture("modules-verify", [go, "mod", "verify"], safe, 30)["exit_code"] == 0,
            "frozen module verify failed")
    before_test = source_identity()
    write_json("candidate-before-test.json", before_test)
    check_source(before_test)
    # No GH/API/provider credentials in the test environment. Go dependency resolution is offline.
    write_json("test-environment.json", {
        "policy": "explicit-allowlist-no-github-credentials-or-provider-environment",
        "go_settings": {k: safe[k] for k in (
            "GOENV", "GOTOOLCHAIN", "GOWORK", "GOAUTH", "GOVCS", "GOTELEMETRY",
            "CGO_ENABLED", "GOFLAGS", "GOPROXY", "GOSUMDB",
        )},
        "fresh_hosted_temp_home_and_caches": True,
    })
    argv = [go, "test"] + (["-race"] if mode == "Race" else [])
    argv += ["-count=1", "-json", "-run", "^" + TEST + "$", "./host"]
    result = capture("test", argv, safe, 720)
    post = source_identity()
    write_json("candidate-post.json", post)
    check_source(post)
    require(result["exit_code"] == 0, "single authorized test command failed; preserve and stop")
    reconciled = census()
    write_json("reconciliation.json", {"collector_verdict": "execution-originals-consistent",
                                       "status_not_independent_acceptance": True, **reconciled})

status = "HOLD"
try:
    main()
    status = "EXECUTION_ORIGINALS_ONLY"
finally:
    write_json("collection-status.json", {"status": status, "finished_at": utc(),
                                          "test_invoked": (out / "test.exit.json").exists()})
    files = sorted(path for path in out.iterdir() if path.is_file())
    with (out / "SHA256SUMS").open("x", encoding="utf-8", newline="\n") as sums:
        for path in files:
            sums.write(f"{hashlib.sha256(path.read_bytes()).hexdigest()}  {path.name}\n")

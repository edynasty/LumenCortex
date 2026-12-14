#!/usr/bin/env python3
"""Owner-designated custodian CI collector for Unified Core v9 Item 1 (02-linux-std-l2).

Strict read-only test execution against exact frozen candidate C2 (f46065fa) / C1 (1cd44291).
Does NOT modify candidate code, test assertions, thresholds, or host security settings.
Always seals captured originals and SHA256SUMS prior to exit, including on failure/HOLD.
"""

from __future__ import annotations

import hashlib
import json
import os
import platform
import secrets
import shutil
import stat
import subprocess
import sys
import time
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

EXPECTED_C2_COMMIT = "f46065fa0d1b84a02976ece021445994704045e7"
EXPECTED_C2_TREE = "1800390131ab96f0d4a22cced8c5c547fe167d3d"
EXPECTED_C1_COMMIT = "1cd44291acb9d66ff15bdbe2fe481cb87e0cc6f9"
EXPECTED_C1_TREE = "5883463c4fd562b4f1367e6c3a0843daba75e41f"
EXPECTED_GO_PREFIX = "go version go1.27.4 "
CONTROLLED_SPEC_SHA256 = "4a25323b8c69d1fedeb4b21f77cbfcb79ad772c4c3f4defc88680f479ab668e7"

EXCLUDED_PROD_ONLY_TESTS = [
    "TestCallerIsolationGate",
    "TestRequireCallerIsolationFailsClosed",
    "TestRequireCallerIsolationRunsOnAnIsolatedHost",
]

# Unconditional GOOS!=darwin platform guard verified at evalruntime/xreview_process_targeted_test.go:132-134.
# Still executed unmodified in evalruntime-s3-normal and evalruntime-s3-race so the raw skip event is preserved;
# explicitly NOT credited as a Linux PASS (symmetric to TestOpusLinuxRunSocketIsolation on Darwin L2).
EXPECTED_NON_LINUX_DARWIN_ONLY_SKIPS: dict[str, str] = {
    "TestXReviewProgramAndKernelCannotSignalEachOther": "Seatbelt signal scoping is macOS-specific",
}

NORMAL_BATCHES: list[dict[str, Any]] = [
    {
        "id": "normal/evalruntime-s3-normal",
        "pkg": "./evalruntime",
        "mode": "normal",
        "timeout": "15m",
        "tests": [
            "TestLinuxBoundaryObservesOwnedWorkerAndRejectsSameUID",
            "TestLinuxBoundaryProcControlMounts",
            "TestLinuxBoundaryRefusesCellBeforeSideEffects",
            "TestLinuxCPUQuotaThrottlesWholeTree",
            "TestLinuxCellCPUUsageExcludesPreviousCells",
            "TestLinuxInterruptKeepsTheSandboxAndStopsChildren",
            "TestLinuxMemoryLimitBindsDescendants",
            "TestLinuxMemoryLimitIsHardAcrossRestarts",
            "TestLinuxMemoryLimitIsPerWorker",
            "TestLinuxWorkerCgroupBoundsTheWholeTree",
            "TestLinuxWorkersFailClosedWithoutCgroup",
            "TestLinuxBubblewrapPathMustBeRootControlled",
            "TestLinuxBubblewrapPathRunsTheNamedBinary",
            "TestCellCannotSignalAnotherKernel",
            "TestOpusLinuxRunSocketIsolation",
            "TestOpusPluginExecutableDoesNotGrantParentRead",
            "TestOpusResetClearsHomeAndTemporaryState",
            "TestOpusSandboxDeniesUnrelatedDirectoryListing",
            "TestResetClearsTheWholeKernelDirectory",
            "TestSandboxSignalsStayInsideTheSandbox",
            "TestLinuxWorkerStartDescriptorExhaustionRemovesLeaf",
            "TestLinuxWorkerStartFailureRollsBack",
            "TestLinuxRuntimeRootUnderPrivateTmp",
            "TestXReviewProgramAndKernelCannotSignalEachOther",
        ],
    },
    {
        "id": "normal/cgroupv2-s3-normal",
        "pkg": "./internal/cgroupv2",
        "mode": "normal",
        "timeout": "5m",
        "tests": [
            "TestKeeperReplacementClosesOldControlDescriptors",
        ],
    },
    {
        "id": "normal/mcp-s3-normal",
        "pkg": "./internal/mcp",
        "mode": "normal",
        "timeout": "5m",
        "tests": [
            "TestMCPDetachedTreeDiesWithOwnerAndKeepsOtherOwner",
        ],
    },
    {
        "id": "normal/shell-s3-normal",
        "pkg": "./internal/shell",
        "mode": "normal",
        "timeout": "10m",
        "tests": [
            "TestCancelTimeoutAndReapStopTheWholeCommandTree",
            "TestCommandRunsInItsOwnLeaf",
            "TestOwnerDeathStopsTheWholeCommandTree",
            "TestReleasedBackgroundLivesUntilTheOwnerDies",
            "TestGuardReplacement",
            "TestCleanupFailureIsReportedAndRetried",
            "TestInjectedStartupFailuresRollBack",
            "TestRealEMFILEDuringStartupIsAnError",
            "TestReleasedBackgroundKeepsItsHelpersUntilTheOwnerDies",
        ],
    },
    {
        "id": "normal/runtime-s3-normal",
        "pkg": "./runtime",
        "mode": "normal",
        "timeout": "10m",
        "tests": [
            "TestEvalHostDisabledDoesNotCreateRuntimeState",
            "TestEvalHostIdentityIsolationAndRevocation",
            "TestEvalHostPersistsStateAndTransfersAcrossLanguages",
            "TestXReviewRunEndLeavesForeignKernelAndShutdownCleansAll",
        ],
    },
]

RACE_BATCHES: list[dict[str, Any]] = [
    {
        "id": "race-supervisor/cgroupv2-supervisor-race",
        "pkg": "./internal/cgroupv2",
        "mode": "race-supervisor",
        "timeout": "5m",
        "tests": [
            "TestKeeperReplacementClosesOldControlDescriptors",
        ],
    },
    {
        "id": "race-supervisor/shell-s3-race",
        "pkg": "./internal/shell",
        "mode": "race-supervisor",
        "timeout": "10m",
        "tests": [
            "TestCancelTimeoutAndReapStopTheWholeCommandTree",
            "TestCommandRunsInItsOwnLeaf",
            "TestOwnerDeathStopsTheWholeCommandTree",
            "TestReleasedBackgroundLivesUntilTheOwnerDies",
            "TestGuardReplacement",
            "TestCleanupFailureIsReportedAndRetried",
            "TestInjectedStartupFailuresRollBack",
            "TestRealEMFILEDuringStartupIsAnError",
            "TestReleasedBackgroundKeepsItsHelpersUntilTheOwnerDies",
        ],
    },
    {
        "id": "race-supervisor/shell-supervisor-lifecycle-race",
        "pkg": "./internal/shell",
        "mode": "race-supervisor",
        "timeout": "10m",
        "tests": [
            "TestCancellationKillsTheProcessGroup",
            "TestTimeoutTerminatesTheProcessGroup",
            "TestReapKillsDetachedChildrenAfterExit",
            "TestRepeatedTimeoutsJoinCleanupWatchers",
            "TestOwnerKillStopsTheRunningCommand",
            "TestRecursiveCanarySearchTimeoutLeavesOtherSessionAlive",
            "TestCallerCancellationGraceAndNoStartAfterCancellation",
            "TestCancelledGroupReapsTermIgnoringChild",
            "TestPreCancelledNeverStartsCommand",
            "TestPreCancelledNeverStartsCommandControl",
            "TestResolveBash",
            "TestLargeOutputIsBounded",
            "TestLinuxExitBetweenObserverReadsIsNotLive",
        ],
    },
    {
        "id": "race-supervisor/evalruntime-s3-race",
        "pkg": "./evalruntime",
        "mode": "race-supervisor",
        "timeout": "15m",
        "tests": NORMAL_BATCHES[0]["tests"],
    },
    {
        "id": "race-supervisor/evalruntime-supervisor-concurrency-race",
        "pkg": "./evalruntime",
        "mode": "race-supervisor",
        "timeout": "15m",
        "tests": [
            "TestCellSignalHandlerDoesNotOutliveTheCell",
            "TestCensusClearsACrashedWorker",
            "TestCensusTracksOneKernelAndClearsOnClose",
            "TestCloseOwnerProcessesEscalatesAndClearsCensus",
            "TestConcurrentInterruptsAcrossGenerations",
            "TestConcurrentInterruptsDoNotReachOtherSessions",
            "TestConcurrentInterruptsRaceLifecycle",
            "TestConcurrentInterruptsRetainTheKernel",
            "TestConcurrentKernelsHaveDistinctCensusRows",
            "TestEscalationAfterTheCellCompletedSparesTheNextCell",
            "TestEscalationClaimedFirstHoldsTheNextCellUntilTheKillReturns",
            "TestEscalationRacesLifecycleOperations",
            "TestInterruptAtTheGraceDeadlineIsConsistent",
            "TestInterruptCancelsAQueuedTarget",
            "TestInterruptOfARunningTargetIsIdempotent",
            "TestInterruptRefusesAMismatchedOrUnknownTarget",
            "TestInterruptRepeatsWhenTheCellSwallowsIt",
            "TestLateInterruptDoesNotStopTheNextCell",
            "TestManifestLimitsDescribeRealEnforcement",
            "TestPendingInterruptDoesNotCrossTheCellBoundary",
            "TestPendingInterruptFromReprDoesNotCrossTheCellBoundary",
            "TestRepeatedConcurrentInterruptsRetainTheKernel",
            "TestSandboxFailsClosedWithoutABackend",
            "TestWorkerScriptsAreMaterialized",
            "TestXReviewCloseOwnerLeavesForeignKernelAlone",
            "TestXReviewInspectCancellationKeepsKernel",
            "TestXReviewInspectDoesNotRestartADeadKernel",
            "TestXReviewSandboxUnavailableFailsClosed",
        ],
    },
    {
        "id": "race-supervisor/mcp-s3-race",
        "pkg": "./internal/mcp",
        "mode": "race-supervisor",
        "timeout": "5m",
        "tests": [
            "TestMCPDetachedTreeDiesWithOwnerAndKeepsOtherOwner",
        ],
    },
    {
        "id": "race-supervisor/runtime-s3-race",
        "pkg": "./runtime",
        "mode": "race-supervisor",
        "timeout": "10m",
        "tests": NORMAL_BATCHES[4]["tests"],
    },
]


def utc_now() -> str:
    return datetime.now(timezone.utc).isoformat()


def write_json(path: Path, data: Any) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(data, indent=2, sort_keys=True, ensure_ascii=False) + "\n", encoding="utf-8")


def write_text(path: Path, text: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text, encoding="utf-8")


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(65536), b""):
            h.update(chunk)
    return h.hexdigest()


def run_cmd(
    argv: list[str],
    *,
    cwd: Path | None = None,
    env: dict[str, str] | None = None,
    timeout: int | None = 60,
) -> dict[str, Any]:
    started = utc_now()
    t0 = time.monotonic()
    try:
        cp = subprocess.run(
            argv,
            cwd=str(cwd) if cwd else None,
            env=env,
            capture_output=True,
            text=True,
            timeout=timeout,
        )
        return {
            "argv": argv,
            "exit_code": cp.returncode,
            "stdout": cp.stdout,
            "stderr": cp.stderr,
            "started_utc": started,
            "ended_utc": utc_now(),
            "duration_sec": round(time.monotonic() - t0, 3),
        }
    except subprocess.TimeoutExpired as exc:
        return {
            "argv": argv,
            "exit_code": -124,
            "stdout": (exc.stdout.decode("utf-8", "replace") if isinstance(exc.stdout, bytes) else (exc.stdout or "")),
            "stderr": (exc.stderr.decode("utf-8", "replace") if isinstance(exc.stderr, bytes) else (exc.stderr or "")) + f"\nTIMEOUT after {timeout}s",
            "started_utc": started,
            "ended_utc": utc_now(),
            "duration_sec": round(time.monotonic() - t0, 3),
        }
    except OSError as exc:
        return {
            "argv": argv,
            "exit_code": -127,
            "stdout": "",
            "stderr": str(exc),
            "started_utc": started,
            "ended_utc": utc_now(),
            "duration_sec": round(time.monotonic() - t0, 3),
        }


def read_text_safe(path: str) -> dict[str, Any]:
    p = Path(path)
    try:
        content = p.read_text(encoding="utf-8", errors="replace")
        return {"ok": True, "path": path, "text": content.strip(), "raw_len": len(content)}
    except OSError as exc:
        return {"ok": False, "path": path, "error": str(exc)}


def stat_safe(path: str) -> dict[str, Any]:
    try:
        st = os.lstat(path)
        return {
            "ok": True,
            "path": path,
            "mode_octal": oct(stat.S_IMODE(st.st_mode)),
            "is_reg": stat.S_ISREG(st.st_mode),
            "is_dir": stat.S_ISDIR(st.st_mode),
            "is_sock": stat.S_ISSOCK(st.st_mode),
            "is_symlink": stat.S_ISLNK(st.st_mode),
            "uid": st.st_uid,
            "gid": st.st_gid,
            "size": st.st_size,
        }
    except OSError as exc:
        return {"ok": False, "path": path, "error": str(exc)}


def git_identity(repo_dir: Path) -> dict[str, Any]:
    rev = run_cmd(["git", "rev-parse", "HEAD", "HEAD^{tree}", "HEAD^", "HEAD^^{tree}"], cwd=repo_dir)
    lines = rev["stdout"].strip().splitlines() if rev["exit_code"] == 0 else []
    status = run_cmd(["git", "status", "--porcelain"], cwd=repo_dir)
    info = {
        "repo_dir": str(repo_dir),
        "captured_utc": utc_now(),
        "rev_parse_exit": rev["exit_code"],
        "head": lines[0] if len(lines) > 0 else "",
        "head_tree": lines[1] if len(lines) > 1 else "",
        "parent": lines[2] if len(lines) > 2 else "",
        "parent_tree": lines[3] if len(lines) > 3 else "",
        "status_exit": status["exit_code"],
        "status_porcelain": status["stdout"],
        "working_tree_clean": (status["exit_code"] == 0 and status["stdout"] == ""),
    }
    info["matches_frozen_v9_c2_and_c1"] = (
        info["head"] == EXPECTED_C2_COMMIT
        and info["head_tree"] == EXPECTED_C2_TREE
        and info["parent"] == EXPECTED_C1_COMMIT
        and info["parent_tree"] == EXPECTED_C1_TREE
        and info["working_tree_clean"]
    )
    return info


def build_clean_test_env(
    *,
    goproxy: str,
    gomodcache: Path,
    gocache: Path,
    xdg_runtime_dir: str | None,
) -> dict[str, str]:
    blocked_prefixes = (
        "GITHUB_",
        "ACTIONS_",
        "INPUT_",
        "LC_",
        "LCX_",
        "MP_",
        "RUNNER_TRACKING_",
    )
    blocked_substrings = ("TOKEN", "SECRET", "API_KEY", "PASSWORD", "CREDENTIAL", "AUTH")
    clean: dict[str, str] = {}
    for k, v in os.environ.items():
        ku = k.upper()
        if any(ku.startswith(p) for p in blocked_prefixes):
            continue
        if any(s in ku for s in blocked_substrings):
            continue
        clean[k] = v
    clean["CGO_ENABLED"] = "1"
    clean["GOTOOLCHAIN"] = "local"
    clean["GOPROXY"] = goproxy
    clean["GOMODCACHE"] = str(gomodcache)
    clean["GOCACHE"] = str(gocache)
    clean.pop("XDG_RUNTIME_DIR", None)
    if xdg_runtime_dir:
        clean["XDG_RUNTIME_DIR"] = xdg_runtime_dir
    return clean


def capture_ps() -> str:
    r = run_cmd(["ps", "-eo", "pid,ppid,uid,gid,pgid,sid,stat,comm,args"], timeout=15)
    return r["stdout"] if r["exit_code"] == 0 else f"ps failed ({r['exit_code']}): {r['stderr']}\n"


def detect_leaked_processes(ps_text: str, uid: int) -> list[str]:
    patterns = (
        "bwrap",
        "lc-keeper",
        "lc-evalruntime",
        "lc-shell",
        "evalruntime.test",
        "shell.test",
        "cgroupv2.test",
        "mcp.test",
        "runtime.test",
    )
    leaks: list[str] = []
    for line in ps_text.splitlines()[1:]:
        parts = line.split(None, 8)
        if len(parts) < 8:
            continue
        try:
            proc_uid = int(parts[2])
        except ValueError:
            continue
        if proc_uid != uid:
            continue
        rest = " ".join(parts[7:])
        if any(pat in rest for pat in patterns):
            leaks.append(line)
    return leaks


def probe_live_bwrap_and_apparmor(cap_dir: Path) -> dict[str, Any]:
    bwrap_path = shutil.which("bwrap") or "/usr/bin/bwrap"
    bwrap_stat = stat_safe(bwrap_path)
    bwrap_sha = sha256_file(Path(bwrap_path)) if bwrap_stat.get("ok") and bwrap_stat.get("is_reg") else ""
    bwrap_ver = run_cmd([bwrap_path, "--version"]) if bwrap_stat.get("ok") else {"exit_code": -1, "stdout": "", "stderr": "missing"}

    apparmor_info: dict[str, Any] = {
        "module_enabled": read_text_safe("/sys/module/apparmor/parameters/enabled"),
        "restrict_unprivileged_userns": read_text_safe("/proc/sys/kernel/apparmor_restrict_unprivileged_userns"),
        "restrict_unprivileged_unconfined": read_text_safe("/proc/sys/kernel/apparmor_restrict_unprivileged_unconfined"),
        "max_user_namespaces": read_text_safe("/proc/sys/user/max_user_namespaces"),
        "host_proc_self_attr_current": read_text_safe("/proc/self/attr/current"),
        "security_apparmor_profiles_readonly_probe": read_text_safe("/sys/kernel/security/apparmor/profiles"),
        "etc_apparmor_d_bwrap_files": [],
    }
    aa_dir = Path("/etc/apparmor.d")
    if aa_dir.is_dir():
        for entry in sorted(aa_dir.iterdir()):
            name = entry.name.lower()
            if "bwrap" in name or "bubblewrap" in name:
                rec: dict[str, Any] = {"path": str(entry), "stat": stat_safe(str(entry))}
                try:
                    raw = entry.read_text(encoding="utf-8", errors="replace")
                    rec["readable"] = True
                    rec["sha256"] = sha256_file(entry)
                    saved_name = f"etc_apparmor_d_{entry.name}.txt"
                    write_text(cap_dir / saved_name, raw)
                    rec["saved_raw_file"] = f"raw/capability/{saved_name}"
                except OSError as exc:
                    rec["readable"] = False
                    rec["error"] = str(exc)
                apparmor_info["etc_apparmor_d_bwrap_files"].append(rec)

    host_ns: dict[str, str] = {}
    for ns in ("user", "pid", "mnt", "net", "ipc", "uts"):
        try:
            host_ns[ns] = os.readlink(f"/proc/self/ns/{ns}")
        except OSError as exc:
            host_ns[ns] = f"error:{exc}"

    live_probe_argv = [
        bwrap_path,
        "--die-with-parent",
        "--unshare-user",
        "--unshare-pid",
        "--unshare-ipc",
        "--unshare-uts",
        "--unshare-net",
        "--ro-bind-try", "/usr", "/usr",
        "--ro-bind-try", "/bin", "/bin",
        "--ro-bind-try", "/sbin", "/sbin",
        "--ro-bind-try", "/lib", "/lib",
        "--ro-bind-try", "/lib64", "/lib64",
        "--proc", "/proc",
        "--dev", "/dev",
        "/bin/sh",
        "-c",
        (
            'printf "ATTR=%s\\n" "$(cat /proc/self/attr/current 2>&1 || true)"; '
            'printf "ID=%s\\n" "$(id 2>&1 || true)"; '
            'for n in user pid mnt net ipc uts; do '
            'printf "NS_%s=%s\\n" "$n" "$(readlink /proc/self/ns/$n 2>&1 || true)"; '
            'done'
        ),
    ]
    live = run_cmd(live_probe_argv, timeout=30)
    write_text(cap_dir / "bwrap_live_probe.stdout", live["stdout"])
    write_text(cap_dir / "bwrap_live_probe.stderr", live["stderr"])

    inside_attr = ""
    inside_id = ""
    inside_ns: dict[str, str] = {}
    for line in live["stdout"].splitlines():
        if line.startswith("ATTR="):
            inside_attr = line[len("ATTR="):].strip()
        elif line.startswith("ID="):
            inside_id = line[len("ID="):].strip()
        elif line.startswith("NS_"):
            k, _, v = line[3:].partition("=")
            inside_ns[k] = v.strip()

    ns_isolated = {
        ns: (bool(inside_ns.get(ns)) and bool(host_ns.get(ns)) and inside_ns.get(ns) != host_ns.get(ns))
        for ns in ("user", "pid", "mnt", "net", "ipc", "uts")
    }
    root_owned_safe = (
        bool(bwrap_stat.get("ok"))
        and bool(bwrap_stat.get("is_reg"))
        and bwrap_stat.get("uid") == 0
        and (int(bwrap_stat.get("mode_octal", "0o777"), 8) & 0o022) == 0
    )
    bwrap_live_proven = (
        root_owned_safe
        and live["exit_code"] == 0
        and all(ns_isolated.values())
    )
    return {
        "bwrap_path": bwrap_path,
        "bwrap_stat": bwrap_stat,
        "bwrap_sha256": bwrap_sha,
        "bwrap_version": bwrap_ver["stdout"].strip(),
        "bwrap_root_owned_non_writable": root_owned_safe,
        "apparmor": apparmor_info,
        "host_namespaces": host_ns,
        "bwrap_live_probe": {
            "exit_code": live["exit_code"],
            "inside_apparmor_attr_current": inside_attr,
            "inside_id": inside_id,
            "inside_namespaces": inside_ns,
            "namespaces_isolated": ns_isolated,
            "stderr": live["stderr"].strip(),
        },
        "bwrap_live_proven": bwrap_live_proven,
    }


def probe_live_delegated_cgroupv2(cap_dir: Path, xdg_runtime_dir: str | None) -> dict[str, Any]:
    static_info: dict[str, Any] = {
        "proc_self_cgroup": read_text_safe("/proc/self/cgroup"),
        "root_cgroup_controllers": read_text_safe("/sys/fs/cgroup/cgroup.controllers"),
        "root_statfs": run_cmd(["stat", "-f", "-c", "%T %t", "/sys/fs/cgroup"]),
        "systemd_run_path": shutil.which("systemd-run") or "",
        "busctl_path": shutil.which("busctl") or "",
        "systemd_run_version": run_cmd(["systemd-run", "--version"]),
        "xdg_runtime_dir_effective": xdg_runtime_dir or "",
        "user_bus_socket_stat": stat_safe(f"{xdg_runtime_dir}/bus") if xdg_runtime_dir else {"ok": False, "error": "XDG_RUNTIME_DIR unset"},
    }
    live: dict[str, Any] = {
        "delegated_cgroupv2_live_proven": False,
        "required_controllers": ["memory", "pids", "cpu"],
        "steps": {},
    }

    if not static_info["systemd_run_path"] or not static_info["busctl_path"]:
        live["failure_reason"] = "systemd-run or busctl missing on host"
        result = {"static": static_info, "live": live}
        write_json(cap_dir / "live_cgroupv2_probe.json", result)
        return result

    probe_env = {"PATH": "/usr/bin:/bin"}
    if xdg_runtime_dir:
        probe_env["XDG_RUNTIME_DIR"] = xdg_runtime_dir
    if "DBUS_SESSION_BUS_ADDRESS" in os.environ:
        probe_env["DBUS_SESSION_BUS_ADDRESS"] = os.environ["DBUS_SESSION_BUS_ADDRESS"]

    unit = f"lc-v9-probe-{os.getpid()}-{secrets.token_hex(4)}.scope"
    live["unit"] = unit

    keeper_proc: subprocess.Popen[bytes] | None = None
    admitted_proc: subprocess.Popen[bytes] | None = None
    scope_dir: Path | None = None
    leaf_dir: Path | None = None

    try:
        keeper_proc = subprocess.Popen(
            [
                static_info["systemd_run_path"],
                "--user",
                "--scope",
                "--quiet",
                "--collect",
                "-p",
                "Delegate=yes",
                f"--unit={unit}",
                "--",
                "/bin/sh",
                "-c",
                "read _ || :",
            ],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            env=probe_env,
        )
        deadline = time.monotonic() + 10.0
        rel_path = ""
        while time.monotonic() < deadline:
            if keeper_proc.poll() is not None:
                stderr_out = (keeper_proc.stderr.read().decode("utf-8", "replace") if keeper_proc.stderr else "").strip()
                raise RuntimeError(f"systemd-run exited early ({keeper_proc.returncode}): {stderr_out}")
            cg_txt = read_text_safe(f"/proc/{keeper_proc.pid}/cgroup")
            if cg_txt["ok"]:
                for ln in cg_txt["text"].splitlines():
                    if ln.startswith("0::") and ln.endswith("/" + unit):
                        rel_path = ln[3:]
                        break
            if rel_path:
                break
            time.sleep(0.02)

        if not rel_path:
            raise RuntimeError("timed out waiting for delegated systemd user scope creation")

        scope_dir = Path("/sys/fs/cgroup" + rel_path)
        live["scope_dir"] = str(scope_dir)
        live["steps"]["scope_created"] = {"ok": True, "rel_path": rel_path, "keeper_pid": keeper_proc.pid}

        scope_controllers = (scope_dir / "cgroup.controllers").read_text(encoding="utf-8").strip()
        live["scope_cgroup_controllers"] = scope_controllers.split()

        keeper_dir = scope_dir / "keeper"
        keeper_dir.mkdir(mode=0o700)
        (keeper_dir / "cgroup.procs").write_text(f"{keeper_proc.pid}\n", encoding="utf-8")
        live["steps"]["keeper_moved"] = {"ok": True, "keeper_dir": str(keeper_dir)}

        (scope_dir / "cgroup.subtree_control").write_text("+memory +pids +cpu\n", encoding="utf-8")
        enabled = (scope_dir / "cgroup.subtree_control").read_text(encoding="utf-8").strip().split()
        live["scope_subtree_control_enabled"] = enabled
        missing_ctrls = [c for c in ("memory", "pids", "cpu") if c not in enabled]
        if missing_ctrls:
            raise RuntimeError(f"controllers not enabled in delegated scope subtree_control: missing={missing_ctrls}, enabled={enabled}")
        live["steps"]["subtree_control_enabled"] = {"ok": True, "enabled": enabled}

        leaf_dir = scope_dir / "probe-leaf"
        leaf_dir.mkdir(mode=0o700)
        leaf_controllers = (leaf_dir / "cgroup.controllers").read_text(encoding="utf-8").strip().split()
        live["leaf_cgroup_controllers"] = leaf_controllers

        settings_to_verify = [
            ("memory.max", "134217728"),
            ("memory.swap.max", "0"),
            ("memory.oom.group", "1"),
            ("pids.max", "64"),
            ("cpu.max", "100000 100000"),
        ]
        setting_results: dict[str, Any] = {}
        for fname, val in settings_to_verify:
            p = leaf_dir / fname
            p.write_text(val + "\n", encoding="utf-8")
            got = p.read_text(encoding="utf-8").strip()
            setting_results[fname] = {"written": val, "read_back": got, "match": (got == val)}
            if got != val:
                raise RuntimeError(f"leaf setting mismatch for {fname}: wrote {val!r}, read {got!r}")
        cgroup_kill_exists = (leaf_dir / "cgroup.kill").is_file()
        setting_results["cgroup.kill_exists"] = cgroup_kill_exists
        if not cgroup_kill_exists:
            raise RuntimeError("leaf cgroup.kill file missing")
        live["steps"]["leaf_controls_verified"] = {"ok": True, "settings": setting_results}

        # Live admission via busctl AttachProcessesToUnit (exact mechanism used by internal/cgroupv2)
        admitted_proc = subprocess.Popen(
            ["/bin/sh", "-c", "read _ || :"],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            env={"PATH": "/usr/bin:/bin"},
        )
        attach = run_cmd(
            [
                static_info["busctl_path"],
                "--user",
                "--quiet",
                "call",
                "org.freedesktop.systemd1",
                "/org/freedesktop/systemd1",
                "org.freedesktop.systemd1.Manager",
                "AttachProcessesToUnit",
                "ssau",
                unit,
                "/probe-leaf",
                "1",
                str(admitted_proc.pid),
            ],
            env=probe_env,
            timeout=15,
        )
        if attach["exit_code"] != 0:
            raise RuntimeError(f"busctl AttachProcessesToUnit failed ({attach['exit_code']}): {attach['stderr'].strip()}")
        admitted_cg = read_text_safe(f"/proc/{admitted_proc.pid}/cgroup")
        want_suffix = f"/{unit}/probe-leaf"
        admitted_ok = admitted_cg["ok"] and any(
            ln.startswith("0::") and ln.endswith(want_suffix) for ln in admitted_cg["text"].splitlines()
        )
        if not admitted_ok:
            raise RuntimeError(f"admitted process cgroup mismatch: {admitted_cg}")
        live["steps"]["busctl_admission_verified"] = {
            "ok": True,
            "admitted_pid": admitted_proc.pid,
            "admitted_cgroup": admitted_cg["text"],
        }
        live["delegated_cgroupv2_live_proven"] = True
    except Exception as exc:
        live["failure_reason"] = str(exc)
    finally:
        if admitted_proc is not None:
            try:
                if admitted_proc.stdin:
                    admitted_proc.stdin.close()
                admitted_proc.kill()
                admitted_proc.wait(timeout=5)
            except Exception:
                pass
        if leaf_dir is not None and leaf_dir.exists():
            for _ in range(20):
                try:
                    leaf_dir.rmdir()
                    break
                except OSError:
                    time.sleep(0.05)
        if keeper_proc is not None:
            try:
                if keeper_proc.stdin:
                    keeper_proc.stdin.close()
                keeper_proc.wait(timeout=5)
            except Exception:
                try:
                    keeper_proc.kill()
                    keeper_proc.wait(timeout=5)
                except Exception:
                    pass
        if scope_dir is not None:
            for _ in range(30):
                if not scope_dir.exists():
                    break
                time.sleep(0.05)
            live["cleanup_scope_removed"] = (not scope_dir.exists())

    result = {"static": static_info, "live": live}
    write_json(cap_dir / "live_cgroupv2_probe.json", result)
    return result


def parse_go_test_jsonl(stdout_text: str, stderr_text: str, expected_tests: list[str]) -> dict[str, Any]:
    terminals: dict[str, list[str]] = {}
    subtest_terminals: dict[str, list[str]] = {}
    top_set = set(expected_tests)
    parse_errors: list[str] = []
    data_race_detected = ("WARNING: DATA RACE" in stdout_text) or ("WARNING: DATA RACE" in stderr_text)
    pkg_actions: list[dict[str, Any]] = []
    skipped_events: list[dict[str, Any]] = []
    failed_events: list[dict[str, Any]] = []
    last_output_by_test: dict[str, list[str]] = {}

    for lineno, raw_line in enumerate(stdout_text.splitlines(), 1):
        line = raw_line.strip()
        if not line:
            continue
        try:
            ev = json.loads(line)
        except json.JSONDecodeError as exc:
            parse_errors.append(f"line {lineno}: {exc}: {line[:200]}")
            continue
        action = ev.get("Action", "")
        test_name = ev.get("Test", "")
        if action == "output":
            out = ev.get("Output", "")
            if "WARNING: DATA RACE" in out:
                data_race_detected = True
            if test_name:
                buf = last_output_by_test.setdefault(test_name, [])
                buf.append(out.rstrip("\n"))
                if len(buf) > 12:
                    del buf[:-12]
        elif action in ("pass", "fail", "skip"):
            if test_name:
                if "/" in test_name:
                    subtest_terminals.setdefault(test_name, []).append(action)
                else:
                    terminals.setdefault(test_name, []).append(action)
                if action == "skip":
                    tail = last_output_by_test.get(test_name, [])[-4:]
                    req_substr = EXPECTED_NON_LINUX_DARWIN_ONLY_SKIPS.get(test_name)
                    is_expected_darwin_only = bool(req_substr and any(req_substr in ln for ln in tail))
                    skipped_events.append({
                        "test": test_name,
                        "package": ev.get("Package", ""),
                        "elapsed": ev.get("Elapsed", 0),
                        "disposition": (
                            "NON_LINUX_MACOS_SEATBELT_SKIP_NOT_COUNTED_AS_LINUX_PASS"
                            if is_expected_darwin_only
                            else "UNEXPECTED_SKIP"
                        ),
                        "tail_output": tail,
                    })
                elif action == "fail":
                    failed_events.append({
                        "test": test_name,
                        "package": ev.get("Package", ""),
                        "elapsed": ev.get("Elapsed", 0),
                        "tail_output": last_output_by_test.get(test_name, [])[-6:],
                    })
            else:
                pkg_actions.append({
                    "package": ev.get("Package", ""),
                    "action": action,
                    "elapsed": ev.get("Elapsed", 0),
                })

    expected_status: dict[str, str] = {}
    missing_tests: list[str] = []
    unexpected_top_tests = sorted(t for t in terminals if t not in top_set)
    darwin_only_expected_tests = [t for t in expected_tests if t in EXPECTED_NON_LINUX_DARWIN_ONLY_SKIPS]
    darwin_only_skip_verified: list[str] = []
    unexpected_skip_tests: list[str] = []
    skip_by_test = {ev["test"]: ev for ev in skipped_events}
    for t in expected_tests:
        acts = terminals.get(t, [])
        if not acts:
            expected_status[t] = "MISSING"
            missing_tests.append(t)
        elif acts == ["pass"]:
            expected_status[t] = "PASS"
        elif "fail" in acts:
            expected_status[t] = "FAIL"
        elif "skip" in acts:
            ev = skip_by_test.get(t, {})
            if ev.get("disposition") == "NON_LINUX_MACOS_SEATBELT_SKIP_NOT_COUNTED_AS_LINUX_PASS":
                expected_status[t] = "NON_LINUX_MACOS_SEATBELT_SKIP"
                darwin_only_skip_verified.append(t)
            else:
                expected_status[t] = "UNEXPECTED_SKIP"
                unexpected_skip_tests.append(t)
        else:
            expected_status[t] = f"ANOMALY:{','.join(acts)}"

    return {
        "expected_count": len(expected_tests),
        "linux_applicable_expected_count": len(expected_tests) - len(darwin_only_expected_tests),
        "darwin_only_expected_count": len(darwin_only_expected_tests),
        "pass_count": sum(1 for v in expected_status.values() if v == "PASS"),
        "fail_count": sum(1 for v in expected_status.values() if v == "FAIL"),
        "skip_count": len(darwin_only_skip_verified) + len(unexpected_skip_tests),
        "darwin_only_platform_skip_count": len(darwin_only_skip_verified),
        "darwin_only_platform_skips": darwin_only_skip_verified,
        "unexpected_skip_count": len(unexpected_skip_tests),
        "unexpected_skip_tests": unexpected_skip_tests,
        "missing_count": len(missing_tests),
        "missing_tests": missing_tests,
        "unexpected_top_tests": unexpected_top_tests,
        "expected_status": expected_status,
        "subtest_pass_count": sum(1 for acts in subtest_terminals.values() if acts == ["pass"]),
        "subtest_fail_count": sum(1 for acts in subtest_terminals.values() if "fail" in acts),
        "subtest_skip_count": sum(1 for acts in subtest_terminals.values() if "skip" in acts),
        "subtest_terminals": subtest_terminals,
        "skipped_events": skipped_events,
        "failed_events": failed_events,
        "pkg_actions": pkg_actions,
        "data_race_detected": data_race_detected,
        "json_parse_errors": parse_errors,
    }


def run_test_batch(
    batch: dict[str, Any],
    *,
    candidate_dir: Path,
    evidence_dir: Path,
    test_env: dict[str, str],
) -> dict[str, Any]:
    bdir = evidence_dir / batch["id"]
    bdir.mkdir(parents=True, exist_ok=True)

    before = git_identity(candidate_dir)
    write_json(bdir / "before.json", before)
    write_text(bdir / "ps-before.txt", capture_ps())

    regex = "^(" + "|".join(batch["tests"]) + ")$"
    argv = ["go", "test", "-p=1", "-count=1", f"-timeout={batch['timeout']}", "-json", "-v"]
    if batch["mode"] == "race-supervisor":
        argv.append("-race")
    argv.extend(["-run", regex, batch["pkg"]])

    write_json(bdir / "argv.json", {
        "batch_id": batch["id"],
        "mode": batch["mode"],
        "package": batch["pkg"],
        "expected_tests": batch["tests"],
        "argv": argv,
        "env_overrides": {
            "CGO_ENABLED": test_env.get("CGO_ENABLED"),
            "GOPROXY": test_env.get("GOPROXY"),
            "GOTOOLCHAIN": test_env.get("GOTOOLCHAIN"),
            "XDG_RUNTIME_DIR": test_env.get("XDG_RUNTIME_DIR", ""),
        },
    })

    started = utc_now()
    t0 = time.monotonic()
    cp = subprocess.run(
        argv,
        cwd=str(candidate_dir),
        env=test_env,
        capture_output=True,
        text=True,
    )
    ended = utc_now()
    dur = round(time.monotonic() - t0, 3)

    write_text(bdir / "stdout.jsonl", cp.stdout)
    write_text(bdir / "stderr.log", cp.stderr)

    exit_info = {
        "batch_id": batch["id"],
        "mode": batch["mode"],
        "exit_code": cp.returncode,
        "started_utc": started,
        "ended_utc": ended,
        "duration_sec": dur,
        "stdout_bytes": len(cp.stdout.encode("utf-8")),
        "stderr_bytes": len(cp.stderr.encode("utf-8")),
    }
    write_json(bdir / "exit.json", exit_info)

    parsed = parse_go_test_jsonl(cp.stdout, cp.stderr, batch["tests"])
    write_json(bdir / "terminals.json", parsed)

    write_text(bdir / "ps-after.txt", capture_ps())
    after = git_identity(candidate_dir)
    write_json(bdir / "after.json", after)

    batch_ok = (
        cp.returncode == 0
        and before["matches_frozen_v9_c2_and_c1"]
        and after["matches_frozen_v9_c2_and_c1"]
        and parsed["pass_count"] == parsed["linux_applicable_expected_count"]
        and parsed["darwin_only_platform_skip_count"] == parsed["darwin_only_expected_count"]
        and parsed["fail_count"] == 0
        and parsed["unexpected_skip_count"] == 0
        and parsed["missing_count"] == 0
        and parsed["subtest_fail_count"] == 0
        and parsed["subtest_skip_count"] == 0
        and len(parsed["unexpected_top_tests"]) == 0
        and not parsed["data_race_detected"]
        and len(parsed["json_parse_errors"]) == 0
    )
    print(
        f"[{batch['id']}] exit={cp.returncode} linux_pass={parsed['pass_count']}/{parsed['linux_applicable_expected_count']} "
        f"darwin_only_skip={parsed['darwin_only_platform_skip_count']}/{parsed['darwin_only_expected_count']} "
        f"subtests_pass={parsed['subtest_pass_count']} unexpected_skip={parsed['unexpected_skip_count']}+{parsed['subtest_skip_count']} "
        f"fail={parsed['fail_count']}+{parsed['subtest_fail_count']} race={parsed['data_race_detected']} "
        f"dur={dur}s ok={batch_ok}",
        flush=True,
    )
    return {
        "batch_id": batch["id"],
        "mode": batch["mode"],
        "package": batch["pkg"],
        "exit_code": cp.returncode,
        "duration_sec": dur,
        "started_utc": started,
        "ended_utc": ended,
        "batch_ok": batch_ok,
        "before_identity_ok": before["matches_frozen_v9_c2_and_c1"],
        "after_identity_ok": after["matches_frozen_v9_c2_and_c1"],
        "parsed": parsed,
    }


def write_and_verify_sha256sums(evidence_dir: Path) -> dict[str, Any]:
    files = sorted(
        p for p in evidence_dir.rglob("*")
        if p.is_file() and p.relative_to(evidence_dir).as_posix() != "SHA256SUMS"
    )
    lines = [f"{sha256_file(p)}  {p.relative_to(evidence_dir).as_posix()}" for p in files]
    manifest = evidence_dir / "SHA256SUMS"
    manifest.write_text("\n".join(lines) + "\n", encoding="utf-8")
    verify = run_cmd(["sha256sum", "-c", "SHA256SUMS"], cwd=evidence_dir, timeout=60)
    return {
        "manifest_entries": len(lines),
        "manifest_sha256": sha256_file(manifest),
        "sha256sum_check_exit": verify["exit_code"],
        "sha256sum_check_ok": (verify["exit_code"] == 0),
        "sha256sum_check_stderr": verify["stderr"].strip(),
    }


def main() -> int:
    if len(sys.argv) != 4:
        print("usage: collect_linux_std.py <candidate_dir> <evidence_dir> <transport_dir>", file=sys.stderr)
        return 2

    started_utc = utc_now()
    candidate_dir = Path(sys.argv[1]).resolve()
    evidence_dir = Path(sys.argv[2]).resolve()
    transport_dir = Path(sys.argv[3]).resolve()
    evidence_dir.mkdir(parents=True, exist_ok=True)
    cap_dir = evidence_dir / "raw" / "capability"
    cap_dir.mkdir(parents=True, exist_ok=True)

    # 1. Step 0 identity before anything runs
    cand_before = git_identity(candidate_dir)
    write_json(evidence_dir / "candidate_before.json", cand_before)

    tr_rev = run_cmd(["git", "rev-parse", "HEAD", "HEAD^{tree}", "HEAD^", "HEAD^^{tree}"], cwd=transport_dir)
    tr_lines = tr_rev["stdout"].strip().splitlines() if tr_rev["exit_code"] == 0 else []
    tr_diff_names = run_cmd(["git", "diff", "--name-only", "HEAD^", "HEAD"], cwd=transport_dir)
    tr_non_gh_diff = run_cmd(
        ["git", "diff", "--exit-code", EXPECTED_C1_COMMIT, "HEAD", "--", ".", ":(exclude,top).github/"],
        cwd=transport_dir,
    )
    transport_identity = {
        "head": tr_lines[0] if len(tr_lines) > 0 else "",
        "head_tree": tr_lines[1] if len(tr_lines) > 1 else "",
        "parent": tr_lines[2] if len(tr_lines) > 2 else "",
        "parent_tree": tr_lines[3] if len(tr_lines) > 3 else "",
        "changed_files_from_c2": [x for x in tr_diff_names["stdout"].splitlines() if x.strip()],
        "non_github_diff_vs_c1_empty": (tr_non_gh_diff["exit_code"] == 0),
        "github_sha": os.environ.get("GITHUB_SHA", ""),
        "github_workflow_sha": os.environ.get("GITHUB_WORKFLOW_SHA", ""),
        "github_workflow_ref": os.environ.get("GITHUB_WORKFLOW_REF", ""),
        "github_ref": os.environ.get("GITHUB_REF", ""),
        "github_repository": os.environ.get("GITHUB_REPOSITORY", ""),
        "github_repository_id": os.environ.get("GITHUB_REPOSITORY_ID", ""),
        "github_run_id": os.environ.get("GITHUB_RUN_ID", ""),
        "github_run_attempt": os.environ.get("GITHUB_RUN_ATTEMPT", ""),
        "github_job": os.environ.get("GITHUB_JOB", ""),
        "script_sha256": sha256_file(Path(__file__).resolve()),
    }
    write_json(evidence_dir / "transport_identity.json", transport_identity)

    # 2. Host, kernel, execution UID/GID, toolchain identity
    go_ver = run_cmd(["go", "version"], cwd=candidate_dir)
    go_env = run_cmd(["go", "env", "GOHOSTOS", "GOHOSTARCH", "GOOS", "GOARCH", "CGO_ENABLED", "CC"], cwd=candidate_dir)
    gcc_ver = run_cmd(["gcc", "--version"])
    uname_smr = run_cmd(["uname", "-smr"])
    uname_a = run_cmd(["uname", "-a"])
    id_cmd = run_cmd(["id"])
    py_ver = run_cmd(["python3", "--version"])
    node_path = shutil.which("node") or ""
    node_ver = run_cmd([node_path, "--version"]) if node_path else {"exit_code": -1, "stdout": "", "stderr": "missing"}

    uid = os.getuid()
    gid = os.getgid()
    xdg_before = os.environ.get("XDG_RUNTIME_DIR", "")
    user_runtime = f"/run/user/{uid}"
    user_bus = f"{user_runtime}/bus"
    user_bus_stat = stat_safe(user_bus)
    xdg_effective = xdg_before
    if not xdg_effective and user_bus_stat.get("ok") and user_bus_stat.get("is_sock") and user_bus_stat.get("uid") == uid:
        xdg_effective = user_runtime

    host_and_toolchain = {
        "captured_utc": utc_now(),
        "runner_name": os.environ.get("RUNNER_NAME", ""),
        "runner_os": os.environ.get("RUNNER_OS", ""),
        "runner_arch": os.environ.get("RUNNER_ARCH", ""),
        "image_os": os.environ.get("ImageOS", ""),
        "image_version": os.environ.get("ImageVersion", ""),
        "hostname": platform.node(),
        "uname_smr": uname_smr["stdout"].strip(),
        "uname_a": uname_a["stdout"].strip(),
        "os_release": read_text_safe("/etc/os-release"),
        "uid": uid,
        "gid": gid,
        "groups": os.getgroups(),
        "id_output": id_cmd["stdout"].strip(),
        "xdg_runtime_dir_before": xdg_before,
        "xdg_runtime_dir_effective": xdg_effective,
        "user_bus_socket_stat": user_bus_stat,
        "go_version": go_ver["stdout"].strip(),
        "go_env": go_env["stdout"].strip().splitlines(),
        "gcc_path": shutil.which("gcc") or "",
        "gcc_version_first_line": (gcc_ver["stdout"].splitlines()[0] if gcc_ver["stdout"] else ""),
        "python3_path": shutil.which("python3") or "",
        "python3_version": py_ver["stdout"].strip(),
        "node_path": node_path,
        "node_version": node_ver["stdout"].strip(),
        "controlled_spec_sha256": CONTROLLED_SPEC_SHA256,
    }
    write_json(evidence_dir / "host_and_toolchain.json", host_and_toolchain)

    # 3. Same-job live capability proof (bubblewrap + AppArmor + delegated cgroup v2)
    bwrap_aa_cap = probe_live_bwrap_and_apparmor(cap_dir)
    cgroup_cap = probe_live_delegated_cgroupv2(cap_dir, xdg_effective or None)
    capability_receipt = {
        "captured_utc": utc_now(),
        "position": "02-linux-std-l2",
        "runner_image_os": host_and_toolchain["image_os"],
        "runner_image_version": host_and_toolchain["image_version"],
        "kernel_uname_smr": host_and_toolchain["uname_smr"],
        "kernel_uname_a": host_and_toolchain["uname_a"],
        "execution_uid": uid,
        "execution_gid": gid,
        "execution_id": host_and_toolchain["id_output"],
        "host_security_mutated": False,
        "sudo_used": False,
        "xdg_runtime_dir_before": xdg_before,
        "xdg_runtime_dir_effective": xdg_effective,
        "bubblewrap_and_apparmor": bwrap_aa_cap,
        "cgroupv2_delegation": cgroup_cap,
        "live_capabilities_fully_proven": bool(
            bwrap_aa_cap.get("bwrap_live_proven")
            and cgroup_cap.get("live", {}).get("delegated_cgroupv2_live_proven")
        ),
        "excluded_linux_prod_only_tests": EXCLUDED_PROD_ONLY_TESTS,
    }
    write_json(evidence_dir / "CAPABILITY_RECEIPT.json", capability_receipt)
    print(
        f"[CAPABILITY] bwrap_live={bwrap_aa_cap.get('bwrap_live_proven')} "
        f"cgroupv2_delegated_live={cgroup_cap.get('live', {}).get('delegated_cgroupv2_live_proven')} "
        f"bwrap_aa_label={bwrap_aa_cap.get('bwrap_live_probe', {}).get('inside_apparmor_attr_current')!r}",
        flush=True,
    )

    # 4. Warm Go module cache online BEFORE running offline tests
    runner_temp = Path(os.environ.get("RUNNER_TEMP", "/tmp")).resolve()
    gomodcache = runner_temp / "v9-l2-gomodcache"
    gocache = runner_temp / "v9-l2-gocache"
    gomodcache.mkdir(parents=True, exist_ok=True)
    gocache.mkdir(parents=True, exist_ok=True)

    online_env = build_clean_test_env(
        goproxy=os.environ.get("GOPROXY", "https://proxy.golang.org,direct"),
        gomodcache=gomodcache,
        gocache=gocache,
        xdg_runtime_dir=xdg_effective or None,
    )
    mod_dl = run_cmd(["go", "mod", "download"], cwd=candidate_dir, env=online_env, timeout=300)
    mod_ver = run_cmd(["go", "mod", "verify"], cwd=candidate_dir, env=online_env, timeout=120)
    write_json(evidence_dir / "mod_download_verify.json", {
        "download": mod_dl,
        "verify": mod_ver,
    })

    # Fail-closed guard checks before running tests
    precondition_errors: list[str] = []
    if not cand_before["matches_frozen_v9_c2_and_c1"]:
        precondition_errors.append("candidate identity mismatch before test run")
    if not transport_identity["non_github_diff_vs_c1_empty"]:
        precondition_errors.append("transport has non-.github diff vs C1")
    if not host_and_toolchain["go_version"].startswith(EXPECTED_GO_PREFIX):
        precondition_errors.append(f"unexpected Go version: {host_and_toolchain['go_version']}")
    if mod_dl["exit_code"] != 0 or mod_ver["exit_code"] != 0:
        precondition_errors.append(f"go mod download/verify failed: dl={mod_dl['exit_code']} ver={mod_ver['exit_code']}")
    if not cgroup_cap.get("live", {}).get("delegated_cgroupv2_live_proven"):
        precondition_errors.append(
            f"HOLD: runner lacks live delegated cgroup v2 proof: {cgroup_cap.get('live', {}).get('failure_reason', 'unknown')}"
        )
    if not bwrap_aa_cap.get("bwrap_live_proven"):
        precondition_errors.append("HOLD: runner lacks live bubblewrap namespace/AppArmor proof")

    offline_env = build_clean_test_env(
        goproxy="off",
        gomodcache=gomodcache,
        gocache=gocache,
        xdg_runtime_dir=xdg_effective or None,
    )

    normal_results: list[dict[str, Any]] = []
    race_results: list[dict[str, Any]] = []
    if not precondition_errors:
        for batch in NORMAL_BATCHES:
            normal_results.append(
                run_test_batch(batch, candidate_dir=candidate_dir, evidence_dir=evidence_dir, test_env=offline_env)
            )
        for batch in RACE_BATCHES:
            race_results.append(
                run_test_batch(batch, candidate_dir=candidate_dir, evidence_dir=evidence_dir, test_env=offline_env)
            )

    # 5. Final process leak check and post-run candidate identity
    final_ps = capture_ps()
    leaks = detect_leaked_processes(final_ps, uid)
    write_text(
        evidence_dir / "PROCESS_LEAK_CHECK.txt",
        f"# captured_utc={utc_now()}\n# uid={uid}\n# leaked_count={len(leaks)}\n"
        + ("\n".join(leaks) + "\n" if leaks else "# NO LEAKED RUNNER-OWNED L2 PROCESSES\n")
        + "\n# FULL PS SNAPSHOT\n"
        + final_ps,
    )

    cand_after = git_identity(candidate_dir)
    write_json(evidence_dir / "candidate_after.json", cand_after)

    # 6. Skip reconciliation (always non-empty; explicit 0-skip accounting row when zero skips)
    skip_rows = ["batch_id\tmode\ttest_name\tpackage\tdisposition\treason"]
    total_skips = 0
    for res in normal_results + race_results:
        for sk in res["parsed"]["skipped_events"]:
            total_skips += 1
            disp = sk.get("disposition", "UNEXPECTED_SKIP")
            reason = " | ".join(sk.get("tail_output", [])).replace("\t", " ")
            if disp == "NON_LINUX_MACOS_SEATBELT_SKIP_NOT_COUNTED_AS_LINUX_PASS":
                reason += " [NOT counted as Linux PASS; macOS-only Seatbelt test verified PASS in 01-darwin-seatbelt-l2]"
            skip_rows.append(f"{res['batch_id']}\t{res['mode']}\t{sk['test']}\t{sk['package']}\t{disp}\t{reason}")
    if total_skips == 0:
        if precondition_errors:
            skip_rows.append(
                "NONE_EXECUTED\tHOLD\tALL_39_PLUS_RACE\tmultiple\tNOT_RUN_PRECONDITION_HOLD\t"
                + "; ".join(precondition_errors).replace("\t", " ")
            )
        else:
            skip_rows.append("ALL_EXECUTED_BATCHES\tnormal+race-supervisor\tNONE\tALL\tZERO_SKIPS_VERIFIED\t0 skips observed across all 39 Normal obligations and all 7 Race batches")
    write_text(evidence_dir / "SKIP_RECONCILIATION.tsv", "\n".join(skip_rows) + "\n")

    normal_expected = sum(len(b["tests"]) for b in NORMAL_BATCHES)
    normal_linux_applicable_expected = sum(
        sum(1 for t in b["tests"] if t not in EXPECTED_NON_LINUX_DARWIN_ONLY_SKIPS) for b in NORMAL_BATCHES
    )
    normal_passed = sum(r["parsed"]["pass_count"] for r in normal_results)
    normal_failed = sum(r["parsed"]["fail_count"] + r["parsed"]["subtest_fail_count"] for r in normal_results)
    normal_darwin_only_skips = sum(r["parsed"]["darwin_only_platform_skip_count"] for r in normal_results)
    normal_unexpected_skips = sum(r["parsed"]["unexpected_skip_count"] + r["parsed"]["subtest_skip_count"] for r in normal_results)

    race_expected = sum(len(b["tests"]) for b in RACE_BATCHES)
    race_linux_applicable_expected = sum(
        sum(1 for t in b["tests"] if t not in EXPECTED_NON_LINUX_DARWIN_ONLY_SKIPS) for b in RACE_BATCHES
    )
    race_passed = sum(r["parsed"]["pass_count"] for r in race_results)
    race_failed = sum(r["parsed"]["fail_count"] + r["parsed"]["subtest_fail_count"] for r in race_results)
    race_darwin_only_skips = sum(r["parsed"]["darwin_only_platform_skip_count"] for r in race_results)
    race_unexpected_skips = sum(r["parsed"]["unexpected_skip_count"] + r["parsed"]["subtest_skip_count"] for r in race_results)
    total_data_races = sum(1 for r in (normal_results + race_results) if r["parsed"]["data_race_detected"])

    all_normal_ok = (len(normal_results) == len(NORMAL_BATCHES)) and all(r["batch_ok"] for r in normal_results)
    all_race_ok = (len(race_results) == len(RACE_BATCHES)) and all(r["batch_ok"] for r in race_results)

    overall_pass = (
        len(precondition_errors) == 0
        and cand_after["matches_frozen_v9_c2_and_c1"]
        and all_normal_ok
        and all_race_ok
        and total_data_races == 0
        and len(leaks) == 0
    )

    ended_utc = utc_now()
    summary = {
        "position": "02-linux-std-l2",
        "started_utc": started_utc,
        "ended_utc": ended_utc,
        "overall_status": (
            "EXECUTED_PASS_LINUX_APPLICABLE_38_OF_38_PLUS_1_MACOS_ONLY_SKIP_AND_79_SUPERVISOR_RACE_PASS"
            if overall_pass
            else "HOLD_OR_FAILURE_SEALED_ORIGINAL"
        ),
        "overall_pass": overall_pass,
        "precondition_errors": precondition_errors,
        "candidate_before_ok": cand_before["matches_frozen_v9_c2_and_c1"],
        "candidate_after_ok": cand_after["matches_frozen_v9_c2_and_c1"],
        "live_capabilities_fully_proven": capability_receipt["live_capabilities_fully_proven"],
        "normal_summary": {
            "registry_standard_rows": normal_expected,
            "linux_applicable_expected": normal_linux_applicable_expected,
            "linux_applicable_passed": normal_passed,
            "non_linux_macos_only_skips_not_counted_as_linux_pass": normal_darwin_only_skips,
            "unexpected_skipped_events": normal_unexpected_skips,
            "failed_events": normal_failed,
            "zero_skip_enforced_for_linux_applicable": True,
            "all_batches_ok": all_normal_ok,
            "batches": [
                {
                    "batch_id": r["batch_id"],
                    "package": r["package"],
                    "exit_code": r["exit_code"],
                    "duration_sec": r["duration_sec"],
                    "pass_count": r["parsed"]["pass_count"],
                    "linux_applicable_expected_count": r["parsed"]["linux_applicable_expected_count"],
                    "registry_row_count": r["parsed"]["expected_count"],
                    "darwin_only_platform_skip_count": r["parsed"]["darwin_only_platform_skip_count"],
                    "unexpected_skip_count": r["parsed"]["unexpected_skip_count"] + r["parsed"]["subtest_skip_count"],
                    "subtest_pass_count": r["parsed"]["subtest_pass_count"],
                    "fail_count": r["parsed"]["fail_count"] + r["parsed"]["subtest_fail_count"],
                    "batch_ok": r["batch_ok"],
                }
                for r in normal_results
            ],
        },
        "race_supervisor_summary": {
            "accounted_separately_from_normal": True,
            "total_selected_tests": race_expected,
            "linux_applicable_expected": race_linux_applicable_expected,
            "linux_applicable_passed": race_passed,
            "non_linux_macos_only_skips_not_counted_as_linux_pass": race_darwin_only_skips,
            "unexpected_skipped_events": race_unexpected_skips,
            "failed_events": race_failed,
            "data_race_batches": total_data_races,
            "all_batches_ok": all_race_ok,
            "batches": [
                {
                    "batch_id": r["batch_id"],
                    "package": r["package"],
                    "exit_code": r["exit_code"],
                    "duration_sec": r["duration_sec"],
                    "pass_count": r["parsed"]["pass_count"],
                    "linux_applicable_expected_count": r["parsed"]["linux_applicable_expected_count"],
                    "registry_row_count": r["parsed"]["expected_count"],
                    "darwin_only_platform_skip_count": r["parsed"]["darwin_only_platform_skip_count"],
                    "unexpected_skip_count": r["parsed"]["unexpected_skip_count"] + r["parsed"]["subtest_skip_count"],
                    "subtest_pass_count": r["parsed"]["subtest_pass_count"],
                    "fail_count": r["parsed"]["fail_count"] + r["parsed"]["subtest_fail_count"],
                    "data_race_detected": r["parsed"]["data_race_detected"],
                    "batch_ok": r["batch_ok"],
                }
                for r in race_results
            ],
        },
        "non_linux_macos_only_platform_skip_note": [
            "TestXReviewProgramAndKernelCannotSignalEachOther (linux held #244: evalruntime/xreview_process_targeted_test.go:133 'Seatbelt signal scoping is macOS-specific'; NOT counted as Linux PASS; already verified PASS on Darwin ARM64 in 01-darwin-seatbelt-l2)"
        ],
        "excluded_linux_prod_only_tests": EXCLUDED_PROD_ONLY_TESTS,
        "leaked_process_count": len(leaks),
    }
    write_json(evidence_dir / "EXECUTION_SUMMARY.json", summary)

    # 7. Seal SHA256SUMS and verify with sha256sum -c on the Linux runner
    seal = write_and_verify_sha256sums(evidence_dir)
    print(
        f"[SEAL] entries={seal['manifest_entries']} manifest_sha256={seal['manifest_sha256']} "
        f"verify_ok={seal['sha256sum_check_ok']} overall_pass={overall_pass}",
        flush=True,
    )
    if not seal["sha256sum_check_ok"]:
        print(f"SHA256SUMS verification failed: {seal['sha256sum_check_stderr']}", file=sys.stderr)
        return 1
    return 0 if overall_pass else 1


if __name__ == "__main__":
    sys.exit(main())

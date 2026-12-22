"""Offline verifier dependencies for the formal TB2 pipeline (minimal glue).

Official TB2 ``tests/test.sh`` is executed byte-for-byte unchanged.  It refreshes
apt mirrors, fetches the astral uv installer over HTTPS, then resolves
``uvx``/``pip`` requirements from PyPI.  The formal verifier container has no
network, so this module pre-provisions the frozen, hash-pinned closure inside the
stopped-agent container before the verifier starts:

* the authenticated ``.deb`` closure, installed offline and published as a local
  ``file:`` apt repository;
* the real uv 0.9.5 ``uv``/``uvx`` binaries and the installer's
  ``$HOME/.local/bin/env`` PATH shim;
* uv's managed CPython 3.13.9 layout;
* the task's frozen wheel closure (``requirements.lock`` hashes) as a
  ``--find-links`` wheelhouse, plus uv/pip switches that forbid index access.

Both official network steps remain *unreplayed* and are disclosed in
``COMPATIBILITY``; nothing here fakes their success.  Every uploaded artifact is
re-hashed inside the container and every install step's output is recorded; a
mismatch or non-zero exit raises ``DependencyInstallError``.

No Harbor dependency: only ``async exec(...)`` and ``async upload_file(...)`` are
used, so the whole path is exercisable with a fake environment.
"""
import hashlib
import json
import posixpath
import shlex
import tempfile
from dataclasses import dataclass, field
from datetime import datetime, timezone
from pathlib import Path

UV_VERSION = "0.9.5"
PYTHON_VERSION = "3.13.9"
PYTHON_INSTALL_DIRNAME = "cpython-3.13.9-linux-x86_64-gnu"

MANIFEST_CANDIDATES = ("manifest-v3.json", "manifest-v2.json", "manifest.json")
LOCK_DIR_CANDIDATES = ("python-install-run2", "python-recovery-run3", "python-install-run1")

# hf-model-inference is the only frozen task whose verifier uses pip, not uvx.
PIP_TASKS = frozenset({"hf-model-inference"})

# Mirrors that task's unchanged uvx invocation so the install-time smoke test
# proves the explicit PyTorch index stays inert offline.
UVX_EXTRA_ARGS = {
    "pytorch-model-cli": (
        "--index", "https://download.pytorch.org/whl/cpu",
        "--index-strategy", "unsafe-best-match",
    ),
}

MINIMAL_SECURITY_PROFILE = "tb2-minimal"
DEPS_ROOT = "/opt/lc-deps"
WHEEL_DIR = DEPS_ROOT + "/wheels"
DEB_DIR = DEPS_ROOT + "/debs"
APT_ROOT = "/opt/lc-apt"
APT_SOURCES = "/etc/apt/sources.list.d/00-lc-tb2-local.list"
APT_CONF = "/etc/apt/apt.conf.d/99-lc-tb2-offline"
PIP_CONF = "/etc/pip.conf"
UV_TOML_SYSTEM = "/etc/uv/uv.toml"

# Git hardening (DIG v2.1 §4, OD-DIG21-2): GIT_CONFIG_* has command-line ``-c`` precedence,
# above system/global/repository config, so no client hook or fsmonitor program runs.
GIT_HOOKS_EMPTY = DEPS_ROOT + "/git-hooks-empty"
APT_EMPTY_LIST = DEPS_ROOT + "/apt-empty.list"
APT_EMPTY_SOURCES = DEPS_ROOT + "/apt-empty-sources"
WORK_DIR = DEPS_ROOT + "/work"
STAGE_DIR = DEPS_ROOT + "/stage"
# uv directory isolation (Design v2 §7.1, DIG-12): every uv location is an LC-created /opt/lc-deps path.
UV_CACHE = DEPS_ROOT + "/uv-cache"
UV_TOOLS = DEPS_ROOT + "/uv-tools"
UV_PYTHON = DEPS_ROOT + "/uv-python"
UV_ISOLATION = {
    "UV_CACHE_DIR": UV_CACHE,
    "UV_TOOL_DIR": UV_TOOLS,
    "UV_PYTHON_INSTALL_DIR": UV_PYTHON,
    "UV_NO_CONFIG": "1",
}
ENV_SHIM = (
    "#!/bin/sh\n"
    "# uv shell setup (materialised from the frozen 0.9.5 artifacts)\n"
    'case ":${PATH}:" in\n'
    '    *:"${HOME}/.local/bin":*) ;;\n'
    '    *) export PATH="${HOME}/.local/bin:${PATH}" ;;\n'
    "esac\n"
)
VERIFIER_GIT_ENVIRONMENT = {
    "GIT_CONFIG_COUNT": "2",
    "GIT_CONFIG_KEY_0": "core.hooksPath",
    "GIT_CONFIG_VALUE_0": GIT_HOOKS_EMPTY,
    "GIT_CONFIG_KEY_1": "core.fsmonitor",
    "GIT_CONFIG_VALUE_1": "false",
}
# configure-git-webserver only: a cloned symlink checks out as a plain file.
VERIFIER_GIT_CONFIGURE = {
    "GIT_CONFIG_COUNT": "3",
    "GIT_CONFIG_KEY_2": "core.symlinks",
    "GIT_CONFIG_VALUE_2": "false",
}

# Container-level switches for the verifier phase; they change no official file
# and reach every process the verifier starts, including the unchanged test.sh.
VERIFIER_ENVIRONMENT = {
    "UV_OFFLINE": "1",
    "UV_NO_INDEX": "1",
    "UV_FIND_LINKS": WHEEL_DIR,
    "UV_PYTHON_DOWNLOADS": "never",
    "UV_PYTHON_PREFERENCE": "only-managed",
    "UV_LINK_MODE": "copy",
    "PIP_NO_INDEX": "1",
    "PIP_FIND_LINKS": WHEEL_DIR,
    **UV_ISOLATION,
    **VERIFIER_GIT_ENVIRONMENT,
}

# Bounded, explicitly disclosed deviations from the official dependency steps.
# Neither official network fetch is replayed and neither is claimed to succeed.
COMPATIBILITY = {
    "uv_installer": {
        "official_step": "curl -LsSf https://astral.sh/uv/0.9.5/install.sh | sh",
        "status": "NOT_REPLAYED",
        "detail": (
            "the official step performs two HTTPS fetches (the astral.sh installer and the GitHub "
            "release tarball). Inside the formal verifier container both fail: there is no network "
            "and no byte-exact host route for those hosts. The step therefore contributes an empty "
            "script to `sh` and installs nothing. This is a bounded compatibility deviation, not a "
            "replay: the real uv 0.9.5 uv/uvx binaries are provided from the frozen artifacts at the "
            "exact $HOME/.local/bin paths plus the installer's `env` PATH shim, so the unchanged "
            "script's later `source $HOME/.local/bin/env` and `uvx` calls execute real binaries."
        ),
    },
    "apt": {
        "official_steps": "apt-get update; apt-get install -y <packages>",
        "status": "LOCAL_REPO_SUBSTITUTED",
        "detail": (
            "the official update targets public mirrors the sandbox cannot reach; stale image lists "
            "could shadow the frozen closure. The authenticated .deb closure is installed offline, "
            "published as a local file: repository, and the container source list is switched to it, "
            "so the unchanged update/install lines resolve the exact frozen versions. Public mirrors "
            "are not reachable during the verifier."
        ),
    },
}


class DependencyInstallError(RuntimeError):
    """Raised when a pinned artifact or an install step cannot be honoured."""


@dataclass(frozen=True)
class Artifact:
    role: str
    source: Path
    sha256: str
    size: int

    @property
    def name(self):
        return self.source.name

    def record(self):
        return {"role": self.role, "file": self.name, "sha256": self.sha256, "bytes": self.size}


@dataclass(frozen=True)
class TaskDependencyPlan:
    task_id: str
    dependency_root: Path
    artifacts_dir: Path
    manifest_path: Path
    manifest_sha256: str
    lock: Artifact
    pins: tuple
    wheels: tuple
    uv: Artifact
    uvx: Artifact
    python_runtime: Artifact
    apt_status: str
    apt_requested: tuple
    debs: tuple

    def record(self):
        return {
            "task_id": self.task_id,
            "dependency_root": str(self.dependency_root),
            "manifest": {"path": str(self.manifest_path), "sha256": self.manifest_sha256},
            "lock": {"path": str(self.lock.source), "sha256": self.lock.sha256},
            "uv": {"version": UV_VERSION, **self.uv.record()},
            "python": {"version": PYTHON_VERSION, **self.python_runtime.record()},
            "pins": list(self.pins),
            "wheels": [artifact.record() for artifact in self.wheels],
            "apt": {
                "status": self.apt_status,
                "requested": list(self.apt_requested),
                "debs": [artifact.record() for artifact in self.debs],
            },
        }


def sha256_file(path):
    digest = hashlib.sha256()
    with Path(path).open("rb") as handle:
        for chunk in iter(lambda: handle.read(1 << 20), b""):
            digest.update(chunk)
    return digest.hexdigest()


def _locate(dependency_root):
    root = Path(dependency_root).expanduser().resolve()
    if not root.is_dir():
        raise DependencyInstallError("dependency root is not a directory: " + str(root))
    artifacts = root / "dependency-artifacts"
    if not artifacts.is_dir():
        artifacts = root
    apt_record = root / "apt-merged" / "result.json"
    if not apt_record.is_file():
        apt_record = root / "apt" / "result.json"
    return root, artifacts, (apt_record if apt_record.is_file() else None)


def _load_manifest(artifacts_dir):
    for name in MANIFEST_CANDIDATES:
        candidate = artifacts_dir / name
        if candidate.is_file():
            break
    else:
        raise DependencyInstallError(
            "no dependency manifest in " + str(artifacts_dir)
            + " (looked for " + ", ".join(MANIFEST_CANDIDATES) + ")"
        )
    rows = json.loads(candidate.read_text())
    if not isinstance(rows, list) or not rows:
        raise DependencyInstallError("dependency manifest is empty: " + str(candidate))
    by_digest, by_route = {}, {}
    for row in rows:
        route, digest, relative = row.get("path"), row.get("sha256"), row.get("file")
        if not isinstance(route, str) or not route.startswith("/artifacts/"):
            raise DependencyInstallError("invalid artifact route in manifest: " + repr(route))
        if not isinstance(relative, str) or relative.startswith("/") or ".." in Path(relative).parts:
            raise DependencyInstallError("invalid artifact file in manifest: " + repr(relative))
        if not isinstance(digest, str) or len(digest) != 64:
            raise DependencyInstallError("invalid artifact digest in manifest: " + repr(digest))
        if route in by_route:
            raise DependencyInstallError("duplicate artifact route in manifest: " + route)
        by_route[route] = row
        by_digest.setdefault(digest, row)
    return candidate, by_route, by_digest


def resolve_lock(dependency_root, task_id):
    root = Path(dependency_root).expanduser().resolve()
    searched = []
    for name in LOCK_DIR_CANDIDATES:
        candidate = root / name / task_id / "requirements.lock"
        searched.append(candidate)
        if candidate.is_file():
            return candidate
    candidate = root / "requirements" / (task_id + ".lock")
    searched.append(candidate)
    if candidate.is_file():
        return candidate
    raise DependencyInstallError(
        "no frozen requirements.lock for task " + repr(task_id) + "; looked for: "
        + ", ".join(str(path) for path in searched)
    )


def parse_lock(text):
    """Return the ``name==version`` pins and their hashes from a uv lock file."""
    pins, hashes, current = [], {}, None
    for line in text.splitlines():
        stripped = line.strip()
        if not stripped or stripped.startswith("#"):
            continue
        if stripped.startswith("--hash=sha256:"):
            if current is None:
                raise DependencyInstallError("lock hash without a requirement: " + stripped)
            hashes[current].append(stripped.split(":", 1)[1].split()[0])
            continue
        token = stripped.rstrip("\\").strip()
        if "==" not in token:
            raise DependencyInstallError("unsupported lock requirement line: " + stripped)
        name, version = token.split("==", 1)
        current = name.strip() + "==" + version.strip()
        if current in hashes:
            raise DependencyInstallError("duplicate lock requirement: " + current)
        hashes[current] = []
        pins.append(current)
    if not pins:
        raise DependencyInstallError("lock file declares no requirements")
    missing = [pin for pin in pins if not hashes[pin]]
    if missing:
        raise DependencyInstallError("lock requirements without hashes: " + ", ".join(missing))
    return pins, hashes


def _artifact(role, row, base):
    path = (Path(base) / row["file"]).resolve()
    if not path.is_file():
        raise DependencyInstallError("missing frozen artifact: " + str(path))
    size = path.stat().st_size
    if "bytes" in row and int(row["bytes"]) != size:
        raise DependencyInstallError("artifact size changed: " + str(path))
    return Artifact(role, path, row["sha256"], size)


def build_plan(dependency_root, task_id, verify=True, python_runtime=None):
    """Resolve and (by default) hash-verify the frozen closure of one task.

    ``python_runtime`` optionally replaces the bundled runtime with another
    hash-pinned CPython archive (``{"file": path, "sha256": digest}``).
    """
    if not isinstance(task_id, str) or not task_id:
        raise DependencyInstallError("task_id must be a non-empty string")
    root, artifacts_dir, apt_record = _locate(dependency_root)
    manifest_path, by_route, by_digest = _load_manifest(artifacts_dir)
    lock_path = resolve_lock(root, task_id)
    pins, hashes = parse_lock(lock_path.read_text())

    wheels = {}
    for pin in pins:
        for digest in hashes[pin]:
            row = by_digest.get(digest)
            if row is None:
                raise DependencyInstallError(
                    "no frozen wheel with digest " + digest + " for " + pin + " (task " + task_id + ")"
                )
            artifact = _artifact("wheel", row, artifacts_dir)
            wheels.setdefault(artifact.sha256, artifact)
    wheels = tuple(wheels[digest] for digest in sorted(wheels))

    try:
        uv = _artifact("uv", by_route["/artifacts/uv"], artifacts_dir)
        uvx = _artifact("uvx", by_route["/artifacts/uvx"], artifacts_dir)
        if python_runtime is None:
            python_runtime = _artifact("python-runtime", by_route["/artifacts/python-runtime.tar.gz"], artifacts_dir)
        else:
            source = Path(python_runtime["file"]).resolve()
            python_runtime = Artifact("python-runtime", source, python_runtime["sha256"], source.stat().st_size)
    except KeyError as missing:
        raise DependencyInstallError("dependency manifest is missing required artifact " + str(missing)) from None

    if apt_record is None:
        raise DependencyInstallError(
            "no authenticated apt prefetch record under " + str(root) + " (expected apt-merged/result.json)"
        )
    rows = json.loads(apt_record.read_text())
    row = next((item for item in rows if item.get("task") == task_id), None)
    if row is None:
        raise DependencyInstallError("apt prefetch record has no entry for task " + repr(task_id))
    apt_status = row.get("status", "UNKNOWN")
    if apt_status == "BLOCKED":
        raise DependencyInstallError("apt prefetch is blocked for " + task_id + ": " + str(row.get("error")))
    if apt_status not in {"PREFETCHED", "NOT_REQUIRED"}:
        raise DependencyInstallError("unexpected apt prefetch status " + repr(apt_status) + " for " + task_id)
    apt_requested = tuple(row.get("requested") or row.get("packages") or ())
    debs = tuple(_artifact("deb", item, apt_record.parent) for item in row.get("files") or ())
    lock = Artifact("lock", lock_path, sha256_file(lock_path), lock_path.stat().st_size)
    frozen_path = root.parent / 'tb2-formal-baseline-20261105/DEPENDENCY_LOCKS.json'
    frozen_rows = json.loads(frozen_path.read_text())
    frozen_lock = next((item for item in frozen_rows if item['task'] == task_id), None)
    if frozen_lock is None or lock.sha256 != frozen_lock['sha256']:
        raise DependencyInstallError('requirements.lock differs from frozen baseline for ' + task_id)

    if verify:
        for artifact in (uv, uvx, python_runtime, lock, *wheels, *debs):
            actual = sha256_file(artifact.source)
            if actual != artifact.sha256:
                raise DependencyInstallError(
                    "artifact digest mismatch: " + str(artifact.source)
                    + " expected " + artifact.sha256 + " got " + actual
                )

    return TaskDependencyPlan(
        task_id=task_id,
        dependency_root=root,
        artifacts_dir=artifacts_dir,
        manifest_path=manifest_path,
        manifest_sha256=sha256_file(manifest_path),
        lock=lock,
        pins=tuple(pins),
        wheels=wheels,
        uv=uv,
        uvx=uvx,
        python_runtime=python_runtime,
        apt_status=apt_status,
        apt_requested=apt_requested,
        debs=debs,
    )


def validate_dependency_artifacts(dependency_root, task_ids=None, verify=True):
    """No-Docker validation API: hashes, closure coverage and apt prefetch state."""
    root = Path(dependency_root).expanduser().resolve()
    if task_ids is None:
        discovered = []
        for name in LOCK_DIR_CANDIDATES:
            discovered.extend(path.parent.name for path in (root / name).glob("*/requirements.lock"))
        task_ids = tuple(dict.fromkeys(discovered))
    report = {"dependency_root": str(root), "tasks": {}, "status": "VALID"}
    for task_id in task_ids:
        try:
            plan = build_plan(root, task_id, verify=verify)
            report["tasks"][task_id] = {
                "status": "VALID",
                "lock_sha256": plan.lock.sha256,
                "pins": list(plan.pins),
                "wheels": len(plan.wheels),
                "wheel_bytes": sum(artifact.size for artifact in plan.wheels),
                "apt_status": plan.apt_status,
                "debs": len(plan.debs),
                "deb_bytes": sum(artifact.size for artifact in plan.debs),
            }
        except DependencyInstallError as error:
            report["tasks"][task_id] = {"status": "INVALID", "error": str(error)}
            report["status"] = "INVALID"
    return report


def _clip(value, limit=4000):
    text = "" if value is None else str(value)
    return text if len(text) <= limit else "..." + text[-limit:]


def _utc_now():
    return datetime.now(timezone.utc).isoformat(timespec="seconds")


async def _run(environment, record, name, command, *, user="root", timeout=600, fatal=True):
    result = await environment.exec(command=command, user=user, timeout_sec=timeout, env=None)
    exit_code = int(getattr(result, "return_code", 1))
    entry = {
        "name": name,
        "command": command,
        "exit": exit_code,
        "stdout": _clip(getattr(result, "stdout", "")),
        "stderr": _clip(getattr(result, "stderr", "")),
    }
    record["steps"].append(entry)
    if fatal and exit_code != 0:
        detail = entry["stderr"] or entry["stdout"] or "(no output)"
        raise DependencyInstallError(name + " failed with exit " + str(exit_code) + ": " + detail)
    return result


def _uv_config():
    return (
        "# TB2 offline verifier configuration; every artifact is hash-pinned.\n"
        "no-index = true\n"
        'find-links = ["' + WHEEL_DIR + '"]\n'
        'python-downloads = "never"\n'
        'link-mode = "copy"\n'
    )


def _pip_config():
    return "[global]\nno-index = true\nfind-links = " + WHEEL_DIR + "\n"


def _apt_sources():
    return "deb [trusted=yes] file:" + APT_ROOT + " ./\n"


def _apt_conf():
    return (
        "// TB2 offline verifier: fail remote sources fast, use the local hash-pinned repo.\n"
        'Acquire::Retries "0";\n'
        'Acquire::http::Timeout "3";\n'
        'Acquire::https::Timeout "3";\n'
        'Acquire::ftp::Timeout "3";\n'
    )


def _uvx_command(plan, home):
    parts = [shlex.quote(home + "/.local/bin/uvx"), "-p", "3.13"]
    for pin in plan.pins:
        parts.extend(["-w", shlex.quote(pin)])
    parts.extend(UVX_EXTRA_ARGS.get(plan.task_id, ()))
    parts.extend(["pytest", "--version"])
    return " ".join(parts)


def _uv_exports(home_q):
    return "export HOME=" + home_q + " " + " ".join(k + "=" + shlex.quote(v) for k, v in UV_ISOLATION.items())


def _place(staged, target, mode):
    """Design v2 §7.2: never follow a link at the target; ``rm -f`` then ``mv -T`` from the LC stage."""
    directory = shlex.quote(posixpath.dirname(target))
    target = shlex.quote(target)
    return ("mkdir -p " + directory + " && test ! -L " + directory + " && chmod " + mode + " " + staged
            + " && rm -f " + target + " && mv -T " + staged + " " + target)


def _write_text(name, target, body, mode="0644"):
    staged = STAGE_DIR + "/" + name
    return "set -eu; cat > " + staged + " <<'LC_TB2_EOF'\n" + body + "LC_TB2_EOF\n" + _place(staged, target, mode)


def _text_sha256(text):
    return hashlib.sha256(text.encode()).hexdigest()


def expected_writes(plan, home):
    """Planned preinstall writes for the DIG V1 check (Design v2 §7.5 items 1, 2, 4).

    ``{path: [kind, value]}``: ``file`` with its SHA-256; ``runtime`` marks the managed CPython
    directory whose members come from the frozen archive inventory. LC directories, frozen deb
    members and package databases are judged by ``verifier_integrity`` itself.
    """
    rows = {
        home + "/.local/bin/uv": ["file", plan.uv.sha256],
        home + "/.local/bin/uvx": ["file", plan.uvx.sha256],
        "/usr/local/bin/uv": ["file", plan.uv.sha256],
        "/usr/local/bin/uvx": ["file", plan.uvx.sha256],
        home + "/.local/bin/env": ["file", _text_sha256(ENV_SHIM)],
        UV_TOML_SYSTEM: ["file", _text_sha256(_uv_config())],
        home + "/.config/uv/uv.toml": ["file", _text_sha256(_uv_config())],
        PIP_CONF: ["file", _text_sha256(_pip_config())],
        UV_PYTHON + "/" + PYTHON_INSTALL_DIRNAME: ["runtime", plan.python_runtime.sha256],
    }
    if plan.apt_status == "PREFETCHED" and plan.debs:
        rows[APT_SOURCES] = ["file", _text_sha256(_apt_sources())]
        rows[APT_CONF] = ["file", _text_sha256(_apt_conf())]
    return rows


async def finalize_ownership(environment, record, plan, home, uid, gid):
    home_q = shlex.quote(home)
    roots = DEPS_ROOT
    if plan.apt_status == 'PREFETCHED':
        if not plan.debs:
            raise DependencyInstallError('PREFETCHED requires authenticated deb artifacts')
        roots += ' ' + APT_ROOT
    await _run(environment, record, 'finalize-ownership',
        'set -eu; test -d ' + DEPS_ROOT + '; '
        + ('test -d ' + APT_ROOT + '; test -s ' + APT_ROOT + '/Packages; ' if plan.apt_status == 'PREFETCHED' else '')
        + 'if [ -d ' + home_q + '/.local ]; then chown -R ' + uid + ':' + gid + ' ' + home_q + '/.local; fi; '
        + 'if [ -d ' + home_q + '/.cache/uv ]; then chown -R ' + uid + ':' + gid + ' ' + home_q + '/.cache/uv; fi; '
        + 'chmod -R a+rX ' + roots, timeout=300)


@dataclass(frozen=True)
class AgentStopProof:
    """Host proof that one Agent container and its cgroup hold no live process.

    Only ``VerifierBackend.verify_stopped_and_cgroup_empty`` creates it, after Docker inspect,
    the original process and the cgroup were checked. It is not the final verification
    state; that remains ``_verification_started``.
    """
    run_id: str
    container_id: str
    pid: int
    start: int
    cgroup: str
    running: bool
    state_pid: int
    original_process_alive: bool
    cgroup_state: str
    verified_at: str = field(default_factory=lambda: datetime.now(timezone.utc).isoformat())

    def complete(self):
        return (all(type(value) is str and value for value in (self.run_id, self.container_id, self.cgroup, self.verified_at))
                and type(self.pid) is int and self.pid > 0 and type(self.start) is int
                and self.running is False and type(self.state_pid) is int and self.state_pid == 0
                and self.original_process_alive is False and self.cgroup_state in ("empty", "removed"))


@dataclass(frozen=True)
class MinimalAgentStop:
    """Host proof that the Agent container is stopped, available on any Docker host.

    The TB2-Minimal profile (OD-M1/M3) rests on ``docker stop`` plus ``docker inspect`` showing
    ``Running=false`` and ``State.Pid == 0``; it does not claim native cgroup or ``/proc`` evidence,
    which macOS + Docker Desktop cannot produce. Only an environment that declares the explicit
    ``tb2-minimal`` security profile may present this proof, and only for the bound container.
    """
    run_id: str
    container_id: str
    running: bool
    state_pid: int
    finished_at: str
    security_profile: str = "tb2-minimal"
    verified_at: str = field(default_factory=lambda: datetime.now(timezone.utc).isoformat())

    def complete(self):
        return (self.security_profile == "tb2-minimal"
                and all(type(value) is str and value for value in (self.run_id, self.container_id, self.verified_at))
                and type(self.running) is bool and self.running is False
                and type(self.state_pid) is int and self.state_pid == 0)


def require_agent_stopped(environment):
    """Return the current run's Host Agent stop proof; ``_verification_started`` never substitutes for it."""
    proof = getattr(environment, "_agent_execution_stopped", None)
    profile = getattr(environment, "_security_profile", None)
    if type(proof) is AgentStopProof:
        reason = None
    elif type(proof) is MinimalAgentStop and profile == MINIMAL_SECURITY_PROFILE:
        reason = None
    else:
        reason = "no Host Agent stop proof"
    if reason is None:
        if (proof.run_id, proof.container_id) != getattr(environment, "_agent_stop_binding", None):
            reason = "proof is not for the current run and Agent container"
        elif not proof.complete():
            reason = "incomplete Agent stop proof"
        else:
            return proof
    raise DependencyInstallError(
        "verifier dependencies must be installed only after every Agent process has stopped: " + reason)


async def install_verifier_dependencies(environment, dependency_root, task_id, *, ledger=None, python_runtime=None):
    """Install the frozen verifier closure into a stopped-agent container.

    The Host stop proof and its current binding are required before plan resolution,
    ``exec`` or ``upload_file``. The proof does not authorize test publication.
    """
    require_agent_stopped(environment)
    # DIG Design v2 §7.4: a CLEAN/REVIEW F and V0 == F bound to the current main, before any command.
    gate = getattr(environment, "dig_gate", None)
    if gate is not None:
        await gate()
    plan = build_plan(dependency_root, task_id, python_runtime=python_runtime)
    record = {
        "schema": "lc-tb2-verifier-dependencies/1",
        "task_id": task_id,
        "plan": plan.record(),
        "compatibility": COMPATIBILITY,
        "network": "denied",
        "official_verifier_executed": False,
        "started": _utc_now(),
        "uploads": [],
        "steps": [],
    }
    if ledger is not None:
        ledger.append("verifier_dependencies", status="started", task_id=task_id)

    identity = await _run(
        environment, record, "probe-verifier-user",
        'printf "%s\\n" "$(id -u)" "$(id -g)" "$HOME"', user=None, timeout=120,
    )
    lines = [line.strip() for line in (identity.stdout or "").splitlines() if line.strip()]
    if len(lines) != 3:
        raise DependencyInstallError("could not resolve the verifier user identity")
    uid, gid, home = lines
    if not home.startswith("/"):
        raise DependencyInstallError("unexpected verifier HOME: " + repr(home))
    home_q = shlex.quote(home)
    record["verifier_user"] = {"uid": uid, "gid": gid, "home": home}
    record["expected_writes"] = expected_writes(plan, home)

    await _run(
        environment, record, "prepare-dependency-root",
        "set -eu; rm -rf " + DEPS_ROOT + " " + APT_ROOT
        + "; mkdir -p " + " ".join((WHEEL_DIR, DEB_DIR, GIT_HOOKS_EMPTY, STAGE_DIR, WORK_DIR, UV_PYTHON, DEPS_ROOT + "/py"))
        + "; mkdir -p " + home_q + "/.local/bin; test ! -L " + home_q + "/.local; test ! -L " + home_q + "/.local/bin",
        timeout=120,
    )

    uploads = [
        (plan.uv, DEPS_ROOT + "/uv"),
        (plan.uvx, DEPS_ROOT + "/uvx"),
        (plan.python_runtime, DEPS_ROOT + "/python-runtime.tar.gz"),
        (plan.lock, DEPS_ROOT + "/requirements.lock"),
    ]
    uploads.extend((artifact, WHEEL_DIR + "/" + artifact.name) for artifact in plan.wheels)
    uploads.extend((artifact, DEB_DIR + "/" + artifact.name) for artifact in plan.debs)
    for artifact, target in uploads:
        await environment.upload_file(artifact.source, target)
        record["uploads"].append({"role": artifact.role, "file": artifact.name, "target": target,
                                  "sha256": artifact.sha256})

    listing = "".join(artifact.sha256 + "  " + target + "\n" for artifact, target in uploads)
    handle, staging = tempfile.mkstemp(prefix="lc-tb2-checksums-" + task_id + "-", suffix=".txt")
    try:
        with open(handle, "w") as out:
            out.write(listing)
        await environment.upload_file(staging, DEPS_ROOT + "/SHA256SUMS")
    finally:
        Path(staging).unlink(missing_ok=True)
    record["uploads"].append({"role": "checksums", "file": "SHA256SUMS", "target": DEPS_ROOT + "/SHA256SUMS"})
    await _run(
        environment, record, "verify-uploaded-artifacts",
        "cd " + DEPS_ROOT + " && sha256sum -c --strict SHA256SUMS", timeout=600,
    )

    binaries = ((plan.uv, "uv", home + "/.local/bin/uv"), (plan.uvx, "uvx", home + "/.local/bin/uvx"),
                (plan.uv, "uv", "/usr/local/bin/uv"), (plan.uvx, "uvx", "/usr/local/bin/uvx"))
    await _run(
        environment, record, "install-uv-binaries",
        "set -eu; " + "; ".join("install -m 0755 " + DEPS_ROOT + "/" + source + " " + STAGE_DIR + "/" + source
                                + "; " + _place(STAGE_DIR + "/" + source, target, "0755")
                                for _, source, target in binaries),
        timeout=300,
    )
    await _run(environment, record, "install-uv-env-shim",
               _write_text("env", home + "/.local/bin/env", ENV_SHIM), timeout=120)

    # Managed CPython only below /opt/lc-deps/uv-python (Design v2 §7.1); never ~/.local/share/uv.
    await _run(
        environment, record, "install-managed-python",
        "set -eu; tar -xzf " + DEPS_ROOT + "/python-runtime.tar.gz -C " + DEPS_ROOT + "/py"
        + "; mv -T " + DEPS_ROOT + "/py/python " + UV_PYTHON + "/" + PYTHON_INSTALL_DIRNAME
        + "; " + UV_PYTHON + "/" + PYTHON_INSTALL_DIRNAME + "/bin/python3.13 --version",
        timeout=600,
    )

    for name, path, body in (
        ("write-uv-config-system", UV_TOML_SYSTEM, _uv_config()),
        ("write-uv-config-user", home + "/.config/uv/uv.toml", _uv_config()),
        ("write-pip-config", PIP_CONF, _pip_config()),
    ):
        await _run(environment, record, name, _write_text(name, path, body), timeout=120)

    # Design v2 §7.3: Agent-left indexes and debs can never satisfy an offline install.
    await _run(
        environment, record, "clear-apt-caches",
        "set -eu; for d in /var/lib/apt/lists /var/cache/apt /var/cache/apt/archives; do"
        " if [ -e \"$d\" ] || [ -L \"$d\" ]; then test ! -L \"$d\"; test -d \"$d\"; fi; done;"
        " rm -rf /var/lib/apt/lists/*; rm -f /var/cache/apt/archives/*.deb /var/cache/apt/*.bin",
        timeout=120,
    )

    if plan.apt_status == "PREFETCHED" and plan.debs:
        await _run(
            environment, record, "build-local-apt-repository",
            "set -eu; mkdir -p " + APT_ROOT + "/pool; cd " + APT_ROOT + "; : > Packages; i=0;"
            " for deb in " + DEB_DIR + "/*.deb; do"
            "   i=$((i+1));"
            "   safe=$(printf '%04d_%s' \"$i\" \"$(basename \"$deb\")\" | tr -c 'A-Za-z0-9._-' '_');"
            "   cp \"$deb\" \"pool/$safe\";"
            "   dpkg-deb -f \"pool/$safe\" >> Packages;"
            "   printf 'Filename: pool/%s\\nSize: %s\\nSHA256: %s\\n\\n' \"$safe\""
            " \"$(stat -c%s \"pool/$safe\")\" \"$(sha256sum \"pool/$safe\" | cut -d' ' -f1)\" >> Packages;"
            " done;"
            " gzip -9 -n -c Packages > Packages.gz;"
            " { printf 'Origin: lc-tb2-local\\nLabel: lc-tb2-local\\nSuite: lc-tb2-local\\nCodename: lc-tb2-local\\n';"
            "   printf 'Architectures: %s\\nComponents:\\n' \"$(dpkg --print-architecture)\";"
            "   printf 'Date: Thu, 05 Nov 2026 00:00:00 GMT\\nSHA256:\\n';"
            "   printf ' %s %s Packages\\n' \"$(sha256sum Packages | cut -d' ' -f1)\" \"$(stat -c%s Packages)\";"
            "   printf ' %s %s Packages.gz\\n' \"$(sha256sum Packages.gz | cut -d' ' -f1)\" \"$(stat -c%s Packages.gz)\";"
            " } > Release; chmod -R a+rX " + APT_ROOT,
            timeout=600,
        )
        await _run(
            environment, record, "install-debs-offline",
            # Private, LC-created empty source list/dir under /opt/lc-deps (Design v2 §7.6, DIG-20).
            "set -eu; mkdir -p " + APT_EMPTY_SOURCES + "; : > " + APT_EMPTY_LIST + ";"
            " apt-get -y -o Dir::Etc::sourcelist=" + APT_EMPTY_LIST + " -o Dir::Etc::sourceparts=" + APT_EMPTY_SOURCES
            + " install " + DEB_DIR + "/*.deb >/dev/null && apt-get check",
            timeout=900,
        )
        await _run(
            environment, record, "publish-local-apt-repository",
            # Only the container's source list moves to the local repository;
            # no official file is edited.
            "set -eu; mkdir -p /etc/apt/sources.list.d; test ! -L /etc/apt/sources.list.d;"
            " if [ -f /etc/apt/sources.list ]; then mv -T /etc/apt/sources.list /etc/apt/sources.list.lc-tb2-disabled; fi;"
            " for f in /etc/apt/sources.list.d/*; do"
            "   [ -e \"$f\" ] || [ -L \"$f\" ] || continue;"
            "   case \"$f\" in " + APT_SOURCES + ") continue;; esac;"
            "   mv -T \"$f\" \"$f.lc-tb2-disabled\";"
            " done\n"
            + _write_text("apt-sources", APT_SOURCES, _apt_sources()) + "\n"
            + _write_text("apt-conf", APT_CONF, _apt_conf()),
            timeout=120,
        )
        await _run(environment, record, "apt-get-update", "apt-get update", timeout=600, fatal=False)
        requested = " ".join(shlex.quote(name) for name in plan.apt_requested)
        if requested:
            await _run(
                environment, record, "apt-get-install-official-packages",
                "apt-get install -y --no-download " + requested + " && apt-get check",
                timeout=900,
            )

    if plan.task_id in PIP_TASKS:
        await _run(
            environment, record, "pip-preinstall-locked-closure",
            "pip install --no-index --find-links " + WHEEL_DIR
            + " --require-hashes -r " + DEPS_ROOT + "/requirements.lock",
            timeout=900,
        )
        await _run(
            environment, record, "pip-closure-check",
            "pip check && pytest --version && pip --version", timeout=300,
        )
    else:
        await _run(
            environment, record, "uv-managed-python-resolution",
            _uv_exports(home_q) + "; " + home_q + "/.local/bin/uv python find 3.13",
            user=None, timeout=300,
        )
        await _run(
            environment, record, "uvx-offline-resolution",
            # Private cwd and cache under /opt/lc-deps: no Agent-writable /tmp configuration is discovered.
            "cd " + WORK_DIR + " && " + _uv_exports(home_q) + " && " + _uvx_command(plan, home),
            user=None, timeout=900,
        )

    await finalize_ownership(environment, record, plan, home, uid, gid)

    record["finished"] = _utc_now()
    record["status"] = "INSTALLED"
    if ledger is not None:
        ledger.append(
            "verifier_dependencies",
            status="installed",
            task_id=task_id,
            wheel_count=len(plan.wheels),
            deb_count=len(plan.debs),
            uv_version=UV_VERSION,
            python_version=PYTHON_VERSION,
        )
    return record

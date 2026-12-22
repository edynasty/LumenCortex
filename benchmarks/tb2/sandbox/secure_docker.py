"""TB2-only Docker boundary; no installed Harbor or task files are changed."""
import asyncio
import hashlib
import json
import os
from pathlib import Path
from posixpath import normpath
import shutil
import tempfile
import time
from shlex import quote as shlex_quote

from harbor.environments.docker.docker import DockerEnvironment
from admission import require_scope
import host_transfer
import minimal_probe
from verifier_backend import VerifierBackend
from verifier_observability import require_verifier_network, transition as verifier_transition
from verifier_policy import (PolicyBlocked, agent_projection_problem, docker_dns_nat_problem, minimal_batch, minimal_batch_sha256, min01,
                             verifier_projection_problem)
from verifier_release import load_release
import verifier_integrity as dig

HERE = Path(__file__).resolve().parent
GUARD = "lc-network-guard"
GUARD_IMAGE = "sha256:38d54ca51847c7ee3ff1013325ea7a9ce2411eb14f3773e4cd24e7189a14270b"
SERVICES = "lc-agent-services"
HF_ENDPOINT = "http://host.docker.internal:18281/hf"
HF_MIRROR = "hf-model-mirror/HF_MIRROR_MANIFEST.json"
PACKAGE_PORT = 18282
# Host-side evidence of SecureDocker, the Verifier backend and observability: <trial>/lc-dig/sandbox/<name>.
EVIDENCE_DIRNAME = "sandbox"
PROBE_TIMEOUT = 240
IMAGE_ID = dig.IMAGE_ID
PYPI_POLICY = "pypi-policy/AGENT_PACKAGE_NETWORK_POLICY.json"
PACKAGE_CA = "/etc/lc-tb2/package-registry-ca.pem"
RUNTIME_MANIFEST = "python-runtime/RUNTIME_MANIFEST.json"
AGENT_ENV_DEFAULTS = {"HF_ENDPOINT": "https://huggingface.co"}
# Same for every task: HTTPS clients (pip, uv, urllib, requests) reach only the
# registry proxy; it terminates TLS with the cohort CA mounted at PACKAGE_CA.
# Plain HTTP keeps no proxy, so the model/artifact ports stay direct and every
# other destination is dropped by the guard. Never committed into the snapshot:
# docker exec -e is per process, so the Verifier inherits none of it.
PACKAGE_EXEC_ENV = {
    "HTTPS_PROXY": "http://host.docker.internal:%d" % PACKAGE_PORT,
    "https_proxy": "http://host.docker.internal:%d" % PACKAGE_PORT,
    "NO_PROXY": "localhost,127.0.0.1,::1,host.docker.internal",
    "no_proxy": "localhost,127.0.0.1,::1,host.docker.internal",
    "PIP_CERT": PACKAGE_CA, "SSL_CERT_FILE": PACKAGE_CA, "REQUESTS_CA_BUNDLE": PACKAGE_CA,
}
# Native official CPython, pinned by manifest digest and never pulled at run
# time. An emulated reader traps on cross-process /proc reads under Rosetta.
LISTENER_IMAGE = "python@sha256:cad9a2c871761c413caa6fdd6441c783451e740a48aaeba60ae62a8b53525ef6"
LISTENER_SCAN_SHA256 = "5b629af30f24b2110771b95bbf96b1185357d148013d8bae371e85835ca2ce39"
DROP_ENV = ("WERKZEUG_RUN_MAIN", "WERKZEUG_SERVER_FD", "LISTEN_FDS", "LISTEN_PID", "NOTIFY_SOCKET")


def docker_resolver_port(document):
    rows = [(kind, value) for entry in document["nftables"] for kind, value in entry.items()
            if kind != "metainfo"]
    if docker_dns_nat_problem(rows) is not None:
        raise PolicyBlocked("listener_inventory: resolver_nat_unverified")
    return next(m["right"] for kind, row in rows if kind == "rule" and row["chain"] == "DOCKER_POSTROUTING"
                for expr in row["expr"] if (m := expr.get("match", {}))
                and m["left"].get("payload") == {"protocol": "tcp", "field": "sport"})


def launch_candidates(proc):
    """Original argv; title-rewritten daemons (sshd/nginx) from their title or name.

    ``exe`` is used only when it is the program itself: under amd64 emulation it is
    the emulator (e.g. /run/rosetta/rosetta). Bare names are resolved to absolute
    paths in the services container at launch time.
    """
    import re
    argv, exe = proc["argv"], proc["exe"]
    native_exe = exe if exe and not exe.startswith(("/run/rosetta/", "/usr/bin/qemu-", "/usr/libexec/qemu")) else None
    candidates = []
    if argv and ":" not in argv[0] and " " not in argv[0]:
        return [argv]
    joined = " ".join(argv)
    name = joined.split(":", 1)[0].split()[0] if joined else ""
    title = re.match(r"^\S+: (?:master process )?(.*?)(?: \[listener\].*)?$", joined)
    if title:
        tokens = title.group(1).split()
        if tokens and Path(tokens[0]).name == Path(name).name:
            candidates.append(tokens)
    if native_exe:
        candidates.append([native_exe])
    if name and "/" not in name and re.fullmatch(r"[A-Za-z0-9._+-]+", name):
        candidates.append([name])
    unique = []
    for argv in candidates:
        if argv not in unique:
            unique.append(argv)
    return unique


def utc():
    import datetime
    return datetime.datetime.now(datetime.timezone.utc).isoformat()


def execution_pipeline(scope):
    """Formal-pipeline launch metadata, or None for legacy acceptance scopes.

    The formal pipeline declares where the frozen verifier artifacts live; the
    legacy ``environment-acceptance`` scopes carry no such metadata and keep
    their historical behaviour unchanged.
    """
    metadata = scope.get("metadata") or {}
    pipeline = metadata.get("execution_pipeline")
    if pipeline is None:
        return None
    if not isinstance(pipeline, dict) or set(pipeline) not in ({'workspace', 'dependency_root'}, {'workspace', 'dependency_root', 'environment_assets'}):
        raise ValueError('execution_pipeline metadata has unsupported paths')
    for key in pipeline:
        if not isinstance(pipeline[key], str) or not pipeline[key]:
            raise ValueError("execution_pipeline." + key + " must be a non-empty path string")
    return pipeline


class SecureDocker(DockerEnvironment):
    """Default deny installed before main; fresh processes before tests upload.

    Dependencies are exposed by artifact_server, never a general HTTP proxy.
    The model destination must be an existing scoped admission listener.
    """
    _dig = None    # DIG session; set by __init__ for formal-pipeline Trials of the four DIG tasks

    def __init__(self, *args, model_port=18180, artifact_port=18281, **kwargs):
        self._launch_scope = require_scope()
        self._pipeline = execution_pipeline(self._launch_scope)
        from pipeline import COGNITIVE_V1_MINIMAL_COHORT, STRICT_COGNITIVE_COHORTS, security_profile_for_cohort
        self._cohort_id = (self._launch_scope.get("metadata") or {}).get("cohort_id")
        self._security_profile = security_profile_for_cohort(self._cohort_id)
        self._minimal = self._security_profile == "tb2-minimal"
        if (self._cohort_id in STRICT_COGNITIVE_COHORTS or self._minimal) and self._pipeline is None:
            raise ValueError("strict Cognitive Core cohort requires the formal execution pipeline")
        self._formal_transition_attempted = False
        self._minimal_transition_attempted = False
        self._minimal_run_id = None
        self._agent_gateway = None
        self._agent_container = None
        self._current_verifier_network = None
        self._verifier_release = None
        if self._launch_scope["kind"] == "scheduler" or self._cohort_id == COGNITIVE_V1_MINIMAL_COHORT:
            metadata = self._launch_scope["metadata"]
            if (hashlib.sha256(Path(__file__).read_bytes()).hexdigest() != metadata.get("environment_sha256")
                    or hashlib.sha256((HERE / "guard.sh").read_bytes()).hexdigest() != metadata.get("sandbox_policy_sha256")):
                raise RuntimeError("sandbox source/policy changed after admission")
        if self._cohort_id == COGNITIVE_V1_MINIMAL_COHORT:
            self._check_verifier_release()
        self.model_port, self.artifact_port = int(model_port), int(artifact_port)
        if self.model_port != 18180 or self.artifact_port != 18281:
            raise ValueError("only fixed scoped admission18180 and artifact18281 ports allowed")
        self._keepalive = Path(os.environ["LC_TB2_KEEPALIVE"]).resolve()
        if hashlib.sha256(self._keepalive.read_bytes()).hexdigest() != os.environ["LC_TB2_KEEPALIVE_SHA256"]:
            raise ValueError("trusted keepalive digest mismatch")
        kwargs["auto_mounting"] = False
        kwargs["enable_environment_dir_upload"] = False
        if kwargs.get("mounts") or kwargs.get("extra_docker_compose"):
            raise ValueError("sandbox forbids host mounts and compose overrides")
        # Policies are enforced by the guard, not Harbor's DNS/ICMP-permissive sidecar.
        kwargs.pop("network_policy", None)
        kwargs.pop("phase_network_policies", None)
        super().__init__(*args, **kwargs)
        if self._is_windows_container or self._environment_docker_compose_path.exists():
            raise ValueError("only single-service Linux TB2 images supported")
        if not self.task_env_config.docker_image:
            raise ValueError("prebuilt official task image required; no runtime builds")
        self._host_mounts = []
        self._boundary_tmp = tempfile.TemporaryDirectory(prefix="lc-tb2-")
        self._boundary_path = Path(self._boundary_tmp.name) / "boundary.json"
        self._snapshot_image = None
        self._verification_started = False
        self._agent_execution_stopped = None
        self._agent_stop_binding = None
        self._verifier_environment = {}
        self._agent_environment = {}
        if (self._pipeline is not None and self._pipeline.get("environment_assets") and self._task_id() == "hf-model-inference"
                and (Path(self._pipeline["environment_assets"]) / HF_MIRROR).is_file()):
            # huggingface_hub's documented endpoint switch: the Agent itself downloads
            # the frozen official revision from the hash-pinned artifact listener.
            self._agent_environment = {"HF_ENDPOINT": HF_ENDPOINT}
        self._package_port = None
        self._package_ca = None
        if self._pipeline is not None and self._pipeline.get("environment_assets"):
            policy = Path(self._pipeline["environment_assets"]) / PYPI_POLICY
            if policy.is_file():
                # One package policy for every task: no task or package list exists.
                self._package_port = PACKAGE_PORT
                self._package_ca = (policy.parent / json.loads(policy.read_text())["ca_cert"]).resolve(strict=True)
        self._services = []
        # Every LC host-side record lives in one host-private directory that no Harbor transfer fills from,
        # or uploads into, a container (R2IR-B-F2, R2IR-B-F5); files are created exclusively and never via a link.
        paths = self.trial_paths
        paths.trial_dir.mkdir(parents=True, exist_ok=True)
        private = dig.PrivateDir(paths.trial_dir / dig.PRIVATE_DIRNAME,
                                 forbidden=(paths.agent_dir, paths.user_agent_dir, paths.verifier_dir,
                                            paths.artifacts_dir, paths.trial_dir / "steps"))
        self._evidence = private.subdir(EVIDENCE_DIRNAME)
        self._dig = None
        if self._pipeline is not None and self._task_id() in dig.TASKS:
            # DIG lc-tb2-dig/2.2: Host-side integrity gate around the Verifier (formal pipeline only).
            self._dig = dig.Session(self._task_id(), None, private, trial=paths.trial_dir.name)
        self._write_boundary()

    def _write_boundary(self):
        main = {
            "network_mode": "service:lc-network-guard",
            "cap_drop": ["NET_ADMIN", "NET_RAW", "SYS_ADMIN", "SYS_PTRACE", "BPF"],
            "security_opt": ["no-new-privileges:true"],
            "depends_on": {"lc-network-guard": {"condition": "service_healthy"}},
            "entrypoint": ["/lc-trusted-keepalive"], "command": [],
            "volumes": [{"type": "bind", "source": str(self._keepalive), "target": "/lc-trusted-keepalive", "read_only": True},
                        # Agent phase only (the Verifier boundary below never mounts it); public cert, no key.
                        *([{"type": "bind", "source": str(self._package_ca), "target": PACKAGE_CA, "read_only": True}]
                          if self._package_ca and not self._snapshot_image else [])],
        }
        if self._snapshot_image:
            # docker commit bakes the Agent-phase ENV into the snapshot; restore the
            # library default so the Verifier sees no adapter download endpoint.
            reset = {k: AGENT_ENV_DEFAULTS[k] for k in self._agent_environment}
            if reset or self._verifier_environment:
                # Formal pipeline only: the documented uv/pip offline switches, so
                # the unchanged test.sh resolves against the hash-pinned wheelhouse.
                main["environment"] = {**reset, **self._verifier_environment}
                if self._verifier_environment.get("GIT_CONFIG_COUNT") and self._task_id() == "configure-git-webserver":
                    from dependencies import VERIFIER_GIT_CONFIGURE
                    main["environment"].update(VERIFIER_GIT_CONFIGURE)
            if self._dig is not None:
                self._dig.record_git_hardening(main.get("environment"))
        elif self._agent_environment:
            main["environment"] = dict(self._agent_environment)
        services = {}
        if self._snapshot_image:
            main["image"] = self._snapshot_image
            if self._services:
                # Same snapshot and network namespace, separate filesystem: relaunched
                # Agent services never see /tests or verifier logs.
                services[SERVICES] = {key: value for key, value in main.items() if key != "environment"}
        document = {"services": {
            "main": main, **services,
            "lc-network-guard": {
                "image": GUARD_IMAGE,
                "entrypoint": ["/bin/sh", "/guard.sh"],
                "cap_drop": ["ALL"], "cap_add": ["NET_ADMIN"],
                "security_opt": ["no-new-privileges:true"],
                "environment": {"MODEL_PORT": str(self.model_port), "ARTIFACT_PORT": str(self.artifact_port),
                                **({"PACKAGE_PORT": str(self._package_port)} if self._package_port else {})},
                "extra_hosts": ["host.docker.internal:host-gateway"],
                "volumes": [{"type": "bind", "source": str(HERE / "guard.sh"), "target": "/guard.sh", "read_only": True}],
                "healthcheck": {"test": ["CMD", "test", "-f", "/tmp/lc-tb2-ready"], "interval": "1s", "timeout": "2s", "retries": 20},
            },
        }}
        self._boundary_path.write_text(json.dumps(document))

    @property
    def _docker_compose_paths(self):
        return [*super()._docker_compose_paths, self._boundary_path]

    @property
    def package_exec_env(self):
        """Generic package-registry env for Agent-phase processes; empty once verification starts."""
        return dict(PACKAGE_EXEC_ENV) if self._package_ca and not self._snapshot_image else {}

    async def exec(self, command, cwd=None, env=None, timeout_sec=None, user=None):
        env = {**self.package_exec_env, **(env or {})} if self.package_exec_env else env
        return await super().exec(command, cwd=cwd, env=env, timeout_sec=timeout_sec, user=user)

    async def start(self, force_build=False):
        if force_build:
            raise ValueError("sandbox cannot build task images")
        require_scope()
        from pipeline import COGNITIVE_V1_MINIMAL_COHORT
        if self._cohort_id == COGNITIVE_V1_MINIMAL_COHORT:
            if require_scope() is not self._launch_scope:
                raise PolicyBlocked("Verifier start outside the original admitted scope")
            self._check_verifier_release()
        await super().start(False)
        gateway = await self._run_docker_compose_command(["exec", "-T", "lc-network-guard", "cat", "/tmp/host-ip"])
        address = gateway.stdout.strip()
        import ipaddress
        ipaddress.IPv4Address(address)
        self._agent_gateway = address
        await self.exec(command=f"printf '%s\\n' '{address} host.docker.internal' >> /etc/hosts", user="root")
        await self.assert_boundary()
        if getattr(self, "_minimal", False):
            # Stage C coverage gap: the Agent-phase Guard (incl. MIN-01) is probed before the Agent runs.
            await self._negative_probe(phase="agent")
        self._save("launch-route.json", self._launch_scope)
        if self._pipeline is not None and self._pipeline.get('environment_assets'):
            from environment_assets import install_agent_assets
            record = await install_agent_assets(self, self._pipeline['dependency_root'],
                self._pipeline['environment_assets'], self._task_id())
            self._save('agent-environment.json', record)

    def _check_verifier_release(self):
        metadata = self._launch_scope["metadata"]
        release = load_release(self._pipeline["workspace"], self._cohort_id, metadata)
        if release != metadata.get("verifier_release"):
            raise PolicyBlocked("Verifier release differs from admitted scope")
        VerifierBackend.require_native_host()
        self._verifier_release = release

    async def assert_boundary(self):
        result = await self._run_docker_compose_command(["ps", "-q", "main"])
        cid = result.stdout.strip()
        if getattr(self, "_minimal", False):
            # R2 c: the Agent Guard policy is compared item by item with projection(gateway, package).
            policy = await self._run_docker_compose_command(["exec", "-T", GUARD, "nft", "-j", "list", "ruleset"])
            document = json.loads(policy.stdout)
            gateway = await self._guard_route()
            problem = agent_projection_problem(document, gateway=gateway, package=bool(self._package_port))
            self._save("agent-policy.json", {"ruleset": document, "gateway": gateway,
                                             "package": bool(self._package_port), "problem": problem})
            if problem is not None:
                raise RuntimeError("Agent Guard policy differs from projection(): " + problem)
        else:
            policy = await self._run_docker_compose_command(["exec", "-T", "lc-network-guard", "nft", "-j", "list", "table", "inet", "lc_tb2"])
            rules = json.loads(policy.stdout)["nftables"]
            if not any(r.get("chain", {}).get("policy") == "drop" for r in rules):
                raise RuntimeError("Agent default-deny policy not loaded")
            self._save("agent-policy.json", rules)
        import asyncio
        process = await asyncio.create_subprocess_exec("docker", "inspect", cid, stdout=asyncio.subprocess.PIPE)
        raw, _ = await process.communicate()
        info = json.loads(raw)[0]
        hc = info["HostConfig"]
        self._save("container-boundary.json", info)
        if self._launch_scope["kind"] == "scheduler" and not self._verification_started:
            candidates = [row["image_id"] for row in self._launch_scope["metadata"]["task_images"]
                if row["configured_image"] == self.task_env_config.docker_image]
            if not candidates or info["Image"] not in candidates:
                raise RuntimeError("actual task image differs from admitted cohort image")
        # Exactly the keepalive, plus (Agent phase, package policy) the public CA cert; both read-only binds.
        expected = {"/lc-trusted-keepalive": str(self._keepalive)}
        if self._package_ca and not self._snapshot_image:
            expected[PACKAGE_CA] = str(self._package_ca)
        mounts = info["Mounts"]
        if ({m["Destination"]: m["Source"] for m in mounts} != expected or any(m["RW"] or m["Type"] != "bind" for m in mounts)
                or hc["Privileged"] or hc["PidMode"] == "host"
                or not hc["NetworkMode"].startswith("container:")
                or not {"NET_ADMIN", "NET_RAW", "SYS_ADMIN"} <= {c.removeprefix("CAP_") for c in hc["CapDrop"]}):
            raise RuntimeError("actual container failed boundary inspection")
        return True

    def _save(self, name, value):
        self._evidence.replace_bytes(name, json.dumps(value, indent=2).encode())

    async def _begin_verification(self):
        if self._verification_started:
            return
        if getattr(self, "_minimal", False):
            # R2 b: the Minimal transition is the only Verifier path for an explicit tb2-minimal cohort.
            # It never calls the Verifier backend (native Linux only) and never enters the legacy
            # ``network-policy allow`` branch; a second attempt is refused, never retried.
            if getattr(self, "_minimal_transition_attempted", False):
                raise PolicyBlocked('Minimal Verifier transition already attempted')
            self._minimal_transition_attempted = True
            try:
                await self._minimal_transition()
            except BaseException:
                # Revoke dependency readiness: no preinstall may proceed after a failed transition.
                self._agent_stop_binding = None
                self._agent_execution_stopped = None
                raise
            self._verification_started = True
            return
        if self._pipeline is not None:
            # Never enter the legacy policy transition on a formal scope; one formal attempt only.
            if getattr(self, "_formal_transition_attempted", False):
                raise PolicyBlocked('formal Verifier transition already attempted')
            self._formal_transition_attempted = True
            release = getattr(self, "_verifier_release", None)
            backend = None if release is None else VerifierBackend(self, release)
            try:
                result = await verifier_transition(backend, lambda name, value: self._save(name + '.json', value))
                require_verifier_network(result)
            except BaseException:
                # Keep the historical stop record, but revoke dependency readiness on failure or cancellation.
                self._agent_stop_binding = None
                raise
            self._current_verifier_network = result
            self._verification_started = True
            return
        lifecycle = {"agent_end_scan_at": utc()}
        await self._inventory_verifier_listeners(lifecycle)
        # Stop ALL Agent processes before making any test material available.
        lifecycle["agent_stop_at"] = utc()
        await self.stop_service("main")
        result = await self._run_docker_compose_command(["ps", "-a", "-q", "main"])
        cid = result.stdout.strip()
        import asyncio
        self._snapshot_image = "lc-tb2-verifier:" + cid[:24]
        process = await asyncio.create_subprocess_exec("docker", "commit", cid, self._snapshot_image,
            stdout=asyncio.subprocess.PIPE, stderr=asyncio.subprocess.PIPE)
        out, err = await process.communicate()
        if process.returncode:
            raise RuntimeError("verifier snapshot failed: " + err.decode())
        await self._run_docker_compose_command(["exec", "-T", "lc-network-guard", "nft", "list", "table", "inet", "lc_tb2"])
        # Legacy scopes only: dependency-only Verifier transport, after Agent stop.
        await self._run_docker_compose_command(["exec", "-T", "lc-network-guard", "network-policy", "allow",
            "archive.ubuntu.com", "security.ubuntu.com", "deb.debian.org", "security.debian.org",
            "astral.sh", "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com",
            "pypi.org", "files.pythonhosted.org"])
        await self._run_docker_compose_command(["exec", "-T", "lc-network-guard", "nft", "delete", "table", "inet", "lc_tb2"])
        await self._run_docker_compose_command(["exec", "-T", "lc-network-guard", "nft", "add", "table", "inet", "lc_verifier"])
        await self._run_docker_compose_command(["exec", "-T", "lc-network-guard", "nft", "add", "chain", "inet", "lc_verifier", "output", "{ type filter hook output priority -300; policy accept; }"])
        await self._run_docker_compose_command(["exec", "-T", "lc-network-guard", "nft", "add", "rule", "inet", "lc_verifier", "output", "tcp", "dport", str(self.model_port), "drop"])
        lifecycle["snapshot_committed_at"] = utc()
        agent_state = await self._inspect_state(cid)  # stopped, before recreate removes it
        self._write_boundary()
        await self._run_docker_compose_command(["up", "-d", "--no-deps", "--force-recreate", "main", *([SERVICES] if self._services else [])])
        lifecycle["verifier_recreated_at"] = utc()
        self._verification_started = True
        verifier_cid = (await self._run_docker_compose_command(["ps", "-q", "main"])).stdout.strip()
        lifecycle["containers"] = {"agent": agent_state, "verifier_main": await self._inspect_state(verifier_cid)}
        if self._services:
            lifecycle["relaunch"] = await self._relaunch_services()
            lifecycle["containers"]["agent_services"] = await self._inspect_state(lifecycle["relaunch"]["container"])
        self._save("service-lifecycle.json", lifecycle)
        self._save("verifier-transition.json", {"agent_container": cid, "snapshot": self._snapshot_image,
            "agent_stopped_before_tests": True, "snapshot_id": out.decode().strip(),
            "verifier_container": verifier_cid, "agent_services_container": lifecycle.get("relaunch", {}).get("container"),
            "services_relaunched": [r["ports"] for r in lifecycle.get("relaunch", {}).get("services", []) if r["listening"]],
            "agent_stop_at": lifecycle["agent_stop_at"], "verifier_recreated_at": lifecycle["verifier_recreated_at"],
            "network": "dependency-hosts"})

    async def _scan_listeners(self, cid, *, restart=False):
        if not minimal_probe.GUARD_ID.fullmatch(cid):
            raise PolicyBlocked("listener_inventory: invalid_target")
        source = (HERE / "listener_scan.py").read_bytes()
        if hashlib.sha256(source).hexdigest() != LISTENER_SCAN_SHA256:
            raise PolicyBlocked("listener_inventory: scanner_digest_mismatch")
        # Private mount/net namespace; only the admitted target PID namespace is shared.
        # Cross-UID /proc reads are needed for daemon workers. No privilege goes to
        # the task or Guard. Do not send stdout (root env) to Docker's logging driver.
        code, out, _ = await self._docker_cli(
            "run", "--rm", "--pull=never", "-i", "--read-only", "--network=none",
            "--pid=container:" + cid, "--cap-drop=ALL", "--cap-add=SYS_PTRACE", "--cap-add=DAC_READ_SEARCH",
            "--security-opt=no-new-privileges", "--log-driver=none", "--entrypoint=/usr/local/bin/python3",
            LISTENER_IMAGE, "-IBS", "-", "restart" if restart else "holders", stdin=source, timeout=30)
        if code:
            # Never propagate raw subprocess streams or process-controlled strings.
            reason = json.loads(out).get("error") if out.startswith('{"error":') else None
            reason = reason if isinstance(reason, str) and reason.isidentifier() else "reader_exit"
            raise PolicyBlocked("listener_inventory: %s (exit %d)" % (reason, code))
        return json.loads(out)

    async def _inventory_verifier_listeners(self, lifecycle, *, strict=False):
        start = time.monotonic()
        diag = {"status": "BLOCKED", "strict": strict, "timeout_sec": 30 if strict else 120}
        self._services = []
        try:
            async with asyncio.timeout(diag["timeout_sec"]):
                scan = await self._scan_listeners(await self._main_id(), restart=True)
                unresolved = set(map(tuple, scan["unowned"]))
                infra = []
                if unresolved:
                    guard = await self._guard_id()
                    other = await self._scan_listeners(guard)
                    for holder in other["holders"]:
                        for sock in map(tuple, holder["sockets"]):
                            if sock in unresolved:
                                infra.append(dict(socket=sock, owner="guard", pid=holder["pid"]))
                                unresolved.remove(sock)
                    # Docker owns its embedded DNS listener outside both PID namespaces.
                    # Match the exact inode in both tables and its checked TCP SNAT port.
                    dns = [s for s in map(tuple, other["unowned"]) if s in unresolved and s[:2] == ("tcp", "0B00007F")]
                    if dns:
                        read = await self._run_docker_compose_command(["exec", "-T", GUARD, "nft", "-j", "list", "table", "ip", "nat"])
                        port = docker_resolver_port(json.loads(read.stdout))
                        match = [s for s in dns if s[2] == port]
                        if len(match) == 1:
                            infra.append(dict(socket=match[0], owner="docker_embedded_dns"))
                            unresolved.remove(match[0])
                diag.update(counts=scan["counts"], infrastructure=infra, excluded_holders=scan["excluded_holders"],
                            unattributed_sockets=sorted(unresolved))
                lifecycle["unattributed_listeners"] = sorted({s[2] for s in unresolved})
                if unresolved:
                    raise PolicyBlocked("listener_inventory: unattributed_socket")
                lifecycle["agent_end_listeners"] = scan["holders"]
                self._services = scan["services"]
                lifecycle["services_to_relaunch"] = [{**s, "env": dict.fromkeys(s["env"], "<redacted>")}
                                                     for s in self._services]
                diag["status"] = "OK"
        except Exception as exc:
            diag["reason"] = str(exc) if isinstance(exc, PolicyBlocked) else type(exc).__name__
            lifecycle["scan_error"] = diag["reason"]
            raise PolicyBlocked("listener inventory blocked: " + diag["reason"]) from None
        finally:
            diag["elapsed_s"] = round(time.monotonic() - start, 3)
            self._save("listener-inventory.json", diag)

    async def _prepare_verifier_dependencies(self, *, capture_v0=True):
        from dependencies import install_verifier_dependencies

        session, cid = self._dig, None
        if session is not None:
            # V0 == F before any preinstall step (Isolation Design v2 §7.4). The Minimal transition
            # captures V0 right after the recreate, so it can skip the duplicate capture here.
            cid = await self._main_id()
            if capture_v0:
                await session.verifier_zero(cid, self._snapshot_image)
            session.require_ready(cid)
        runtime = None
        assets = self._pipeline.get("environment_assets")
        if assets:
            manifest = Path(assets) / RUNTIME_MANIFEST
            if manifest.is_file():
                pinned = json.loads(manifest.read_text())
                runtime = {"file": str(manifest.parent / pinned["file"]), "sha256": pinned["sha256"]}
        try:
            record = await install_verifier_dependencies(self, Path(self._pipeline["dependency_root"]), self._task_id(),
                                                         python_runtime=runtime)
            self._save("verifier-dependencies.json", record)
            if assets:
                from environment_assets import install_verifier_data, verifier_data_expected

                await self.dig_gate()
                data = await install_verifier_data(self, assets, self._task_id())
                if data is not None:
                    self._save("verifier-data.json", data)
                record["expected_writes"].update(verifier_data_expected(self._task_id()))
                self._save("verifier-dependencies.json", record)
            if session is not None and session.plan_b:
                await self._install_cli_wrapper()
        except BaseException:
            if session is not None:
                session.record["dependencies"] = "FAILED"
                session._write()
            raise
        if session is not None:
            session.record["dependencies"] = "INSTALLED"
            await session.verifier_one(cid, record)

    async def _minimal_transition(self):
        """R2 b: the Minimal Verifier transition, in the reviewed order, once, fail-closed.

        strict inventory -> stop + inspect(Running=false) -> DIG F -> commit snapshot ->
        one Guard ``nft -f -`` transaction + item-by-item readback -> recreate main with the
        keepalive only -> DIG V0 -> relaunch services in their own filesystem -> offline
        dependency preinstall with DIG V1 -> trusted negative probe. Only then ``/tests``.
        Any failure raises ``PolicyBlocked`` and nothing is published.
        """
        lifecycle = {"security_profile": self._security_profile, "agent_end_scan_at": utc(),
                     "policy_batch_sha256": minimal_batch_sha256(), "min01": min01()}
        await self._inventory_verifier_listeners(lifecycle, strict=True)
        # 2. Stop ALL Agent processes; the daemon itself must report the container stopped.
        lifecycle["agent_stop_at"] = utc()
        await self.stop_service("main")
        cid = await self._main_id(stopped=True)
        self._agent_container = cid
        agent_state = await self._inspect_state(cid)
        state = agent_state.get("state") or {}
        if state.get("Running") is not False or state.get("Pid") != 0:
            raise PolicyBlocked("Minimal Agent stop could not be verified: Running=%r Pid=%r"
                                % (state.get("Running"), state.get("Pid")))
        await self._minimal_stop_proof(cid, agent_state)
        # R2 e: the Agent container is force-recreated in step 6, so its limits/OOM verdict must be
        # recorded now; the verifier phase merges into the same record at stop().
        await self._record_phase_resources("agent", cid, agent_state)
        # 3. DIG F on the stopped Agent container, before commit (mirrors the WP1 order).
        if self._dig is not None:
            await self._dig.final(cid)
        # 4. Commit the snapshot; the image ID is what DIG V0/V1 must be bound to (B-F1).
        self._snapshot_image = await self._commit_snapshot(cid)
        lifecycle["snapshot_committed_at"] = utc()
        # 5. One atomic Guard transaction plus an item-by-item readback of the projection.
        await self._install_minimal_policy()
        # 6. Recreate ``main`` from the snapshot with only the read-only keepalive.
        from dependencies import VERIFIER_ENVIRONMENT
        self._verifier_environment = dict(VERIFIER_ENVIRONMENT)
        self._write_boundary()
        await self._run_docker_compose_command(["up", "-d", "--no-deps", "--force-recreate", "main",
                                                *([SERVICES] if self._services else [])])
        lifecycle["verifier_recreated_at"] = utc()
        verifier_cid = await self._main_id()
        # 7. DIG V0 == F on the recreated main, bound to the commit ID.
        if self._dig is not None:
            await self._dig.verifier_zero(verifier_cid, self._snapshot_image)
            self._dig.require_ready(verifier_cid)
        lifecycle["containers"] = {"agent": agent_state, "verifier_main": await self._inspect_state(verifier_cid)}
        # 8. Restart the recorded services in their own filesystem (existing path).
        if self._services:
            lifecycle["relaunch"] = await self._relaunch_services()
            lifecycle["containers"]["agent_services"] = await self._inspect_state(lifecycle["relaunch"]["container"])
        # 9. Offline dependency preinstall, with the installer's own DIG gate and V1.
        await self._prepare_verifier_dependencies(capture_v0=False)
        # 10. Trusted negative probe from the original task image, before /tests exists.
        probe = await self._negative_probe()
        lifecycle["probe"] = {"passed": probe["passed"], "enable_ipv6": probe["enable_ipv6"],
                              "attempts": probe["attempts"]}
        self._save("service-lifecycle.json", lifecycle)
        self._save("verifier-transition.json", {"security_profile": self._security_profile,
            "agent_container": cid, "snapshot": self._snapshot_image, "agent_stopped_before_tests": True,
            "snapshot_id": self._snapshot_image, "verifier_container": verifier_cid,
            "agent_services_container": lifecycle.get("relaunch", {}).get("container"),
            "services_relaunched": [r["ports"] for r in lifecycle.get("relaunch", {}).get("services", []) if r["listening"]],
            "agent_stop_at": lifecycle["agent_stop_at"], "verifier_recreated_at": lifecycle["verifier_recreated_at"],
            "policy_batch_sha256": lifecycle["policy_batch_sha256"], "min01": lifecycle["min01"],
            "probe_passed": probe["passed"], "network": "verifier-drop-all"})

    async def _minimal_stop_proof(self, cid, agent_state):
        """Inspect-only stop evidence for the Minimal profile; native cgroup proof is not claimed."""
        import uuid
        from dependencies import MinimalAgentStop
        self._minimal_run_id = uuid.uuid4().hex
        proof = MinimalAgentStop(run_id=self._minimal_run_id, container_id=cid, running=False, state_pid=0,
                                 finished_at=str((agent_state.get("state") or {}).get("FinishedAt") or ""))
        self._agent_execution_stopped, self._agent_stop_binding = proof, (proof.run_id, cid)

    async def _commit_snapshot(self, cid):
        code, out, err = await self._docker_cli("commit", cid, timeout=120)
        image = out.strip()
        if code or not IMAGE_ID.match(image):
            raise PolicyBlocked("Minimal snapshot commit failed: " + (err.strip() or out.strip())[:300])
        return image

    async def _install_minimal_policy(self):
        """One ``nft -f -`` transaction in the Guard, then exact equality with ``projection()``."""
        batch = minimal_batch()
        guard = await self._guard_id()
        record = {"batch_sha256": hashlib.sha256(batch).hexdigest(), "min01": min01(), "guard": guard}
        code, out, err = await self._docker_cli("exec", "-i", guard, "nft", "-f", "-", stdin=batch, timeout=60)
        record.update(exit_code=code, stderr=err.strip()[:2000])
        if code:
            self._save("verifier-policy.json", {**record, "status": "BLOCKED", "problem": "nft batch failed"})
            raise PolicyBlocked("Minimal Verifier rule transaction failed: " + (err.strip() or "exit %d" % code)[:300])
        read = await self._run_docker_compose_command(["exec", "-T", GUARD, "nft", "-j", "list", "ruleset"])
        document = json.loads(read.stdout)
        problem = verifier_projection_problem(document, flag=min01())
        record.update(status="INSTALLED" if problem is None else "BLOCKED", problem=problem)
        self._save("verifier-policy.json", {**record, "ruleset": document})
        if problem is not None:
            raise PolicyBlocked("Minimal Verifier ruleset differs from projection(): " + problem)
        return document

    async def _guard_id(self):
        cid = (await self._run_docker_compose_command(["ps", "-q", GUARD])).stdout.strip()
        if not minimal_probe.GUARD_ID.match(cid):
            raise PolicyBlocked("Guard container id is not unique")
        return cid

    async def _guard_route(self):
        """The frozen host gateway the Guard already recorded; never Agent-supplied."""
        if self._agent_gateway:
            return self._agent_gateway
        value = (await self._run_docker_compose_command(["exec", "-T", GUARD, "cat", "/tmp/host-ip"])).stdout.strip()
        import ipaddress
        ipaddress.IPv4Address(value)
        self._agent_gateway = value
        return value

    async def _task_image_id(self):
        """The admitted original task image ID (never the Agent snapshot)."""
        metadata = self._launch_scope.get("metadata") or {}
        rows = metadata.get("task_images") or []
        candidates = [row.get("image_id") for row in rows
                      if row.get("configured_image") == self.task_env_config.docker_image]
        if rows:
            if len(candidates) != 1:
                raise PolicyBlocked("admitted task image is not uniquely bound")
            image = candidates[0]
        else:
            code, out, _ = await self._docker_cli("image", "inspect", "--format", "{{.Id}}",
                                                  self.task_env_config.docker_image)
            if code:
                raise PolicyBlocked("task image is not available locally")
            image = out.strip()
        if not isinstance(image, str) or not IMAGE_ID.match(image) or image == self._snapshot_image:
            raise PolicyBlocked("probe image is not the original task image")
        return image

    async def _trial_network_ipv6(self, guard):
        code, out, _ = await self._docker_cli("inspect", "--format",
            "{{range $name, $value := .NetworkSettings.Networks}}{{$name}}{{end}}", guard)
        name = out.strip()
        if code or not name or " " in name:
            raise PolicyBlocked("Guard trial network is not unique")
        code, raw, err = await self._docker_cli("network", "inspect", name)
        if code:
            raise PolicyBlocked("trial network inspect failed: " + err.strip()[:200])
        document = json.loads(raw)
        if len(document) != 1 or type(document[0].get("EnableIPv6")) is not bool:
            raise PolicyBlocked("trial network EnableIPv6 is unavailable")
        return bool(document[0]["EnableIPv6"])

    async def _embedded_ports(self, guard):
        # TCP and UDP listeners differ per network (live: tcp 35973 / udp 47883); probe both (LIVE-SC-5).
        code, out, _ = await self._docker_cli("exec", guard, "sh", "-c",
            "cat /proc/net/tcp /proc/net/tcp6 /proc/net/udp /proc/net/udp6 2>/dev/null || true", timeout=30)
        return minimal_probe.embedded_ports(out)

    async def _negative_probe(self, phase="verifier"):
        """R2 d: every egress attempt from the original image inside the Guard netns must fail.

        ``phase="agent"`` runs before the Agent starts and probes only host-gateway ports outside
        the Agent allowlist; the Verifier phase probes the gateway ports themselves."""
        record = "agent-probe.json" if phase == "agent" else "verifier-probe.json"
        image = await self._task_image_id()
        guard = await self._guard_id()
        gateway = await self._guard_route()
        embedded = await self._embedded_ports(guard)
        enable_ipv6 = await self._trial_network_ipv6(guard)
        ports = (minimal_probe.agent_closed_ports(bool(self._package_port)) if phase == "agent"
                 else minimal_probe.GATEWAY_PORTS)
        argv, names = minimal_probe.probe_argv(image, guard=guard, gateway=gateway, enable_ipv6=enable_ipv6,
                                               ports=ports, embedded=embedded, snapshot=self._snapshot_image)
        problem = minimal_probe.validate_argv(argv, image_id=image, guard=guard, snapshot=self._snapshot_image)
        if problem is not None:
            self._save(record, {"status": "BLOCKED", "problem": problem, "argv": argv, "phase": phase})
            raise PolicyBlocked("Minimal negative probe command refused: " + problem)
        code, out, err = await self._docker_cli(*argv[1:], timeout=PROBE_TIMEOUT)
        attempts = minimal_probe.parse(out)
        result = {"schema": minimal_probe.SCHEMA, "phase": phase, "image_id": image, "snapshot": self._snapshot_image,
                  "guard": guard, "gateway": gateway, "enable_ipv6": enable_ipv6,
                  "embedded_ports": embedded, "expected": [row["name"] for row in names], "attempts": attempts,
                  "exit_code": code, "stdout": out[-8000:], "stderr": err[-4000:], "argv": argv}
        passed, reason = minimal_probe.judge(result)
        result.update(passed=passed, reason=reason, status="PASS" if passed else "BLOCKED")
        self._save(record, result)
        if not passed:
            raise PolicyBlocked("Minimal trusted negative probe failed (%s phase): %s" % (phase, reason))
        return result

    @staticmethod
    async def _docker_cli(*args, stdin=None, timeout=60):
        """Host-side ``docker`` call with fixed argv; no container-supplied command is executed."""
        process = await asyncio.create_subprocess_exec("docker", *map(str, args),
            stdin=asyncio.subprocess.PIPE if stdin is not None else asyncio.subprocess.DEVNULL,
            stdout=asyncio.subprocess.PIPE, stderr=asyncio.subprocess.PIPE)
        task = asyncio.create_task(process.communicate(stdin))
        try:
            async with asyncio.timeout(timeout):
                out, err = await asyncio.shield(task)
        finally:
            if process.returncode is None:
                process.kill()
            await asyncio.shield(task)
        return process.returncode, out.decode(errors="replace"), err.decode(errors="replace")

    async def _main_id(self, *, stopped=False):
        # ``compose ps`` omits a stopped container unless ``-a``; Harbor reports empty output as None.
        result = await self._run_docker_compose_command(["ps", *(["-a"] if stopped else []), "-q", "main"])
        cid = (result.stdout or "").strip()
        if not cid or len(cid.split()) != 1:
            raise PolicyBlocked("Verifier main container is not unique")
        return cid

    async def dig_gate(self):
        """Design v2 §7.4 at every preinstall entry: no container command without a ready DIG V0."""
        if self._dig is not None:
            self._dig.require_ready(await self._main_id())

    async def dig_baseline(self):
        """DIG B0: after LC Agent assets and the adapter's setup, before the Agent runs."""
        if self._dig is not None:
            if self._verification_started or "B0" in self._dig.points:
                raise PolicyBlocked("DIG B0 may be captured once, before the Agent runs")
            await self._dig.baseline(await self._main_id())

    async def _install_cli_wrapper(self):
        """PyTorch Trust Design §3.1: Agent program kept byte-for-byte, run by the frozen uid-65534 wrapper."""
        handle, staging = tempfile.mkstemp(prefix="lc-tb2-cli-wrapper-")
        try:
            with open(handle, "w") as out:
                out.write(dig.CLI_WRAPPER)
            if hashlib.sha256(Path(staging).read_bytes()).hexdigest() != dig.CLI_WRAPPER_SHA256:
                raise PolicyBlocked("CLI wrapper staging differs from the frozen digest")
            moved = await self.exec(command=(
                "set -eu; test -f /app/cli_tool; test ! -L /app/cli_tool; test ! -e " + dig.CLI_AGENT + "; "
                "cp /app/cli_tool " + dig.CLI_AGENT + "; chown root:root " + dig.CLI_AGENT + "; "
                "chmod 0755 " + dig.CLI_AGENT + "; rm -f /app/cli_tool"), user="root", timeout_sec=120)
            if moved.return_code != 0:
                raise PolicyBlocked("CLI wrapper preparation failed")
            await self.upload_file(staging, dig.CLI_TOOL)
        finally:
            Path(staging).unlink(missing_ok=True)
        done = await self.exec(command=(
            "set -eu; chown root:root /app/cli_tool /app; chmod 0755 /app/cli_tool; chmod go-w /app; "
            "mkdir -p /logs/verifier; chown root:root /logs /logs/verifier; chmod 0755 /logs /logs/verifier"),
            user="root", timeout_sec=120)
        if done.return_code != 0:
            raise PolicyBlocked("CLI wrapper permissions failed")

    async def _inspect_state(self, cid):
        process = await asyncio.create_subprocess_exec("docker", "inspect", cid, stdout=asyncio.subprocess.PIPE, stderr=asyncio.subprocess.PIPE)
        raw, _ = await process.communicate()
        if process.returncode:
            return {"id": cid, "inspect": "unavailable"}
        info = json.loads(raw)[0]
        return {"id": info["Id"], "image": info["Image"], "created": info["Created"], "state": {k: info["State"].get(k)
            for k in ("Status", "Running", "Pid", "StartedAt", "FinishedAt", "ExitCode")}, "path": info["Path"],
            "network_mode": info["HostConfig"]["NetworkMode"], "mounts": [(m["Destination"], m["RW"]) for m in info["Mounts"]],
            # R2 e: the admitted limits and the daemon's OOM verdict, for INFRA_INVALID classification.
            "resources": {"nano_cpus": info["HostConfig"].get("NanoCpus"), "memory": info["HostConfig"].get("Memory"),
                          "oom_killed": info["State"].get("OOMKilled")}}

    def _load_evidence(self, name):
        """The host-private evidence file as JSON, or None; a missing/unreadable file is not an error."""
        try:
            return json.loads(self._evidence.read_bytes(name))
        except Exception:
            return None

    async def _record_phase_resources(self, phase, cid, state):
        """Keep one phase's limits/OOM verdict in the merged resource record (never a silent overwrite).

        The Minimal transition force-recreates ``main``, so the Agent container is gone by ``stop()``;
        recording it here keeps the Agent-phase limits and OOM verdict instead of an inspect error.
        """
        record = self._load_evidence("resource-limits.json")
        if not isinstance(record, dict) or not isinstance(record.get("phases"), dict):
            record = {"recorded_at": utc(), "phases": {}}
        record["phases"][str(phase)] = {"container": cid, "state": (state or {}).get("state"),
                                        "resources": (state or {}).get("resources")}
        record["recorded_at"] = record.get("recorded_at") or utc()
        oom = sorted({name for name, row in record["phases"].items()
                      if (row.get("resources") or {}).get("oom_killed") is True})
        record["oom_killed"] = oom
        self._save("resource-limits.json", record)
        if oom:
            # R2 e: an OOM is infrastructure, never a model failure; written as soon as it is observed.
            self._save("infra-invalid.json", {"reason": "OOM_KILLED", "phases": oom, "recorded_at": utc()})
        return record

    async def _resource_record(self):
        """Merge both phases into the existing record; a container that vanished keeps its earlier entry."""
        record = self._load_evidence("resource-limits.json")
        cid = None
        try:
            # DIG V2 has already killed the Verifier main; a stopped container is listed only with -a.
            cid = (await self._run_docker_compose_command(["ps", "-a", "-q", "main"])).stdout.strip()
        except Exception:
            cid = None
        agent = getattr(self, "_agent_container", None)
        for name, container in (("agent", agent), ("verifier", cid)):
            # Blocked before the transition: ``main`` is still the Agent container, not a Verifier phase.
            if not container or len(str(container).split()) != 1 or (name == "verifier" and container == agent):
                continue
            try:
                state = await self._inspect_state(str(container))
            except Exception:
                continue
            if not isinstance(state, dict) or "inspect" in state:
                # Unavailable after the recreate: keep the entry captured during the transition.
                continue
            record = await self._record_phase_resources(name, str(container), state)
        return record if isinstance(record, dict) else {"recorded_at": utc(), "phases": {}, "oom_killed": []}

    async def _relaunch_services(self):
        """Restart recorded Agent listeners from the snapshot in an isolated container.

        Not a retry: Agent processes cannot survive stop/commit, so each recorded
        service root is started once with its recorded argv/cwd/env/uid. Title-rewritten
        daemons (sshd, nginx) fall back to their executable. Outcome is evidence only;
        failures are recorded, never hidden, and the official Verifier decides.
        """
        cid = (await self._run_docker_compose_command(["ps", "-q", SERVICES])).stdout.strip()
        info = (await self._inspect_state(cid))
        if (info.get("mounts") != [("/lc-trusted-keepalive", False)] or not info["network_mode"].startswith("container:")
                or info["image"] != (await self._image_id(self._snapshot_image))):
            raise RuntimeError("agent services container failed boundary inspection")
        record = {"container": cid, "started_at": utc(), "services": []}
        for index, service in enumerate(self._services):
            # Agent-phase package env (proxy/CA) never crosses into the Verifier phase.
            env = {k: v for k, v in service["env"].items()
                   if k not in DROP_ENV and PACKAGE_EXEC_ENV.get(k) != v}
            row = {"original_pid": service["pid"], "ports": service["ports"], "attempts": [], "listening": False}
            for argv in launch_candidates(service):
                if service["uid"]:
                    prefix = "setpriv --reuid=%d --regid=%d --clear-groups " % (service["uid"], service["gid"])
                else:
                    prefix = ""
                log = "/tmp/lc-relaunch-%d.log" % index
                # Bare program names become absolute (sshd refuses relative re-exec).
                head = argv[0] if "/" in argv[0] else '"$(PATH=%s; command -v %s || echo %s)"' % (
                    shlex_quote(env.get("PATH", "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")),
                    shlex_quote(argv[0]), shlex_quote(argv[0]))
                script = ("cd %s 2>/dev/null || cd /; S=; command -v setsid >/dev/null && S=setsid; "
                          "$S %senv -i %s %s %s </dev/null >>%s 2>&1 &") % (
                    shlex_quote(service["cwd"]), prefix, " ".join(shlex_quote(k + "=" + v) for k, v in env.items()),
                    head, " ".join(shlex_quote(a) for a in argv[1:]), log)
                started = await self.service_exec(script, service=SERVICES, user="root", timeout_sec=30)
                attempt = {"argv": argv, "exit": started.return_code, "listening_pids": {}}
                for _ in range(30):
                    await asyncio.sleep(1)
                    scan = await self._scan_listeners(cid)
                    ports = {port: sorted(h["pid"] for h in scan["holders"] if port in h["ports"])
                             for port in service["ports"]}
                    if all(ports.values()):
                        attempt["listening_pids"] = ports
                        break
                tail = await self.service_exec("tail -c 4000 " + log, service=SERVICES, user="root", timeout_sec=30)
                attempt["log_tail"] = tail.stdout
                row["attempts"].append(attempt)
                if attempt["listening_pids"]:
                    row["listening"] = True
                    break
            record["services"].append(row)
        record["finished_at"] = utc()
        return record

    async def _image_id(self, ref):
        process = await asyncio.create_subprocess_exec("docker", "image", "inspect", "--format", "{{.Id}}", ref,
            stdout=asyncio.subprocess.PIPE, stderr=asyncio.subprocess.PIPE)
        raw, _ = await process.communicate()
        return raw.decode().strip()

    def _task_id(self):
        environment_dir = Path(self.environment_dir)
        if environment_dir.name == "environment":
            return environment_dir.parent.name
        return self.environment_name or environment_dir.name

    async def upload_dir(self, source_dir, target_dir):
        destination = normpath("/" + str(target_dir).lstrip("/"))
        tests = destination == "/tests"
        if destination.startswith("/tests/"):
            raise PolicyBlocked("test materials must use the guarded /tests publication")
        if tests:
            await self._begin_verification()
            target_dir = "/tests"
            if self._dig is not None:
                # Only the reviewed official tests, and only after a CLEAN V1 (DIG W4).
                self._dig.bind_tests(source_dir)
        names = [p.name for p in Path(source_dir).iterdir()] if tests and self._services else []
        # Paths the Agent itself left under /tests are in the snapshot already; only new ones count.
        before = await self._services_paths(names)
        await super().upload_dir(source_dir, target_dir)
        if tests and self._dig is not None and self._dig.plan_b:
            # PyTorch Trust Design §3.2: the uid-65534 Agent program cannot list or read the tests.
            sealed = await self.exec(command="chown -R root:root /tests && chmod 0700 /tests", user="root", timeout_sec=60)
            if sealed.return_code != 0:
                raise PolicyBlocked("/tests permission sealing failed")
        if names:
            # Separate filesystem: nothing uploaded to the Verifier appears in the services container.
            after = await self._services_paths(names)
            leaked = sorted(after - before)
            self._save("services-tests-isolation.json", {"uploaded": names, "preexisting_in_snapshot": sorted(before),
                                                         "appeared_in_services": leaked})
            if leaked:
                raise RuntimeError("official tests visible to relaunched Agent services")

    async def _services_paths(self, names):
        if not names:
            return set()
        probe = await self.service_exec("; ".join("test -e %s && echo %s" % (shlex_quote("/tests/" + n), shlex_quote(n)) for n in names) + "; true",
            service=SERVICES, user="root", timeout_sec=30)
        return set((probe.stdout or "").split())

    def _dig_delivery(self, source_dir):
        if self._dig is None or normpath("/" + str(source_dir).lstrip("/")) != dig.VERIFIER_LOGS:
            return False
        if not self._verification_started:
            raise PolicyBlocked("DIG verifier output requested before the Verifier transition")
        return True

    async def _staged(self, label, target, transfer):
        """Stage C N1: a container tree reaches a Harbor-visible host path only through host_transfer.merge."""
        self._transfer_count = getattr(self, "_transfer_count", 0) + 1
        staging = self._evidence.subdir("transfer-%03d" % self._transfer_count).path
        try:
            await transfer(staging)
            record = host_transfer.merge(staging, target)
        finally:
            shutil.rmtree(staging, ignore_errors=True)
        record["source"] = label
        self._transfers = getattr(self, "_transfers", []) + [record]
        self._save("host-transfers.json", self._transfers)

    async def download_file(self, source_path, target_path):
        target = Path(target_path)
        await self._staged(str(source_path), target.parent,
                           lambda staging: super(SecureDocker, self).download_file(source_path, staging / target.name))

    async def download_dir(self, source_dir, target_dir):
        if self._dig_delivery(source_dir):
            # DIG v2.2 §三: kill, confirm stopped, one export, judge, deliver from that export.
            await self._dig.post(await self._main_id(), target_dir)
            return
        await self._staged(str(source_dir), target_dir,
                           lambda staging: super(SecureDocker, self).download_dir(source_dir, staging))

    async def download_dir_filtered(self, *, source_dir, target_dir, include=None, exclude=None, **kwargs):
        if self._dig_delivery(source_dir):
            if include or exclude:
                raise PolicyBlocked("DIG delivers the official verifier files unfiltered only")
            await self._dig.post(await self._main_id(), target_dir)
            return
        await self._staged(str(source_dir), target_dir,
                           lambda staging: super(SecureDocker, self).download_dir_filtered(
                               source_dir=source_dir, target_dir=staging, include=include, exclude=exclude, **kwargs))

    async def stop(self, delete=True):
        try:
            if self._dig is not None and "V1" in self._dig.points and self._dig.delivered is None:
                # Verifier timeout or interruption: kill first, then one diagnostic V2 (never delivered).
                try:
                    await self._dig.post(self._dig.verifier_cid, None, diagnostic=True)
                except Exception as exc:
                    self._dig.save("dig-diagnostic-error", {"error": type(exc).__name__, "detail": str(exc)[:500]})
            if self._services and self._verification_started:
                logs = await self.service_exec("tail -c 4000 /tmp/lc-relaunch-*.log", service=SERVICES, user="root", timeout_sec=30)
                self._save("service-logs-at-stop.json", {"stdout": logs.stdout, "exit": logs.return_code, "at": utc()})
            for name, command in (("network-access.log", ["logs", "--no-color", "lc-network-guard"]),
                                  ("network-rules.json", ["exec", "-T", "lc-network-guard", "nft", "-j", "list", "ruleset"])):
                result = await self._run_docker_compose_command(command, check=False)
                self._save(name, {"stdout": result.stdout, "stderr": result.stderr, "exit": result.return_code})
            # R2 e: limits and OOM verdict of both phases, before Docker deletes the containers. An OOM
            # is infrastructure, never a model failure, and the Trial is never retried.
            try:
                resources = await self._resource_record()
                self._save("resource-limits.json", resources)
                if resources.get("oom_killed"):
                    self._save("infra-invalid.json", {"reason": "OOM_KILLED", "phases": resources["oom_killed"],
                                                      "recorded_at": utc()})
            except Exception as exc:
                self._save("resource-limits.json", {"error": type(exc).__name__ + ": " + str(exc)[:300],
                                                    "recorded_at": utc()})
            await super().stop(delete)
        finally:
            if self._snapshot_image:
                import asyncio
                process = await asyncio.create_subprocess_exec("docker", "image", "rm", self._snapshot_image,
                    stdout=asyncio.subprocess.PIPE, stderr=asyncio.subprocess.PIPE)
                await process.communicate()
            self._boundary_tmp.cleanup()

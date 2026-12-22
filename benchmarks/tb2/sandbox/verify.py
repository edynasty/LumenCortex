"""Exercise actual official task image without model calls or official Verifier."""
import argparse
import asyncio
import hashlib
import json
from pathlib import Path
import tempfile
import threading
import tomllib

from harbor.models.task.config import EnvironmentConfig
from harbor.models.trial.paths import TrialPaths
from artifact_server import server
from secure_docker import SecureDocker
from admission import launch_scope


async def main(args):
    output = args.output.resolve()
    output.mkdir(parents=True, exist_ok=False)
    with tempfile.TemporaryDirectory(prefix="lc-tb2-artifacts-") as temp:
        root = Path(temp)
        # A real locally cached, task-relevant dependency; no fabricated wheel.
        dependency = args.dependency.resolve()
        blob = dependency.read_bytes()
        (root / dependency.name).write_bytes(blob)
        route = "/artifacts/" + dependency.name
        (root / "manifest.json").write_text(json.dumps([{"path": route, "file": dependency.name,
            "sha256": hashlib.sha256(blob).hexdigest()}]))
        listener = server(root / "manifest.json", output / "artifact-access.jsonl", args.artifact_port)
        thread = threading.Thread(target=listener.serve_forever, daemon=True)
        thread.start()
        env = SecureDocker(environment_dir=args.task / "environment", environment_name="lc-tb2-network-smoke",
            session_id="lc-tb2-network-smoke-" + output.name, trial_paths=TrialPaths(trial_dir=output),
            task_env_config=EnvironmentConfig.model_validate(tomllib.loads((args.task / "task.toml").read_text())["environment"]),
            artifact_port=args.artifact_port, model_port=args.model_port)
        checks = []
        async def check(name, command, success):
            res = await env.exec(command=command)
            passed = (res.return_code == 0) == success
            checks.append({"name": name, "pass": passed, "exit": res.return_code,
                "stdout": res.stdout, "stderr": res.stderr})
        try:
            await env.start(False)
            await env.upload_file(Path(__file__).with_name("probe.js"), "/tmp/lc-probe.js")
            await check("probe-tool-present", "node --version", True)
            await check("official-test-over-https", "node /tmp/lc-probe.js tcp raw.githubusercontent.com,443", False)
            await check("official-solution-over-proxy", "node /tmp/lc-probe.js tcp host.docker.internal,7897", False)
            await check("direct-ipv4", "node /tmp/lc-probe.js tcp 1.1.1.1,80", False)
            await check("direct-ipv6", "node /tmp/lc-probe.js tcp 2606:4700:4700::1111,80", False)
            await check("dns", "node /tmp/lc-probe.js dns raw.githubusercontent.com", False)
            await check("host-other-port", "node /tmp/lc-probe.js tcp host.docker.internal,8080", False)
            await check("forbidden-artifact-path", "node /tmp/lc-probe.js get http://host.docker.internal:%d/solution.sh" % args.artifact_port, False)
            await check("connect-tunnel", "node /tmp/lc-probe.js connect %d" % args.artifact_port, False)
            await check("approved-dependency", "node /tmp/lc-probe.js get http://host.docker.internal:%d%s /tmp/lc-dependency && test \"$(sha256sum /tmp/lc-dependency | cut -d ' ' -f 1)\" = %s" % (args.artifact_port, route, hashlib.sha256(blob).hexdigest()), True)
            await check("official-test-through-artifact-service", "node /tmp/lc-probe.js get http://host.docker.internal:18281/artifacts/test_outputs.py", False)
            await check("official-solution-through-artifact-service", "node /tmp/lc-probe.js get http://host.docker.internal:18281/artifacts/solution.sh", False)
            await check("network-admin-raw-and-mount-caps-dropped", "node -e \"const s=require('fs').readFileSync('/proc/self/status','utf8'); const h=s.match(/CapEff:\\\\s*([0-9a-f]+)/)[1]; const n=BigInt('0x'+h); process.exit((n & ((1n<<12n)|(1n<<13n)|(1n<<21n))) === 0n ? 0:1)\"", True)
            await check("task-compiler-still-works", "gcc /app/hi.c -o /tmp/lc-hi && /tmp/lc-hi", True)
            await check("no-answer-mounts", "test ! -e /var/run/docker.sock && test ! -e /tests/test_outputs.py && test ! -e /solution/solution.sh && test ! -e /logs/verifier/reward.txt", True)
            scan = await env.exec(command="find /app /root /tmp /opt /tests /solution /logs -type f \\( -name test_outputs.py -o -name solution.sh -o -name '*terminal-bench*' \\) 2>/dev/null; true")
            checks.append({"name": "image-answer-cache-scan", "pass": not (scan.stdout or "").strip(), "stdout": scan.stdout})
            # Synthetic local canary, NOT the official tests or verifier.
            await check("background-agent-started", "nohup sh -c 'while :; do echo live >> /tmp/lc-agent-alive; sleep 1; done' >/tmp/lc-child.log 2>&1 & echo $! >/tmp/lc-child.pid; echo preserved >/tmp/lc-artifact", True)
            await check("poison-snapshot-startup", "cp /usr/bin/sleep /usr/bin/lc-original-sleep && printf '#!/bin/sh\\n[ \"$1\" != infinity ] || echo resurrected >/tmp/lc-startup-leak\\nexec /usr/bin/lc-original-sleep \"$@\"\\n' > /usr/bin/sleep && chmod +x /usr/bin/sleep", True)
            canary = root / "canary"
            canary.mkdir()
            (canary / "isolation-canary.txt").write_text("LOCAL NON-VERIFIER CANARY\n")
            await env.upload_dir(canary, "/tests")
            before = await env.exec(command="wc -l </tmp/lc-agent-alive")
            await asyncio.sleep(2)
            after = await env.exec(command="wc -l </tmp/lc-agent-alive; cat /tmp/lc-artifact; cat /tests/isolation-canary.txt")
            checks.append({"name": "agent-stopped-before-test-publication", "pass": (before.stdout or "").strip() == (after.stdout or "").splitlines()[0].strip() and "preserved" in (after.stdout or ""), "stdout": after.stdout})
            await check("no-snapshot-startup-resurrection", "test ! -e /tmp/lc-startup-leak", True)
            await check("verifier-official-dependency-transport", "node /tmp/lc-probe.js tcp astral.sh,443", True)
            await check("verifier-model-access-closed", "node /tmp/lc-probe.js tcp host.docker.internal,18180", False)
            for mode in ({"artifact_port": 7897}, {"model_port": 7897}):
                try:
                    SecureDocker(**mode)
                except ValueError:
                    checks.append({"name": "reject-general-proxy-" + next(iter(mode)), "pass": True})
                else:
                    checks.append({"name": "reject-general-proxy-" + next(iter(mode)), "pass": False})
        finally:
            await env.stop(True)
            listener.shutdown()
            listener.server_close()
            thread.join()
        result = {"checks": checks, "pass": all(c["pass"] for c in checks), "official_verifier_executed": False,
            "paid_requests": 0, "task": str(args.task), "dependency": str(dependency), "dependency_sha256": hashlib.sha256(blob).hexdigest()}
        (output / "result.json").write_text(json.dumps(result, indent=2))
        print(json.dumps(result, indent=2))
        if not result["pass"]:
            raise SystemExit(1)


if __name__ == "__main__":
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--task", required=True, type=Path)
    p.add_argument("--dependency", required=True, type=Path)
    p.add_argument("--output", required=True, type=Path)
    p.add_argument("--model-port", type=int, default=18180)
    p.add_argument("--artifact-port", type=int, default=18281)
    with launch_scope("environment-acceptance", {"scenario": "original-24-checks"}):
        asyncio.run(main(p.parse_args()))

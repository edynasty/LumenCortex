"""Future evaluations only; historical BENCH005 bindings remain unchanged."""
import json
from pathlib import Path
from urllib.parse import urlsplit
import hashlib
import sys

# Workspace activation is a symlink to this canonical file. Resolve before
# imports so historical sibling modules cannot supply the future runtime.
_canonical_adapters = Path(__file__).resolve().parent
sys.path[:0] = [str(_canonical_adapters), str(_canonical_adapters.parent / "sandbox")]

from admission import require_scope
from pipeline import cognition_env_for_cohort

from secure_docker import SecureDocker

from bench005_agent import LcxBench005

# The admission template and the adapter must send/accept the same API model ID.
MODEL = json.loads(
    (Path(__file__).resolve().parents[1] / "configs/tb2-w13-uncapped-admission.json").read_text()
)["model"]


class LcxBenchmark(LcxBench005):
    ARM = "LC-BENCHMARK"
    # Runtime defaults remain owned by final Core. These are official TB2 limits.
    DEADLINE = "900s"
    UNBOUNDED_ENV = (
        "LCX_MAX_STEPS", "LCX_MAX_MODEL_REQUESTS", "LCX_TOKEN_BUDGET",
        "LCX_COST_WARNING_USD", "LCX_COST_LIMIT_USD", "LCX_DEADLINE_RESERVE",
    )
    def __init__(self, *args, **kwargs):
        scope = require_scope()
        if scope["kind"] == "scheduler":
            actual = hashlib.sha256(Path(__file__).read_bytes()).hexdigest()
            if scope["metadata"].get("adapter_version") != actual:
                raise RuntimeError("actual adapter differs from admitted cohort")
            root = Path(__file__).resolve().parents[3]
            for relative, expected in scope["metadata"]["sources"].items():
                if hashlib.sha256((root / relative).read_bytes()).hexdigest() != expected:
                    raise RuntimeError("admitted adapter component changed: " + relative)
            for filename, expected in scope['metadata'].get('external_sources', {}).items():
                if hashlib.sha256(Path(filename).read_bytes()).hexdigest() != expected:
                    raise RuntimeError('admitted external component changed: ' + filename)
        super().__init__(*args, **kwargs)

    async def setup(self, environment):
        if not isinstance(environment, SecureDocker):
            raise ValueError("future TB2 requires secure_docker:SecureDocker")
        endpoint = urlsplit(self.proxy_url)
        if endpoint.port != environment.model_port:
            raise ValueError("model admission port differs from kernel allowlist")
        for filename, expected in environment._launch_scope['metadata'].get('environment_inputs', {}).items():
            if hashlib.sha256(Path(filename).read_bytes()).hexdigest() != expected:
                raise RuntimeError('admitted environment input changed: ' + filename)
        await environment.assert_boundary()
        metadata = environment._launch_scope["metadata"]
        if environment._launch_scope["kind"] == "scheduler":
            if hashlib.sha256(self.binary_path.read_bytes()).hexdigest() != metadata["binary_sha256"]:
                raise RuntimeError("Core binary changed after admission")
        self.logs_dir.mkdir(parents=True, exist_ok=True)
        (self.logs_dir / "entry-provenance.json").write_text(json.dumps(metadata, indent=2))
        scan = await environment.exec(command="find /app /root /tmp /opt /tests /solution /logs -type f \\( -name test_outputs.py -o -name solution.sh \\) 2>/dev/null; true")
        if (scan.stdout or "").strip():
            raise ValueError("reference-answer material found in Agent image/cache")
        await super().setup(environment)
        # DIG B0 trust anchor: LC assets and the arm binary are in place; the Agent has not run.
        await environment.dig_baseline()

    def _cognition_value(self, environment=None):
        cohort = getattr(self, "run_id", None)
        if not cohort and environment is not None:
            scope = getattr(environment, "_launch_scope", None) or {}
            cohort = (scope.get("metadata") or {}).get("cohort_id")
        return cognition_env_for_cohort(cohort)

    async def run(self, instruction, environment, context):
        deadline = self.DEADLINE
        removed = set(self.UNBOUNDED_ENV)
        cognition_value = self._cognition_value(environment)

        class NormalDefaults:
            def __getattr__(self, name):
                return getattr(environment, name)

            async def exec(self, *args, **kwargs):
                env = kwargs.get("env")
                if env and env.get("LCX_POLICY"):
                    # Host proxies never reach the Agent; only the sandbox's generic
                    # package-registry env (HTTPS only, same for every task) is re-applied.
                    package = environment.package_exec_env
                    env = {k: v for k, v in env.items() if "proxy" not in k.lower()}
                    artifact = f"http://host.docker.internal:{environment.artifact_port}/artifacts/"
                    env.update({"LCX_DEPENDENCY_BASE_URL": artifact, "NO_PROXY": "*", "no_proxy": "*"})
                    env.update(package)
                    original = kwargs.get("command", "")
                    unset = [n for n in ("http_proxy", "https_proxy", "all_proxy", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY")
                             if n not in package]
                    kwargs["command"] = "unset " + " ".join(unset) + "; " + original
                    env = {k: v for k, v in env.items() if k not in removed}
                    env["LCX_DEADLINE"] = deadline
                    # Pin LCX_COGNITION per cohort so no inherited value can override it:
                    # historical R5 cohorts pin "1"; Core 2.0 W13 pins "0".
                    env["LCX_COGNITION"] = cognition_value
                    kwargs["env"] = env
                return await environment.exec(*args, **kwargs)

        try:
            await super().run(instruction, NormalDefaults(), context)
        finally:
            # After the base adapter's collection: same container, same workspace database.
            await self._cognition_status(environment, context)

    async def _collect(self, environment, context):
        await super()._collect(environment, context)
        pipeline = getattr(environment, "_pipeline", None) or {}
        if not pipeline.get("environment_assets"):
            return
        import asyncio
        import official_cost
        trial = self.logs_dir.parent.name
        trace = Path(pipeline["environment_assets"]) / "execution" / "trace" / trial
        meta = context.metadata or {}
        if not trace.is_dir():
            meta["usage_ledger"] = {"status": "NO_TRACE", "reference_cost_status": "PARTIAL",
                                    official_cost.COST_FIELD: None, "actual_billed_cost_usd": None}
            context.metadata = meta
            return
        # The proxy seals each attempt record just after the client's last byte.
        for _ in range(40):
            index = trace / "attempts" / "index.jsonl"
            started = {json.loads(l)["request_id"] for l in index.read_text().splitlines()} if index.is_file() else set()
            if all((trace / "attempts" / (rid + ".json")).is_file() for rid in started):
                break
            await asyncio.sleep(0.25)
        route = "admission:18180 -> Sub2API /v1/chat/completions model " + MODEL
        try:
            registry = official_cost.load_price_registry()
        except Exception as exc:
            # An unusable price registry (or a LiteLLM registration failure) must not fail the Trial; every
            # request is then UNKNOWN_MODEL_PRICE and the error is recorded.
            registry, meta["price_registry_error"] = [], "%s: %s" % (type(exc).__name__, str(exc)[:300])
        rows = official_cost.request_rows(trace, run_id=self.logs_dir.parents[1].name, session_id=meta.get("sessionId"),
                                          actual_provider=official_cost.FORMAL_ROUTE_PROVIDER, route=route, registry=registry)
        ledger = official_cost.write_ledger(rows, self.logs_dir / "MODEL_USAGE_LEDGER.jsonl")
        reference = official_cost.populate_context(context, rows, ledger)
        reported = meta.get("usage") or {}
        reference["agent_reported"] = {"promptTokens": reported.get("promptTokens"),
                                       "completionTokens": reported.get("completionTokens"),
                                       "requests": reported.get("requests")}
        meta["usage_ledger"] = reference
        context.metadata = meta

    async def _cognition_status(self, environment, context):
        """Record the Run's Cognitive Core state from the same workspace database (no model request)."""
        import shlex
        from lcx_agent import ROOT
        meta = context.metadata or {}
        cognition_value = self._cognition_value(environment)
        try:
            workspace = await self._workspace(environment)
            result = await environment.exec(
                command=f"cd {shlex.quote(workspace)} && {ROOT}/lcx-go cognition status",
                env={"XDG_CONFIG_HOME": f"{ROOT}/xdg", "XDG_STATE_HOME": f"{ROOT}/state",
                     "XDG_CACHE_HOME": f"{ROOT}/cache", "LCX_EXP_KEY": "dummy-exp-key",
                     "LCX_COGNITION": cognition_value},
                timeout_sec=60)
            status = json.loads(result.stdout) if result.return_code == 0 else None
            enabled = bool(status and status.get("enabled") is True)
            record = {"enabled": enabled, "exit": result.return_code, "stderr": (result.stderr or "")[:500]}
            if cognition_value == "0":
                record["cognition_enabled"] = enabled
                record["configured"] = "0"
            meta["cognition"] = record
        except Exception as exc:
            record = {"enabled": False, "error": "%s: %s" % (type(exc).__name__, str(exc)[:300])}
            if cognition_value == "0":
                record["cognition_enabled"] = False
                record["configured"] = "0"
            meta["cognition"] = record
        context.metadata = meta

    def _config(self, workspace):
        config = super()._config(workspace)
        provider = config["providers"]["local"]
        model = next(iter(provider["models"].values()))
        model["modelID"] = MODEL
        # Keep the LC context capacity; remove only the non-default configured
        # output cap (32768) so Core sends no max_tokens and the API default applies.
        model["limit"].pop("output", None)
        reasoning = dict(model.get("reasoning") or {})
        efforts = list(reasoning.get("efforts") or ["low", "medium", "high", "max"])
        if "max" not in efforts:
            efforts.append("max")
        reasoning.setdefault("format", "reasoning-effort")
        reasoning.setdefault("echo", "reasoning_content")
        reasoning["efforts"] = efforts
        model["reasoning"] = reasoning
        # Local selection uses provider/alias; the slash in the wire ID is not
        # another local provider boundary (same convention as bench004_combo).
        provider["models"] = {"deepseek-v4.1-flash": model}
        config["model"] = "local/deepseek-v4.1-flash"
        config["effort"] = {"default": "max"}
        return config

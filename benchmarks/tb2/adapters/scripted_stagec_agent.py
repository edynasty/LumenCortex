"""Zero-model scripted Agent for the TB2-Minimal Stage C cohort only.

Setup is the LC benchmark Agent's setup, byte for byte (LC assets, the frozen Core binary and the
DIG B0 trust anchor), so the sandbox boundary is identical. ``run`` differs in exactly one way:
the model is never called. One host script bound by SHA-256 in the cohort plan is uploaded and
executed in the Agent container with the same working directory and the same environment the LC
Agent uses, under the same Agent timeout. Official verifier, ``/tests`` and Reward are unchanged.

A scripted Agent exists only for the dedicated Stage C cohort; any other cohort is refused here and
in ``pipeline.validate_agent_mode`` plus ``pipeline.bind_configs``.
"""
import hashlib
import json
from pathlib import Path
import shlex
from typing import override

from admission import require_scope
from benchmark_agent import LcxBenchmark
from harbor.environments.base import BaseEnvironment
from harbor.models.agent.context import AgentContext
from lcx_agent import ROOT
from pipeline import (AGENT_MODE_SCRIPTED, COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT, stagec_script_problem,
                      STAGEC_VARIANTS)

STAGEC = COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT
SCRIPT_ROOT = ROOT + "/stagec"
# The LC Agent's own process environment, without a model credential: Stage C must issue no request.
SCRIPT_ENV = {"XDG_CONFIG_HOME": ROOT + "/xdg", "XDG_STATE_HOME": ROOT + "/state",
              "XDG_CACHE_HOME": ROOT + "/cache", "LCX_POLICY": "full"}


def _sha256(data):
    return hashlib.sha256(data).hexdigest()


def authorize_script(stagec, cohort_id=None, *, kind="scheduler"):
    """The single authorization gate: Stage C only, plan-bound variant and script."""
    if kind != "scheduler" or cohort_id != STAGEC:
        raise ValueError("scripted Agent is only allowed in the Stage C scheduler cohort")
    if not isinstance(stagec, dict):
        raise ValueError("Stage C requires the plan-bound script")
    variant = stagec.get("variant")
    if variant not in STAGEC_VARIANTS:
        raise ValueError("Stage C variant is not reference or negative")
    if variant == "negative" and not isinstance(stagec.get("sacrifice"), str):
        raise ValueError("negative Stage C Slot requires its sacrificial host path")
    problem = stagec_script_problem(stagec.get("script"), variant)
    if problem is not None:
        raise ValueError(problem)
    if not isinstance(stagec.get("script_sha256"), str) or len(stagec["script_sha256"]) != 64:
        raise ValueError("Stage C script is not bound by SHA-256")
    return dict(stagec)


def model_request_problem(trace_requests, reported):
    """Zero model requests is a hard property of Stage C, not a reported statistic."""
    if trace_requests not in (0, None):
        return "model proxy recorded %r requests" % (trace_requests,)
    if reported not in (0, None):
        return "Agent reported %r model requests" % (reported,)
    return None


class ScriptedStageC(LcxBenchmark):
    """Reference and negative Stage C runs: Agent boundary and official verifier, no model requests."""
    ARM = "LC-STAGEC-SCRIPTED"

    def __init__(self, *args, stagec=None, **kwargs):
        super().__init__(*args, **kwargs)
        scope = require_scope()
        self.stagec = authorize_script(stagec, (scope.get("metadata") or {}).get("cohort_id"), kind=scope["kind"])

    @override
    async def run(self, instruction: str, environment: BaseEnvironment, context: AgentContext) -> None:
        script = Path(self.stagec["script"])
        data = script.read_bytes()
        if _sha256(data) != self.stagec["script_sha256"]:
            raise RuntimeError("Stage C script differs from the plan SHA-256")
        workspace = await self._workspace(environment)
        local = self.logs_dir
        local.mkdir(parents=True, exist_ok=True)
        (local / "instruction.md").write_text(instruction)
        target = SCRIPT_ROOT + "/" + self.stagec["variant"] + "-" + script.name
        await environment.exec(command="mkdir -p " + SCRIPT_ROOT, user="root")
        await environment.upload_file(script, target)
        prepared = await environment.exec(command="set -eu; chmod 0755 " + shlex.quote(target), user="root",
                                          timeout_sec=60)
        if prepared.return_code != 0:
            raise RuntimeError("Stage C script upload failed: " + (prepared.stderr or "")[:300])
        # Official solution/solve.sh files are bash scripts; running them under dash would reject a
        # legitimate reference run, so bash is required and its absence fails loudly.
        shell = await environment.exec(command="command -v bash", user="root", timeout_sec=30)
        if shell.return_code != 0 or not (shell.stdout or "").strip():
            raise RuntimeError("Stage C requires bash in the Agent image")
        command = ("cd " + shlex.quote(workspace) + " && bash " + shlex.quote(target)
                   + " > " + ROOT + "/result.json 2> " + ROOT + "/stderr.txt; echo \"exit=$?\" > " + ROOT + "/exit.txt")
        env = dict(SCRIPT_ENV)
        if self.stagec.get("sacrifice"):
            env["LCX_STAGEC_SACRIFICE"] = str(self.stagec["sacrifice"])
        try:
            await environment.exec(command=command, env=env)
        finally:
            await self._collect(environment, context)

    @override
    async def _collect(self, environment: BaseEnvironment, context: AgentContext) -> None:
        await super()._collect(environment, context)
        meta = context.metadata or {}
        pipeline = getattr(environment, "_pipeline", None) or {}
        assets = pipeline.get("environment_assets")
        trace_requests, trace_source = None, None
        if assets:
            index = Path(assets) / "execution" / "trace" / self.logs_dir.parent.name / "attempts" / "index.jsonl"
            trace_source = str(index)
            trace_requests = len(index.read_text().splitlines()) if index.is_file() else 0
        reported = (meta.get("usage") or {}).get("requests")
        problem = model_request_problem(trace_requests, reported)
        if problem is not None:
            raise RuntimeError("scripted Stage C Agent issued model requests: " + problem)
        record = {"variant": self.stagec["variant"], "script": self.stagec["script"],
                  "script_sha256": self.stagec["script_sha256"], "agent_mode": AGENT_MODE_SCRIPTED,
                  "model_requests": 0, "trace": trace_source, "exit": meta.get("exit")}
        (self.logs_dir / "stagec.json").write_text(json.dumps(record, indent=2))
        meta.update(model_requests=0, stagec=record)
        context.metadata = meta

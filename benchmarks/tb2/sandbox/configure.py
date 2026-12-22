"""Prepare a NEW future JobConfig; never launches Harbor or edits historical jobs."""
import argparse
import json
from pathlib import Path
import tomllib

from harbor.models.job.config import JobConfig


def configure(source):
    from pipeline import COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT
    source = dict(source)
    stagec = source.get("job_name") == COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT
    agent = "scripted_stagec_agent:ScriptedStageC" if stagec else "benchmark_agent:LcxBenchmark"
    if not source.get("agents"):
        if stagec:
            raise ValueError("Stage C requires the scripted Agent import path")
        source["agents"] = [{"import_path": "benchmark_agent:LcxBenchmark"}]
    environment = dict(source.get("environment") or {})
    if environment.get("import_path") not in (None, "secure_docker:SecureDocker"):
        raise ValueError("explicit historical/alternate environment forbidden")
    if environment.get("type") not in (None, "docker"):
        raise ValueError("explicit non-Docker environment forbidden")
    if environment.get("kwargs") not in (None, {}, {"model_port": 18180, "artifact_port": 18281}):
        raise ValueError("explicit sandbox override forbidden")
    environment["import_path"] = "secure_docker:SecureDocker"
    source["environment"] = environment
    config = JobConfig.model_validate(source)
    if config.verifier.import_path is not None or config.verifier.kwargs:
        raise ValueError("custom verifier would bypass stopped-Agent publication")
    if source.get("environment", {}).get("delete") is False or source.get("environment", {}).get("force_build"):
        raise ValueError("sandbox must delete owned resources and forbid runtime builds")
    if len(config.agents) != 1 or config.agents[0].import_path != agent:
        raise ValueError("only the registered TB2 Agent for this cohort is supported")
    if config.environment.extra_docker_compose or config.environment.mounts:
        raise ValueError("remove host mounts/compose overrides from new config")
    for task in config.tasks:
        metadata = tomllib.loads((Path(task.path) / "task.toml").read_text())
        if metadata.get("verifier", {}).get("environment_mode", "shared") != "shared":
            raise ValueError("snapshot boundary requires existing shared-mode TB2 tasks")
    config.environment.import_path = "secure_docker:SecureDocker"
    config.environment.kwargs = {"model_port": 18180, "artifact_port": 18281}
    config.environment.delete = True
    config.environment.force_build = False
    # Existing TB2 task shared mode remains unchanged. The environment cuts over
    # to a stopped-filesystem snapshot when Harbor publishes /tests.
    config.verifier.env = {k: v for k, v in config.verifier.env.items() if "proxy" not in k.lower()}
    config.agents[0].env = {k: v for k, v in config.agents[0].env.items() if "proxy" not in k.lower()}
    return config.model_dump(mode="json")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    result = configure(json.loads(args.source.read_text()))
    with args.output.open("x") as out:
        json.dump(result, out, indent=2)
        out.write("\n")

"""Delete the policy only in an owned diagnostic sandbox; adapter must refuse."""
import argparse
import asyncio
import json
from pathlib import Path
import tomllib

from harbor.models.task.config import EnvironmentConfig
from harbor.models.trial.paths import TrialPaths
from admission import launch_scope
from benchmark_agent import LcxBenchmark
from secure_docker import SecureDocker


async def main(args):
    args.output.mkdir(parents=True,exist_ok=False)
    task=args.task
    with launch_scope('environment-acceptance',{'scenario':'missing-policy-negative'}):
        env=SecureDocker(environment_dir=task/'environment',environment_name='tb2-policy-negative',session_id='tb2-policy-'+args.output.name,
            trial_paths=TrialPaths(trial_dir=args.output),task_env_config=EnvironmentConfig.model_validate(tomllib.loads((task/'task.toml').read_text())['environment']))
        try:
            await env.start(False)
            await env._run_docker_compose_command(['exec','-T','lc-network-guard','nft','delete','table','inet','lc_tb2'])
            agent=LcxBenchmark(logs_dir=args.output/'agent',binary_path=args.binary,proxy_url='http://host.docker.internal:18180/v1',run_id='policy-negative')
            refused=False
            try:await agent.setup(env)
            except RuntimeError as exc:refused=True;error=str(exc)
            result={'adapter_refused_missing_policy':refused,'error':error if refused else None,'agent_cli_started':False,'paid_requests':0}
            (args.output/'result.json').write_text(json.dumps(result,indent=2));print(json.dumps(result))
            if not refused:raise RuntimeError('adapter ignored missing kernel policy')
        finally:await env.stop(True)


if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__);p.add_argument('--output',required=True,type=Path);p.add_argument('--task',required=True,type=Path);p.add_argument('--binary',required=True,type=Path)
    asyncio.run(main(p.parse_args()))

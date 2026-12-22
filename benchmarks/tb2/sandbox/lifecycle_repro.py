"""Background-service survival across the Agent->Verifier transition; no model, no official tests.

A fake service is started detached inside the real task image (as an Agent's bash
tool would), then the sandbox's own transition runs and the new Verifier container
probes the port. ``--sandbox`` selects which adapter revision's SecureDocker to load,
so the same script reproduces the old behaviour and checks the new one.
"""
import argparse
import asyncio
import json
from pathlib import Path
import sys
import tempfile
import tomllib

PROBE = ("python3 -c \"import urllib.request,sys\ntry:\n print(urllib.request.urlopen('http://localhost:5000/',timeout=5).status)\n"
         "except Exception as e:\n print(type(e).__name__, e); sys.exit(1)\"")


async def run(args):
    sys.path[:0] = [str(args.sandbox)]
    from harbor.models.task.config import EnvironmentConfig
    from harbor.models.trial.paths import TrialPaths
    from admission import launch_scope
    from secure_docker import EVIDENCE_DIRNAME, SecureDocker
    from verifier_integrity import PRIVATE_DIRNAME
    args.output.mkdir(parents=True, exist_ok=False)
    task = args.workspace / 'bench/tb2/terminal-bench' / args.task
    config = EnvironmentConfig.model_validate(tomllib.loads((task / 'task.toml').read_text())['environment'])
    metadata = {'scenario': 'service-lifecycle-repro', 'execution_pipeline': {
        'workspace': str(args.workspace), 'dependency_root': str(args.workspace / 'bench/evidence/tb2-adapter-rollout-20261105')}}
    record = {'sandbox': str(args.sandbox), 'task_image': config.docker_image, 'model_requests': 0,
              'official_tests_executed': False, 'steps': []}
    environment = None

    async def step(name, command, service=None):
        if service:
            result = await environment.service_exec(command, service=service, user='root', timeout_sec=60)
        else:
            result = await environment.exec(command=command, user='root', timeout_sec=60)
        record['steps'].append({'name': name, 'exit': result.return_code, 'stdout': result.stdout, 'stderr': result.stderr})
        return result
    try:
        with launch_scope('environment-acceptance', metadata):
            environment = SecureDocker(environment_dir=task / 'environment', environment_name='lifecycle-' + args.task,
                session_id='lifecycle-' + args.output.name, trial_paths=TrialPaths(trial_dir=args.output), task_env_config=config)
            await environment.start(False)
            await step('agent-start-fake-service', 'mkdir -p /tmp/fake-svc && cd /tmp/fake-svc && echo ok > index.html && '
                       '(setsid nohup python3 -m http.server 5000 --bind 0.0.0.0 >/tmp/fake-svc.log 2>&1 &) ; sleep 2; cat /tmp/fake-svc.log')
            agent_probe = await step('agent-phase-probe', PROBE)
            await step('agent-phase-pids', 'for d in /proc/[0-9]*; do c=$(tr "\\0" " " < $d/cmdline 2>/dev/null); case "$c" in *http.server*) echo ${d#/proc/} $c;; esac; done')
            await environment._begin_verification()
            with tempfile.TemporaryDirectory() as synthetic:
                (Path(synthetic) / 'synthetic-only.txt').write_text('not an official test\n')
                await environment.upload_dir(synthetic, '/tests')
            verifier_probe = await step('verifier-phase-probe', PROBE)
            record['agent_phase_status'] = agent_probe.stdout.strip()
            record['verifier_phase_status'] = verifier_probe.stdout.strip()
            record['service_reachable_in_verifier'] = verifier_probe.return_code == 0
            sandbox = args.output / PRIVATE_DIRNAME / EVIDENCE_DIRNAME
            for name in ('verifier-transition.json', 'service-lifecycle.json'):
                if (sandbox / name).is_file():
                    record[name] = json.loads((sandbox / name).read_text())
    except Exception as exc:
        record['error'] = type(exc).__name__ + ': ' + str(exc)
    finally:
        if environment is not None:
            await environment.stop(True)
    (args.output / 'LIFECYCLE_RESULT.json').write_text(json.dumps(record, indent=2))
    print(json.dumps({k: record.get(k) for k in ('agent_phase_status', 'verifier_phase_status', 'service_reachable_in_verifier', 'error')}))


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ('workspace', 'sandbox', 'output'):
        parser.add_argument('--' + name, type=Path, required=True)
    parser.add_argument('--task', default='hf-model-inference')
    asyncio.run(run(parser.parse_args()))

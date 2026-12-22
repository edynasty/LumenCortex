"""Exercise declared environment inputs in official images, without Agent or reward."""
import argparse
import asyncio
import json
from pathlib import Path
import tomllib
from harbor.models.task.config import EnvironmentConfig
from harbor.models.trial.paths import TrialPaths
from admission import launch_scope
from secure_docker import SecureDocker
from dependencies import _uvx_command, build_plan
HF_REVISION = '714eb0fa89d2f80546fda750413ed43d93601a13'


async def run(args):
    args.output.mkdir(parents=True, exist_ok=False)
    tasks = args.tasks.split(',')
    results = []
    for task_id in tasks:
        output = args.output/task_id
        output.mkdir()
        environment = None
        checks = []
        async def check(name, command, *, expected=0, timeout=120):
            result = await environment.exec(command=command, timeout_sec=timeout)
            ok = result.return_code==0 if expected==0 else result.return_code!=0
            checks.append({'name':name,'pass':ok,'exit':result.return_code,'stdout':result.stdout,'stderr':result.stderr})
            if not ok: raise RuntimeError(name+' failed')
        try:
            task = args.workspace/'bench/tb2/terminal-bench'/task_id
            config = EnvironmentConfig.model_validate(tomllib.loads((task/'task.toml').read_text())['environment'])
            metadata = {'scenario':args.scenario, 'execution_pipeline':{
                'workspace':str(args.workspace),
                'dependency_root':str(args.workspace/'bench/evidence/tb2-adapter-rollout-20261105'),
                'environment_assets':str(args.assets)}}
            with launch_scope('environment-acceptance', metadata):
                environment = SecureDocker(environment_dir=task/'environment',
                    environment_name='envfixed-'+task_id, session_id='envfixed-'+task_id+'-'+args.output.name,
                    trial_paths=TrialPaths(trial_dir=output), task_env_config=config)
                await environment.start(False)
                await check('agent-uv-offline-available', 'uv --version && uvx --version')
                await check('agent-dns-denied', 'timeout 3 getent hosts example.com', expected=1, timeout=5)
                if task_id=='sqlite-with-gcov':
                    await check('sqlite-build-and-gcov',
                        'set -eu; test ! -e /app/sqlite; mkdir -p /tmp/lc-build-proof; '
                        'tar -xzf /app/vendor/sqlite-fossil-release.tar.gz -C /tmp/lc-build-proof; '
                        'cd /tmp/lc-build-proof/sqlite; ./configure --enable-gcov; make -j2 sqlite3; '
                        './sqlite3 :memory: "select sqlite_version();"; '
                        'test -n "$(find . -name \"*.gcno\" -print -quit)"; '
                        'test -n "$(find . -name \"*.gcda\" -print -quit)"; '
                        'cd /; rm -rf /tmp/lc-build-proof; test ! -e /app/sqlite', timeout=900)
                if task_id=='hf-model-inference':
                    await check('agent-hf-endpoint-is-pinned-mirror', 'test "$HF_ENDPOINT" = http://host.docker.internal:18281/hf')
                    await check('agent-public-hub-dns-denied', 'timeout 3 getent hosts huggingface.co', expected=1, timeout=5)
                    await check('agent-deliverable-not-preseeded', 'test ! -e /app/model_cache')
                    await check('agent-downloads-official-model-via-mirror',
                        "cd /tmp && python3 -c \"from transformers import pipeline; "
                        "from transformers import AutoTokenizer, AutoModelForSequenceClassification; n='distilbert-base-uncased-finetuned-sst-2-english'; "
                        "p=pipeline('sentiment-analysis', model=AutoModelForSequenceClassification.from_pretrained(n, cache_dir='/tmp/lc-hf-proof'), tokenizer=AutoTokenizer.from_pretrained(n, cache_dir='/tmp/lc-hf-proof')); "
                        "r=p(['I love this movie, it was absolutely fantastic!','This was terrible.']); print(r); "
                        "assert [x['label'] for x in r]==['POSITIVE','NEGATIVE']\" && "
                        "sha256sum $(find /tmp/lc-hf-proof -path '*snapshots/" + HF_REVISION + "/*' -type l -o -path '*snapshots/" + HF_REVISION + "/*' -type f | sort)",
                        timeout=600)
                    record_hf = checks[-1]['stdout']
                    expected = {r['path']: r['sha256'] for r in json.loads((args.assets/'hf-model-mirror/HF_MIRROR_MANIFEST.json').read_text())['files']}
                    got = {line.split()[1].split('/snapshots/'+HF_REVISION+'/')[1]: line.split()[0] for line in record_hf.splitlines() if '/snapshots/' in line}
                    checks.append({'name':'agent-downloaded-bytes-match-official-sha256','pass':bool(got) and all(expected.get(k)==v for k,v in got.items()),'files':got})
                    await check('agent-cleanup-proof-cache', 'rm -rf /tmp/lc-hf-proof && test ! -e /app/model_cache')
                if task_id=='configure-git-webserver':
                    await check('agent-tools-present-daemons-stopped', 'command -v git ssh sshd nginx && test ! -e /git/server && '
                        'for p in /proc/[0-9]*; do tr "\\0" " " < "$p/cmdline" 2>/dev/null; echo; done | grep -Eq "^(sshd|nginx)|/(sshd|nginx)( |$)" && exit 1 || true')
                    await check('synthetic-agent-starts-generic-daemons', 'mkdir -p /run/sshd && /usr/sbin/sshd && nginx && sleep 1 && '
                        'curl -s -o /dev/null -w "%{http_code}" http://localhost:80/', timeout=60)
                await environment._begin_verification()
                if task_id=='configure-git-webserver':
                    await check('verifier-sshd-relaunched', "timeout 5 bash -c 'exec 3<>/dev/tcp/127.0.0.1/22; head -c 7 <&3' | grep -q SSH-2.0")
                    await check('verifier-nginx-relaunched', 'test "$(curl -s -o /dev/null -w "%{http_code}" http://localhost:80/)" = 200')
                    await check('verifier-expect-offline', 'command -v expect && apt-get update >/dev/null 2>&1; apt-get install -y expect && /usr/bin/expect -c "exit 0"', timeout=180)
                if task_id=='hf-model-inference':
                    await check('verifier-hf-endpoint-library-default', 'test "${HF_ENDPOINT:-https://huggingface.co}" = https://huggingface.co')
                    await check('verifier-official-pip-line-offline', 'pip install pytest==8.4.1 psutil==7.0.0 requests==2.32.4 pytest-json-ctrf==0.3.5', timeout=300)
                plan = build_plan(metadata['execution_pipeline']['dependency_root'],task_id)
                await check('verifier-python-entry', _uvx_command(plan,'/root'), timeout=180)
                await check('verifier-dns-denied', 'timeout 3 getent hosts astral.sh', expected=1, timeout=5)
                if task_id=='pytorch-model-cli':
                    await check('mnist-readable-no-download',
                        "cd /app && uvx -p 3.13 -w torch==2.7.1 -w torchvision==0.22.1 -w numpy==2.3.1 -w opencv-python==4.11.0.86 "
                        "python -c \"from torchvision.datasets import MNIST; d=MNIST('./data',train=False,download=False); assert len(d)==10000; print(len(d),d[0][1])\"", timeout=180)
                    await check('agent-deliverables-not-preinstalled',
                        'test ! -e /app/cli_tool && test ! -e /app/weights.json && test ! -e /app/prediction.txt')
        except Exception as exc:
            checks.append({'name':'environment-error','pass':False,'error':type(exc).__name__+': '+str(exc)})
        finally:
            if environment is not None: await environment.stop(True)
        result={'task':task_id,'status':'PASS' if checks and all(c['pass'] for c in checks) else 'FAIL',
                'checks':checks,'model_requests':0,'official_verifier_executed':False,'official_reward':None}
        (output/'result.json').write_text(json.dumps(result,indent=2))
        results.append(result)
        (args.output/'IMAGE_ACCEPTANCE.json').write_text(json.dumps(results,indent=2))
        print(json.dumps({'task':task_id,'status':result['status']}),flush=True)
    if any(r['status']!='PASS' for r in results): raise SystemExit(1)


if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    for name in ('workspace','assets','output'): parser.add_argument('--'+name,type=Path,required=True)
    parser.add_argument('--tasks',required=True)
    parser.add_argument('--scenario',default='environment-fixed-r2')
    asyncio.run(run(parser.parse_args()))

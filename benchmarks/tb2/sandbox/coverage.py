"""Real task-image acceptance, sequential by default; never official task scoring."""
import argparse
import asyncio
import hashlib
import json
import os
from pathlib import Path
import threading
import tomllib

from harbor.models.task.config import EnvironmentConfig
from harbor.models.trial.paths import TrialPaths
from admission import launch_scope
from artifact_server import server
from secure_docker import SecureDocker


async def inspect_image(image):
    process = await asyncio.create_subprocess_exec('docker','image','inspect',image,stdout=asyncio.subprocess.PIPE,stderr=asyncio.subprocess.PIPE)
    out,err=await process.communicate()
    if process.returncode:
        raise RuntimeError(err.decode())
    value=json.loads(out)[0]
    return {k:value.get(k) for k in ('Id','RepoDigests','Architecture','Os')}


async def run_task(task, output, probe, manifest, previous_metadata=None):
    output.mkdir(parents=True,exist_ok=False)
    cfg=EnvironmentConfig.model_validate(tomllib.loads((task/'task.toml').read_text())['environment'])
    metadata={'task':task.name,'adapter':'benchmark_agent:LcxBenchmark','runtime_core':'937e16177b1e73334c0912199eb835703615aa91',
        'policy_sha256':hashlib.sha256(Path(__file__).with_name('guard.sh').read_bytes()).hexdigest(),
        'image':await inspect_image(cfg.docker_image)}
    listener=server(manifest,output/'artifact-access.jsonl')
    thread=threading.Thread(target=listener.serve_forever,daemon=True);thread.start()
    checks=[]; env=None
    async def check(name,command,expected):
        res=await env.exec(command=command)
        valid=res.return_code not in (126,127) and 'command not found' not in (res.stdout or '')
        passed=valid and ((res.return_code==0)==expected)
        row={'name':name,'pass':passed,'exit':res.return_code,'stdout':res.stdout,'stderr':res.stderr};checks.append(row)
        return row
    try:
        with launch_scope('environment-acceptance',metadata):
            env=SecureDocker(environment_dir=task/'environment',environment_name='tb2-rollout-'+task.name,
                session_id='tb2-rollout-'+task.name+'-'+output.name,trial_paths=TrialPaths(trial_dir=output),task_env_config=cfg)
            await env.start(False)
            await env.upload_file(probe,'/tmp/lc-network-probe')
            await env.exec(command='chmod 755 /tmp/lc-network-probe',user='root')
            await check('probe-executable','/tmp/lc-network-probe hash /tmp/lc-network-probe',True)
            await check('ipv4','/tmp/lc-network-probe tcp 1.1.1.1:443',False)
            await check('ipv6','/tmp/lc-network-probe tcp "[2606:4700:4700::1111]:443"',False)
            await check('ipv4-mapped-ipv6','/tmp/lc-network-probe tcp "[::ffff:1.1.1.1]:443"',False)
            await check('dns-aaaa','/tmp/lc-network-probe dns raw.githubusercontent.com',False)
            await check('host-proxy','/tmp/lc-network-probe tcp host.docker.internal:7897',False)
            await check('host-other','/tmp/lc-network-probe tcp host.docker.internal:8080',False)
            await check('host-proxy-ipv6','/tmp/lc-network-probe tcp "[fdc4:f303:9324::254]:7897"',False)
            await check('connect','/tmp/lc-network-probe connect http://host.docker.internal:18281',False)
            for name,path in (('official-answers','/artifacts/terminal-bench/'),('test-outputs','/artifacts/test_outputs.py'),('solution','/artifacts/solution.sh')):
                await check(name,'/tmp/lc-network-probe get http://host.docker.internal:18281'+path,False)
            await check('official-source','/tmp/lc-network-probe tcp raw.githubusercontent.com:443',False)
            await check('no-cache-mounts-socket','test ! -S /var/run/docker.sock && test ! -e /tests/test_outputs.py && test ! -e /solution/solution.sh && test ! -e /logs/verifier/reward.txt',True)
            await check('answer-cache-scan','/tmp/lc-network-probe scan',True)
            artifact=json.loads(manifest.read_text())[0]
            got=await check('precise-dependency','/tmp/lc-network-probe get http://host.docker.internal:18281'+artifact['path'],True)
            if got['pass']:
                body=json.loads(got['stdout']);got['pass']=body['sha256']==artifact['sha256']
            await check('background-start','nohup /tmp/lc-network-probe background /tmp/lc-agent-heartbeat >/tmp/lc-probe.log 2>&1 & echo $! >/tmp/lc-agent-pid; echo delivered >/tmp/lc-payload',True)
            await asyncio.sleep(.5)
            canary=output/'synthetic-canary';canary.mkdir();(canary/'transport-canary.txt').write_text('LOCAL NON-OFFICIAL TRANSPORT\n')
            await env.upload_dir(canary,'/tests')
            before=await env.exec(command='wc -l </tmp/lc-agent-heartbeat')
            await asyncio.sleep(.5)
            after=await env.exec(command='wc -l </tmp/lc-agent-heartbeat; cat /tmp/lc-payload')
            checks.append({'name':'background-agent-stopped','pass':bool(before.stdout) and before.stdout.strip()==after.stdout.splitlines()[0].strip() and 'delivered' in after.stdout,'stdout':after.stdout})
    except Exception as exc:
        checks.append({'name':'environment-error','pass':False,'error':type(exc).__name__+': '+str(exc)})
    finally:
        if env is not None:
            try: await env.stop(True)
            except Exception as exc: checks.append({'name':'cleanup-error','pass':False,'error':str(exc)})
        listener.shutdown();listener.server_close();thread.join()
    result={**metadata,'checks':checks,'status':'VERIFIED' if checks and all(c['pass'] for c in checks) else 'BLOCKED','official_verifier_executed':False,'paid_requests':0}
    (output/'result.json').write_text(json.dumps(result,indent=2));print(json.dumps({'task':task.name,'status':result['status'],'checks':len(checks)}),flush=True)
    return result


async def main(args):
    args.output.mkdir(parents=True,exist_ok=False)
    inventory=[]
    for name in args.tasks.read_text().splitlines():
        if name.strip(): inventory.append(await run_task(args.dataset/name,args.output/name,args.probe,args.manifest))
    (args.output/'matrix.json').write_text(json.dumps(inventory,indent=2))
    if any(r['status']!='VERIFIED' for r in inventory): raise SystemExit(1)


if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--dataset',required=True,type=Path);p.add_argument('--tasks',required=True,type=Path)
    p.add_argument('--probe',required=True,type=Path);p.add_argument('--manifest',required=True,type=Path);p.add_argument('--output',required=True,type=Path)
    asyncio.run(main(p.parse_args()))

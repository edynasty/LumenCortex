"""Synthetic file delivery across stopped-Agent boundary; no official Verifier."""
import argparse
import asyncio
import hashlib
import json
from pathlib import Path
import tempfile
import tomllib
from harbor.models.task.config import EnvironmentConfig
from harbor.models.trial.paths import TrialPaths
from admission import launch_scope
from secure_docker import SecureDocker
from transport import receive


async def main(args):
    args.output.mkdir(parents=True,exist_ok=False)
    payload=b'SYNTHETIC DELIVERY, NOT AN OFFICIAL TASK RESULT\x00\xff\n'
    expected=hashlib.sha256(payload).hexdigest()
    with launch_scope('environment-acceptance',{'scenario':'verifier-transport'}):
        env=SecureDocker(environment_dir=args.task/'environment',environment_name='tb2-transport',session_id='tb2-transport-'+args.output.name,
            trial_paths=TrialPaths(trial_dir=args.output),task_env_config=EnvironmentConfig.model_validate(tomllib.loads((args.task/'task.toml').read_text())['environment']))
        checks=[]
        try:
            await env.start(False)
            p=args.output/'payload.bin';p.write_bytes(payload)
            await env.upload_file(p,'/tmp/lc-delivery.bin')
            await env.exec(command='chmod 600 /tmp/lc-delivery.bin; cp /tmp/lc-delivery.bin /tmp/lc-unreadable.bin; chmod 000 /tmp/lc-unreadable.bin; mkdir -p /root/lc-private; printf private >/root/lc-private/material; chmod 700 /root/lc-private')
            permission=await env.exec(command='cat /root/lc-private/material',user='65534')
            checks.append({'name':'agent-no-verifier-mount','pass':(await env.exec(command='test ! -e /tests/transport.txt && test ! -e /logs/verifier/reward.txt')).return_code==0})
            checks.append({'name':'unprivileged-file-permission','pass':permission.return_code!=0,'exit':permission.return_code,'stderr':permission.stderr})
            canary=args.output/'canary';canary.mkdir();(canary/'transport.txt').write_text('SYNTHETIC TRUSTED PUBLICATION\n')
            await env.upload_dir(canary,'/tests')
            good=await receive(env,[{'path':'/tmp/lc-delivery.bin','name':'payload.bin','sha256':expected}],args.output/'received')
            checks.append({'name':'trusted-receive-sha256','pass':good['status']=='received' and (args.output/'received/payload.bin').read_bytes()==payload,'receipt':good})
            absent=await receive(env,[{'path':'/tmp/nonexistent-delivery','name':'missing','sha256':expected}],args.output/'missing')
            checks.append({'name':'unreadable-unavailable-not-success','pass':absent['status']=='verification_unavailable','receipt':absent})
            unreadable=await receive(env,[{'path':'/tmp/lc-unreadable.bin','name':'unreadable','sha256':expected}],args.output/'unreadable')
            checks.append({'name':'mode000-unavailable-not-success','pass':unreadable['status']=='verification_unavailable','receipt':unreadable})
            corrupt=await receive(env,[{'path':'/tmp/lc-delivery.bin','name':'corrupt','sha256':'0'*64}],args.output/'corrupt')
            checks.append({'name':'digest-mismatch-no-publication','pass':corrupt['status']=='verification_unavailable' and not (args.output/'corrupt/corrupt').exists(),'receipt':corrupt})
            checks.append({'name':'published-file-only-after-cutover','pass':env._verification_started and (await env.exec(command='cat /tests/transport.txt')).return_code==0})
        finally:await env.stop(True)
    result={'checks':checks,'pass':all(c['pass'] for c in checks),'official_verifier_executed':False,'paid_requests':0}
    (args.output/'result.json').write_text(json.dumps(result,indent=2));print(json.dumps(result,indent=2))
    if not result['pass']:raise SystemExit(1)


if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__);p.add_argument('--output',required=True,type=Path);p.add_argument('--task',required=True,type=Path)
    asyncio.run(main(p.parse_args()))

"""Install exact apt closures offline inside each real default-deny image."""
import argparse
import asyncio
import hashlib
import json
from pathlib import Path
import tarfile
import tomllib
from harbor.models.task.config import EnvironmentConfig
from harbor.models.trial.paths import TrialPaths
from admission import launch_scope
from secure_docker import SecureDocker


async def main(args):
    args.output.mkdir(parents=True,exist_ok=False)
    rows=json.loads((args.prefetch/'result.json').read_text())
    recovery=json.loads((args.recovery/'result.json').read_text()) if args.recovery else []
    results=[]
    for row in rows:
        task=row['task'];root=args.prefetch
        if row['status']=='BLOCKED' and any(r['task']==task and r['status']=='PREFETCHED' for r in recovery):
            row=next(r for r in recovery if r['task']==task);root=args.recovery
        output=args.output/task;output.mkdir()
        result={'task':task,'status':'BLOCKED','official_verifier_executed':False,'paid_requests':0}
        env=None
        try:
            if row['status']=='NOT_REQUIRED':
                result['status']='NOT_REQUIRED';result['reason']='Official task install script declares no apt work';continue
            if row['status']!='PREFETCHED':raise RuntimeError('missing authenticated apt closure')
            bundle=output/'debs.tar'
            with tarfile.open(bundle,'w') as archive:
                for file in row['files']:
                    p=root/file['file']
                    if hashlib.sha256(p.read_bytes()).hexdigest()!=file['sha256']:raise RuntimeError('deb modified after prefetch')
                    archive.add(p,arcname=p.name)
            path=args.dataset/task;cfg=EnvironmentConfig.model_validate(tomllib.loads((path/'task.toml').read_text())['environment'])
            with launch_scope('environment-acceptance',{'scenario':'apt-offline-install','task':task}):
                env=SecureDocker(environment_dir=path/'environment',environment_name='tb2-apt-'+task,session_id='tb2-apt-'+task+'-'+args.output.name,trial_paths=TrialPaths(trial_dir=output),task_env_config=cfg)
                await env.start(False);await env.upload_file(bundle,'/tmp/lc-debs.tar')
                r=await env.exec(command='mkdir -p /tmp/lc-debs /tmp/lc-empty-sources && tar -xf /tmp/lc-debs.tar -C /tmp/lc-debs && cd /tmp/lc-debs && apt-get -y -o Dir::Etc::sourcelist=/tmp/lc-empty.list -o Dir::Etc::sourceparts=/tmp/lc-empty-sources install /tmp/lc-debs/*.deb && apt-get check && dpkg-query -W '+ ' '.join(row['requested']),timeout_sec=240)
                (output/'install.json').write_text(json.dumps({'exit':r.return_code,'stdout':r.stdout,'stderr':r.stderr},indent=2))
                if r.return_code:raise RuntimeError('offline apt install/closure check failed')
                await env.assert_boundary()
                result.update(status='VERIFIED',requested=row['requested'],package_versions=r.stdout.split('Reading package lists...')[-1],files=row['files'])
        except Exception as exc:result['error']=str(exc)
        finally:
            if env is not None:await env.stop(True)
            (output/'result.json').write_text(json.dumps(result,indent=2));results.append(result)
            print(json.dumps({'task':task,'status':result['status'],'error':result.get('error')}),flush=True)
            (args.output/'matrix.json').write_text(json.dumps(results,indent=2))
    if any(r['status']=='BLOCKED' for r in results):raise SystemExit(1)


if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    for name in ('output','prefetch','dataset'):p.add_argument('--'+name,type=Path,required=True)
    p.add_argument('--recovery',type=Path)
    asyncio.run(main(p.parse_args()))

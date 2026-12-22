"""Install real task-specific dependencies with exact artifacts in default-deny images."""
import argparse
import asyncio
import hashlib
import json
from pathlib import Path
import shlex
import threading
import tomllib
import tarfile
from harbor.models.task.config import EnvironmentConfig
from harbor.models.trial.paths import TrialPaths
from admission import launch_scope
from artifact_server import server
from secure_docker import SecureDocker


async def main(args):
    args.output.mkdir(parents=True,exist_ok=False)
    manifest=json.loads(args.manifest.read_text()); inventory=json.loads(args.inventory.read_text())['tasks']
    apt=json.loads((args.apt/'result.json').read_text())
    results=[]
    for task,metadata in inventory.items():
        output=args.output/task;output.mkdir()
        checks=[];env=None
        listener=server(args.manifest,output/'artifact-access.jsonl');thread=threading.Thread(target=listener.serve_forever,daemon=True);thread.start()
        async def check(name,command):
            r=await env.exec(command=command,timeout_sec=240)
            row={'name':name,'pass':r.return_code==0,'exit':r.return_code,'stdout':r.stdout,'stderr':r.stderr};checks.append(row)
            if r.return_code:raise RuntimeError(name+' failed')
            return r
        try:
            with launch_scope('environment-acceptance',{'scenario':'dependency-installation','task':task}):
                path=args.dataset/task
                cfg=EnvironmentConfig.model_validate(tomllib.loads((path/'task.toml').read_text())['environment'])
                env=SecureDocker(environment_dir=path/'environment',environment_name='tb2-deps-'+task,session_id='tb2-deps-'+task+'-'+args.output.name,trial_paths=TrialPaths(trial_dir=output),task_env_config=cfg)
                await env.start(False)
                await env.upload_file(args.probe,'/tmp/lc-network-probe');await env.exec(command='chmod 755 /tmp/lc-network-probe; mkdir -p /tmp/lc-deps/wheels /tmp/lc-deps/debs')
                commands=['set -eu']
                for row in manifest:
                    target='/tmp/lc-deps/'+row['file']
                    commands.append('mkdir -p '+shlex.quote(str(Path(target).parent))+'; /tmp/lc-network-probe get '+shlex.quote('http://host.docker.internal:18281'+row['path'])+' '+shlex.quote(target))
                    commands.append('test "$(sha256sum '+shlex.quote(target)+' | cut -d " " -f 1)" = '+shlex.quote(row['sha256']))
                await check('exact-artifact-bundle-integrity','; '.join(commands))
                await check('python-uv-bootstrap','cd /tmp/lc-deps && tar -xzf python-runtime.tar.gz && chmod 755 uv uvx && ./uv --version && ./python/bin/python3.13 --version')
                aptrow=next(r for r in apt if r['task']==task)
                if aptrow['status']=='BLOCKED':raise RuntimeError('apt prefetch blocked: '+aptrow['error'])
                if aptrow['status']=='PREFETCHED':
                    bundle=output/'debs.tar'
                    with tarfile.open(bundle,'w') as archive:
                        for row in aptrow['files']:
                            local=args.apt/row['file']
                            if hashlib.sha256(local.read_bytes()).hexdigest()!=row['sha256']:raise RuntimeError('deb hash mismatch')
                            archive.add(local,arcname=local.name)
                    await env.upload_file(bundle,'/tmp/lc-debs.tar')
                    await check('authenticated-deb-bundle','tar -xf /tmp/lc-debs.tar -C /tmp/lc-deps/debs')
                    await check('apt-fixed-offline-install','mkdir -p /tmp/lc-empty-sources && cd /tmp/lc-deps/debs && apt-get -y -o Dir::Etc::sourcelist=/tmp/lc-empty.list -o Dir::Etc::sourceparts=/tmp/lc-empty-sources install /tmp/lc-deps/debs/*.deb && apt-get check && dpkg-query -W '+ ' '.join(shlex.quote(p) for p in metadata['verifier_apt']))
                req='\n'.join(metadata['verifier_python_pins'])+'\n'
                source=output/'requirements.in';source.write_text(req);await env.upload_file(source,'/tmp/lc-deps/requirements.in')
                base='cd /tmp/lc-deps && UV_OFFLINE=1 UV_PYTHON_DOWNLOADS=never ./uv '
                await check('resolve-frozen-wheel-closure',base+'pip compile --python ./python/bin/python3.13 --no-index --find-links wheels --generate-hashes requirements.in -o requirements.lock')
                await check('uv-create-environment',base+'venv --python ./python/bin/python3.13 env')
                if task=='hf-model-inference':
                    await check('pip-only-install', 'cd /tmp/lc-deps && ./python/bin/python3.13 -m pip --python env/bin/python install --no-index --find-links wheels --require-hashes -r requirements.lock')
                else:
                    await check('uv-install-hash-locked',base+'pip install --python env/bin/python --no-index --find-links wheels --require-hashes -r requirements.lock')
                await check('dependency-closure-check',base+'pip check --python env/bin/python && '+ './uv pip freeze --python env/bin/python')
                await env.download_file('/tmp/lc-deps/requirements.lock',output/'requirements.lock')
                smoke=output/'test_local_dependencies.py'
                modules={'hf-model-inference':['psutil','requests'],'multi-source-data-merger':['pandas','pyarrow'],'pytorch-model-cli':['torch','torchvision','numpy','cv2'],'sanitize-git-repo':['git'],'tune-mjcf':['mujoco']}.get(task,[])
                smoke.write_text('import importlib\nimport pytest\n@pytest.mark.parametrize("name",'+repr(modules or ['pytest'])+')\ndef test_dependency_import(name):\n    assert importlib.import_module(name).__name__ == name\ndef test_real_execution(tmp_path):\n    p=tmp_path/"artifact"\n    p.write_bytes(b"local test")\n    assert p.read_bytes()==b"local test"\n')
                await env.upload_file(smoke,'/tmp/lc-deps/test_local_dependencies.py')
                await check('pytest-discovery-execution-ctrf','cd /tmp/lc-deps && env/bin/python -m pytest -q test_local_dependencies.py --ctrf /tmp/lc-deps/local-ctrf.json')
                await env.download_file('/tmp/lc-deps/local-ctrf.json',output/'local-ctrf.json')
                denied=await env.exec(command='/tmp/lc-network-probe get http://host.docker.internal:18281/artifacts/test_outputs.py')
                checks.append({'name':'answers-still-denied-after-install','pass':denied.return_code!=0,'stdout':denied.stdout})
                await env.assert_boundary()
        except Exception as exc:checks.append({'name':'installation-error','pass':False,'error':type(exc).__name__+': '+str(exc)})
        finally:
            if env is not None:await env.stop(True)
            listener.shutdown();listener.server_close();thread.join()
        result={'task':task,'pins':metadata['verifier_python_pins'],'apt':metadata['verifier_apt'],'checks':checks,'status':'VERIFIED' if checks and all(r['pass'] for r in checks) else 'BLOCKED','official_verifier_executed':False,'paid_requests':0}
        (output/'result.json').write_text(json.dumps(result,indent=2));results.append(result)
        print(json.dumps({'task':task,'status':result['status'],'last':checks[-1]}),flush=True)
        (args.output/'matrix.json').write_text(json.dumps(results,indent=2))
    if any(r['status']!='VERIFIED' for r in results):raise SystemExit(1)


if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    for name in ('output','inventory','manifest','dataset','probe','apt'):p.add_argument('--'+name,required=True,type=Path)
    asyncio.run(main(p.parse_args()))

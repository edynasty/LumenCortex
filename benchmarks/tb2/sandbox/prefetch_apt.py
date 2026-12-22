"""Trusted prefetch-only containers; never Agent containers or official tests.

apt authenticates repository indexes before downloading the dependency closure.
Only .deb bytes plus recorded SHA256 enter the default-deny task sandbox.
"""
import argparse
import json
from pathlib import Path
import subprocess
import hashlib


def run(command):
    return subprocess.run(command,capture_output=True,text=True,timeout=900)


def main(args):
    inventory=json.loads(args.inventory.read_text())['tasks']
    args.output.mkdir(parents=True,exist_ok=False)
    results=[]
    for task,value in inventory.items():
        output=args.output/task;output.mkdir()
        packages=value['verifier_apt'];image=value['image_inspect_20261031']['id']
        if not packages:
            results.append({'task':task,'status':'NOT_REQUIRED','packages':[]});continue
        cid=None
        try:
            command=['docker','create','--pull','never','--cpus','1','--memory','1g','--entrypoint','/bin/sh',image,'-c',
                'mkdir -p /tmp/debs/partial; apt-get -o Acquire::Retries=5 update && apt-get -o Acquire::Retries=5 -y --download-only --reinstall -o Dir::Cache::archives=/tmp/debs install '+ ' '.join(packages)]
            r=run(command)
            if r.returncode:raise RuntimeError(r.stderr)
            cid=r.stdout.strip();r=run(['docker','start','-a',cid]);(output/'prefetch.log').write_text(r.stdout+'\n'+r.stderr)
            if r.returncode:raise RuntimeError('trusted apt download failed')
            r=run(['docker','cp',cid+':/tmp/debs/.',str(output)])
            if r.returncode:raise RuntimeError(r.stderr)
            files=[]
            for path in output.glob('*.deb'):
                files.append({'file':str(path.relative_to(args.output)),'sha256':hashlib.sha256(path.read_bytes()).hexdigest(),'bytes':path.stat().st_size})
            results.append({'task':task,'status':'PREFETCHED','requested':packages,'repository_integrity':'apt authenticated Release/Packages without insecure overrides','files':files})
        except Exception as exc:results.append({'task':task,'status':'BLOCKED','error':str(exc)})
        finally:
            if cid:run(['docker','rm','-f',cid])
        (args.output/'result.json').write_text(json.dumps(results,indent=2));print(json.dumps({k:v for k,v in results[-1].items() if k!='files'}),flush=True)
    (args.output/'result.json').write_text(json.dumps(results,indent=2))


if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__);p.add_argument('--inventory',type=Path,required=True);p.add_argument('--output',type=Path,required=True)
    main(p.parse_args())

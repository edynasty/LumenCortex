"""Activate only future workspace entries; retain byte-exact originals for rollback."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import sys
import tempfile

HERE=Path(__file__).resolve().parent
if str(HERE) not in sys.path:
    sys.path.insert(0, str(HERE))
from pipeline import workspace_root


def activate(workspace,receipt_dir):
    workspace=Path(workspace).resolve();receipt_dir=Path(receipt_dir).resolve()
    receipt_dir.mkdir(parents=True,exist_ok=False)
    bindings=[(workspace/'bench/run_tb2.py',HERE/'entry.py'),
              (workspace/'bench/adapters/benchmark_agent.py',HERE.parent/'adapters/benchmark_agent.py')]
    rows=[]
    for destination,target in bindings:
        if not target.is_file():raise FileNotFoundError(target)
        prior={'exists':destination.exists() or destination.is_symlink()}
        if destination.is_symlink():prior['symlink']=os.readlink(destination)
        elif destination.exists():
            body=destination.read_bytes();backup=receipt_dir/(destination.parent.name+'-'+destination.name)
            backup.write_bytes(body);prior.update(backup=str(backup),sha256=hashlib.sha256(body).hexdigest(),mode=destination.stat().st_mode & 0o777)
        rows.append({'destination':str(destination),'target':str(target),'prior':prior})
    # Persist rollback material before changing any binding.
    (receipt_dir/'activation.json').write_text(json.dumps(rows,indent=2))
    for row in rows:
        destination=Path(row['destination']);destination.parent.mkdir(parents=True,exist_ok=True)
        temporary=destination.with_name(destination.name+'.tb2-activation')
        if temporary.exists() or temporary.is_symlink():raise FileExistsError(temporary)
        temporary.symlink_to(os.path.relpath(row['target'],destination.parent))
        os.replace(temporary,destination)
    return rows


if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__);p.add_argument('--workspace',type=Path,default=None);p.add_argument('--receipt',type=Path,required=True)
    a=p.parse_args();ws=a.workspace if a.workspace is not None else workspace_root(HERE);print(json.dumps(activate(ws,a.receipt),indent=2))

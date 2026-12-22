"""Default TB2 entry, activated as bench/run_tb2.py; never legacy fallback."""
from pathlib import Path
import sys

HERE=Path(__file__).resolve().parent
sys.path[:0]=[str(HERE),str(HERE.parent/'adapters')]

import argparse
import asyncio
import json
from rollout import SecureScheduler,prepare


def main():
    p=argparse.ArgumentParser(description=__doc__)
    sub=p.add_subparsers(dest='command',required=True)
    prep=sub.add_parser('prepare');prep.add_argument('source',type=Path);prep.add_argument('output',type=Path)
    launch=sub.add_parser('launch');launch.add_argument('source',type=Path);launch.add_argument('--authorization',required=True,type=Path)
    launch.add_argument('--workspace', type=Path, required=True)
    launch.add_argument('--unstarted-only', action='store_true')
    smoke=sub.add_parser('local-sse');smoke.add_argument('--inventory',type=Path,required=True);smoke.add_argument('--binary',type=Path,required=True);smoke.add_argument('--output',type=Path,required=True)
    native=sub.add_parser('local-native');native.add_argument('--workspace',type=Path,required=True);native.add_argument('--binary',type=Path,required=True);native.add_argument('--output',type=Path,required=True)
    native.add_argument('--image',default='alexgshaw/fix-git:20251031')
    native.add_argument('--service',action='store_true')
    a=p.parse_args()
    if a.command=='prepare':
        prepare(json.loads(a.source.read_text()),a.output)
    elif a.command=='launch':
        asyncio.run(SecureScheduler(json.loads(a.source.read_text())).run_authorized(json.loads(a.authorization.read_text()), a.workspace, unstarted_only=a.unstarted_only))
    elif a.command=='local-native':
        from native_e2e import run
        asyncio.run(run(a))
    else:
        from routing_coverage import main as local_smoke
        asyncio.run(local_smoke(a))


if __name__=='__main__':main()

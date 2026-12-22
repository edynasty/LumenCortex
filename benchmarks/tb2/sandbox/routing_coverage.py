"""Native scheduler/adapter/Core local SSE in every pinned official task image."""
import argparse
import asyncio
import json
from pathlib import Path
from types import SimpleNamespace
from routing_acceptance import main as exercise


async def main(args):
    args.output.mkdir(parents=True,exist_ok=False)
    results=[]
    for task,row in json.loads(args.inventory.read_text())['tasks'].items():
        try:
            await exercise(SimpleNamespace(output=args.output/task,binary=args.binary,image=row['image_inspect_20261031']['id']))
            results.append({'task':task,'status':'VERIFIED','image':row['image_inspect_20261031']['id']})
        except Exception as exc:results.append({'task':task,'status':'BLOCKED','error':str(exc)})
        (args.output/'matrix.json').write_text(json.dumps(results,indent=2))
    if any(r['status']!='VERIFIED' for r in results):raise SystemExit(1)


if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    for name in ('output','binary','inventory'):p.add_argument('--'+name,type=Path,required=True)
    asyncio.run(main(p.parse_args()))

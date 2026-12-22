"""Receive declared delivery files through Docker copy, never task-side hashing."""
import hashlib
import json
from pathlib import Path, PurePosixPath
import tempfile


async def receive(environment, declarations, destination):
    destination=Path(destination)
    destination.mkdir(parents=True,exist_ok=False)
    rows=[]
    for item in declarations:
        source=PurePosixPath(item['path'])
        if not source.is_absolute() or '..' in source.parts:
            raise ValueError('delivery source must be absolute without traversal')
        name=item['name']
        if Path(name).name!=name or name in ('','.','..') or name.casefold()=='receipt.json':
            raise ValueError('delivery name must be a non-reserved basename')
        target=destination/name
        if target.exists():raise ValueError('duplicate delivery filename')
        with tempfile.TemporaryDirectory(dir=destination) as temp:
            staging=Path(temp)/name
            try:
                await environment.download_file(str(source),staging)
                if not staging.is_file() or staging.is_symlink():
                    raise ValueError('delivery is not a regular file')
                body=staging.read_bytes()
                actual=hashlib.sha256(body).hexdigest()
                if actual!=item['sha256']:
                    raise ValueError('delivery sha256 mismatch')
                staging.rename(target)
                row={'path':str(source),'name':name,'status':'received','bytes':len(body),'sha256':actual}
            except Exception as exc:
                row={'path':str(source),'name':name,'status':'unavailable','error':type(exc).__name__+': '+str(exc)}
        rows.append(row)
    receipt={'status':'received' if rows and all(r['status']=='received' for r in rows) else 'verification_unavailable','files':rows}
    (destination/'receipt.json').write_text(json.dumps(receipt,indent=2))
    return receipt

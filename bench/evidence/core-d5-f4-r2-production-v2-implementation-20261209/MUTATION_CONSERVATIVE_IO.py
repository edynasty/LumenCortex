"""Benign sensitivity check: conservative unavailability for a positively owned deletion.
Does not touch original source on disk, registration, grant policy or any authorizer.
"""
from pathlib import Path
import os, tempfile, subprocess, json, sys, hashlib
root=Path.cwd(); ev=Path(__file__).resolve().parent
commit='63c00f9082c25bed6be6b89ee276db4253410185'; assert subprocess.check_output(['git','rev-parse','HEAD'],text=True).strip()==commit
name='internal/safefs/catalog_lock_unix.go'; src=root/name
original=subprocess.check_output(['git','show',commit+':'+name]); assert src.read_bytes()==original
before=b'if e = unix.Unlinkat(int(d.Fd()), name, 0); e != nil {'
after=b'if e = unix.EBUSY; e != nil { // conservative injected storage unavailability, no unlink'
assert original.count(before)==1
new=original.replace(before,after)
print('Original SHA256',hashlib.sha256(original).hexdigest(),'mutant SHA256',hashlib.sha256(new).hexdigest(),flush=True)
with tempfile.TemporaryDirectory(dir=ev) as tm:
 p=Path(tm); altered=p/'nondestructive.go'; altered.write_bytes(new)
 overlay=p/'overlay.json'; overlay.write_text(json.dumps({'Replace':{str(src):str(altered)}}))
 cmd=['go','test','-overlay',str(overlay),'-count=1','-run','^TestD5RootRetirementRestart$','-v','./internal/mcp']
 result=subprocess.run(cmd,env=os.environ|{'GOPROXY':'off','GOSUMDB':'off'},stdout=subprocess.PIPE,stderr=subprocess.STDOUT,text=True)
 print(result.stdout,end=''); print('mutant raw exit:',result.returncode)
 assert result.returncode==1 and '--- FAIL: TestD5RootRetirementRestart ' in result.stdout
 assert 'fresh local process, no configured-server input' in result.stdout and 'resource busy' in result.stdout.lower()
 assert '[build failed]' not in result.stdout.lower()
assert src.read_bytes()==original
print('BEHAVIORALLY_KILLED: conservative retained-data mutation compiled; real new-process recovery check failed after permission restoration, unmodified exact-SHA control passed; no original source edited.')

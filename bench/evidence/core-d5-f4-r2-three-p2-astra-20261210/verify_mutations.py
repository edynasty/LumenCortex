#!/usr/bin/env python3
"""Strictly non-permissive variants. No authorization guard is removed. Mutated inputs live in temporary Go overlays only."""
from pathlib import Path
import hashlib,json,os,subprocess,sys,tempfile,time
D=Path(__file__).resolve().parent;W=Path.cwd();hashb=lambda b:hashlib.sha256(b).hexdigest()
cases={
 'M4':('internal/safefs/catalog_retry.go','e := attempt()\n\t\tif !errors.Is(e, ErrCatalogContention)', 'e := attempt()\n\t\tif errors.Is(e, ErrCatalogContention) { return e }\n\t\tif !errors.Is(e, ErrCatalogContention)','runtime','TestEngRem04RefreshContendedRoot/transient','historical immediate backpressure (no retry); safe, stricter availability only'),
 'P2T':('config/catalog_trust_transaction.go','return doc == q.prevDoc || (present && doc == q.targetDoc)','return present && doc == q.targetDoc','config','TestThreeP2TrustPendingObservation/started-previous-indeterminate','over-quarantine the legitimate unresolved previous state; not a guard bypass'),
 'P2S':('internal/mcp/catalog_scope_transaction.go','return doc == q.prev || (present && doc == q.target)','return present && doc == q.target','internal/mcp','TestThreeP2ScopePendingObservation/unknown-previous-indeterminate','over-quarantine possible-outcome previous; never authorizes more'),
 'P2D':('config/catalog_trust_transaction.go','return errors.Join(errTrustUnknown, e)','return errTrustUnknown','config','TestThreeP2TrustPendingWriteStorageFault','hide the storage diagnostic while retaining the real safety fence'),
 'P2O':('config/catalog_trust_transaction.go','return unseenActive < len(o.missing)','return false','config','TestThreeP2SettledMembership','refuse all unreconstructable sets including healthy read-only reconciliation'),
 'P2E':('config/catalog_trust_transaction.go','if !maps.Equal(old.missing, next.missing) {\n\t\t\treturn ErrTrustMembershipUnresolved','if !maps.Equal(old.missing, next.missing) {\n\t\t\treturn errTrustUnknown','config','TestThreeP2UnresolvedSave/new-unavailable','substitute generic refusal; target still never written')
}
label=sys.argv[1];p,old,new,pkg,test,why=cases[label];original=(W/p).read_bytes();assert original.decode().count(old)==1
mutant=original.decode().replace(old,new).encode();rec=D/'logs'/('33-'+label+'.json');assert not rec.exists()
mc=subprocess.check_output(['go','env','GOMODCACHE'],text=True).strip();cache=subprocess.check_output(['go','env','GOCACHE'],text=True).strip()
with tempfile.TemporaryDirectory(prefix='lc-static-restriction-') as d:
 tmp=Path(d);f=tmp/'mutated.go';f.write_bytes(mutant);ov=tmp/'overlay.json';ov.write_text(json.dumps({'Replace':{str(W/p):str(f)}}))
 env={k:os.environ[k] for k in ('PATH','TMPDIR','SDKROOT','LANG','LC_ALL') if k in os.environ}
 env.update(HOME=d,XDG_STATE_HOME=d+'/.state',XDG_CONFIG_HOME=d+'/.config',GOPROXY='off',GOSUMDB='off',GOTOOLCHAIN='local',GOENV='off',GOWORK='off',GOFLAGS='-buildvcs=false',GOMODCACHE=mc,GOCACHE=cache,CI='1')
 want='/'.join('^'+n+'$' for n in test.split('/'));start=time.monotonic()
 cp=subprocess.run(['go','test','-count=1','-json','-timeout=150s','-overlay',str(ov),'-run',want,'./'+pkg],env=env,capture_output=True)
 raw=cp.stdout+cp.stderr;seconds=round(time.monotonic()-start,3)
private=W.parent/('.'+W.name+'-private-raw');private.mkdir(mode=0o700,exist_ok=True);(private/('33-'+label+'.jsonl')).open('xb').write(raw)
events=[];pack=[];buildfail=False
for line in raw.splitlines():
 try:j=json.loads(line)
 except ValueError:continue
 a=j.get('Action')
 if j.get('Test')==test and a in ('run','pass','fail','skip'):events.append(a)
 if not j.get('Test') and a in ('fail','pass'):pack.append(a)
 if a=='build-fail' or 'test timed out' in j.get('Output',''):buildfail=True
killed=cp.returncode==1 and events==['run','fail'] and pack==['fail'] and not buildfail
data={'label':label,'actualSourceCommit':subprocess.check_output(['git','rev-parse','HEAD'],text=True).strip(),'mutatedFile':p,'priorSHA256':hashb(original),'mutantSHA256':hashb(mutant),'mutatedSourceNeverInstalled':True,'meaning':why,'package':pkg,'test':test,'exitCode':cp.returncode,'events':events,'packageFinal':pack,'buildOrTimeout':buildfail,'behavioralKill':killed,'elapsedSeconds':seconds,'rawSHA256':hashb(raw)}
rec.open('xb').write((json.dumps(data,indent=2)+'\n').encode())
print(label,events,'kill',killed,'exit',cp.returncode)
if not killed:print(raw.decode(errors='replace')[-1000:])
sys.exit(0 if killed else 1)

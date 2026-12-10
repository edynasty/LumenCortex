#!/usr/bin/env python3
"""Allowlisted local gates. Retain raw outputs privately; public records expose test identity/outcome, not fixture content."""
import datetime,hashlib,json,os,pathlib,subprocess,sys,tempfile,time
D=pathlib.Path(__file__).resolve().parent; W=pathlib.Path.cwd(); mirrorSafe=lambda p:hashlib.sha256(p.read_bytes()).hexdigest()
id,group,mode=sys.argv[1:];assert id.isalnum() and mode in ('normal','race')
G={
 'config-focused':('config','^TestThreeP2'), 'mcp-focused':('internal/mcp','^TestThreeP2'), 'daemon-focused':('internal/daemon','^TestThreeP2'),
 'engine':('runtime','^TestThreeP2HealthyManagedEngine$'), 'config-full':('config',None),'mcp-full':('internal/mcp',None),'safefs-full':('internal/safefs',None),
 'daemon-controls':('internal/daemon','^(TestThreeP2MembershipRPC|TestEngRem02MembershipRefusalIsDurableAndDistinct|TestEngRem06AliasPostCommitAttribution|TestD5F4CleanupAttributionMatrix|TestC7_ConfigTrustCredentialsMCPAndMultiEnginePlugins|TestP2Final03SettlementTruthRecoveryRevocationAndGlobalMatrix|TestOpusO05RequiredCapabilitiesAndCrossProcessRevocation)$'),
 'engine-controls':('runtime','^(TestD5Engine22AdmissionEmptyAndRemovalRestart|TestEngRem03FreshEmptyHistoricalImage|TestEngRem04RefreshContendedRoot|TestEngRem07AuxiliaryWorkspaceIsolation)$'),
 'cli':('cmd/lcx-go','^TestD5CatalogMaintenanceReadOnly$')
}
package,pattern=G[group];gopath=subprocess.check_output(['go','env','GOMODCACHE'],text=True).strip();cache=subprocess.check_output(['go','env','GOCACHE'],text=True).strip()
priv=W.parent/('.'+W.name+'-private-raw');priv.mkdir(mode=0o700,exist_ok=True);p=priv/(id+'.jsonl');ds=D/'logs'; ds.mkdir(exist_ok=True)
dest=ds/(id+'.json');ev=ds/(id+'.events.jsonl');assert not p.exists() and not dest.exists() and not ev.exists()
def git(*a):return subprocess.check_output(['git',*a],text=True).strip()
start=datetime.datetime.now(datetime.timezone.utc).isoformat();beg=time.monotonic()
with tempfile.TemporaryDirectory(prefix='lc-p2-gate-') as home:
 env={k:os.environ[k] for k in ('PATH','TMPDIR','LANG','LC_ALL','SDKROOT') if k in os.environ}
 env.update(HOME=home,XDG_CONFIG_HOME=home+'/.config',XDG_STATE_HOME=home+'/.local/state',XDG_CACHE_HOME=home+'/.cache',GOPROXY='off',GOSUMDB='off',GOTOOLCHAIN='local',GOWORK='off',GOENV='off',GOCACHE=cache,GOMODCACHE=gopath,GOFLAGS='-buildvcs=false',CI='1',GIT_AUTHOR_NAME='Local test',GIT_COMMITTER_NAME='Local test',GIT_AUTHOR_EMAIL='test@invalid.example',GIT_COMMITTER_EMAIL='test@invalid.example')
 cmd=['go','test','-count=1','-json','-timeout=6m']
 if mode=='race':cmd+=['-race']
 if group=='engine':
  overlay=pathlib.Path(home)/'overlay.json';overlay.write_text(json.dumps({'Replace':{str(W/'runtime'/'catalog_three_p2_local_overlay_test.go'):str(D/'ENGINE_LIFECYCLE.go.txt')}}));cmd+=['-overlay',str(overlay)]
 if pattern:cmd+=['-run',pattern]
 cmd+=['./'+package];src=git('rev-parse','HEAD');tree=git('rev-parse','HEAD^{tree}')
 changes=git('status','--porcelain=v1','--','config','internal/mcp','internal/daemon','runtime','internal/safefs')
 with p.open('xb') as f:r=subprocess.run(cmd,env=env,stdout=f,stderr=subprocess.STDOUT)
 elapsed=round(time.monotonic()-beg,3)
states={};pk={};failinfo=[];events=[]
for line in p.read_bytes().splitlines():
 try:j=json.loads(line)
 except ValueError:continue
 a=j.get('Action');n=j.get('Test')
 if a in ('run','pass','fail','skip','build-fail'):
  events.append({k:j[k] for k in ('Package','Test','Action','Elapsed') if k in j})
  if n:states.setdefault(n,[]).append(a)
  elif a in ('pass','fail','skip','build-fail'):pk[j.get('Package','')]=a
 if a=='output' and ('.go:' in j.get('Output','') or 'panic:' in j.get('Output','')):failinfo.append(j.get('Output','').strip())
ev.open('xb').write(b''.join((json.dumps(v,separators=(',',':'))+'\n').encode() for v in events))
w={'id':id,'group':group,'mode':mode,'goVersion':subprocess.check_output(['go','version'],text=True).strip(),'startedUTC':start,'seconds':elapsed,'branch':git('branch','--show-current'),'checkedOutCommit':src,'checkedOutTree':tree,'testedSourcePathsClean':not changes,'precommitIteration':bool(changes),'package':package,'runExpression':pattern,'overlay':'ENGINE_LIFECYCLE.go.txt' if group=='engine' else None,'goExitCode':r.returncode,'packages':pk,'allNames':states,'rawOutputSHA256':mirrorSafe(p),'publicEventStreamSHA256':mirrorSafe(ev),'goCount':1}
dest.open('xb').write((json.dumps(w,indent=2)+'\n').encode())
if r.returncode or not states:print('diagnostics',failinfo[-11:],p.read_text(errors='replace')[-850:])
print(id,group,mode,'exit',r.returncode,'distinct',len(states),'skipped',[n for n,a in states.items() if 'skip'in a],'failed',[n for n,a in states.items() if 'fail'in a]);sys.exit(r.returncode if r.returncode else (0 if states else 1))

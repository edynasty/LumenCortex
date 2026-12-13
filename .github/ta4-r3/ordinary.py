"""One bounded supplement. This file belongs to a separate transport, not to the tested commit."""
import collections,datetime,hashlib,json,os,platform,re,shutil,subprocess,sys,tempfile,time,traceback
from pathlib import Path as P

C2="f46065fa0d1b84a02976ece021445994704045e7"
TREE="1800390131ab96f0d4a22cced8c5c547fe167d3d"
C1="1cd44291acb9d66ff15bdbe2fe481cb87e0cc6f9"
TREE1="5883463c4fd562b4f1367e6c3a0843daba75e41f"
WORKFLOW=".github/workflows/go-runtime.yml"
PRODUCER=".github/ta4-r3/ordinary.py"
BRANCH="qualification/core-v9-ta4-r3-ordinary-20261213"
REPO="edynasty/LumenCortex"
RID="1336806354"
SCOPE="6685473bd7c12cb59651dda87024f494ba447d38af0405530c9660687aa774d8"
GRAPHS={"darwin":{"Normal":"51d4da5e07a6660bd3fa75f27571d84015774362649d8f37c98604fc45afef23","Race":"8b8321e770989da260143520d39c2c0dd48aeb094eaf4ca39be8f52fc3fbf597"},"linux":{"Normal":"2a9f84ce9221d09d274b56631bf599beb9aaddd4b73f0780bc69b20ba1194302","Race":"f0149e96f638162a6a8252f2fa26280b82f9fe37ca31be3c7819ed39bbdbee11"},"windows":{"Normal":"e4220007f14c79efe5da23a43b5b4ac64c47203f5fb789b494b5b4df55aa51fe"}}
ARCH={"darwin":"arm64","linux":"amd64","windows":"amd64"}
FIXED={"config/omproles.go":"c083c05a1ff5441f7df2b55aeab04ca2fa980bce","evalruntime/debug_target_unix.go":"c21b75362b8d6bddc59fe2d39b501f28ec8a7727","go.mod":"cbbde0e822843244d967a0b78fbfae3310f3b660","go.sum":"ca25db48cd5f5d7b86bc12e3ace5de8565920ac3","host/embedded.go":"57dfddf79cd22f76a6b54d6fa873b82fdbbc7378","host/harness_test.go":"93696e11e5d49e85375300d67947f852fbd9e8d8","hostclient/ipc.go":"46d2b73077b8594da2299b0ba69d8a9a131f661c","hostclient/reconciler.go":"94f957db1fe7348bb503f5a3e01513b1beb1e50c","internal/agent/envelope.go":"f06e80c75f73c5418351bb41e9db78def1525c27","internal/agent/loop.go":"54e40f07f4cb0b324157fa59a452a9fa7ec72a3d","internal/agent/policy.go":"b81b0c95237f56d41520fb0ce8ac7fe57e1aa8a9","internal/agent/send.go":"50781a0af54c6f5c430ff5ea923cfd479ee137c3","internal/session/launch_contract.go":"62926d85ec2c8e91f40f03553beb57ede90e3602","internal/session/txcount_test.go":"c74bbad7bed6f0418a6e4a8560e202c8249d5786","runtime/delivery_settlement_test.go":"d28fc1263ae21761232a0cb51ee66198d401dce2","runtime/engine.go":"c602883380b6dbcf97558c59fba77454229c1dee","runtime/runlock_test.go":"f29e807460fda46c11ebf05c64e0115289a1903e","runtime/testutil_test.go":"d5ddc360321e5b40a259b01d0535ddd70723045a"}
CHILDREN={}
SPEC=[
  [
    "config",
    "TestR3NativeAgentDirectories",
    "config/r3_paths_windows_test.go",
    "b0469859a4480781a3b1a1d8a56ed323315d3a27e1b54833844d44a7e54e2dd4",
    0
  ],
  [
    "host",
    "TestR3GateReceiptAndExplicitStart",
    "host/r3_business_test.go",
    "420219a20aa15f6d9b7b27596120dcf9652bf9d4275d300fc9beca83cce9ecd6",
    0
  ],
  [
    "host",
    "TestR3IntentInvalidMeasurements",
    "host/r3_business_test.go",
    "420219a20aa15f6d9b7b27596120dcf9652bf9d4275d300fc9beca83cce9ecd6",
    0
  ],
  [
    "host",
    "TestR3IntentMeasuredLimits",
    "host/r3_business_test.go",
    "420219a20aa15f6d9b7b27596120dcf9652bf9d4275d300fc9beca83cce9ecd6",
    0
  ],
  [
    "hostclient",
    "TestR3CurrentWaiterLeaves",
    "hostclient/r3_consumer_test.go",
    "017a9fbd1321e7dc9db254aa7a845c8d0687d885abeb84e31d0ada19fecbb25c",
    0
  ],
  [
    "hostclient",
    "TestR3TypedFutureRetry",
    "hostclient/r3_consumer_test.go",
    "017a9fbd1321e7dc9db254aa7a845c8d0687d885abeb84e31d0ada19fecbb25c",
    0
  ],
  [
    "internal/agent",
    "TestR3CompactRequestMatchesEnvelope",
    "internal/agent/r3_observations_test.go",
    "987caf6ec9af02cd5e526940039693e03da644f16fca0d4283605f0011a3912d",
    0
  ],
  [
    "internal/agent",
    "TestR3FullRequestMatchesEnvelope",
    "internal/agent/r3_observations_test.go",
    "987caf6ec9af02cd5e526940039693e03da644f16fca0d4283605f0011a3912d",
    0
  ],
  [
    "internal/agent",
    "TestR3MismatchedPairedNoteKeepsState",
    "internal/agent/r3_observations_test.go",
    "987caf6ec9af02cd5e526940039693e03da644f16fca0d4283605f0011a3912d",
    0
  ],
  [
    "internal/agent",
    "TestR3SQLiteStoredCandidateRecordReplay",
    "internal/agent/r3_envelope_test.go",
    "64a98731fdc9f38ab4eb9176a4a18f1bf0289dfd291c1bc69bf2cf945b608049",
    0
  ],
  [
    "internal/agent",
    "TestR3StoredReferenceLineage",
    "internal/agent/r3_envelope_test.go",
    "64a98731fdc9f38ab4eb9176a4a18f1bf0289dfd291c1bc69bf2cf945b608049",
    0
  ],
  [
    "internal/agent",
    "TestR3TurnEndPreservesOpenObligations",
    "internal/agent/r3_observations_test.go",
    "987caf6ec9af02cd5e526940039693e03da644f16fca0d4283605f0011a3912d",
    0
  ],
  [
    "internal/session",
    "TestR3CompletedReviewSurvivesOrdinaryCommandEviction",
    "internal/session/r3_state_acquisition_test.go",
    "bd1c7fc8ef6dfb9203ff912f92008bfcf1d8e1d6cec1c47ae4a12e1bd127dcf7",
    0
  ],
  [
    "internal/session",
    "TestR3ContinuedChildNoticesKeepGeneration",
    "internal/session/r3_state_acquisition_test.go",
    "bd1c7fc8ef6dfb9203ff912f92008bfcf1d8e1d6cec1c47ae4a12e1bd127dcf7",
    0
  ],
  [
    "runtime",
    "TestR3ChildReservationSurvivesReopen",
    "runtime/r3_state_engines_test.go",
    "256c4995121200f2b830a0d4946a4208499b26b621c94a5dda6d89b5f83b1383",
    0
  ]
]

def need(cond,label):
    if not cond: raise RuntimeError(label)
def digest(data):return hashlib.sha256(data).hexdigest()
def sha(p):return digest(p.read_bytes())
def stable(v):return json.dumps(v,sort_keys=True,separators=(',',':')).encode()
def save(path,value):
    with path.open('xb') as f:f.write(json.dumps(value,indent=2,sort_keys=True).encode()+b'\n')
def now():return datetime.datetime.now(datetime.timezone.utc).isoformat()
def git(root,*args):
    return subprocess.check_output(['git','--no-optional-locks',*args],cwd=root,text=True,timeout=60).strip()
def blob(path):
    b=path.read_bytes()
    return hashlib.sha1(b'blob '+str(len(b)).encode()+bytes([0])+b).hexdigest()

def selection(target):
    need(target in GRAPHS,'native target')
    y=[r for r in SPEC if target=='windows' or r[0]!='config']
    need(len(y)==len({(r[0],r[1]) for r in y})==(15 if target=='windows' else 14),'exact inventory size')
    groups=collections.defaultdict(list)
    for pkg,name,path,source,count in y:
        need(bool(re.fullmatch('Test[A-Za-z0-9_]+',name)) and P(path).parent.as_posix()==pkg,'literal parent')
        groups[pkg].append(name)
    result=[]
    for pkg in sorted(groups):
        for m in GRAPHS[target]:
            names=sorted(groups[pkg])
            selector='^('+'|'.join(names)+')$'
            need(len(names)<=150 and len(selector.encode())<=8192,'selector limits')
            result.append((m,pkg,names,['test','-json','-count=1','-timeout=6m']+(['-race'] if m=='Race' else [])+['-run',selector,'./'+pkg]))
    need(len(result)==(6 if target=='windows' else 10),'batch count')
    return y,result

def parse_graph(raw):
    d=json.JSONDecoder(); s=raw.decode('utf-8').strip(); out={}
    while s:
        obj,end=d.raw_decode(s); s=s[end:].lstrip()
        need(not (obj.get("Error") or obj.get("DepsErrors") or obj.get("Incomplete")),"incomplete metadata")
        if obj.get('Standard') or obj.get('ImportPath','').endswith('.test'):continue
        k=obj['ImportPath'];n=k.split(' [',1)[0]
        m=obj.get('Module',{})
        if not (m.get('Main') or m.get('Version')):raise ValueError('module not version-bound: '+k)
        need(not m.get("Replace"),"module override")
        # Standard library is pinned by target version; synthetic test main never counted as a user source.
        v=dict(module=m['Path'],version=m.get('Version','C2'),go=sorted(obj.get('GoFiles',[])),cgo=sorted(obj.get('CgoFiles',[])),embed=sorted(obj.get('EmbedFiles',[])),asm=sorted(obj.get('SFiles',[])),c=sorted(obj.get('CFiles',[])),native_headers=sorted(obj.get('HFiles',[])),imports=sorted(a for a in obj.get('Imports',[]) if a!='C'))
        if k.startswith('github.com/edynasty/LumenCortex/'):
            # Capture all test and XTest files of the chosen entry packages as well.
            v['tests']=sorted(obj.get('TestGoFiles',[])+obj.get('XTestGoFiles',[]))
        need(k not in out,"duplicate package metadata")
        out[k]=v
    return dict(sorted(out.items()))


def execute():
    need(not sys.flags.optimize and len(sys.argv)==1 and sys.flags.isolated,'isolated standard Python, no arguments')
    env=os.environ
    lane=env['TA_TARGET']
    ws=P(env['GITHUB_WORKSPACE']).resolve(); src=ws/'candidate'; ref=ws/'transport'; out=ws/'evidence'
    need(P(__file__).resolve()==ref/PRODUCER and out.is_dir(),'checked-out layout')
    meta=json.loads((out/'binding.json').read_text())
    need(meta['target']==lane and str(meta['run_id'])==env['GITHUB_RUN_ID'] and meta['job_id']>0 and meta['attempt']==1,'metadata')
    revision=env['GITHUB_SHA']
    need(env['GITHUB_REPOSITORY_ID']==RID and env['GITHUB_REPOSITORY']==REPO and env['GITHUB_EVENT_NAME']=='workflow_dispatch','repo/event')
    need(env['GITHUB_REF']=='refs/heads/'+BRANCH and env['GITHUB_RUN_ATTEMPT']=='1','transport branch and single attempt')
    need(env['GITHUB_WORKFLOW_REF']==REPO+'/'+WORKFLOW+'@refs/heads/'+BRANCH and env['GITHUB_WORKFLOW_SHA']==revision==meta['head_sha'],'workflow and run')
    need(meta['dispatch_identity']==env['TA_DISPATCH_IDENTITY']==C2+':'+revision and revision!=C2,'exact approved transport and subject')
    arch=ARCH[lane]
    need(env['RUNNER_ARCH']==('ARM64' if lane=='darwin' else 'X64') and env['RUNNER_ENVIRONMENT']=='github-hosted','native hosted runner')
    need(platform.system().lower()==lane and platform.machine().lower() in (('arm64','aarch64') if lane=='darwin' else ('amd64','x86_64')) and env.get('ImageVersion'),'native host')
    need(git(ref,'rev-list','--parents','-n','1','HEAD').split()==[revision,C2],'transport single parent')
    need(set(git(ref,'diff','--no-renames','--name-only',C2,revision).splitlines())==({WORKFLOW,PRODUCER}|{'.github/ta4-r3/fixtures/'+row[2] for row in SPEC}),'only reviewed transport files')
    need(not git(ref,'status','--porcelain','--untracked-files=all'),'transport clean')
    for file in (WORKFLOW,PRODUCER):
        need(blob(ref/file)==git(ref,'rev-parse','HEAD:'+file),'transport exact file bytes')
    def identity():
        actual=git(src,'rev-parse','HEAD','HEAD^{tree}','HEAD^','HEAD~1^{tree}').splitlines()
        need(actual==[C2,TREE,C1,TREE1],'C2 and C1 identities')
        need(git(src,'rev-list','--parents','-n','1','HEAD').split()==[C2,C1],'C2 parent')
        need(git(src,'diff','--no-renames','--name-only',C1,C2)==WORKFLOW,'C2 single file')
        need(not git(src,'status','--porcelain','--untracked-files=all'),'candidate clean')
        need(git(src,'rev-parse','HEAD:'+WORKFLOW)==blob(src/WORKFLOW)=='e8aeef07030a65ab3cc3f99a7453c12073f86308','v9 exact workflow')
        return dict(utc=now(),clean=True,head_tree_parent_tree=actual,candidate_workflow_sha256=sha(src/WORKFLOW),transport_sha=revision,transport_workflow_sha256=sha(ref/WORKFLOW),transport_script_sha256=sha(ref/PRODUCER))
    save(out/'before.json',identity())
    allowed,batches=selection(lane)
    def verify_inputs():
        paths={}
        for pkg,name,file,h,k in SPEC:
            path='.github/ta4-r3/fixtures/'+file
            fixture=ref/path; virtual=src/file
            need(fixture.is_file() and not fixture.is_symlink() and fixture.resolve().is_relative_to(ref.resolve()),'external fixture path')
            need(virtual.parent.is_dir() and not virtual.exists() and not virtual.is_symlink() and virtual.resolve().is_relative_to(src.resolve()),'addition only')
            need(git(ref,'rev-parse','HEAD:'+path)==blob(fixture) and sha(fixture)==h,'exact approved fixture')
            if lane=='windows' or pkg!='config':
                paths[str(virtual.resolve())]=str(fixture.resolve())
        need(len(paths)==(7 if lane=='windows' else 6),'overlay size')
        return paths
    baseline=verify_inputs()
    for file,expected in FIXED.items():
        need(git(src,'rev-parse','HEAD:'+file)==blob(src/file)==expected,'frozen C2 setup')
    save(out/'inventory.json',dict(scope_sha256=SCOPE,tuple=lane+'/'+arch,setup_blobs=FIXED,children=CHILDREN,modes=list(GRAPHS[lane]),approved=allowed,ordinary_only=True,projection_counted_once=True,L2='NOT_RUN/HOLD',complete_local='NOT_RUN/HOLD',full_windows_race='NOT_RUN/HOLD'))
    go=shutil.which('go');need(go,'Go unavailable')
    with tempfile.TemporaryDirectory(prefix='ta4-',dir=env['RUNNER_TEMP']) as temp:
        t=P(temp).resolve(strict=True)
        overlay=t/'overlay.json'
        save(overlay,{'Replace':baseline})
        sealed=sha(overlay)
        save(out/'overlay.json',dict(replace=baseline,sha256=sealed))
        def guard_overlay():
            need(sha(overlay)==sealed and verify_inputs()==baseline,'external fixture drift')
        # Keep the toolchain's standard path only; do not pass Actions, API or user variables to tests.
        e={k:env[k] for k in ['PATH','SYSTEMROOT','WINDIR','COMSPEC','PATHEXT','SYSTEMDRIVE','PROGRAMFILES','PROGRAMFILES(X86)','PROGRAMW6432','NUMBER_OF_PROCESSORS','PROCESSOR_ARCHITECTURE'] if k in env}
        e.update(HOME=temp,USERPROFILE=temp,TEMP=temp,TMP=temp,TMPDIR=temp,GOENV='off',GOAUTH='off',GOTOOLCHAIN='local',GOWORK='off',GOFLAGS='-mod=readonly',CGO_ENABLED='1',GOMAXPROCS='4',TZ='UTC',GOPROXY='https://proxy.golang.org',GOVCS='*:off')
        for k in ['APPDATA','LOCALAPPDATA','XDG_CONFIG_HOME','XDG_STATE_HOME','XDG_CACHE_HOME','XDG_DATA_HOME','GOMODCACHE','GOCACHE','GOPATH']:
            z=t/k;z.mkdir();e[k]=str(z)
        e['GOARM64' if lane=='darwin' else 'GOAMD64']='v8.0' if lane=='darwin' else 'v1'
        need('LCX_TEST_HOME' not in e and not any(k.startswith(('LCX_','GIT_','GH_','GITHUB_','ACTIONS_','RUNNER_')) for k in e),'unexpected inherited variables')
        need(t.is_absolute() and not t.is_relative_to(ws) and not ws.is_relative_to(t) and not any((d/'.git').exists() for d in [t,*t.parents]),'temporary roots outside repositories')
        # Test inputs are independent of developer Git configuration and repository data.
        e.update(GIT_CONFIG_NOSYSTEM='1',GIT_CONFIG_GLOBAL=os.devnull,GIT_TERMINAL_PROMPT='0',GIT_CEILING_DIRECTORIES=str(t))
        search=[]
        for token in e['PATH'].split(os.pathsep):
            item=P(token)
            if not token or not item.is_absolute() or not item.is_dir():
                continue
            resolved=item.resolve(strict=True)
            if not resolved.is_relative_to(ws) and not resolved.is_relative_to(t):
                search.append(token)
        need(search,'hosted tool path unavailable')
        e['PATH']=os.pathsep.join(search)
        need(shutil.which('go',path=e['PATH'])==go,'native Go resolution changed')
        native_git=shutil.which('git',path=e['PATH'])
        need(native_git and P(native_git).is_absolute() and not P(native_git).resolve().is_relative_to(ws),'native Git unavailable')
        need(P(go).is_absolute() and not P(go).resolve().is_relative_to(ws),'native Go unavailable')
        def run(label,argv,*,test=False):
            d=out/label;d.mkdir()
            if lane=='windows':need(len(subprocess.list2cmdline(argv).encode('utf-16-le'))//2+1<30000,'Windows native argv bounds')
            child=e.copy()
            if test:
                # Each package/mode process gets a new, disjoint profile; only the job's
                # verified Go modules and toolchain caches are reused between batches.
                home=t/label
                home.mkdir(mode=0o700)
                need(home.parent==t and not home.is_symlink(),'fresh private test root')
                tmp=home/'tmp';tmp.mkdir(mode=0o700)
                child.update(HOME=str(home),USERPROFILE=str(home),TMP=str(tmp),TEMP=str(tmp),TMPDIR=str(tmp))
                for key in ('APPDATA','LOCALAPPDATA','XDG_CONFIG_HOME','XDG_STATE_HOME','XDG_CACHE_HOME','XDG_DATA_HOME'):
                    leaf=home/key;leaf.mkdir(mode=0o700)
                    child[key]=str(leaf)
                save(d/'profile.json',dict(isolated_profile=label,private_temporary_storage=True,clean_git_config=True))
            save(d/'argv.json',argv)
            save(d/'before.json',identity())
            start=now();tick=time.monotonic()
            stdout=d/('raw.jsonl' if test else 'stdout');stderr=d/'stderr'
            timed=False;rc=None
            with stdout.open('xb') as f,stderr.open('xb') as err:
                try: rc=subprocess.run(argv,stdout=f,stderr=err,cwd=src,env=child,stdin=subprocess.DEVNULL,timeout=480).returncode
                except subprocess.TimeoutExpired:timed=True
                finally:
                    f.flush();err.flush()
                    save(d/'exit.json',dict(code=rc,start=start,end=now(),timeout=timed,seconds=time.monotonic()-tick,stdout_sha256=sha(stdout),stderr_sha256=sha(stderr)))
            save(d/'after.json',identity())
            need(rc==0 and not timed,'failed process: '+label)
            return stdout.read_bytes()
        v=json.loads(run('go-env',[go,'env','-json','GOVERSION','GOOS','GOARCH','GOHOSTOS','GOHOSTARCH','CGO_ENABLED','CC','GOARM64' if lane=='darwin' else 'GOAMD64','GOTOOLCHAIN','GOFLAGS','GOWORK','GOEXPERIMENT']))
        need(v['GOVERSION']=='go1.27.4' and v['GOOS']==v['GOHOSTOS']==lane and v['GOARCH']==v['GOHOSTARCH']==arch and v['CGO_ENABLED']=='1' and (v['GOARM64']=='v8.0' if lane=='darwin' else v['GOAMD64']=='v1') and v['GOEXPERIMENT']=='','native pinned GO env')
        need(v['GOTOOLCHAIN']=='local' and v['GOWORK']=='off' and v['GOFLAGS']=='-mod=readonly','no build overrides')
        need(v['CC'] in ('gcc','clang') and shutil.which(v['CC'],path=e['PATH']),'native compiler')
        cc=run('cc-version',[v['CC'],'--version']).decode(errors='replace').splitlines()[0]
        target_cc=run('cc-target',[v['CC'],'-dumpmachine']).decode().strip().lower()
        if lane=='darwin':
            need(target_cc.startswith(('arm64-','aarch64-')) and 'darwin' in target_cc,'native Apple compiler')
        else:
            need('x86_64' in target_cc and ('linux' in target_cc if lane=='linux' else 'mingw' in target_cc or 'windows' in target_cc),'native CC target')
        run('git-version',[native_git,'--version'])
        run('module-download',[go,'mod','download'])
        e.update(GOPROXY='off',GOSUMDB='off')
        run('module-check',[go,'mod','verify'])
        save(out/'platform.json',dict(utc=now(),image=env['ImageVersion'],image_os=env.get('ImageOS'),platform=platform.platform(),kernel=platform.release(),machine=platform.machine(),go=v,cc=cc,cc_target=target_cc,private_temporary_storage=True,offline_modules_for_tests=True))
        for mode,expected in GRAPHS[lane].items():
            guard_overlay()
            args=[go,'list','-overlay='+str(overlay),'-deps','-test','-json']+(['-race'] if mode=='Race' else [])+sorted({'./'+r[0] for r in allowed})
            graph=parse_graph(run('graph-'+mode,args))
            actual=digest(stable(graph));save(out/('entry-'+mode+'.json'),dict(expected=expected,observed=actual,graph=graph))
            need(expected==actual,'different target source/dependency graph')
        seen={};summaries=[]
        for idx,(mode,pkg,names,args) in enumerate(batches):
            label=mode+'-%03d'%idx;d=out/label
            guard_overlay()
            raw=run(label,[go,'test','-overlay='+str(overlay)]+args[1:],test=True);err=(d/'stderr').read_bytes()
            guard_overlay()
            need(not err and b'DATA RACE' not in raw,'stderr or Race detector')
            starts=collections.Counter();passes=collections.Counter();finish=0;package_starts=0
            for line in raw.splitlines():
                ev=json.loads(line);n=ev.get('Test','');a=ev['Action']
                need(a not in ('skip','fail','build-fail') and ev.get('Package')=='github.com/edynasty/LumenCortex/'+pkg,'event discrepancy')
                if n:
                    need(n.split('/')[0] in names,'unexpected parent')
                    if a=='run':starts[n]+=1
                    if a=='pass':passes[n]+=1
                elif a=='pass':finish+=1
                elif a=='start':package_starts+=1
            need(package_starts==finish==1 and starts==passes and all(c==1 for c in passes.values()),'non-unique terminals')
            need(set(n for n in passes if '/' not in n)==set(names),'missing parent')
            for p,n,f,h,k in allowed:
                if p==pkg:
                    actual=sorted(x.split('/',1)[1] for x in passes if x.startswith(n+'/'))
                    need(actual==CHILDREN.get(n,[]) and len(actual)==k,'unexpected or missing descendant')
            if mode=='Race':need(seen[pkg]==set(passes),'mode discrepancy')
            else:seen[pkg]=set(passes)
            record=dict(mode=mode,package=pkg,group=label,parents=len(names),children=len(passes)-len(names),events=len(raw.splitlines()),terminals=sorted(passes))
            save(d/'summary.json',record);summaries.append(record)
        save(out/'after.json',identity())
        save(out/'result.json',dict(scope='selected ordinary only; independent receipt audit required',batches=summaries,tuple=lane+'/'+arch,totals=sum(r['parents'] for r in summaries)))
if __name__=='__main__':
    execute()

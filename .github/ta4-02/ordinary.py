"""One bounded supplement. This file belongs to a separate transport, not to the tested commit."""
import collections,datetime,hashlib,json,os,platform,re,shutil,subprocess,sys,tempfile,time,traceback
from pathlib import Path as P

C2="f46065fa0d1b84a02976ece021445994704045e7"
TREE="1800390131ab96f0d4a22cced8c5c547fe167d3d"
C1="1cd44291acb9d66ff15bdbe2fe481cb87e0cc6f9"
TREE1="5883463c4fd562b4f1367e6c3a0843daba75e41f"
WORKFLOW=".github/workflows/go-runtime.yml"
PRODUCER=".github/ta4-02/ordinary.py"
BRANCH="qualification/core-v9-ta4-hpg01-ordinary-20261213"
REPO="edynasty/LumenCortex"
RID="1336806354"
SCOPE="f6f787f4fb1e016aa6dad8aa5ae3e4b6cd9334c5a0b7c955e2de73996ca5ef1e"
GRAPHS={"darwin":{"Normal":"8d354adb9333b637e592a1ae37dd134df853d4e20dac07f528a8d0287fcbed15","Race":"a771b4304e01f88106024e3c389e0aa77261992910cd684f863571f3c3f0c2ba"},"linux":{"Normal":"9beb4dd1d97faa199b17e81b91833933b8c70e17bd3158943a02e7c1f0bc523b","Race":"f910af522de3bd5fab5d97ff662d536edce6cfa78e4308eaa4181beb49d5487f"},"windows":{"Normal":"8a2966094fb54e4dbf777525e22cf71114a92960f9eafaf10ee0678c214f286c"}}
ARCH={"darwin":"arm64","linux":"amd64","windows":"amd64"}
FIXED={"evalruntime/debug_target_unix.go":"c21b75362b8d6bddc59fe2d39b501f28ec8a7727","host/embedded.go":"57dfddf79cd22f76a6b54d6fa873b82fdbbc7378","host/harness_test.go":"93696e11e5d49e85375300d67947f852fbd9e8d8","host/v1client_fixture_test.go":"9b64e49afbfc48304ff79fa016d88d6e33252735","hostapi/schema/host-api-v1.json":"f489ce7c93b625e8cd843478bc5ef8ecbc11f2e9","hostclient/client.go":"040c9c57beb86afa3e0ba4894b7facefab68f017","internal/session/txcount_test.go":"c74bbad7bed6f0418a6e4a8560e202c8249d5786","runtime/engine.go":"c602883380b6dbcf97558c59fba77454229c1dee","runtime/testutil_test.go":"d5ddc360321e5b40a259b01d0535ddd70723045a"}
CHILDREN={"TestCandidateProjectionReceiptDescribesEachSentMode":["compact","no_request_id","private_echo_never_reaches_the_record","receipt"],"TestInterruptedOpenAfterMigrationStillBinds":["adopted_older_database","new_database"],"TestReceiptsMatchNotesAndFailClosed":["imported_transcript","interrupted_receipt","latest_typed_receipt","missing_receipt","mixed_note_and_error","note_removal","old_receipt","registered_error_does_not_shadow_success","resume_boundary","reverse_spoofed_result_name","runtime_notice_breaks_otherwise_valid_proof","spoofed_result_name","truncated_receipt","turn_boundary","unknown_receipt_field","user-authored_note"],"TestSyncAndAsyncShareAdmissionBeforeDurableWrites":["async_owner","sync_owner"]}
SPEC=[
  [
    "host",
    "TestFrozenV1ClientRunsAgainstCore",
    "host/v1client_test.go",
    "9ee6ec7826748f4f19349b546171daafde10b7b7",
    0
  ],
  [
    "internal/agent",
    "TestCandidateProjectionReceiptDescribesEachSentMode",
    "internal/agent/prompt_projection_test.go",
    "0b4e25ff2578edb0fe117e2e149fffddd48cc3d7",
    4
  ],
  [
    "internal/agent",
    "TestLoopFailoverTraceAcrossStepsAndHealth",
    "internal/agent/loop_test.go",
    "68514bb33990edddd143a628e4074e11cff204c0",
    0
  ],
  [
    "internal/agent",
    "TestLoopWorkflowAndWindowedTranscript",
    "internal/agent/loop_test.go",
    "68514bb33990edddd143a628e4074e11cff204c0",
    0
  ],
  [
    "internal/agent",
    "TestNoteToolsKeepNotesInTaskState",
    "internal/agent/notes_test.go",
    "b992d7bb9ad964d412baf3a09f110efe641ec7ba",
    0
  ],
  [
    "internal/agent",
    "TestReceiptsMatchNotesAndFailClosed",
    "internal/agent/receipt_notes_test.go",
    "bd3a044674585622f4d10bd78a9b6ae4c844819e",
    16
  ],
  [
    "internal/agent",
    "TestSideEffectToolsInvalidateInRunEpisodes",
    "internal/agent/loop_test.go",
    "68514bb33990edddd143a628e4074e11cff204c0",
    0
  ],
  [
    "internal/agent",
    "TestWorkUnitChecksAreDecidedByTheEvaluator",
    "internal/agent/loop_test.go",
    "68514bb33990edddd143a628e4074e11cff204c0",
    0
  ],
  [
    "internal/session",
    "TestInterruptedOpenAfterMigrationStillBinds",
    "internal/session/binding_test.go",
    "1311ac5e6096f7cdff14839cf2b910d07703d55d",
    2
  ],
  [
    "internal/session",
    "TestRunEpochFencesTerminalAndUsageWrites",
    "internal/session/run_epoch_test.go",
    "7999b8dd63e5c319b8e3b5e7d0e851a8493f3a03",
    0
  ],
  [
    "internal/session",
    "TestSR03InspectorSI17RetentionAndOriginalOutcome",
    "internal/session/child_inspector_test.go",
    "8c2cd655d0ee7a7dd7d3f6e11ccf9c9e34a9f032",
    0
  ],
  [
    "runtime",
    "TestHostRecoverySharesSiblingCapacityAcrossEngines",
    "runtime/run_admission_test.go",
    "5e1a925e1c6bfeec87c119469cbba2917ed97bd5",
    0
  ],
  [
    "runtime",
    "TestHubShutdownWaitsForHandoffRollback",
    "runtime/hub_handoff_shutdown_test.go",
    "bef0d5edf6c07ac1ca3388df1f2c87b458fbfa5d",
    0
  ],
  [
    "runtime",
    "TestRunSupervisorAppliesConfiguredMaxAgentsAtEveryStart",
    "runtime/supervisor_test.go",
    "bd918eb692d0d4cea8fd9e11b2e72415117aa86e",
    0
  ],
  [
    "runtime",
    "TestSpawnRelationFailurePublishesNoPartialChild",
    "runtime/lifecycle_child_creation_test.go",
    "539569fe29db9104aa3882027bb7ba950e82144b",
    0
  ],
  [
    "runtime",
    "TestSubagentControllerEnforcesConfiguredChildLimit",
    "runtime/subagents_test.go",
    "431f1be8504846f282c4f360607a4bc60ffb1d29",
    0
  ],
  [
    "runtime",
    "TestSyncAndAsyncShareAdmissionBeforeDurableWrites",
    "runtime/run_admission_test.go",
    "5e1a925e1c6bfeec87c119469cbba2917ed97bd5",
    2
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
    y=SPEC
    need(len(y)==len({(r[0],r[1]) for r in y})==17,'exact inventory size')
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
    need(len(result)==(4 if target=='windows' else 8),'batch count')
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
    need(set(git(ref,'diff','--no-renames','--name-only',C2,revision).splitlines())=={WORKFLOW,PRODUCER},'only reviewed transport files')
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
    for pkg,name,file,h,k in allowed:
        need(git(src,'rev-parse','HEAD:'+file)==blob(src/file)==h,'exact approved file')
    for file,expected in FIXED.items():
        need(git(src,'rev-parse','HEAD:'+file)==blob(src/file)==expected,'frozen client and setup')
    need(git(src,'rev-parse','HEAD:hostapi/testdata/v1')=='7f05665e15cd2de1dd237c719b0b0dd1d18457a2','v1 wire tree')
    save(out/'inventory.json',dict(scope_sha256=SCOPE,tuple=lane+'/'+arch,setup_blobs=FIXED,children=CHILDREN,modes=list(GRAPHS[lane]),approved=allowed,ordinary_only=True,projection_counted_once=True,L2='NOT_RUN/HOLD',complete_local='NOT_RUN/HOLD',full_windows_race='NOT_RUN/HOLD'))
    go=shutil.which('go');need(go,'Go unavailable')
    with tempfile.TemporaryDirectory(prefix='ta4-',dir=env['RUNNER_TEMP']) as temp:
        t=P(temp).resolve(strict=True)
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
            args=[go,'list','-deps','-test','-json']+(['-race'] if mode=='Race' else [])+sorted({'./'+r[0] for r in allowed})
            graph=parse_graph(run('graph-'+mode,args))
            actual=digest(stable(graph));save(out/('entry-'+mode+'.json'),dict(expected=expected,observed=actual,graph=graph))
            need(expected==actual,'different target source/dependency graph')
        seen={};summaries=[]
        for idx,(mode,pkg,names,args) in enumerate(batches):
            label=mode+'-%03d'%idx;d=out/label
            raw=run(label,[go]+args,test=True);err=(d/'stderr').read_bytes()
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

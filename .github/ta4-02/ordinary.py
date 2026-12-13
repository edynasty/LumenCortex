"""One bounded supplement. This file belongs to a separate transport, not to the tested commit."""
import collections,datetime,hashlib,json,os,platform,re,shutil,subprocess,sys,tempfile,time,traceback
from pathlib import Path as P

C2="f46065fa0d1b84a02976ece021445994704045e7"
TREE="1800390131ab96f0d4a22cced8c5c547fe167d3d"
C1="1cd44291acb9d66ff15bdbe2fe481cb87e0cc6f9"
TREE1="5883463c4fd562b4f1367e6c3a0843daba75e41f"
WORKFLOW=".github/workflows/go-runtime.yml"
PRODUCER=".github/ta4-02/ordinary.py"
BRANCH="qualification/core-v9-ta4-02-ordinary-transport-20261213"
REPO="edynasty/LumenCortex"
RID="1336806354"
SCOPE="6f4d44f68ff7142fef1007f2b0d8ba11eaa961d05a043a4bce50bb6415b639b9"
GRAPHS={"linux":{"Normal":"c38bbe622bab62c4b4d1824824edaea9b1922bcfd66a1cfa7496698be56f1737","Race":"48a7e7f52f9ca7fd339eb2384a898ec3dceedba101c605b423dda102939244f5"},"windows":{"Normal":"ec3b37f72f36316ce2df545f41f64ca65d01a14dfd79d35f11f8a7c34bb1f4a2"}}
# (package, exact parent, file, C2 git blob, expected descendant count). The one
# non-Windows source has a separate L3 projection of the same ordinary events.
SPEC=[
  [
    "internal/agent",
    "TestPlanAutoEffortWithNoListedLevelUnderTheCeilingSendsNoReasoning",
    "internal/agent/effort_plan_test.go",
    "5eac5f75282dcc108aef79be4d90e34c533bbc7a",
    4
  ],
  [
    "internal/agent",
    "TestStage2CacheBudgetEstimatesIncompleteUsageAndFencesUnpricedTariff",
    "internal/agent/cache_accounting_test.go",
    "54e609c67a4c4c2e009d33e483474c7984d261df",
    0
  ],
  [
    "internal/agent",
    "TestStage2ReportedTotalDoesNotAddSplitTokenEstimates",
    "internal/agent/cache_accounting_test.go",
    "54e609c67a4c4c2e009d33e483474c7984d261df",
    0
  ],
  [
    "internal/editing",
    "TestR301CreateWithoutNoReplacePublishIsRefusedClearly",
    "internal/editing/remediation_r3_01_unix_test.go",
    "d3ad7138da176d72810fe61ae2abf692e61e6784",
    3
  ],
  [
    "internal/migrate",
    "TestCanonicalSequenceRejectsHistoricalCognitionBeforeMutation",
    "internal/migrate/branch_schema_test.go",
    "2638f0b016e43b54fc4a2489862bd3168bc56c68",
    24
  ],
  [
    "internal/migrate",
    "TestCognitionMigrationRoundTrip",
    "internal/migrate/cognition_test.go",
    "1d7a7163ce87ddfd547b7ca3d11c00c1ad0ff40f",
    0
  ],
  [
    "internal/migrate",
    "TestCognitiveGraphDowngradeRefusesKnowledgeAndPrivacyLoss",
    "internal/migrate/cognitive_graph_test.go",
    "d18c1f156b0bdca7fc245fcbd679724c27a6e5c8",
    2
  ],
  [
    "internal/migrate",
    "TestExperienceTraceTruncationMigrationAndDowngrade",
    "internal/migrate/experience_trace_truncation_test.go",
    "dc911bf8f5e90d0b3143ee146269c1f202ae7b3e",
    2
  ],
  [
    "internal/migrate",
    "TestHostReceiptsMigration30To31AndDowngradeGuard",
    "internal/migrate/host_receipts_migration_test.go",
    "ceedf9b74e1c63c3e597151fbaffaa7b7ea4786d",
    3
  ],
  [
    "internal/migrate",
    "TestMigrationAndVersionAreAtomic",
    "internal/migrate/migrate_test.go",
    "83e0f9e68fee44ebb8996a7d18d71970832552d4",
    0
  ],
  [
    "internal/migrate",
    "TestRequestEffortUpgradePreservesHistoryAndGuardedDowngrade",
    "internal/migrate/request_effort_migration_test.go",
    "8f856ce5725f6c3e766b6233e5f7df2ef63ebf6a",
    0
  ],
  [
    "internal/migrate",
    "TestRetryContractUpgradePreservesHistoryAndGuardedDowngrade",
    "internal/migrate/retry_contract_migration_test.go",
    "a98d810e96b4d12e3bff79f853155047797a86e9",
    0
  ],
  [
    "internal/migrate",
    "TestRunEpochMigrationRoundTripAndFailure",
    "internal/migrate/run_epoch_migration_test.go",
    "193e864bb9be22daad2c6d39f2e35f3f192c2b7e",
    0
  ],
  [
    "internal/migrate",
    "TestTaskNoticeMigrationPreservesHostEditsAndRefusesLoss",
    "internal/migrate/task_notice_migration_test.go",
    "ad35d4cf0d6db1b5bd4077e7448c30aa2e3027c4",
    0
  ],
  [
    "internal/session",
    "TestCheckpointRetentionIsBounded",
    "internal/session/relations_test.go",
    "550409f906e97591cde21654893a5f9b29cc866c",
    0
  ],
  [
    "internal/session",
    "TestPrefixPredecessorIsOrderedDurableAndSessionScoped",
    "internal/session/prefix_shape_test.go",
    "cd1676b63770e5c82cf3b293b0b3f73a2f861311",
    0
  ],
  [
    "internal/session",
    "TestReconcileSettlesProvenanceIdempotently",
    "internal/session/provenance_test.go",
    "d81856a174eca8c439c3a16dbb5a8a39c440a41b",
    0
  ],
  [
    "internal/session",
    "TestTaskNoticeTerminalRollbackReopenAndLostACK",
    "internal/session/task_notices_test.go",
    "2e6e2e6bb24b9ff5f545e5c26df20070bee6d617",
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
    y=[row for row in SPEC if target=='linux' or row[0]!='internal/editing']
    need(len(y)==len({(r[0],r[1]) for r in y})=={'linux':18,'windows':17}[target],'exact inventory size')
    groups=collections.defaultdict(list)
    for pkg,name,path,source,count in y:
        need(bool(re.fullmatch('Test[A-Za-z0-9_]+',name)) and P(path).parent.as_posix()==pkg,'literal parent')
        groups[pkg].append(name)
    result=[]
    for m in GRAPHS[target]:
        for pkg in sorted(groups):
            names=sorted(groups[pkg])
            selector='^('+'|'.join(names)+')$'
            need(len(names)<=150 and len(selector.encode())<=8192,'selector limits')
            result.append((m,pkg,names,['test','-json','-count=1','-timeout=6m']+(['-race'] if m=='Race' else [])+['-run',selector,'./'+pkg]))
    need(len(result)==(8 if target=='linux' else 3),'batch count')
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
    need(env['RUNNER_ARCH']=='X64' and env['RUNNER_ENVIRONMENT']=='github-hosted','native hosted runner')
    need(platform.system().lower()==lane and platform.machine().lower() in ('amd64','x86_64') and env.get('ImageVersion'),'native host')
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
    save(out/'inventory.json',dict(scope_sha256=SCOPE,tuple=lane+'/amd64',modes=list(GRAPHS[lane]),approved=allowed,ordinary_only=True,projection_counted_once=True,L2='NOT_RUN/HOLD',complete_local='NOT_RUN/HOLD',full_windows_race='NOT_RUN/HOLD'))
    go=shutil.which('go');need(go,'Go unavailable')
    with tempfile.TemporaryDirectory(prefix='ta4-',dir=env['RUNNER_TEMP']) as temp:
        t=P(temp)
        # Keep the toolchain's standard path only; do not pass Actions, API or user variables to tests.
        e={k:env[k] for k in ['PATH','SYSTEMROOT','WINDIR','COMSPEC','PATHEXT','SYSTEMDRIVE','PROGRAMFILES','PROGRAMFILES(X86)','PROGRAMW6432','NUMBER_OF_PROCESSORS','PROCESSOR_ARCHITECTURE'] if k in env}
        e.update(HOME=temp,USERPROFILE=temp,TEMP=temp,TMP=temp,TMPDIR=temp,GOENV='off',GOAUTH='off',GOTOOLCHAIN='local',GOWORK='off',GOFLAGS='-mod=readonly',CGO_ENABLED='1',GOAMD64='v1',GOMAXPROCS='4',TZ='UTC',GOPROXY='https://proxy.golang.org',GOVCS='*:off')
        for k in ['APPDATA','LOCALAPPDATA','XDG_CONFIG_HOME','XDG_STATE_HOME','XDG_CACHE_HOME','XDG_DATA_HOME','GOMODCACHE','GOCACHE','GOPATH']:
            z=t/k;z.mkdir();e[k]=str(z)
        def run(label,argv,*,test=False):
            d=out/label;d.mkdir()
            if lane=='windows':need(len(subprocess.list2cmdline(argv).encode('utf-16-le'))//2+1<30000,'Windows native argv bounds')
            save(d/'argv.json',argv)
            save(d/'before.json',identity())
            start=now();tick=time.monotonic()
            stdout=d/('raw.jsonl' if test else 'stdout');stderr=d/'stderr'
            timed=False;rc=None
            with stdout.open('xb') as f,stderr.open('xb') as err:
                try: rc=subprocess.run(argv,stdout=f,stderr=err,cwd=src,env=e,stdin=subprocess.DEVNULL,timeout=480).returncode
                except subprocess.TimeoutExpired:timed=True
                finally:
                    f.flush();err.flush()
                    save(d/'exit.json',dict(code=rc,start=start,end=now(),timeout=timed,seconds=time.monotonic()-tick,stdout_sha256=sha(stdout),stderr_sha256=sha(stderr)))
            save(d/'after.json',identity())
            need(rc==0 and not timed,'failed process: '+label)
            return stdout.read_bytes()
        v=json.loads(run('go-env',[go,'env','-json','GOVERSION','GOOS','GOARCH','GOHOSTOS','GOHOSTARCH','CGO_ENABLED','CC','GOAMD64','GOTOOLCHAIN','GOFLAGS','GOWORK','GOEXPERIMENT']))
        need(v['GOVERSION']=='go1.27.4' and v['GOOS']==v['GOHOSTOS']==lane and v['GOARCH']==v['GOHOSTARCH']=='amd64' and v['CGO_ENABLED']=='1' and v['GOAMD64']=='v1' and v['GOEXPERIMENT']=='','native pinned GO env')
        need(v['GOTOOLCHAIN']=='local' and v['GOWORK']=='off' and v['GOFLAGS']=='-mod=readonly','no build overrides')
        need(v['CC'] in ('gcc','clang') and shutil.which(v['CC'],path=e['PATH']),'native compiler')
        cc=run('cc-version',[v['CC'],'--version']).decode(errors='replace').splitlines()[0]
        target_cc=run('cc-target',[v['CC'],'-dumpmachine']).decode().strip().lower()
        need('x86_64' in target_cc and ('linux' in target_cc if lane=='linux' else 'mingw' in target_cc or 'windows' in target_cc),'native CC target')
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
            starts=collections.Counter();passes=collections.Counter();finish=0
            for line in raw.splitlines():
                ev=json.loads(line);n=ev.get('Test','');a=ev['Action']
                need(a not in ('skip','fail','build-fail') and ev.get('Package')=='github.com/edynasty/LumenCortex/'+pkg,'event discrepancy')
                if n:
                    need(n.split('/')[0] in names,'unexpected parent')
                    if a=='run':starts[n]+=1
                    if a=='pass':passes[n]+=1
                elif a=='pass':finish+=1
            need(finish==1 and starts==passes and all(c==1 for c in passes.values()),'non-unique terminals')
            need(set(n for n in passes if '/' not in n)==set(names),'missing parent')
            for p,n,f,h,k in allowed:
                if p==pkg:need(sum(x.startswith(n+'/') for x in passes)==k,'descendant discrepancy')
            if mode=='Race':need(seen[pkg]==set(passes),'mode discrepancy')
            else:seen[pkg]=set(passes)
            record=dict(mode=mode,package=pkg,group=label,parents=len(names),children=len(passes)-len(names),events=len(raw.splitlines()),terminals=sorted(passes))
            save(d/'summary.json',record);summaries.append(record)
        save(out/'after.json',identity())
        save(out/'result.json',dict(scope='selected ordinary only; independent receipt audit required',batches=summaries,tuple=lane+'/amd64',totals=sum(r['parents'] for r in summaries)))
if __name__=='__main__':
    execute()

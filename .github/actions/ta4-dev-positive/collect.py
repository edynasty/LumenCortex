"""TA4-06-DEV exact positive originals for a separately authorized native run."""
import argparse
import datetime
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import shutil
import signal
import stat
import subprocess
import time
from urllib.parse import urlencode

C1 = "1cd44291acb9d66ff15bdbe2fe481cb87e0cc6f9"
C1_TREE = "5883463c4fd562b4f1367e6c3a0843daba75e41f"
C2 = "f46065fa0d1b84a02976ece021445994704045e7"
C2_TREE = "1800390131ab96f0d4a22cced8c5c547fe167d3d"
INERT_T = "b1ee6cdcb76440e0a94edfd55512d0ff817a2d23"
REPO = "edynasty/LumenCortex"
MODULE = "github.com/edynasty/LumenCortex"
REPO_ID = "1336806354"
ACTOR_ID = 48871050
WORKFLOW = 363094615
REF = "qualification/core-v9-ta4-dev-positive-exec-r3-20261215"
WF_PATH = ".github/workflows/go-runtime.yml"
ACTION = ".github/actions/ta4-dev-positive/action.yml"
SELF = ".github/actions/ta4-dev-positive/collect.py"
FIXBASE = ".github/verification/ta4-dev-positive/"
FIXTURES = {
    "hb11": ("HB11-workspace-live-reopen.fixture", "internal/daemon/workspace_live_reopen_test.go",
             "c8ece6d22cf1ca1892dc5972a412a5010a515c2d23d74b9ec3d6b10f0008bb2d",
             "./internal/daemon", "TestWorkspaceLiveReopenContinuity"),
    "hb02b": ("HB02-B-legacy-waiting-receipt.fixture", "host/legacy_waiting_receipt_test.go",
              "e32c713a8687f38c240426011236cc8ddff183c1482996d0377b748d020702c0",
              "./host", "TestEmbeddedLegacyWaitingReceiptAfterSuccessor"),
    "w01": ("W01-owned-directory.fixture", "config/owned_directory_windows_amd64_test.go",
            "23b359a60874b92840be5cd1fbf8c14db51fa63ce73d98e95d77437461d425d0",
            "./config", "TestOwnedDirectoryConfig"),
}
MARKERS = {
    "hb11": (r"before: single local active Run", r"reopen: distinct attachment",
             r"after: single local active Run", r"continuity: unchanged active Run and epoch"),
    "hb02b": (r"offer=1\.0 negotiated=1\.1 transport=embedded binding=verified",
              r"run\.stopped session_match=true run_match=true epoch=[1-9][0-9]*",
              r"predecessor epoch=[1-9][0-9]* waiting_gate idle provider_calls=0",
              r"run\.stopped session_match=true run_match=true epoch=[1-9][0-9]*",
              r"command=first epoch=[1-9][0-9]* waiting_gate idle provider_calls=0",
              r"run\.stopped session_match=true run_match=true epoch=[1-9][0-9]*",
              r"command=next epoch=[1-9][0-9]* waiting_gate idle provider_calls=0",
              r"historical=first original_run_match=true epoch=[1-9][0-9]* phase=settled outcome=absent settlementKind=waiting_for_approval provider_calls=0"),
    "w01": (r"identity first=SampleProject second=sampleproject distinct=true same_object=true",
            r"observation name=SampleProject same_object=true documents_match=true trusted=true",
            r"observation name=sampleproject same_object=true documents_match=true trusted=true",
            r"result same_decision=true both_affirmative=true"),
}
HOSTED = {
    "linux-normal": ("Linux", "linux", "amd64", "ubuntu-26.04", False, ("hb11", "hb02b")),
    "linux-race": ("Linux", "linux", "amd64", "ubuntu-26.04", True, ("hb11", "hb02b")),
    "windows-normal": ("Windows", "windows", "amd64", "windows-2022", False, ("w01", "hb02b")),
}
LOCAL = {
    "darwin-normal": ("Darwin", "darwin", "arm64", None, False, ("hb11", "hb02b")),
    "darwin-race": ("Darwin", "darwin", "arm64", None, True, ("hb11", "hb02b")),
}
CARRIER_PATHS = sorted([WF_PATH, ACTION, SELF] + [FIXBASE + x[0] for x in FIXTURES.values()])
TARGETS = sorted(x[1] for x in FIXTURES.values())
HOST_KEYS = ("PATH", "SYSTEMROOT", "SystemRoot", "SystemDrive", "COMSPEC", "ComSpec",
             "PATHEXT", "WINDIR", "ProgramFiles", "ProgramFiles(x86)", "ProgramData")
PUBLIC_BLOCKLIST = re.compile(
    rb"Sentinel_[A-Za-z0-9_-]+|/Users/[^/\s]+/|/home/[^/\s]+/(?:\.ssh|\.config|IdeaProjects)"
    rb"|-----BEGIN [A-Z ]*PRIVATE KEY-----|gh[pousr]_[A-Za-z0-9]{24,}|github_pat_[A-Za-z0-9_]{24,}"
)
PRIVATE_MODE = 0o700
env = os.environ
base = {k: env[k] for k in HOST_KEYS if k in env}
base.update(LC_ALL="C", TZ="UTC", GIT_TERMINAL_PROMPT="0", GIT_CONFIG_NOSYSTEM="1",
            GIT_CONFIG_GLOBAL=os.devnull, GIT_OPTIONAL_LOCKS="0", GIT_CONFIG_COUNT="1",
            GIT_CONFIG_KEY_0="core.autocrlf", GIT_CONFIG_VALUE_0="false")

class Stop(Exception):
    """Fixed, public-safe message only; never include the event, secret, or user paths."""

def need(ok, reason):
    if not ok:
        raise Stop(reason)

def utc():
    return datetime.datetime.now(datetime.timezone.utc).isoformat()

def dump(path, value):
    with path.open("x", encoding="utf-8", newline="\n") as f:
        json.dump(value, f, sort_keys=True, indent=2)
        f.write("\n")

def load_json(path, cap=65536):
    with path.open("rb") as f:
        data = f.read(cap + 1)
    need(len(data) <= cap, "metadata exceeds size limit")
    return json.loads(data)

def digest(data):
    return hashlib.sha256(data).hexdigest()

def git(path, *args):
    r = subprocess.run(["git","-C",str(path),*args], env=base, stdout=subprocess.PIPE,
                       stderr=subprocess.PIPE, timeout=15)
    need(r.returncode == 0, "Git read-only identity check failed")
    return r.stdout

def txt(path, *args):
    return git(path,*args).decode("utf-8").strip()

def source(path, overlaid):
    facts = {"candidate_and_parents":txt(path,"rev-list","--parents","-n1","HEAD"),
             "c2_tree":txt(path,"rev-parse","HEAD^{tree}"),
             "c1_tree":txt(path,"rev-parse",C1+"^{tree}"),
             "status":txt(path,"status","--porcelain=v1","--untracked-files=all")}
    need(facts["candidate_and_parents"] == C2+" "+C1 and facts["c2_tree"] == C2_TREE
         and facts["c1_tree"] == C1_TREE, "candidate ancestry/tree mismatch")
    need(all(line.startswith("H ") for line in txt(path,"ls-files","-v").splitlines()),
         "sparse or assume-unchanged candidate paths are not eligible")
    expected = "\n".join("?? "+p for p in TARGETS) if overlaid else ""
    need(facts["status"] == expected, "C2 checkout does not contain exactly the intended overlay state")
    facts["overlay_sha256"] = {}
    for _, rel, sha, _, _ in FIXTURES.values():
        file = path/rel
        need(not txt(path,"ls-tree","HEAD","--",rel), "overlay target already in frozen C2")
        if overlaid:
            need(file.is_file() and file.resolve() == file and not file.is_symlink(),
                 "overlay file is missing or not a plain descendant")
            written = digest(file.read_bytes())
            need(written == sha, "overlay SHA drift")
            facts["overlay_sha256"][rel] = written
        else:
            need(not file.exists() and not file.is_symlink(), "overlay target collides with existing file")
    return facts

def carrier(path, sha, expected_tree=None):
    need(re.fullmatch(r"[a-f0-9]{40}",sha) and
         txt(path,"rev-list","--parents","-n1",sha) == sha+" "+C2, "carrier sole C2 parent mismatch")
    tree=txt(path,"rev-parse",sha+"^{tree}")
    need(expected_tree is None or tree == expected_tree, "carrier tree differs from local authorization")
    diff=txt(path,"diff","--name-only",C2,sha).splitlines()
    need(diff == CARRIER_PATHS, "carrier changed a path outside the three overlays and collection files")
    need(Path(__file__).resolve().read_bytes() == git(path,"show",sha+":"+SELF),
         "collector not the committed reviewed bytes")
    return {"commit":sha,"tree":tree,"sole_parent":C2,"inert_reference":INERT_T,
            "paths":{name:digest(git(path,"show",sha+":"+name)) for name in CARRIER_PATHS}}

def install(path, repo, sha, out):
    dump(out/"candidate-pre.json",source(path,False))
    for name, rel, wanted, _, _ in FIXTURES.values():
        original = git(repo,"show",sha+":"+FIXBASE+name)
        target = path/rel
        need(digest(original) == wanted and target.parent.resolve() == target.parent,
             "fixture source hash or destination containment mismatch")
        with target.open("xb") as f:
            f.write(original)
    dump(out/"candidate-exact-overlay.json",source(path,True))

def api(endpoint):
    r=subprocess.run(["gh","api","--method","GET",f"repos/{REPO}/actions/{endpoint}"],
                     env={**base,"GH_TOKEN":env["GH_TOKEN"]}, stdout=subprocess.PIPE,
                     stderr=subprocess.PIPE, timeout=20)
    need(r.returncode==0,"read-only GitHub metadata request failed")
    return json.loads(r.stdout)

def api_binding(meta,out):
    rid=meta["run_id"]
    qs=urlencode({"event":"workflow_dispatch","branch":REF,"per_page":10})
    response=api(f"workflows/{WORKFLOW}/runs?{qs}")
    need(response["total_count"]==len(response["workflow_runs"])==1,"not the sole manual dispatch on this ref")
    r=response["workflow_runs"][0]
    need(r["id"]==rid and r["workflow_id"]==WORKFLOW and r["run_attempt"]==1 and
         r["event"]=="workflow_dispatch" and r["head_sha"]==meta["transport_sha"] and
         r["head_branch"]==REF and all(r[key]["id"]==ACTOR_ID and r[key]["login"]=="edynasty"
                                      for key in ("actor","triggering_actor")), "numeric workflow/actor mismatch")
    dump(out/"run-api.json",{k:r[k] for k in ("id","workflow_id","run_attempt","event",
                                             "head_sha","head_branch","status","created_at","html_url")})
    for _ in range(5):
        jobs=api(f"runs/{rid}/attempts/1/jobs?per_page=12")["jobs"]
        match=[j for j in jobs if j["name"]=="ta4-dev-"+meta["mode"]]
        need(len(match)<=1,"duplicate jobs for the same fixed mode")
        if match and match[0].get("runner_name"):
            j=match[0]
            break
        time.sleep(2)  # Compare metadata only; never replay a dispatch or test.
    else:
        raise Stop("numeric current job unavailable")
    need(j["run_id"]==rid and j["run_attempt"]==1 and j["head_sha"]==meta["transport_sha"]
         and j["runner_name"]==env["RUNNER_NAME"] and meta["runner_label"] in j["labels"],
         "native job/runner identity mismatch")
    dump(out/"job-api.json",{k:j[k] for k in ("id","name","run_id","run_attempt","head_sha",
                                             "runner_name","runner_id","labels","started_at","html_url")})

def mac_owned_process(command, where, use_env, so, se, timeout, rec):
    """Bound a direct Mac child session; no signalled target comes from metadata."""
    signals = (signal.SIGINT, signal.SIGTERM, signal.SIGHUP)
    interrupted = []
    old = {sig: signal.getsignal(sig) for sig in signals}
    proc = None
    result = None
    cleanup_started = False

    def remember(signum, _frame):
        interrupted.append(signum)

    def stop_group(reason):
        nonlocal cleanup_started
        cleanup_started = True
        rec["process_stop_reason"] = reason
        # The leader PID is owned by this Popen, has not been reaped and cannot
        # be reused for a process group selected by any outside actor.
        try:
            os.killpg(proc.pid, signal.SIGKILL)
            rec["owned_process_group_kill"] = "sent"
        except ProcessLookupError:
            rec["owned_process_group_kill"] = "group_already_gone"
        try:
            rec["owned_process_leader_reaped_exit"] = proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            rec["owned_process_leader_reap"] = "not_confirmed"

    for sig in signals:
        signal.signal(sig, remember)
    try:
        proc = subprocess.Popen(command, cwd=where, env=use_env, stdout=so, stderr=se,
                                start_new_session=True)
        deadline = time.monotonic() + timeout
        while True:
            remain = deadline - time.monotonic()
            if interrupted or remain <= 0:
                stop_group("collector_interrupted" if interrupted else "bounded_timeout")
                break
            try:
                result = proc.wait(timeout=min(0.25, remain))
                break
            except subprocess.TimeoutExpired:
                pass  # Status wait within a fixed deadline; no child replay.
    finally:
        if proc is not None and proc.returncode is None and not cleanup_started:
            stop_group("collector_unexpected_exit")
        for sig in signals:
            signal.signal(sig, old[sig])
    if result is not None and (interrupted or time.monotonic() >= deadline):
        # Only the now-reaped leader is known to have exited. Never signal its old
        # PID, but do not treat interruption at completion as a successful test.
        rec["process_stop_reason"] = (
            "collector_interrupted_after_reap" if interrupted else "bounded_timeout_after_reap"
        )
        rec["owned_process_leader_reaped_exit"] = result
        return None
    return result


def capture(where, out, name, command, use_env, timeout):
    command=[str(v) for v in command]
    rec={"argv":command,"cwd":str(where),"started_at":utc(),"exit_code":None,"timeout_seconds":timeout}
    dump(out/(name+".invocation.json"),rec)
    try:
        with (out/("raw.jsonl" if name=="test" else name+".stdout")).open("xb") as so, \
                (out/(name+".stderr")).open("xb") as se:
            if platform.system() == "Darwin":
                rec["exit_code"]=mac_owned_process(command,where,use_env,so,se,timeout,rec)
            else:
                rec["exit_code"]=subprocess.run(command,cwd=where,env=use_env,stdout=so,
                                                 stderr=se,timeout=timeout,check=False).returncode
    except (OSError,subprocess.TimeoutExpired) as exc:
        rec["exception_type"]=type(exc).__name__
    finally:
        rec["ended_at"]=utc()
        dump(out/(name+".exit.json"),rec)
    return rec

def ok_capture(where,out,name,command,use_env,timeout):
    rec=capture(where,out,name,command,use_env,timeout)
    need(rec["exit_code"]==0,"toolchain or dependency preflight failed: "+name)

def process_env(state, mode, modcache):
    for n in ("home","tmp","build","mod","cfg","data","cache"):
        (state/n).mkdir(mode=PRIVATE_MODE, parents=True, exist_ok=False)
    p={**base,"HOME":str(state/"home"),"USERPROFILE":str(state/"home"),
       "TEMP":str(state/"tmp"),"TMP":str(state/"tmp"),"TMPDIR":str(state/"tmp"),
       "XDG_CONFIG_HOME":str(state/"cfg"),"XDG_DATA_HOME":str(state/"data"),
       "XDG_CACHE_HOME":str(state/"cache"),"GOCACHE":str(state/"build"),
       "GOMODCACHE":str(modcache or state/"mod"),"GOENV":"off","GOTOOLCHAIN":"local",
       "CGO_ENABLED":"1","GOWORK":"off","GOAUTH":"off","GOVCS":"*:off",
       "GOTELEMETRY":"off","GOFLAGS":"-mod=readonly","GOPROXY":"off","GOSUMDB":"off"}
    return p

def prepare_mode(where,out,state,slot,hosted,go_path,modcache):
    host,goos,arch,_,race,_=slot
    machine=platform.machine().lower()
    need(platform.system()==host and machine in ({"x86_64","amd64"} if arch=="amd64" else {"arm64","aarch64"}),
         "not the specified native OS/architecture")
    p=process_env(state,"Race" if race else "Normal",modcache)
    go=shutil.which("go",path=p["PATH"]) if hosted else str(go_path)
    cc=shutil.which("gcc",path=p["PATH"]) if hosted else "/usr/bin/clang"
    need(go and cc and Path(go).is_file() and Path(cc).is_file(),"pinned Go/compiler unavailable")
    p["CC"]=cc
    ok_capture(where,out,"go-env",[go,"env","-json","GOVERSION","GOOS","GOARCH","GOHOSTOS",
                                  "GOHOSTARCH","CGO_ENABLED","GOTOOLCHAIN","CC"],p,15)
    g=load_json(out/"go-env.stdout")
    need(g["GOVERSION"]=="go1.27.4" and g["GOOS"]==g["GOHOSTOS"]==goos and
         g["GOARCH"]==g["GOHOSTARCH"]==arch and g["CGO_ENABLED"]=="1" and
         g["GOTOOLCHAIN"]=="local" and g["CC"]==cc,"native Go 1.27.4/CGO/compiler tuple mismatch")
    ok_capture(where,out,"cc",[cc,"--version"],p,15)
    ok_capture(where,out,"cc-target",[cc,"-dumpmachine"],p,15)
    triple=(out/"cc-target.stdout").read_text(encoding="ascii").strip().lower()
    need((triple.startswith("x86_64-") and ("mingw" in triple if goos=="windows" else "linux" in triple))
         if hosted else (triple.startswith(("arm64-","aarch64-")) and "darwin" in triple),
         "compiler target not the required native tuple")
    if hosted:
        ok_capture(where,out,"mod-download",[go,"mod","download"],
                   {**p,"GOPROXY":"https://proxy.golang.org","GOSUMDB":"sum.golang.org"},120)
    ok_capture(where,out,"mod-verify",[go,"mod","verify"],p,30)
    dump(out/"environment-policy.json",{"go_binary_sha256":digest(Path(go).read_bytes()),
         "go_env":g,"compiler_target":triple,"native_system":host,"native_machine":machine,
         "module_resolution_for_tests":"off","credentials_in_test_env":False,
         "synthetic_fresh_user_temp":True,"hosted":hosted})
    return go,p

def event_census(folder, which, selector, package):
    seen=[]
    outputs=[]
    n=0
    for n, line in enumerate((folder/"raw.jsonl").read_bytes().splitlines(),1):
        e=json.loads(line)
        need(e.get("Package")==package and e.get("Test",selector)==selector,
             "unexpected package/test or subtest in raw Go events")
        action=e.get("Action")
        need(action in ("start","run","pass","output"),"raw Go event indicates failure, skip or unexpected action")
        if action=="output":
            outputs.append((n,e.get("Output",""),e.get("Test")))
        else:
            seen.append((n, action, e.get("Test")))
    need([(a,t) for _,a,t in seen]==[("start",None),("run",selector),("pass",selector),("pass",None)],
         "raw stream lacks exact single test and package terminal sequence")
    need(b"DATA RACE" not in (folder/"raw.jsonl").read_bytes()
         and b"DATA RACE" not in (folder/"test.stderr").read_bytes(),"race diagnostic present")
    first=seen[1][0]
    last=seen[2][0]
    matched=[]
    for marker in MARKERS[which]:
        match=next((i for i, s, t in outputs if first<i<last and t==selector and re.search(marker,s)), None)
        need(match is not None,"required ordered positive observation missing")
        matched.append(match)
        first=match
    return {"raw_events":n,"terminals":seen,"ordered_observation_lines":matched,
            "non_independent_execution_evidence_only":True}

def run_mode(where, out, state, name, slot, hosted, go_path, modcache, deadline):
    out.mkdir(mode=PRIVATE_MODE)
    race=slot[4]
    go,p=prepare_mode(where,out,state,slot,hosted,go_path,modcache)
    dump(out/"mode-prior-overlay.json",source(where,True))
    for which in slot[5]:
        folder=out/which
        folder.mkdir(mode=PRIVATE_MODE)
        prepared=source(where,True)
        dump(folder/"source-before.json",prepared)
        _,_,_,pkg,selector=FIXTURES[which]
        package=MODULE+pkg[1:]
        command=[go,"test"]+(["-race"] if race else [])
        command+=["-count=1","-json","-timeout=3m","-run","^"+selector+"$",pkg]
        remaining=min(540,int(deadline-time.monotonic()))
        need(remaining>=30,"local package time bound reached; remaining slots not run")
        receipt=capture(where,folder,"test",command,p,remaining)
        dump(folder/"source-after.json",source(where,True))
        need(receipt["exit_code"]==0,"test/compile process failed; preserve original and stop")
        dump(folder/"reconciliation.json",event_census(folder,which,selector,package))
    dump(out/"mode-after-overlay.json",source(where,True))

def hosted(out, state):
    slot=env["TA4_DEV_MODE"]
    native=HOSTED[slot]
    ref="refs/heads/"+REF
    sha=env["GITHUB_SHA"]
    data=load_json(Path(env["GITHUB_EVENT_PATH"]))
    args=data.get("inputs")
    need(isinstance(args,dict) and set(args)=={"candidate_sha","public_correlation"},
         "unapproved dispatch input keys")
    opaque=args["public_correlation"]
    need(args["candidate_sha"]==C2+":"+sha and isinstance(opaque,str)
         and re.fullmatch(r"ta4devpub1-[a-f0-9]{64}",opaque),"invalid public correlation/candidate binding")
    need(env["GITHUB_REPOSITORY"]==REPO and env["GITHUB_REPOSITORY_ID"]==REPO_ID and
         env["GITHUB_WORKFLOW_SHA"]==sha and env["GITHUB_WORKFLOW_REF"]==f"{REPO}/{WF_PATH}@{ref}" and
         env["GITHUB_EVENT_NAME"]=="workflow_dispatch" and env["GITHUB_REF"]==ref and
         env["GITHUB_RUN_ATTEMPT"]=="1","hosted workflow/attempt binding mismatch")
    need(env["RUNNER_ENVIRONMENT"]=="github-hosted" and env["RUNNER_OS"]==native[0] and
         env["RUNNER_ARCH"]=="X64" and env.get("ImageVersion"),"native hosted runner image mismatch")
    home=Path(env["GITHUB_WORKSPACE"]).resolve()
    checkout=home/"ta4-dev-tested-c2"
    need(checkout.is_dir() and checkout.resolve()==checkout and
         txt(home,"rev-parse","HEAD")==sha,"hosted isolated checkout/carrier mismatch")
    need(not txt(home,"status","--porcelain=v1","--untracked-files=no"),"hosted carrier tracked files changed")
    dump(out/"carrier.json",carrier(home,sha))
    m={"mode":slot,"transport_sha":sha,"run_id":int(env["GITHUB_RUN_ID"]),"attempt":1,
       "runner_label":native[3],"runner_arch":env["RUNNER_ARCH"],"runner_os":env["RUNNER_OS"],
       "runner_image":env["ImageVersion"],"public_correlation":opaque,"workflow_worktree":WF_PATH}
    dump(out/"hosted-identity.json",m)
    api_binding(m,out)
    install(checkout,home,sha,out)
    run_mode(checkout,out/slot,state,slot,native,True,None,None,time.monotonic()+1500)

def private_dir(path):
    return path.is_dir() and path.resolve()==path and path.stat().st_uid==os.geteuid() and \
           stat.S_IMODE(path.stat().st_mode)==PRIVATE_MODE

def local(argv):
    need(platform.system()=="Darwin" and platform.machine().lower() in ("arm64","aarch64") and
         os.geteuid()>0 and os.getuid()==os.geteuid(),"Mac local route requires native unprivileged ARM64")
    need(not any(k in env for k in ("GITHUB_ACTIONS","GITHUB_RUN_ID","RUNNER_ENVIRONMENT")),
         "Mac local entry is not callable on GitHub")
    plan_path=Path(argv)
    need(plan_path.is_absolute() and plan_path.is_file() and plan_path.resolve()==plan_path and
         plan_path.stat().st_uid==os.geteuid() and stat.S_IMODE(plan_path.stat().st_mode)==0o600,
         "Mac route requires a private local descriptor")
    work=plan_path.parent
    need(re.fullmatch(r"ta4-dev-native-[a-f0-9]{12}",work.name) and private_dir(work),
         "Mac route requires the reserved private isolated directory shape")
    a=load_json(plan_path)
    need(set(a)=={"permission","transport_sha","transport_tree","carrier_repo","go_binary","gomodcache"}
         and a["permission"]=="A-local-four","Mac input keys/declared private scope mismatch")
    repo=Path(a["carrier_repo"])
    go_path=Path(a["go_binary"])
    modules=Path(a["gomodcache"])
    checkout=work/"ta4-dev-tested-c2"
    need(repo.is_absolute() and go_path.is_absolute() and modules.is_absolute() and modules.is_dir()
         and checkout.is_dir() and checkout.resolve()==checkout and work not in repo.resolve().parents
         and repo.resolve() not in work.parents and repo.resolve()!=work
         and repo.resolve()!=checkout,"invalid isolated fixture checkout or local tool")
    need(txt(checkout,"rev-parse","--show-toplevel")==str(checkout) and
         txt(checkout,"rev-parse","--absolute-git-dir")==str(checkout/".git")
         and (checkout/".git").is_dir() and not (checkout/".git").is_symlink()
         and not (checkout/".git"/"objects"/"info"/"alternates").exists(),
         "Mac fixture checkout must be a separate full Git repository, not a shared worktree")
    need(not txt(repo,"status","--porcelain=v1","--untracked-files=all") and
         txt(repo,"rev-parse","HEAD")==C2,"Mac frozen reference checkout not clean")
    return a,repo,checkout,go_path,modules,work

def execute_local(args, out, state):
    a,repo,checkout,go_path,modules,_=args
    sha=a["transport_sha"]
    dump(out/"carrier.json",carrier(repo,sha,a["transport_tree"]))
    dump(out/"local-identity.json",{"platform":platform.platform(),"machine":platform.machine(),
                                   "private_local_only":True,"modes":list(LOCAL)})
    install(checkout,repo,sha,out)
    deadline=time.monotonic()+455
    for mode,slot in LOCAL.items():
        run_mode(checkout,out/mode,state/mode,mode,slot,False,go_path,modules,deadline)
    need(not txt(repo,"status","--porcelain=v1","--untracked-files=all") and
         txt(repo,"rev-parse","HEAD")==C2,"Mac frozen reference checkout changed while running")

def state_summary(out,modes):
    result={}
    for name,slot in modes.items():
        result[name]={}
        for which in slot[5]:
            folder=out/name/which
            ok=(folder/"reconciliation.json").exists()
            started=(folder/"test.invocation.json").exists()
            result[name][which]=("EXECUTION_ORIGINALS_ONLY" if ok else
                                 "ATTEMPTED_UNRESOLVED" if started else "NOT_RUN")
    return result

def seal(out, is_hosted, modes, problem):
    dump(out/"collection-status.json",{"finished_at":utc(),"status":"HOLD" if problem else "ORIGINALS_ONLY",
                                     "case_status":state_summary(out,modes),"fixed_stop_reason":problem,
                                     "not_independent_acceptance":True})
    files=sorted(x for x in out.rglob("*") if x.is_file())
    if is_hosted:
        # No upload authorization on an unsafe path or opaque datum. Do not print originals.
        for p in files:
            if p.is_symlink() or p.stat().st_size>8*1024*1024 or PUBLIC_BLOCKLIST.search(p.read_bytes()):
                return False
    with (out/"SHA256SUMS").open("x",encoding="utf-8",newline="\n") as f:
        for p in files:
            f.write(f"{digest(p.read_bytes())}  {p.relative_to(out).as_posix()}\n")
    return True

def main():
    ap=argparse.ArgumentParser()
    g=ap.add_mutually_exclusive_group(required=True)
    g.add_argument("--hosted",action="store_true")
    g.add_argument("--local")
    a=ap.parse_args()
    if a.hosted:
        mode=env["TA4_DEV_MODE"]
        need(mode in HOSTED,"unapproved hosted slot")
        tmp=Path(env["RUNNER_TEMP"]).resolve()
        out,state=tmp/"ta4-dev-evidence",tmp/"ta4-dev-state"
        modes={mode:HOSTED[mode]}
        local_args=None
    else:
        local_args=local(a.local)
        work=local_args[-1]
        out,state=work/"originals",work/"state"
        modes=LOCAL
    out.mkdir(exist_ok=False,mode=PRIVATE_MODE)
    state.mkdir(exist_ok=False,mode=PRIVATE_MODE)
    problem=None
    try:
        hosted(out,state) if a.hosted else execute_local(local_args,out,state)
    except Stop as e:
        problem=str(e)
    except Exception as e:
        problem="collection exception: "+type(e).__name__
    if not seal(out,a.hosted,modes,problem):
        raise SystemExit("output failed the public artifact preflight; upload is not enabled")
    if a.hosted:
        with Path(env["GITHUB_OUTPUT"]).open("a",encoding="utf-8") as f:
            f.write("publication_safe=true\n")
    if problem:
        raise SystemExit("validation stopped; retain available original evidence")
    print("Exact positive originals collected; independent acceptance still required.")

if __name__=="__main__":
    try:
        main()
    except Stop:
        raise SystemExit("validation launch preflight stopped; no qualified evidence")

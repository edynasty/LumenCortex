#!/usr/bin/env python3
"""Frozen D5 F4-R2 diagnostic verification. No workflow dispatch, network or repository mutation lives here."""
from pathlib import Path
import argparse, collections, datetime, hashlib, json, os, platform, re, shutil, subprocess, sys, tempfile, time
COMMIT="3ff6cc881249d32097a5b91af4a3216881539df5"
TREE="281975a82689d56e4f30358c18847358b51bb946"
ALLOW="2fe3de48b1528ebe7dd2f5cefb2e3fec9faacaa6b5fd5075aafa15999b3011df"
PREFIX="github.com/edynasty/LumenCortex/"
PACKAGES=("cmd/lcx-go","config","internal/daemon","internal/mcp","internal/safefs","runtime")
def demand(v,msg):
 if not v:raise ValueError(msg)
def git(cwd,*args):
 return subprocess.check_output(["git","-C",str(cwd),*args],text=True,stderr=subprocess.STDOUT,timeout=25).strip()
def sha(data):return hashlib.sha256(data).hexdigest()
def acquire(repo):
 c=git(repo,"rev-parse","--verify","HEAD^{commit}"); t=git(repo,"rev-parse","--verify","HEAD^{tree}")
 demand(c==COMMIT and t==TREE,"checkout mismatch: "+c+" tree="+t)
 demand(not git(repo,"status","--porcelain=v1","--untracked-files=all","--ignored=matching","--ignore-submodules=none"),"checkout is not pristine (tracked, untracked or ignored files)")
 return c,t
def checked_mode(mode,repo,out):
 demand(mode in ("normal","race"),"unsupported fixed mode"); demand(out!=repo and repo not in out.parents,"outputs must be outside candidate checkout")
 out.mkdir(parents=True,exist_ok=True)
 target=out/(mode+".receipt.json"); transcript=out/(mode+".go.jsonl"); demand(not target.exists() and not transcript.exists(),"never overwrite a prior receipt; give a fresh output directory")
 started=time.monotonic()
 rec={"schema":1,"mode":mode,"startedUTC":datetime.datetime.now(datetime.timezone.utc).isoformat(),"requiredCommit":COMMIT,"requiredTree":TREE,"actor":"local/hosted diagnostic runner, not independent acceptance","goTestStarted":False,"goTestExit":None,"result":"FAIL_CLOSED","fullRepoNormal":"NOT_RUN","fullRepoRace":"NOT_RUN","Windows":"NOT_RUN","historic030":"NOT_RUN","historic031":"NOT_RUN"}
 try:
  rec["checkoutCommit"],rec["checkoutTree"]=acquire(repo)
  manifest=Path(__file__).resolve().with_name("ALLOWLIST.json").read_bytes();demand(sha(manifest)==ALLOW,"allowlist digest mismatch")
  spec=json.loads(manifest);demand(spec["candidate"]==COMMIT and spec["tree"]==TREE and sorted(spec["packages"])==list(PACKAGES),"allowlist fixed-target/schema mismatch")
  system=platform.system().lower();demand(system in ("darwin","linux"),"unsupported host (do not substitute another suite)");demand(os.geteuid()!=0,"real permission oracle requires an ordinary OS user")
  rec.update(os=system,arch=platform.machine(),allowlistSHA256=ALLOW,driverSHA256=sha(Path(__file__).read_bytes()))
  expected={p:set(v)-set(spec["darwinOnly"] if system=="linux" else []) for p,v in spec["packages"].items()}
  tops={p:{n for n in ss if "/" not in n} for p,ss in expected.items()}
  names=sorted(n for ss in tops.values() for n in ss); demand(len(set(names))==len(names)==spec[system+"TopLevelCount"],"duplicate or unexpected named test count")
  demand(all(re.fullmatch(r"Test[A-Za-z0-9]+",n) for n in names),"invalid top-level literal")
  rx="^("+"|".join(names)+")$"; args=["go","test","-json","-p","2","-count=1","-timeout=6m"]+(["-race"] if mode=="race" else [])+["-run",rx]+["./"+p for p in PACKAGES]
  rec.update(command=args,expectedTopLevel=len(names),expectedAllNamed=sum(map(len,expected.values())),packages=list(PACKAGES))
  go=shutil.which("go"); demand(go is not None,"pinned Go installation not present")
  params=os.environ;en={k:params[k] for k in ("PATH","TMPDIR","TMP","TEMP","USER","LOGNAME","LANG","LC_ALL","GOCACHE","GOMODCACHE","GOPATH") if k in params}
  # Explicit environment and an isolated HOME. The caller provisions dependencies first.
  en.update(GOENV="off",GOWORK="off",GOTOOLCHAIN="local",GOFLAGS="-mod=readonly",GOPROXY="off",GOSUMDB="off",GOTELEMETRY="off",CGO_ENABLED="1")
  for key in ("GOCACHE","GOMODCACHE"):
   if key not in en:en[key]=subprocess.check_output([go,"env",key],cwd=repo,text=True,timeout=20).strip()
  with tempfile.TemporaryDirectory(prefix="f4-r2-ci-owned-") as home:
   en["HOME"]=home; rec["toolchain"]=subprocess.check_output([go,"version"],cwd=repo,text=True,env=en,timeout=20).strip()
   rec["targetGoOS"]=subprocess.check_output([go,"env","GOOS"],cwd=repo,text=True,env=en,timeout=20).strip();demand(rec["targetGoOS"]==system,"do not treat a cross-build as a run")
   rec["checkoutBeforeExecution"]=list(acquire(repo))
   print("VERIFIED_CHECKOUT commit="+COMMIT+" tree="+TREE+" mode="+mode+" allowed="+str(len(names))+" tool="+rec["toolchain"],flush=True)
   with transcript.open("xb") as f:
    rec["goTestStarted"]=True; z=subprocess.run(args,cwd=repo,stdout=f,stderr=subprocess.STDOUT,env=en,timeout=650,check=False); rec["goTestExit"]=z.returncode
  gotrun={p:collections.Counter() for p in expected};gotpass={p:collections.Counter() for p in expected};complete=set();bad=[]
  for line in transcript.read_text(errors="replace").splitlines():
   try:o=json.loads(line)
   except ValueError:bad.append("unrecognized go tool output: "+line[:180]);continue
   pkg=o.get("Package","");p=pkg[len(PREFIX):] if pkg.startswith(PREFIX) else None
   a=o.get("Action");n=o.get("Test")
   # Build events use ImportPath instead of Package in newer Go; no tests run in them.
   if not pkg and not n and a in ("build-output","build-fail"): 
    if a=="build-fail":bad.append("build failed")
    continue
   if p not in expected:bad.append("unexpected package event: "+str(pkg));continue
   if n:
    if n not in expected[p]:bad.append("unexpected test action: "+p+"/"+n);continue
    if a=="run":gotrun[p][n]+=1
    if a=="pass":gotpass[p][n]+=1
    if a in ("fail","skip"):bad.append(a+" "+p+"/"+n)
   elif a=="pass":complete.add(p)
   elif a in ("skip","fail"):bad.append(a+" "+p)
  for p in expected:
   for n in expected[p]:
    if gotrun[p][n]!=1 or gotpass[p][n]!=1:bad.append("execution count "+p+"/"+n+f" run={gotrun[p][n]} pass={gotpass[p][n]}")
  rec["runPassedByPackage"]={p:{"topLevelPass":sum(gotpass[p][n]==1 for n in tops[p]),"allNamedPass":sum(gotpass[p][n]==1 for n in expected[p]),"names":sorted(n for n in tops[p] if gotpass[p][n]==1)} for p in PACKAGES}
  rec["completedPackages"]=sorted(complete);rec["observedErrors"]=bad
  demand(rec["goTestExit"]==0 and not bad and complete==set(PACKAGES),"Go command or exact event-count oracle failed; inspect raw events")
  rec["checkoutAfterExecution"]=list(acquire(repo));rec["result"]="PASS"
 except Exception as e:rec["error"]=type(e).__name__+": "+str(e)[:1000]
 finally:
  if transcript.exists():rec["transcriptSHA256"]=sha(transcript.read_bytes())
  rec["elapsedSeconds"]=round(time.monotonic()-started,3)
  target.write_text(json.dumps(rec,sort_keys=True,indent=2)+"\n")
  print("SCOPED_RECEIPT "+json.dumps({k:rec[k] for k in ("mode","requiredCommit","requiredTree","result","goTestStarted","goTestExit","expectedTopLevel","elapsedSeconds","error") if k in rec},sort_keys=True),flush=True)
 return 0 if rec["result"]=="PASS" else 1
if __name__=="__main__":
 ap=argparse.ArgumentParser();ap.add_argument("--mode",required=True,choices=("normal","race"));ap.add_argument("--checkout",required=True,type=Path);ap.add_argument("--output",required=True,type=Path);args=ap.parse_args();sys.exit(checked_mode(args.mode,args.checkout.resolve(),args.output.resolve()))

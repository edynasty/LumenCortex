#!/usr/bin/env python3
"""Offline, scoped Go JSON runs. Records raw output even on nonzero exit."""
import json, os, pathlib, subprocess, tempfile, hashlib, time, datetime, sys
from collections import Counter
P=pathlib.Path
RAW=P(__file__).resolve().parent
def sha(b): return hashlib.sha256(b).hexdigest()
def run(label,src,package,selector="",race=False,overlay=None):
    src=P(src).resolve()
    result=RAW/(label+".json")
    out=RAW/(label+".go.jsonl")
    assert not out.exists() and not result.exists(),label
    before=subprocess.check_output(["git","rev-parse","HEAD","HEAD^{tree}"],cwd=src,text=True).splitlines()
    f=src/"config/catalog_three_p2_test.go"
    digest=sha(f.read_bytes())
    tracked=subprocess.check_output(["git","status","--porcelain=v1","--untracked-files=no"],cwd=src,text=True).strip()
    cfg=subprocess.check_output(["go","env","GOMODCACHE","GOCACHE"],cwd=src,text=True).splitlines()
    with tempfile.TemporaryDirectory(prefix="lc-final-test-") as temporary:
        h=P(temporary)/"home";h.mkdir()
        env={k:os.environ[k] for k in ("PATH","TMPDIR","SDKROOT","LANG","LC_ALL") if k in os.environ}
        for name in ("config","state","cache"): (h/name).mkdir()
        env.update(HOME=str(h),XDG_CONFIG_HOME=str(h/"config"),XDG_STATE_HOME=str(h/"state"),XDG_CACHE_HOME=str(h/"cache"),GOMODCACHE=cfg[0],GOCACHE=cfg[1],GOPROXY="off",GOSUMDB="off",GOTOOLCHAIN="local",GOENV="off",GOWORK="off",GOFLAGS="-buildvcs=false",CI="1")
        cmd=["go","test","-count=1","-json","-timeout=150s"]
        if race: cmd+=["-race"]
        if selector: cmd+=["-run",selector]
        if overlay: cmd+=["-overlay",str(overlay)]
        cmd+=["./"+package]
        start=datetime.datetime.now(datetime.timezone.utc).isoformat();tick=time.monotonic()
        with out.open("xb") as stream:
            proc=subprocess.run(cmd,cwd=src,env=env,stdout=stream,stderr=subprocess.STDOUT,timeout=200)
        raw=out.read_bytes()
        events=[]; non_json=[]
        for line in raw.splitlines():
            try: events.append(json.loads(line))
            except ValueError: non_json.append(line.decode(errors="replace"))
        pkg="github.com/edynasty/LumenCortex/"+package
        by=lambda action: [x["Test"] for x in events if x.get("Action")==action and x.get("Package")==pkg and x.get("Test")]
        runs,passed,failed,skipped=map(by,["run","pass","fail","skip"])
        terminal=[x.get("Action") for x in events if not x.get("Test") and x.get("Package")==pkg and x.get("Action") in ("pass","fail","skip","build-fail")]
        bad=any(x.get("Action")=="build-fail" or "test timed out" in x.get("Output","").lower() or "panic: " in x.get("Output","").lower() for x in events)
        rec=dict(label=label,sourceCommit=before[0],sourceTree=before[1],trackedStatus=tracked,testFileSHA256=digest,go=subprocess.check_output(["go","version"],text=True).strip(),offline=True,command=cmd,startUTC=start,wallSeconds=round(time.monotonic()-tick,3),exitCode=proc.returncode,raw=out.name,rawSHA256=sha(raw),package=package,selector=selector,race=race,runs=runs,passes=passed,failures=failed,skips=skipped,packageTerminal=terminal,buildOrTimeoutOrPanic=bad,nonJson=non_json,completedEvents=Counter(runs)==Counter(passed+failed+skipped))
        rec["cleanPass"]=bool(proc.returncode==0 and terminal==["pass"] and runs and not failed and not skipped and not bad and not non_json and rec["completedEvents"])
        with result.open("x") as fp:json.dump(rec,fp,indent=2);fp.write("\n")
        print(label, "rc",proc.returncode,"run/pass/fail/skip",*[len(x) for x in [runs,passed,failed,skipped]],"terminal",terminal,"fail",failed[:6],flush=True)
        return rec
if __name__=="__main__":
    if len(sys.argv)!=6: raise SystemExit("usage: label cwd package selector race0/1")
    r=run(sys.argv[1],sys.argv[2],sys.argv[3],sys.argv[4],sys.argv[5]=="1")
    raise SystemExit(0 if r["cleanPass"] else 1)

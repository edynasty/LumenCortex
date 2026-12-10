#!/usr/bin/env python3
"""Allowlisted, original read-only comparator/ordinary diagnostic mutation checks only.
Never execute the original all-rows runner; two real quarantine-removal rows are excluded.
"""
import ast, hashlib, json, tempfile, sys, re, os
from pathlib import Path
from run_offline import run, sha, RAW
REVIEW=Path("/Users/tangxingpeng/IdeaProjects/me/LumenCortex/bench/evidence/core-d5-f4-r2-three-p2-neon-review-20261210")
RUNNER=REVIEW/"probes/run_neon_mutations.py"
RESULT=REVIEW/"raw_logs/22_mutations.json"
SAFE={"M4","P2T","P2S","P2D","P2O","P2E","NM-SUCC02-CONTRA","NM-SUCC02-BOUND-TRUE","NM-SUCC02-BOUND-LEQ","NM-SUCC03-RPC"}
BOUNDS={"NM-SUCC02-BOUND-TRUE","NM-SUCC02-BOUND-LEQ"}
def run_case(label,src,phase):
    assert label in SAFE and (phase=="candidate" or (phase=="baseline" and label in BOUNDS))
    data=RUNNER.read_bytes()
    assert sha(data)=="c6c4b6feddf679c909bb5ec1a78c0394f82367c5bd3eae3f40988785aba82fad"
    assert sha(RESULT.read_bytes())=="64665fe0d260d0c6a3e6c5885f8a457579ea82937662b27198d26a2c1db2097a"
    rows=ast.literal_eval(next(x.value for x in ast.parse(data).body if isinstance(x,ast.Assign) and getattr(x.targets[0],"id",None)=="CASES"))
    assert len(rows)==12 and len({x[0] for x in rows})==12
    lab,rel,old,new,pkg,flt,desc=next(x for x in rows if x[0]==label)
    expected=next(x for x in json.loads(RESULT.read_bytes())["results"] if x["label"]==label)
    assert pkg==expected["package"] and (flt or "<ALL_TESTS_IN_PACKAGE>")==expected["testFilter"]
    src=Path(src).resolve(); target=src/rel
    orig=target.read_bytes()
    assert orig.count(old.encode())==1 and sha(orig)==expected["priorSHA256"]
    changed=orig.replace(old.encode(),new.encode(),1)
    assert sha(changed)==expected["mutantSHA256"]
    code="10-"+phase+"-"+label
    with tempfile.TemporaryDirectory(prefix="lc-final-test-one-scope-") as name:
        od=Path(name); f=od/"variant.go"; f.write_bytes(changed)
        overlay=od/"overlay.json"; overlay.write_text(json.dumps({"Replace":{str(target):str(f)}}))
        selector="/".join("^"+re.escape(p)+"$" for p in flt.split("/")) if flt else ""
        got=run(code,src,pkg,selector,False,overlay)
    wanted=expected["failedTests"]
    focus="TestThreeP2SettledMembership"
    if phase=="candidate":
        if label in ("P2O","NM-SUCC02-CONTRA") or label in BOUNDS:
            leaves={"P2O":["exact-and-unrelated-disappearance","below-one-of-two"],
                    "NM-SUCC02-CONTRA":["contradictory-live-row"],
                    "NM-SUCC02-BOUND-TRUE":["inode-replaced-untracked","zero-missing-one-unseen","equal-one-of-one","above-two-of-one"],
                    "NM-SUCC02-BOUND-LEQ":["inode-replaced-untracked","equal-one-of-one"]}[label]
            wanted=[focus]+[focus+"/"+x for x in leaves]
        valid=(got["exitCode"]==1 and got["packageTerminal"]==["fail"] and set(got["failures"])==set(wanted) and not got["skips"] and not got["buildOrTimeoutOrPanic"] and not got["nonJson"] and got["completedEvents"])
        status="KILLED" if valid else "INCONCLUSIVE"
    else:
        valid=got["cleanPass"] and len(got["runs"])==134
        status="SURVIVED" if valid else "INCONCLUSIVE"
    events=[json.loads(l) for l in (RAW/got["raw"]).read_text().splitlines() if l.startswith("{")]
    assertions={n:[x.get("Output","").strip() for x in events if x.get("Test")==n and x.get("Action")=="output" and ".go:" in x.get("Output","")] for n in got["failures"]}
    if phase=="candidate":
        for n in wanted:
            if not any(child.startswith(n+"/") for child in wanted) and not assertions.get(n):
                status="INCONCLUSIVE"
        if label in BOUNDS:
            for n in wanted:
                if n==focus: continue
                required={"inode-replaced-untracked":"settled comparison accepted an inode replacement","zero-missing-one-unseen":"unseen active=1, missing=0, live member=true","equal-one-of-one":"unseen active=1, missing=1, live member=true","above-two-of-one":"unseen active=2, missing=1, live member=true"}[n.split("/")[-1]]
                if not any(required in s for s in assertions.get(n,[])): status="INCONCLUSIVE"
    record={"label":label,"phase":phase,"status":status,"package":pkg,"filter":flt or "<ALL_TESTS_IN_PACKAGE>","definitionRunnerSHA256":sha(data),"originalSourceSHA256":sha(orig),"overlaySHA256":sha(changed),"originalSpecAndFilterMatch":True,"sourceCommit":got["sourceCommit"],"tree":got["sourceTree"],"runReceipt":code+".json","raw":got["raw"],"rawSHA256":got["rawSHA256"],"expectedFailureNames":wanted,"observedFailureNames":got["failures"],"leafAssertions":assertions,"passed":len(got["passes"]),"ran":len(got["runs"]),"exit":got["exitCode"]}
    with (RAW/(code+".result.json")).open("x") as out:json.dump(record,out,indent=2);out.write("\n")
    print(label,phase,status,flush=True);return status!="INCONCLUSIVE"
if __name__=="__main__": raise SystemExit(0 if run_case(*sys.argv[1:]) else 1)

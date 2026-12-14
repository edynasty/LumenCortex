"""One execution per selected platform/mode. Preserve original subprocess streams."""
import hashlib
import json
import os
import platform
import shutil
import subprocess
import sys
from pathlib import Path

C1 = "1cd44291acb9d66ff15bdbe2fe481cb87e0cc6f9"
C2 = "f46065fa0d1b84a02976ece021445994704045e7"
TREE = "1800390131ab96f0d4a22cced8c5c547fe167d3d"
PARENT = "TestTA4T12AOfflineModelRef"
CHILDREN = "ordinary spaces_percent_tilde chinese emoji_exact_ten missing_terminal_typed no_model mixed reordered gap duplicate premature".split()

def digest(p):
    return hashlib.sha256(p.read_bytes()).hexdigest()

def save(path, obj):
    path.write_text(json.dumps(obj, sort_keys=True, indent=2) + "\n", encoding="utf-8")

def main():
    cwd, out = map(lambda p: Path(p).resolve(), sys.argv[1:3])
    requested = sys.argv[3]
    env = dict(os.environ, GOTOOLCHAIN="go1.27.4", GOWORK="off", GOFLAGS="", CGO_ENABLED="1")
    def cmd(*args):
        return subprocess.check_output(args, cwd=cwd, env=env, text=True).strip()
    target, arch, cgo = cmd("go", "env", "GOOS", "GOARCH", "CGO_ENABLED").splitlines()
    host = platform.system().lower()
    machine = platform.machine().lower()
    if host != target or (machine, arch) not in {("arm64", "arm64"), ("aarch64", "arm64"), ("amd64", "amd64"), ("x86_64", "amd64")} or cgo != "1":
        raise RuntimeError("not exact native target")
    modes = {("darwin","arm64"):["Normal","Race"], ("linux","amd64"):["Normal","Race"], ("windows","amd64"):["Normal"]}[(target, arch)]
    if requested != target or out == cwd or cwd in out.parents:
        raise RuntimeError("unexpected target or evidence directory")
    def worktree():
        return dict(head=cmd("git","rev-parse","HEAD"), tree=cmd("git","rev-parse","HEAD^{tree}"),
                    parent=cmd("git","rev-parse","HEAD^"), status=cmd("git","status","--porcelain", "--untracked-files=all"))
    if worktree() != dict(head=C2,tree=TREE,parent=C1,status=""):
        raise RuntimeError("candidate identity or cleanliness mismatch")
    version = cmd("go", "version")
    if not version.startswith("go version go1.27.4 "):
        raise RuntimeError("unexpected Go version")
    out.mkdir(parents=True,exist_ok=False)
    f = Path(__file__).with_name("t12a_fixture.go.txt").resolve()
    shutil.copyfile(f, out/"t12a_fixture.go")
    shutil.copyfile(Path(__file__).resolve(), out/"acquire.py")
    virtual = cwd/"internal"/"agent"/"ta4_t12a_evidence_test.go"
    if virtual.exists():
        raise RuntimeError("overlay would replace existing file")
    save(out/"overlay.json", {"Replace":{str(virtual):str(out/"t12a_fixture.go")}})
    save(out/"before.json", dict(**worktree(), target=target, arch=arch, host=host, machine=machine,
        cgo=cgo, go=version, fixture_sha256=digest(f), run=os.environ.get("GITHUB_RUN_ID"),
        attempt=os.environ.get("GITHUB_RUN_ATTEMPT"), workflow_ref=os.environ.get("GITHUB_WORKFLOW_REF"),
        transport=os.environ.get("GITHUB_SHA"), modes=modes))
    save(out/"inventory.json", dict(package="./internal/agent", parent=PARENT, children=CHILDREN, modes=modes))
    results={}
    for mode in modes:
        dest=out/mode
        dest.mkdir()
        args=["go","test","-overlay="+str(out/"overlay.json"),"-json","-count=1","-timeout=90s"]
        if mode=="Race":
            args.append("-race")
        args += ["-run","^"+PARENT+"$","./internal/agent"]
        save(dest/"command.json",dict(argv=args, cwd=str(cwd), go=version, goos=target, goarch=arch, cgo=cgo, gowork="off", gotoolchain="go1.27.4"))
        with (dest/"raw.jsonl").open("xb") as stdout, (dest/"stderr").open("xb") as stderr:
            p=subprocess.run(args,cwd=cwd,env=env,stdout=stdout,stderr=stderr)
        try:
            events=[json.loads(line) for line in (dest/"raw.jsonl").read_bytes().splitlines()]
            expected=sorted([PARENT]+[PARENT+"/"+child for child in CHILDREN])
            runs=sorted(e["Test"] for e in events if e.get("Action")=="run" and "Test" in e)
            passes=sorted(e["Test"] for e in events if e.get("Action")=="pass" and "Test" in e)
            package_pass=sum(e.get("Action")=="pass" and "Test" not in e for e in events)
            failure=[e for e in events if e.get("Action") in {"fail","skip","build-fail"} or "WARNING: DATA RACE" in e.get("Output","")]
            typed=any(e.get("Test")==PARENT+"/missing_terminal_typed" and "errors.Is(err, ErrIncompleteModelRefChunks)=true" in e.get("Output","") for e in events)
            ok=p.returncode==0 and runs==passes==expected and package_pass==1 and not failure and typed and b"WARNING: DATA RACE" not in (dest/"stderr").read_bytes()
            result=dict(exit_code=p.returncode, accepted_shape=ok, events=len(events), tests=passes, typed_no_partial=typed)
        except (ValueError,KeyError) as e:
            result=dict(exit_code=p.returncode, accepted_shape=False, parse_error=str(e))
        save(dest/"result.json", result)
        results[mode]=result
    after=worktree()
    save(out/"after.json",after)
    success=after==dict(head=C2,tree=TREE,parent=C1,status="") and all(r["accepted_shape"] for r in results.values())
    save(out/"result.json",dict(success=success,results=results))
    paths=sorted(p for p in out.rglob("*") if p.is_file())
    with (out/"SHA256SUMS").open("x",encoding="utf-8",newline="\n") as stream:
        for path in paths:
            print(digest(path)+"  "+path.relative_to(out).as_posix(),file=stream)
    print(json.dumps(dict(out=str(out),success=success,results=results),sort_keys=True))
    return 0 if success else 1

if __name__ == "__main__":
    raise SystemExit(main())

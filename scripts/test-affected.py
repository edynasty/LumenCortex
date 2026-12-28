"""Print absolute import paths for the current Core change set, one per line."""

from fnmatch import fnmatchcase
import json
import os
from pathlib import Path
import subprocess
import sys


def git(*args):
    return os.fsdecode(subprocess.check_output(["git", *args]))


def changed(base):
    # Porcelain v1 -z is XY<space>path<NUL>. A move must invalidate both sides;
    # -uall expands newly added directories (including nested testdata).
    status = git("status", "--porcelain=v1", "--no-renames", "-z", "-uall")
    paths = {entry[3:] for entry in status.split("\0") if entry}
    if base:
        ref = git("rev-parse", "--verify", "--end-of-options", base + "^{commit}").strip()
        diff = git("diff", "--no-renames", "--name-only", "-z", ref + "...HEAD", "--")
        paths.update(filter(None, diff.split("\0")))
    return {Path(p) for p in paths if not p.startswith("desktop/")}


def graph(flags):
    fields = ("ImportPath,Dir,Deps,TestImports,XTestImports,EmbedFiles,TestEmbedFiles,"
              "XTestEmbedFiles,EmbedPatterns,TestEmbedPatterns,XTestEmbedPatterns")
    output = subprocess.check_output(["go", "list", *flags, "-json=" + fields, "./..."], text=True)
    # go list emits a sequence of JSON objects, not an array.
    decoder = json.JSONDecoder()
    pos = 0
    while pos < len(output):
        if output[pos].isspace():
            pos += 1
            continue
        pkg, pos = decoder.raw_decode(output, pos)
        yield pkg


def removed_embed(directory, paths, patterns):
    # Match component by component: Go's '*' does not cross '/'. A directory
    # pattern also embeds files below the matched directory.
    for path in paths:
        if directory not in path.parents or path.exists():
            continue
        parts = path.relative_to(directory).parts
        for pattern in patterns:
            glob = pattern.split("all:", 1)[-1].split("/")
            if len(parts) >= len(glob) and all(fnmatchcase(p, g) for p, g in zip(parts, glob)):
                return True
    return False


# Runtime reads and subprocess builds not represented by Go imports or embeds.
FIXTURES = {
    "hostapi/schema": ("hostapi",),
    "examples/workflows": ("internal/workflow", "runtime"),
    "internal/lsp/testdata/fakeserver": ("internal/daemon", "internal/toolset", "host", "runtime"),
    "internal/ompsession/testdata/sessions": ("runtime",),
}


def select(paths, packages, fixtures):
    by_dir = {Path(p["Dir"]).resolve().relative_to(Path.cwd()): p["ImportPath"] for p in packages}
    all_packages = set(by_dir.values())
    wiring = {"go.mod", "go.sum", "go.work", "go.work.sum", "Makefile", "Dockerfile"}
    if any(str(f) in wiring or f.parts[0] in ("scripts", "vendor") or
           f.parts[:2] == (".github", "workflows") for f in paths):
        return all_packages

    # Include embedded inputs even in docs/ or *.md. Removed matches disappear
    # from EmbedFiles, so conservatively include their former ancestor owners.
    owners = set()
    for p in packages:
        directory = Path(p["Dir"]).resolve().relative_to(Path.cwd())
        for prefix in ("", "Test", "XTest"):
            patterns = p.get(prefix + "EmbedPatterns")
            if not patterns:
                continue
            if any(directory / f in paths for f in p.get(prefix + "EmbedFiles", [])) or removed_embed(
                directory, paths, patterns
            ):
                owners.add(p["ImportPath"])

    for path in paths:
        if "testdata" in path.parts:
            directory = Path(*path.parts[:path.parts.index("testdata")])
            while directory not in by_dir and directory != Path("."):
                directory = directory.parent
        elif path.suffix in (".go", ".c", ".cc", ".cpp", ".h", ".s", ".S", ".syso", ".sql"):
            directory = path.parent
        else:
            continue
        if directory not in by_dir:
            # Removed packages and build-tag-only directories have no current node.
            return all_packages
        owners.add(by_dir[directory])

    # Deps already closes production imports transitively. A test-only import
    # depends on that closure too, but is not re-exported to production callers.
    affected = owners | {p["ImportPath"] for p in packages if owners.intersection(p.get("Deps", []))}
    tests = {p["ImportPath"] for p in packages if affected.intersection(p.get("TestImports", []))
             or affected.intersection(p.get("XTestImports", []))}
    return affected | tests | {by_dir[d] for d in fixtures if d in by_dir}


def main(base, fresh, *flags):
    if git("rev-parse", "--show-prefix") != "\n":
        sys.exit("test.sh: --affected must run at the Core checkout root")
    paths = changed(base)
    packages = list(graph(flags)) if paths else []
    if paths and not packages:
        sys.exit("test.sh: no Core packages in go list")
    fixtures = {Path(pkg) for prefix, consumers in FIXTURES.items()
                if any(Path(prefix) in path.parents for path in paths) for pkg in consumers}
    if fixtures or any("testdata" in path.parts for path in paths):
        # The Go cache cannot observe files read only by subprocesses.
        Path(fresh).touch()
        print("test.sh: changed external fixture; forcing fresh execution", file=sys.stderr)
    selected = select(paths, packages, fixtures)
    names = [os.path.relpath(p["Dir"]) for p in packages if p["ImportPath"] in selected]
    summary = " ".join("." if name == "." else "./" + name for name in names)
    print(f"test.sh: {len(names)} affected Core packages" + (": " + summary if names else ""), file=sys.stderr)
    for name in sorted(selected):
        print(name)


try:
    main(*sys.argv[1:])
except subprocess.CalledProcessError as err:
    sys.exit(err.returncode)

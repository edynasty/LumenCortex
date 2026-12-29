"""Select Core packages or decide whether Desktop's private daemon needs testing."""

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
    return {Path(p) for p in paths if not p.startswith("scripts/__pycache__/")}


def graph(flags, target, fields):
    output = subprocess.check_output(["go", "list", *flags, "-json=" + fields, target], text=True)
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


def embedded(pkg, directory, paths, prefix=""):
    patterns = pkg.get(prefix + "EmbedPatterns", ())
    return patterns and (any(directory / name in paths for name in pkg.get(prefix + "EmbedFiles", ()))
                         or removed_embed(directory, paths, patterns))


PROD_SUFFIXES = {".go", ".c", ".cc", ".cpp", ".h", ".m", ".s", ".S", ".syso", ".sql"}
MODULE_FILES = {"go.mod", "go.sum", "go.work", "go.work.sum"}
DESKTOP_CONTRACTS = {
    "desktop/frontend/src/lib/bridge.ts",
    "desktop/frontend/src/types.ts",
    "desktop/frontend/src/workbench/contributions/native-menu.json",
    "desktop/docs/lumencortex.schema.json",
    "docs/lumencortex.schema.json",
}


def desktop_affected(paths):
    core = set()
    for path in paths:
        name = path.as_posix()
        if name in MODULE_FILES or name in DESKTOP_CONTRACTS or name.startswith(("hostapi/schema/", "vendor/")):
            return True
        if name.startswith("desktop/frontend/"):
            if name.startswith("desktop/frontend/dist/") or (
                path.parent == Path("desktop/frontend/src/lib") and path.suffix == ".json"
            ):
                return True
        elif name.startswith("desktop/docs/"):
            if name.startswith("desktop/docs/desktop-2.0/host-integration/") and path.suffix == ".json":
                return True
        elif name.startswith("desktop/"):
            if (path.suffix in PROD_SUFFIXES or "testdata" in path.parts or
                    name.startswith("desktop/vendor/") or name in {"desktop/go.mod", "desktop/go.sum"}):
                return True
        else:
            core.add(path)
    if not core:
        return False

    # Build the same daemon as the runner (not the race-instrumented tests).
    # Test-only sources do not enter its binary, but embedded inputs can have
    # any name and a deleted embed no longer appears in EmbedFiles.
    sources = {}
    for path in core:
        if path.suffix in PROD_SUFFIXES and not path.name.endswith("_test.go") and "testdata" not in path.parts:
            sources.setdefault(path.parent, set()).add(path.name)
    root = Path.cwd()
    target = None
    fields = "Dir,GoFiles,CgoFiles,EmbedFiles,EmbedPatterns"
    for pkg in graph(["-deps"], "./cmd/lcx", fields):
        directory = Path(pkg["Dir"]).resolve()
        if root not in directory.parents and directory != root:
            continue
        rel = directory.relative_to(root)
        if embedded(pkg, rel, core):
            return True
        for name in sources.get(rel, ()):
            if (not name.endswith(".go") or name in pkg.get("GoFiles", ()) or
                    name in pkg.get("CgoFiles", ()) or not (directory / name).exists()):
                return True
            # Build constraints may have just changed. Skip only when the
            # filename itself excludes this target, regardless of source text.
            if target is None:
                target = subprocess.check_output(["go", "env", "GOOS", "GOARCH"], text=True).splitlines()
            goos, arch = target
            suffix = name[:-3].split("_")[1:]
            if suffix and suffix[-1] in ("amd64", "arm64", "386") and suffix.pop() != arch:
                continue
            systems = ("windows", "darwin", "linux")
            if suffix and goos in systems and suffix[-1] in systems and suffix[-1] != goos:
                continue
            return True
    return False


# Runtime reads and subprocess builds not represented by Go imports or embeds.
FIXTURES = {
    "hostapi/schema": ("hostapi",),
    "examples/workflows": ("internal/workflow", "runtime"),
    "internal/lsp/testdata/fakeserver": ("internal/daemon", "internal/toolset", "host", "runtime"),
    "internal/ompsession/testdata/sessions": ("runtime",),
}


def select(paths, packages, fixtures, direct=False):
    by_dir = {Path(p["Dir"]).resolve().relative_to(Path.cwd()): p["ImportPath"] for p in packages}
    all_packages = set(by_dir.values())
    wiring = MODULE_FILES | {"Makefile", "Dockerfile"}
    if any(str(f) in wiring or f.parts[0] in ("scripts", "vendor") or
           f.parts[:2] == (".github", "workflows") or
           (len(f.parts) == 1 and f.suffix in {".sh", ".py", ".json", ".yaml", ".yml", ".toml"})
           for f in paths):
        return all_packages

    # Include embedded inputs even in docs/ or *.md. Removed matches disappear
    # from EmbedFiles, so conservatively include their former ancestor owners.
    owners = set()
    for p in packages:
        directory = Path(p["Dir"]).resolve().relative_to(Path.cwd())
        if any(embedded(p, directory, paths, prefix) for prefix in ("", "Test", "XTest")):
            owners.add(p["ImportPath"])

    for path in paths:
        if "testdata" in path.parts:
            directory = Path(*path.parts[:path.parts.index("testdata")])
            while directory not in by_dir and directory != Path("."):
                directory = directory.parent
        elif path.suffix == ".sql":
            directory = next((d for d in path.parents if d in by_dir), path.parent)
        elif path.suffix in PROD_SUFFIXES:
            directory = path.parent
        else:
            continue
        if directory not in by_dir:
            # Removed packages and build-tag-only directories have no current node.
            return all_packages
        owners.add(by_dir[directory])

    fixture_pkgs = {by_dir[d] for d in fixtures if d in by_dir}
    if direct:
        return owners | fixture_pkgs

    # Deps already closes production imports transitively. A test-only import
    # depends on that closure too, but is not re-exported to production callers.
    affected = owners | {p["ImportPath"] for p in packages if owners.intersection(p.get("Deps", []))}
    tests = {p["ImportPath"] for p in packages if affected.intersection(p.get("TestImports", []))
             or affected.intersection(p.get("XTestImports", []))}
    return affected | tests | fixture_pkgs


def main(*raw_args):
    mode, base, *args = raw_args
    if git("rev-parse", "--show-prefix") != "\n":
        sys.exit(f"test.sh: {mode} must run at the Core checkout root")
    paths = changed(base)
    if mode == "--desktop":
        print("run" if desktop_affected(paths) else "skip")
        return
    direct = mode == "--direct"
    fresh, *flags = args
    paths = {p for p in paths if p.parts[0] != "desktop"}
    fields = ("ImportPath,Dir,Deps,TestImports,XTestImports,EmbedFiles,TestEmbedFiles,"
              "XTestEmbedFiles,EmbedPatterns,TestEmbedPatterns,XTestEmbedPatterns")
    packages = list(graph(flags, "./...", fields)) if paths else []
    if paths and not packages:
        sys.exit("test.sh: no Core packages in go list")
    fixtures = {Path(pkg) for prefix, consumers in FIXTURES.items()
                if any(Path(prefix) in path.parents for path in paths) for pkg in consumers}
    if fixtures or any("testdata" in path.parts for path in paths):
        # The Go cache cannot observe files read only by subprocesses.
        Path(fresh).touch()
        print("test.sh: changed external fixture; forcing fresh execution", file=sys.stderr)
    selected = select(paths, packages, fixtures, direct=direct)
    names = sorted({os.path.relpath(p["Dir"]) for p in packages if p["ImportPath"] in selected})
    summary = " ".join("." if name == "." else "./" + name for name in names)
    kind = "direct" if direct else "affected"
    print(f"test.sh: {len(names)} {kind} Core packages" + (": " + summary if names else ""), file=sys.stderr)
    for name in sorted(selected):
        print(name)


try:
    main(*sys.argv[1:])
except subprocess.CalledProcessError as err:
    sys.exit(err.returncode)

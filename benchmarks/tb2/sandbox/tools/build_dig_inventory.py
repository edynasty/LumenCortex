"""Offline generator for ``verifier-deb-filelists.json`` (DIG ``lc-tb2-dig/2.2``, Design v2 §九).

Reads only the frozen, hash-pinned Verifier ``.deb`` closures (the dependency root's
``apt-merged/result.json`` and, for configure, the cohort's ``verifier-apt-prefetch``)
and records, per task: every member path with its type and content digest, conffiles,
executables shipped in bin/sbin directories, maintainer-script commands and their
interpreters. Nothing is installed or executed; ``.zst`` members are decompressed with
the local ``zstd`` binary (``ZSTD`` environment variable or ``PATH``), never downloaded.

Usage: python -I -B build_dig_inventory.py WORKSPACE OUTPUT
"""
import gzip
import hashlib
import io
import json
import lzma
import os
import posixpath
import shutil
import subprocess
import sys
import tarfile
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from verifier_integrity import TASKS, normalize, shell_commands  # noqa: E402

DEPENDENCY_ROOT = 'bench/evidence/tb2-adapter-rollout-20261105/apt-merged/result.json'
COHORT_VERIFIER_APT = 'bench/evidence/cognitive-core-v1-tb2-e5c2da5-20261118/verifier-apt-prefetch/result.json'
RUNTIME_MANIFEST = 'bench/evidence/cognitive-core-v1-tb2-e5c2da5-20261118/python-runtime/RUNTIME_MANIFEST.json'
SCRIPTS = ('preinst', 'postinst', 'prerm', 'postrm', 'config', 'triggers')
BIN_DIRS = ('/bin', '/sbin', '/usr/bin', '/usr/sbin', '/usr/local/bin', '/usr/local/sbin')


def ar_members(data):
    if data[:8] != b'!<arch>\n':
        raise ValueError('not an ar archive')
    offset, members = 8, {}
    while offset < len(data):
        header = data[offset:offset + 60]
        name = header[:16].decode().strip().rstrip('/')
        size = int(header[48:58].decode().strip())
        members[name] = data[offset + 60:offset + 60 + size]
        offset += 60 + size + (size & 1)
    return members


def decompress(name, body):
    if name.endswith('.gz'):
        return gzip.decompress(body)
    if name.endswith('.xz'):
        return lzma.decompress(body)
    if name.endswith('.zst'):
        tool = os.environ.get('ZSTD') or shutil.which('zstd') or '/opt/homebrew/bin/zstd'
        return subprocess.run([tool, '-dc'], input=body, capture_output=True, check=True).stdout
    if name.endswith('.tar'):
        return body
    raise ValueError('unsupported deb member ' + name)


def member(members, prefix):
    name = next(n for n in members if n.startswith(prefix))
    return tarfile.open(fileobj=io.BytesIO(decompress(name, members[name])), mode='r:')


def read_deb(path):
    members = ar_members(Path(path).read_bytes())
    paths, scripts = {}, {}
    with member(members, 'data.tar') as tar:
        for item in tar:
            target = normalize(item.name)
            if target == '/':
                continue
            if item.isdir():
                paths[target] = ['dir', None]
            elif item.issym():
                paths[target] = ['symlink', item.linkname]
            elif item.islnk():
                paths[target] = list(paths[normalize(item.linkname)])
            elif item.isreg():
                body = tar.extractfile(item).read()
                paths[target] = ['file', hashlib.sha256(body).hexdigest(), item.mode & 0o111 != 0]
            else:
                paths[target] = ['special', None]
    conffiles = []
    with member(members, 'control.tar') as tar:
        for item in tar:
            name = posixpath.basename(item.name)
            if not item.isreg():
                continue
            body = tar.extractfile(item).read().decode('utf-8', 'surrogateescape')
            if name == 'conffiles':
                conffiles = [line.split()[-1] for line in body.splitlines() if line.strip()]
            elif name in SCRIPTS:
                scripts[name] = body
    return paths, conffiles, scripts


def script_facts(scripts):
    commands, interpreters = set(), set()
    for name, body in scripts.items():
        if name == 'triggers':
            continue
        first = body.split('\n', 1)[0]
        if first.startswith('#!'):
            interpreters.add(posixpath.basename(first[2:].split()[0]))
        if not first.startswith('#!') or posixpath.basename(first[2:].split()[0]) in ('sh', 'bash', 'dash'):
            commands |= shell_commands(body)
    return commands, interpreters


def deb_rows(workspace, task):
    workspace = Path(workspace)
    rows = []
    for record in (DEPENDENCY_ROOT, COHORT_VERIFIER_APT):
        path = workspace / record
        entry = next((r for r in json.loads(path.read_text()) if r['task'] == task), None)
        if entry is None or entry.get('status') != 'PREFETCHED':
            continue
        rows.extend({'file': str((path.parent / f['file']).resolve()), 'sha256': f['sha256']} for f in entry['files'])
    return rows


def build(workspace):
    tasks = {}
    for task in TASKS:
        paths, conffiles, executables = {}, set(), set()
        commands, interpreters, debs = set(), set(), []
        for row in deb_rows(workspace, task):
            data = Path(row['file']).read_bytes()
            if hashlib.sha256(data).hexdigest() != row['sha256']:
                raise SystemExit('frozen deb digest mismatch: ' + row['file'])
            members, files, scripts = read_deb(row['file'])
            for target, value in members.items():
                if value[0] == 'file':
                    if value[2] and posixpath.dirname(target) in BIN_DIRS:
                        executables.add(posixpath.basename(target))
                    value = value[:2]
                if paths.get(target, value) != value and value[0] != 'dir':
                    raise SystemExit('conflicting deb member ' + target)
                paths[target] = value
            conffiles.update(files)
            found, interp = script_facts(scripts)
            commands |= found
            interpreters |= interp
            debs.append(row['sha256'])
        tasks[task] = {'debs': sorted(debs), 'paths': dict(sorted(paths.items())), 'conffiles': sorted(conffiles),
                       'executables': sorted(executables), 'maintainer_commands': sorted(commands),
                       'maintainer_interpreters': sorted(interpreters)}
    return {'schema': 'lc-tb2-dig-deb-filelists/1', 'sources': [DEPENDENCY_ROOT, COHORT_VERIFIER_APT, RUNTIME_MANIFEST],
            'tasks': tasks, 'python_runtime': runtime_members(workspace)}


def runtime_members(workspace):
    """Members of the hash-pinned CPython archive below its top ``python/`` directory (Design v2 §7.5 item 4)."""
    manifest_path = Path(workspace) / RUNTIME_MANIFEST
    manifest = json.loads(manifest_path.read_text())
    archive = manifest_path.parent / manifest['file']
    if hashlib.sha256(archive.read_bytes()).hexdigest() != manifest['sha256']:
        raise SystemExit('frozen CPython archive digest mismatch')
    members = {}
    with tarfile.open(archive, 'r:gz') as tar:
        for item in tar:
            name = posixpath.normpath(item.name)
            if name == 'python':
                continue
            if not name.startswith('python/'):
                raise SystemExit('unexpected CPython archive member ' + item.name)
            relative = name[len('python/'):]
            if item.isdir():
                members[relative] = ['dir', None]
            elif item.issym():
                members[relative] = ['symlink', item.linkname]
            elif item.isreg():
                members[relative] = ['file', hashlib.sha256(tar.extractfile(item).read()).hexdigest()]
            elif item.islnk():
                members[relative] = list(members[posixpath.normpath(item.linkname)[len('python/'):]])
            else:
                raise SystemExit('special CPython archive member ' + item.name)
    return {'sha256': manifest['sha256'], 'members': dict(sorted(members.items()))}


if __name__ == '__main__':
    document = build(sys.argv[1])
    Path(sys.argv[2]).write_text(json.dumps(document, sort_keys=True, separators=(',', ':')) + '\n')

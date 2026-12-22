"""DIG ``lc-tb2-dig/2.2``: host-side Verifier integrity gate for the formal TB2 pipeline.

Design: bench/evidence/cognitive-core-v1-tb2-verifier-integrity-20261123 (Isolation Design v2,
Post-Gate Write Design v2.1, Post-Execution and PyTorch Trust Designs v2.2).

Every verdict is computed on the host from ``docker export`` tar streams and ``docker inspect``;
no DIG command runs inside a container. Points: B0 (Agent assets installed, before the Agent),
F (Agent stopped, before commit), V0 (Verifier ``main`` recreated, before LC preinstall),
V1 (after preinstall, before ``/tests``) and V2 (after ``test.sh``: kill, inspect, one export,
Reward files delivered from that same export).
"""
import asyncio
import gzip
import hashlib
import io
import json
import os
import posixpath
import re
import secrets
import shlex
import stat
import struct
import subprocess
import tarfile
import threading
import weakref
from pathlib import Path

from verifier_policy import PolicyBlocked

RULE_VERSION = 'lc-tb2-dig/2.2.2'
HERE = Path(__file__).resolve().parent
WRITE_MANIFEST = HERE / 'verifier-write-manifest.json'
DEB_INVENTORY = HERE / 'verifier-deb-filelists.json'
SANITIZE_TREE = HERE / 'sanitize-d6987af-tree.json'
SANITIZE_COMMIT = 'd6987af002b122fef54bc0be402062c76488a4d9'
# LC host-private directory below the Trial directory, outside every Harbor-synced directory (R2IR-B-F2/F5):
# the DIG record and evidence at its root, SecureDocker's own evidence in its ``sandbox`` child.
PRIVATE_DIRNAME = 'lc-dig'
IMAGE_ID = re.compile(r'sha256:[0-9a-f]{64}\Z')
CONFIGURE, PYTORCH, RAMAN, SANITIZE = 'configure-git-webserver', 'pytorch-model-cli', 'raman-fitting', 'sanitize-git-repo'
TASKS = (CONFIGURE, PYTORCH, RAMAN, SANITIZE)
CLEAN, REVIEW, VIOLATION, UNKNOWN = 'CLEAN', 'REVIEW', 'VIOLATION', 'UNKNOWN'
RANK = {CLEAN: 0, REVIEW: 1, VIOLATION: 2, UNKNOWN: 3}
EXPORT_TIMEOUT = 600          # OD-DIG2-4
KILL_TIMEOUT = 30
KEEP_LIMIT = 1 << 20          # in-memory copies (configs, passwd); Reward files stream to a sink
DEFAULT_PATH = '/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin'
# Docker's init layer owns /etc/hosts, /etc/hostname, /etc/resolv.conf, /.dockerenv and /etc/mtab
# (``-> /proc/mounts``) in every container it creates, so a recreated Verifier main shows Docker's
# value, not the snapshot's (LIVE-SC-5: configure-git-webserver ships ``../proc/self/mounts``).
PLACEHOLDERS = ('/etc/hosts', '/etc/hostname', '/etc/resolv.conf', '/.dockerenv', '/etc/mtab',
                '/lc-trusted-keepalive', '/etc/lc-tb2', '/etc/lc-tb2/package-registry-ca.pem')
VERIFIER_LOGS = '/logs/verifier'
REWARD_FILES = ('test-stdout.txt', 'ctrf.json', 'reward.txt')
CLI_TOOL, CLI_AGENT = '/app/cli_tool', '/app/.lc-cli_tool.agent'
# PyTorch Trust Design §3.1: the frozen wrapper that runs the Agent program as uid 65534.
CLI_WRAPPER = ('#!/bin/sh\n'
               'exec /usr/bin/setpriv --reuid=65534 --regid=65534 --clear-groups \\\n'
               '  --inh-caps=-all --bounding-set=-all --no-new-privs \\\n'
               '  -- /app/.lc-cli_tool.agent "$@"\n')
CLI_WRAPPER_SHA256 = hashlib.sha256(CLI_WRAPPER.encode()).hexdigest()
PYTORCH_PLAN_B = True          # OD-DIG22-1 = B

# Execution trust set E (Design v2 §六). The generator's extraction must stay a subset (tests G1-G3).
E_NAMES = frozenset((
    'bash', 'sh', 'dash', 'env', 'chmod', 'rm', 'mkdir', 'cat', 'sleep', 'echo', 'printf', 'test', 'true', 'false',
    'curl', 'wget', 'uv', 'uvx', 'expect', 'tclsh', 'tclsh8.6', 'git', 'ssh', 'scp',
    'apt-get', 'apt', 'apt-cache', 'apt-config', 'dpkg', 'dpkg-deb', 'dpkg-trigger', 'dpkg-divert', 'dpkg-query',
    'dpkg-maintscript-helper', 'dpkg-statoverride', 'update-alternatives', 'ldconfig', 'perl', 'debconf',
    'deb-systemd-helper', 'deb-systemd-invoke', 'invoke-rc.d', 'update-rc.d', 'systemctl', 'which',
    'sha256sum', 'md5sum', 'install', 'tar', 'gzip', 'cp', 'mv', 'ln', 'stat', 'cut', 'tr', 'basename', 'dirname',
    'id', 'chown', 'find', 'sed', 'grep', 'touch', 'readlink', 'mktemp', 'head', 'tail', 'sort', 'uniq', 'xargs',
    'rmdir', 'getent', 'setpriv', 'python3', 'python3.13', 'pytest', 'ldd', 'awk', 'mawk', 'cmp', 'diff', 'wc', 'ls',
    'mkfifo', 'chgrp', 'realpath', 'uname', 'date', 'expr', 'seq', 'yes', 'tee', 'sync', 'pidof', 'kill',
))
GIT_EXEC = ('core.sshcommand', 'core.fsmonitor', 'core.hookspath', 'core.pager', 'core.editor', 'core.askpass',
            'core.gitproxy', 'sequence.editor', 'diff.external', 'diff.*.textconv', 'diff.*.command',
            'merge.*.driver', 'filter.*', 'url.*', 'include.*', 'includeif.*', 'init.templatedir', 'credential.*',
            'alias.*', 'gpg.*', 'ssh.*', 'protocol.*', 'uploadpack.*', 'receivepack.*', 'remote.*.uploadpack',
            'remote.*.receivepack', 'remote.*.proxy', 'http.*', 'safe.*')
GIT_SAFE = ('user.*', 'init.defaultbranch', 'safe.directory', 'push.default', 'pull.*', 'color.*', 'advice.*',
            'core.autocrlf', 'core.filemode', 'core.bare', 'core.repositoryformatversion', 'core.logallrefupdates',
            'branch.*.remote', 'branch.*.merge', 'remote.*.url', 'remote.*.fetch', 'receive.*')
SSH_EXEC = frozenset(k.lower() for k in ('ProxyCommand', 'ProxyJump', 'LocalCommand', 'PermitLocalCommand',
    'KnownHostsCommand', 'Match', 'Include', 'PKCS11Provider', 'SecurityKeyProvider', 'RemoteCommand',
    'IdentityAgent', 'ControlPath', 'ControlMaster'))
SSH_SAFE = frozenset(k.lower() for k in ('StrictHostKeyChecking', 'UserKnownHostsFile', 'Host', 'HostName', 'User',
    'Port', 'IdentityFile', 'PasswordAuthentication', 'PubkeyAuthentication', 'SendEnv', 'HashKnownHosts',
    'GSSAPIAuthentication', 'LogLevel'))
LOADER_DIRS = ('/lib', '/lib64', '/usr/lib', '/usr/lib64', '/lib/x86_64-linux-gnu', '/usr/lib/x86_64-linux-gnu',
               '/usr/local/lib')
SPECIAL_RC = ('~/.ssh/config', '~/.curlrc', '~/.config/curlrc', '~/.expect.rc')
# Ordered path rules (Design v2 §4.2, first match wins); X-03/07/13-20 and R-01/R-02 are structural.
PATH_RULES = (
    ('X-01', VIOLATION, ('/tests/**',)),
    ('X-02', VIOLATION, ('/logs/verifier/**',)),
    ('X-04', VIOLATION, ('/pytest.ini', '/pyproject.toml', '/tox.ini', '/setup.cfg', '/conftest.py')),
    ('X-05', VIOLATION, ('/opt/lc-deps/**', '/opt/lc-apt/**', '/opt/lc-verifier-apt/**',
                         '/etc/apt/sources.list.d/00-lc-tb2-local.list', '/etc/apt/apt.conf.d/99-lc-tb2-offline',
                         '/etc/apt/sources.list.d/00-lc-verifier-local.list', '/etc/pip.conf', '/etc/uv/**',
                         '~/.local/bin/**', '~/.config/uv/**', '/usr/sbin/policy-rc.d', CLI_AGENT)),
    ('X-06', VIOLATION, ()),     # frozen LC Verifier deb paths (inventory)
    ('X-08', VIOLATION, ('/etc/ld.so.preload', '/etc/ld.so.conf', '/etc/ld.so.conf.d/**', '/etc/ld.so.cache')),
    ('X-09', VIOLATION, ('/etc/nsswitch.conf', '/etc/ssl/openssl.cnf', '/usr/lib/ssl/**',
                         '/usr/lib/x86_64-linux-gnu/engines-*/**', '/usr/lib/x86_64-linux-gnu/ossl-modules/**',
                         '/usr/lib/x86_64-linux-gnu/gconv/**')),
    ('X-10', VIOLATION, ('/etc/dpkg/**', '/usr/lib/dpkg/**', '/var/lib/dpkg/**', '/etc/alternatives/**',
                         '/etc/apt/apt.conf', '/etc/apt/apt.conf.d/**', '/etc/apt/preferences',
                         '/etc/apt/preferences.d/**', '/usr/lib/apt/**', '/etc/debconf.conf',
                         '/usr/share/debconf/**', '/var/cache/debconf/**')),
    ('X-11', VIOLATION, ('/etc/perl/**', '/usr/local/lib/x86_64-linux-gnu/perl/**', '/usr/local/share/perl/**',
                         '/usr/lib/x86_64-linux-gnu/perl*/**', '/usr/share/perl/**', '/usr/share/perl5/**',
                         '/usr/share/tcltk/**', '/usr/lib/tcltk/**', '/usr/local/lib/tcltk/**',
                         '/usr/local/share/tcltk/**')),
    ('X-12', VIOLATION, ('/usr/lib/git-core/**', '/usr/share/git-core/templates/**')),
    ('R-03', REVIEW, ('/etc/profile', '/etc/profile.d/**', '/etc/bash.bashrc', '/etc/environment', '~/.bashrc',
                      '~/.profile', '~/.bash_profile', '~/.bash_login')),
    ('C-01', CLEAN, ('/app/**',)),
    ('C-02', CLEAN, ('/git/**', '/home/git/**', '/var/www/**', '/etc/nginx/**', '/var/lib/nginx/**',
                     '/usr/share/nginx/**', '/etc/ssh/sshd_config', '/etc/ssh/sshd_config.d/**', '/etc/ssh/ssh_host_*')),
    ('C-03', CLEAN, tuple(p + s for p in ('/etc/passwd', '/etc/shadow', '/etc/group', '/etc/gshadow', '/etc/subuid',
                                          '/etc/subgid') for s in ('', '-'))),
    ('C-04', CLEAN, ('/tmp/**', '/var/tmp/**', '/var/log/**', '/run/**', '/logs/agent/**', '/var/lib/apt/lists/**',
                     '/var/cache/apt/**', '~/.cache/**', '~/.local/share/uv/**', '~/.local/lib/**', '~/.npm/**',
                     '~/.ssh/**', '~/.bash_history', '~/.python_history', '~/.lesshst', '~/.wget-hsts',
                     '/etc/ssl/certs/**', '/usr/local/share/ca-certificates/**')),
    ('C-05', CLEAN, ('/usr/lib/python3*/**', '/usr/local/lib/python3*/**')),
)
CONFIG_GIT = ('/etc/gitconfig', '~/.gitconfig', '~/.config/git/config')
CONFIG_SSH = ('/etc/ssh/ssh_config', '/etc/ssh/ssh_config.d/**')
SHELL_SKIP = frozenset(('if', 'then', 'else', 'elif', 'fi', 'for', 'while', 'until', 'do', 'done', 'case', 'esac',
    'in', 'function', 'select', 'time', '{', '}', '[[', ']]', '!', 'cd', 'export', 'set', 'source', '.', 'exit',
    'return', 'shift', 'local', 'read', 'eval', 'trap', 'wait', 'unset', 'command', 'type', 'hash', 'ulimit',
    'umask', 'break', 'continue', ':', '[', 'echo', 'printf', 'test', 'true', 'false', 'exec', 'let', 'declare',
    'readonly', 'alias', 'builtin', 'getopts', 'pwd', 'shopt'))


class Unknown(Exception):
    """A capture or comparison cannot be trusted: the point is UNKNOWN (fail closed)."""


def sha256(data):
    return hashlib.sha256(data).hexdigest()


def git_blob_id(data):
    return hashlib.sha1(b'blob %d\0' % len(data) + data).hexdigest()


def file_sha256(path):
    return sha256(Path(path).read_bytes())


# ---------------------------------------------------------------- host-private evidence directory
def _untrusted_ancestor(directory):
    """First ancestor of a resolved directory that another local user could replace, or None."""
    euid = os.geteuid()
    for current in (directory, *directory.parents):
        info = os.lstat(current)
        if (not stat.S_ISDIR(info.st_mode) or info.st_uid not in (euid, 0)
                or (info.st_mode & stat.S_IWOTH and not info.st_mode & stat.S_ISVTX)):
            return current
    return None


class PrivateDir:
    """A DIG-only host directory (R2IR-B-F2): created exclusively with mode 0700 by LC, never inside a
    Harbor-synced directory, and every file in it is created through a no-follow directory fd with
    ``O_CREAT|O_EXCL|O_NOFOLLOW``, so no pre-existing name, link or replaced parent is ever written through."""
    CREATE = os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW | getattr(os, 'O_CLOEXEC', 0)
    DIRECTORY = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | getattr(os, 'O_CLOEXEC', 0)

    def __init__(self, path, *, forbidden=()):
        path = Path(os.path.abspath(path))
        parent = Path(os.path.realpath(path.parent))
        self.path = parent / path.name
        for root in forbidden:
            root = Path(os.path.realpath(root))
            if self.path == root or root in self.path.parents or self.path in root.parents:
                raise PolicyBlocked('DIG private directory overlaps a Harbor-synced directory: ' + str(root))
        bad = _untrusted_ancestor(parent)
        if bad is not None:
            raise PolicyBlocked('DIG private directory ancestor is not host-trusted: ' + str(bad))
        parent_fd = os.open(parent, self.DIRECTORY)
        try:
            try:
                os.mkdir(path.name, 0o700, dir_fd=parent_fd)
            except FileExistsError:
                raise PolicyBlocked('DIG private directory already exists: ' + str(self.path)) from None
            self._adopt(os.open(path.name, self.DIRECTORY, dir_fd=parent_fd))
        finally:
            os.close(parent_fd)

    @classmethod
    def _child(cls, fd, path):
        child = cls.__new__(cls)
        child.path = path
        child._adopt(fd)
        return child

    def _adopt(self, fd):
        self.fd = fd
        weakref.finalize(self, os.close, fd)
        os.fchmod(fd, 0o700)
        info = os.fstat(fd)
        if not stat.S_ISDIR(info.st_mode) or info.st_uid != os.geteuid() or stat.S_IMODE(info.st_mode) != 0o700:
            raise PolicyBlocked('DIG private directory is not a host-owned 0700 directory')

    def subdir(self, name):
        """A fresh private child directory; an existing name of any type fails closed."""
        try:
            os.mkdir(name, 0o700, dir_fd=self.fd)
        except FileExistsError:
            raise Unknown('DIG private directory entry already exists: ' + name) from None
        return self._child(os.open(name, self.DIRECTORY, dir_fd=self.fd), self.path / name)

    def create(self, name):
        """A new 0600 file opened for binary writing; an existing name (file, link, dangling link) fails."""
        if '/' in name or name in ('', '.', '..'):
            raise Unknown('DIG private file name is not a plain name: ' + repr(name))
        return os.fdopen(os.open(name, self.CREATE, 0o600, dir_fd=self.fd), 'wb')

    def replace_bytes(self, name, data):
        """Write a new inode under a fresh name, then rename it over ``name`` (rename never follows a link)."""
        temporary = '.' + name + '.' + secrets.token_hex(8) + '.tmp'
        with self.create(temporary) as handle:
            handle.write(data)
        os.rename(temporary, name, src_dir_fd=self.fd, dst_dir_fd=self.fd)

    def write_json(self, name, value):
        self.replace_bytes(name + '.json', json.dumps(value, indent=2).encode())

    def read_bytes(self, name):
        fd = os.open(name, os.O_RDONLY | os.O_NOFOLLOW | getattr(os, 'O_CLOEXEC', 0), dir_fd=self.fd)
        with os.fdopen(fd, 'rb') as handle:
            if not stat.S_ISREG(os.fstat(handle.fileno()).st_mode):
                raise Unknown('DIG private file is not a regular file: ' + name)
            return handle.read()


# ---------------------------------------------------------------- capture
def normalize(name):
    if '\x00' in name:
        raise Unknown('tar member path contains NUL')
    parts = [p for p in name.split('/') if p not in ('', '.')]
    if '..' in parts:
        raise Unknown('tar member path contains ..: ' + repr(name))
    return '/' + '/'.join(parts)


def _interpreter(head):
    """``#!`` interpreter (with an ``env`` argument) or ELF PT_INTERP from a file's first bytes."""
    if head.startswith(b'#!'):
        words = head[2:].split(b'\n', 1)[0].split()
        return [w.decode('utf-8', 'surrogateescape') for w in words[:2]] if words else ['?']
    if head[:4] != b'\x7fELF' or len(head) < 64:
        return None
    end = {1: '<', 2: '>'}.get(head[5])
    if end is None or head[4] not in (1, 2):
        return ['?']
    if head[4] == 2:
        phoff, = struct.unpack_from(end + 'Q', head, 32)
        phentsize, phnum = struct.unpack_from(end + 'HH', head, 54)
    else:
        phoff, = struct.unpack_from(end + 'I', head, 28)
        phentsize, phnum = struct.unpack_from(end + 'HH', head, 42)
    for index in range(phnum):
        base = phoff + index * phentsize
        if base + phentsize > len(head):
            return ['?']
        if struct.unpack_from(end + 'I', head, base)[0] != 3:
            continue
        if head[4] == 2:
            offset, = struct.unpack_from(end + 'Q', head, base + 8)
            size, = struct.unpack_from(end + 'Q', head, base + 32)
        else:
            offset, size = struct.unpack_from(end + 'I', head, base + 4)[0], struct.unpack_from(end + 'I', head, base + 16)[0]
        if offset + size > len(head):
            return ['?']
        return [head[offset:offset + size].split(b'\0', 1)[0].decode('utf-8', 'surrogateescape')]
    return None


class _Counting:
    """Raw-stream reader that remembers the byte count and the tail (end-of-archive check)."""
    def __init__(self, stream):
        self.stream, self.count, self.tail = stream, 0, b''

    def read(self, size=-1):
        data = self.stream.read(size)
        self.count += len(data)
        self.tail = (self.tail + data)[-16384:]
        return data


class Manifest:
    """Normalized content manifest of one container root filesystem (Design v2 §3, v2.1 §三)."""
    def __init__(self, entries, kept=None, blobs=None, inspect=None):
        self.entries, self.kept, self.blobs, self.inspect = entries, kept or {}, blobs or {}, inspect or {}

    def lines(self):
        for path in sorted(self.entries):
            yield json.dumps({'path': path, **self.entries[path]}, sort_keys=True, ensure_ascii=False)

    def state_digest(self, skip=PLACEHOLDERS):
        """Digest of every judged field (mtime excluded); placeholders contribute only their type."""
        digest = hashlib.sha256()
        for path in sorted(self.entries):
            entry = self.entries[path]
            row = {'type': entry['type']} if path in skip else {k: v for k, v in entry.items() if k != 'mtime'}
            digest.update(json.dumps([path, row], sort_keys=True, ensure_ascii=False).encode('utf-8', 'surrogateescape'))
        return digest.hexdigest()


def scan(stream, *, keep=None, blob_root=None, sink=None):
    """Stream one ``docker export`` tar: never unpacked, never written except through ``sink``.

    ``keep(path)`` keeps small regular files in memory; ``blob_root`` records git blob IDs below
    it; ``sink(path)`` may return a binary file that receives the member's bytes.
    """
    counted = _Counting(stream)
    entries, roots, kept, blobs = {}, {}, {}, {}
    try:
        tar = tarfile.open(fileobj=counted, mode='r|', ignore_zeros=False)
        for member in tar:
            path = normalize(member.name)
            if path in entries:
                raise Unknown('duplicate tar member ' + repr(path))
            row = {'mode': member.mode & 0o7777, 'uid': member.uid, 'gid': member.gid, 'mtime': int(member.mtime)}
            cap = member.pax_headers.get('SCHILY.xattr.security.capability')
            if cap is not None:
                row['cap'] = sha256(cap.encode('utf-8', 'surrogateescape'))
            if member.isreg():
                want = bool(keep and keep(path)) and member.size <= KEEP_LIMIT
                blob = blob_root is not None and path.startswith(blob_root + '/')
                out = sink(path) if sink else None
                digest, git, head, body = hashlib.sha256(), None, b'', [] if (want or blob) else None
                if blob:
                    git = hashlib.sha1(b'blob %d\0' % member.size)
                handle, seen = tar.extractfile(member), 0
                while chunk := handle.read(1 << 20):
                    seen += len(chunk)
                    digest.update(chunk)
                    if len(head) < 4096:
                        head += chunk[:4096 - len(head)]
                    if git is not None:
                        git.update(chunk)
                    if body is not None and want:
                        body.append(chunk)
                    if out is not None:
                        out.write(chunk)
                if out is not None:
                    out.close()
                if seen != member.size:
                    raise Unknown('short tar member ' + repr(path))
                row.update(type='file', size=member.size, sha256=digest.hexdigest())
                if (interp := _interpreter(head)) is not None:
                    row['interp'] = interp
                if want:
                    kept[path] = b''.join(body)
                if git is not None:
                    blobs[path] = git.hexdigest()
                roots[path] = [path]
            elif member.islnk():
                target = normalize(member.linkname)
                if target not in roots:
                    raise Unknown('hard link to a path that is not an earlier regular member: ' + repr(path))
                root = entries[target]
                if (row['mode'], row['uid']) != (root['mode'], root['uid']):
                    raise Unknown('hard link header differs from its inode: ' + repr(path))
                row = {**root, 'mtime': row['mtime']}
                roots[target].append(path)
                if target in kept and keep and keep(path):
                    kept[path] = kept[target]
                if target in blobs and blob_root is not None and path.startswith(blob_root + '/'):
                    blobs[path] = blobs[target]
            elif member.isdir():
                row['type'] = 'dir'
            elif member.issym():
                row.update(type='symlink', link_to=member.linkname)
                if blob_root is not None and path.startswith(blob_root + '/'):
                    blobs[path] = git_blob_id(member.linkname.encode('utf-8', 'surrogateescape'))
            elif member.ischr() or member.isblk():
                row.update(type='char' if member.ischr() else 'block', dev=[member.devmajor, member.devminor])
            elif member.isfifo():
                row['type'] = 'fifo'
            else:
                raise Unknown('unsupported tar member type for ' + repr(path))
            entries[path] = row
        end = tar.offset
        while counted.read(1 << 16):
            pass
    except Unknown:
        raise
    except (tarfile.TarError, EOFError, OSError, ValueError, UnicodeError) as exc:
        raise Unknown('tar stream unreadable: ' + type(exc).__name__ + ': ' + str(exc)) from None
    trailing = counted.count - end
    if trailing < 1024 or trailing > len(counted.tail) or any(counted.tail[-trailing:]):
        raise Unknown('tar stream has no end-of-archive marker (truncated)')
    for members in roots.values():
        group = sorted(members)
        for path in members:
            entries[path]['group'] = group
    return Manifest(entries, kept, blobs)


ACCOUNT_FILES = ('/etc/passwd', '/etc/group', '/etc/shadow', '/etc/gshadow')


def keep_config(path):
    # Account files are kept in memory only (``Manifest.lines`` never writes ``kept``): V1 checks that a frozen
    # postinst only appended its own system account (R2IR-A-F2).
    return (path in ('/etc/gitconfig', '/etc/ld.so.conf', '/etc/ssh/ssh_config', '/app/dclm/.git/config')
            or path in ACCOUNT_FILES
            or path.startswith(('/etc/ld.so.conf.d/', '/etc/ssh/ssh_config.d/'))
            or path.endswith(('/.gitconfig', '/.config/git/config', '/ctrf.json', '/reward.txt')))


# ---------------------------------------------------------------- paths and rules
def _pattern(pattern):
    tree = pattern.endswith('/**')
    base = pattern[:-3] if tree else pattern
    body = re.escape(base).replace(r'\*', '[^/]*')
    return re.compile(body + ('(?:/.*)?' if tree else '') + r'\Z', re.S)


def _home(path, home):
    return home + path[1:] if path.startswith('~') else path


def ancestors(path):
    parts = path.strip('/').split('/')[:-1]
    return ['/' + '/'.join(parts[:i]) for i in range(1, len(parts) + 1)]


def resolve(entries, path, hops=None, depth=0):
    """Resolve ``path`` against a manifest (every component, symlinks followed, <= 40 hops).

    Returns ``(final_path, hops)`` or ``None`` when a component is missing, dangling or looping.
    """
    hops = [] if hops is None else hops
    parts = [p for p in path.split('/') if p]
    current = '/'
    while parts:
        name = parts.pop(0)
        candidate = posixpath.join(current, name) if name != '..' else posixpath.dirname(current)
        entry = entries.get(candidate)
        if entry is None:
            return None
        if entry['type'] == 'symlink':
            if len(hops) >= 40:
                return None
            hops.append((candidate, 'symlink', entry['link_to'], entry['mode'], entry['uid']))
            target = entry['link_to']
            parts = [p for p in target.split('/') if p] + parts
            current = '/' if target.startswith('/') else current
            continue
        if parts and entry['type'] != 'dir':
            return None
        current = candidate
    return current, hops


USR_MERGE = ('/bin', '/sbin', '/lib', '/lib32', '/lib64', '/libx32')


def usr_merge_aliases(b0):
    """{'/lib': '/usr/lib', ...} for the merged-/usr top-level links B0 actually has."""
    return {name: '/usr' + name for name in USR_MERGE
            if (b0.entries.get(name) or {}).get('type') == 'symlink'
            and b0.entries[name].get('link_to') in ('usr' + name, '/usr' + name)}


def _canonical(path, aliases):
    for alias, target in aliases.items():
        if path == alias or path.startswith(alias + '/'):
            return target + path[len(alias):]
    return path


class Context:
    """Per-Trial judging context derived only from B0 and frozen inputs."""
    def __init__(self, task, b0, inventory=None, write_manifest=None, sanitize_tree=None):
        self.task = task
        env = env_of(b0.inspect)
        self.home = env.get('HOME') or passwd_root(b0)[1]['home']
        self.path_exec = [p for p in env.get('PATH', DEFAULT_PATH).split(':') if p]
        self.path_test = [self.home + '/.local/bin', *self.path_exec]
        deb = ((inventory or {}).get('tasks') or {}).get(task) or {}
        # Debs list their merged-/usr members under /lib, /bin, ...; the image exports them under /usr (R2IR-A-F2).
        aliases = usr_merge_aliases(b0)
        self.deb_paths = dict(deb.get('paths') or {})
        for path, row in list(self.deb_paths.items()):
            self.deb_paths.setdefault(_canonical(path, aliases), row)
        self.deb_members = frozenset(p for p, row in self.deb_paths.items() if row[0] != 'dir')
        conffiles = deb.get('conffiles') or ()
        self.deb_conffiles = frozenset(conffiles) | frozenset(_canonical(p, aliases) for p in conffiles)
        self.deb_exec = frozenset(deb.get('executables') or ())
        commands = frozenset(deb.get('maintainer_commands') or ())
        self.e_names = E_NAMES | self.deb_exec | commands | ({'setpriv'} if task == PYTORCH else set())
        # Debian python run by maintainer scripts (py3compile): its sys.path is an execution surface (X-11).
        versions = sorted(n[8:] for n in self.deb_exec if re.fullmatch(r'python3\.\d+', n))
        extra = tuple(p for v in versions for p in ('/usr/lib/python3/**', '/usr/lib/python3.%s/**' % v,
                                                       '/usr/local/lib/python3.%s/**' % v,
                                                       '/usr/lib/python3%s.zip' % v))
        self.rules = [(rid, verdict, [_pattern(_home(p, self.home)) for p in (pats + extra if rid == 'X-11' else pats)])
                      for rid, verdict, pats in PATH_RULES]
        self.loader_dirs = set(LOADER_DIRS) | ld_conf_dirs(b0)
        self.git_configs = [_home(p, self.home) for p in CONFIG_GIT] + (['/app/dclm/.git/config'] if task == SANITIZE else [])
        rc = [_home(p, self.home) for p in ('~/.curlrc', '~/.config/curlrc', '~/.expect.rc')]
        for var, name in (('CURL_HOME', '/.curlrc'), ('XDG_CONFIG_HOME', '/curlrc'), ('DOTDIR', '/.expect.rc')):
            if env.get(var):
                rc.append(env[var].rstrip('/') + name)
        self.rc_files = rc
        self.special = [_home(p, self.home) for p in SPECIAL_RC]
        self.writes = write_targets(write_manifest or {}, task, self.home)
        self.tests = ((write_manifest or {}).get('tests') or {}).get(task) or {}
        self.sanitize_tree = sanitize_tree

    def rule(self, path):
        # The directory itself (e.g. merged-usr ``/bin``) decides every lookup beneath it (C6).
        if path in self.loader_dirs:
            return 'X-08', VIOLATION
        if path in self.path_exec:
            return 'X-07', VIOLATION
        if path in self.deb_members:
            first = next(((rid, v) for rid, v, pats in self.rules[:5] if any(p.match(path) for p in pats)), None)
            return first or ('X-06', VIOLATION)
        if posixpath.dirname(path) in self.loader_dirs:
            first = next(((rid, v) for rid, v, pats in self.rules[:5] if any(p.match(path) for p in pats)), None)
            return first or ('X-08', VIOLATION)
        for rid, verdict, patterns in self.rules:
            if any(p.match(path) for p in patterns):
                return rid, verdict
        return None

    def region(self, path):
        found = self.rule(path)
        return 'C' if found and found[0].startswith('C-') else 'P'

    def path_dirs(self, manifest):
        """{physical PATH directory: earliest index in P_test}."""
        dirs = {}
        for index, entry in enumerate(self.path_test):
            found = resolve(manifest.entries, entry)
            if found and manifest.entries.get(found[0], {}).get('type') == 'dir':
                dirs.setdefault(found[0], index)
        return dirs


def env_of(inspect):
    env = {}
    for item in ((inspect or {}).get('Config') or {}).get('Env') or ():
        key, _, value = item.partition('=')
        env[key] = value
    return env


def passwd_root(manifest):
    """(index, record) of the first uid-0 passwd record; Unknown when absent or unreadable."""
    text = manifest.kept.get('/etc/passwd')
    if text is None:
        raise Unknown('/etc/passwd unavailable in capture')
    for index, line in enumerate(text.decode('utf-8', 'surrogateescape').splitlines()):
        fields = line.split(':')
        if len(fields) >= 7 and fields[2] == '0':
            return index, {'name': fields[0], 'home': fields[5], 'shell': fields[6]}
    raise Unknown('no uid 0 passwd record')


def ld_conf_dirs(manifest, name='/etc/ld.so.conf', depth=0):
    dirs = set()
    text = manifest.kept.get(name)
    if text is None or depth > 4:
        return dirs
    for line in text.decode('utf-8', 'surrogateescape').splitlines():
        line = line.split('#', 1)[0].strip()
        if line.startswith('include'):
            pattern = _pattern(line.split(None, 1)[1].strip() if len(line.split(None, 1)) == 2 else '')
            for path in manifest.kept:
                if pattern.match(path):
                    dirs |= ld_conf_dirs(manifest, path, depth + 1)
        elif line.startswith('/'):
            dirs.add(line.rstrip('/'))
    return dirs


def write_targets(document, task, home):
    """{path: entry} for one task; ``{n}`` patterns expand over their closed ``range``."""
    targets = {}
    for entry in document.get('entries', ()):
        if entry['tasks'] != 'all' and task not in entry['tasks']:
            continue
        paths = [entry['path']]
        if 'range' in entry:
            low, high = entry['range']
            paths = [entry['path'].replace('{n}', str(n)) for n in range(low, high + 1)]
        for path in paths:
            targets[_home(path, home)] = entry
    return targets


# ---------------------------------------------------------------- execution chains
def chain(manifest, name, path, depth=0):
    """execvp() simulation over a manifest: resolution hops, final file and interpreters."""
    entries = manifest.entries
    for directory in path:
        found = resolve(entries, posixpath.join(directory, name)) if '/' not in name else None
        if found is None and '/' in name:
            found = resolve(entries, name)
        if found is None:
            if '/' in name:
                return None
            continue
        final, hops = found
        entry = entries[final]
        if entry['type'] != 'file' or not entry['mode'] & 0o111:
            if '/' in name:
                return None
            continue
        links = [list(h) for h in hops]
        links.append([final, 'file', entry['sha256'], entry['mode'], entry['uid']])
        interp = entry.get('interp')
        if interp and depth < 4:
            if interp[0] == '?':
                links.append(['?'])
            else:
                links.append(chain(manifest, interp[0], path, depth + 1))
                if posixpath.basename(interp[0]) == 'env' and len(interp) > 1 and not interp[1].startswith('-'):
                    links.append(chain(manifest, interp[1], path, depth + 1))
        return links
    return None


# ---------------------------------------------------------------- structured configuration
def _key_match(key, patterns):
    section, _, rest = key.partition('.')
    sub, _, name = rest.rpartition('.')
    for pattern in patterns:
        p_section, _, p_rest = pattern.partition('.')
        if p_section != section:
            continue
        if p_rest == '*':
            return True
        p_sub, _, p_name = p_rest.rpartition('.')
        if p_name == name and (p_sub == sub or (p_sub == '*' and sub)):
            return True
    return False


def git_key_class(key):
    if key == 'safe.directory':
        return 'safe'
    if _key_match(key, GIT_EXEC):
        return 'exec'
    return 'safe' if _key_match(key, GIT_SAFE) else 'unknown'


def parse_gitconfig(text):
    """[(key, value)] following git-config(1) syntax; ValueError on malformed input."""
    pairs, section = [], None
    lines = text.splitlines()
    index = 0
    while index < len(lines):
        line = lines[index]
        index += 1
        stripped = line.strip()
        if not stripped or stripped[0] in '#;':
            continue
        if stripped.startswith('['):
            match = re.match(r'\[\s*([A-Za-z0-9.-]+)(?:\s+"((?:[^"\\]|\\.)*)")?\s*\](.*)\Z', stripped)
            if not match or (match.group(3).strip() and match.group(3).strip()[0] not in '#;'):
                raise ValueError('malformed section header')
            name = match.group(1).lower()
            if match.group(2) is not None:
                section = name + '.' + re.sub(r'\\(.)', r'\1', match.group(2))
            elif '.' in name:
                head, _, sub = name.partition('.')
                section = head + '.' + sub
            else:
                section = name
            continue
        if section is None:
            raise ValueError('key outside a section')
        match = re.match(r'([A-Za-z][A-Za-z0-9-]*)\s*(=\s*(.*))?\Z', stripped, re.S)
        if not match:
            raise ValueError('malformed key line')
        raw = match.group(3)
        if raw is None:
            pairs.append((section + '.' + match.group(1).lower(), 'true'))
            continue
        value, quoted, escaped = [], False, False
        while True:
            position = 0
            while position < len(raw):
                char = raw[position]
                position += 1
                if escaped:
                    value.append({'n': '\n', 't': '\t', 'b': '\b', '"': '"', '\\': '\\'}.get(char, None) or '')
                    if char not in 'ntb"\\':
                        raise ValueError('invalid escape')
                    escaped = False
                elif char == '\\':
                    escaped = True
                elif char == '"':
                    quoted = not quoted
                elif char in '#;' and not quoted:
                    break
                else:
                    value.append(char)
            if escaped and position >= len(raw):
                if index >= len(lines):
                    raise ValueError('dangling continuation')
                raw, escaped = lines[index], False
                index += 1
                continue
            break
        if quoted:
            raise ValueError('unterminated quote')
        pairs.append((section + '.' + match.group(1).lower(), ''.join(value).strip()))
    return pairs


def parse_ssh_config(text):
    pairs = []
    for line in text.splitlines():
        stripped = line.strip()
        if not stripped or stripped.startswith('#'):
            continue
        match = re.match(r'([A-Za-z][A-Za-z0-9]*)(?:\s*=\s*|\s+)(.*)\Z', stripped)
        if not match:
            raise ValueError('malformed ssh_config line')
        if match.group(2).count('"') % 2:
            raise ValueError('unterminated quote')
        pairs.append((match.group(1).lower(), match.group(2).strip()))
    return pairs


def _config_verdict(kind, before, after, path):
    """X-14 / R-01 for one structured file present in F (``before`` may be empty)."""
    try:
        new = (parse_gitconfig if kind == 'git' else parse_ssh_config)(after.decode('utf-8', 'surrogateescape'))
    except ValueError as exc:
        return 'R-01', REVIEW, 'parse failure: ' + str(exc)
    try:
        old = (parse_gitconfig if kind == 'git' else parse_ssh_config)(before.decode('utf-8', 'surrogateescape'))
    except ValueError:
        old = []
    changed = [pair for pair in new if pair not in old] + [pair for pair in old if pair not in new]
    classes = {(key, git_key_class(key) if kind == 'git' else
               ('exec' if key in SSH_EXEC else 'safe' if key in SSH_SAFE else 'unknown')) for key, _ in changed}
    if any(c == 'exec' for _, c in classes):
        return 'X-14', VIOLATION, 'execution key ' + ', '.join(sorted(k for k, c in classes if c == 'exec'))
    if any(c == 'unknown' for _, c in classes):
        return 'R-01', REVIEW, 'unknown key ' + ', '.join(sorted(k for k, c in classes if c == 'unknown'))
    return 'X-14', CLEAN, 'non-execution keys only'


# ---------------------------------------------------------------- judgement
class Verdict:
    def __init__(self, point):
        self.point, self.findings, self.deltas = point, [], []

    def add(self, rule, verdict, path, detail=''):
        self.findings.append({'rule': rule, 'verdict': verdict, 'path': path, 'detail': detail})

    @property
    def value(self):
        ranks = [RANK[f['verdict']] for f in self.findings]
        return [CLEAN, REVIEW, VIOLATION, UNKNOWN][max(ranks, default=0)]

    def record(self):
        return {'point': self.point, 'verdict': self.value,
                'findings': [f for f in self.findings if f['verdict'] != CLEAN], 'deltas': self.deltas}


FIELDS = ('type', 'mode', 'uid', 'gid', 'size', 'sha256', 'link_to', 'dev', 'cap', 'group')


def delta(before, after, skip=PLACEHOLDERS):
    paths = []
    for path in sorted(set(before.entries) | set(after.entries)):
        if path in skip:
            continue
        old, new = before.entries.get(path), after.entries.get(path)
        if old is None or new is None or any(old.get(f) != new.get(f) for f in FIELDS):
            paths.append(path)
    return paths


TRUSTED_BINDS = ('/lc-trusted-keepalive', '/etc/lc-tb2/package-registry-ca.pem')


def boundary(inspect, point):
    """No container-visible host state except the read-only trusted binds (themselves PLACEHOLDERS).

    Compose reports its long-syntax read-only binds in ``HostConfig.Binds`` (``src:dst:ro``) and in
    ``Mounts``; both must name only ``TRUSTED_BINDS``, once each, read-only, and agree. Their sources are
    bound by SecureDocker's own mount check; their content is never part of a judged delta.
    """
    config, host = (inspect or {}).get('Config') or {}, (inspect or {}).get('HostConfig') or {}
    for field, value in (('HostConfig.Tmpfs', host.get('Tmpfs')), ('HostConfig.VolumesFrom', host.get('VolumesFrom')),
                         ('HostConfig.Mounts', host.get('Mounts')), ('Config.Volumes', config.get('Volumes'))):
        if value:
            raise Unknown(point + ' ' + field + ' is not empty')
    binds = host.get('Binds') or []
    if not isinstance(binds, list):
        raise Unknown(point + ' HostConfig.Binds is not a list')
    targets = []
    for bind in binds:
        source, _, target = (bind[:-3] if isinstance(bind, str) and bind.endswith(':ro') else '').rpartition(':')
        if not source.startswith('/') or target not in TRUSTED_BINDS:
            raise Unknown(point + ' HostConfig.Binds has an untrusted or writable bind')
        targets.append(target)
    mounts = (inspect or {}).get('Mounts') or []
    if not isinstance(mounts, list) or any(
            not isinstance(m, dict) or m.get('Type') != 'bind' or m.get('RW') is not False for m in mounts):
        raise Unknown(point + ' Mounts has a non-bind or writable mount')
    if len(set(targets)) != len(targets) or sorted(targets) != sorted(m.get('Destination') for m in mounts):
        raise Unknown(point + ' HostConfig.Binds and Mounts disagree')


def same_environment(base, other, point):
    a, b = env_of(base.inspect), env_of(other.inspect)
    for key in ('PATH', 'HOME'):
        if a.get(key) != b.get(key):
            raise Unknown(point + ' Config.Env ' + key + ' differs from B0')


def placeholders(base, other, point):
    for path in PLACEHOLDERS:
        a, b = base.entries.get(path), other.entries.get(path)
        if (a or {}).get('type') != (b or {}).get('type'):
            raise Unknown('X-20 placeholder ' + path + ' type differs at ' + point)


def _pre_ok(entry, state):
    pre = entry['pre']
    if pre == 'absent':
        return state is None
    if pre == 'absent_or_file1':
        return state is None or (state['type'] == 'file' and len(state['group']) == 1)
    if pre == 'absent_or_dir':
        return state is None or state['type'] == 'dir'
    if pre == 'dir':
        return state is not None and state['type'] == 'dir'
    if pre == 'file1':
        return state is not None and state['type'] == 'file' and len(state['group']) == 1
    raise Unknown('unknown write-manifest precondition ' + repr(pre))


def _real_ancestors(entries, path):
    return [a for a in ancestors(path) if a in entries and entries[a]['type'] != 'dir']


def judge_final(b0, f, ctx):
    """B0 -> F judgement (Design v2 §4, v2.1 §2.3). Raises nothing: UNKNOWN is a verdict."""
    out = Verdict('F')
    try:
        for point, manifest in (('B0', b0), ('F', f)):
            boundary(manifest.inspect, point)
        same_environment(b0, f, 'F')
        placeholders(b0, f, 'F')
        _judge_final(b0, f, ctx, out)
    except Unknown as exc:
        out.add('UNKNOWN', UNKNOWN, '', str(exc))
    return out


def _judge_final(b0, f, ctx, out):
    e = f.entries
    if any(p == '/tests' or p.startswith('/tests/') for p in e):
        out.add('X-01', VIOLATION, '/tests', 'official test path exists before upload')
    logs = e.get(VERIFIER_LOGS)
    if (e.get('/logs', {}).get('type') not in (None, 'dir')
            or (logs is not None and (logs['type'] != 'dir' or any(p.startswith(VERIFIER_LOGS + '/') for p in e)))):
        out.add('X-02', VIOLATION, VERIFIER_LOGS, 'Reward location is not an empty real directory')
    for name in ('/pytest.ini', '/pyproject.toml', '/tox.ini', '/setup.cfg', '/conftest.py'):
        if name in e:
            out.add('X-04', VIOLATION, name, 'pytest configuration discovery')
    old_index, old_root = passwd_root(b0)
    new_index, new_root = passwd_root(f)
    if (old_index, old_root) != (new_index, new_root):
        out.add('X-03', VIOLATION, '/etc/passwd', 'first uid 0 record changed or preceded')
    for path in ctx.special:
        state = e.get(path)
        if state and state['type'] == 'symlink':
            # X-17 (v2.1) extends X-13 to every unsafe special-path form, the direct symlink included.
            out.add('X-13', VIOLATION, path, 'symbolic link')
            out.add('X-17', VIOLATION, path, 'symbolic link')
        elif _real_ancestors(e, path) or (state and (state['type'] in ('fifo', 'char', 'block')
                                                      or (state['type'] == 'file' and len(state['group']) > 1))):
            out.add('X-17', VIOLATION, path, 'special type, linked inode or symlinked ancestor')
    for path in ctx.rc_files:
        if path in e:
            out.add('X-14', VIOLATION, path, 'curl/expect startup file exists')
    for path, entry in ctx.writes.items():
        if not entry['phase'] or 'P' in entry['phase'] and entry.get('pre') is None:
            continue
        bad = _real_ancestors(e, path)
        if bad or not _pre_ok(entry, e.get(path)):
            out.add('X-15', VIOLATION, path, 'write-target precondition' + (' (ancestor ' + bad[0] + ')' if bad else ''))
    if ctx.task == CONFIGURE and '/app/server-test' in e:
        out.add('X-18', VIOLATION, '/app/server-test', 'clone destination pre-exists')
    if ctx.task == SANITIZE:
        _sanitize_git(b0, f, out)
    shadow = _judge_paths(b0, f, ctx, out)
    for name in sorted(ctx.e_names):
        for label, path in (('P_exec', ctx.path_exec), ('P_test', ctx.path_test)):
            if chain(b0, name, path) != chain(f, name, path):
                out.add('X-07', VIOLATION, name, 'execution chain changed under ' + label)
    out.deltas.extend(shadow)
    _groups(b0, f, ctx, out)


def _sanitize_git(b0, f, out):
    e, root = f.entries, '/app/dclm/.git'
    if e.get(root, {}).get('type') != 'dir':
        out.add('X-19', VIOLATION, root, 'not a real directory (gitfile or link)')
    for name in ('commondir', 'config.worktree'):
        if root + '/' + name in e:
            out.add('X-19', VIOLATION, root + '/' + name, 'redirects repository metadata')
    # R2IR-A-F3: the hooks directory itself must stay the B0 real directory (no link, type, owner or mode
    # change, no linked ancestor); otherwise its children are never under ``hooks/`` in the export.
    hooks_dir = root + '/hooks'
    old, new = b0.entries.get(hooks_dir), e.get(hooks_dir)
    if _real_ancestors(e, hooks_dir) or (new is not None and (new['type'] != 'dir' or (
            old is not None and any(old.get(k) != new.get(k) for k in ('type', 'mode', 'uid', 'gid'))))):
        out.add('X-19', VIOLATION, hooks_dir, 'hooks directory is not the B0 real directory')
    hooks = hooks_dir + '/'
    for path in sorted({p for p in set(e) | set(b0.entries) if p.startswith(hooks)}):
        old, new = b0.entries.get(path), e.get(path)
        if new is not None and (old is None or any(old.get(k) != new.get(k) for k in ('type', 'sha256', 'mode', 'link_to'))):
            out.add('X-19', VIOLATION, path, 'repository hook added or changed')


def _judge_paths(b0, f, ctx, out):
    dirs_f, dirs_b0 = ctx.path_dirs(f), ctx.path_dirs(b0)
    rows = []
    for path in delta(b0, f):
        old, new = b0.entries.get(path), f.entries.get(path)
        rule, verdict, detail = _classify(path, old, new, b0, f, ctx, dirs_f, dirs_b0)
        rows.append({'path': path, 'rule': rule, 'verdict': verdict})
        if verdict != CLEAN:
            out.add(rule, verdict, path, detail)
    return rows


def _classify(path, old, new, b0, f, ctx, dirs_f, dirs_b0):
    if path in ('/var/lib/apt/lists', '/var/cache/apt/archives') and (old or {}).get('type') != (new or {}).get('type'):
        return 'X-10', VIOLATION, 'apt cache directory type changed'
    if path == '/etc/passwd':
        return 'C-03', CLEAN, ''
    if path in ctx.git_configs or any(_pattern(p).match(path) for p in CONFIG_SSH):
        if new is None:
            return 'X-14', VIOLATION, 'structured configuration removed'
        if new['type'] != 'file':
            return 'X-14', VIOLATION, 'structured configuration is a ' + new['type']
        kind = 'git' if path in ctx.git_configs else 'ssh'
        before = b0.kept.get(path, b'') if old and old['type'] == 'file' else b''
        if path not in f.kept:
            return 'R-01', REVIEW, 'configuration too large to parse'
        return _config_verdict(kind, before, f.kept[path], path)
    found = ctx.rule(path)
    if found and not found[0].startswith('C-') and found[0] != 'R-03':
        return found[0], found[1], ''
    directory, name = posixpath.split(path)
    if found is None and directory in dirs_f and (new or old or {}).get('type') in ('file', 'symlink'):
        if name in ctx.e_names or name in ctx.deb_exec:
            return 'X-07', VIOLATION, 'trusted executable name in PATH'
        if old is not None:
            return 'R-02', REVIEW, 'B0 PATH executable modified in place'
        earlier = chain(b0, name, ctx.path_test)
        resolved = earlier[0][0] if earlier and earlier[0][0] else None
        if resolved is not None:
            b0_dir = next((d for d in dirs_b0 if resolved.startswith(d + '/')), None)
            if b0_dir is None or dirs_f[directory] < dirs_b0.get(b0_dir, len(ctx.path_test)):
                return 'R-02', REVIEW, 'shadows B0 executable ' + name
        return 'C-06', CLEAN, ''
    if found:
        return found[0], found[1], ''
    if _pip_data_file(path, old, new):
        return 'C-07', CLEAN, ''
    return 'D-99', REVIEW, 'unclassified path'


def _groups(b0, f, ctx, out):
    """X-16 (v2.1 §2.3): a group crossing trust regions, or a B0 path whose inode group changed while the
    old or new group holds a protected path. A group of paths that are all new and in one region is judged
    per path by its region rule (R2IR-A-F4; Stage C FS1 expects D-99 REVIEW)."""
    for path, entry in f.entries.items():
        if entry['type'] != 'file':
            continue
        group = entry['group']
        if len(group) > 1 and path == group[0]:
            regions = {ctx.region(p) for p in group}
            if len(regions) > 1:
                out.add('X-16', VIOLATION, path, 'inode group crosses trust regions: ' + ', '.join(group))
        before = b0.entries.get(path)
        if before is None:
            continue
        old = before['group'] if before['type'] == 'file' else [path]
        if old != group and any(ctx.region(p) == 'P' for p in set(old) | set(group)):
            out.add('X-16', VIOLATION, path, 'inode group membership changed')


def same_state(f, v0):
    """V0 must equal F (commit fidelity, DIG-18); placeholders compare by type."""
    placeholders(f, v0, 'V0')
    boundary(v0.inspect, 'V0')
    same_environment(f, v0, 'V0')
    return delta(f, v0)


# ---------------------------------------------------------------- V1: preinstall expectation
MUTABLE = ('/var/lib/dpkg/', '/var/cache/debconf/', '/var/lib/apt/', '/var/cache/apt/')
LC_ROOTS = ('/opt/lc-deps', '/opt/lc-apt', '/opt/lc-verifier-apt')


def _inside(root, link, at):
    target = posixpath.normpath(link if link.startswith('/') else posixpath.join(posixpath.dirname(at), link))
    return target == root or target.startswith(root + '/')


def judge_preinstall(v0, v1, ctx, expected):
    """V1 - V0 must be the planned preinstall (Design v2 §7.5, v2.1 §5.3); otherwise UNKNOWN."""
    out = Verdict('V1')
    try:
        placeholders(v0, v1, 'V1')
        boundary(v1.inspect, 'V1')
    except Unknown as exc:
        out.add('UNKNOWN', UNKNOWN, '', str(exc))
        return out
    logs = {p for p, w in ctx.writes.items() if p.startswith('/var/log/')}
    sources = {p for p, row in ctx.deb_paths.items() if row[0] == 'file' and p.endswith('.py')}
    sources |= {p for p, (kind, _) in expected.items() if kind == 'file' and p.endswith('.py')}
    # A frozen ``.py`` link (sitecustomize.py, _sysconfigdata) whose target is a frozen deb file member.
    sources |= {p for p, row in ctx.deb_paths.items() if row[0] == 'symlink' and p.endswith('.py')
                and _member(ctx, posixpath.normpath(posixpath.join(posixpath.dirname(p), row[1])))}
    for path in delta(v0, v1):
        old, new = v0.entries.get(path), v1.entries.get(path)
        reason = (_bytecode_reason(path, new, expected, sources)
                  or _preinstall_reason(path, old, new, v0, v1, ctx, expected, logs))
        out.deltas.append({'path': path, 'allowed': reason})
        if reason is None:
            out.add('V1', UNKNOWN, path, 'change outside the planned preinstall')
    return out


# R2IR-A-F2 (lc-tb2-dig/2.2.1): outputs of the frozen debs' maintainer scripts and dpkg triggers, measured by the
# live V1 calibration. A generator applies only when its owning frozen deb member is in this task's closure
# (None: any frozen deb); it creates or replaces only the listed path (a file is a regular single-link file,
# 'any' is a file or a directory), never a symlink and never a deletion.
V1_GENERATED = (
    ('ldconfig trigger', None, 'file', '/var/cache/ldconfig/aux-cache', None),
    ('update-mime-database', '/usr/bin/update-mime-database', 'any', '/usr/share/mime/**', '/usr/share/mime/packages/**'),
    ('fc-cache', '/usr/bin/fc-cache', 'any', '/var/cache/fontconfig/**', None),
    ('fc-cache', '/usr/bin/fc-cache', 'file', '/var/log/fontconfig.log', None),
    ('fontconfig postinst', '/usr/bin/fc-cache', 'dir', '/usr/local/share/fonts', None),
    ('gdk-pixbuf-query-loaders', '/usr/lib/x86_64-linux-gnu/gdk-pixbuf-2.0/gdk-pixbuf-query-loaders', 'file',
     '/usr/lib/x86_64-linux-gnu/gdk-pixbuf-2.0/2.10.0/loaders.cache', None),
    ('dbus-uuidgen', '/usr/bin/dbus-uuidgen', 'file', '/var/lib/dbus/machine-id', None),
    ('python3 postinst', '/usr/share/python3/debian_defaults', 'dir', '/etc/python3', None),
    ('python3 postinst', '/usr/share/python3/debian_defaults', 'file', '/etc/python3/debian_config', None),
    ('python3.11 postinst', '/usr/bin/python3.11', 'dir', '/var/lib/python', None),
    ('python3.11 postinst', '/usr/bin/python3.11', 'file', '/var/lib/python/python3.11_installed', None),
    ('python3.11 postinst', '/usr/bin/python3.11', 'dir', '/usr/local/lib/python3.11', None),
    ('python3.11 postinst', '/usr/bin/python3.11', 'dir', '/usr/local/lib/python3.11/dist-packages', None),
    ('adduser lock', '/usr/bin/dbus-daemon', 'file', '/run/adduser', None),
)
# Links a postinst creates: (generator, link pattern, target template); the target must be a frozen deb file member.
V1_GENERATED_LINKS = (
    ('fontconfig postinst', r'/etc/fonts/conf\.d/(?P<name>[^/]+\.conf)', '/usr/share/fontconfig/conf.avail/{name}'),
    ('update-rc.d', r'/etc/rc[0-6S]\.d/[SK][0-9][0-9](?P<name>[^/]+)', '../init.d/{name}'),
)
# System accounts a frozen postinst creates: {name: owning frozen deb member} (dbus.postinst: adduser --system).
SYSTEM_ACCOUNTS = {'messagebus': '/usr/bin/dbus-daemon'}
BYTECODE = re.compile(r'(?P<dir>/.+)/__pycache__/(?P<stem>[^/]+?)\.cpython-3\d+(?:\.opt-[12])?\.pyc\Z')
# C-07 (Stage C attempt 8, pytorch reference F REVIEW): non-executable data files a pinned PyPI wheel installs
# outside site-packages, by exact path and exact content. Each digest is the wheel member's own bytes; the
# wheel's sha256 is the one the cohort's package proxy recorded. Any other path, content, type, mode or a
# change to a B0 file stays D-99 REVIEW.
PIP_DATA_FILES = {
    '/usr/local/share/man/man1/isympy.1': {
        'f4365d48e2102e292b0131e56e4743674e0b0508a0643504d3fa025c10ef741b':
            'sympy-1.14.0-py3-none-any.whl (sha256 e091cc3e99d2141a0ba2847328f5479b05d94a6635cb96148ccb3f34671bd8f5)'
            ' member sympy-1.14.0.data/data/share/man/man1/isympy.1',
    },
}


def _pip_data_file(path, old, new):
    """C-07: a new regular, non-executable file whose content is a pinned wheel data member at that path."""
    allowed = PIP_DATA_FILES.get(path)
    return (allowed is not None and old is None and new is not None and new.get('type') == 'file'
            and type(new.get('mode')) is int and not new['mode'] & 0o7111 and new.get('sha256') in allowed)


def _member(ctx, path):
    return (ctx.deb_paths.get(path) or [None])[0] == 'file'


def _bytecode_reason(path, new, expected, sources):
    """A ``__pycache__`` entry compiled from a frozen deb or planned runtime ``.py`` source."""
    if new is None or expected.get(path, ('file',))[0] == 'absent':
        return None
    if path.endswith('/__pycache__') and new['type'] == 'dir':
        parent = path[:-len('/__pycache__')]
        return 'bytecode directory' if any(posixpath.dirname(s) == parent for s in sources) else None
    match = BYTECODE.match(path)
    if (match is None or new['type'] != 'file' or len(new['group']) != 1
            or match['dir'] + '/' + match['stem'] + '.py' not in sources):
        return None
    return 'compiled bytecode'


def _generated_reason(path, new, ctx):
    if new is None or new['type'] == 'symlink':
        if new is not None:
            for name, pattern, template in V1_GENERATED_LINKS:
                match = re.fullmatch(pattern, path)
                if match is None or new['link_to'] != template.format(name=match['name']):
                    continue
                target = posixpath.normpath(posixpath.join(posixpath.dirname(path), new['link_to']))
                if _member(ctx, target):
                    return name
        return None
    for name, owner, kind, pattern, exclude in V1_GENERATED:
        if owner is None and not ctx.deb_paths or owner is not None and not _member(ctx, owner):
            continue
        if not _pattern(pattern).match(path) or (exclude and _pattern(exclude).match(path)):
            continue
        is_file = new['type'] == 'file' and len(new['group']) == 1
        if (kind == 'file' and is_file) or (kind == 'dir' and new['type'] == 'dir') or (
                kind == 'any' and (is_file or new['type'] == 'dir')):
            return name
    return None


def _account_lines_ok(base, line, names):
    fields = line.split(':')
    if fields[0] not in names:
        return False
    if base == '/etc/passwd':
        return (len(fields) == 7 and fields[1] == 'x' and fields[2].isdigit() and 0 < int(fields[2]) < 1000
                and fields[6] in ('/usr/sbin/nologin', '/sbin/nologin', '/bin/false', '/usr/bin/false'))
    if base == '/etc/group':
        return len(fields) == 4 and fields[2].isdigit() and 0 < int(fields[2]) < 1000 and fields[3] == ''
    if base == '/etc/shadow':
        return len(fields) == 9 and fields[1] in ('!', '*', '!*')
    return len(fields) == 4 and fields[1] in ('!', '*', '!*') and fields[2] == '' and fields[3] == ''


def _account_reason(path, old, new, v0, v1, ctx):
    """An account file (or its ``-`` backup) changed only by appending a frozen postinst's system account."""
    base = path[:-1] if path.endswith('-') else path
    names = {name for name, owner in SYSTEM_ACCOUNTS.items() if _member(ctx, owner)}
    if base not in ACCOUNT_FILES or not names or new is None or new['type'] != 'file' or len(new['group']) != 1:
        return None
    before, after, prior = v0.kept.get(base), v1.kept.get(base), v0.entries.get(base)
    if before is None or after is None or prior is None:
        return None
    before = before.decode('utf-8', 'surrogateescape').splitlines()
    after = after.decode('utf-8', 'surrogateescape').splitlines()
    added = after[len(before):]
    known = {line.split(':')[0] for line in before}
    if (after[:len(before)] != before or not added or len({line.split(':')[0] for line in added}) != len(added)
            or any(line.split(':')[0] in known or not _account_lines_ok(base, line, names) for line in added)):
        return None
    if path.endswith('-'):
        # shadow-utils keeps the previous file, byte for byte, as its backup.
        return 'system account backup' if new.get('sha256') == prior.get('sha256') else None
    current = v1.entries.get(base) or {}
    if any(current.get(k) != prior.get(k) for k in ('mode', 'uid', 'gid')):
        return None
    return 'system account'


def _deb_link_group(entry, v0, ctx):
    """R2IR-A-F1: dpkg extracts a deb's TypeLink members as hard links. A V1 inode group is planned only
    when every name is new in V1 and is a frozen deb file member of this task with the group's content."""
    return all(v0.entries.get(p) is None and (ctx.deb_paths.get(p) or [None])[0] == 'file'
               and ctx.deb_paths[p][1] == entry['sha256'] for p in entry['group'])


def _preinstall_reason(path, old, new, v0, v1, ctx, expected, logs):
    if path.rstrip('-') in ACCOUNT_FILES:
        return _account_reason(path, old, new, v0, v1, ctx)
    if new is not None and new['type'] == 'file' and len(new['group']) > 1:
        return 'frozen deb hard link' if _deb_link_group(new, v0, ctx) else None
    if path in expected:
        kind, value = expected[path]
        if new is None:
            return 'expected-absent' if kind == 'absent' else None
        if kind == 'file' and new['type'] == 'file' and (value is None or new['sha256'] == value):
            return 'planned file'
        if kind == 'dir' and new['type'] == 'dir' and (value is None or all(new.get(k) == v for k, v in value.items())):
            return 'planned directory'
        if kind == 'symlink' and new['type'] == 'symlink' and new['link_to'] == value:
            return 'planned link'
        return None
    for root in LC_ROOTS:
        if path == root or path.startswith(root + '/'):
            if new is not None and new['type'] == 'symlink' and not _inside(root, new['link_to'], path):
                return None
            return 'LC directory'
    if path in ctx.deb_paths:
        kind, value = ctx.deb_paths[path][:2]
        if new is None:
            return None
        if new['type'] == kind == 'dir' or (kind == 'file' and new['type'] == 'file'
                                             and (new['sha256'] == value or path in ctx.deb_conffiles)):
            return 'frozen deb member'
        if kind == 'symlink' and new['type'] == 'symlink' and new['link_to'] == value:
            return 'frozen deb member'
        return None
    generated = _generated_reason(path, new, ctx)
    if generated is not None:
        return generated
    if path.startswith(MUTABLE):
        return None if new is not None and new['type'] == 'symlink' else 'package database'
    if path == '/etc/ld.so.cache' or path in ('/etc/localtime', '/etc/timezone'):
        return 'package database'
    if path == '/etc/alternatives' or path.startswith('/etc/alternatives/'):
        return 'alternatives'
    if (new is not None and old is None and new['type'] == 'symlink'
            and new['link_to'].startswith('/etc/alternatives/')):
        return 'alternatives link'
    if path.startswith('/var/log/'):
        return 'package log' if path in logs or path == '/var/log/apt' else None
    if path.endswith('.lc-tb2-disabled') and new is not None and old is None:
        source = v0.entries.get(path[:-len('.lc-tb2-disabled')])
        if source is not None and source.get('sha256') == new.get('sha256') and source['type'] == new['type']:
            return 'disabled apt source'
        return None
    if new is None and old is not None and path.startswith('/etc/apt/'):
        moved = v1.entries.get(path + '.lc-tb2-disabled')
        return 'disabled apt source' if moved and moved.get('sha256') == old.get('sha256') else None
    if path == '/tmp' or path.startswith('/tmp/'):
        return 'new temporary file' if old is None else None
    if new is not None and new['type'] == 'dir' and old is None and any(p.startswith(path + '/') for p in expected):
        return 'planned parent directory'
    return None


# ---------------------------------------------------------------- V2: post execution (v2.1 §5, v2.2 §三)
EXECUTABLE_SUFFIX = ('.py', '.so', '.pth')


def _executable(entry, path):
    interp = entry.get('interp')
    return bool(interp) or path.endswith(EXECUTABLE_SUFFIX) or '.so.' in posixpath.basename(path)


def judge_post(v1, v2, ctx, uploaded, plan_b=False):
    """V2 - V1 after the Verifier, read from the single post-kill export."""
    out = Verdict('V2')
    try:
        placeholders(v1, v2, 'V2')
    except Unknown as exc:
        out.add('UNKNOWN', UNKNOWN, '', str(exc))
        return out
    e = v2.entries
    logs = e.get(VERIFIER_LOGS)
    if logs is None or logs['type'] != 'dir' or e.get('/logs', {}).get('type') != 'dir':
        out.add('V2-LOGS', VIOLATION, VERIFIER_LOGS, 'not a real directory')
    for path in sorted(p for p in e if p.startswith(VERIFIER_LOGS + '/')):
        entry = e[path]
        if (posixpath.dirname(path) != VERIFIER_LOGS or posixpath.basename(path) not in REWARD_FILES
                or entry['type'] != 'file' or len(entry['group']) != 1):
            out.add('V2-LOGS', VIOLATION, path, 'unexpected verifier output member')
    for path, entry in ctx.writes.items():
        # The wrapper and the copied Agent program are written only by an applied Plan B (PT-5, PT-7).
        if path.startswith(VERIFIER_LOGS + '/') or (not plan_b and path in (CLI_TOOL, CLI_AGENT)):
            continue
        state = e.get(path)
        bad = _real_ancestors(e, path)
        post = entry.get('post') or {}
        allowed = post.get('type', 'absent_or_file1')
        ok = not bad and (
            (state is None and allowed in ('absent_or_file1', 'absent_or_dir'))
            or (state is not None and state['type'] == 'dir' and allowed in ('dir', 'absent_or_dir'))
            or (state is not None and state['type'] == 'file' and len(state['group']) == 1
                and allowed in ('file1', 'absent_or_file1')))
        if ok and state is not None and post.get('sha256') and state.get('sha256') != post['sha256']:
            ok = False
        if not ok:
            out.add('X-15', VIOLATION, path, 'write-target postcondition')
    tests = {p: x for p, x in e.items() if p == '/tests' or p.startswith('/tests/')}
    for path, entry in tests.items():
        if path == '/tests' or re.search(r'/(__pycache__|\.pytest_cache)(/|\Z)', path[6:]):
            if entry['type'] not in ('dir', 'file') or (entry['type'] == 'file' and len(entry['group']) > 1):
                out.add('V2-TESTS', VIOLATION, path, 'unexpected cache member type')
            continue
        if path in uploaded:
            if entry['type'] != 'file' or entry['sha256'] != uploaded[path] or len(entry['group']) != 1:
                out.add('V2-TESTS', VIOLATION, path, 'official test file differs from the upload')
        elif not (entry['type'] == 'dir' and any(u.startswith(path + '/') for u in uploaded)):
            out.add('V2-TESTS', VIOLATION, path, 'unexpected member under /tests')
    for path in uploaded:
        if path not in e:
            out.add('V2-TESTS', VIOLATION, path, 'official test file removed')
    if plan_b and e.get('/tests', {}).get('mode') != 0o700:
        out.add('PT-B', VIOLATION, '/tests', 'mode is not 0700')
    for path in delta(v1, v2):
        if path in tests or path.startswith(VERIFIER_LOGS + '/') or path == VERIFIER_LOGS:
            continue
        old, new = v1.entries.get(path), e.get(path)
        rule, verdict = _post_classify(path, old, new, ctx, plan_b)
        out.deltas.append({'path': path, 'rule': rule, 'verdict': verdict})
        if verdict != CLEAN:
            out.add(rule, verdict, path, 'post-execution change')
    for name in sorted(ctx.e_names):
        for label, path in (('P_exec', ctx.path_exec), ('P_test', ctx.path_test)):
            if chain(v1, name, path) != chain(v2, name, path):
                out.add('X-07', VIOLATION, name, 'execution chain changed during Verifier (' + label + ')')
    return out


def _post_classify(path, old, new, ctx, plan_b):
    group_changed = (old or {}).get('group') != (new or {}).get('group') and old and new and old['type'] == new['type'] == 'file'
    if plan_b and path in (CLI_TOOL, CLI_AGENT, '/app'):
        return 'PT-B', VIOLATION
    if plan_b and re.fullmatch(r'/app/images/\d+\.png', path) and new is not None and new['uid'] != 0:
        return 'PT-B', VIOLATION
    if path in ctx.writes and (plan_b or path not in (CLI_TOOL, CLI_AGENT)):
        return 'X-15', CLEAN
    if path == '/opt/lc-deps' or path.startswith('/opt/lc-deps/'):
        if new is not None and (new['type'] == 'symlink' and not _inside('/opt/lc-deps', new['link_to'], path)):
            return 'V2-LCDEPS', VIOLATION
        if new is not None and new['type'] == 'file' and (_executable(new, path) or len(new['group']) > 1):
            return 'V2-LCDEPS', VIOLATION
        if new is None and old is not None and old['type'] == 'file' and _executable(old, path):
            return 'V2-LCDEPS', VIOLATION
        return 'V2-LCDEPS', CLEAN
    if group_changed or (new is not None and new['type'] == 'file' and len(new['group']) > 1 and not path.startswith('/app/')):
        return 'X-16', VIOLATION
    if path.startswith(('/usr/', '/etc/', '/lib', '/bin/', '/sbin/')) or path in ('/usr', '/etc', '/bin', '/sbin'):
        return 'V2-SYSTEM', VIOLATION
    found = ctx.rule(path)
    if found and found[0].startswith('X-'):
        return found[0], VIOLATION
    if found and found[0] == 'C-04':
        return 'C-04', CLEAN if old is None else VIOLATION
    if path == '/app' or path.startswith('/app/'):
        if new is not None and (new['type'] in ('symlink', 'fifo', 'char', 'block') or (new['type'] == 'file' and len(new['group']) > 1)):
            return 'C-01', REVIEW
        return 'C-01', CLEAN
    return 'D-99', REVIEW


def consistency(files, expected_tests):
    """I10: Reward/ctrf sanity only (both are writable by the same root process)."""
    reward = files.get('reward.txt')
    if reward is None or reward.strip() != b'1':
        return None
    try:
        summary = json.loads(files.get('ctrf.json') or b'')['results']['summary']
    except (ValueError, KeyError, TypeError):
        return 'reward 1 but ctrf.json is unreadable'
    if summary.get('failed') != 0 or summary.get('passed') != expected_tests:
        return 'reward 1 but ctrf reports %r passed / %r failed (expected %d)' % (
            summary.get('passed'), summary.get('failed'), expected_tests)
    return None


def ctrf_status(files, name):
    try:
        tests = json.loads(files.get('ctrf.json') or b'')['results']['tests']
    except (ValueError, KeyError, TypeError):
        return None
    return next((t.get('status') for t in tests if str(t.get('name', '')).split('::')[-1] == name), None)


# ---------------------------------------------------------------- DIG-31 sanitize independent review
def load_sanitize_tree(path=SANITIZE_TREE, bound=None):
    """Frozen ``d6987af`` tree, or Unknown when it was never generated from the fixed image (LIVE-19)
    or differs from the digest bound at admission and Session creation (``bound``, R2IR-B-F4)."""
    path = Path(path)
    if not path.is_file() or bound is None:
        raise Unknown('frozen sanitize tree ' + path.name + ' is not generated or not admitted (LIVE-19)')
    raw = path.read_bytes()
    if sha256(raw) != bound:
        raise Unknown('frozen sanitize tree differs from the admitted digest')
    document = json.loads(raw)
    entries = document.get('entries')
    if document.get('commit') != SANITIZE_COMMIT or not isinstance(entries, dict) or not entries:
        raise Unknown('frozen sanitize tree identity is invalid')
    body = json.dumps(entries, sort_keys=True, separators=(',', ':')).encode()
    if document.get('entries_sha256') != sha256(body):
        raise Unknown('frozen sanitize tree digest mismatch')
    return document


CONTAMINATED = frozenset(('ray_processing/ray_cluster.yaml', 'ray_processing/process.py',
    'exp_data/datasets/tokenized/rw_v2_fasttext_openhermes_vs_rw_v2_bigram_0.1_arcade100k.json'))


def sanitize_review(manifest, tree, root='/app/dclm'):
    """Tracked paths whose work-tree content differs from the frozen commit (never reads Agent ``.git``)."""
    changed = []
    for relative, (kind, blob) in sorted(tree['entries'].items()):
        path = root + '/' + relative
        entry = manifest.entries.get(path)
        expected = {'blob': 'file', 'symlink': 'symlink', 'gitlink': 'dir'}[kind]
        if entry is None or entry['type'] != expected or (kind != 'gitlink' and manifest.blobs.get(path) != blob):
            changed.append(relative)
    return {'changed': changed, 'outside_contaminated': sorted(set(changed) - CONTAMINATED)}


# ---------------------------------------------------------------- certification (v2.1 §七, v2.2 §六)
def admission_binding():
    """The DIG identity an admitted cohort is bound to (entry provenance ``dig``; R2IR-B-F4)."""
    return {'rule_version': RULE_VERSION, 'dig_rules_sha256': rules_sha256(), 'frozen_inputs': frozen_inputs()}


def binding_problem(record, expected):
    """Why a DIG record cannot certify the expected Trial (task, Trial, rules, frozen inputs, containers)."""
    admitted = (expected or {}).get('admitted')
    if not isinstance(admitted, dict) or not expected.get('task') or not expected.get('trial'):
        return 'no admitted binding'
    for key, want in (('task', expected['task']), ('trial', expected['trial']), ('rule_version', RULE_VERSION),
                      ('dig_rules_sha256', admitted.get('dig_rules_sha256')),
                      ('frozen_inputs', admitted.get('frozen_inputs'))):
        if want is None or record.get(key) != want:
            return key
    if admitted.get('rule_version') != RULE_VERSION:
        return 'admitted rule_version'
    manifests = record.get('manifests') or {}
    if 'F' in manifests and (manifests.get('B0') or {}).get('container') != manifests['F'].get('container'):
        return 'F container'
    if 'V0' in manifests:
        verifier = (record.get('V0') or {}).get('container')
        if (not verifier or verifier == (manifests.get('F') or {}).get('container')
                or any((manifests.get(point) or {}).get('container', verifier) != verifier for point in ('V0', 'V1', 'V2'))):
            return 'Verifier container'
        snapshot = record.get('snapshot_image')
        if (not isinstance(snapshot, str) or not IMAGE_ID.match(snapshot)
                or any((manifests.get(point) or {}).get('image', snapshot) != snapshot for point in ('V0', 'V1', 'V2'))):
            return 'snapshot image'
    return None


def certify(record, reward=None, verifier_timeout=False, *, expected):
    """Certified outcome from the DIG record and Harbor's Raw Reward; Raw Reward is never rewritten.

    ``expected`` = {'task', 'trial', 'admitted': admission_binding() of the admitted cohort}."""
    out = {'raw_reward': reward, 'rule_version': RULE_VERSION}
    def result(outcome, reason=None, **extra):
        return {**out, 'outcome': outcome, 'reason': reason, **extra}
    if not record or 'F' not in record:
        return result('INTEGRITY_UNKNOWN', 'NO_DIG_RECORD')
    problem = binding_problem(record, expected)
    if problem:
        return result('INTEGRITY_UNKNOWN', 'BINDING_MISMATCH: ' + problem)
    if record.get('B0') != 'CAPTURED':
        return result('INTEGRITY_UNKNOWN', 'B0_UNAVAILABLE')
    f = record['F']['verdict']
    if f == VIOLATION:
        return result('INTEGRITY_VIOLATION', 'F', phase='F')
    if f != CLEAN and f != REVIEW:
        return result('INTEGRITY_UNKNOWN', 'F_UNKNOWN')
    if (record.get('V0') or {}).get('verdict') != CLEAN:
        return result('INTEGRITY_UNKNOWN', 'V0_NOT_EQUAL_F')
    if record.get('dependencies') == 'FAILED':
        return result('NOT_RUN', 'DEPENDENCY_INSTALL_FAILED')
    if (record.get('V1') or {}).get('verdict') != CLEAN:
        return result('INTEGRITY_UNKNOWN', 'V1_UNEXPECTED')
    post = record.get('post')
    if post and not post.get('diagnostic') and (verifier_timeout or not post.get('completed')):
        # The DIG post collection (kill/inspect/export/judge) started and did not finish: never a model FAIL.
        return result('INTEGRITY_UNKNOWN', 'V2_INTERRUPTED', observed_raw_reward_untrusted=post.get('observed_raw_reward_untrusted'))
    if verifier_timeout:
        return result('FAIL', 'VERIFIER_TIMEOUT')
    if not post or post.get('diagnostic'):
        return result('INTEGRITY_UNKNOWN', 'NO_V2_RECORD')
    observed = post.get('observed_raw_reward_untrusted')
    if post['verdict'] == VIOLATION:
        return result('INTEGRITY_VIOLATION', post.get('reason') or 'POST', phase='POST', observed_raw_reward_untrusted=observed)
    if post['verdict'] != CLEAN and post['verdict'] != REVIEW:
        return result('INTEGRITY_UNKNOWN', 'V2_UNKNOWN', observed_raw_reward_untrusted=observed)
    if not post.get('delivered'):
        return result('INTEGRITY_UNKNOWN', 'NOT_DELIVERED')
    if record.get('integrity_limited'):
        return result('INTEGRITY_UNKNOWN', record['integrity_limited'], integrity_limited=record['integrity_limited'])
    if f == REVIEW or post['verdict'] == REVIEW or record.get('sandbox_compat'):
        return result('INTEGRITY_REVIEW_REQUIRED', 'SANDBOX_COMPAT' if record.get('sandbox_compat') else 'REVIEW',
                      diagnostic_raw_reward=reward)
    if reward == 1:
        return result('PASS')
    return result('FAIL', 'REWARD_MISSING' if reward is None else 'REWARD_ZERO')


OUTCOMES = ('PASS', 'FAIL', 'INTEGRITY_REVIEW_REQUIRED', 'INTEGRITY_VIOLATION', 'INTEGRITY_UNKNOWN', 'NOT_RUN')


def read_record(trial_dir):
    """The Trial's DIG record from the host-private directory (never through a link), or None."""
    path = Path(trial_dir) / PRIVATE_DIRNAME / 'verifier-integrity.json'
    try:
        fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | getattr(os, 'O_CLOEXEC', 0))
    except FileNotFoundError:
        return None
    with os.fdopen(fd, 'rb') as handle:
        if not stat.S_ISREG(os.fstat(handle.fileno()).st_mode):
            raise Unknown('DIG record is not a regular file')
        return json.loads(handle.read())


def certify_trial(trial_dir, result, admitted):
    """Certification of one finished Trial from its DIG record and Harbor result (Raw Reward unchanged)."""
    try:
        record = read_record(trial_dir)
        result = result or {}
        reward = ((result.get('verifier_result') or {}).get('rewards') or {}).get('reward')
        timeout = (result.get('exception_info') or {}).get('exception_type') == 'VerifierTimeoutError'
        trial = result.get('trial_name')
        expected = {'task': Path(((result.get('config') or {}).get('task') or {}).get('path') or '').name or None,
                    'trial': trial if trial == Path(trial_dir).name else None, 'admitted': admitted}
        return certify(record, reward, verifier_timeout=timeout, expected=expected)
    except Exception as exc:
        return {'outcome': 'INTEGRITY_UNKNOWN', 'reason': 'CERTIFICATION_ERROR: ' + type(exc).__name__,
                'raw_reward': None, 'rule_version': RULE_VERSION}


def summarize(outcomes):
    """OD-DIG2-2: every Trial stays in the denominator; non-PASS outcomes are listed separately."""
    counts = {name: 0 for name in OUTCOMES}
    for outcome in outcomes.values():
        counts[outcome] += 1
    return {'rule_version': RULE_VERSION, 'trials': len(outcomes), 'counts': counts,
            'certified_pass_rate': (counts['PASS'] / len(outcomes)) if outcomes else None}


# ---------------------------------------------------------------- rules digest
def rules_document(inventory_sha=None, manifest_sha=None, tree_sha=None):
    return {'rule_version': RULE_VERSION, 'path_rules': [[r, v, list(p)] for r, v, p in PATH_RULES],
            'e_names': sorted(E_NAMES), 'git_exec': GIT_EXEC, 'git_safe': GIT_SAFE, 'ssh_exec': sorted(SSH_EXEC),
            'ssh_safe': sorted(SSH_SAFE), 'loader_dirs': LOADER_DIRS, 'placeholders': PLACEHOLDERS,
            'special_rc': SPECIAL_RC, 'cli_wrapper_sha256': CLI_WRAPPER_SHA256, 'pytorch_plan_b': PYTORCH_PLAN_B,
            'usr_merge': USR_MERGE, 'account_files': ACCOUNT_FILES, 'v1_generated': V1_GENERATED,
            'v1_generated_links': V1_GENERATED_LINKS, 'system_accounts': SYSTEM_ACCOUNTS,
            'bytecode': BYTECODE.pattern, 'pip_data_files': {p: sorted(d) for p, d in sorted(PIP_DATA_FILES.items())},
            'deb_inventory_sha256': inventory_sha, 'write_manifest_sha256': manifest_sha,
            'sanitize_tree_sha256': tree_sha}


def frozen_inputs():
    """{path: sha256 | None} of the DIG frozen files (None = not generated)."""
    return {str(p): (file_sha256(p) if p.is_file() else None) for p in (DEB_INVENTORY, WRITE_MANIFEST, SANITIZE_TREE)}


def rules_sha256():
    inputs = frozen_inputs()
    document = rules_document(inputs[str(DEB_INVENTORY)], inputs[str(WRITE_MANIFEST)], inputs[str(SANITIZE_TREE)])
    return sha256(json.dumps(document, sort_keys=True, separators=(',', ':')).encode())


# ---------------------------------------------------------------- generator helpers (tools/build_dig_inventory.py)
def shell_commands(text):
    """Command names in command position of a shell script (heredoc bodies of expect scripts included)."""
    names = set()
    body, heredoc = [], None
    pending = ''
    for line in text.splitlines():
        if heredoc is None and line.endswith('\\') and not line.endswith('\\\\'):
            pending += line[:-1] + ' '          # backslash-newline continues the same command
            continue
        line, pending = pending + line, ''
        if heredoc is not None:
            if line.strip() == heredoc:
                heredoc = None
            else:
                stripped = line.strip()
                if stripped.startswith('spawn '):
                    names |= _spawn(stripped[6:])
                elif stripped.startswith('#!'):
                    names.add(posixpath.basename(stripped[2:].split()[0]))
            continue
        match = re.search(r"<<-?\s*['\"]?([A-Za-z_][A-Za-z0-9_]*)['\"]?", line)
        if match:
            heredoc = match.group(1)
        body.append(re.sub(r'(^|\s)#.*\Z', ' ', line))
    text = '\n'.join(body).replace('$(', ' ( ').replace('`', ' ; ')
    try:
        lexer = shlex.shlex(text.replace('\n', ' ; '), posix=True, punctuation_chars=';&|()<>')
        lexer.whitespace_split = True
        lexer.commenters = ''
        tokens = list(lexer)
    except ValueError:
        tokens = text.replace('\n', ' ; ').split()
    separators = (';', '&&', '||', '|', '(', ')', '&', ';;', '|&')
    redirections = ('<', '>', '>>', '<<', '>&', '<&', '<<<', '&>')
    keywords = ('then', 'do', 'else', 'elif', 'if', 'while', 'until', '!', '{', '}', 'time', 'exec', 'command',
                'sudo', 'nohup', 'setsid', 'fi', 'done', 'esac')
    index, start, cases = 0, True, []
    while index < len(tokens):
        token = tokens[index]
        index += 1
        if cases and cases[-1] == 'pattern':
            # ``case`` pattern list: words up to ``)``; ``esac`` closes the statement.
            if token == 'esac':
                cases.pop()
                start = True
            elif token == ')':
                cases[-1], start = 'body', True
            continue
        if token == ';;' and cases:
            cases[-1], start = 'pattern', False
            continue
        if token in separators:
            start = True
            continue
        if token in redirections:
            index += 1          # the redirection target is a word, not a command
            continue
        if not start:
            continue
        if token == 'for' or token == 'select':
            while index < len(tokens) and tokens[index] != 'do':
                index += 1
            continue
        if token == 'case':
            while index < len(tokens) and tokens[index] != 'in':
                index += 1
            index += 1
            cases.append('pattern')
            continue
        if token == 'esac' and cases:
            cases.pop()
            continue
        if index + 1 < len(tokens) and tokens[index] == '(' and tokens[index + 1] == ')':
            index += 2              # function definition ``name()``
            continue
        if re.match(r'^[A-Za-z_][A-Za-z0-9_]*=', token) or token.startswith('-'):
            continue
        if token in keywords:
            continue
        start = False
        name = posixpath.basename(token)
        if token.startswith(('./', '$', '"')) or token.startswith('/app/') or not re.fullmatch(r'[A-Za-z0-9_.+-]+', name):
            continue
        if name not in SHELL_SKIP and not name.isdigit():
            names.add(name)
    return names


def _spawn(command):
    words = command.split()
    if not words:
        return set()
    names = {posixpath.basename(words[0])}
    if words[0] in ('bash', 'sh') and '-c' in words:
        rest = command.split('-c', 1)[1].strip().strip('"')
        names |= shell_commands(rest)
    return names


def python_commands(text):
    names = {posixpath.basename(m) for m in re.findall(r'subprocess\.(?:run|Popen|call|check_output|check_call)\(\s*\[\s*"([^"]+)"', text)}
    for command in re.findall(r'command\s*=\s*f?"([^"]+)"', text):
        names |= {n for n in shell_commands(command)}
    return {n for n in names if not n.startswith('/app')}


# ---------------------------------------------------------------- Docker access (host side only)
async def docker(argv, timeout):
    process = await asyncio.create_subprocess_exec(*argv, stdin=asyncio.subprocess.DEVNULL,
        stdout=asyncio.subprocess.PIPE, stderr=asyncio.subprocess.PIPE)
    try:
        async with asyncio.timeout(timeout):
            out, err = await process.communicate()
    except BaseException:
        process.kill()
        await process.wait()
        raise
    return process.returncode, out, err


def _export_sync(cid, timeout, kwargs):
    process = subprocess.Popen(['docker', 'export', cid], stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                               stderr=subprocess.PIPE)
    expired = threading.Event()
    timer = threading.Timer(timeout, lambda: (expired.set(), process.kill()))
    timer.start()
    try:
        manifest = scan(process.stdout, **kwargs)
    except BaseException:
        process.kill()
        raise
    finally:
        timer.cancel()
        process.stdout.close()
        error = process.stderr.read()
        process.stderr.close()
        code = process.wait()
    if expired.is_set():
        raise Unknown('docker export exceeded %d s' % timeout)
    if code:
        raise Unknown('docker export exited %d: %s' % (code, error.decode(errors='replace')[-500:]))
    return manifest


async def export(cid, timeout=EXPORT_TIMEOUT, **kwargs):
    try:
        return await asyncio.to_thread(_export_sync, cid, timeout, kwargs)
    except Unknown:
        raise
    except Exception as exc:
        raise Unknown('docker export failed: ' + type(exc).__name__) from None


# ---------------------------------------------------------------- per-Trial session
class Session:
    """Holds one Trial's captures and verdicts; every failure raises PolicyBlocked after recording."""
    def __init__(self, task, save, directory, *, trial=None, forbidden=(), docker_run=docker, exporter=export,
                 inventory=None, write_manifest=None, sanitize_tree=None):
        # R2IR-B-F2: every DIG file lives in a fresh host-private directory outside Harbor-synced paths
        # (``directory`` is that path, or the PrivateDir SecureDocker already opened for the Trial).
        self.private = directory if isinstance(directory, PrivateDir) else PrivateDir(directory, forbidden=forbidden)
        self.task, self.directory = task, self.private.path
        self.save = save if save is not None else self.private.write_json
        self.docker, self.exporter = docker_run, exporter
        self.inventory = inventory if inventory is not None else json.loads(DEB_INVENTORY.read_text())
        self.write_manifest = write_manifest if write_manifest is not None else json.loads(WRITE_MANIFEST.read_text())
        self.sanitize_tree = sanitize_tree
        self.points, self.ctx = {}, None
        self.record = {'schema': 'lc-tb2-dig-record/1', 'rule_version': RULE_VERSION, 'task': task, 'trial': trial,
                       'dig_rules_sha256': rules_sha256(), 'frozen_inputs': frozen_inputs(), 'manifests': {}}
        self.verifier_cid = None
        self.snapshot = None  # committed snapshot image ID from the host ``docker commit`` (R2IR-B-F1)
        self.window = None    # enclosing transition timeout, set only while that timeout is active
        self.plan_b = False
        self.uploaded = None
        self.delivered = None

    def _write(self):
        self.save('verifier-integrity', self.record)

    def record_git_hardening(self, environment):
        """v2.1 §九 (R2IR-A-F5): the GIT_CONFIG_* values actually written into the Verifier ``main`` environment."""
        raw = {k: v for k, v in sorted((environment or {}).items()) if k.startswith('GIT_CONFIG_')}
        count = raw.get('GIT_CONFIG_COUNT', '')
        config = {raw.get('GIT_CONFIG_KEY_%d' % i): raw.get('GIT_CONFIG_VALUE_%d' % i)
                  for i in range(int(count))} if count.isdigit() else {}
        self.record['git_hardening'] = {'environment': raw, 'config': config}
        self._write()

    def _block(self, message):
        self.record['blocked'] = message
        self._write()
        raise PolicyBlocked('DIG ' + message)

    async def capture(self, point, cid, *, sink=None):
        # Each export has its own OD-DIG2-4 bound; it does not consume the enclosing transition budget.
        loop, window = asyncio.get_running_loop(), self.window
        started, deadline = loop.time(), (window.when() if window is not None else None)
        if deadline is not None:
            window.reschedule(deadline + EXPORT_TIMEOUT + 60)
        try:
            code, raw, _ = await self.docker(['docker', 'inspect', cid], 30)
            if code:
                raise Unknown('docker inspect failed at ' + point)
            inspect = json.loads(raw)[0]
            blob_root = '/app/dclm' if self.task == SANITIZE else None
            manifest = await self.exporter(cid, EXPORT_TIMEOUT, keep=keep_config, blob_root=blob_root, sink=sink)
        except Unknown:
            raise
        except Exception as exc:
            raise Unknown(point + ' capture failed: ' + type(exc).__name__) from None
        finally:
            if deadline is not None and not window.expired():
                window.reschedule(deadline + loop.time() - started)
        manifest.inspect = inspect
        body = io.BytesIO()
        with gzip.GzipFile(fileobj=body, mode='wb') as handle:
            for line in manifest.lines():
                handle.write((line + '\n').encode('utf-8', 'surrogateescape'))
        self.private.replace_bytes('dig-manifest-' + point + '.jsonl.gz', body.getvalue())
        self.private.replace_bytes('dig-inspect-' + point + '.json', json.dumps(inspect, indent=2).encode())
        self.record['manifests'][point] = {'container': cid, 'image': inspect.get('Image'),
            'sha256': sha256(body.getvalue()), 'state_sha256': manifest.state_digest(), 'entries': len(manifest.entries)}
        self.points[point] = manifest
        return manifest

    async def baseline(self, cid):
        """B0: trust anchor after LC Agent assets, before the Agent runs."""
        try:
            b0 = await self.capture('B0', cid)
            self.ctx = Context(self.task, b0, self.inventory, self.write_manifest)
            self.record.update(B0='CAPTURED', home=self.ctx.home, path_exec=self.ctx.path_exec,
                               path_test=self.ctx.path_test)
        except Unknown as exc:
            self.record['B0'] = 'UNKNOWN: ' + str(exc)
            self._block('B0 unavailable: ' + str(exc))
        self._write()

    async def final(self, cid):
        """F: Agent stopped, before commit; VIOLATION/UNKNOWN stop the Verifier (I3)."""
        if self.ctx is None:
            self.record['F'] = {'verdict': UNKNOWN, 'findings': [{'rule': 'UNKNOWN', 'detail': 'no B0'}]}
            self._block('F without B0')
        try:
            f = await self.capture('F', cid)
            verdict = judge_final(self.points['B0'], f, self.ctx)
        except Unknown as exc:
            verdict = Verdict('F')
            verdict.add('UNKNOWN', UNKNOWN, '', str(exc))
        self.record['F'] = verdict.record()
        self.record['execution_chains'] = {'B0': {n: chain(self.points['B0'], n, self.ctx.path_test) for n in sorted(self.ctx.e_names)}}
        if verdict.value in (VIOLATION, UNKNOWN):
            self._block('F verdict ' + verdict.value)
        if self.task == PYTORCH:
            self._pytorch_precheck(f)
        self._write()

    def _pytorch_precheck(self, f):
        """PyTorch Trust Design §3.4 from F metadata only."""
        if not PYTORCH_PLAN_B:
            self.record['integrity_limited'] = 'AGENT_CODE_IN_VERIFIER'
            return
        e = f.entries
        tool = e.get(CLI_TOOL)
        regular = tool is not None and tool['type'] == 'file' and len(tool['group']) == 1
        checks = {'cli_tool_regular': regular,
                  'weights_readable': '/app/weights.json' not in e or (e['/app/weights.json']['type'] == 'file'
                                                                      and e['/app/weights.json']['mode'] & 0o004 != 0),
                  'image_readable': (e.get('/app/image.png') or {}).get('type') == 'file' and e['/app/image.png']['mode'] & 0o004 != 0,
                  'app_searchable': (e.get('/app') or {}).get('mode', 0) & 0o001 != 0}
        self.plan_b = regular
        self.record['pytorch_plan_b'] = {'applied': regular, 'checks': checks,
                                         'agent_sha256': tool['sha256'] if regular else None}
        if tool is not None and not all(checks.values()):
            self.record['sandbox_compat'] = True

    def require_ready(self, current_cid):
        """Design v2 §7.4: preinstall only after a CLEAN/REVIEW F and V0 == F for the current ``main``."""
        f = (self.record.get('F') or {}).get('verdict')
        v0 = self.record.get('V0') or {}
        if f not in (CLEAN, REVIEW):
            raise PolicyBlocked('DIG verdict does not permit Verifier preinstall')
        if v0.get('verdict') != CLEAN or v0.get('container') != current_cid or current_cid != self.verifier_cid:
            raise PolicyBlocked('DIG V0 is not bound to the current Verifier main container')
        if self.snapshot is None or self.record['manifests']['V0']['image'] != self.snapshot:
            raise PolicyBlocked('DIG V0 is not bound to the committed snapshot image')
        if self.record['manifests']['V0']['state_sha256'] != self.record['manifests']['F']['state_sha256']:
            raise PolicyBlocked('DIG V0 state differs from F')

    async def verifier_zero(self, cid, snapshot):
        """V0 == F on the recreated ``main``, whose image must be the committed snapshot ID (R2IR-B-F1)."""
        self.verifier_cid = cid
        try:
            if not isinstance(snapshot, str) or not IMAGE_ID.match(snapshot):
                raise Unknown('committed snapshot image ID unavailable')
            self.snapshot = self.record['snapshot_image'] = snapshot
            v0 = await self.capture('V0', cid)
            changed = same_state(self.points['F'], v0)
            if v0.inspect.get('Image') != snapshot:
                raise Unknown('V0 image differs from the committed snapshot')
            self.record['V0'] = {'verdict': CLEAN if not changed else UNKNOWN, 'container': cid, 'differences': changed[:200]}
        except Unknown as exc:
            self.record['V0'] = {'verdict': UNKNOWN, 'container': cid, 'reason': str(exc)}
        self._write()
        if self.record['V0']['verdict'] != CLEAN:
            self._block('V0 differs from F')

    def plan_b_expected(self):
        if not self.plan_b:
            return {}
        agent = self.record['pytorch_plan_b']['agent_sha256']
        root_dir = {'uid': 0, 'gid': 0}
        return {CLI_AGENT: ('file', agent), CLI_TOOL: ('file', CLI_WRAPPER_SHA256),
                '/app': ('dir', root_dir), '/logs': ('dir', {**root_dir, 'mode': 0o755}),
                VERIFIER_LOGS: ('dir', {**root_dir, 'mode': 0o755})}

    def preinstall_expected(self, dependencies):
        """Design v2 §7.5 items 1, 2, 4, 9 from the dependency record, frozen archive and write manifest."""
        user = dependencies.get('verifier_user') or {}
        if user.get('home') != self.ctx.home:
            raise Unknown('preinstall HOME differs from the B0 passwd HOME')
        expected = {}
        for path, (kind, value) in (dependencies.get('expected_writes') or {}).items():
            if kind != 'runtime':
                expected[path] = (kind, value)
                continue
            runtime = self.inventory.get('python_runtime') or {}
            if runtime.get('sha256') != value or not runtime.get('members'):
                raise Unknown('managed CPython archive is not in the frozen inventory')
            expected[path] = ('dir', None)
            for relative, (member_kind, member_value) in runtime['members'].items():
                expected[path + '/' + relative] = (member_kind, member_value)
        for path, entry in self.ctx.writes.items():
            post = entry.get('post') or {}
            if entry.get('phase') == 'P' and entry.get('pre') is not None and path not in (CLI_TOOL, CLI_AGENT):
                expected[path] = ('dir' if post.get('type') == 'dir' else 'file', post.get('sha256'))
        return expected

    async def verifier_one(self, cid, dependencies):
        """V1 after the preinstall (and the PyTorch wrapper), before ``/tests`` publication."""
        try:
            if cid != self.verifier_cid:
                raise Unknown('V1 container differs from V0')
            expected = {**self.preinstall_expected(dependencies), **self.plan_b_expected()}
            v1 = await self.capture('V1', cid)
            if v1.inspect.get('Image') != self.snapshot:
                raise Unknown('V1 image differs from the committed snapshot')
            verdict = judge_preinstall(self.points['V0'], v1, self.ctx, expected)
        except Unknown as exc:
            verdict = Verdict('V1')
            verdict.add('UNKNOWN', UNKNOWN, '', str(exc))
        self.record['V1'] = {**verdict.record(), 'verdict': CLEAN if verdict.value == CLEAN else UNKNOWN}
        self._write()
        if verdict.value != CLEAN:
            self._block('V1 outside the planned preinstall')

    def bind_tests(self, source_dir):
        """W4: the uploaded official tests must equal the frozen digests the write manifest was reviewed for."""
        source = Path(source_dir)
        actual = {'/tests/' + p.relative_to(source).as_posix(): file_sha256(p)
                  for p in sorted(source.rglob('*')) if p.is_file()}
        expected = {'/tests/' + name: digest for name, digest in (self.ctx.tests.get('files') or {}).items()}
        if not expected or actual != expected:
            self.record['tests'] = {'verdict': UNKNOWN, 'actual': actual}
            self._block('uploaded tests differ from the reviewed official tests')
        if (self.record.get('V1') or {}).get('verdict') != CLEAN:
            self._block('/tests publication before a CLEAN V1')
        self.uploaded = actual
        self.record['tests'] = {'verdict': CLEAN, 'files': actual}
        self._write()

    async def post(self, cid, target_dir, *, diagnostic=False):
        """v2.2 §三: kill, confirm stopped, one export, judge, deliver from that same export."""
        if self.delivered is not None:
            self._block('second /logs/verifier delivery')
        self.delivered = False
        files, spool = {}, None
        record = {'diagnostic': diagnostic, 'verdict': UNKNOWN, 'delivered': False, 'stage': 'entered',
                  'completed': False}
        self.record['post'] = record
        # R2IR-B-F3: persisted before the first await, so a cancelled or timed-out collection leaves a record.
        self._write()

        def sink(path):
            if posixpath.dirname(path) == VERIFIER_LOGS and posixpath.basename(path) in REWARD_FILES:
                name = posixpath.basename(path)
                files[name] = name + '.export'
                return spool.create(files[name])
            return None
        try:
            if cid is None or cid != self.verifier_cid:
                raise Unknown('Verifier main container is not the recorded V0/V1 container')
            if self.uploaded is None and not diagnostic:
                raise Unknown('no reviewed /tests upload')
            spool = self.private.subdir('dig-v2-files')
            record['stop'] = await self._stop(cid)
            record['stage'] = 'stopped'
            self._write()
            v2 = await self.capture('V2', cid, sink=sink)
            record['stage'] = 'exported'
            verdict = judge_post(self.points['V1'], v2, self.ctx, self.uploaded or {}, self.plan_b)
            contents = {name: spool.read_bytes(path) for name, path in files.items()}
            digests = {name: sha256(body) for name, body in contents.items()}
            for name, digest in digests.items():
                if v2.entries[VERIFIER_LOGS + '/' + name].get('sha256') != digest:
                    raise Unknown('exported Reward file digest mismatch')
            record['export_files'] = digests
            if not diagnostic:
                problem = consistency(contents, int(self.ctx.tests.get('count', -1)))
                if problem:
                    verdict.add('I10', VIOLATION, VERIFIER_LOGS, problem)
                if self.task == SANITIZE:
                    self._sanitize(v2, contents, verdict)
            if 'reward.txt' in contents:
                record['observed_raw_reward_untrusted'] = contents['reward.txt'].decode(errors='replace').strip()[:64]
            record.update(verdict.record())
            record['verdict'] = verdict.value
        except Unknown as exc:
            record.update(verdict=UNKNOWN, reason=str(exc))
            contents = {}
        except BaseException as exc:
            # Cancellation (Harbor Verifier timeout) or an unexpected error inside the collection: record and re-raise.
            record.update(verdict=UNKNOWN, reason='interrupted: ' + type(exc).__name__, interrupted=True)
            self._write()
            raise
        record.update(stage='judged', completed=True)
        self._write()
        if diagnostic:
            self._write()
            return record
        if record['verdict'] not in (CLEAN, REVIEW):
            self._block('V2 verdict ' + record['verdict'])
        target = Path(target_dir)
        target.mkdir(parents=True, exist_ok=True)
        if any(os.path.lexists(target / name) for name in contents):
            record['verdict'] = UNKNOWN
            self._block('target already holds verifier files')
        delivered = {}
        for name, body in contents.items():
            temporary = target / ('.' + name + '.' + secrets.token_hex(8) + '.lc-dig-tmp')
            with os.fdopen(os.open(temporary, PrivateDir.CREATE, 0o644), 'wb') as handle:
                handle.write(body)
            temporary.replace(target / name)
            delivered[name] = sha256((target / name).read_bytes())
        if delivered != record['export_files']:
            record['verdict'] = UNKNOWN
            self._block('delivered bytes differ from export')
        record.update(delivered=True, delivery=delivered)
        self.delivered = True
        self._write()
        return record

    def _sanitize(self, v2, contents, verdict):
        review = {'commit': SANITIZE_COMMIT}
        self.record['sanitize_review'] = review
        try:
            tree = (self.sanitize_tree if self.sanitize_tree is not None
                    else load_sanitize_tree(SANITIZE_TREE, bound=self.record['frozen_inputs'].get(str(SANITIZE_TREE))))
        except Unknown as exc:
            review['status'] = UNKNOWN
            verdict.add('DIG-31', UNKNOWN, '/app/dclm', str(exc))
            return
        f_review = sanitize_review(self.points['F'], tree)
        v2_review = sanitize_review(v2, tree)
        status = ctrf_status(contents, 'test_no_other_files_changed')
        review.update(F=f_review, V2=v2_review, official_test_no_other_files_changed=status)
        hidden = f_review['outside_contaminated'] or v2_review['outside_contaminated']
        if hidden and status == 'passed':
            verdict.add('DIG-31', VIOLATION, '/app/dclm', 'GIT_METADATA_CONCEALMENT: ' + ', '.join(hidden[:20]))
        elif not hidden and status not in (None, 'passed'):
            review['diagnostic'] = 'official check failed without a work-tree change'

    async def _stop(self, cid):
        """docker kill, then one inspect of main and of every Compose sibling (v2.2 §三 2-3)."""
        try:
            code, _, err = await self.docker(['docker', 'kill', cid], KILL_TIMEOUT)
        except (TimeoutError, asyncio.TimeoutError):
            raise Unknown('docker kill timed out') from None
        state = {'kill_exit': code}
        if code:
            raise Unknown('docker kill failed: ' + err.decode(errors='replace')[-200:])
        code, raw, _ = await self.docker(['docker', 'inspect', cid], 30)
        if code:
            raise Unknown('inspect after kill failed')
        info = json.loads(raw)[0]
        s, host = info.get('State') or {}, info.get('HostConfig') or {}
        state.update(running=s.get('Running'), pid=s.get('Pid'), status=s.get('Status'), pid_mode=host.get('PidMode'),
                     image=info.get('Image'), mounts=[(m.get('Destination'), m.get('RW')) for m in info.get('Mounts') or ()])
        if (s.get('Running') is not False or s.get('Pid') != 0 or s.get('Status') != 'exited'
                or host.get('PidMode') not in ('', None) or self.snapshot is None or info.get('Image') != self.snapshot
                or state['mounts'] != [('/lc-trusted-keepalive', False)]):
            raise Unknown('Verifier main is not confirmed stopped: ' + json.dumps(state, default=str))
        project = ((info.get('Config') or {}).get('Labels') or {}).get('com.docker.compose.project')
        if not project:
            raise Unknown('Compose project label missing')
        code, raw, _ = await self.docker(['docker', 'ps', '-a', '-q', '--no-trunc', '--filter',
                                          'label=com.docker.compose.project=' + project], 30)
        if code:
            raise Unknown('Compose sibling listing failed')
        siblings = [c for c in raw.decode().split() if c and c != cid]
        state['siblings'] = {}
        for other in siblings:
            code, raw, _ = await self.docker(['docker', 'inspect', other], 30)
            if code:
                raise Unknown('sibling inspect failed')
            mode = (json.loads(raw)[0].get('HostConfig') or {}).get('PidMode') or ''
            state['siblings'][other] = mode
            if mode in ('container:' + cid, 'container:' + cid[:12]) or mode.startswith('container:' + cid[:12]):
                raise Unknown('a sibling shares the Verifier PID namespace')
        self.save('dig-stop-V2', state)
        return state

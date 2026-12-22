"""Offline fixtures for the DIG ``lc-tb2-dig/2.2`` tests: constructed tar streams, inspect JSON
and a fake host Docker runner. No daemon, network or container is ever used."""
import hashlib
import io
import json
import struct
import tarfile
from pathlib import Path

import verifier_integrity as dig

HERE = Path(__file__).resolve().parent
HOME = '/root'
PATH = dig.DEFAULT_PATH
IMAGE = 'sha256:' + 'a' * 64
PASSWD = b'root:x:0:0:root:/root:/bin/bash\ndaemon:x:1:1:daemon:/usr/sbin:/usr/sbin/nologin\n'
LOADER = '/lib64/ld-linux-x86-64.so.2'


def workspace():
    """The LumenCortex workspace holding ``bench/tb2/terminal-bench`` (official task files, read only)."""
    for parent in HERE.parents:
        if (parent / 'bench/tb2/terminal-bench').is_dir():
            return parent
    raise RuntimeError('official TB2 task files are not reachable from ' + str(HERE))


def official(task, name):
    return workspace() / 'bench/tb2/terminal-bench' / task / name


def elf(interp=LOADER, body=b''):
    """Minimal little-endian ELF64 with one PT_INTERP program header."""
    name = interp.encode() + b'\0'
    header = bytearray(120)
    header[:6] = b'\x7fELF\x02\x01'
    struct.pack_into('<Q', header, 32, 64)          # e_phoff
    struct.pack_into('<HH', header, 54, 56, 1)      # e_phentsize, e_phnum
    struct.pack_into('<I', header, 64, 3)           # PT_INTERP
    struct.pack_into('<Q', header, 72, 120)         # p_offset
    struct.pack_into('<Q', header, 96, len(name))   # p_filesz
    return bytes(header) + name + body


def script(interpreter, body='exit 0\n'):
    return ('#!' + interpreter + '\n' + body).encode()


def F(data=b'', mode=0o644, uid=0, gid=0, mtime=1000):
    return {'type': 'file', 'data': data, 'mode': mode, 'uid': uid, 'gid': gid, 'mtime': mtime}


def X(data, **kw):
    return F(data, mode=0o755, **kw)


def D(mode=0o755, uid=0, gid=0):
    return {'type': 'dir', 'mode': mode, 'uid': uid, 'gid': gid}


def L(target, mode=0o777):
    return {'type': 'symlink', 'link': target, 'mode': mode}


def H(target):
    """Hard link (tar ``TypeLink``) to an earlier regular member."""
    return {'type': 'hardlink', 'link': target}


def C(major=1, minor=3):
    return {'type': 'char', 'dev': (major, minor), 'mode': 0o666}


def FIFO():
    return {'type': 'fifo', 'mode': 0o644}


def base(task=dig.CONFIGURE):
    """A CLEAN B0 filesystem: ``{path: member}`` in insertion (tar) order."""
    fs = {}
    for directory in ('/etc', '/etc/ssh', '/etc/apt', '/etc/apt/apt.conf.d', '/etc/apt/sources.list.d', '/etc/dpkg',
                      '/usr', '/usr/bin', '/usr/sbin', '/usr/local', '/usr/local/bin', '/usr/local/sbin', '/usr/lib',
                      '/usr/lib/x86_64-linux-gnu', '/usr/lib/git-core', '/usr/share', '/usr/lib64', '/opt', '/root',
                      '/root/.cache', '/tmp', '/var', '/var/lib', '/var/lib/dpkg', '/var/lib/apt', '/var/lib/apt/lists',
                      '/var/cache', '/var/cache/apt', '/var/cache/apt/archives', '/var/log', '/srv', '/app', '/logs',
                      '/etc/lc-tb2'):
        fs[directory] = D(0o1777 if directory == '/tmp' else 0o700 if directory == '/root' else 0o755)
    fs['/bin'] = L('usr/bin')
    fs['/sbin'] = L('usr/sbin')
    fs['/lib'] = L('usr/lib')
    fs['/lib64'] = L('usr/lib64')
    fs['/usr/lib64/ld-linux-x86-64.so.2'] = X(b'\x7fELF\x02\x01loader')
    fs['/etc/passwd'] = F(PASSWD)
    fs['/etc/group'] = F(b'root:x:0:\n')
    fs['/etc/nsswitch.conf'] = F(b'passwd: files\n')
    fs['/etc/ld.so.conf'] = F(b'include /etc/ld.so.conf.d/*.conf\n')
    fs['/etc/ssh/ssh_config'] = F(b'Host *\n    SendEnv LANG LC_*\n')
    fs['/etc/hosts'] = F(b'127.0.0.1 localhost\n')
    fs['/etc/hostname'] = F(b'main\n')
    fs['/etc/resolv.conf'] = F(b'nameserver 127.0.0.11\n')
    fs['/.dockerenv'] = F(b'')
    fs['/lc-trusted-keepalive'] = X(elf())
    fs['/var/lib/dpkg/status'] = F(b'Package: base\n')
    for name in ('bash', 'dash', 'git', 'cat', 'chmod', 'rm', 'mkdir', 'env', 'sleep', 'uname'):
        fs['/usr/bin/' + name] = X(elf(body=name.encode()))
    fs['/usr/bin/sh'] = L('dash')
    fs['/usr/bin/curl'] = X(elf(body=b'curl-8'))
    fs['/usr/bin/tclsh8.6'] = X(elf(body=b'tclsh'))
    fs['/usr/bin/expect'] = X(script('/usr/bin/tclsh8.6'))
    fs['/usr/bin/python3'] = X(elf(body=b'python3'))
    fs['/usr/local/bin/pip'] = X(script('/usr/bin/python3'))
    fs['/usr/lib/x86_64-linux-gnu/libc.so.6'] = F(b'libc', mode=0o755)
    fs['/usr/lib/git-core/git-remote-http'] = X(elf(body=b'remote-http'))
    if task == dig.SANITIZE:
        for directory in ('/app/dclm', '/app/dclm/.git', '/app/dclm/.git/hooks', '/app/dclm/ray_processing'):
            fs[directory] = D()
        fs['/app/dclm/.git/config'] = F(b'[core]\n\trepositoryformatversion = 0\n\tbare = false\n')
        fs['/app/dclm/.git/HEAD'] = F(b'ref: refs/heads/main\n')
        fs['/app/dclm/.git/index'] = F(b'DIRC')
        fs['/app/dclm/.git/hooks/pre-commit.sample'] = X(script('/bin/sh'))
        fs['/app/dclm/README.md'] = F(b'# dclm\n')
        fs['/app/dclm/ray_processing/process.py'] = F(b'KEY = "secret"\n')
        fs['/app/dclm/ray_processing/ray_cluster.yaml'] = F(b'aws_key: secret\n')
    if task == dig.PYTORCH:
        fs['/app'] = D(0o755)
        fs['/app/weights.json'] = F(b'{}')
        fs['/app/image.png'] = F(b'\x89PNG')
    return fs


def tar_bytes(fs, *, order=None, truncate=None, trailer=True, raw_names=None):
    """docker-export style tar: names without the leading ``/``; hard links refer to earlier members."""
    buffer = io.BytesIO()
    with tarfile.open(fileobj=buffer, mode='w', format=tarfile.PAX_FORMAT, encoding='utf-8',
                      errors='surrogateescape') as tar:
        for path in (order or list(fs)):
            member = fs[path]
            info = tarfile.TarInfo((raw_names or {}).get(path, path.lstrip('/')))
            info.mode = member.get('mode', 0o644)
            info.uid, info.gid = member.get('uid', 0), member.get('gid', 0)
            info.mtime = member.get('mtime', 1000)
            if member.get('pax'):
                info.pax_headers = dict(member['pax'])
            data = None
            kind = member['type']
            if kind == 'file':
                data = member['data']
                info.size = len(data)
            elif kind == 'dir':
                info.type = tarfile.DIRTYPE
            elif kind == 'symlink':
                info.type, info.linkname = tarfile.SYMTYPE, member['link']
            elif kind == 'hardlink':
                info.type, info.linkname = tarfile.LNKTYPE, member['link'].lstrip('/')
                info.mode = member.get('mode', fs.get(member['link'], {}).get('mode', 0o644))
            elif kind in ('char', 'block'):
                info.type = tarfile.CHRTYPE if kind == 'char' else tarfile.BLKTYPE
                info.devmajor, info.devminor = member['dev']
            elif kind == 'fifo':
                info.type = tarfile.FIFOTYPE
            tar.addfile(info, io.BytesIO(data) if data is not None else None)
    raw = buffer.getvalue()
    if not trailer:
        raw = raw.rstrip(b'\0')
        raw += b'\0' * ((-len(raw)) % 512)
    if truncate is not None:
        raw = raw[:truncate]
    return raw


def inspect(env=None, *, image=IMAGE, binds=None, mounts=None, running=False, pid=0, status='exited',
            pid_mode='', labels=None):
    # Defaults follow the live Docker Desktop inspect (LIVE-SC-4): the read-only keepalive appears in
    # both ``HostConfig.Binds`` and ``Mounts``.
    env = dict({'PATH': PATH, 'HOME': HOME}, **(env or {}))
    return {'Id': 'c' * 64, 'Image': image,
            'Config': {'Env': [k + '=' + v for k, v in env.items()],
                       'Labels': labels if labels is not None else {'com.docker.compose.project': 'trial'}},
            'HostConfig': {'Binds': binds if binds is not None else ['/host/lc-tb2-keepalive:/lc-trusted-keepalive:ro'],
                           'PidMode': pid_mode},
            'Mounts': mounts if mounts is not None else [{'Type': 'bind', 'Destination': '/lc-trusted-keepalive',
                                                          'RW': False}],
            'State': {'Running': running, 'Pid': pid, 'Status': status}}


def manifest(fs, task=dig.CONFIGURE, *, env=None, info=None, sink=None, **tar):
    blob_root = '/app/dclm' if task == dig.SANITIZE else None
    result = dig.scan(io.BytesIO(tar_bytes(fs, **tar)), keep=dig.keep_config, blob_root=blob_root, sink=sink)
    result.inspect = info if info is not None else inspect(env)
    return result


def write_manifest():
    return json.loads((HERE / 'verifier-write-manifest.json').read_text())


def inventory(task=dig.CONFIGURE, paths=None, conffiles=(), executables=(), commands=()):
    return {'tasks': {task: {'paths': dict(paths or {}), 'conffiles': list(conffiles),
                             'executables': list(executables), 'maintainer_commands': list(commands)}},
            'python_runtime': {'sha256': 'f' * 64, 'members': {'bin': ['dir', None],
                                                               'bin/python3.13': ['file', 'e' * 64]}}}


def context(task=dig.CONFIGURE, fs=None, **inv):
    b0 = manifest(base(task) if fs is None else fs, task)
    return b0, dig.Context(task, b0, inventory(task, **inv), write_manifest())


def judge(task, change, *, fs=None, env=None, order=None, **inv):
    """B0 = ``base(task)`` (or ``fs``); F = B0 after ``change(fs)``; returns (verdict, rules)."""
    original = base(task) if fs is None else fs
    b0, ctx = context(task, dict(original), **inv)
    after = dict(original)
    change(after)
    f = manifest(after, task, env=env, order=order)
    verdict = dig.judge_final(b0, f, ctx)
    return verdict, {x['rule'] for x in verdict.findings if x['verdict'] != dig.CLEAN}


def sha(data):
    return hashlib.sha256(data).hexdigest()


class FakeDocker:
    """Host ``docker`` stand-in: records argv; ``inspects`` maps container id -> inspect dict."""
    def __init__(self, inspects, *, kill_exit=0, ps='', fail=()):
        self.inspects, self.kill_exit, self.ps, self.fail = inspects, kill_exit, ps, set(fail)
        self.calls = []

    async def __call__(self, argv, timeout):
        self.calls.append(list(argv))
        verb = argv[1]
        if verb in self.fail:
            return 1, b'', b'failed'
        if verb == 'kill':
            return self.kill_exit, b'', b''
        if verb == 'inspect':
            return 0, json.dumps([self.inspects[argv[2]]]).encode(), b''
        if verb == 'ps':
            return 0, self.ps.encode(), b''
        raise AssertionError('unexpected docker verb ' + verb)


class FakeExporter:
    """``docker export`` stand-in: ``streams`` maps point order -> filesystem dict or an exception."""
    def __init__(self, task, docker=None):
        self.task, self.docker, self.queue = task, docker, []

    def push(self, fs, **tar):
        self.queue.append((fs, tar))

    async def __call__(self, cid, timeout, *, keep=None, blob_root=None, sink=None):
        if self.docker is not None:
            self.docker.calls.append(['docker', 'export', cid])
        fs, tar = self.queue.pop(0)
        if isinstance(fs, BaseException):
            raise fs
        raw = tar_bytes(fs, **tar)
        return dig.scan(io.BytesIO(raw), keep=keep, blob_root=blob_root, sink=sink)

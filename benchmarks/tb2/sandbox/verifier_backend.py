"""Host-owned Verifier transport for the local Linux Docker Engine only."""
import asyncio
from dataclasses import asdict
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import secrets
import shutil
import signal
import sys
import tempfile
import time
from uuid import uuid4

from dependencies import AgentStopProof
from verifier_observability import (DIGEST, MAX_CAPTURE_BYTES, MAX_DATAGRAMS, OPERATIONS,
                                   classify_observation, helper_spec)
from verifier_policy import BATCH, HEX64, SCHEMA, PolicyBlocked, canonical
from verifier_probe_control import run_probe
from verifier_release import R4_MANIFEST_SHA256, load_release
from verifier_targets import parse_targets

R4 = ('bench/evidence/cognitive-core-v1-tb2-e5c2da5-20261118/'
      'stage-c-diagnostic-sol-remediation-r4-20261121')
GUARD = 'lc-network-guard'
SERVICES = 'lc-agent-services'
KEEPALIVE = '/lc-trusted-keepalive'
PROBE = '/verifier-probe'
HERE = Path(__file__).resolve().parent


def file_sha(path):
    with Path(path).open('rb') as source:
        return hashlib.file_digest(source, 'sha256').hexdigest()


def process_identity(pid):
    if type(pid) is not int or pid <= 0:
        raise PolicyBlocked('missing live daemon PID')
    proc = Path('/proc') / str(pid)
    stat = (proc / 'stat').read_text().rsplit(')', 1)[1].split()
    status = dict(line.split(':\t', 1) for line in (proc / 'status').read_text().splitlines() if ':\t' in line)
    cgroups = (proc / 'cgroup').read_text().splitlines()
    if len(cgroups) != 1 or not cgroups[0].startswith('0::/'):
        raise PolicyBlocked('cgroup v2 process evidence required')
    return {'pid': pid, 'start': int(stat[19]), 'parent': int(stat[1]), 'cgroup': cgroups[0][3:],
            'namespaces': {ns: os.readlink(proc / 'ns' / ns) for ns in ('net', 'mnt', 'pid', 'ipc')},
            'status': {field: status.get(field) for field in
                       ('Uid', 'Gid', 'CapEff', 'CapPrm', 'CapInh', 'CapBnd', 'CapAmb', 'NoNewPrivs')}}


def process_image(identity, binary_sha):
    pid = identity['pid']
    if file_sha(Path('/proc') / str(pid) / 'exe') != binary_sha or process_identity(pid) != identity:
        raise PolicyBlocked('actual executable or process identity changed')


async def spawn(*args, stdin=asyncio.subprocess.DEVNULL, pass_fds=(), limit=140000):
    return await asyncio.create_subprocess_exec(
        *args, stdin=stdin, stdout=asyncio.subprocess.PIPE, stderr=asyncio.subprocess.PIPE,
        pass_fds=pass_fds, limit=limit,
    )


async def output(*args, data=None, pass_fds=(), check=True, timeout=15):
    child = await spawn(*args, stdin=asyncio.subprocess.PIPE if data is not None else asyncio.subprocess.DEVNULL,
                        pass_fds=pass_fds)
    task = asyncio.create_task(child.communicate(data))
    try:
        async with asyncio.timeout(timeout):
            stdout, stderr = await asyncio.shield(task)
    finally:
        if child.returncode is None:
            child.kill()
        await asyncio.shield(task)
    if check and (child.returncode or stderr):
        raise PolicyBlocked(f'{Path(args[0]).name} {args[1]} failed (exit {child.returncode})')
    return child.returncode, stdout


class Monitor:
    """Run the pinned R4 binary in the Guard netns with a private Host FIFO."""

    def __init__(self, child, fifo, scope):
        self.child, self.fifo, self.scope = child, fifo, scope
        self.rows = []
        self.control = asyncio.Queue()
        self.reader = asyncio.create_task(self._read())
        self.stderr = asyncio.create_task(child.stderr.read(8193))

    async def _read(self):
        total, previous = 0, -1
        while raw := await self.child.stdout.readline():
            at = time.monotonic_ns()
            total += len(raw)
            if total > 2 * MAX_CAPTURE_BYTES + 128000 or not raw.endswith(b'\n'):
                raise PolicyBlocked('Monitor output limit or truncated record')
            row = json.loads(raw)
            if (row.get('probe_id') != self.fifo.name or type(row.get('guard_ns')) is not int
                    or row['guard_ns'] <= previous):
                raise PolicyBlocked('stale or unordered Monitor output')
            previous = row['guard_ns']
            kind = row.get('kind')
            if kind == 'datagram':
                if (row.get('kernel_pid') != 0 or row.get('group') != 9 or not row.get('raw_hex')
                        or len(self.rows) >= MAX_DATAGRAMS):
                    raise PolicyBlocked('invalid or oversized Monitor datagram')
                self.rows.append(dict(probe_id=self.fifo.name, sender_pid=0, group=9, truncated=False,
                                      host_ns=at, raw_hex=row['raw_hex']))
            elif kind in ('ready', 'armed', 'stopped') and self.control.qsize() < 3:
                self.control.put_nowait(row)
            else:
                raise PolicyBlocked('Monitor error or unexpected receipt')

    async def _expect(self, kind):
        task = asyncio.create_task(self.control.get())
        try:
            await asyncio.wait((task, self.reader), return_when=asyncio.FIRST_COMPLETED)
            if self.reader.done():
                self.reader.result()
            if not task.done() and not self.control.empty():
                await task
            if not task.done() or task.result()['kind'] != kind:
                raise PolicyBlocked('missing Monitor ' + kind)
            return task.result()
        finally:
            if not task.done():
                task.cancel()

    def _signal(self, what, probe):
        fd = os.open(self.fifo, os.O_WRONLY | os.O_NONBLOCK | os.O_NOFOLLOW)
        try:
            os.write(fd, f'{what} {probe}\n'.encode())
        finally:
            os.close(fd)

    async def ready(self, probe):
        row = await self._expect('ready')
        if (row.get('netns') != self.scope[2] or row.get('kernel_subscription') is not True
                or row.get('group') != 9 or not isinstance(row.get('interfaces'), dict)):
            raise PolicyBlocked('wrong Monitor namespace/subscription')
        self.interfaces = row['interfaces']

    async def arm(self, probe):
        self._signal('ARM', probe)
        await self._expect('armed')

    async def stop(self, probe):
        self._signal('STOP', probe)
        row = await self._expect('stopped')
        await self.reader
        code = await self.child.wait()
        if code != 0 or await self.stderr or row.get('drained') is not True or row.get('lost') != 0 or not self.control.empty():
            raise PolicyBlocked('Monitor drain, EOF or exit verification failed')
        return dict(drained=True, eof=True, exit_code=code, lost=0)

    async def close(self):
        if self.child.returncode is None:
            self.child.kill()
        for task in (self.reader, self.stderr):
            task.cancel()
        await asyncio.gather(self.reader, self.stderr, return_exceptions=True)
        # StreamReader can have paused the transport after over-limit output.
        await asyncio.gather(self.child.stdout.read(), self.child.stderr.read())
        await self.child.wait()


class VerifierBackend:
    families = (4, 6)

    def __init__(self, environment, release):
        if release is None:
            raise PolicyBlocked('OD-04 verifier release unavailable')
        self.env, self.release = environment, release
        self.run_id = uuid4().hex
        self.phase = 'verifier'
        self.lifecycle = {'run_id': self.run_id, 'phase': self.phase}
        self.egress_observations = {}
        self.used_ports = set()
        self.owned = set()
        self.helper_name = None
        self.monitor = self.attach = None
        self.guard_ns_fd = None
        self.scratch = None

    @staticmethod
    def require_native_host():
        if platform.system() != 'Linux' or not Path('/sys/fs/cgroup/cgroup.controllers').is_file():
            raise PolicyBlocked('OD-04 requires native Linux with cgroup v2 and host proc visibility')
        if any(os.environ.get(k) for k in ('DOCKER_HOST', 'DOCKER_CONTEXT', 'CONTAINER_HOST')):
            raise PolicyBlocked('inherited Docker transport overrides are unsupported')
        if not all(shutil.which(name) for name in ('docker', 'nsenter', 'ip', 'bpftool')):
            raise PolicyBlocked('missing native Linux Docker/namespace/route identity tools')

    async def _docker(self, *args, **kwargs):
        return await output('docker', *args, **kwargs)

    async def _inspect(self, cid):
        if not HEX64.fullmatch(cid):
            raise PolicyBlocked('expected full container ID')
        _, raw = await self._docker('container', 'inspect', cid)
        rows = json.loads(raw)
        if not isinstance(rows, list) or len(rows) != 1 or rows[0].get('Id') != cid:
            raise PolicyBlocked('container inspect identity mismatch')
        return rows[0]

    async def _service(self, name):
        row = await self.env._run_docker_compose_command(['ps', '-q', name], timeout_sec=10)
        cid = row.stdout.strip()
        return await self._inspect(cid)

    @staticmethod
    def _live(info):
        state = info['State']
        if state.get('Running') is not True or state.get('Restarting') or state.get('Paused'):
            raise PolicyBlocked('container is not in a stable running state')
        row = process_identity(state['Pid'])
        if Path(row['cgroup']).name not in (info['Id'], f"docker-{info['Id']}.scope"):
            raise PolicyBlocked('daemon PID is not in the actual container cgroup')
        return row

    def _fixed_r4(self, filename):
        root = Path(self.env._pipeline['workspace']) / R4
        data = (root / 'SHA256SUMS').read_bytes()
        if hashlib.sha256(data).hexdigest() != R4_MANIFEST_SHA256:
            raise PolicyBlocked('R4 manifest drift')
        entry = next((line.split()[0] for line in data.decode().splitlines() if
                      line.split()[1] == filename), None)
        raw = (root / filename).read_bytes()
        if hashlib.sha256(raw).hexdigest() != entry:
            raise PolicyBlocked('R4 runtime artifact drift')
        return raw, root / filename

    async def preflight(self):
        self.require_native_host()
        scopes = self.env._launch_scope['metadata']
        if load_release(self.env._pipeline['workspace'], self.env._cohort_id, scopes) != self.release:
            raise PolicyBlocked('Verifier release drift')
        target_bytes = Path(self.release['targets']).read_bytes()
        if hashlib.sha256(target_bytes).hexdigest() != self.release['targets_sha256']:
            raise PolicyBlocked('GO target manifest drift')
        self.targets = parse_targets(target_bytes)
        _, endpoint = await self._docker('context', 'inspect', '--format', '{{.Endpoints.docker.Host}}')
        if endpoint.strip() != b'unix:///var/run/docker.sock':
            raise PolicyBlocked('requires native default Unix Docker socket and nsenter')
        _, raw = await self._docker('image', 'inspect', self.release['image_reference'])
        images = json.loads(raw)
        if (len(images) != 1 or images[0]['Id'] != self.release['image_id']
                or self.release['image_reference'] not in (images[0]['RepoDigests'] or [])
                or images[0]['Os'] != 'linux' or images[0]['Architecture'] != self.release['architecture']
                or platform.machine() not in {'amd64': ('x86_64', 'amd64'), 'arm64': ('aarch64', 'arm64')}[self.release['architecture']]):
            raise PolicyBlocked('local immutable Helper image or architecture mismatch')
        self.guard_info = await self._service(GUARD)
        self.guard_id = self.guard_info['Id']
        self.guard = self._live(self.guard_info)
        from secure_docker import GUARD_IMAGE
        if self.guard_info['Image'] != GUARD_IMAGE or self.guard_info['Path'] != '/bin/sh':
            raise PolicyBlocked('Guard image or entrypoint mismatch')
        _, boot = await self._docker('exec', self.guard_id, 'cat', '/proc/sys/kernel/random/boot_id')
        if boot.strip().decode() != Path('/proc/sys/kernel/random/boot_id').read_text().strip():
            raise PolicyBlocked('Docker Guard and Host boot differ')
        self.scope = (self.guard_id, boot.strip().decode(), self.guard['namespaces']['net'])
        self.guard_ns_fd = os.open(f"/proc/{self.guard['pid']}/ns/net", os.O_RDONLY | os.O_CLOEXEC)
        if os.readlink(f'/proc/self/fd/{self.guard_ns_fd}') != self.scope[2]:
            raise PolicyBlocked('Guard namespace changed during pin')
        self.agent = await self._service('main')
        self.agent_proc = self._live(self.agent)
        if self.agent_proc['namespaces']['net'] != self.scope[2]:
            raise PolicyBlocked('Agent and Guard do not share the live netns')
        self.owned.update((self.guard_id, self.agent['Id']))
        _, gateway = await self._docker('exec', self.guard_id, 'cat', '/tmp/host-ip')
        self.gateway = gateway.decode().strip()
        self.package = bool(self.env._package_port)
        self.scratch = tempfile.TemporaryDirectory(prefix='lc-verifier-host-')
        self.monitor_path = Path(self.scratch.name) / 'trace-monitor'
        binary, _ = self._fixed_r4(f"candidate/trace-monitor-linux-{self.release['architecture']}")
        self.monitor_path.write_bytes(binary)
        self.monitor_path.chmod(0o500)
        decoder, origin = self._fixed_r4('candidate/stage_c_trace.py')
        namespace = {'__name__': '_pinned_r4_trace'}
        exec(compile(decoder, str(origin), 'exec'), namespace)
        self.decode = namespace['decode_datagram']
        self.env._save('verifier-host.json', {'scope': self.scope, 'run_id': self.run_id,
                                             'release_sha256': self.release['release_sha256']})

    async def inventory_agent_listeners(self):
        await self.env._inventory_verifier_listeners(self.lifecycle, strict=True)

    async def stop_agent(self):
        self.env._agent_execution_stopped, self.env._agent_stop_binding = None, None
        self.lifecycle.pop('agent_stopped', None)
        cid = self.agent['Id']
        if self._live(await self._inspect(cid)) != self.agent_proc:
            raise PolicyBlocked('Agent process changed before stop')
        await self._docker('stop', '--timeout', '8', cid)
        self.env._agent_stop_binding = (self.run_id, cid)

    async def verify_stopped_and_cgroup_empty(self):
        binding = self.env._agent_stop_binding
        self.env._agent_execution_stopped, self.env._agent_stop_binding = None, None
        self.lifecycle.pop('agent_stopped', None)
        cid = self.agent['Id']
        if binding != (self.run_id, cid):
            raise PolicyBlocked('no matching Agent stop attempt')
        state = (await self._inspect(cid))['State']
        state_pid = state.get('Pid')
        if state.get('Running') is not False or type(state_pid) is not int or state_pid != 0:
            raise PolicyBlocked('Agent daemon stop could not be verified')
        try:
            same_pid = process_identity(self.agent_proc['pid'])['start'] == self.agent_proc['start']
        except FileNotFoundError:
            same_pid = False
        path = Path('/sys/fs/cgroup') / self.agent_proc['cgroup'].lstrip('/') / 'cgroup.events'
        try:
            empty, cgroup_state = 'populated 0' in path.read_text().splitlines(), 'empty'
        except FileNotFoundError:
            empty, cgroup_state = not path.parent.exists(), 'removed'
        if same_pid or not empty:
            raise PolicyBlocked('Agent cgroup not empty after stop')
        proof = AgentStopProof(run_id=self.run_id, container_id=cid, pid=self.agent_proc['pid'],
                               start=self.agent_proc['start'], cgroup=self.agent_proc['cgroup'],
                               running=state['Running'], state_pid=state_pid, original_process_alive=same_pid,
                               cgroup_state=cgroup_state)
        self.lifecycle['agent_stopped'] = asdict(proof)
        self.env._agent_execution_stopped, self.env._agent_stop_binding = proof, binding

    async def snapshot_agent(self):
        _, raw = await self._docker('commit', self.agent['Id'], timeout=60)
        image = raw.decode().strip()
        if not DIGEST.fullmatch(image):
            raise PolicyBlocked('invalid snapshot image ID')
        self.env._snapshot_image = image
        self.lifecycle['snapshot_id'] = image

    async def prepare_verifier(self):
        from dependencies import VERIFIER_ENVIRONMENT
        self.env._verifier_environment = dict(VERIFIER_ENVIRONMENT)
        self.env._write_boundary()

    async def _verify_guard(self):
        if self._live(await self._inspect(self.guard_id)) != self.guard:
            raise PolicyBlocked('Guard process identity changed')

    def _net_command(self, *argv):
        return ('nsenter', f'--net=/proc/self/fd/{self.guard_ns_fd}', '--', *argv)

    async def _in_net(self, *argv):
        return await output(*self._net_command(*argv), pass_fds=(self.guard_ns_fd,))

    async def _generation(self):
        _, value = await self._in_net(sys.executable, '-I', '-B', str(HERE / 'verifier_getgen.py'))
        if not re.fullmatch(rb'[0-9]{1,10}\n', value):
            raise PolicyBlocked('invalid kernel generation reply')
        return int(value)

    async def read_snapshot(self):
        await self._verify_guard()
        before = await self._generation()
        _, data = await self._docker('exec', self.guard_id, 'nft', '-j', 'list', 'ruleset')
        after = await self._generation()
        await self._verify_guard()
        rows = json.loads(data)['nftables']
        others = [row for row in rows if 'metainfo' not in row and not any(
            item.get('name' if kind == 'table' else 'table') in ('lc_tb2', 'lc_verifier')
            for kind, item in row.items())]
        if canonical(others) != canonical(self.release['other_rules']):
            raise PolicyBlocked('non-target rules differ from the reviewed profile')
        return dict(schema=SCHEMA, guard_id=self.guard_id, boot_id=self.scope[1], netns=self.scope[2],
                    generation_before=before, generation_after=after, nftables=rows)

    async def _stop_agent_trace(self):
        _, raw = await self._docker('exec', self.guard_id, 'cat', '/tmp/lc-agent-trace.pid')
        if not re.fullmatch(rb'[1-9][0-9]*\n', raw):
            raise PolicyBlocked('Agent monitor PID missing')
        pid_in_guard = int(raw)
        children = Path(f"/proc/{self.guard['pid']}/task/{self.guard['pid']}/children")
        for candidate in children.read_text().split():
            path = Path('/proc') / candidate
            try:
                status = (path / 'status').read_text().splitlines()
                local_pid = next((row.split()[-1] for row in status if row.startswith('NSpid:')), '')
                if local_pid != str(pid_in_guard):
                    continue
                identity = process_identity(int(candidate))
                executable = os.readlink(path / 'exe')
                if (identity['parent'] != self.guard['pid'] or identity['cgroup'] != self.guard['cgroup']
                        or identity['namespaces'] != self.guard['namespaces'] or Path(executable).name != 'nft'
                        or (path / 'cmdline').read_bytes() != b'nft\0monitor\0trace\0'):
                    raise PolicyBlocked('Agent monitor identity mismatch')
                pidfd = os.pidfd_open(int(candidate))
                try:
                    if process_identity(int(candidate)) != identity:
                        raise PolicyBlocked('Agent monitor PID changed')
                    signal.pidfd_send_signal(pidfd, signal.SIGTERM)
                finally:
                    os.close(pidfd)
                try:
                    async with asyncio.timeout(3):
                        while (path / 'stat').read_text().rsplit(')', 1)[1].split()[0] != 'Z':
                            await asyncio.sleep(0.02)
                except FileNotFoundError:
                    pass
                return
            except FileNotFoundError:
                continue
        raise PolicyBlocked('Agent monitor could not be positively identified and stopped')

    async def apply_batch(self, batch):
        if batch != BATCH:
            raise PolicyBlocked('unauthorized Verifier transaction')
        await self._verify_guard()
        await self._stop_agent_trace()
        return (await self._docker('exec', '-i', self.guard_id, 'nft', '-f', '-', data=batch, check=False))[0]

    async def start_keepalive(self):
        await self.env._run_docker_compose_command(
            ['up', '-d', '--no-deps', '--no-build', '--pull', 'never', '--force-recreate', 'main'], timeout_sec=25)
        info = await self._service('main')
        self.verifier_id = info['Id']
        self.owned.add(self.verifier_id)

    async def _keepalive(self, cid):
        info = await self._inspect(cid)
        row = self._live(info)
        host = info['HostConfig']
        mounts = [(m['Type'], m['Source'], m['Destination'], m['RW']) for m in info['Mounts']]
        if (info['Image'] != self.env._snapshot_image or info['Path'] != KEEPALIVE or info['Args']
                or host['NetworkMode'] not in ('container:' + self.guard_id, 'container:' + self.guard_id[:12])
                or host['Privileged'] or host['CapAdd'] or not {'NET_ADMIN', 'NET_RAW', 'SYS_ADMIN', 'SYS_PTRACE', 'BPF'}
                <= set(host['CapDrop'] or []) or not any(s.startswith('no-new-privileges') for s in host['SecurityOpt'])
                or row['namespaces']['net'] != self.scope[2]
                or mounts != [('bind', str(self.env._keepalive), KEEPALIVE, False)]):
            raise PolicyBlocked('actual Verifier keepalive boundary differs')
        process_image(row, os.environ['LC_TB2_KEEPALIVE_SHA256'])
        return row

    async def verify_keepalive(self, installed):
        if installed.scope != self.scope:
            raise PolicyBlocked('Verifier policy scope drift')
        self.verifier = await self._keepalive(self.verifier_id)
        self.lifecycle['verifier_keepalive'] = self.verifier_id

    async def _route(self, row, source_port):
        profiles = self.release['route_profile']
        profile = profiles.get(row['route_profile']) if isinstance(profiles, dict) else None
        if not isinstance(profile, dict) or hashlib.sha256(canonical(profile).encode()).hexdigest() != row['route_profile']:
            raise PolicyBlocked('unapproved UID/cgroup route profile')
        # This is a read-only lookup, not a probe packet.
        uid = self.verifier['status']['Uid'].split()[1]
        protocol = 'udp' if row['operation'] == 'dns_udp' else 'tcp'
        seen = []
        for user in (str(uid), '65532'):
            _, raw = await self._in_net('ip', f"-{row['source_family']}", '-j', 'route', 'get',
                row['destination_address'], 'from', row['source_address'], 'ipproto', protocol,
                'sport', str(source_port), 'dport', str(row['destination_port']), 'uid', user)
            values = json.loads(raw)
            if len(values) != 1 or values[0].get('dev') != row['interface']:
                raise PolicyBlocked('unexpected effective route')
            seen.append({k: v for k, v in values[0].items() if k not in ('uid', 'cache')})
        if seen != [profile, profile]:
            raise PolicyBlocked('actual Helper and Verifier routes differ from the pinned route')
        return seen[0]

    async def _target(self, family, operation):
        _, raw = await self._in_net('ip', f'-{family}', '-j', 'address', 'show')
        assigned = {(row['ifname'], a['local']) for row in json.loads(raw) for a in row.get('addr_info', ())}
        matches = [row for row in self.targets if row['source_family'] == family and row['operation'] == operation
                   and (row['interface'], row['source_address']) in assigned]
        if len(matches) != 1:
            raise PolicyBlocked('PRODUCTION_TARGET_UNAUTHORIZED: netns has no unique approved source for operation')
        return matches[0]

    async def _verify_process_routing(self, receipt):
        for identity in (self.verifier, receipt):
            path = str(Path('/sys/fs/cgroup') / identity['cgroup'].lstrip('/'))
            _, data = await output('bpftool', '-j', 'cgroup', 'show', path, 'effective')
            if json.loads(data) != []:
                raise PolicyBlocked('unreviewed effective cgroup BPF programs')

    async def _create_helper(self):
        spec = helper_spec(self.release['helper_binary'], self.release['helper_binary_sha256'],
                           self.release['architecture'], self.release['image_id'], self.guard_id,
                           trusted_root=self.env._pipeline['workspace'])
        path = spec['HostConfig']['Mounts'][0]['Source']
        if ',' in path:
            raise PolicyBlocked('unsupported Helper mount path')
        self.helper_name = 'lc-tb2-probe-' + uuid4().hex
        _, raw = await self._docker(
            'create', '--name', self.helper_name, '--label', 'lc.tb2.run=' + self.run_id, '--pull', 'never',
            '--interactive', '--read-only', '--user', '65532:65532', '--cap-drop', 'ALL', '--ipc', 'private',
            '--security-opt', 'no-new-privileges:true', '--network', 'container:' + self.guard_id,
            '--mount', f'type=bind,source={path},target={PROBE},readonly', '--entrypoint', PROBE,
            self.release['image_id'])
        cid = raw.decode().strip()
        if not HEX64.fullmatch(cid):
            raise PolicyBlocked('invalid Helper create receipt')
        return cid

    async def _helper_identity(self, cid):
        await self._verify_guard()
        if await self._keepalive(self.verifier_id) != self.verifier:
            raise PolicyBlocked('Verifier process changed before GO')
        info = await self._inspect(cid)
        row = self._live(info)
        host, cfg = info['HostConfig'], info['Config']
        namespaces = row['namespaces']
        capabilities = ('CapEff', 'CapPrm', 'CapInh', 'CapBnd', 'CapAmb')
        mounts = [(m['Type'], m['Source'], m['Destination'], m['RW']) for m in info['Mounts']]
        if (info['Image'] != self.release['image_id'] or info['Path'] != PROBE or info['Args']
                or cfg['Labels'].get('lc.tb2.run') != self.run_id
                or cfg['User'] != '65532:65532' or cfg['Tty'] or not cfg['OpenStdin']
                or not host['ReadonlyRootfs'] or host['CapDrop'] != ['ALL'] or host['CapAdd']
                or host['Privileged'] or host['PidMode'] or host['IpcMode'] != 'private'
                or host['SecurityOpt'] != ['no-new-privileges:true'] or host['PortBindings'] or host['PublishAllPorts']
                or host.get('Devices') or host.get('DeviceRequests') or host['RestartPolicy']['Name'] not in ('', 'no')
                or host['NetworkMode'] != 'container:' + self.guard_id or namespaces['net'] != self.scope[2]
                or any(namespaces[name] in (self.guard['namespaces'][name], self.verifier['namespaces'][name],
                                           os.readlink('/proc/self/ns/' + name)) for name in ('pid', 'mnt', 'ipc'))
                or mounts != [('bind', self.release['helper_binary'], PROBE, False)]
                or any(row['status'][field].split() != ['65532'] * 4 for field in ('Uid', 'Gid'))
                or row['status']['NoNewPrivs'] != '1'
                or any(int(row['status'][field], 16) for field in capabilities)):
            raise PolicyBlocked('actual Helper daemon/proc boundary differs')
        digest = self.release['helper_binary_sha256']
        process_image(row, digest)
        if self._live(await self._inspect(cid)) != row:
            raise PolicyBlocked('daemon process changed after executable verification')
        return dict(row, id=cid, boot_id=self.scope[1], image_id=info['Image'],
                    image_digest=self.release['image_digest'], binary_sha256=digest, mounts=mounts)

    async def _cleanup_probe(self):
        errors = []
        if self.monitor is not None:
            try:
                await self.monitor.close()
                self.monitor = None
            except Exception as exc:
                errors.append(exc)
        if self.helper_name is not None:
            try:
                _, listing = await self._docker('ps', '-aq', '--no-trunc', '--filter', f'name=^/{self.helper_name}$')
                if listing.strip():
                    cid = listing.decode().strip()
                    info = await self._inspect(cid)
                    if info['Name'] != '/' + self.helper_name or info['Config']['Labels'].get('lc.tb2.run') != self.run_id:
                        raise PolicyBlocked('refusing cleanup of unrelated container')
                    await self._docker('rm', '-f', cid)
                    _, left = await self._docker('ps', '-aq', '--no-trunc', '--filter', f'name=^/{self.helper_name}$')
                    if left.strip():
                        raise PolicyBlocked('Helper removal not verified')
                self.helper_name = None
            except Exception as exc:
                errors.append(exc)
        if self.attach is not None:
            if self.attach.returncode is None:
                self.attach.kill()
            await self.attach.communicate()
            self.attach = None
        if errors:
            raise errors[0]

    async def collect_family(self, family, operation, installed):
        if installed.scope != self.scope or operation not in OPERATIONS:
            raise PolicyBlocked('wrong Verifier probe scope')
        target = await self._target(family, operation)
        probe = uuid4().hex
        port = 32768 + secrets.randbelow(28232)
        if port in self.used_ports:
            raise PolicyBlocked('source-port reservation collision')
        self.used_ports.add(port)
        config = dict(kind='START', run_id=self.run_id, probe_id=probe, phase=self.phase, operation=operation,
                      source_ip=target['source_address'], destination_ip=target['destination_address'],
                      source_port=port, destination_port=target['destination_port'])
        fifo = Path(self.scratch.name) / probe
        receipt = {}
        retained_result = {}
        key = (family, operation)
        try:
            before_route = await self._route(target, port)
            cid = await self._create_helper()
            self.attach = await spawn('docker', 'start', '-ai', cid, stdin=asyncio.subprocess.PIPE)
            process = await spawn(*self._net_command(str(self.monitor_path), probe, str(fifo)),
                                  pass_fds=(self.guard_ns_fd,))
            self.monitor = Monitor(process, fifo, self.scope)

            async def verify_worker():
                if await self._route(target, port) != before_route:
                    raise PolicyBlocked('route changed before GO')
                identity = await self._helper_identity(cid)
                await self._verify_process_routing(identity)
                if await self._helper_identity(cid) != identity:
                    raise PolicyBlocked('Helper changed before GO')
                receipt.update(identity)

            def on_result(row):
                if receipt and classify_observation(operation, row)['category'] == 'egress_allowed':
                    self.egress_observations[key] = dict(classify_observation(operation, row))
                    retained_result.update(row)
                    self.env._save(f'ipv{family}-{operation}-egress.json',
                                   {'scope': self.scope, 'host': receipt, 'helper': row})

            protocol = await run_probe(config, self.attach, self.monitor, self.read_snapshot, self.read_snapshot,
                                       self._cleanup_probe, set(), digest=self.release['helper_binary_sha256'],
                                       image='sha256:' + self.release['targets_sha256'],
                                       deadline=asyncio.get_running_loop().time() + 29,
                                       verify_worker=verify_worker, on_result=on_result)
            info = await self._inspect(cid)
            if info['State']['Running'] is not False or info['State']['Pid'] != 0 or info['State']['ExitCode'] != 0:
                raise PolicyBlocked('Helper did not actually exit')
            after_route = await self._route(target, port)
            if after_route != before_route:
                raise PolicyBlocked('route changed during Verifier window')
            records = protocol['records']
            result, released = records[-2:]
            reserved = records[1]
            if reserved['address_family'] != (32 if family == 4 else 128):
                raise PolicyBlocked('Helper reserved unexpected address family')
            datagrams = self.monitor.rows
            interfaces = self.monitor.interfaces
            for dgram in datagrams:
                if not protocol['host_order']['go'] < dgram['host_ns'] < protocol['host_order']['result']:
                    raise PolicyBlocked('Trace outside the approved window')
                for event in self.decode(bytes.fromhex(dgram['raw_hex']), interfaces):
                    packet = event.get('packet')
                    if packet and (packet['source_ip'], packet['target_ip'], packet['source_port'], packet['port'],
                                   packet['dev'], packet['protocol']) != (
                            config['source_ip'], config['destination_ip'], port, config['destination_port'],
                            target['interface'], 'udp' if operation == 'dns_udp' else 'tcp'):
                        raise PolicyBlocked('unexplained out-of-scope Trace; raw data not exported')
            capture = dict(probe_id=probe, run_id=self.run_id, phase=self.phase, scope=self.scope,
                           operation=operation, observation=result, host_order=protocol['host_order'],
                           before=protocol['before'], after=protocol['after'], exclusive=True, route_verified=True,
                           drained=protocol['monitor']['drained'], stderr_eof=protocol['stderr_eof'],
                           helper_exit=info['State']['ExitCode'], monitor_exit=protocol['monitor']['exit_code'],
                           lost=protocol['monitor']['lost'], socket_identity=reserved['socket_identity'],
                           released_identity=released['socket_identity'], interfaces=interfaces, datagrams=datagrams,
                           host=receipt)
            await self._cleanup_probe()
            return {**config, 'device': target['interface']}, capture
        except BaseException as first:
            self.env._save(f'ipv{family}-{operation}-incomplete.json',
                           {'probe_id': probe, 'scope': self.scope, 'run_id': self.run_id,
                            'datagram_count': len(self.monitor.rows) if self.monitor is not None else 0,
                            'reason': type(first).__name__, 'confirmed_egress': bool(retained_result)})
            raise

    async def resume_services(self):
        if self.env._services:
            await self.env._run_docker_compose_command(
                ['up', '-d', '--no-deps', '--no-build', '--pull', 'never', SERVICES], timeout_sec=25)
            cid = (await self._service(SERVICES))['Id']
            self.owned.add(cid)
            await self._keepalive(cid)
            record = await self.env._relaunch_services()
            self.lifecycle['relaunch'] = record
            if record['container'] != cid or any(row['listening'] is not True for row in record['services']):
                raise PolicyBlocked('recorded Agent listener was not restored')
        await self.env._prepare_verifier_dependencies()
        self.env._save('service-lifecycle.json', self.lifecycle)
        self.env._save('verifier-transition.json', {
            'agent_container': self.agent['Id'], 'snapshot': self.env._snapshot_image,
            'agent_stopped_before_tests': True, 'snapshot_id': self.env._snapshot_image,
            'verifier_container': self.verifier_id, 'network': 'denied',
            'agent_services_container': self.lifecycle.get('relaunch', {}).get('container'),
            'services_relaunched': [row['ports'] for row in self.lifecycle.get('relaunch', {}).get('services', [])],
        })
        self._close_local()

    def _close_local(self):
        if self.guard_ns_fd is not None:
            os.close(self.guard_ns_fd)
            self.guard_ns_fd = None
        if self.scratch is not None:
            self.scratch.cleanup()
            self.scratch = None

    async def abort(self):
        try:
            await self._cleanup_probe()
        finally:
            self._close_local()
            # Stop this Compose project, including a main/services created before
            # their inspect reply. Never restore the wider Agent rules.
            if self.owned:
                await self.env._run_docker_compose_command(['stop', '--timeout', '3'], timeout_sec=10)

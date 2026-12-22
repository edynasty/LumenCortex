"""Offline fixtures for the Agent-stop readiness fix (GPT6-WP12-003).

Docker, /proc, cgroupfs and frozen-artifact resolution are stubs. The stop proof, installer
guard, resume_services, data preparation, transition and /tests gate are real code. This is
not Docker or Linux evidence.
"""
import asyncio
import dataclasses
import hashlib
import json
import os
import pathlib
import tempfile
import unittest
from contextlib import ExitStack, contextmanager
from datetime import datetime
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

import dependencies
from admission import launch_scope
from harbor.environments.docker.docker import DockerEnvironment
from harbor.models.task.config import EnvironmentConfig
from harbor.models.trial.paths import TrialPaths
from pipeline import COGNITIVE_V1_MINIMAL_COHORT
from secure_docker import SecureDocker
from stage_c_wp1_adapter import publish_stage_c_marker
from test_verifier_backend import TwoFamilies
from verifier_backend import VerifierBackend
from verifier_observability import OPERATIONS
from verifier_policy import BATCH, PolicyBlocked

AGENT = 'a' * 64
VERIFIER = 'b' * 64
SERVICES_ID = 'd' * 64
SNAPSHOT = 'sha256:' + 'c' * 64
CGROUP = '/system.slice/docker-' + AGENT + '.scope'
TASK = 'pytorch-model-cli'
STOP_REQUIRED = 'verifier dependencies must be installed only after every Agent process has stopped'
INSTALL_STEPS = ['probe-verifier-user', 'prepare-dependency-root', 'verify-uploaded-artifacts', 'install-uv-binaries',
                 'install-uv-env-shim', 'install-managed-python', 'write-uv-config-system', 'write-uv-config-user',
                 'write-pip-config', 'clear-apt-caches', 'uv-managed-python-resolution', 'uvx-offline-resolution',
                 'finalize-ownership']
INSTALL_UPLOADS = ['/opt/lc-deps/uv', '/opt/lc-deps/uvx', '/opt/lc-deps/python-runtime.tar.gz',
                   '/opt/lc-deps/requirements.lock', '/opt/lc-deps/wheels/pytest-8.4.1-py3-none-any.whl',
                   '/opt/lc-deps/SHA256SUMS']


class ReadinessPassed(Exception):
    """Sentinel: the real installer guard let the call through to plan resolution."""


class Base(unittest.TestCase):
    def root(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        return Path(tmp.name).resolve()


def acceptance_environment(root):
    base = Path(tempfile.mkdtemp(dir=root))
    (base / TASK / 'environment').mkdir(parents=True)
    keepalive = base / 'keepalive'
    keepalive.write_bytes(b'keepalive fixture')
    environ = {'LC_TB2_KEEPALIVE': str(keepalive),
               'LC_TB2_KEEPALIVE_SHA256': hashlib.sha256(b'keepalive fixture').hexdigest()}
    with patch.dict(os.environ, environ), launch_scope('environment-acceptance', {}):
        return SecureDocker(environment_dir=base / TASK / 'environment', environment_name=TASK, session_id='wp12-003',
                            trial_paths=TrialPaths(trial_dir=base / 'trial'),
                            task_env_config=EnvironmentConfig(docker_image='fixture:latest'))


def agent_backend(env, after_stop=None):
    backend = VerifierBackend(env, {'fixture': True})
    backend.agent = {'Id': AGENT}
    backend.agent_proc = {'pid': 4242, 'start': 777, 'cgroup': CGROUP}
    backend.verifier_id = VERIFIER
    backend.calls = []

    async def inspect(cid):
        assert cid == AGENT
        if not any(call[0] == 'stop' for call in backend.calls):
            return {'Id': cid, 'State': {'Running': True, 'Pid': 4242}}
        return {'Id': cid, 'State': after_stop or {'Running': False, 'Pid': 0}}

    async def docker(*args, **kwargs):
        backend.calls.append(args)
        return 0, b''

    backend._inspect = inspect
    backend._docker = docker
    backend._live = lambda info: dict(backend.agent_proc)
    return backend


def cgroupfs(root, events='populated 0\nfrozen 0\n', directory=True):
    real = pathlib.Path
    base = root / 'cgroupfs'
    if directory:
        target = base / CGROUP.lstrip('/')
        target.mkdir(parents=True, exist_ok=True)
        if events is not None:
            (target / 'cgroup.events').write_text(events)

    def make(*parts):
        if parts == ('/sys/fs/cgroup',):
            return base
        return real(*parts)

    return patch('verifier_backend.Path', new=make)


def process(gone=True, start=777):
    if gone:
        return patch('verifier_backend.process_identity', side_effect=FileNotFoundError('fixture'))
    return patch('verifier_backend.process_identity', return_value={'start': start})


async def stop_then_verify(backend):
    await backend.stop_agent()
    await backend.verify_stopped_and_cgroup_empty()


def verified(env, root, *, events='populated 0\nfrozen 0\n', directory=True, gone=True, start=777, after_stop=None):
    backend = agent_backend(env, after_stop)
    with cgroupfs(root, events=events, directory=directory), process(gone, start):
        asyncio.run(stop_then_verify(backend))
    return backend


def install(env, root):
    return asyncio.run(dependencies.install_verifier_dependencies(env, root / 'deps', TASK))


def fixtures(root):
    deps = root / 'deps'
    deps.mkdir(parents=True)

    def artifact(role, name, data):
        path = deps / name
        path.write_bytes(data)
        return dependencies.Artifact(role, path, hashlib.sha256(data).hexdigest(), len(data))

    lock = artifact('lock', 'requirements.lock', b'pytest==8.4.1\n')
    wheel = artifact('wheel', 'pytest-8.4.1-py3-none-any.whl', b'wheel fixture')
    uv = artifact('uv', 'uv', b'uv fixture')
    uvx = artifact('uvx', 'uvx', b'uvx fixture')
    runtime = artifact('python-runtime', 'python-runtime.tar.gz', b'runtime fixture')
    manifest = deps / 'manifest.json'
    manifest.write_text('{}\n')
    mnist = root / 'mnist'
    mnist.mkdir()
    name, data = 't10k-labels-idx1-ubyte.gz', b'mnist fixture'
    (mnist / name).write_bytes(data)
    assets = root / 'assets'
    assets.mkdir()
    (assets / 'MNIST_SOURCE.json').write_text(json.dumps({
        'source': 'fixture', 'reuse_from': str(mnist),
        'files': [{'file': name, 'sha256': hashlib.sha256(data).hexdigest(), 'md5': hashlib.md5(data).hexdigest(),
                   'rawSha256': '0' * 64}]}))
    return dependencies.TaskDependencyPlan(
        task_id=TASK, dependency_root=deps, artifacts_dir=deps, manifest_path=manifest,
        manifest_sha256=hashlib.sha256(manifest.read_bytes()).hexdigest(), lock=lock, pins=('pytest==8.4.1',),
        wheels=(wheel,), uv=uv, uvx=uvx, python_runtime=runtime, apt_status='NOT_REQUIRED', apt_requested=(),
        debs=())


class DockerBoundary:
    """Stand-in for Harbor docker exec/upload; records every command and upload target."""

    def __init__(self, env, timeline, fail_on=None):
        self.env, self.timeline, self.fail_on = env, timeline, fail_on
        self.commands, self.uploads, self.published, self.states = [], [], [], {}

    def _mark(self, name):
        self.timeline.append(name)
        self.states[name] = (type(getattr(self.env, '_agent_execution_stopped', None)).__name__,
                             getattr(self.env, '_verification_started', None))

    async def exec(self, command, cwd=None, env=None, timeout_sec=None, user=None):
        self.commands.append(command)
        if '$(id -u)' in command:
            self._mark('dependency-install')
        if command == 'mkdir -p /app/data/MNIST/raw':
            self._mark('data-preparation')
        if self.fail_on and self.fail_on in command:
            return SimpleNamespace(return_code=1, stdout='', stderr='fixture failure')
        if '$(id -u)' in command:
            return SimpleNamespace(return_code=0, stdout='0\n0\n/root\n', stderr='')
        return SimpleNamespace(return_code=0, stdout='', stderr='')

    async def upload_file(self, source, target):
        self.uploads.append(str(target))

    async def upload_dir(self, source, target):
        self.published.append(str(target))
        self._mark('publish')

    def patches(self):
        return [patch.object(DockerEnvironment, 'exec', new=self.exec),
                patch.object(DockerEnvironment, 'upload_file', new=self.upload_file),
                patch.object(DockerEnvironment, 'upload_dir', new=self.upload_dir)]


class ObservedSecureDocker(SecureDocker):
    @property
    def _agent_execution_stopped(self):
        return self.__dict__.get('_stop_proof')

    @_agent_execution_stopped.setter
    def _agent_execution_stopped(self, value):
        self.__dict__['_stop_proof'] = value
        if value is not None:
            self.__dict__['timeline'].append('agent-stop-verified')

    @property
    def _verification_started(self):
        return self.__dict__.get('_verified', False)

    @_verification_started.setter
    def _verification_started(self, value):
        self.__dict__['_verified'] = value
        if value:
            self.__dict__['timeline'].append('verification-completed')


def formal_environment(root, timeline, services=False):
    saved = {}
    env = object.__new__(ObservedSecureDocker)
    env.__dict__['timeline'] = timeline
    env._pipeline = {'workspace': str(root), 'dependency_root': str(root / 'deps'),
                     'environment_assets': str(root / 'assets')}
    env._launch_scope = {'kind': 'environment-acceptance', 'metadata': {'cohort_id': COGNITIVE_V1_MINIMAL_COHORT}}
    env._verification_started = False
    env._agent_execution_stopped = None
    env._agent_stop_binding = None
    env._formal_transition_attempted = False
    env._verifier_release = {'fixture': True}
    env._current_verifier_network = None
    env._snapshot_image = None
    env._package_ca = None
    env._services = [{'pid': 7, 'ports': [8080]}] if services else []
    env._task_id = lambda: TASK
    env._save = saved.__setitem__
    env._run_docker_compose_command = AsyncMock(
        return_value=SimpleNamespace(stdout=SERVICES_ID + '\n', stderr='', return_code=0))
    env.service_exec = AsyncMock(return_value=SimpleNamespace(stdout='', stderr='', return_code=0))
    return env, saved


class ReadinessTransport(TwoFamilies):
    def __init__(self, env, timeline, failure=None, verify_stop=True, listening=True):
        super().__init__(failure=failure)
        self.env, self.timeline, self.verify_stop = env, timeline, verify_stop
        self.backend = agent_backend(env)
        self.backend._service = AsyncMock(return_value={'Id': SERVICES_ID})
        self.backend._keepalive = AsyncMock()

        async def relaunch():
            timeline.append('services-restored')
            return {'container': SERVICES_ID, 'services': [{'ports': [8080], 'listening': listening}]}

        env._relaunch_services = relaunch

    async def stop_agent(self):
        self.steps.append('stop_agent')
        await self.backend.stop_agent()

    async def verify_stopped_and_cgroup_empty(self):
        self.steps.append('verify_stopped_and_cgroup_empty')
        if self.verify_stop:
            await self.backend.verify_stopped_and_cgroup_empty()

    async def snapshot_agent(self):
        self.steps.append('snapshot_agent')
        self.timeline.append('snapshot')
        self.env._snapshot_image = SNAPSHOT

    async def apply_batch(self, body):
        self.timeline.append('verifier-policy')
        return await super().apply_batch(body)

    async def collect_family(self, family, operation, installed):
        self.timeline.append(('network', family, operation))
        return await super().collect_family(family, operation, installed)

    async def resume_services(self):
        self.steps.append('resume_services')
        await self.backend.resume_services()


@contextmanager
def publication(root, *, failure=None, verify_stop=True, services=False, listening=True, fail_on=None):
    timeline = []
    env, saved = formal_environment(root, timeline, services=services)
    transport = ReadinessTransport(env, timeline, failure=failure, verify_stop=verify_stop, listening=listening)
    boundary = DockerBoundary(env, timeline, fail_on=fail_on)
    source = root / 'tests-src'
    source.mkdir(exist_ok=True)
    (source / 'test_outputs.py').write_text('def test_ok():\n    pass\n')
    plan = fixtures(root)
    with ExitStack() as stack:
        for item in boundary.patches():
            stack.enter_context(item)
        stack.enter_context(cgroupfs(root))
        stack.enter_context(process())
        build = stack.enter_context(patch('dependencies.build_plan', return_value=plan))
        backend = stack.enter_context(patch('secure_docker.VerifierBackend', return_value=transport))
        yield SimpleNamespace(env=env, saved=saved, timeline=timeline, transport=transport, boundary=boundary,
                              plan=build, backend=backend, source=source)


async def publish(p):
    await p.env.upload_dir(str(p.source), '/tests')


class AgentStopProofTests(Base):
    def assert_stop_not_recorded(self, env, backend):
        self.assertIsNone(getattr(env, '_agent_execution_stopped', None))
        self.assertNotIn('agent_stopped', backend.lifecycle)

    def refuse(self, env, root, reason):
        with patch('dependencies.build_plan') as plan, patch.object(DockerEnvironment, 'exec', new=AsyncMock()) as ex, \
                patch.object(DockerEnvironment, 'upload_file', new=AsyncMock()) as up:
            with self.assertRaises(dependencies.DependencyInstallError) as caught:
                install(env, root)
        self.assertEqual(str(caught.exception), STOP_REQUIRED + ': ' + reason)
        plan.assert_not_called()
        ex.assert_not_awaited()
        up.assert_not_awaited()

    def test_A1_fresh_environment_has_no_stop_state(self):
        env = acceptance_environment(self.root())
        self.assertIsNone(env._agent_execution_stopped)
        self.assertIsNone(env._agent_stop_binding)
        self.assertIs(env._verification_started, False)
        self.assertIs(env._formal_transition_attempted, False)

    def test_A2_running_daemon_blocks_stop_proof(self):
        root = self.root()
        env = acceptance_environment(root)
        backend = agent_backend(env, after_stop={'Running': True, 'Pid': 0})
        with cgroupfs(root), process():
            with self.assertRaisesRegex(PolicyBlocked, 'stop could not be verified'):
                asyncio.run(stop_then_verify(backend))
        self.assert_stop_not_recorded(env, backend)

    def test_A3_nonzero_daemon_pid_blocks_stop_proof(self):
        root = self.root()
        env = acceptance_environment(root)
        backend = agent_backend(env, after_stop={'Running': False, 'Pid': 4243})
        with cgroupfs(root), process():
            with self.assertRaisesRegex(PolicyBlocked, 'stop could not be verified'):
                asyncio.run(stop_then_verify(backend))
        self.assert_stop_not_recorded(env, backend)

    def test_A4_live_original_process_blocks_stop_proof(self):
        root = self.root()
        env = acceptance_environment(root)
        backend = agent_backend(env)
        with cgroupfs(root), process(gone=False, start=777):
            with self.assertRaisesRegex(PolicyBlocked, 'cgroup not empty after stop'):
                asyncio.run(stop_then_verify(backend))
        self.assert_stop_not_recorded(env, backend)

    def test_A5_populated_cgroup_blocks_stop_proof(self):
        root = self.root()
        env = acceptance_environment(root)
        backend = agent_backend(env)
        with cgroupfs(root, events='populated 1\n'), process():
            with self.assertRaisesRegex(PolicyBlocked, 'cgroup not empty after stop'):
                asyncio.run(stop_then_verify(backend))
        self.assert_stop_not_recorded(env, backend)

    def test_A6_unreadable_or_missing_cgroup_evidence_blocks_stop_proof(self):
        with self.subTest('events file missing'):
            root = self.root()
            env = acceptance_environment(root)
            backend = agent_backend(env)
            with cgroupfs(root, events=None), process():
                with self.assertRaises(PolicyBlocked):
                    asyncio.run(stop_then_verify(backend))
            self.assert_stop_not_recorded(env, backend)
        with self.subTest('frozen only'):
            root = self.root()
            env = acceptance_environment(root)
            backend = agent_backend(env)
            with cgroupfs(root, events='frozen 0\n'), process():
                with self.assertRaises(PolicyBlocked):
                    asyncio.run(stop_then_verify(backend))
            self.assert_stop_not_recorded(env, backend)
        with self.subTest('permission denied'):
            root = self.root()
            env = acceptance_environment(root)
            backend = agent_backend(env)
            with cgroupfs(root), process(), \
                    patch.object(pathlib.Path, 'read_text', side_effect=PermissionError('fixture')):
                with self.assertRaises((PolicyBlocked, OSError)):
                    asyncio.run(stop_then_verify(backend))
            self.assert_stop_not_recorded(env, backend)

    def test_A7_verified_stop_creates_immutable_proof(self):
        root = self.root()
        env = acceptance_environment(root)
        backend = agent_backend(env)
        asyncio.run(backend.stop_agent())
        self.assertIsNone(env._agent_execution_stopped)
        self.assertEqual(env._agent_stop_binding, (backend.run_id, AGENT))
        self.assertEqual(backend.calls, [('stop', '--timeout', '8', AGENT)])
        self.refuse(env, root, 'no Host Agent stop proof')
        with cgroupfs(root), process():
            asyncio.run(backend.verify_stopped_and_cgroup_empty())
        proof = env._agent_execution_stopped
        self.assertIs(type(proof), dependencies.AgentStopProof)
        self.assertEqual((proof.run_id, proof.container_id, proof.pid, proof.start, proof.cgroup),
                         (backend.run_id, AGENT, 4242, 777, CGROUP))
        self.assertEqual((proof.running, proof.state_pid, proof.original_process_alive, proof.cgroup_state),
                         (False, 0, False, 'empty'))
        self.assertIsNotNone(datetime.fromisoformat(proof.verified_at).tzinfo)
        self.assertTrue(proof.complete())
        self.assertEqual(backend.lifecycle['agent_stopped'], dataclasses.asdict(proof))
        with self.assertRaises(dataclasses.FrozenInstanceError):
            proof.pid = 1
        self.assertIs(env._verification_started, False)
        with patch('dependencies.build_plan', side_effect=ReadinessPassed('guard passed')):
            with self.assertRaises(ReadinessPassed):
                install(env, root)
        with self.subTest('cgroup directory removed'):
            root2 = self.root()
            env2 = acceptance_environment(root2)
            backend2 = agent_backend(env2)
            asyncio.run(backend2.stop_agent())
            with cgroupfs(root2, events=None, directory=False), process():
                asyncio.run(backend2.verify_stopped_and_cgroup_empty())
            self.assertEqual(env2._agent_execution_stopped.cgroup_state, 'removed')
        with self.subTest('pid reused'):
            root3 = self.root()
            env3 = acceptance_environment(root3)
            backend3 = agent_backend(env3)
            asyncio.run(backend3.stop_agent())
            with cgroupfs(root3), process(gone=False, start=999):
                asyncio.run(backend3.verify_stopped_and_cgroup_empty())
            self.assertIs(env3._agent_execution_stopped.original_process_alive, False)
            self.assertEqual(env3._agent_execution_stopped.start, 777)

    def test_A8_proof_for_other_run_is_refused(self):
        root = self.root()
        env = acceptance_environment(root)
        verified(env, root)
        env._agent_execution_stopped = dataclasses.replace(env._agent_execution_stopped, run_id='e' * 32)
        self.refuse(env, root, 'proof is not for the current run and Agent container')

    def test_A9_proof_for_other_container_is_refused(self):
        root = self.root()
        env = acceptance_environment(root)
        verified(env, root)
        env._agent_execution_stopped = dataclasses.replace(env._agent_execution_stopped, container_id='f' * 64)
        self.refuse(env, root, 'proof is not for the current run and Agent container')

    def test_A10_new_run_replaces_and_old_proof_cannot_be_reinstated(self):
        root = self.root()
        env = acceptance_environment(root)
        verified(env, root)
        old = env._agent_execution_stopped
        newer = agent_backend(env)
        asyncio.run(newer.stop_agent())
        self.assertIsNone(env._agent_execution_stopped)
        self.assertEqual(env._agent_stop_binding, (newer.run_id, AGENT))
        self.assertNotEqual(old.run_id, newer.run_id)
        env._agent_execution_stopped = old
        self.refuse(env, root, 'proof is not for the current run and Agent container')
        with cgroupfs(root), process():
            asyncio.run(newer.verify_stopped_and_cgroup_empty())
        with patch('dependencies.build_plan', side_effect=ReadinessPassed('guard passed')):
            with self.assertRaises(ReadinessPassed):
                install(env, root)


class InstallerReadinessTests(Base):
    def refuse(self, env, root, reason):
        AgentStopProofTests.refuse(self, env, root, reason)

    def test_B1_missing_or_forged_or_incomplete_proofs_are_refused(self):
        with self.subTest('no proof'):
            root = self.root()
            self.refuse(acceptance_environment(root), root, 'no Host Agent stop proof')
        with self.subTest('helper-style record'):
            root = self.root()
            env = acceptance_environment(root)
            env._agent_execution_stopped = {'run_id': '1' * 32, 'container_id': AGENT, 'stopped': True}
            env._agent_stop_binding = ('1' * 32, AGENT)
            self.refuse(env, root, 'no Host Agent stop proof')
        with self.subTest('boolean'):
            root = self.root()
            env = acceptance_environment(root)
            env._agent_execution_stopped = True
            env._agent_stop_binding = ('1' * 32, AGENT)
            self.refuse(env, root, 'no Host Agent stop proof')
        for field, value in (('cgroup_state', 'unknown'), ('running', None), ('state_pid', 4242),
                             ('original_process_alive', True), ('pid', 0), ('verified_at', '')):
            with self.subTest(field=field):
                root = self.root()
                env = acceptance_environment(root)
                verified(env, root)
                env._agent_execution_stopped = dataclasses.replace(env._agent_execution_stopped,
                                                                   **{field: value})
                self.refuse(env, root, 'incomplete Agent stop proof')

    def test_B2_valid_proof_passes_the_guard(self):
        root = self.root()
        env = acceptance_environment(root)
        verified(env, root)
        with patch('dependencies.build_plan', side_effect=ReadinessPassed('guard passed')) as plan:
            with self.assertRaises(ReadinessPassed):
                install(env, root)
        plan.assert_called_once()

    def test_B3_valid_proof_runs_real_offline_install(self):
        root = self.root()
        env = acceptance_environment(root)
        verified(env, root)
        plan = fixtures(root)
        timeline = []
        boundary = DockerBoundary(env, timeline)
        with ExitStack() as stack:
            for item in boundary.patches():
                stack.enter_context(item)
            build = stack.enter_context(patch('dependencies.build_plan', return_value=plan))
            record = install(env, root)
        build.assert_called_once_with(root / 'deps', TASK, python_runtime=None)
        self.assertEqual(record['status'], 'INSTALLED')
        self.assertEqual([step['name'] for step in record['steps']], INSTALL_STEPS)
        self.assertEqual(boundary.uploads, INSTALL_UPLOADS)
        self.assertEqual(boundary.states['dependency-install'], ('AgentStopProof', False))
        self.assertIs(env._verification_started, False)

    def test_B4_verification_flag_never_substitutes_for_the_proof(self):
        root = self.root()
        env = acceptance_environment(root)
        env._verification_started = True
        env._agent_stop_binding = ('1' * 32, AGENT)
        self.refuse(env, root, 'no Host Agent stop proof')


class FormalPublicationReadinessTests(Base):
    def test_C1_backend_failure_publishes_nothing_and_keeps_proof_separate(self):
        root = self.root()
        with publication(root, failure=(6, 'dns_udp')) as p:
            with self.assertRaises(PolicyBlocked):
                asyncio.run(publish(p))
            self.assertEqual(p.saved['verifier-network.json']['status'], 'BLOCKED')
            self.assertNotIn('resume_services', p.transport.steps)
            self.assertEqual(p.boundary.commands, [])
            p.plan.assert_not_called()
            self.assertEqual(p.boundary.published, [])
            self.assertIs(p.env._verification_started, False)
            self.assertIs(type(p.env._agent_execution_stopped), dependencies.AgentStopProof)

    def test_C2_missing_stop_proof_blocks_dependency_install(self):
        root = self.root()
        with publication(root, verify_stop=False) as p:
            with self.assertRaises(dependencies.DependencyInstallError) as caught:
                asyncio.run(publish(p))
            self.assertEqual(str(caught.exception), STOP_REQUIRED + ': no Host Agent stop proof')
            self.assertIn('resume_services', p.transport.steps)
            p.plan.assert_not_called()
            self.assertEqual(p.boundary.commands, [])
            self.assertEqual(p.boundary.published, [])
            self.assertEqual(p.saved['verifier-network.json']['status'], 'BLOCKED')
            self.assertEqual(p.saved['verifier-network.json']['failure_type'], 'DependencyInstallError')

    def test_C3_failed_artifact_verification_stops_before_data(self):
        root = self.root()
        with publication(root, fail_on='sha256sum -c --strict SHA256SUMS') as p:
            with self.assertRaises(dependencies.DependencyInstallError) as caught:
                asyncio.run(publish(p))
            self.assertTrue(str(caught.exception).startswith('verify-uploaded-artifacts failed with exit 1'))
            self.assertEqual(p.boundary.states['dependency-install'], ('AgentStopProof', False))
            self.assertNotIn('data-preparation', p.boundary.states)
            self.assertNotIn('verifier-dependencies.json', p.saved)
            self.assertEqual(p.boundary.published, [])
            self.assertEqual(p.saved['verifier-network.json']['status'], 'BLOCKED')
            self.assertIs(p.env._verification_started, False)

    def test_C4_failed_data_extraction_publishes_nothing(self):
        root = self.root()
        with publication(root, fail_on='gzip -dfk') as p:
            with self.assertRaises(dependencies.DependencyInstallError) as caught:
                asyncio.run(publish(p))
            self.assertTrue(str(caught.exception).startswith('verify-and-extract-mnist failed with exit 1'))
            self.assertEqual(p.saved['verifier-dependencies.json']['status'], 'INSTALLED')
            self.assertNotIn('verifier-data.json', p.saved)
            self.assertEqual(p.boundary.states['data-preparation'], ('AgentStopProof', False))
            self.assertEqual(p.boundary.published, [])
            self.assertIs(p.env._verification_started, False)

    def test_C5_unrestored_listener_publishes_nothing(self):
        root = self.root()
        with publication(root, services=True, listening=False) as p:
            with self.assertRaisesRegex(PolicyBlocked, 'recorded Agent listener was not restored'):
                asyncio.run(publish(p))
            self.assertIn('services-restored', p.timeline)
            self.assertEqual(p.boundary.commands, [])
            p.plan.assert_not_called()
            self.assertEqual(p.boundary.published, [])
            self.assertIs(p.env._verification_started, False)

    def test_C6_success_publishes_tests_after_gates(self):
        root = self.root()
        with publication(root) as p:
            asyncio.run(publish(p))
            self.assertEqual(p.boundary.published, ['/tests'])
            self.assertEqual(p.boundary.states['publish'], ('AgentStopProof', True))
            self.assertEqual(p.boundary.states['dependency-install'], ('AgentStopProof', False))
            self.assertEqual(p.boundary.states['data-preparation'], ('AgentStopProof', False))
            self.assertEqual(p.saved['verifier-network.json']['status'], 'PASS')
            self.assertEqual(p.saved['verifier-dependencies.json']['status'], 'INSTALLED')
            self.assertIn('verifier-data.json', p.saved)
            self.assertEqual(p.saved['service-lifecycle.json']['agent_stopped'],
                             dataclasses.asdict(p.env._agent_execution_stopped))
            self.assertIs(p.env._current_verifier_network, p.saved['verifier-network.json'])

    def test_C7_failed_formal_attempt_is_never_retried(self):
        root = self.root()
        with publication(root, fail_on='sha256sum -c --strict SHA256SUMS') as p:
            with self.assertRaises(dependencies.DependencyInstallError):
                asyncio.run(publish(p))
            self.assertIs(type(p.env._agent_execution_stopped), dependencies.AgentStopProof)
            self.assertIs(p.env._formal_transition_attempted, True)
            self.assertIs(p.env._verification_started, False)
            commands = len(p.boundary.commands)
            with self.assertRaisesRegex(PolicyBlocked, 'already attempted'):
                asyncio.run(p.env.upload_dir(str(p.source), '/./tests'))
            with self.assertRaisesRegex(PolicyBlocked, 'guarded'):
                asyncio.run(p.env.upload_dir(str(p.source), '/tests/hidden'))
            with self.assertRaisesRegex(PolicyBlocked, 'already attempted'):
                asyncio.run(p.env._begin_verification())
            self.assertEqual(len(p.boundary.commands), commands)
            self.assertEqual(p.boundary.published, [])
            p.backend.assert_called_once()

    def test_C8_stage_c_publisher_returns_the_current_result(self):
        root = self.root()
        with publication(root) as p:
            result = asyncio.run(publish_stage_c_marker(p.env, str(p.source)))
            self.assertEqual(set(result['families']), {'4', '6'})
            self.assertEqual(p.boundary.published, ['/tests'])
            self.assertEqual(p.boundary.states['publish'], ('AgentStopProof', True))
            self.assertEqual(p.boundary.states['dependency-install'], ('AgentStopProof', False))
            p.plan.assert_called_once()
            p.backend.assert_called_once_with(p.env, p.env._verifier_release)


class StateMachineOrderTests(Base):
    def test_D_full_formal_order_with_services(self):
        root = self.root()
        with publication(root, services=True) as p:
            asyncio.run(publish(p))
            expected = ['agent-stop-verified', 'snapshot', 'verifier-policy',
                        *[('network', family, op) for family in (4, 6) for op in OPERATIONS],
                        'services-restored', 'dependency-install', 'data-preparation',
                        'verification-completed', 'publish']
            self.assertEqual(p.timeline, expected)
            self.assertEqual(p.boundary.states['dependency-install'], ('AgentStopProof', False))
            self.assertEqual(p.boundary.states['data-preparation'], ('AgentStopProof', False))
            self.assertEqual(p.boundary.states['publish'], ('AgentStopProof', True))
            self.assertEqual(p.transport.steps[:9], ['preflight', 'inventory_agent_listeners', 'stop_agent',
                                                     'verify_stopped_and_cgroup_empty', 'snapshot_agent',
                                                     'prepare_verifier', BATCH, 'start_keepalive',
                                                     'verify_keepalive'])
            self.assertEqual(p.transport.steps[-1], 'resume_services')
            self.assertEqual(p.saved['services-tests-isolation.json']['appeared_in_services'], [])
            self.assertEqual(p.saved['service-lifecycle.json']['relaunch']['container'], SERVICES_ID)


if __name__ == '__main__':
    unittest.main()

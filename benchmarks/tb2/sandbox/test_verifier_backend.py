"""Offline integration of the formal publisher and Host transport contracts."""
import asyncio
import copy
import struct
from types import SimpleNamespace
import unittest
from unittest.mock import AsyncMock, patch

from harbor.environments.docker.docker import DockerEnvironment
from pipeline import COGNITIVE_V1_MINIMAL_COHORT
from rollout import validate_minimal_slot_bindings
from secure_docker import SecureDocker
from stage_c_wp1_adapter import publish_stage_c_marker
from test_verifier_observability import TestTransport, fixture
from verifier_backend import Monitor, VerifierBackend
from verifier_getgen import decode
from verifier_observability import OPERATIONS, verdict
from verifier_policy import BATCH, PolicyBlocked


class TwoFamilies(TestTransport):
    families = (4, 6)

    def __init__(self, failure=None):
        super().__init__()
        self.failure = failure
        self.egress_observations = {}

    async def collect_family(self, family, operation, installed):
        self.steps.append((family, operation))
        config, capture, self.events = fixture(operation, family)
        if family == 6:
            config.update(run_id='8' * 32, source_port=config['source_port'] + 100)
            capture['run_id'] = config['run_id']
            self.events[0]['packet']['source_port'] = config['source_port']
            for event in self.events:
                event['id'] = 'f' + event['id'][1:]
        capture['before'] = copy.deepcopy(self.state)
        for before, after in zip(capture['before']['nftables'], capture['after']['nftables']):
            if 'rule' in before and (count := before['rule']['expr'][-2].get('counter')) is not None:
                for field in ('packets', 'bytes'):
                    after['rule']['expr'][-2]['counter'][field] += count[field]
        self.state = copy.deepcopy(capture['after'])
        if self.failure == (family, operation):
            capture['lost'] = 1
        return config, capture


class FormalPublicationTests(unittest.IsolatedAsyncioTestCase):
    def environment(self):
        env = object.__new__(SecureDocker)
        env._pipeline = {'workspace': '/unused-fixture'}
        env._launch_scope = {'kind': 'environment-acceptance', 'metadata': {'cohort_id': COGNITIVE_V1_MINIMAL_COHORT}}
        env._verification_started = False
        env._formal_transition_attempted = False
        env._verifier_release = {'fixture': True}
        env._current_verifier_network = None
        env._services = []
        saved = {}
        env._save = saved.__setitem__
        return env, saved

    async def test_stage_c_publisher_uses_both_families_service_and_dependency_gate(self):
        env, saved = self.environment()
        transport = TwoFamilies()
        backend = VerifierBackend(env, env._verifier_release)
        env._prepare_verifier_dependencies = AsyncMock(side_effect=lambda: transport.steps.append('offline-dependencies'))
        backend.agent = {'Id': 'a' * 64}
        backend.verifier_id = 'b' * 64
        env._snapshot_image = 'sha256:' + 'c' * 64
        transport.resume_services = backend.resume_services

        async def publication(_, target):
            self.assertEqual(target, '/tests')
            self.assertEqual(transport.steps[-1], 'offline-dependencies')
            self.assertEqual(transport.steps.count(BATCH), 1)
            self.assertIs(saved['verifier-network.json']['pass'], True)

        with (patch('secure_docker.VerifierBackend', return_value=transport) as create,
              patch.object(DockerEnvironment, 'upload_dir', new=AsyncMock(side_effect=publication)) as upload):
            gate = await publish_stage_c_marker(env, '/unused-fixture')
            create.assert_called_once_with(env, env._verifier_release)
            upload.assert_awaited_once()
        self.assertEqual(set(gate['families']), {'4', '6'})
        self.assertEqual([row for row in transport.steps if type(row) is tuple],
                         [(family, operation) for family in (4, 6) for operation in OPERATIONS])
        env._prepare_verifier_dependencies.assert_awaited_once()

    async def test_failure_in_second_family_never_releases_and_cannot_retry(self):
        env, saved = self.environment()
        transport = TwoFamilies((6, 'dns_udp'))
        with (patch('secure_docker.VerifierBackend', return_value=transport),
              patch.object(DockerEnvironment, 'upload_dir', new_callable=AsyncMock) as upload):
            with self.assertRaises(PolicyBlocked):
                await env.upload_dir('/unused-fixture', '/tests/')
            with self.assertRaisesRegex(PolicyBlocked, 'already attempted'):
                await env.upload_dir('/unused-fixture', '/./tests')
            with self.assertRaisesRegex(PolicyBlocked, 'guarded'):
                await env.upload_dir('/unused-fixture', '/tests/hidden')
            upload.assert_not_awaited()
        self.assertNotIn('resume_services', transport.steps)
        self.assertEqual(saved['verifier-network.json']['status'], 'BLOCKED')

    async def test_cleanup_does_not_erase_authenticated_egress_or_original_error(self):
        env, saved = self.environment()
        transport = TwoFamilies()
        first = RuntimeError('Monitor EOF failed after authenticated result')

        async def before_failure(family, operation, _installed):
            transport.egress_observations[family, operation] = verdict('egress_allowed', 'authenticated fixture observation')
            raise first

        transport.collect_family = before_failure
        transport.abort = AsyncMock(side_effect=OSError('cleanup failed'))
        with (patch('secure_docker.VerifierBackend', return_value=transport),
              patch.object(DockerEnvironment, 'upload_dir', new_callable=AsyncMock) as upload):
            with self.assertRaises(RuntimeError) as context:
                await env.upload_dir('/unused-fixture', '/tests')
            upload.assert_not_awaited()
        self.assertIs(context.exception, first)
        self.assertEqual(saved['verifier-network.json']['status'], 'FAIL')
        self.assertEqual(saved['verifier-abort.json']['cleanup_failure'], 'OSError')

    async def test_dependency_failure_after_network_denial_blocks_publication(self):
        env, saved = self.environment()
        transport = TwoFamilies()
        backend = VerifierBackend(env, env._verifier_release)
        env._prepare_verifier_dependencies = AsyncMock(side_effect=RuntimeError('offline dependency fixture failure'))
        transport.resume_services = backend.resume_services
        with (patch('secure_docker.VerifierBackend', return_value=transport),
              patch.object(DockerEnvironment, 'upload_dir', new_callable=AsyncMock) as upload):
            with self.assertRaisesRegex(RuntimeError, 'offline dependency'):
                await env.upload_dir('/unused-fixture', '/tests')
            upload.assert_not_awaited()
        self.assertEqual(saved['verifier-network.json']['status'], 'BLOCKED')


class TransportTests(unittest.IsolatedAsyncioTestCase):
    async def test_only_one_exact_batch_after_explicit_agent_monitor_stop(self):
        b = VerifierBackend(object(), {})
        b.guard_id = 'a' * 64
        steps = []
        b._verify_guard = AsyncMock(side_effect=lambda: steps.append('guard'))
        b._stop_agent_trace = AsyncMock(side_effect=lambda: steps.append('trace-stopped'))

        async def docker(*args, **kwargs):
            steps.append(args)
            self.assertEqual(kwargs, {'data': BATCH, 'check': False})
            return 23, b''

        b._docker = AsyncMock(side_effect=docker)
        with self.assertRaises(PolicyBlocked):
            await b.apply_batch(b'not the batch')
        self.assertEqual(await b.apply_batch(BATCH), 23)
        self.assertEqual(steps, ['guard', 'trace-stopped', ('exec', '-i', b.guard_id, 'nft', '-f', '-')])

    async def test_agent_cgroup_populated_blocks_snapshot(self):
        env = SimpleNamespace(_agent_execution_stopped=None, _agent_stop_binding=None)
        b = VerifierBackend(env, {})
        cid = 'a' * 64
        b.agent = {'Id': cid}
        b.agent_proc = {'pid': 15, 'start': 5, 'cgroup': '/docker/' + cid}
        b._inspect = AsyncMock(side_effect=[
            {'Id': cid, 'State': {'Running': True, 'Pid': 15}},
            {'Id': cid, 'State': {'Running': False, 'Pid': 0}},
        ])
        b._docker = AsyncMock()
        with (patch('verifier_backend.process_identity', side_effect=[b.agent_proc, FileNotFoundError()]),
              patch('verifier_backend.Path.read_text', return_value='populated 1\n')):
            await b.stop_agent()
            with self.assertRaisesRegex(PolicyBlocked, 'cgroup not empty'):
                await b.verify_stopped_and_cgroup_empty()
        self.assertIsNone(env._agent_execution_stopped)
        self.assertIsNone(env._agent_stop_binding)

    async def test_monitor_early_eof_blocks_readiness(self):
        stdout, stderr = asyncio.StreamReader(), asyncio.StreamReader()
        stdout.feed_eof()
        stderr.feed_eof()
        child = SimpleNamespace(stdout=stdout, stderr=stderr)
        monitor = Monitor(child, SimpleNamespace(name='a' * 32), ('x', 'y', 'z'))
        with self.assertRaisesRegex(PolicyBlocked, 'missing Monitor ready'):
            await monitor.ready('a' * 32)
        await monitor.stderr

    def test_getgen_reply_shape_and_stale_sequence(self):
        packet = (struct.pack('=IHHII', 36, 10 << 8 | 15, 0, 1, 0) + b'\0' * 4
                  + struct.pack('=HH', 8, 1 | 1 << 14) + struct.pack('!I', 71)
                  + struct.pack('=HH', 8, 2) + struct.pack('!I', 91))
        self.assertEqual(decode(packet), 71)
        with self.assertRaises(ValueError):
            decode(packet[:8] + struct.pack('=I', 11) + packet[12:])
        with self.assertRaises(ValueError):
            decode(packet[:-1])

    def test_exact_slots_require_all_release_pins_and_do_not_embed_self_hash(self):
        plan = {'automatic_trial_retries': 0, 'automatic_replacements': 0}
        release = {'harness_commit': 'h', 'helper_binary_sha256': 'b', 'image_digest': 'i', 'targets_sha256': 't'}
        slot = dict(adapter_commit='h', helper_binary_sha256='b', helper_image_digest='i',
                    helper_target_manifest_sha256='t', job_config_sha256='j',
                    environment_asset_sha256='a', verifier_policy_projection_sha256='p')
        validate_minimal_slot_bindings([slot] * 4, plan, release, 'j', 'a', 'p')
        for key in (*slot, 'entry_provenance_sha256'):
            with self.subTest(key=key), self.assertRaisesRegex(ValueError, 'Slot'):
                validate_minimal_slot_bindings([slot, slot, slot, {**slot, key: 'mismatch'}],
                                               plan, release, 'j', 'a', 'p')

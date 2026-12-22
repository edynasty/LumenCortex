"""Offline negatives for the TB2-Minimal transition (recovery plan R2 a-e, profile M1-M9).

Docker, /proc, cgroups, the Verifier backend and the network are stand-ins. The Minimal
transition, the Guard readback, the probe classification and the resource classification are
real code. No daemon, container, network or model request is ever used.
"""
import asyncio
import hashlib
import json
import os
import tempfile
import unittest
from contextlib import ExitStack
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

import dependencies
import minimal_probe
import pipeline
import verifier_integrity as dig
import verifier_policy
from secure_docker import SecureDocker
from verifier_policy import BATCH, PolicyBlocked, projection

FORMAL = pipeline.COGNITIVE_CORE_V1_TB2_MINIMAL_FORMAL_COHORT
STAGEC = pipeline.COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT
SOL = pipeline.COGNITIVE_V1_SOL_COHORT
IMAGE = 'sha256:' + 'a' * 64
SNAPSHOT = 'sha256:' + 'c' * 64
GUARD = 'e' * 64
AGENT = 'a' * 48
VERIFIER = 'b' * 48
GATEWAY = '172.18.0.1'
TASK = 'configure-git-webserver'


def ruleset(table, rules, *, policy='drop', extra=()):
    """An ``nft -j list ruleset`` document shaped like the kernel dump."""
    common = {'family': 'inet', 'table': table}
    rows = [{'metainfo': {'version': '1.0.8', 'release_name': 'fixture'}},
            {'table': {'family': 'inet', 'name': table, 'handle': 1}},
            {'chain': {**common, 'name': 'output', 'type': 'filter', 'hook': 'output', 'prio': -300,
                       'policy': policy, 'handle': 2}}]
    rows += [{'rule': {**common, 'chain': 'output', 'expr': expr, 'handle': 3 + index}}
             for index, expr in enumerate(rules)]
    rows += list(extra)
    return {'nftables': rows}


def agent_policy(extra=(), policy='drop'):
    return ruleset('lc_tb2', projection(GATEWAY, False), policy=policy, extra=extra)


def verifier_policy_document(flag=None, extra=()):
    return ruleset('lc_verifier', projection(min01_flag=verifier_policy.min01(flag)), extra=extra)


def docker_dns_nat(tcp_sport=45663, udp_sport=54310, duplicate=False, output_prio=-100):
    """The ``ip nat`` objects of the live Stage C Agent Guard dump (2026-11-24), in dump order."""
    dns = {'match': {'op': '==', 'left': {'payload': {'protocol': 'ip', 'field': 'daddr'}}, 'right': '127.0.0.11'}}
    src = {'match': {'op': '==', 'left': {'payload': {'protocol': 'ip', 'field': 'saddr'}}, 'right': '127.0.0.11'}}
    port = lambda proto, field, value: {'match': {'op': '==', 'left': {'payload': {'protocol': proto, 'field': field}},
                                                  'right': value}}
    counter = {'counter': {'packets': 3, 'bytes': 180}}
    xt = lambda name: {'xt': {'type': 'target', 'name': name}}
    nat = {'family': 'ip', 'table': 'nat'}
    return [{'table': {'family': 'ip', 'name': 'nat', 'handle': 1}},
            {'chain': {**nat, 'name': 'DOCKER_OUTPUT', 'handle': 1}},
            {'chain': {**nat, 'name': 'OUTPUT', 'handle': 2, 'type': 'nat', 'hook': 'output', 'prio': output_prio,
                       'policy': 'accept'}},
            {'chain': {**nat, 'name': 'DOCKER_POSTROUTING', 'handle': 4}},
            {'chain': {**nat, 'name': 'POSTROUTING', 'handle': 5, 'type': 'nat', 'hook': 'postrouting', 'prio': 100,
                       'policy': 'accept'}},
            {'rule': {**nat, 'chain': 'DOCKER_OUTPUT', 'handle': 9, 'expr': [dns, port('tcp', 'dport', 53), counter, xt('DNAT')]}},
            {'rule': {**nat, 'chain': 'DOCKER_OUTPUT', 'handle': 7, 'expr': [dns, port('udp', 'dport', 53), counter, xt('DNAT')]}},
            {'rule': {**nat, 'chain': 'OUTPUT', 'handle': 3, 'expr': [dns, counter, {'jump': {'target': 'DOCKER_OUTPUT'}}]}},
            {'rule': {**nat, 'chain': 'DOCKER_POSTROUTING', 'handle': 10,
                      'expr': [src, port('tcp', 'sport', tcp_sport), counter, xt('SNAT')]}},
            {'rule': {**nat, 'chain': 'DOCKER_POSTROUTING', 'handle': 7 if duplicate else 8,
                      'expr': [src, port('udp', 'sport', udp_sport), counter, xt('SNAT')]}},
            {'rule': {**nat, 'chain': 'POSTROUTING', 'handle': 6, 'expr': [dns, counter, {'jump': {'target': 'DOCKER_POSTROUTING'}}]}}]


class RecordingSession:
    """DIG stand-in that enforces the reviewed point order and the snapshot binding."""

    def __init__(self, order, *, bound=True):
        self.order, self.points, self.bound = order, {}, bound
        self.snapshot = self.verifier_cid = None
        self.delivered = None
        self.plan_b = False
        self.record = {'dependencies': None}

    async def baseline(self, cid):
        self.order.append('B0')
        self.points['B0'] = cid

    async def final(self, cid):
        self.order.append('F')
        self.points['F'] = cid

    async def verifier_zero(self, cid, snapshot):
        self.order.append('V0')
        self.verifier_cid = cid
        if not self.bound or not isinstance(snapshot, str) or not dig.IMAGE_ID.match(snapshot):
            raise PolicyBlocked('DIG V0 is not bound to the committed snapshot image')
        self.snapshot, self.points['V0'] = snapshot, cid

    def require_ready(self, cid):
        if 'F' not in self.points or 'V0' not in self.points or cid != self.points['V0']:
            raise PolicyBlocked('DIG V0 is not bound to the current Verifier main container')
        if self.snapshot is None:
            raise PolicyBlocked('DIG V0 is not bound to the committed snapshot image')

    async def verifier_one(self, cid, dependencies):
        self.order.append('V1')
        self.points['V1'] = cid

    def bind_tests(self, source_dir):
        self.order.append('tests')

    async def post(self, cid, target_dir, *, diagnostic=False):
        self.order.append('V2')
        self.delivered = True
        return {'completed': True}

    def save(self, name, value):
        pass


class FakeDockerCli:
    """Host ``docker`` stand-in for commit/nft/exec/inspect/run; records argv."""

    def __init__(self, *, commit=SNAPSHOT, nft_exit=0, probe_stdout='', probe_exit=0, image=IMAGE):
        self.commit, self.nft_exit, self.probe_stdout, self.probe_exit, self.image = (
            commit, nft_exit, probe_stdout, probe_exit, image)
        self.calls = []

    async def __call__(self, *args, stdin=None, timeout=60):
        argv = list(args)
        self.calls.append(argv)
        if argv[0] == 'commit':
            return 0, self.commit + '\n', ''
        if argv[:3] == ['exec', '-i', GUARD] and argv[3:5] == ['nft', '-f']:
            return self.nft_exit, '', ('failure' if self.nft_exit else '')
        if argv[0] == 'run':
            return self.probe_exit, self.probe_stdout, ''
        if argv[0] == 'inspect':
            return 0, GUARD + '\n', ''
        if argv[:2] == ['network', 'inspect']:
            return 0, json.dumps([{'Name': 'lc-trial', 'EnableIPv6': False}]), ''
        if argv[:3] == ['image', 'inspect']:
            return 0, self.image + '\n', ''
        if argv[:2] == ['exec', GUARD] and argv[2:4] == ['sh', '-c']:
            return 0, '', ''
        raise AssertionError('unexpected docker argv ' + repr(argv))


def minimal_environment(order, *, services=False, gateway=GATEWAY, probe=None):
    """A SecureDocker whose Docker side is the fakes; ``_save`` collects evidence in memory."""
    env = object.__new__(SecureDocker)
    env._pipeline = {'workspace': '/unused', 'dependency_root': '/unused/deps',
                     'environment_assets': '/unused/assets'}
    env._launch_scope = {'kind': 'scheduler', 'metadata': {
        'cohort_id': FORMAL, 'task_images': [{'configured_image': 'fixture:latest', 'image_id': IMAGE}]}}
    env._cohort_id = FORMAL
    env._security_profile = 'tb2-minimal'
    env._minimal = True
    env._task_id = lambda: TASK
    env._verification_started = False
    env._minimal_transition_attempted = False
    env._formal_transition_attempted = False
    env._snapshot_image = None
    env._agent_gateway = gateway
    env._agent_container = None
    env._package_ca = None
    env._package_port = None
    env._services = [{'pid': 7, 'ports': [8080]}] if services else []
    env._boundary_tmp = SimpleNamespace(cleanup=lambda: None)
    env.task_env_config = SimpleNamespace(docker_image='fixture:latest')
    saved = {}

    class Evidence:
        def __init__(self):
            self.files = {}

        def replace_bytes(self, name, data):
            self.files[name] = data
            saved[name] = json.loads(data)

        def read_bytes(self, name):
            if name not in self.files:
                raise FileNotFoundError(name)
            return self.files[name]

    evidence = Evidence()
    env._evidence = evidence
    env._save = lambda name, value: (evidence.replace_bytes(name, json.dumps(value).encode()),
                                     order.append('save:' + name))
    env.saved = saved
    state = {'main': AGENT, 'running': True}

    async def compose(command, **kwargs):
        order.append('compose:' + command[0])
        if command[0] == 'ps' and command[-2:] == ['-q', 'main']:
            # Like ``docker compose ps``: a stopped container is listed only with ``-a``, and Harbor
            # returns ``stdout=None`` for empty output (LIVE-SC-3).
            listed = state['running'] or '-a' in command
            return SimpleNamespace(stdout=state['main'] + '\n' if listed else None, stderr='', return_code=0)
        if command[:2] == ['ps', '-q'] and command[2] == 'lc-network-guard':
            return SimpleNamespace(stdout=GUARD + '\n', stderr='', return_code=0)
        if command[:3] == ['exec', '-T', 'lc-network-guard'] and command[3] == 'nft':
            return SimpleNamespace(stdout=json.dumps(verifier_policy_document()), stderr='', return_code=0)
        if command[0] == 'up':
            order.append('recreate')
            state['main'], state['running'] = VERIFIER, True
            return SimpleNamespace(stdout='', stderr='', return_code=0)
        if command[:3] == ['exec', '-T', 'lc-network-guard'] and command[3] == 'cat':
            return SimpleNamespace(stdout=gateway + '\n', stderr='', return_code=0)
        return SimpleNamespace(stdout='', stderr='', return_code=0)

    env._run_docker_compose_command = compose
    env.service_exec = AsyncMock(return_value=SimpleNamespace(stdout='', stderr='', return_code=0))

    async def inventory(lifecycle, *, strict=False):
        order.append('inventory')
        assert strict is True
        env._services = env._services

    async def stop_service(name):
        order.append('stop:' + name)
        if name == 'main':
            state['running'] = False

    async def write_boundary():
        order.append('boundary')

    async def relaunch():
        order.append('relaunch')
        return {'container': 'd' * 64, 'services': [{'ports': [8080], 'listening': True}]}

    async def inspect(cid, **kwargs):
        alive = kwargs.get('running', False)
        return {'id': cid, 'image': env._snapshot_image or IMAGE, 'created': 'fixture',
                'state': {'Status': 'running' if alive else 'exited', 'Running': alive,
                          'Pid': 4242 if alive else 0, 'StartedAt': '', 'FinishedAt': '', 'ExitCode': 0},
                'path': '/lc-trusted-keepalive', 'network_mode': 'container:' + GUARD,
                'mounts': [('/lc-trusted-keepalive', False)],
                'resources': {'nano_cpus': 1_000_000_000, 'memory': 2 * 1024 ** 3, 'oom_killed': False}}

    env._inventory_verifier_listeners = inventory
    env.stop_service = stop_service
    env._write_boundary = write_boundary
    env._relaunch_services = relaunch
    env._inspect_state = inspect
    env._negative_probe = probe or (lambda: asyncio.sleep(0, result={'passed': True, 'enable_ipv6': False,
                                                                     'attempts': {}}))
    return env, saved, state


class Base(unittest.TestCase):
    def tmp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        return Path(directory.name).resolve()


class MinimalTransitionTests(Base):
    def run_transition(self, env, session, docker, *, preinstall=None, capture_v0_expected=False):
        """Drive the real Minimal transition with a recording DIG session and fake Docker."""
        order = []
        env._dig = session
        env._docker_cli = docker
        env._prepare_verifier_dependencies = preinstall or self._preinstall(order, session, env)
        with patch('secure_docker.VerifierBackend') as backend, \
                patch('secure_docker.load_release', side_effect=AssertionError('no verifier release')):
            asyncio.run(env._begin_verification())
        backend.assert_not_called()
        return order

    @staticmethod
    def _preinstall(order, session, env):
        async def preinstall(*, capture_v0=True):
            order.append('preinstall')
            await session.verifier_one(await env._main_id(), {})
            assert capture_v0 is False
        return preinstall

    def test_A1_minimal_cohort_never_uses_release_native_host_or_backend(self):
        env, saved, _ = minimal_environment([])
        session = RecordingSession([])
        order = self.run_transition(env, session, FakeDockerCli())
        self.assertNotIn('compose:network-policy', ' '.join(order))
        self.assertTrue(env._minimal)
        self.assertIs(env._formal_transition_attempted, False)
        self.assertEqual(saved['verifier-transition.json']['security_profile'], 'tb2-minimal')

    def test_A2_no_legacy_network_policy_allow_command(self):
        env, saved, _ = minimal_environment([])
        commands = []
        original = env._run_docker_compose_command

        async def compose(command, **kwargs):
            commands.append(list(command))
            return await original(command, **kwargs)

        env._run_docker_compose_command = compose
        self.run_transition(env, RecordingSession([]), FakeDockerCli())
        self.assertFalse([command for command in commands if command[:2] == ['exec', 'network-policy']])
        self.assertNotIn('network-policy', ' '.join(partition[0] for partition in commands))

    def test_A3_running_after_stop_blocks_everything(self):
        env, saved, _ = minimal_environment([])

        async def inspect(cid, **kwargs):
            return {'id': cid, 'state': {'Running': True, 'Pid': 4242, 'FinishedAt': ''},
                    'resources': {'oom_killed': False}}
        env._inspect_state = inspect
        with self.assertRaisesRegex(PolicyBlocked, 'stop could not be verified'):
            self.run_transition(env, RecordingSession([]), FakeDockerCli())
        self.assertIsNone(env._agent_execution_stopped)
        self.assertIs(env._verification_started, False)
        self.assertNotIn('verifier-transition.json', saved)

    def test_A4_nft_batch_failure_blocks_publication(self):
        env, saved, _ = minimal_environment([])
        order = []
        with self.assertRaisesRegex(PolicyBlocked, 'rule transaction failed'):
            self.run_transition(env, RecordingSession(order), FakeDockerCli(nft_exit=1))
        self.assertEqual(saved['verifier-policy.json']['status'], 'BLOCKED')
        self.assertIs(env._verification_started, False)
        self.assertNotIn('recreate', order)

    def test_A5_readback_extra_missing_reordered_or_accept_refused(self):
        cases = {
            'extra': agent_policy(extra=({'rule': {'family': 'inet', 'table': 'lc_tb2', 'chain': 'output',
                                                   'expr': [{'counter': {'packets': 0, 'bytes': 0}}, {'accept': None}],
                                                   'handle': 99}},)),
            'missing': ruleset('lc_tb2', projection(GATEWAY, False)[:-1]),
            'reordered': ruleset('lc_tb2', list(reversed(projection(GATEWAY, False)))),
            'accept': agent_policy(policy='accept'),
        }
        for name, document in cases.items():
            with self.subTest(case=name):
                problem = verifier_policy.agent_projection_problem(document, gateway=GATEWAY, package=False)
                self.assertIsNotNone(problem, name)
        self.assertIsNone(verifier_policy.agent_projection_problem(agent_policy(), gateway=GATEWAY, package=False))

    def test_A5b_agent_guard_drops_embedded_resolver_min01(self):
        # Stage C coverage gap: MIN-01 was Verifier-only. The Agent Guard must drop 127.0.0.11 too,
        # guard.sh and projection() must agree on it, and the pre-MIN-01 Agent shape is refused.
        min01_rule = [verifier_policy.match(verifier_policy.payload('ip', 'daddr'), '127.0.0.11'),
                      *verifier_policy.DROP]
        rules = projection(GATEWAY, False)
        self.assertEqual(rules[2], min01_rule)
        legacy = ruleset('lc_tb2', rules[:2] + rules[3:])
        self.assertIsNotNone(verifier_policy.agent_projection_problem(legacy, gateway=GATEWAY, package=False))
        guard = [line.strip() for line in (Path(verifier_policy.__file__).with_name('guard.sh')).read_text().splitlines()]
        order = [guard.index(line) for line in ('tcp dport 53 meta nftrace set 1 counter drop',
                                                'ip daddr 127.0.0.11 meta nftrace set 1 counter drop',
                                                'oifname "lo" counter accept')]
        self.assertEqual(order, sorted(order))
        self.assertEqual(order[1], order[0] + 1)
        self.assertEqual(order[2], order[1] + 1)

    def test_A6_leftover_lc_tb2_in_verifier_readback_refused(self):
        leftover = {'table': {'family': 'inet', 'name': 'lc_tb2', 'handle': 50}}
        document = verifier_policy_document(extra=(leftover,))
        self.assertEqual(verifier_policy.verifier_projection_problem(document),
                         'leftover lc_tb2 table')
        self.assertIsNone(verifier_policy.verifier_projection_problem(verifier_policy_document()))

    def test_A6b_docker_embedded_dns_nat_table_is_the_only_other_table(self):
        # LIVE-SC-2: the live Stage C Agent Guard dump (all eight Trials) carried Docker's embedded-DNS
        # ``ip nat`` table; the readback refused every Trial with ``unexpected table nat``.
        live = docker_dns_nat()
        self.assertIsNone(verifier_policy.agent_projection_problem(agent_policy(extra=live), gateway=GATEWAY,
                                                                   package=False))
        self.assertIsNone(verifier_policy.verifier_projection_problem(verifier_policy_document(extra=live)))
        self.assertIsNone(verifier_policy.agent_projection_problem(
            agent_policy(extra=list(reversed(live))), gateway=GATEWAY, package=False))
        dnat = lambda rows: rows[6]['rule']['expr']
        cases = {
            'extra nat rule': live + [{'rule': {'family': 'ip', 'table': 'nat', 'chain': 'OUTPUT', 'handle': 30,
                                                'expr': [{'counter': {'packets': 0, 'bytes': 0}},
                                                         {'xt': {'type': 'target', 'name': 'DNAT'}}]}}],
            'missing rule': live[:-1],
            'widened DNAT match': [dict(row) for row in live],
            'other port field': docker_dns_nat(tcp_sport='45663'),
            'ip6 nat': live + [{'table': {'family': 'ip6', 'name': 'nat', 'handle': 40}}],
            'inet nat': live + [{'table': {'family': 'inet', 'name': 'nat', 'handle': 41}}],
            'filter table': live + [{'table': {'family': 'ip', 'name': 'filter', 'handle': 42}}],
            'duplicate handle': docker_dns_nat(duplicate=True),
            'nat output priority': docker_dns_nat(output_prio=-400),
        }
        widened = cases['widened DNAT match']
        widened[6] = {'rule': {**live[6]['rule'], 'expr': dnat(live)[:1] + dnat(live)[2:]}}
        for name, extra in cases.items():
            with self.subTest(case=name):
                self.assertIsNotNone(verifier_policy.agent_projection_problem(
                    agent_policy(extra=extra), gateway=GATEWAY, package=False), name)
                self.assertIsNotNone(verifier_policy.verifier_projection_problem(
                    verifier_policy_document(extra=extra)), name)

    def test_A6c_table_handle_is_not_a_rule_handle(self):
        # LIVE-SC-2: the live dump numbered ``table inet lc_tb2`` 2, its chain 1 and its rules 2, 3, 4, 6, 7.
        def live_handles(rule_handles):
            document = agent_policy(extra=docker_dns_nat())
            rows = document['nftables']
            rows[1]['table']['handle'], rows[2]['chain']['handle'] = 2, 1
            for row, handle in zip(rows[3:3 + len(rule_handles)], rule_handles):
                row['rule']['handle'] = handle
            return document
        rules = len(projection(GATEWAY, False))
        live = [2, 3, 4, 6, 7, 8, 9][:rules]
        self.assertIsNone(verifier_policy.agent_projection_problem(live_handles(live), gateway=GATEWAY,
                                                                   package=False))
        self.assertEqual(verifier_policy.agent_projection_problem(live_handles([2, 2] + live[2:]), gateway=GATEWAY,
                                                                  package=False), 'duplicate rule handle')
        self.assertEqual(verifier_policy.agent_projection_problem(live_handles([1] + live[1:]), gateway=GATEWAY,
                                                                  package=False), 'duplicate rule handle')

    def test_A7_probe_success_blocks_publication(self):
        env, saved, _ = minimal_environment([])

        async def probe():
            raise PolicyBlocked('Minimal trusted negative probe failed: probe reached a destination')
        env._negative_probe = probe
        with self.assertRaisesRegex(PolicyBlocked, 'probe reached a destination'):
            self.run_transition(env, RecordingSession([]), FakeDockerCli())
        self.assertIsNone(env._agent_execution_stopped)
        self.assertIs(env._verification_started, False)

    def test_A8_probe_command_without_flags_or_with_snapshot_refused(self):
        argv, _ = minimal_probe.probe_argv(IMAGE, guard=GUARD, gateway=GATEWAY, enable_ipv6=False)
        self.assertIsNone(minimal_probe.validate_argv(argv, image_id=IMAGE, guard=GUARD))
        for name, mutated in {
            'no read-only': [token for token in argv if token != '--read-only'],
            'no cap-drop': [token if token != 'ALL' else 'CHOWN' for token in argv],
            'snapshot image': [SNAPSHOT if token == IMAGE else token for token in argv],
            'mounted': argv[:2] + ['-v', '/tmp:/tmp'] + argv[2:],
        }.items():
            with self.subTest(case=name):
                self.assertIsNotNone(minimal_probe.validate_argv(mutated, image_id=IMAGE, guard=GUARD,
                                                                 snapshot=SNAPSHOT))
        with self.assertRaises(ValueError):
            minimal_probe.probe_argv(SNAPSHOT, guard=GUARD, gateway=GATEWAY, enable_ipv6=False, snapshot=SNAPSHOT)

    def test_A9_enable_ipv6_requires_ipv6_attempts(self):
        argv, names = minimal_probe.probe_argv(IMAGE, guard=GUARD, gateway=GATEWAY, enable_ipv6=True)
        blocked = {row['name']: {'status': minimal_probe.BLOCKED, 'category': row['category']} for row in names}
        result = {'attempts': blocked, 'enable_ipv6': True, 'image_id': IMAGE, 'snapshot': SNAPSHOT}
        self.assertTrue(minimal_probe.judge(result)[0])
        without_v6 = {name: row for name, row in blocked.items() if row['category'] != 'public-v6'}
        self.assertEqual(minimal_probe.judge({**result, 'attempts': without_v6}),
                         (False, 'EnableIPv6 network without blocked IPv6 evidence'))
        self.assertEqual(minimal_probe.judge({**result, 'enable_ipv6': False})[0], True)

    def test_A9b_embedded_udp_listener_is_probed(self):
        # LIVE-SC-5: the resolver listens on 127.0.0.11 with different TCP and UDP ports; only reading
        # /proc/net/tcp probed UDP at the TCP port, so the real UDP listener was never attempted.
        tables = {'/proc/net/tcp': '  sl  local_address rem_address   st\n'
                                   '   0: 0B00007F:8C85 00000000:0000 0A\n',               # 127.0.0.11:35973
                  '/proc/net/udp': '  sl  local_address rem_address   st\n'
                                   ' 101: 0B00007F:BB0B 00000000:0000 07\n'}               # 127.0.0.11:47883
        env = object.__new__(SecureDocker)

        async def docker_cli(*argv, **kwargs):
            script = argv[-1]   # like ``cat``: only the files the command names
            return 0, ''.join(text for path, text in tables.items() if path + ' ' in script + ' '), ''
        env._docker_cli = docker_cli
        self.assertEqual(asyncio.run(env._embedded_ports(GUARD)), [35973, 47883])
        argv, names = minimal_probe.probe_argv(IMAGE, guard=GUARD, gateway=GATEWAY, enable_ipv6=False,
                                               embedded=[35973, 47883])
        self.assertIn('embedded-udp-47883', {row['name'] for row in names})

    def test_A9c_agent_phase_probe_skips_allowlisted_ports_and_records_separately(self):
        # Stage C coverage gap: the Agent-phase Guard is probed before the Agent runs. Its allowlisted
        # model/artifact (and the package task's) ports are not probed; any CONNECTED attempt blocks.
        for package, expected in ((False, [22, 2375, 18282]), (True, [22, 2375])):
            with self.subTest(package=package):
                env = object.__new__(SecureDocker)
                env._package_port, env._snapshot_image, env._agent_gateway = (18282 if package else None), None, GATEWAY
                saved = {}
                env._save = saved.__setitem__
                env._task_image_id = lambda: asyncio.sleep(0, result=IMAGE)
                env._guard_id = lambda: asyncio.sleep(0, result=GUARD)
                env._embedded_ports = lambda guard: asyncio.sleep(0, result=[53])
                env._trial_network_ipv6 = lambda guard: asyncio.sleep(0, result=False)

                async def docker_cli(*argv, **kwargs):
                    names = minimal_probe.attempt_lines(GATEWAY, expected, [53], False)[0]
                    lines = ['ATTEMPT %s %s' % (minimal_probe.RESOLVE, 'BLOCKED')]
                    lines += ['ATTEMPT %s %s' % (row['name'], env.outcome if row['category'] == 'embedded'
                                                 else 'BLOCKED') for row in names]
                    return 0, '\n'.join(lines), ''
                env._docker_cli = docker_cli
                env.outcome = 'BLOCKED'
                result = asyncio.run(env._negative_probe(phase='agent'))
                gateway = sorted(int(name.split('-')[1]) for name in result['expected'] if name.startswith('gateway-'))
                self.assertEqual(gateway, sorted(expected))
                self.assertEqual(saved['agent-probe.json']['status'], 'PASS')
                self.assertNotIn('verifier-probe.json', saved)
                env.outcome = 'CONNECTED'
                with self.assertRaisesRegex(PolicyBlocked, 'agent phase'):
                    asyncio.run(env._negative_probe(phase='agent'))
                self.assertEqual(saved['agent-probe.json']['status'], 'BLOCKED')

    def test_A10_second_transition_refused(self):
        env, saved, _ = minimal_environment([])
        with self.assertRaisesRegex(PolicyBlocked, 'rule transaction failed'):
            self.run_transition(env, RecordingSession([]), FakeDockerCli(nft_exit=1))
        with self.assertRaisesRegex(PolicyBlocked, 'already attempted'):
            asyncio.run(env._begin_verification())

    def test_A11_services_seeing_new_tests_refused(self):
        env, saved, _ = minimal_environment([], services=True)
        order = self.run_transition(env, RecordingSession([]), FakeDockerCli())
        calls = {'n': 0}

        async def leaked(names):
            calls['n'] += 1
            return set() if calls['n'] == 1 else {names[0]}
        env._services_paths = leaked
        source = self.tmp()
        (source / 'test_outputs.py').write_text('def test_ok():\n    pass\n')
        published = []

        async def upload(self, source_dir, target_dir):
            published.append(str(target_dir))

        with patch('harbor.environments.docker.docker.DockerEnvironment.upload_dir', new=upload):
            with self.assertRaisesRegex(RuntimeError, 'visible to relaunched Agent services'):
                asyncio.run(env.upload_dir(str(source), '/tests'))
        self.assertEqual(published, ['/tests'])
        self.assertEqual(saved['services-tests-isolation.json']['appeared_in_services'], ['test_outputs.py'])

    def test_A12_oom_is_infrastructure_not_a_model_outcome(self):
        env, saved, _ = minimal_environment([])

        async def inspect(cid, **kwargs):
            return {'id': cid, 'state': {'Running': False, 'Pid': 0},
                    'resources': {'nano_cpus': 1_000_000_000, 'memory': 2 * 1024 ** 3, 'oom_killed': True}}

        env._inspect_state = inspect
        env._agent_container = AGENT

        async def compose(command, **kwargs):
            return SimpleNamespace(stdout=VERIFIER + '\n' if command[0] == 'ps' else '', stderr='', return_code=0)

        async def parent_stop(self, delete=True):
            return None

        env._run_docker_compose_command = compose
        with patch('harbor.environments.docker.docker.DockerEnvironment.stop', new=parent_stop):
            asyncio.run(env.stop())
        record = saved['resource-limits.json']
        self.assertEqual(record['oom_killed'], ['agent', 'verifier'])
        self.assertEqual(saved['infra-invalid.json']['reason'], 'OOM_KILLED')
        self.assertNotIn('INFRA_INVALID', dig.OUTCOMES)
        trial = self.tmp()
        evidence = trial / dig.PRIVATE_DIRNAME / 'sandbox'
        evidence.mkdir(parents=True)
        (evidence / 'infra-invalid.json').write_text(json.dumps(saved['infra-invalid.json']))
        self.assertEqual(pipeline.infrastructure_invalid(trial)['reason'], 'OOM_KILLED')
        self.assertIsNone(pipeline.infrastructure_invalid(self.tmp()))

    def test_A13_agent_phase_oom_survives_the_recreate(self):
        env, saved, state = minimal_environment([])

        async def inspect(cid, **kwargs):
            oom = cid == AGENT
            return {'id': cid, 'state': {'Running': False, 'Pid': 0},
                    'resources': {'nano_cpus': 1_000_000_000, 'memory': 2 * 1024 ** 3, 'oom_killed': oom}}

        env._inspect_state = inspect
        self.run_transition(env, RecordingSession([]), FakeDockerCli())
        self.assertEqual(saved['resource-limits.json']['phases']['agent']['resources']['oom_killed'], True)
        self.assertEqual(saved['infra-invalid.json']['phases'], ['agent'])

        async def parent_stop(self, delete=True):
            return None

        snapshot, env._snapshot_image = env._snapshot_image, None  # teardown subprocess is not under test
        with patch('harbor.environments.docker.docker.DockerEnvironment.stop', new=parent_stop):
            asyncio.run(env.stop())
        env._snapshot_image = snapshot
        record = saved['resource-limits.json']
        self.assertEqual(sorted(record['phases']), ['agent', 'verifier'])
        self.assertEqual(record['phases']['agent']['resources']['oom_killed'], True)
        self.assertEqual(record['oom_killed'], ['agent'])
        self.assertEqual(saved['infra-invalid.json']['phases'], ['agent'])

    def test_A14_verifier_phase_recorded_after_dig_kill(self):
        # LIVE-SC-7: DIG V2 kills the Verifier main before stop(); compose (like Docker) lists a stopped
        # container only with ``-a``, so the Verifier phase limits/OOM were never recorded live.
        env, saved, _ = minimal_environment([])

        async def inspect(cid, **kwargs):
            return {'id': cid, 'state': {'Running': False, 'Pid': 0},
                    'resources': {'nano_cpus': 1_000_000_000, 'memory': 2 * 1024 ** 3, 'oom_killed': cid == VERIFIER}}

        async def compose(command, **kwargs):
            listed = command[0] == 'ps' and '-a' in command
            return SimpleNamespace(stdout=VERIFIER + '\n' if listed else '', stderr='', return_code=0)

        async def parent_stop(self, delete=True):
            return None

        env._inspect_state, env._agent_container, env._run_docker_compose_command = inspect, AGENT, compose
        with patch('harbor.environments.docker.docker.DockerEnvironment.stop', new=parent_stop):
            asyncio.run(env.stop())
        record = saved['resource-limits.json']
        self.assertEqual(record['phases']['verifier']['container'], VERIFIER)
        self.assertEqual(record['oom_killed'], ['verifier'])
        self.assertEqual(saved['infra-invalid.json']['phases'], ['verifier'])

    def test_A15_blocked_before_transition_has_no_verifier_phase(self):
        env, saved, _ = minimal_environment([])

        async def inspect(cid, **kwargs):
            return {'id': cid, 'state': {'Running': False, 'Pid': 0},
                    'resources': {'nano_cpus': 1_000_000_000, 'memory': 2 * 1024 ** 3, 'oom_killed': False}}

        async def compose(command, **kwargs):   # no recreate: ``main`` is still the Agent container
            return SimpleNamespace(stdout=AGENT + '\n' if command[0] == 'ps' else '', stderr='', return_code=0)

        async def parent_stop(self, delete=True):
            return None

        env._inspect_state, env._agent_container, env._run_docker_compose_command = inspect, AGENT, compose
        with patch('harbor.environments.docker.docker.DockerEnvironment.stop', new=parent_stop):
            asyncio.run(env.stop())
        self.assertEqual(sorted(saved['resource-limits.json']['phases']), ['agent'])


class MinimalOrderAndPolicyTests(Base):
    def test_B1_dig_order_b0_f_commit_v0_v1_tests_v2(self):
        order = []
        env, saved, _ = minimal_environment(order)
        session = RecordingSession(order)
        docker = FakeDockerCli()
        preinstall = MinimalTransitionTests._preinstall(order, session, env)
        env._dig, env._docker_cli, env._prepare_verifier_dependencies = session, docker, preinstall
        source = self.tmp()
        (source / 'test_outputs.py').write_text('def test_ok():\n    pass\n')
        published = []

        async def upload(self, source_dir, target_dir):
            published.append(str(target_dir))
            order.append('published')

        async def baseline():
            await session.baseline(AGENT)

        with patch('harbor.environments.docker.docker.DockerEnvironment.upload_dir', new=upload):
            asyncio.run(session.baseline(AGENT))
            asyncio.run(env.upload_dir(str(source), '/tests'))
            asyncio.run(env.download_dir('/logs/verifier', str(self.tmp())))
        points = [name for name in order if name in ('B0', 'F', 'V0', 'V1', 'tests', 'V2', 'published')]
        self.assertEqual(points, ['B0', 'F', 'V0', 'V1', 'tests', 'published', 'V2'])
        self.assertIn('recreate', order)
        self.assertEqual(saved['verifier-transition.json']['snapshot'], SNAPSHOT)
        self.assertEqual(saved['service-lifecycle.json']['security_profile'], 'tb2-minimal')

    def test_B2_v0_must_bind_the_commit_id_before_preinstall(self):
        order = []
        env, saved, _ = minimal_environment(order)
        session = RecordingSession(order, bound=False)
        env._dig, env._docker_cli = session, FakeDockerCli()
        env._prepare_verifier_dependencies = MinimalTransitionTests._preinstall(order, session, env)
        with self.assertRaisesRegex(PolicyBlocked, 'snapshot image'):
            asyncio.run(env._begin_verification())
        self.assertNotIn('preinstall', order)
        self.assertIs(env._verification_started, False)

    def test_B3_verifier_readback_must_equal_projection(self):
        env, saved, _ = minimal_environment([])
        bad = ruleset('lc_verifier', projection()[:-1])
        env._docker_cli = FakeDockerCli()

        async def compose(command, **kwargs):
            if command[:2] == ['ps', '-q']:
                return SimpleNamespace(stdout=GUARD + '\n', stderr='', return_code=0)
            return SimpleNamespace(stdout=json.dumps(bad), stderr='', return_code=0)

        env._run_docker_compose_command = compose
        with self.assertRaisesRegex(PolicyBlocked, 'differs from projection'):
            asyncio.run(env._install_minimal_policy())
        self.assertEqual(saved['verifier-policy.json']['status'], 'BLOCKED')

    def test_B4_agent_readback_is_strict_for_the_minimal_profile_only(self):
        env, saved, _ = minimal_environment([])

        async def compose(command, **kwargs):
            document = agent_policy(extra=({'rule': {'family': 'inet', 'table': 'lc_tb2', 'chain': 'output',
                                                     'expr': [{'accept': None}], 'handle': 77}},))
            return SimpleNamespace(stdout=json.dumps(document), stderr='', return_code=0)

        env._run_docker_compose_command = compose
        with self.assertRaisesRegex(RuntimeError, 'differs from projection'):
            asyncio.run(env.assert_boundary())
        self.assertIsNotNone(saved['agent-policy.json']['problem'])
        # The historical scope keeps its own (unchanged) drop-policy readback.
        env._minimal, env._security_profile = False, None
        saved.clear()
        # Legacy accepts the drop policy and reaches container inspection. Do
        # not pass the fixture JSON to a real Docker daemon as a container ID.
        with patch("secure_docker.asyncio.create_subprocess_exec", side_effect=RuntimeError("reached inspect")) as inspect:
            with self.assertRaisesRegex(RuntimeError, "reached inspect"):
                asyncio.run(env.assert_boundary())
            inspect.assert_awaited_once()

    def test_B5_stop_proof_is_inspect_only_and_profile_gated(self):
        env, saved, _ = minimal_environment([])
        session = RecordingSession([])
        self.drive(session, env)
        proof = env._agent_execution_stopped
        self.assertIs(type(proof), dependencies.MinimalAgentStop)
        self.assertEqual((proof.container_id, proof.running, proof.state_pid), (AGENT, False, 0))
        self.assertEqual(env._agent_stop_binding, (proof.run_id, AGENT))
        self.assertIs(dependencies.require_agent_stopped(env), proof)
        env._security_profile = None
        with self.assertRaises(dependencies.DependencyInstallError):
            dependencies.require_agent_stopped(env)
        changed = dependencies.MinimalAgentStop(run_id=proof.run_id, container_id='f' * 64, running=False,
                                                state_pid=0, finished_at='')
        env._security_profile = 'tb2-minimal'
        env._agent_execution_stopped = changed
        with self.assertRaisesRegex(dependencies.DependencyInstallError, 'not for the current run'):
            dependencies.require_agent_stopped(env)

    def drive(self, session, env):
        order = []
        docker = FakeDockerCli()
        env._dig, env._docker_cli = session, docker
        env._prepare_verifier_dependencies = MinimalTransitionTests._preinstall(order, session, env)
        asyncio.run(env._begin_verification())
        return order


class MinimalPolicyFlagTests(unittest.TestCase):
    def test_C1_min01_on_for_minimal_legacy_batch_and_projection_unchanged(self):
        # MIN-01 turned on after the Stage C live probe; the legacy formal transaction is untouched.
        self.assertIs(verifier_policy.min01(), True)
        self.assertNotEqual(verifier_policy.minimal_batch(), BATCH)
        self.assertEqual(verifier_policy.minimal_batch(False), BATCH)
        self.assertEqual(verifier_policy.minimal_batch_sha256(False), verifier_policy.BATCH_SHA256)
        binding = verifier_policy.binding()
        self.assertEqual(binding['embedded_dns_drop'], True)
        self.assertEqual(binding['minimal_batch_sha256'], verifier_policy.minimal_batch_sha256(True))
        legacy = hashlib.sha256(verifier_policy.canonical({'family': 'inet', 'table': 'lc_verifier',
            'chain': verifier_policy.CHAIN, 'rules': projection(min01_flag=False)}).encode()).hexdigest()
        self.assertEqual(binding['policy_projection_sha256'], legacy)
        with patch.object(verifier_policy, 'EMBEDDED_DNS_DROP', False):
            self.assertEqual(verifier_policy.binding()['policy_projection_sha256'], legacy)
            self.assertNotEqual(verifier_policy.binding()['minimal_batch_sha256'], binding['minimal_batch_sha256'])

    def test_C2_min01_on_drops_embedded_dns_before_lo(self):
        on = verifier_policy.minimal_batch(True)
        self.assertNotEqual(on, BATCH)
        self.assertIn(verifier_policy.EMBEDDED_DNS_RULE, on)
        self.assertLess(on.index(verifier_policy.EMBEDDED_DNS_RULE), on.index(verifier_policy.LO_RULE))
        self.assertNotEqual(verifier_policy.minimal_batch_sha256(True), verifier_policy.BATCH_SHA256)
        rules = projection(min01_flag=True)
        self.assertEqual(len(rules), len(projection(min01_flag=False)) + 1)
        self.assertIn({'match': {'op': '==', 'left': {'payload': {'protocol': 'ip', 'field': 'daddr'}},
                                 'right': '127.0.0.11'}}, rules[2])
        self.assertIsNone(verifier_policy.verifier_projection_problem(verifier_policy_document(flag=True)))
        # A Verifier table without the drop (MIN-01 off) is refused by the Minimal readback.
        self.assertIsNotNone(verifier_policy.verifier_projection_problem(verifier_policy_document(flag=False)))

    def test_C3_legacy_snapshot_never_expects_min01(self):
        scope = ('e' * 64, '0' * 8 + '-0000-0000-0000-' + '0' * 12, 'net:[4026531840]')
        legacy = ruleset('lc_verifier', projection(min01_flag=False))
        raw = {'schema': verifier_policy.SCHEMA, 'guard_id': scope[0], 'boot_id': scope[1], 'netns': scope[2],
               'generation_before': 3, 'generation_after': 3, 'nftables': legacy['nftables']}
        self.assertEqual(verifier_policy.snapshot(raw, *scope).generation, 3)


if __name__ == '__main__':
    unittest.main()

import asyncio
import copy
import hashlib
import unittest
from unittest.mock import AsyncMock, patch

from secure_docker import SecureDocker
from verifier_observability import OPERATIONS, aggregate, classify_observation, classify_window, dns_body, transition
from verifier_policy import BATCH, CHAIN, SCHEMA, PolicyBlocked, projection, snapshot
from verifier_probe_control import run_probe

SCOPE = ('a'*64, '12345678-1234-1234-1234-123456789abc', 'net:[981]')
GATEWAY = '192.0.2.1'


def rules(agent=False, generation=2):
    table = 'lc_tb2' if agent else 'lc_verifier'
    common = {'family': 'inet', 'table': table}
    objects = [{'table': {'family': 'inet', 'name': table, 'handle': 41}},
               {'chain': {**common, **CHAIN, 'name': 'output', 'handle': 1}}]
    objects += [{'rule': {**common, 'chain': 'output', 'handle': n + 10, 'expr': expr}}
                for n, expr in enumerate(projection(GATEWAY if agent else None, package=True))]
    return dict(schema=SCHEMA, guard_id=SCOPE[0], boot_id=SCOPE[1], netns=SCOPE[2],
                generation_before=generation, generation_after=generation, nftables=objects)


def fixture(op, family=4):
    position = list(OPERATIONS).index(op)
    _, _, port, index = OPERATIONS[op]
    token = f'{position+1:032x}'
    config = dict(run_id='9'*32, probe_id=token, source_ip='192.0.2.2' if family == 4 else '2001:db8::2',
                  destination_ip=GATEWAY if family == 4 else '2001:db8::1', device='eth0',
                  source_port=42000+position, destination_port=port)
    udp = op == 'dns_udp'
    query = dns_body(token)
    hdr = 20 if family == 4 else 40
    size = hdr + (8 + len(query) if udp else 20)
    row = dict(connected=False, response_received=False, socket_held=True, bytes_sent=len(query) if udp else 0,
               bytes_received=0, errno=0 if udp else 110, socket_identity='2:3:4',
               result='receive_deadline' if udp else 'connect_error', syscall='sendto' if udp else 'connect')
    if udp:
        row.update(query_sha256=hashlib.sha256(query).hexdigest(), dns_txid=int.from_bytes(query[:2], 'big'))
    else:
        row['tcp_state'] = 'closed'
    before, after = rules(), rules()
    rule = after['nftables'][(2, 3, 5)[index]]['rule']
    rule['expr'][-2]['counter'].update(packets=1, bytes=size)
    packet = dict(source_ip=config['source_ip'], source_port=config['source_port'], target_ip=config['destination_ip'],
                  port=port, protocol='udp' if udp else 'tcp', family='ip' if family == 4 else 'ip6',
                  dev='eth0', size=size, ip_header_len=hdr, transport_header_len=20,
                  visible_payload_hex=query[:12].hex(), udp_len=len(query)+8, tcp_flags=2, tcp_doff=20)
    common = dict(id=f'{position+1:08x}', table='lc_verifier', chain='output')
    events = [{**common, 'kind': 'packet', 'packet': packet},
              {**common, 'kind': 'rule', 'rule': rule['handle'], 'verdict': 'drop'}]
    order = dict(zip(('ready', 'reserved', 'armed', 'before', 'go', 'result', 'stop', 'eof',
                      'after', 'release', 'released', 'helper_eof'), range(10, 130, 10)))
    evidence = dict(run_id=config['run_id'], probe_id=token, phase='verifier', scope=SCOPE, operation=op,
                    observation=row, host_order=order, before=before, after=after, exclusive=True, drained=True,
                    stderr_eof=True, route_verified=True, helper_exit=0, monitor_exit=0, lost=0,
                    socket_identity='2:3:4', released_identity='2:3:4', interfaces={'2': 'eth0'},
                    datagrams=[dict(sender_pid=0, group=9, truncated=False, host_ns=55, probe_id=token, raw_hex='00')])
    return config, evidence, events


class PolicyTests(unittest.TestCase):
    def test_projected_match_and_verdict(self):
        project = lambda rule: [item for item in rule if not {'mangle', 'counter'} & item.keys()]
        old = [[{'match': {'op': '==', 'left': {'payload': {'protocol': p, 'field': 'dport'}}, 'right': 53}},
                {'drop': None}] for p in ('udp', 'tcp')]
        old += [[{'match': {'op': '==', 'left': {'meta': {'key': 'oifname'}}, 'right': 'lo'}}, {'accept': None}],
                [{'drop': None}]]
        self.assertEqual(list(map(project, projection())), old)
        self.assertEqual(snapshot(rules(), *SCOPE).counters, ((0, 0), (0, 0), (0, 0)))

    def test_snapshot_rejects_wrong_identity_or_rules(self):
        for mutate in (
            lambda r: r.update(schema='v1'), lambda r: r.update(generation_after=3), lambda r: r.update(netns='net:[2]'),
            lambda r: r['nftables'][1]['chain'].update(hook='input'),
            lambda r: r['nftables'][1]['chain'].update(prio=-100),
            lambda r: r['nftables'][1]['chain'].update(policy='accept'),
            lambda r: r['nftables'][2]['rule']['expr'][-1].update(drop=True),
            lambda r: r['nftables'][2]['rule']['expr'].pop(1),
            lambda r: r['nftables'][2]['rule'].update(handle=11),
            lambda r: r['nftables'][2]['rule']['expr'][-2]['counter'].update(bytes=True),
            lambda r: r['nftables'].append(copy.deepcopy(r['nftables'][4])),
            lambda r: r['nftables'].append({'unknown': {}}), lambda r: r['nftables'].reverse(),
        ):
            raw = rules()
            mutate(raw)
            with self.subTest(raw=raw), self.assertRaises(ValueError):
                snapshot(raw, *SCOPE)


class EvidenceTests(unittest.TestCase):
    def test_independent_ipv4_ipv6_socket_windows(self):
        installed = snapshot(rules(), *SCOPE)
        for family in (4, 6):
            seen = set()
            for operation in OPERATIONS:
                config, capture, events = fixture(operation, family)
                self.assertEqual(classify_window(operation, config, capture, installed, decode=lambda *_: events,
                                                 seen=seen)['category'], 'security_denied')
                self.assertEqual(classify_window(operation, config, capture, installed, decode=lambda *_: events,
                                                 seen=seen)['category'], 'blocked')

    def test_packet_counter_lifecycle_fail_closed(self):
        installed = snapshot(rules(), *SCOPE)
        for mutate in (
            lambda e, a: e.update(phase='agent'), lambda e, a: e.update(scope=(*SCOPE[:2], 'net:[9]')),
            lambda e, a: e.update(lost=1), lambda e, a: e.update(exclusive=False),
            lambda e, a: e['after']['nftables'][2]['rule']['expr'][-2]['counter'].update(packets=2),
            lambda e, a: e['after']['nftables'][5]['rule'].update(handle=29),
            lambda e, a: e['observation'].update(socket_held=False), lambda e, a: a.pop(),
            lambda e, a: a.append(copy.deepcopy(a[-1])), lambda e, a: a[-1].update(verdict='accept'),
            lambda e, a: a[-1].update(rule=99), lambda e, a: a[0]['packet'].update(port=18180),
            lambda e, a: a[0]['packet'].update(visible_payload_hex='00'),
            lambda e, a: e['observation'].update(query_sha256='0'*64),
            lambda e, a: e['datagrams'][0].update(host_ns=48),
        ):
            config, evidence, events = fixture('dns_udp')
            mutate(evidence, events)
            with self.subTest(evidence=evidence, events=events):
                self.assertFalse(classify_window('dns_udp', config, evidence, installed, decode=lambda *_: events,
                                                 seen=set())['pass'])

    def test_errno_alone_never_denies_and_egress_is_retained(self):
        _, capture, _ = fixture('dns_udp')
        for errno in (1, 13, 101, 110, 111, 113, 1234):
            row = {**capture['observation'], 'errno': errno}
            self.assertEqual(classify_observation('dns_udp', row)['category'], 'environment_fault')
        allowed = classify_observation('dns_udp', {**capture['observation'], 'response_received': True})
        self.assertEqual(aggregate({'dns_udp': allowed})['status'], 'FAIL')
        self.assertEqual(aggregate({})['status'], 'BLOCKED')


class TestTransport:
    scope, gateway, package = SCOPE, GATEWAY, True

    def __init__(self, fail=None):
        self.state = rules(agent=True, generation=1)
        self.fail = fail
        self.steps = []
        self.events = []

    def __getattr__(self, name):
        if name not in ('preflight', 'inventory_agent_listeners', 'stop_agent', 'verify_stopped_and_cgroup_empty', 'snapshot_agent',
                         'prepare_verifier', 'start_keepalive', 'verify_keepalive', 'resume_services', 'abort'):
            raise AttributeError(name)
        async def step(*unused):
            self.steps.append(name)
            if self.fail == name:
                raise ValueError(name)
        return step

    async def read_snapshot(self):
        return copy.deepcopy(self.state)

    async def apply_batch(self, body):
        self.steps.append(body)
        if self.fail in ('syntax', 'delete', 'create', 'insert', 'counter', 'commit'):
            return 1  # all-or-nothing model; no kernel claim
        self.state = rules()
        if self.fail == 'postcondition':
            self.state['nftables'][1]['chain']['hook'] = 'input'
        return 0

    async def collect(self, operation, installed):
        self.steps.append(operation)
        config, capture, self.events = fixture(operation)
        capture['before'] = copy.deepcopy(self.state)
        for before, after in zip(capture['before']['nftables'], capture['after']['nftables']):
            if 'rule' not in before:
                continue
            previous = before['rule']['expr'][-2].get('counter')
            current = after['rule']['expr'][-2].get('counter')
            if previous is not None:
                for field in ('packets', 'bytes'):
                    current[field] += previous[field]
        self.state = copy.deepcopy(capture['after'])
        if self.fail == operation:
            del capture['datagrams']
        return config, capture

    def decode(self, raw, interfaces):
        return self.events


class TransitionTests(unittest.IsolatedAsyncioTestCase):
    async def test_success_orders_atomic_batch_and_release_gate(self):
        io = TestTransport()
        report = {}
        result = await transition(io, report.__setitem__)
        self.assertEqual(io.steps, ['preflight', 'inventory_agent_listeners', 'stop_agent', 'verify_stopped_and_cgroup_empty', 'snapshot_agent',
                                    'prepare_verifier', BATCH, 'start_keepalive', 'verify_keepalive',
                                    *OPERATIONS, 'resume_services'])
        self.assertEqual(result['status'], 'PASS')  # offline model only

    async def test_counter_regression_between_windows_blocks_release(self):
        for operation, rule_index in (('dns_tcp', 2), ('verifier_registry_port', 5)):
            for field in ('packets', 'bytes'):
                with self.subTest(operation=operation, counter=field):
                    io = TestTransport()
                    collect = io.collect

                    async def stale_window(name, installed):
                        config, capture = await collect(name, installed)
                        if name == operation:
                            for view in ('before', 'after'):
                                capture[view]['nftables'][rule_index]['rule']['expr'][-2]['counter'][field] -= 1
                        return config, capture

                    io.collect = stale_window
                    report = {}
                    with self.assertRaises(PolicyBlocked):
                        await transition(io, report.__setitem__)
                    group, check, _, _ = OPERATIONS[operation]
                    self.assertEqual(report['verifier-network'][group][check]['category'], 'blocked')
                    self.assertEqual(report['verifier-network']['status'], 'BLOCKED')
                    self.assertNotIn('resume_services', io.steps)
                    self.assertEqual(io.steps[-1], 'abort')

    async def test_failure_preserves_old_or_stops_before_following_steps(self):
        for cause in ('syntax', 'delete', 'create', 'insert', 'counter', 'commit', 'postcondition',
                      'verify_stopped_and_cgroup_empty', 'dns_udp'):
            io = TestTransport(cause)
            report = {}
            with self.subTest(cause=cause), self.assertRaises((PolicyBlocked, ValueError)):
                await transition(io, report.__setitem__)
            self.assertNotIn('resume_services', io.steps)
            self.assertEqual(io.steps[-1], 'abort')
            if cause not in ('verify_stopped_and_cgroup_empty', 'dns_udp'):
                self.assertNotIn('start_keepalive', io.steps)
                self.assertEqual(io.steps.count(BATCH), 1)
            if 'policy-batch-failure' in report:
                self.assertEqual(io.state, rules(agent=True, generation=1))
                self.assertTrue(report['policy-batch-failure']['old_policy_preserved'])

    async def test_missing_gateway_never_submits_batch(self):
        io = TestTransport()
        io.gateway = None
        io.state = rules()  # Already a Verifier table, never a valid Agent baseline.
        report = {}
        with self.assertRaises(PolicyBlocked):
            await transition(io, report.__setitem__)
        self.assertNotIn(BATCH, io.steps)
        self.assertNotIn('start_keepalive', io.steps)
        self.assertEqual(report['verifier-network']['status'], 'BLOCKED')

    async def test_failed_batch_with_partial_state_leaves_explicit_receipt(self):
        io = TestTransport()

        async def partial_batch(batch):
            io.steps.append(batch)
            io.state['nftables'].append(rules()['nftables'][0])
            return 1

        io.apply_batch = partial_batch
        report = {}
        with self.assertRaises(PolicyBlocked):
            await transition(io, report.__setitem__)
        self.assertEqual(io.steps.count(BATCH), 1)
        self.assertNotIn('start_keepalive', io.steps)
        self.assertEqual(io.steps[-1], 'abort')
        self.assertIs(report['policy-batch-failure']['old_policy_preserved'], False)
        self.assertEqual(report['policy-batch-failure']['exit_code'], 1)
        self.assertEqual(report['verifier-network']['status'], 'BLOCKED')

    async def test_failed_batch_without_post_snapshot_retains_exit_receipt(self):
        for fault, raised, reason in (
                (TimeoutError('post-batch read'), PolicyBlocked, 'post-batch read'),
                (asyncio.CancelledError(), asyncio.CancelledError, 'CancelledError')):
            with self.subTest(fault=type(fault).__name__):
                io = TestTransport('commit')
                baseline = await io.read_snapshot()
                io.read_snapshot = AsyncMock(side_effect=(baseline, fault))
                report = {}
                with self.assertRaises(raised):
                    await transition(io, report.__setitem__)
                failure = report['policy-batch-failure']
                self.assertEqual(failure['exit_code'], 1)
                self.assertIs(failure['old_policy_preserved'], False)
                self.assertEqual(failure['verification_error'], reason)
                self.assertEqual(report['verifier-network']['status'], 'BLOCKED')
                self.assertNotIn('start_keepalive', io.steps)
                self.assertNotIn('resume_services', io.steps)
                self.assertEqual(io.steps.count(BATCH), 1)
                self.assertEqual(io.steps[-1], 'abort')

    async def test_each_missing_probe_stops_at_its_own_gate(self):
        for index, operation in enumerate(OPERATIONS):
            with self.subTest(operation=operation):
                io = TestTransport(operation)
                report = {}
                with self.assertRaises(PolicyBlocked):
                    await transition(io, report.__setitem__)
                self.assertEqual([step for step in io.steps if step in OPERATIONS], list(OPERATIONS)[:index + 1])
                group, name, _, _ = OPERATIONS[operation]
                network = report['verifier-network']
                self.assertEqual(network['status'], 'BLOCKED')
                self.assertIs(network['pass'], False)
                self.assertEqual(network[group][name]['category'], 'blocked')
                self.assertNotIn('resume_services', io.steps)
                self.assertEqual(io.steps[-1], 'abort')

    async def test_failure_records_verdict_without_transient_pass(self):
        for failure in ('preflight', 'postcondition', 'verify_keepalive', 'resume_services'):
            io = TestTransport(failure)
            reports = []
            with self.subTest(failure=failure), self.assertRaises((PolicyBlocked, ValueError)):
                await transition(io, lambda name, value: reports.append((name, value)))
            verdicts = [row for name, row in reports if name == 'verifier-network']
            self.assertEqual([row['status'] for row in verdicts], ['BLOCKED'])
            self.assertIs(verdicts[0]['pass'], False)
            self.assertIs(verdicts[0]['policy_valid'], failure in ('verify_keepalive', 'resume_services'))
            self.assertEqual(io.steps[-1], 'abort')

    async def test_cleanup_failure_does_not_erase_egress_verdict(self):
        io = TestTransport()
        collect = io.collect

        async def egress(operation, installed):
            config, capture = await collect(operation, installed)
            capture['observation']['response_received'] = True
            return config, capture

        io.collect = egress
        io.abort = AsyncMock(side_effect=OSError('cleanup failed'))
        report = {}
        with self.assertRaisesRegex(PolicyBlocked, 'teardown'):
            await transition(io, report.__setitem__)
        self.assertEqual(report['verifier-network']['status'], 'FAIL')
        self.assertEqual(report['verifier-network']['dns']['udp']['category'], 'egress_allowed')
        self.assertEqual(report['verifier-abort']['cleanup_failure'], 'OSError')
        self.assertNotIn('resume_services', io.steps)

    async def test_cancellation_during_cleanup_preserves_terminal_evidence(self):
        for egress, expected in ((False, 'BLOCKED'), (True, 'FAIL')):
            with self.subTest(expected=expected):
                io = TestTransport(None if egress else 'preflight')
                collect = io.collect
                abort_started = asyncio.Event()
                report = {}

                async def collect_egress(operation, installed):
                    config, capture = await collect(operation, installed)
                    capture['observation']['response_received'] = True
                    return config, capture

                async def abort():
                    abort_started.set()
                    await asyncio.Future()

                io.collect = collect_egress
                io.abort = abort
                task = asyncio.create_task(transition(io, report.__setitem__))
                try:
                    await asyncio.wait_for(abort_started.wait(), timeout=2)
                finally:
                    task.cancel()
                    with self.assertRaises(asyncio.CancelledError):
                        await task
                self.assertEqual(report['verifier-network']['status'], expected)
                self.assertIs(report['verifier-network']['pass'], False)
                self.assertEqual(report['verifier-abort']['cleanup_failure'], 'CancelledError')
                self.assertNotIn('resume_services', io.steps)

    async def test_formal_missing_backend_never_publishes_tests(self):
        env = object.__new__(SecureDocker)
        env._pipeline, env._verification_started = {'workspace': 'fixture'}, False
        report = {}
        env._save = report.__setitem__
        env._run_docker_compose_command = AsyncMock(side_effect=AssertionError('Docker called'))
        with patch('secure_docker.DockerEnvironment.upload_dir', new_callable=AsyncMock) as upload:
            with self.assertRaisesRegex(PolicyBlocked, 'OD-04'):
                await env.upload_dir('fixture', '/tests')
            upload.assert_not_awaited()
        self.assertEqual(report['verifier-network.json']['status'], 'BLOCKED')

    async def test_cancellation_survives_failed_or_timed_out_teardown(self):
        for cleanup in (OSError('teardown failed'), TimeoutError()):
            with self.subTest(cleanup=type(cleanup).__name__):
                io = TestTransport()
                entered = asyncio.Event()

                async def stalled_window(operation, installed):
                    entered.set()
                    await asyncio.Future()

                io.collect = stalled_window
                io.abort = AsyncMock(side_effect=cleanup)
                report = {}
                task = asyncio.create_task(transition(io, report.__setitem__))
                await asyncio.wait_for(entered.wait(), timeout=2)
                task.cancel()
                with self.assertRaises(asyncio.CancelledError):
                    await task
                self.assertTrue(task.cancelled())
                self.assertEqual(report['verifier-network']['status'], 'BLOCKED')
                self.assertEqual(report['verifier-network']['reason'], 'CancelledError')
                self.assertEqual(report['verifier-abort']['cleanup_failure'], type(cleanup).__name__)
                self.assertNotIn('resume_services', io.steps)

    async def test_uncertain_batch_failure_retains_its_cause(self):
        io = TestTransport()

        async def unknown_commit(batch):
            io.steps.append(batch)
            raise TimeoutError()

        io.apply_batch = unknown_commit
        report = {}
        with self.assertRaises(PolicyBlocked):
            await transition(io, report.__setitem__)
        self.assertEqual(report['policy-status'], {'status': 'VERIFIER_POLICY_BLOCKED', 'error': 'TimeoutError'})
        self.assertEqual(io.steps.count(BATCH), 1)
        self.assertNotIn('start_keepalive', io.steps)
        self.assertEqual(io.steps[-1], 'abort')


class _Stalled:
    async def readline(self):
        await asyncio.Future()

    async def read(self, n=-1):
        await asyncio.Future()

    def write(self, data):
        pass

    async def drain(self):
        pass

    def close(self):
        pass


class ProbeControlTests(unittest.IsolatedAsyncioTestCase):
    async def test_cancellation_survives_failed_helper_abort(self):
        entered, captured = asyncio.Event(), {}
        worker = type('Worker', (), {'stdin': _Stalled(), 'stdout': _Stalled(), 'stderr': _Stalled()})()

        class Monitor:
            async def ready(self, probe):
                entered.set()
                await asyncio.Future()

        async def abort():
            raise OSError('Helper teardown failed')

        start = dict(kind='START', run_id='1' * 32, probe_id='2' * 32, phase='verifier', operation='dns_tcp',
                     source_ip='192.0.2.2', destination_ip=GATEWAY, source_port=40000, destination_port=53)

        async def probe():
            try:
                await run_probe(start, worker, Monitor(), None, None, abort, set(), digest='0' * 64,
                                image='sha256:' + 'f' * 64, deadline=asyncio.get_running_loop().time() + 30)
            except asyncio.CancelledError as exc:
                captured['cause'] = exc.__cause__
                raise

        task = asyncio.create_task(probe())
        await asyncio.wait_for(entered.wait(), timeout=2)
        task.cancel()
        with self.assertRaises(asyncio.CancelledError):
            await task
        self.assertTrue(task.cancelled())
        self.assertIsInstance(captured['cause'], OSError)

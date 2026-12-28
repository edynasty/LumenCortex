"""Offline checks for the staged lcx executable and the R5 cognition policy."""
import asyncio
import json
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

from bench005_agent import LcxBench005
from benchmark_agent import LcxBenchmark


class FakeEnvironment:
    package_exec_env = {}
    artifact_port = 18281

    def __init__(self, status):
        self.status, self.calls = status, []

    async def exec(self, command, env=None, **kwargs):
        self.calls.append({'command': command, 'env': dict(env or {})})
        if command == 'pwd':
            return SimpleNamespace(stdout='/app\n', stderr='', return_code=0)
        if command.endswith('/tmp/lcx/lcx cognition status'):
            return SimpleNamespace(stdout=json.dumps(self.status), stderr='', return_code=0)
        return SimpleNamespace(stdout='', stderr='', return_code=0)


def run(status, *, fail=False):
    agent = object.__new__(LcxBenchmark)
    environment, context = FakeEnvironment(status), SimpleNamespace(metadata={'arm': 'LC-BENCHMARK'})

    async def base_run(self, instruction, wrapped, ctx):
        # The real base run: LCX_POLICY exec with an inherited cognition opt-out.
        await wrapped.exec(command='lcx agent', env={'LCX_POLICY': 'full', 'LCX_COGNITION': '0'})
        if fail:
            raise asyncio.TimeoutError()

    with patch.object(LcxBench005, 'run', new=base_run):
        try:
            asyncio.run(agent.run('task', environment, context))
        except asyncio.TimeoutError:
            pass
    return environment, context


class StagedCliTests(unittest.IsolatedAsyncioTestCase):
    async def test_agent_and_status_use_the_uploaded_executable(self):
        environment = FakeEnvironment({'enabled': True})
        environment.upload_file = AsyncMock()
        context = SimpleNamespace(metadata={})
        agent = object.__new__(LcxBenchmark)
        agent.run_id = 'offline-test'
        agent.proxy_url = 'http://host.docker.internal:18180/v1'
        agent.delivery = None
        with tempfile.TemporaryDirectory() as root:
            agent.binary_path = Path(root) / 'lcx'
            agent.binary_path.write_bytes(b'fixture')
            agent.logs_dir = Path(root) / 'trial' / 'agent'
            # Exercise the real staging and command construction without Docker or a model.
            await LcxBench005.setup(agent, environment)
            with patch.object(agent, '_collect', new_callable=AsyncMock) as collect:
                await agent.run('task', environment, context)
                collect.assert_awaited_once()
        self.assertEqual(agent.name(), 'lcx')
        environment.upload_file.assert_any_await(agent.binary_path, '/tmp/lcx/lcx')
        self.assertIn('chmod 755 /tmp/lcx/lcx', [call['command'] for call in environment.calls])
        launch, = [call for call in environment.calls if call['env'].get('LCX_POLICY')]
        self.assertIn('cd /app && /tmp/lcx/lcx agent "$(cat /tmp/lcx/instruction.md)"', launch['command'])
        self.assertEqual(launch['env']['LCX_DEADLINE'], '900s')
        self.assertTrue(context.metadata['cognition']['enabled'])


class CognitionPinTests(unittest.TestCase):
    def test_agent_exec_always_runs_with_cognition_on(self):
        environment, _ = run({'enabled': True})
        agent = [c for c in environment.calls if c['command'].endswith('lcx agent')]
        self.assertEqual(len(agent), 1)
        self.assertEqual(agent[0]['env']['LCX_COGNITION'], '1')

    def test_run_records_cognition_state_even_when_the_run_fails(self):
        for status, fail, enabled in (({'enabled': True, 'state': {}}, False, True),
                                      ({'enabled': False}, False, False),
                                      ({'enabled': True}, True, True)):
            with self.subTest(status=status, fail=fail):
                environment, context = run(status, fail=fail)
                self.assertEqual(context.metadata['cognition']['enabled'], enabled)
                self.assertEqual(context.metadata['arm'], 'LC-BENCHMARK')
                status_call = [c for c in environment.calls if c['command'].endswith('cognition status')][0]
                self.assertTrue(status_call['command'].startswith("cd /app && "))
                self.assertEqual(status_call['env']['XDG_STATE_HOME'], '/tmp/lcx/state')


if __name__ == '__main__':
    unittest.main()

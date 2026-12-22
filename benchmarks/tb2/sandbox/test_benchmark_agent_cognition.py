"""R5 subject: the formal adapter runs lcx-go with Cognitive Core on and records the Run's cognition state.

No container or model: the base adapter's ``run`` is replaced by a stand-in that issues the same
``LCX_POLICY`` exec the real one does, through the environment wrapper the formal adapter builds.
"""
import asyncio
import json
import unittest
from types import SimpleNamespace
from unittest.mock import patch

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
        if command.endswith('lcx-go cognition status'):
            return SimpleNamespace(stdout=json.dumps(self.status), stderr='', return_code=0)
        return SimpleNamespace(stdout='', stderr='', return_code=0)


def run(status, *, fail=False):
    agent = object.__new__(LcxBenchmark)
    environment, context = FakeEnvironment(status), SimpleNamespace(metadata={'arm': 'LC-BENCHMARK'})

    async def base_run(self, instruction, wrapped, ctx):
        # The real base run: LCX_POLICY exec with an inherited cognition opt-out.
        await wrapped.exec(command='lcx-go agent', env={'LCX_POLICY': 'full', 'LCX_COGNITION': '0'})
        if fail:
            raise asyncio.TimeoutError()

    with patch.object(LcxBench005, 'run', new=base_run):
        try:
            asyncio.run(agent.run('task', environment, context))
        except asyncio.TimeoutError:
            pass
    return environment, context


class CognitionPinTests(unittest.TestCase):
    def test_agent_exec_always_runs_with_cognition_on(self):
        environment, _ = run({'enabled': True})
        agent = [c for c in environment.calls if c['command'].endswith('lcx-go agent')]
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

"""Offline regressions for stop-readiness invalidation and publication."""
import asyncio
from unittest.mock import AsyncMock, patch

import dependencies
from stage_c_wp1_adapter import publish_stage_c_marker
from test_agent_stop_readiness import (
    Base, acceptance_environment, agent_backend, cgroupfs, process, publication, publish, verified,
)
from verifier_policy import PolicyBlocked


class StopProofLifecycleTests(Base):
    def make_env(self, root):
        env = acceptance_environment(root)
        self.addCleanup(env._boundary_tmp.cleanup)
        return env

    def assert_revoked(self, env):
        self.assertIsNone(env._agent_stop_binding)
        with self.assertRaises(dependencies.DependencyInstallError):
            dependencies.require_agent_stopped(env)

    def test_new_stop_failure_revokes_old_readiness(self):
        for phase in ('inspect', 'stop'):
            with self.subTest(phase=phase):
                root = self.root()
                env = self.make_env(root)
                verified(env, root)
                backend = agent_backend(env)
                stub = '_inspect' if phase == 'inspect' else '_docker'
                with patch.object(backend, stub, AsyncMock(side_effect=OSError(phase))):
                    with self.assertRaises(OSError):
                        asyncio.run(backend.stop_agent())
                self.assert_revoked(env)
                self.assertIsNone(env._agent_execution_stopped)

    def test_failed_stop_recheck_revokes_readiness(self):
        root = self.root()
        env = self.make_env(root)
        backend = verified(env, root)
        with patch.object(backend, '_inspect', AsyncMock(side_effect=OSError('recheck'))):
            with self.assertRaises(OSError):
                asyncio.run(backend.verify_stopped_and_cgroup_empty())
        self.assert_revoked(env)
        self.assertIsNone(env._agent_execution_stopped)
        self.assertNotIn('agent_stopped', backend.lifecycle)

    def test_verify_requires_matching_stop_attempt(self):
        root = self.root()
        env = self.make_env(root)
        backend = agent_backend(env)
        with patch.object(backend, '_inspect', AsyncMock()) as inspect:
            with self.assertRaisesRegex(PolicyBlocked, 'matching Agent stop attempt'):
                asyncio.run(backend.verify_stopped_and_cgroup_empty())
        inspect.assert_not_awaited()
        self.assert_revoked(env)

    def test_daemon_pid_must_be_integer_zero(self):
        root = self.root()
        env = self.make_env(root)
        backend = agent_backend(env, {'Running': False, 'Pid': False})
        asyncio.run(backend.stop_agent())
        with cgroupfs(root), process():
            with self.assertRaisesRegex(PolicyBlocked, 'daemon stop could not be verified'):
                asyncio.run(backend.verify_stopped_and_cgroup_empty())
        self.assert_revoked(env)
        self.assertIsNone(env._agent_execution_stopped)

    def test_formal_failure_revokes_admission_and_marker_cannot_retry(self):
        with publication(self.root(), fail_on='sha256sum -c --strict SHA256SUMS') as p:
            with self.assertRaises(dependencies.DependencyInstallError):
                asyncio.run(publish(p))
            self.assert_revoked(p.env)
            self.assertIs(type(p.env._agent_execution_stopped), dependencies.AgentStopProof)
            self.assertIs(p.env._verification_started, False)
            with self.assertRaisesRegex(PolicyBlocked, 'already attempted'):
                asyncio.run(publish_stage_c_marker(p.env, str(p.source)))
            self.assertEqual(p.boundary.published, [])

    def test_cancellation_revokes_admission_without_publication(self):
        with publication(self.root()) as p:
            async def exercise():
                entered = asyncio.Event()

                async def wait_at_resume():
                    entered.set()
                    await asyncio.Future()

                with patch.object(p.transport, 'resume_services', wait_at_resume):
                    task = asyncio.create_task(publish(p))
                    await asyncio.wait_for(entered.wait(), 2)
                    task.cancel()
                    with self.assertRaises(asyncio.CancelledError):
                        await task
                self.assert_revoked(p.env)
                self.assertIs(p.env._verification_started, False)
                with self.assertRaisesRegex(PolicyBlocked, 'already attempted'):
                    await p.env.upload_dir(str(p.source), '/tests')

            asyncio.run(exercise())
            self.assertEqual(p.boundary.published, [])
            p.plan.assert_not_called()

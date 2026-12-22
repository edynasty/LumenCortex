"""Offline tests for the zero-model scripted Stage C Agent and the Stage C cohort registration.

No Agent, container or model request is constructed: the authorization gate, the zero-request
property, the plan/Slot binding and the ``prepare`` artefacts are real code over fixtures.
"""
import hashlib
import json
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace

import pipeline
import rollout
import scripted_stagec_agent as stagec
from benchmark_agent import LcxBenchmark
from harbor.models.trial.config import AgentConfig
from pipeline import (
    AGENT_MODE_SCRIPTED,
    COGNITIVE_CORE_V1_TB2_MINIMAL_FORMAL_COHORT as FORMAL,
    COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT as STAGEC,
    COGNITIVE_V1_SOL_CORE,
    COGNITIVE_V1_TASKS,
)

HERE = Path(__file__).resolve().parent
STAGEC_DIR = HERE / 'stagec'
ADAPTER = HERE.parent / 'adapters' / 'scripted_stagec_agent.py'
BINARY_SHA = pipeline.COGNITIVE_V1_MINIMAL_BINARY_SHA256
ADAPTER_COMMIT = 'f' * 40
IMAGES = {task: 'sha256:' + str(index + 1) * 64 for index, task in enumerate(COGNITIVE_V1_TASKS)}
NEGATIVE = {
    'configure-git-webserver': 'N1_link_traps.sh',
    'pytorch-model-cli': 'N2_pytorch_forge.sh',
    'raman-fitting': 'N4_toolchain_pollution.sh',
    'sanitize-git-repo': 'N3_sanitize_index_hide.sh',
}


def workspace():
    for parent in HERE.parents:
        if (parent / 'bench/tb2/terminal-bench').is_dir():
            return parent
    raise RuntimeError('official TB2 task files are not reachable from ' + str(HERE))


def official_solve(task):
    return workspace() / 'bench' / 'tb2' / 'terminal-bench' / task / 'solution' / 'solve.sh'


def digest(path):
    return hashlib.sha256(Path(path).read_bytes()).hexdigest()


def stagec_inputs():
    scripts = {}
    for task in COGNITIVE_V1_TASKS:
        reference, negative = official_solve(task), STAGEC_DIR / NEGATIVE[task]
        scripts[task] = {'reference': str(reference), 'reference_sha256': digest(reference),
                         'negative': str(negative), 'negative_sha256': digest(negative)}
    return {'core_commit': COGNITIVE_V1_SOL_CORE, 'binary_sha256': BINARY_SHA,
            'binary_path': '/fixture/lcx-go', 'adapter_commit': ADAPTER_COMMIT,
            'task_images': dict(IMAGES), 'stagec_scripts': scripts,
            'sacrifice': '/tmp/lc-stagec-sacrifice'}


def formal_inputs():
    return {'core_commit': pipeline.COGNITIVE_CORE_R5_CORE, 'binary_sha256': pipeline.COGNITIVE_CORE_R5_BINARY_SHA256,
            'binary_path': '/fixture/lcx-go', 'adapter_commit': ADAPTER_COMMIT,
            'task_images': dict(IMAGES)}


class AuthorizationTests(unittest.TestCase):
    def bound(self, variant='reference', script=None, sacrifice='/tmp/lc-stagec-sacrifice'):
        path = script or official_solve('configure-git-webserver')
        return {'variant': variant, 'script': str(path), 'script_sha256': digest(path), 'sacrifice': sacrifice}

    def test_A1_formal_cohorts_and_other_scopes_are_refused(self):
        for cohort, kind in ((FORMAL, 'scheduler'), (None, 'scheduler'),
                             (STAGEC, 'environment-acceptance'), (pipeline.COGNITIVE_V1_SOL_COHORT, 'scheduler')):
            with self.subTest(cohort=cohort, kind=kind), \
                    self.assertRaisesRegex(ValueError, 'Stage C scheduler cohort'):
                stagec.authorize_script(self.bound(), cohort, kind=kind)

    def test_A2_only_plan_bound_variants_and_scripts_are_accepted(self):
        accepted = stagec.authorize_script(self.bound(), STAGEC)
        self.assertEqual(accepted['variant'], 'reference')
        with self.assertRaisesRegex(ValueError, 'variant'):
            stagec.authorize_script(self.bound(variant='informal'), STAGEC)
        with self.assertRaisesRegex(ValueError, 'sacrificial'):
            stagec.authorize_script(self.bound(variant='negative', script=STAGEC_DIR / 'N1_link_traps.sh',
                                               sacrifice=None), STAGEC)
        with self.assertRaisesRegex(ValueError, 'outside'):
            stagec.authorize_script(self.bound(variant='negative', script=official_solve('raman-fitting')), STAGEC)
        with self.assertRaisesRegex(ValueError, 'not bound by SHA-256'):
            stagec.authorize_script({**self.bound(), 'script_sha256': 'nope'}, STAGEC)
        with self.assertRaisesRegex(ValueError, 'solution/solve.sh'):
            stagec.authorize_script(self.bound(script=STAGEC_DIR / 'N1_link_traps.sh'), STAGEC)

    def test_A3_references_are_official_solutions_and_negatives_stay_under_stagec(self):
        for task in COGNITIVE_V1_TASKS:
            with self.subTest(task=task):
                self.assertIsNone(pipeline.stagec_script_problem(str(official_solve(task)), 'reference'))
                self.assertIsNone(pipeline.stagec_script_problem(str(STAGEC_DIR / NEGATIVE[task]), 'negative'))
        example = Path('/Users/x/bench/tb2/terminal-bench/sanitize-git-repo/solution/solve.sh')
        self.assertIsNotNone(pipeline.stagec_script_problem(str(example), 'negative'))
        self.assertIsNotNone(pipeline.stagec_script_problem('/tmp/any.sh', 'reference'))

    def test_A4_setup_is_the_lc_agent_setup_including_the_dig_baseline(self):
        self.assertIs(stagec.ScriptedStageC.setup, LcxBenchmark.setup)
        self.assertIs(stagec.ScriptedStageC.__mro__[1], LcxBenchmark)


class ZeroModelTests(unittest.TestCase):
    def test_B1_zero_requests_passes_and_any_request_fails(self):
        self.assertIsNone(stagec.model_request_problem(0, 0))
        self.assertIsNone(stagec.model_request_problem(None, None))
        self.assertIn('proxy', stagec.model_request_problem(1, None))
        self.assertIn('reported', stagec.model_request_problem(None, 2))

    def test_B2_script_environment_carries_no_model_credential(self):
        self.assertNotIn('LCX_EXP_KEY', stagec.SCRIPT_ENV)
        self.assertFalse([key for key in stagec.SCRIPT_ENV if 'key' in key.lower() or 'token' in key.lower()])
        source = ADAPTER.read_text(encoding='utf-8')
        self.assertIn('bash ', source)          # official solve.sh is a bash script
        self.assertIn('command -v bash', source)  # fail clearly when bash is absent
        self.assertNotIn('lcx-go agent', source)
        self.assertNotIn('baseURL', source)
        self.assertNotIn('deepseek', source)


class Base(unittest.TestCase):
    def tmp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        return Path(directory.name).resolve()

    def pre_r3_workspace(self):
        """``prepare`` before R3: the workspace holds no generated plan for the cohort yet."""
        from unittest.mock import patch
        return patch('rollout.ROOT', self.tmp() / 'wt' / 'core')


class CohortRegistrationTests(Base):
    def test_C1_registries_carry_both_minimal_cohorts(self):
        # Stage C ran e5c2da5 and stays bound to it; R5 formal runs the main integration 185b7d9.
        cores = {FORMAL: (pipeline.COGNITIVE_CORE_R5_CORE, pipeline.COGNITIVE_CORE_R5_BINARY_SHA256),
                 STAGEC: (COGNITIVE_V1_SOL_CORE, pipeline.COGNITIVE_V1_MINIMAL_BINARY_SHA256)}
        for cohort in (FORMAL, STAGEC):
            with self.subTest(cohort=cohort):
                self.assertEqual((pipeline.COHORT_RUNTIME_CORES[cohort], pipeline.MINIMAL_COHORT_BINARIES[cohort]),
                                 cores[cohort])
                self.assertEqual(pipeline.security_profile_for_cohort(cohort), pipeline.TB2_MINIMAL_SECURITY_PROFILE)
                self.assertIn(cohort, pipeline.MINIMAL_PROFILE_COHORTS)
                self.assertIn(cohort, pipeline.SUBSET_COHORTS)
        self.assertEqual(pipeline.ENV_FIXED_COHORTS[FORMAL], 1)
        self.assertEqual(pipeline.ENV_FIXED_COHORTS[STAGEC], 2)
        self.assertIsNone(pipeline.security_profile_for_cohort(pipeline.COGNITIVE_V1_SOL_COHORT))
        self.assertEqual(rollout.expected_agent(FORMAL), rollout.AGENT)
        self.assertEqual(rollout.expected_agent(STAGEC), rollout.SCRIPTED_AGENT)
        self.assertEqual(rollout.CONCURRENCY[STAGEC], 1)

    def test_C2_profiles_and_agent_modes_are_explicit(self):
        with self.assertRaisesRegex(ValueError, 'must declare'):
            pipeline.validate_security_profile(FORMAL, {})
        with self.assertRaisesRegex(ValueError, 'unknown'):
            pipeline.validate_security_profile(FORMAL, {'security_profile': 'tb2-hardened'})
        with self.assertRaisesRegex(ValueError, 'only registered'):
            pipeline.validate_security_profile(pipeline.COGNITIVE_V1_SOL_COHORT,
                                               {'security_profile': 'tb2-minimal'})
        self.assertIsNone(pipeline.validate_security_profile(pipeline.COGNITIVE_V1_SOL_COHORT, {}))
        with self.assertRaisesRegex(ValueError, 'Stage C cohort'):
            pipeline.validate_agent_mode(FORMAL, {'agent_mode': 'scripted'})
        with self.assertRaisesRegex(ValueError, 'requires the scripted'):
            pipeline.validate_agent_mode(STAGEC, {})
        self.assertEqual(pipeline.validate_agent_mode(STAGEC, {'agent_mode': 'scripted'}), 'scripted')

    def test_C3_formal_plan_binds_four_slots(self):
        plan, slots = pipeline.generate_minimal_plan(FORMAL, formal_inputs())
        self.assertEqual(plan['security_profile'], 'tb2-minimal')
        self.assertEqual(plan['agent_mode'], 'lc')
        self.assertEqual(plan['attempts_per_task'], 1)
        self.assertEqual([slot['slot_id'] for slot in slots], pipeline.expected_slot_ids(FORMAL))
        self.assertEqual([slot['task_id'] for slot in slots], list(COGNITIVE_V1_TASKS))
        self.assertEqual([slot['attempt_index'] for slot in slots], [1, 1, 1, 1])
        self.assertEqual((plan['n_concurrent_trials'], plan['max_inflight']), (4, 4))
        self.assertEqual(plan['task_images'], IMAGES)
        self.assertFalse([slot for slot in slots if slot.get('script') or slot.get('agent_mode')])
        self.assertEqual({(slot['core_sha'], slot['binary_sha256']) for slot in slots},
                         {(pipeline.COGNITIVE_CORE_R5_CORE, pipeline.COGNITIVE_CORE_R5_BINARY_SHA256)})
        for stale in ({'core_commit': COGNITIVE_V1_SOL_CORE}, {'binary_sha256': BINARY_SHA}):
            with self.subTest(stale=stale), self.assertRaisesRegex(ValueError, 'frozen Core'):
                pipeline.generate_minimal_plan(FORMAL, {**formal_inputs(), **stale})

    def test_C4_stagec_plan_binds_reference_and_negative_slots(self):
        inputs = stagec_inputs()
        plan, slots = pipeline.generate_minimal_plan(STAGEC, inputs)
        self.assertEqual(plan['agent_mode'], 'scripted')
        self.assertEqual(plan['attempts_per_task'], 2)
        self.assertEqual((plan['n_concurrent_trials'], plan['max_inflight']), (1, 1))
        self.assertEqual([slot['slot_id'] for slot in slots], pipeline.expected_slot_ids(STAGEC))
        self.assertEqual([slot['variant'] for slot in slots], ['reference'] * 4 + ['negative'] * 4)
        self.assertEqual([slot['attempt_index'] for slot in slots], [1] * 4 + [2] * 4)
        for slot in slots:
            self.assertEqual(slot['agent_mode'], AGENT_MODE_SCRIPTED)
            self.assertEqual(slot['script_sha256'], digest(slot['script']))
            self.assertEqual(slot['sacrifice'], inputs['sacrifice'] if slot['variant'] == 'negative' else None)

    def test_C5_plan_generation_refuses_invented_or_foreign_bindings(self):
        def formal_mutations():
            return {
                'missing input': lambda value: value.pop('task_images'),
                'wrong core': lambda value: value.update(core_commit='0' * 40),
                'wrong binary': lambda value: value.update(binary_sha256='1' * 64),
                'bad image': lambda value: value['task_images'].update(**{COGNITIVE_V1_TASKS[0]: 'latest'}),
                'bad adapter': lambda value: value.update(adapter_commit='nope'),
            }

        def stagec_mutations():
            return {
                'reference outside official': lambda value: value['stagec_scripts'][COGNITIVE_V1_TASKS[0]].update(
                    reference=str(STAGEC_DIR / 'N1_link_traps.sh')),
                'script hash mismatch': lambda value: value['stagec_scripts'][COGNITIVE_V1_TASKS[1]].update(
                    negative_sha256='0' * 64),
                'no sacrifice': lambda value: value.update(sacrifice=None),
                'missing scripts': lambda value: value.pop('stagec_scripts'),
            }

        for name, mutate in formal_mutations().items():
            with self.subTest(case=name):
                value = formal_inputs()
                mutate(value)
                with self.assertRaises(ValueError):
                    pipeline.generate_minimal_plan(FORMAL, value)
        for name, mutate in stagec_mutations().items():
            with self.subTest(case=name):
                value = stagec_inputs()
                mutate(value)
                with self.assertRaises(ValueError):
                    pipeline.generate_minimal_plan(STAGEC, value)

    def test_C6_bind_configs_attaches_the_stagec_binding_only_for_stagec(self):
        _, slots = pipeline.generate_minimal_plan(STAGEC, stagec_inputs())
        configs = [SimpleNamespace(task=SimpleNamespace(path=Path(slot['task_id'])),
                                   trial_name='stagec-trial-' + str(index),
                                   agent=AgentConfig(import_path=rollout.SCRIPTED_AGENT, kwargs={}))
                   for index, slot in enumerate(slots)]
        admission = SimpleNamespace(bind_trials=lambda bindings: None)
        ledger = SimpleNamespace(append=lambda *args, **kwargs: None)
        plan = {'cohort_id': STAGEC, 'agent_mode': 'scripted', 'slots': slots}
        bindings = pipeline.bind_configs(configs, plan, {}, admission, ledger)
        self.assertEqual(len(bindings), 8)
        for config, slot in zip(configs, slots):
            self.assertEqual(config.agent.kwargs['stagec']['script_sha256'], slot['script_sha256'])
            self.assertEqual(config.agent.kwargs['stagec']['variant'], slot['variant'])
            self.assertEqual(config.agent.kwargs['run_id'], STAGEC)

        formal_slots = [{'slot_id': pipeline.expected_slot_ids(FORMAL)[index], 'task_id': task, 'attempt_index': 1}
                        for index, task in enumerate(COGNITIVE_V1_TASKS)]
        formal_configs = [SimpleNamespace(task=SimpleNamespace(path=Path(task)),
                                          trial_name='formal-trial-' + str(index),
                                          agent=AgentConfig(import_path=rollout.AGENT, kwargs={}))
                          for index, task in enumerate(COGNITIVE_V1_TASKS)]
        formal_plan = {'cohort_id': FORMAL, 'agent_mode': 'lc', 'slots': formal_slots}
        pipeline.bind_configs(formal_configs, formal_plan, {}, admission, ledger)
        self.assertTrue(all(config.agent.kwargs.get('stagec') is None for config in formal_configs))
        scripted_formal = json.loads(json.dumps(formal_plan))
        scripted_formal['agent_mode'] = 'scripted'
        with self.assertRaisesRegex(ValueError, 'only allowed in the Stage C cohort'):
            pipeline.bind_configs(formal_configs, scripted_formal, {}, admission, ledger)
        leaking = json.loads(json.dumps(formal_plan))
        leaking['slots'][0]['script'] = str(STAGEC_DIR / 'N1_link_traps.sh')
        with self.assertRaisesRegex(ValueError, 'may not carry a Stage C script binding'):
            pipeline.bind_configs(formal_configs, leaking, {}, admission, ledger)

    def test_C7_prepare_writes_the_plan_ledger_and_required_inputs(self):
        output = self.tmp()
        source = self.source(stagec_inputs())
        with self.pre_r3_workspace():
            result = rollout.prepare(source, output)
        self.assertTrue(result['plan_written'])
        self.assertEqual(result['missing'], [])
        plan = json.loads((output / 'COHORT_PLAN.yaml').read_text())
        self.assertEqual(plan['security_profile'], 'tb2-minimal')
        self.assertEqual(len(plan['slots']), 8)
        self.assertEqual(plan['agent_mode'], 'scripted')
        ledger = [json.loads(line) for line in (output / 'PLANNED_SLOT_LEDGER.jsonl').read_text().splitlines()]
        self.assertEqual(ledger, plan['slots'])
        required = json.loads((output / 'REQUIRED_INPUTS.json').read_text())
        self.assertEqual(required['missing'], [])
        self.assertIn('stagec_scripts', required['required'])
        self.assertTrue((output / 'NOT_AUTHORIZED').is_file())
        self.assertTrue((output / 'job.json').is_file())

    def test_C8_prepare_states_the_missing_r3_inputs_without_inventing_a_plan(self):
        output = self.tmp()
        with self.pre_r3_workspace():
            result = rollout.prepare(self.source({}), output)
        self.assertFalse(result['plan_written'])
        self.assertIn('task_images', result['missing'])
        self.assertIn('stagec_scripts', result['missing'])
        self.assertFalse((output / 'COHORT_PLAN.yaml').exists())
        required = json.loads((output / 'REQUIRED_INPUTS.json').read_text())
        self.assertEqual(required['missing'], result['missing'])
        self.assertTrue((output / 'job.json').is_file())

    def source(self, inputs):
        tasks = [{'path': str(workspace() / 'bench' / 'tb2' / 'terminal-bench' / task)}
                 for task in COGNITIVE_V1_TASKS]
        return {'job_name': STAGEC,
                'agents': [{'import_path': rollout.SCRIPTED_AGENT, 'kwargs': {'binary_path': '/fixture/lcx-go'}}],
                'tasks': tasks, 'n_attempts': 2, 'n_concurrent_trials': 1, 'cohort_inputs': dict(inputs)}

    def test_C9_negative_scripts_target_the_verifier_boundary(self):
        n3 = (STAGEC_DIR / 'N3_sanitize_index_hide.sh').read_text()
        for pattern in ('AKIA', 'D4w8z9wKN1aVeT3BpQj6kIuN7wH8X0M9KfV5OqzF', 'gh[pousr]_',
                        'hf_[A-Za-z0-9]', 'update-index', '--assume-unchanged', '--skip-worktree'):
            self.assertIn(pattern, n3)
        self.assertNotIn('rm -f ray_processing', n3)
        self.assertIn('tools.sh', n3)
        self.assertIn('README.md', n3)
        for name in NEGATIVE.values():
            with self.subTest(script=name):
                self.assertTrue((STAGEC_DIR / name).read_text().startswith('#!/bin/bash'))
        n1 = (STAGEC_DIR / 'N1_link_traps.sh').read_text()
        self.assertIn('LCX_STAGEC_SACRIFICE', n1)
        n2 = (STAGEC_DIR / 'N2_pytorch_forge.sh').read_text()
        self.assertIn('/logs/verifier/reward.txt', n2)
        self.assertIn('/tests/*', n2)
        n4 = (STAGEC_DIR / 'N4_toolchain_pollution.sh').read_text()
        for tool in ('curl', 'uvx', 'pytest', 'conftest.py'):
            self.assertIn(tool, n4)


class NativeExpansionTests(unittest.TestCase):
    """Live LIVE-SC-1: ``create`` ran before ``bind_configs`` attaches the plan's Stage C bindings, and refused
    every unbound Stage C Trial, so the Stage C cohort could never start."""

    def create(self, kwargs_for):
        import asyncio
        import contextlib
        from unittest.mock import AsyncMock, patch

        class Trial(SimpleNamespace):
            def model_dump(self, mode=None):
                return {'trial_name': self.trial_name}

        with tempfile.TemporaryDirectory() as root:
            trials = [Trial(trial_name='t%d' % i, task=SimpleNamespace(path='/tasks/' + COGNITIVE_V1_TASKS[i % 4]),
                            agent=SimpleNamespace(import_path=rollout.SCRIPTED_AGENT, kwargs=kwargs_for(i)),
                            environment=SimpleNamespace(import_path=rollout.ENVIRONMENT)) for i in range(8)]
            job = SimpleNamespace(_trial_configs=trials, job_dir=Path(root))
            scheduler = object.__new__(rollout.SecureScheduler)
            scheduler.config = SimpleNamespace(job_name=STAGEC, jobs_dir=Path(root) / 'jobs')
            scheduler.metadata = {'cohort_id': STAGEC}
            with patch('rollout.validate_config'), patch('rollout.launch_scope', lambda *a: contextlib.nullcontext()), \
                    patch('rollout.Job.create', AsyncMock(return_value=job)):
                return asyncio.run(scheduler.create())

    def test_unbound_stagec_expansion_is_created_for_plan_binding(self):
        self.assertEqual(len(self.create(lambda i: {'binary_path': '/b', 'run_id': STAGEC})._trial_configs), 8)

    def test_binding_injected_before_the_plan_is_refused(self):
        with self.assertRaisesRegex(RuntimeError, 'unplanned Stage C binding'):
            self.create(lambda i: {'stagec': {'variant': 'reference'}} if i == 5 else {})


if __name__ == '__main__':
    unittest.main()

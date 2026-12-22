"""Offline tests for Core 2.0 W13 (13-task tb2-minimal) cohort, monorepo paths, LCX_COGNITION=0, and effort=max."""
import asyncio
import hashlib
import json
import subprocess
import tempfile
import unittest
from contextlib import ExitStack
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

import activate
import pipeline
import rollout
import verifier_integrity as dig
from bench005_agent import LcxBench005
from benchmark_agent import LcxBenchmark, MODEL
from pipeline import (
    COGNITIVE_CORE_V1_TB2_MINIMAL_FORMAL_COHORT,
    COGNITIVE_V1_TASKS,
    CORE_2_0_TB2_W13_COHORT,
    W13_TASKS,
    cognition_env_for_cohort,
    concurrency_for_cohort,
    expected_slot_ids,
    generate_minimal_plan,
    required_inputs_document,
    tasks_for_cohort,
    workspace_root,
)
from secure_docker import HF_ENDPOINT, SecureDocker
import test_minimal_transition as tmt

HERE = Path(__file__).resolve().parent
HARNESS_ROOT = HERE.parents[2]
W13_FILE = HERE.parent / 'tb2-widened13.txt'

W13_PER_COHORT_INPUTS = (
    'CORE_BINDING.json',
    'COHORT_PLAN.yaml',
    'PLANNED_SLOT_LEDGER.jsonl',
    'DEPENDENCY_MANIFEST.json',
    'MNIST_SOURCE.json',
    'agent-apt-prefetch/result.json',
    'verifier-apt-prefetch/result.json',
    'hf-model-mirror/HF_MIRROR_MANIFEST.json',
    'pypi-policy/AGENT_PACKAGE_NETWORK_POLICY.json',
    'pypi-policy/ca/ca.crt',
    'python-runtime/RUNTIME_MANIFEST.json',
    'ENVIRONMENT_ASSET_BINDING.json',
)
SHARED_INPUTS = (
    'tb2-adapter-rollout-20261105/dependency-artifacts/manifest-v3.json',
    'tb2-adapter-rollout-20261105/apt-merged/result.json',
    'tb2-formal-baseline-20261105/DEPENDENCY_LOCKS.json',
)


def harness_head():
    return subprocess.run(
        ['git', 'rev-parse', 'HEAD'], cwd=HARNESS_ROOT, check=True, capture_output=True, text=True
    ).stdout.strip()


class MonorepoWorkspaceRootTests(unittest.TestCase):
    def test_workspace_root_works_for_worktree_and_monorepo_layouts(self):
        with tempfile.TemporaryDirectory() as root:
            outer = Path(root).resolve()
            (outer / 'LumenCortex' / 'benchmarks' / 'tb2' / 'sandbox').mkdir(parents=True)
            (outer / 'wt' / 'tb2-w13-prep' / 'benchmarks' / 'tb2' / 'sandbox').mkdir(parents=True)
            (outer / 'bench').mkdir()

            main_anchor = outer / 'LumenCortex' / 'benchmarks' / 'tb2' / 'sandbox' / 'pipeline.py'
            wt_anchor = outer / 'wt' / 'tb2-w13-prep' / 'benchmarks' / 'tb2' / 'sandbox' / 'pipeline.py'
            self.assertEqual(workspace_root(main_anchor), outer)
            self.assertEqual(workspace_root(wt_anchor), outer)
            self.assertEqual(workspace_root(outer / 'LumenCortex'), outer)
            self.assertEqual(workspace_root(outer / 'wt' / 'tb2-w13-prep'), outer)

    def test_workspace_root_handles_isolated_temp_wt_and_monorepo_without_sibling(self):
        with tempfile.TemporaryDirectory() as root:
            outer = Path(root).resolve()
            wt_core = outer / 'wt' / 'core'
            wt_core.mkdir(parents=True)
            self.assertEqual(workspace_root(wt_core), outer)

        with tempfile.TemporaryDirectory() as root:
            outer = Path(root).resolve()
            repo = outer / 'LumenCortex'
            (repo / 'benchmarks' / 'tb2' / 'sandbox').mkdir(parents=True)
            (outer / 'bench').mkdir()
            self.assertEqual(workspace_root(repo / 'benchmarks' / 'tb2' / 'sandbox'), outer)

    def test_activate_default_workspace_matches_workspace_root(self):
        self.assertEqual(workspace_root(activate.HERE), workspace_root())


class W13CohortRegistrationTests(unittest.TestCase):
    def test_w13_tasks_match_widened13_manifest_exactly(self):
        manifest_tasks = tuple(
            line.strip() for line in W13_FILE.read_text(encoding='utf-8').splitlines() if line.strip()
        )
        self.assertEqual(len(W13_TASKS), 13)
        self.assertEqual(W13_TASKS, manifest_tasks)
        self.assertEqual(tasks_for_cohort(CORE_2_0_TB2_W13_COHORT), W13_TASKS)
        self.assertEqual(tasks_for_cohort(COGNITIVE_CORE_V1_TB2_MINIMAL_FORMAL_COHORT), COGNITIVE_V1_TASKS)
        self.assertNotIn(CORE_2_0_TB2_W13_COHORT, pipeline.SUBSET_COHORTS)
        self.assertEqual(pipeline.ENV_FIXED_COHORTS[CORE_2_0_TB2_W13_COHORT], 1)
        self.assertEqual(pipeline.security_profile_for_cohort(CORE_2_0_TB2_W13_COHORT), 'tb2-minimal')
        self.assertEqual(pipeline.CORE_2_0_TB2_W13_CORE, '48a681ec816f8f8b895b2364db32977d157cc034')
        self.assertEqual(
            pipeline.CORE_2_0_TB2_W13_BINARY_SHA256,
            'f0bb4747ef8df40036e4ea99ca7c2643538633923bb23c04128811915c5cbcbe',
        )
        self.assertEqual(concurrency_for_cohort(CORE_2_0_TB2_W13_COHORT), 2)

    def test_w13_required_inputs_include_hf_mirror_manifest(self):
        doc = required_inputs_document(CORE_2_0_TB2_W13_COHORT, workspace='/tmp/fake-ws')
        self.assertTrue(any(p.endswith('/hf-model-mirror/HF_MIRROR_MANIFEST.json')
                            for p in doc['evidence_files_r3_must_write']))
        r5_doc = required_inputs_document(COGNITIVE_CORE_V1_TB2_MINIMAL_FORMAL_COHORT, workspace='/tmp/fake-ws')
        self.assertFalse(any(p.endswith('/hf-model-mirror/HF_MIRROR_MANIFEST.json')
                             for p in r5_doc['evidence_files_r3_must_write']))

    def test_w13_generate_minimal_plan_refuses_unbound_binary_and_expands_13_slots_when_bound(self):
        images = {task: f'sha256:{index:064x}' for index, task in enumerate(W13_TASKS, 1)}
        core_sha = pipeline.COHORT_RUNTIME_CORES[CORE_2_0_TB2_W13_COHORT]
        fake_binary_sha = 'a' * 64
        inputs = {
            'core_commit': core_sha,
            'binary_sha256': fake_binary_sha,
            'binary_path': '/fixture/lcx-go',
            'adapter_commit': 'f' * 40,
            'task_images': images,
        }
        with patch.dict(pipeline.MINIMAL_COHORT_BINARIES, {CORE_2_0_TB2_W13_COHORT: None}):
            with self.assertRaisesRegex(ValueError, 'frozen Core binary'):
                generate_minimal_plan(CORE_2_0_TB2_W13_COHORT, inputs)

        with patch.dict(pipeline.MINIMAL_COHORT_BINARIES, {CORE_2_0_TB2_W13_COHORT: fake_binary_sha}):
            plan, slots = generate_minimal_plan(CORE_2_0_TB2_W13_COHORT, inputs)
        self.assertEqual(plan['cohort_id'], CORE_2_0_TB2_W13_COHORT)
        self.assertEqual(plan['security_profile'], 'tb2-minimal')
        self.assertEqual(plan['agent_mode'], 'lc')
        self.assertEqual(plan['tasks'], list(W13_TASKS))
        self.assertEqual(plan['number_of_tasks'], 13)
        self.assertEqual(plan['attempts_per_task'], 1)
        self.assertEqual(plan['original_slot_denominator'], 13)
        self.assertEqual(plan['automatic_trial_retries'], 0)
        self.assertEqual(plan['automatic_replacements'], 0)
        self.assertEqual(plan['n_concurrent_trials'], concurrency_for_cohort(CORE_2_0_TB2_W13_COHORT))
        self.assertEqual(plan['max_inflight'], concurrency_for_cohort(CORE_2_0_TB2_W13_COHORT))
        self.assertEqual([s['slot_id'] for s in slots], expected_slot_ids(CORE_2_0_TB2_W13_COHORT))
        self.assertEqual([s['task_id'] for s in slots], list(W13_TASKS))
        self.assertTrue(all(s['security_profile'] == 'tb2-minimal' for s in slots))

    def test_w13_scheduler_binds_12_cohort_inputs_and_expands_13_ordered_trials(self):
        real_ws = workspace_root()
        entry = HERE / 'entry.py'
        conc = concurrency_for_cohort(CORE_2_0_TB2_W13_COHORT)
        core_sha = pipeline.COHORT_RUNTIME_CORES[CORE_2_0_TB2_W13_COHORT]
        with tempfile.TemporaryDirectory() as root:
            ws = Path(root).resolve() / 'ws'
            cohort_dir = ws / 'bench/evidence' / CORE_2_0_TB2_W13_COHORT
            for sub in ('agent-apt-prefetch', 'verifier-apt-prefetch', 'hf-model-mirror',
                        'pypi-policy/ca', 'python-runtime', 'build'):
                (cohort_dir / sub).mkdir(parents=True, exist_ok=True)
            for rel in SHARED_INPUTS:
                p = ws / 'bench/evidence' / rel
                p.parent.mkdir(parents=True, exist_ok=True)
                p.write_text('{"shared": "fixture"}')
            for rel in W13_PER_COHORT_INPUTS:
                if rel != 'ENVIRONMENT_ASSET_BINDING.json':
                    (cohort_dir / rel).write_text('fixture-' + rel)
            extra_asset = cohort_dir / 'agent-apt-prefetch' / 'sample.deb'
            extra_asset.write_bytes(b'sample-deb-payload')
            extra_asset_sha = hashlib.sha256(extra_asset.read_bytes()).hexdigest()
            (cohort_dir / 'ENVIRONMENT_ASSET_BINDING.json').write_text(json.dumps({
                'cohort_id': CORE_2_0_TB2_W13_COHORT,
                'files': {str(extra_asset): extra_asset_sha},
            }, indent=2))
            binary = cohort_dir / 'build/lcx-go-core2'
            binary.write_bytes(b'core-2.0-fixture-binary')
            digest = hashlib.sha256(binary.read_bytes()).hexdigest()
            images = {t: f'sha256:{i:064x}' for i, t in enumerate(W13_TASKS, 1)}
            with patch.dict(pipeline.MINIMAL_COHORT_BINARIES, {CORE_2_0_TB2_W13_COHORT: digest}):
                plan, slots = generate_minimal_plan(CORE_2_0_TB2_W13_COHORT, {
                    'core_commit': core_sha,
                    'binary_sha256': digest,
                    'binary_path': str(binary),
                    'adapter_commit': harness_head(),
                    'task_images': images,
                })
                (cohort_dir / 'COHORT_PLAN.yaml').write_text(json.dumps(plan, indent=2))
                (cohort_dir / 'PLANNED_SLOT_LEDGER.jsonl').write_text(
                    ''.join(json.dumps(s) + '\n' for s in slots)
                )
                (cohort_dir / 'CORE_BINDING.json').write_text(json.dumps({
                    'cohort_id': CORE_2_0_TB2_W13_COHORT,
                    'core_commit': core_sha,
                    'binary_path': str(binary),
                    'binary_sha256': digest,
                }, indent=2))
                source = {
                    'job_name': CORE_2_0_TB2_W13_COHORT,
                    'jobs_dir': str(ws / 'jobs'),
                    'n_attempts': 1,
                    'n_concurrent_trials': conc,
                    'quiet': True,
                    'retry': {'max_retries': 0},
                    'agents': [{'import_path': 'benchmark_agent:LcxBenchmark',
                                'kwargs': {'binary_path': str(binary),
                                           'proxy_url': 'http://host.docker.internal:18180/v1',
                                           'run_id': CORE_2_0_TB2_W13_COHORT}}],
                    'tasks': [{'path': str(real_ws / 'bench/tb2/terminal-bench' / t)} for t in W13_TASKS],
                }

                real_run = subprocess.run

                def fake_run(cmd, *args, **kwargs):
                    if cmd[:3] == ['docker', 'image', 'inspect']:
                        img = cmd[3]
                        task_name = img.split('/')[-1].split(':')[0]
                        return SimpleNamespace(
                            stdout=json.dumps([{
                                'Id': images[task_name],
                                'RepoDigests': [],
                                'Architecture': 'amd64',
                            }]),
                            stderr='',
                            returncode=0,
                        )
                    return real_run(cmd, *args, **kwargs)

                with patch('sys.argv', [str(entry)]), patch('rollout.subprocess.run', side_effect=fake_run):
                    scheduler = rollout.SecureScheduler(source, workspace=ws)
                expected_inputs = (
                    {str(cohort_dir / rel) for rel in W13_PER_COHORT_INPUTS}
                    | {str(ws / 'bench/evidence' / rel) for rel in SHARED_INPUTS}
                    | {str(extra_asset)}
                )
                self.assertEqual(set(scheduler.metadata['environment_inputs']), expected_inputs)
                self.assertEqual(scheduler.metadata['environment_inputs'][str(extra_asset)], extra_asset_sha)
                self.assertEqual(scheduler.metadata['cohort_id'], CORE_2_0_TB2_W13_COHORT)
                self.assertEqual(scheduler.metadata['runtime_core'], core_sha)
                job = asyncio.run(scheduler.create())
                self.assertEqual(len(job._trial_configs), 13)
                self.assertEqual([Path(t.task.path).name for t in job._trial_configs], list(W13_TASKS))
                self.assertEqual(job.config.n_concurrent_trials, conc)
                self.assertEqual(job.config.n_attempts, 1)

                # P1-2: Tampered asset referenced in ENVIRONMENT_ASSET_BINDING.json fails closed.
                extra_asset.write_bytes(b'tampered-deb-payload')
                with patch('sys.argv', [str(entry)]), patch('rollout.subprocess.run', side_effect=fake_run):
                    with self.assertRaisesRegex(ValueError, 'environment asset SHA-256 mismatch'):
                        rollout.SecureScheduler(source, workspace=ws)
                extra_asset.write_bytes(b'sample-deb-payload')

                # P2-1: Local image drift from plan['task_images'] fails closed.
                drifted = dict(images)
                drifted['fix-git'] = 'sha256:' + 'f' * 64
                def fake_run_drifted(cmd, *args, **kwargs):
                    if cmd[:3] == ['docker', 'image', 'inspect']:
                        task_name = cmd[3].split('/')[-1].split(':')[0]
                        return SimpleNamespace(
                            stdout=json.dumps([{'Id': drifted[task_name], 'RepoDigests': [], 'Architecture': 'amd64'}]),
                            stderr='', returncode=0,
                        )
                    return real_run(cmd, *args, **kwargs)
                with patch('sys.argv', [str(entry)]), patch('rollout.subprocess.run', side_effect=fake_run_drifted):
                    with self.assertRaisesRegex(ValueError, 'task_images differ'):
                        rollout.SecureScheduler(source, workspace=ws)

                # P1-3: Slot adapter_commit mismatch vs HEAD fails closed.
                stale_plan = json.loads((cohort_dir / 'COHORT_PLAN.yaml').read_text())
                for s in stale_plan['slots']:
                    s['adapter_commit'] = '0' * 40
                (cohort_dir / 'COHORT_PLAN.yaml').write_text(json.dumps(stale_plan, indent=2))
                (cohort_dir / 'PLANNED_SLOT_LEDGER.jsonl').write_text(
                    ''.join(json.dumps(s) + '\n' for s in stale_plan['slots'])
                )
                with patch('sys.argv', [str(entry)]), patch('rollout.subprocess.run', side_effect=fake_run):
                    with self.assertRaisesRegex(ValueError, 'Slot Harness commit mismatch'):
                        rollout.SecureScheduler(source, workspace=ws)

    def test_certify_trial_for_task_marks_non_dig_w13_tasks_not_applicable(self):
        with tempfile.TemporaryDirectory() as root:
            trial_dir = Path(root) / 'hf-trial'
            trial_dir.mkdir()
            non_dig_data = {
                'trial_name': 'hf-trial',
                'config': {'task': {'path': '/bench/tb2/terminal-bench/hf-model-inference'}},
                'verifier_result': {'rewards': {'reward': 1.0}},
            }
            in_scope, cert = pipeline.certify_trial_for_task(trial_dir, non_dig_data, dig.admission_binding())
            self.assertFalse(in_scope)
            self.assertEqual(cert['outcome'], 'NOT_APPLICABLE')
            self.assertEqual(cert['reason'], 'TASK_OUTSIDE_DIG_SCOPE')
            self.assertEqual(cert['raw_reward'], 1.0)

            dig_data = {
                'trial_name': 'cgw-trial',
                'config': {'task': {'path': '/bench/tb2/terminal-bench/configure-git-webserver'}},
                'verifier_result': {'rewards': {'reward': 1.0}},
            }
            in_scope_dig, cert_dig = pipeline.certify_trial_for_task(trial_dir, dig_data, dig.admission_binding())
            self.assertTrue(in_scope_dig)
            self.assertEqual(cert_dig['outcome'], 'INTEGRITY_UNKNOWN')
            self.assertEqual(cert_dig['reason'], 'NO_DIG_RECORD')


class SecureDockerW13MinimalTransitionTests(unittest.TestCase):
    def test_dig_applies_only_to_four_tasks_and_minimal_transition_runs_for_non_dig_w13_tasks(self):
        self.assertEqual(set(dig.TASKS), set(COGNITIVE_V1_TASKS))
        non_dig_tasks = [t for t in W13_TASKS if t not in dig.TASKS]
        self.assertEqual(len(non_dig_tasks), 9)

        with tempfile.TemporaryDirectory() as root:
            trial_dir = Path(root).resolve() / 'trial-hf'
            assets = Path(root).resolve() / 'assets'
            (assets / 'hf-model-mirror').mkdir(parents=True)
            (assets / 'hf-model-mirror' / 'HF_MIRROR_MANIFEST.json').write_text('{}')

            env = object.__new__(SecureDocker)
            env._pipeline = {'dependency_root': str(assets), 'environment_assets': str(assets)}
            env._cohort_id = CORE_2_0_TB2_W13_COHORT
            env._security_profile = 'tb2-minimal'
            env._minimal = True
            env._dig = None
            env._task_name = 'hf-model-inference'
            env._task_id = lambda: 'hf-model-inference'
            env.model_port = 18180
            env.artifact_port = 18281
            env._keepalive = Path('/lc-trusted-keepalive')
            env._package_port = None
            env._package_ca = None
            env._boundary_path = Path(root).resolve() / 'boundary.json'
            env._snapshot_image = None
            env._verification_started = False
            env._agent_execution_stopped = None
            env._agent_stop_binding = None
            env._verifier_environment = {}
            env._agent_environment = {'HF_ENDPOINT': HF_ENDPOINT}
            env._agent_gateway = tmt.GATEWAY
            env._services = []
            env._launch_scope = {
                'kind': 'scheduler',
                'metadata': {
                    'cohort_id': CORE_2_0_TB2_W13_COHORT,
                    'task_images': [{
                        'configured_image': 'alexgshaw/hf-model-inference:20251031',
                        'image_id': tmt.IMAGE,
                    }],
                },
            }
            env.task_env_config = SimpleNamespace(docker_image='alexgshaw/hf-model-inference:20251031')
            trial_dir.mkdir(parents=True, exist_ok=True)
            private = dig.PrivateDir(trial_dir / dig.PRIVATE_DIRNAME)
            env._evidence = private.subdir('sandbox')
            env._write_boundary()
            before_doc = json.loads(env._boundary_path.read_text())
            self.assertEqual(before_doc['services']['main']['environment']['HF_ENDPOINT'], HF_ENDPOINT)

            steps = []

            async def fake_inventory(lifecycle, *, strict=False):
                steps.append(('inventory', strict))
                lifecycle['agent_end_listeners'] = []
                env._services = []

            async def fake_stop(service):
                steps.append(('stop', service))

            async def fake_main_id(*, stopped=False):
                return tmt.AGENT if stopped else tmt.VERIFIER

            async def fake_inspect(cid):
                return {
                    'id': cid,
                    'state': {'Running': False if cid == tmt.AGENT else True, 'Pid': 0 if cid == tmt.AGENT else 1},
                    'resources': {'nano_cpus': 2000000000, 'memory': 2147483648, 'oom_killed': False},
                }

            async def fake_commit(cid):
                steps.append(('commit', cid))
                return tmt.SNAPSHOT

            async def fake_policy():
                steps.append(('policy',))
                return tmt.verifier_policy_document()

            async def fake_compose(args, **kwargs):
                steps.append(('compose', tuple(args)))
                return SimpleNamespace(stdout='', stderr='', return_code=0)

            async def fake_preinstall(*, capture_v0=True):
                steps.append(('preinstall', capture_v0))

            async def fake_probe(phase='verifier'):
                steps.append(('probe', phase))
                return {'passed': True, 'enable_ipv6': False, 'attempts': []}

            with ExitStack() as stack:
                stack.enter_context(patch.object(env, '_inventory_verifier_listeners', side_effect=fake_inventory))
                stack.enter_context(patch.object(env, 'stop_service', side_effect=fake_stop))
                stack.enter_context(patch.object(env, '_main_id', side_effect=fake_main_id))
                stack.enter_context(patch.object(env, '_inspect_state', side_effect=fake_inspect))
                stack.enter_context(patch.object(env, '_commit_snapshot', side_effect=fake_commit))
                stack.enter_context(patch.object(env, '_install_minimal_policy', side_effect=fake_policy))
                stack.enter_context(patch.object(env, '_run_docker_compose_command', side_effect=fake_compose))
                stack.enter_context(patch.object(env, '_prepare_verifier_dependencies', side_effect=fake_preinstall))
                stack.enter_context(patch.object(env, '_negative_probe', side_effect=fake_probe))
                asyncio.run(env._begin_verification())

            self.assertTrue(env._verification_started)
            self.assertIsNone(env._dig)
            self.assertEqual(
                [s[0] for s in steps],
                ['inventory', 'stop', 'commit', 'policy', 'compose', 'preinstall', 'probe'],
            )
            self.assertEqual(steps[0], ('inventory', True))
            self.assertEqual(steps[5], ('preinstall', False))
            # Verifier snapshot must reset HF_ENDPOINT back to public default so verifier never sees adapter mirror.
            after_doc = json.loads(env._boundary_path.read_text())
            self.assertEqual(after_doc['services']['main']['environment']['HF_ENDPOINT'], 'https://huggingface.co')


class Core20RuntimeAlignmentTests(unittest.TestCase):
    def test_cognition_pin_is_zero_for_w13_and_one_for_historical_r5(self):
        self.assertEqual(cognition_env_for_cohort(CORE_2_0_TB2_W13_COHORT), '0')
        self.assertEqual(cognition_env_for_cohort('native-strict-synthetic'), '0')
        self.assertEqual(cognition_env_for_cohort(COGNITIVE_CORE_V1_TB2_MINIMAL_FORMAL_COHORT), '1')
        self.assertEqual(cognition_env_for_cohort(None), '1')

    def test_w13_agent_exec_pins_cognition_zero_and_records_status_gracefully(self):
        class FakeEnv:
            package_exec_env = {}
            artifact_port = 18281
            _launch_scope = {'kind': 'scheduler', 'metadata': {'cohort_id': CORE_2_0_TB2_W13_COHORT}}

            def __init__(self, status_rc=0, status_out='{"enabled":false}'):
                self.status_rc = status_rc
                self.status_out = status_out
                self.calls = []

            async def exec(self, command, env=None, **kwargs):
                self.calls.append({'command': command, 'env': dict(env or {})})
                if command == 'pwd':
                    return SimpleNamespace(stdout='/app\n', stderr='', return_code=0)
                if command.endswith('lcx-go cognition status'):
                    return SimpleNamespace(stdout=self.status_out, stderr='', return_code=self.status_rc)
                return SimpleNamespace(stdout='', stderr='', return_code=0)

        for rc, out in ((0, '{"enabled":false}'), (1, '')):
            with self.subTest(rc=rc):
                agent = object.__new__(LcxBenchmark)
                agent.run_id = CORE_2_0_TB2_W13_COHORT
                env = FakeEnv(status_rc=rc, status_out=out)
                ctx = SimpleNamespace(metadata={'arm': 'LC-BENCHMARK'})

                async def base_run(self, instruction, wrapped, context):
                    await wrapped.exec(command='lcx-go agent', env={'LCX_POLICY': 'full', 'LCX_COGNITION': '1'})

                with patch.object(LcxBench005, 'run', new=base_run):
                    asyncio.run(agent.run('task', env, ctx))

                agent_calls = [c for c in env.calls if c['command'].endswith('lcx-go agent')]
                self.assertEqual(len(agent_calls), 1)
                self.assertEqual(agent_calls[0]['env']['LCX_COGNITION'], '0')
                status_calls = [c for c in env.calls if c['command'].endswith('cognition status')]
                self.assertEqual(len(status_calls), 1)
                self.assertEqual(status_calls[0]['env']['LCX_COGNITION'], '0')
                self.assertEqual(ctx.metadata['cognition']['enabled'], False)
                self.assertEqual(ctx.metadata['cognition']['cognition_enabled'], False)
                self.assertEqual(ctx.metadata['cognition']['configured'], '0')

    def test_config_emits_explicit_max_effort_and_combo_model_id(self):
        agent = object.__new__(LcxBenchmark)
        agent.proxy_url = 'http://host.docker.internal:18180/v1'
        agent.logs_dir = Path('/tmp/trial-w13/agent')
        agent.run_id = CORE_2_0_TB2_W13_COHORT
        cfg = agent._config('/app')
        self.assertEqual(MODEL, 'combo/deepseek-v4.1-flash')
        self.assertEqual(cfg['model'], 'local/deepseek-v4.1-flash')
        self.assertEqual(cfg['effort'], {'default': 'max'})
        model_cfg = cfg['providers']['local']['models']['deepseek-v4.1-flash']
        self.assertEqual(model_cfg['modelID'], 'combo/deepseek-v4.1-flash')
        self.assertNotIn('output', model_cfg['limit'])
        self.assertEqual(model_cfg['reasoning']['format'], 'reasoning-effort')
        self.assertIn('max', model_cfg['reasoning']['efforts'])


if __name__ == '__main__':
    unittest.main()

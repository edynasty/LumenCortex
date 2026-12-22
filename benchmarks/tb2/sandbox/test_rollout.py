"""Deterministic fail-closed launch and trusted-delivery contract regressions."""
import asyncio
import hashlib
import json
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest.mock import AsyncMock, patch

from admission import launch_scope,require_scope
from configure import configure
from pipeline import (COGNITIVE_CORE_V1, COGNITIVE_V1_FORMAL_COHORT, COGNITIVE_V1_SOL_COHORT,
                      COGNITIVE_V1_SOL_CORE, COGNITIVE_V1_TASKS, LEGACY_DEFAULT_COHORT, LEGACY_RUNTIME_CORE,
                      workspace_root)
from secure_docker import SecureDocker
from rollout import SecureScheduler, provenance, sha_json
from transport import receive


class RoutingTests(unittest.TestCase):
    def test_direct_construction_refused(self):
        with self.assertRaisesRegex(RuntimeError,'requires admitted'):
            SecureDocker()

    def test_scope_restored_after_nested_failure(self):
        with launch_scope('scheduler',{'a':1}):
            with self.assertRaises(ValueError):
                with launch_scope('environment-acceptance',{}):raise ValueError('abort')
            self.assertEqual(require_scope()['metadata'],{'a':1})
        with self.assertRaises(RuntimeError):require_scope()

    def test_historical_agent_and_network_overrides_refused(self):
        for source in ({'agents':[{'import_path':'lcx_agent:LcxA'}]}, {'environment':{'import_path':'harbor.environments.docker.docker:DockerEnvironment'}},{'environment':{'kwargs':{'network_mode':'host'}}}):
            with self.subTest(source=source),self.assertRaises(ValueError):configure(source)

    def test_verifier_cannot_skip_stopped_agent_publication(self):
        with self.assertRaisesRegex(ValueError,'custom verifier'):
            configure({'agents':[{'import_path':'benchmark_agent:LcxBenchmark'}],
                'verifier':{'import_path':'harbor.verifier.verifier:Verifier','kwargs':{'skip_tests_upload':True}}})

    def test_formal_execution_requires_exact_owner_scope(self):
        scheduler=object.__new__(SecureScheduler)
        from harbor.models.job.config import JobConfig
        scheduler.config=JobConfig();scheduler.metadata={}
        with self.assertRaises(PermissionError):asyncio.run(scheduler.run_authorized({}))

    def test_workspace_activation_preserves_prior_future_adapter(self):
        from activate import activate
        with tempfile.TemporaryDirectory() as root:
            workspace=Path(root)/'workspace'
            old=workspace/'bench/adapters/benchmark_agent.py'
            old.parent.mkdir(parents=True)
            old.write_bytes(b'previous future adapter')
            historical=old.with_name('bench002_agent.py')
            historical.write_bytes(b'historical runner must not change')
            receipt=Path(root)/'activation'
            rows=activate(workspace,receipt)
            self.assertEqual(old.resolve(),Path(__file__).resolve().parents[1]/'adapters/benchmark_agent.py')
            self.assertEqual(Path(rows[1]['prior']['backup']).read_bytes(),b'previous future adapter')
            self.assertEqual(historical.read_bytes(),b'historical runner must not change')
            self.assertTrue((workspace/'bench/run_tb2.py').is_symlink())

    def test_cohort_provenance_refuses_nondefault_entry(self):
        from rollout import provenance
        with patch('sys.argv',['historical-runner.py']):
            with self.assertRaisesRegex(RuntimeError,'activated default entry'):
                provenance('/not-opened')

    def test_provenance_binds_cognitive_v1_core_and_preserves_legacy(self):
        entry = Path(__file__).resolve().parent / 'entry.py'
        with tempfile.TemporaryDirectory() as root, patch('sys.argv', [str(entry)]):
            binary = Path(root) / 'lcx-go'
            binary.write_bytes(b'test-binary')
            self.assertEqual(provenance(binary)['runtime_core'], LEGACY_RUNTIME_CORE)
            meta = provenance(binary, cohort_id=COGNITIVE_V1_FORMAL_COHORT)
            self.assertEqual(meta['runtime_core'], COGNITIVE_CORE_V1)
            self.assertEqual(meta['binary_sha256'], hashlib.sha256(b'test-binary').hexdigest())

    def test_cognitive_v1_harbor_job_expands_exact_four_trials_conc_four(self):
        real_ws = workspace_root()
        entry = Path(__file__).resolve().parent / 'entry.py'
        with tempfile.TemporaryDirectory() as root, patch('sys.argv', [str(entry)]):
            ws = Path(root) / 'ws'
            cohort_dir = ws / 'bench/evidence' / COGNITIVE_V1_FORMAL_COHORT
            (cohort_dir / 'agent-apt-prefetch').mkdir(parents=True)
            (cohort_dir / 'verifier-apt-prefetch').mkdir(parents=True)
            (cohort_dir / 'pypi-policy/ca').mkdir(parents=True)
            (cohort_dir / 'python-runtime').mkdir(parents=True)
            for rel in (
                'tb2-adapter-rollout-20261105/dependency-artifacts/manifest-v3.json',
                'tb2-adapter-rollout-20261105/apt-merged/result.json',
                'tb2-formal-baseline-20261105/DEPENDENCY_LOCKS.json',
            ):
                p = ws / 'bench/evidence' / rel
                p.parent.mkdir(parents=True, exist_ok=True)
                p.write_text('{}')
            for rel in (
                'DEPENDENCY_MANIFEST.json', 'MNIST_SOURCE.json',
                'agent-apt-prefetch/result.json', 'verifier-apt-prefetch/result.json',
                'pypi-policy/AGENT_PACKAGE_NETWORK_POLICY.json', 'pypi-policy/ca/ca.crt',
                'python-runtime/RUNTIME_MANIFEST.json',
            ):
                (cohort_dir / rel).write_text('fixture')
            binary = ws / 'lcx-go-c73d173'
            binary.write_bytes(b'c73d173-fixture-binary')
            digest = hashlib.sha256(b'c73d173-fixture-binary').hexdigest()
            slots = [{'slot_id': f'{COGNITIVE_V1_FORMAL_COHORT}/{t}/a01', 'task_id': t,
                      'attempt_index': 1, 'ordinal': i + 1, 'core_sha': COGNITIVE_CORE_V1,
                      'binary_sha256': digest} for i, t in enumerate(COGNITIVE_V1_TASKS)]
            (cohort_dir / 'COHORT_PLAN.yaml').write_text(json.dumps({
                'cohort_id': COGNITIVE_V1_FORMAL_COHORT, 'tasks': list(COGNITIVE_V1_TASKS),
                'attempts_per_task': 1, 'n_concurrent_trials': 4, 'max_inflight': 4, 'slots': slots,
            }))
            (cohort_dir / 'PLANNED_SLOT_LEDGER.jsonl').write_text(''.join(json.dumps(s) + '\n' for s in slots))
            (cohort_dir / 'CORE_BINDING.json').write_text(json.dumps({
                'cohort_id': COGNITIVE_V1_FORMAL_COHORT, 'core_commit': COGNITIVE_CORE_V1,
                'binary_path': str(binary), 'binary_sha256': digest,
            }))
            source = {
                'job_name': COGNITIVE_V1_FORMAL_COHORT,
                'jobs_dir': str(ws / 'jobs'),
                'n_attempts': 1,
                'n_concurrent_trials': 4,
                'quiet': True,
                'retry': {'max_retries': 0},
                'agents': [{'import_path': 'benchmark_agent:LcxBenchmark',
                            'kwargs': {'binary_path': str(binary),
                                       'proxy_url': 'http://host.docker.internal:18180/v1',
                                       'run_id': COGNITIVE_V1_FORMAL_COHORT}}],
                'tasks': [{'path': str(real_ws / 'bench/tb2/terminal-bench' / t)} for t in COGNITIVE_V1_TASKS],
            }
            scheduler = SecureScheduler(source, workspace=ws)
            self.assertEqual(scheduler.metadata['runtime_core'], COGNITIVE_CORE_V1)
            self.assertEqual(scheduler.metadata['binary_sha256'], digest)
            job = asyncio.run(scheduler.create())
            self.assertEqual(len(job._trial_configs), 4)
            self.assertEqual([Path(t.task.path).name for t in job._trial_configs], list(COGNITIVE_V1_TASKS))
            self.assertEqual(len({t.trial_name for t in job._trial_configs}), 4)
            self.assertEqual(job.config.n_concurrent_trials, 4)
            self.assertEqual(job.config.n_attempts, 1)
            with self.assertRaisesRegex(PermissionError, 'exact Core commit and binary SHA-256'):
                asyncio.run(scheduler.run_authorized({
                    'kind': 'formal-tb2-cohort', 'owner_decision': 'test',
                    'job_config_sha256': sha_json(scheduler.config.model_dump(mode='json')),
                    'entry_provenance_sha256': sha_json(scheduler.metadata),
                }, workspace=ws))




class DeliveryTests(unittest.IsolatedAsyncioTestCase):
    async def test_receipt_filename_cannot_overwrite_verified_payload(self):
        class Environment:
            async def download_file(self,source,target):raise AssertionError('reserved name must reject before transfer')
        for name in ('receipt.json','RECEIPT.JSON'):
            with tempfile.TemporaryDirectory() as root:
                with self.assertRaisesRegex(ValueError,'reserved'):
                    await receive(Environment(),[{'path':'/app/output','name':name,'sha256':'0'*64}],Path(root)/'received')

    async def test_hash_mismatch_never_publishes_delivery(self):
        class Environment:
            async def download_file(self,source,target):Path(target).write_bytes(b'actual contents')
        with tempfile.TemporaryDirectory() as root:
            output=Path(root)/'received'
            result=await receive(Environment(),[{'path':'/app/output','name':'artifact','sha256':hashlib.sha256(b'wrong contents').hexdigest()}],output)
            self.assertEqual(result['status'],'verification_unavailable')
            self.assertFalse((output/'artifact').exists())

    async def test_missing_file_is_unavailable(self):
        class Environment:
            async def download_file(self,source,target):raise FileNotFoundError(source)
        with tempfile.TemporaryDirectory() as root:
            result=await receive(Environment(),[{'path':'/app/output','name':'artifact','sha256':'0'*64}],Path(root)/'received')
            self.assertEqual(result['status'],'verification_unavailable')
            self.assertEqual(result['files'][0]['status'],'unavailable')


HARNESS_ROOT = Path(__file__).resolve().parents[3]
REAL_WORKSPACE = workspace_root()
C73D173_BINARY_SHA256 = '573c0c3fb4ac8ea2a2511b810dabc14276347f3b1a281800422c3dcbdc285612'

SOL_PER_COHORT_INPUTS = (
    'CORE_BINDING.json',
    'COHORT_PLAN.yaml',
    'PLANNED_SLOT_LEDGER.jsonl',
    'ENVIRONMENT_ASSET_BINDING.json',
    'DEPENDENCY_MANIFEST.json',
    'MNIST_SOURCE.json',
    'agent-apt-prefetch/result.json',
    'verifier-apt-prefetch/result.json',
    'pypi-policy/AGENT_PACKAGE_NETWORK_POLICY.json',
    'pypi-policy/ca/ca.crt',
    'python-runtime/RUNTIME_MANIFEST.json',
)
SOL_SHARED_INPUTS = (
    'tb2-adapter-rollout-20261105/dependency-artifacts/manifest-v3.json',
    'tb2-adapter-rollout-20261105/apt-merged/result.json',
    'tb2-formal-baseline-20261105/DEPENDENCY_LOCKS.json',
)


def harness_head():
    return subprocess.run(['git', 'rev-parse', 'HEAD'], cwd=HARNESS_ROOT, check=True,
                          capture_output=True, text=True).stdout.strip()


def write_sol_workspace(workspace, *, binary_bytes=b'e5c2da5-fixture-binary', adapter_commit=None,
                        asset_files=None):
    """Isolated new-cohort workspace: 11 required inputs, shared manifests, asset record, binary."""
    ws = Path(workspace).resolve()
    cohort_dir = ws / 'bench/evidence' / COGNITIVE_V1_SOL_COHORT
    for rel in ('agent-apt-prefetch', 'verifier-apt-prefetch', 'pypi-policy/ca', 'python-runtime', 'build'):
        (cohort_dir / rel).mkdir(parents=True, exist_ok=True)
    for rel in SOL_SHARED_INPUTS:
        path = ws / 'bench/evidence' / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text('{"shared": "fixture"}')
    for rel in SOL_PER_COHORT_INPUTS:
        if rel == 'ENVIRONMENT_ASSET_BINDING.json':
            continue
        path = cohort_dir / rel
        path.write_text('fixture-' + rel)
    binary = cohort_dir / 'build/lcx-go-e5c2da5'
    binary.write_bytes(binary_bytes)
    digest = hashlib.sha256(binary.read_bytes()).hexdigest()
    commit = adapter_commit or harness_head()
    slots = [{
        'slot_id': f'{COGNITIVE_V1_SOL_COHORT}/{task}/a01',
        'task_id': task,
        'attempt_index': 1,
        'ordinal': i + 1,
        'state': 'NOT_STARTED',
        'original_trial_id': None,
        'replacement_trial_ids': [],
        'official_reward': None,
        'classification': 'UNKNOWN',
        'core_sha': COGNITIVE_V1_SOL_CORE,
        'binary_sha256': digest,
        'adapter_commit': commit,
    } for i, task in enumerate(COGNITIVE_V1_TASKS)]
    plan = {
        'schema_version': 'lc.tb2.cohort/1',
        'cohort_id': COGNITIVE_V1_SOL_COHORT,
        'role': 'Cognitive Core v1.0 e5c2da5 four-task single-pass cohort',
        'tasks': list(COGNITIVE_V1_TASKS),
        'number_of_tasks': 4,
        'attempts_per_task': 1,
        'original_slot_denominator': 4,
        'n_concurrent_trials': 4,
        'max_inflight': 4,
        'automatic_trial_retries': 0,
        'slots': slots,
    }
    (cohort_dir / 'COHORT_PLAN.yaml').write_text(json.dumps(plan, indent=2))
    (cohort_dir / 'PLANNED_SLOT_LEDGER.jsonl').write_text(''.join(json.dumps(s) + '\n' for s in slots))
    record = {}
    for rel, content in (asset_files or {}).items():
        path = Path(rel) if Path(rel).is_absolute() else ws / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(content)
        record[str(path)] = hashlib.sha256(path.read_bytes()).hexdigest()
    (cohort_dir / 'ENVIRONMENT_ASSET_BINDING.json').write_text(json.dumps({
        'cohort_id': COGNITIVE_V1_SOL_COHORT, 'files': record,
    }, indent=2))
    (cohort_dir / 'CORE_BINDING.json').write_text(json.dumps({
        'cohort_id': COGNITIVE_V1_SOL_COHORT, 'core_commit': COGNITIVE_V1_SOL_CORE,
        'binary_path': str(binary), 'binary_sha256': digest,
    }, indent=2))
    return cohort_dir, binary, digest, plan, slots, record


def sol_source(workspace, binary):
    return {
        'job_name': COGNITIVE_V1_SOL_COHORT,
        'jobs_dir': str(Path(workspace) / 'jobs'),
        'n_attempts': 1,
        'n_concurrent_trials': 4,
        'quiet': True,
        'retry': {'max_retries': 0},
        'agents': [{'import_path': 'benchmark_agent:LcxBenchmark',
                    'kwargs': {'binary_path': str(binary),
                               'proxy_url': 'http://host.docker.internal:18180/v1',
                               'run_id': COGNITIVE_V1_SOL_COHORT}}],
        'tasks': [{'path': str(REAL_WORKSPACE / 'bench/tb2/terminal-bench' / t)} for t in COGNITIVE_V1_TASKS],
    }


class SolCohortLaunchTests(unittest.TestCase):
    """New Cognitive Core e5c2da5 cohort: provenance, assets, native expansion, authorization gates."""

    def entry(self):
        return str(Path(__file__).resolve().parent / 'entry.py')

    def scheduler(self, workspace, **fixture):
        cohort_dir, binary, digest, plan, slots, record = write_sol_workspace(workspace, **fixture)
        with patch('sys.argv', [self.entry()]):
            scheduler = SecureScheduler(sol_source(workspace, binary), workspace=workspace)
        return scheduler, cohort_dir, binary, digest, plan, slots, record

    def authorization(self, scheduler, digest):
        return {
            'kind': 'formal-tb2-cohort',
            'owner_decision': 'owner-2026-11-18',
            'core_commit': COGNITIVE_V1_SOL_CORE,
            'binary_sha256': digest,
            'job_config_sha256': sha_json(scheduler.config.model_dump(mode='json')),
            'entry_provenance_sha256': sha_json(scheduler.metadata),
        }

    def test_new_cohort_provenance_binds_e5c2da5_core_binary_and_environment_inputs(self):
        with tempfile.TemporaryDirectory() as root:
            ws = Path(root) / 'ws'
            shared_asset = 'bench/evidence/tb2-adapter-rollout-20261105/shared/cognitive-assets.tar'
            scheduler, cohort_dir, binary, digest, plan, slots, record = self.scheduler(
                ws, asset_files={shared_asset: b'shared-cognitive-asset'})
            self.assertEqual(scheduler.metadata['runtime_core'], COGNITIVE_V1_SOL_CORE)
            self.assertEqual(scheduler.metadata['binary_sha256'], digest)
            self.assertEqual(scheduler.metadata['adapter_commit'], harness_head())
            inputs = scheduler.metadata['environment_inputs']
            expected = ({str(cohort_dir / rel) for rel in SOL_PER_COHORT_INPUTS}
                        | {str(Path(ws).resolve() / 'bench/evidence' / rel) for rel in SOL_SHARED_INPUTS}
                        | set(record))
            self.assertEqual(set(inputs), expected)
            for path, expected_sha in inputs.items():
                self.assertTrue(Path(path).is_file(), path)
                self.assertEqual(expected_sha, hashlib.sha256(Path(path).read_bytes()).hexdigest(), path)
            binding_record = json.loads((cohort_dir / 'ENVIRONMENT_ASSET_BINDING.json').read_text())
            self.assertEqual(binding_record['cohort_id'], COGNITIVE_V1_SOL_COHORT)
            self.assertEqual(binding_record['files'], record)

    def test_new_cohort_asset_record_sources_are_hash_checked_at_construction(self):
        with tempfile.TemporaryDirectory() as root:
            ws = Path(root) / 'ws'
            shared_asset = 'bench/evidence/tb2-adapter-rollout-20261105/shared/cognitive-assets.tar'
            cohort_dir, binary, digest, plan, slots, record = write_sol_workspace(
                ws, asset_files={shared_asset: b'shared-cognitive-asset'})
            touched = next(iter(record))
            Path(touched).write_bytes(b'changed-after-asset-record')
            with patch('sys.argv', [self.entry()]), self.assertRaises(ValueError):
                SecureScheduler(sol_source(ws, binary), workspace=ws)

    def test_new_cohort_rejects_slot_bound_to_another_harness_commit(self):
        with tempfile.TemporaryDirectory() as root:
            ws = Path(root) / 'ws'
            cohort_dir, binary, digest, plan, slots, record = write_sol_workspace(ws)
            for row in plan['slots']:
                row['adapter_commit'] = '1' * 40
            (cohort_dir / 'COHORT_PLAN.yaml').write_text(json.dumps(plan, indent=2))
            (cohort_dir / 'PLANNED_SLOT_LEDGER.jsonl').write_text(''.join(json.dumps(s) + '\n' for s in plan['slots']))
            with patch('sys.argv', [self.entry()]), self.assertRaises(ValueError):
                SecureScheduler(sol_source(ws, binary), workspace=ws)

    def test_new_cohort_native_job_expands_exact_four_ordered_trials(self):
        with tempfile.TemporaryDirectory() as root:
            ws = Path(root) / 'ws'
            scheduler, cohort_dir, binary, digest, plan, slots, record = self.scheduler(ws)
            job = asyncio.run(scheduler.create())
            trials = job._trial_configs
            self.assertEqual(len(trials), 4)
            self.assertEqual([Path(t.task.path).name for t in trials], list(COGNITIVE_V1_TASKS))
            self.assertEqual(len({t.trial_name for t in trials}), 4)
            self.assertEqual(job.config.n_attempts, 1)
            self.assertEqual(job.config.n_concurrent_trials, 4)
            self.assertTrue((job.job_dir / 'entry-provenance.json').is_file())
            provenance_meta = json.loads((job.job_dir / 'entry-provenance.json').read_text())
            self.assertEqual(provenance_meta['runtime_core'], COGNITIVE_V1_SOL_CORE)
            self.assertEqual(provenance_meta['binary_sha256'], digest)

    def test_new_cohort_refuses_reregistering_an_existing_native_job(self):
        with tempfile.TemporaryDirectory() as root:
            ws = Path(root) / 'ws'
            scheduler, cohort_dir, binary, digest, plan, slots, record = self.scheduler(ws)
            (Path(scheduler.config.jobs_dir) / scheduler.config.job_name).mkdir(parents=True)
            with patch('rollout.Job.create', new_callable=AsyncMock) as native, \
                    self.assertRaisesRegex(FileExistsError, 'cannot resume'):
                asyncio.run(scheduler.create())
            native.assert_not_awaited()

    def test_new_cohort_authorization_binds_exact_core_and_binary_before_any_execution(self):
        with tempfile.TemporaryDirectory() as root:
            ws = Path(root) / 'ws'
            scheduler, cohort_dir, binary, digest, plan, slots, record = self.scheduler(ws)
            correct = self.authorization(scheduler, digest)
            with patch('pipeline.execute', AsyncMock(return_value='executed')) as execute:
                self.assertEqual(asyncio.run(scheduler.run_authorized(correct, workspace=ws)), 'executed')
                self.assertEqual(execute.await_count, 1)
                self.assertIs(execute.await_args.args[0], scheduler)
                for field, value in (('core_commit', LEGACY_RUNTIME_CORE),
                                     ('core_commit', COGNITIVE_CORE_V1),
                                     ('binary_sha256', '0' * 64),
                                     ('binary_sha256', C73D173_BINARY_SHA256)):
                    with self.subTest(field=field, value=value), \
                            self.assertRaisesRegex(PermissionError, 'exact Core commit and binary SHA-256'):
                        asyncio.run(scheduler.run_authorized({**correct, field: value}, workspace=ws))
                self.assertEqual(execute.await_count, 1)
                with self.assertRaisesRegex(PermissionError, 'canonical workspace binding'):
                    asyncio.run(scheduler.run_authorized(correct))
                self.assertEqual(execute.await_count, 1)

    def test_new_cohort_environment_or_slot_ledger_tamper_never_executes(self):
        with tempfile.TemporaryDirectory() as root:
            ws = Path(root) / 'ws'
            shared_asset = 'bench/evidence/tb2-adapter-rollout-20261105/shared/cognitive-assets.tar'
            scheduler, cohort_dir, binary, digest, plan, slots, record = self.scheduler(
                ws, asset_files={shared_asset: b'shared-cognitive-asset'})
            correct = self.authorization(scheduler, digest)
            targets = [cohort_dir / 'DEPENDENCY_MANIFEST.json',
                       cohort_dir / 'PLANNED_SLOT_LEDGER.jsonl',
                       cohort_dir / 'ENVIRONMENT_ASSET_BINDING.json',
                       ws / 'bench/evidence' / SOL_SHARED_INPUTS[0],
                       Path(next(iter(record)))]
            with patch('pipeline.execute', AsyncMock(return_value='executed')) as execute:
                for target in targets:
                    with self.subTest(target=target.name):
                        original = target.read_bytes()
                        target.write_bytes(original + b'\n tampered')
                        with self.assertRaisesRegex(ValueError, 'environment input changed'):
                            asyncio.run(scheduler.run_authorized(correct, workspace=ws))
                        target.write_bytes(original)
                self.assertEqual(execute.await_count, 0)
                self.assertEqual(asyncio.run(scheduler.run_authorized(correct, workspace=ws)), 'executed')
                self.assertEqual(execute.await_count, 1)

    def test_new_cohort_slot_ledger_tamper_between_plan_and_rows_rejected(self):
        with tempfile.TemporaryDirectory() as root:
            ws = Path(root) / 'ws'
            cohort_dir, binary, digest, plan, slots, record = write_sol_workspace(ws)
            rows = [json.loads(line) for line in (cohort_dir / 'PLANNED_SLOT_LEDGER.jsonl').read_text().splitlines()]
            rows[0]['state'] = 'STARTED'
            (cohort_dir / 'PLANNED_SLOT_LEDGER.jsonl').write_text(''.join(json.dumps(r) + '\n' for r in rows))
            with patch('sys.argv', [self.entry()]), self.assertRaises(ValueError):
                SecureScheduler(sol_source(ws, binary), workspace=ws)

    def test_provenance_resolves_known_cohorts_and_refuses_unknown_nonempty(self):
        entry = Path(__file__).resolve().parent / 'entry.py'
        with tempfile.TemporaryDirectory() as root, patch('sys.argv', [str(entry)]):
            binary = Path(root) / 'lcx-go'
            binary.write_bytes(b'test-binary')
            self.assertEqual(provenance(binary)['runtime_core'], LEGACY_RUNTIME_CORE)
            for cohort in (LEGACY_DEFAULT_COHORT, 'tb2-w13-singlepass-r3-20261106',
                           'native-strict-synthetic', 'local-route-acceptance'):
                with self.subTest(cohort=cohort):
                    self.assertEqual(provenance(binary, cohort_id=cohort)['runtime_core'], LEGACY_RUNTIME_CORE)
            self.assertEqual(provenance(binary, cohort_id=COGNITIVE_V1_FORMAL_COHORT)['runtime_core'],
                             COGNITIVE_CORE_V1)
            self.assertEqual(provenance(binary, cohort_id=COGNITIVE_V1_SOL_COHORT)['runtime_core'],
                             COGNITIVE_V1_SOL_CORE)
            with self.assertRaises(ValueError):
                provenance(binary, cohort_id='brand-new-unregistered-cohort')


if __name__=='__main__':unittest.main()

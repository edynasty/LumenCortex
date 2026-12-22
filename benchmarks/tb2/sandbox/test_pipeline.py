import hashlib
import json
import subprocess
import tempfile
from pathlib import Path
from types import SimpleNamespace
import unittest
from unittest.mock import Mock, patch
from harbor.models.trial.config import AgentConfig
from ledger import Ledger
from pipeline import (
    COGNITIVE_CORE_V1,
    COGNITIVE_V1_FORMAL_COHORT,
    COGNITIVE_V1_SOL_COHORT,
    COGNITIVE_V1_SOL_CORE,
    COGNITIVE_V1_TASKS,
    KNOWN_LEGACY_BINARY_SHA256S,
    LEGACY_DEFAULT_COHORT,
    LEGACY_RUNTIME_CORE,
    bind_configs,
    load_plan,
    runtime_core_for_cohort,
    validate_core_binding,
)


# Frozen c73d173 digest used by a deterministic pre-existing-binary fixture.
C73D173_BINARY_SHA256 = '573c0c3fb4ac8ea2a2511b810dabc14276347f3b1a281800422c3dcbdc285612'


def harness_head():
    root = Path(__file__).resolve().parents[3]
    return subprocess.run(['git', 'rev-parse', 'HEAD'], cwd=root, check=True,
                          capture_output=True, text=True).stdout.strip()


def sol_slot_row(task, index, *, core, binary_sha, adapter_commit, cohort=COGNITIVE_V1_SOL_COHORT, **overrides):
    row = {
        'slot_id': f'{cohort}/{task}/a01',
        'task_id': task,
        'attempt_index': 1,
        'ordinal': index + 1,
        'state': 'NOT_STARTED',
        'original_trial_id': None,
        'replacement_trial_ids': [],
        'official_reward': None,
        'classification': 'UNKNOWN',
        'core_sha': core,
        'binary_sha256': binary_sha,
        'adapter_commit': adapter_commit,
    }
    row.update(overrides)
    return row


def rewrite_sol_fixture(root, plan, slots):
    (root / 'COHORT_PLAN.yaml').write_text(json.dumps(plan, indent=2))
    (root / 'PLANNED_SLOT_LEDGER.jsonl').write_text(''.join(json.dumps(s) + '\n' for s in slots))


def write_sol_fixture(workspace, *, binary_bytes=b'e5c2da5-cognitive-core-fixture', binary_path=None,
                      declared_sha256=None, adapter_commit=None):
    """Isolated four-Slot e5c2da5 cohort: plan, ledger, Core binding, asset record, binary."""
    ws = Path(workspace)
    root = ws / 'bench/evidence' / COGNITIVE_V1_SOL_COHORT
    root.mkdir(parents=True, exist_ok=True)
    binary = Path(binary_path) if binary_path is not None else root / 'build/lcx-go-e5c2da5'
    if binary_path is None:
        binary.parent.mkdir(parents=True, exist_ok=True)
        binary.write_bytes(binary_bytes)
    actual_sha = hashlib.sha256(Path(binary).read_bytes()).hexdigest()
    digest = declared_sha256 or actual_sha
    commit = adapter_commit or harness_head()
    slots = [sol_slot_row(task, i, core=COGNITIVE_V1_SOL_CORE, binary_sha=digest, adapter_commit=commit)
             for i, task in enumerate(COGNITIVE_V1_TASKS)]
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
    rewrite_sol_fixture(root, plan, slots)
    (root / 'ENVIRONMENT_ASSET_BINDING.json').write_text(json.dumps({
        'cohort_id': COGNITIVE_V1_SOL_COHORT,
        'files': {},
    }, indent=2))
    (root / 'CORE_BINDING.json').write_text(json.dumps({
        'cohort_id': COGNITIVE_V1_SOL_COHORT,
        'core_commit': COGNITIVE_V1_SOL_CORE,
        'binary_path': str(binary),
        'binary_sha256': digest,
    }, indent=2))
    return root, plan, slots, binary, actual_sha


def config(task, trial):
    return SimpleNamespace(task=SimpleNamespace(path=Path(task)), trial_name=trial,
                           agent=AgentConfig(import_path='benchmark_agent:LcxBenchmark', kwargs={'run_id':'wrong-old-id'}))


def write_cognitive_v1_fixture(workspace, binary_path, binary_sha):
    root = Path(workspace) / 'bench/evidence' / COGNITIVE_V1_FORMAL_COHORT
    root.mkdir(parents=True, exist_ok=True)
    slots = [{
        'slot_id': f'{COGNITIVE_V1_FORMAL_COHORT}/{task}/a01',
        'task_id': task,
        'attempt_index': 1,
        'ordinal': i + 1,
        'state': 'NOT_STARTED',
        'core_sha': COGNITIVE_CORE_V1,
        'binary_sha256': binary_sha,
    } for i, task in enumerate(COGNITIVE_V1_TASKS)]
    plan = {
        'cohort_id': COGNITIVE_V1_FORMAL_COHORT,
        'tasks': list(COGNITIVE_V1_TASKS),
        'number_of_tasks': 4,
        'attempts_per_task': 1,
        'original_slot_denominator': 4,
        'n_concurrent_trials': 4,
        'max_inflight': 4,
        'slots': slots,
    }
    (root / 'COHORT_PLAN.yaml').write_text(json.dumps(plan, indent=2))
    (root / 'PLANNED_SLOT_LEDGER.jsonl').write_text(''.join(json.dumps(s) + '\n' for s in slots))
    (root / 'CORE_BINDING.json').write_text(json.dumps({
        'cohort_id': COGNITIVE_V1_FORMAL_COHORT,
        'core_commit': COGNITIVE_CORE_V1,
        'binary_path': str(binary_path),
        'binary_sha256': binary_sha,
    }, indent=2))
    return root, plan, slots


class PipelineTests(unittest.TestCase):
    def test_injects_real_per_trial_kwargs_without_changing_shared_agent(self):
        with tempfile.TemporaryDirectory() as root:
            ledger=Ledger(Path(root)/'ledger','cohort')
            configs=[config('with-contract','one'),config('without-contract','two')]
            shared=configs[0].agent;configs[1].agent=shared
            contracts={'with-contract':{'files':[{'path':'real-output','changed':True}]}}
            plan={'cohort_id':'cohort','slots':[{'task_id':'with-contract','slot_id':'s1'}, {'task_id':'without-contract','slot_id':'s2'}]}
            admission=Mock()
            admission.bind_trials.side_effect=lambda rows: [ledger.append('trial_registered', slot, trial) for trial,slot in rows]
            bind_configs(configs,plan,contracts,admission,ledger)
            self.assertEqual(configs[0].agent.kwargs['delivery'],contracts['with-contract'])
            self.assertIsNone(configs[1].agent.kwargs['delivery'])
            self.assertEqual([c.agent.kwargs['run_id'] for c in configs],['cohort','cohort'])
            self.assertEqual(shared.kwargs,{'run_id':'wrong-old-id'})
            ledger.close()

    def test_wrong_order_and_partial_cohort_rejected_before_registration(self):
        plan={'cohort_id':'cohort','slots':[{'task_id':'a','slot_id':'s1'}, {'task_id':'b','slot_id':'s2'}]}
        for configs in ([config('b','one'),config('a','two')],[config('a','one')]):
            admission=Mock();ledger=Mock()
            with self.assertRaises(ValueError):bind_configs(configs,plan,{},admission,ledger)
            admission.bind_trials.assert_not_called()

    def test_duplicate_trial_ids_rejected(self):
        plan={'cohort_id':'cohort','slots':[{'task_id':'a','slot_id':'s1'}, {'task_id':'b','slot_id':'s2'}]}
        admission=Mock();ledger=Mock()
        with self.assertRaisesRegex(ValueError,'duplicate Trial IDs'):
            bind_configs([config('a','dup'),config('b','dup')],plan,{},admission,ledger)
        admission.bind_trials.assert_not_called()

    def test_unknown_cohort_fails_closed_instead_of_falling_back_to_w13(self):
        with tempfile.TemporaryDirectory() as root:
            with self.assertRaisesRegex(ValueError, 'unknown TB2 cohort_id'):
                load_plan(root, 'brand-new-unregistered-cohort')

    def test_cognitive_v1_plan_and_core_binding_validated_and_legacy_rejected(self):
        with tempfile.TemporaryDirectory() as root:
            ws = Path(root)
            binary = ws / 'lcx-go-c73d173'
            binary.write_bytes(b'cognitive-core-v1-binary')
            digest = hashlib.sha256(binary.read_bytes()).hexdigest()
            root_dir, plan, slots = write_cognitive_v1_fixture(ws, binary, digest)
            loaded_plan, loaded_slots = load_plan(ws, COGNITIVE_V1_FORMAL_COHORT)
            self.assertEqual(loaded_plan['tasks'], list(COGNITIVE_V1_TASKS))
            self.assertEqual(len(loaded_slots), 4)
            validate_core_binding(ws, COGNITIVE_V1_FORMAL_COHORT, binary, COGNITIVE_CORE_V1, plan=loaded_plan, slots=loaded_slots)
            with self.assertRaisesRegex(ValueError, 'requires runtime_core'):
                validate_core_binding(ws, COGNITIVE_V1_FORMAL_COHORT, binary, LEGACY_RUNTIME_CORE, plan=loaded_plan, slots=loaded_slots)
            other = ws / 'lcx-go-937e161'
            other.write_bytes(b'old-937e161-binary')
            with self.assertRaises(ValueError):
                validate_core_binding(ws, COGNITIVE_V1_FORMAL_COHORT, other, COGNITIVE_CORE_V1, plan=loaded_plan, slots=loaded_slots)
            from pipeline import KNOWN_LEGACY_BINARY_SHA256S
            legacy_sha = next(iter(KNOWN_LEGACY_BINARY_SHA256S))
            (root_dir / 'CORE_BINDING.json').write_text(json.dumps({
                'cohort_id': COGNITIVE_V1_FORMAL_COHORT, 'core_commit': COGNITIVE_CORE_V1,
                'binary_path': str(binary), 'binary_sha256': legacy_sha,
            }))
            with unittest.mock.patch('hashlib.sha256') as mock_sha:
                mock_sha.return_value.hexdigest.return_value = legacy_sha
                with self.assertRaisesRegex(ValueError, 'historical Core binary'):
                    validate_core_binding(ws, COGNITIVE_V1_FORMAL_COHORT, binary, COGNITIVE_CORE_V1)
            (root_dir / 'CORE_BINDING.json').write_text(json.dumps({
                'cohort_id': COGNITIVE_V1_FORMAL_COHORT, 'core_commit': COGNITIVE_CORE_V1,
                'binary_path': str(binary), 'binary_sha256': digest,
            }))
            tampered_plan = json.loads((root_dir / 'COHORT_PLAN.yaml').read_text())
            tampered_plan['slots'][0]['core_sha'] = LEGACY_RUNTIME_CORE
            with self.assertRaisesRegex(ValueError, 'slot Core provenance mismatch'):
                validate_core_binding(ws, COGNITIVE_V1_FORMAL_COHORT, binary, COGNITIVE_CORE_V1, plan=tampered_plan, slots=loaded_slots)

    def test_legacy_w13_cohort_semantics_preserved(self):
        from pipeline import workspace_root
        workspace = workspace_root()
        baseline_plan, baseline_slots = load_plan(workspace)
        self.assertEqual(len(baseline_plan['tasks']), 13)
        self.assertEqual(len(baseline_slots), 39)
        r3_plan, r3_slots = load_plan(workspace, 'tb2-w13-singlepass-r3-20261106')
        self.assertEqual(len(r3_plan['tasks']), 13)
        self.assertEqual(len(r3_slots), 13)


class SolCohortBindingTests(unittest.TestCase):
    """New Cognitive Core e5c2da5 cohort: exact identity binding and mutation rejection."""

    def test_runtime_core_resolver_maps_known_ids_and_refuses_unknown(self):
        self.assertEqual(runtime_core_for_cohort(), LEGACY_RUNTIME_CORE)
        self.assertEqual(runtime_core_for_cohort(None), LEGACY_RUNTIME_CORE)
        self.assertEqual(runtime_core_for_cohort(LEGACY_DEFAULT_COHORT), LEGACY_RUNTIME_CORE)
        for cohort in ('tb2-w13-envfixed-r2-20261105', 'tb2-w13-singlepass-r3-20261106',
                       'tb2-targeted-failure-r4-20261106', 'tb2-pytorch-fair-retest-r4-1-20261106',
                       'native-strict-synthetic', 'local-route-acceptance'):
            with self.subTest(cohort=cohort):
                self.assertEqual(runtime_core_for_cohort(cohort), LEGACY_RUNTIME_CORE)
        self.assertEqual(runtime_core_for_cohort(COGNITIVE_V1_FORMAL_COHORT), COGNITIVE_CORE_V1)
        self.assertEqual(COGNITIVE_CORE_V1, 'c73d17359f5d9dd16ef88b0de4525862593fddaa')
        self.assertEqual(runtime_core_for_cohort(COGNITIVE_V1_SOL_COHORT), COGNITIVE_V1_SOL_CORE)
        self.assertEqual(COGNITIVE_V1_SOL_CORE, 'e5c2da5e61ae06c1bc040e8a450e8cb31d6220bc')
        for unknown in ('brand-new-unregistered-cohort', 'cognitive-core-v1-tb2-formal-20261117'):
            with self.subTest(unknown=unknown), self.assertRaises(ValueError):
                runtime_core_for_cohort(unknown)

    def test_new_plan_and_ledger_accept_exact_four_ordered_slots(self):
        with tempfile.TemporaryDirectory() as root:
            ws = Path(root)
            cohort_dir, plan, slots, binary, digest = write_sol_fixture(ws)
            loaded_plan, loaded_slots = load_plan(ws, COGNITIVE_V1_SOL_COHORT)
            self.assertEqual(loaded_plan['cohort_id'], COGNITIVE_V1_SOL_COHORT)
            self.assertEqual(loaded_plan['tasks'], list(COGNITIVE_V1_TASKS))
            self.assertEqual(loaded_plan['attempts_per_task'], 1)
            self.assertEqual(loaded_plan['n_concurrent_trials'], 4)
            self.assertEqual(loaded_plan['max_inflight'], 4)
            self.assertEqual(len(loaded_slots), 4)
            self.assertEqual(loaded_slots, loaded_plan['slots'])
            self.assertEqual([s['task_id'] for s in loaded_slots], list(COGNITIVE_V1_TASKS))
            for i, slot in enumerate(loaded_slots):
                self.assertEqual(slot['slot_id'], f'{COGNITIVE_V1_SOL_COHORT}/{slot["task_id"]}/a01')
                self.assertEqual(slot['attempt_index'], 1)
                self.assertEqual(slot['ordinal'], i + 1)
                self.assertEqual(slot['state'], 'NOT_STARTED')
                self.assertIsNone(slot['original_trial_id'])
                self.assertEqual(slot['replacement_trial_ids'], [])
                self.assertEqual(slot['core_sha'], COGNITIVE_V1_SOL_CORE)
                self.assertEqual(slot['binary_sha256'], digest)
                self.assertEqual(slot['adapter_commit'], harness_head())
            binding = validate_core_binding(ws, COGNITIVE_V1_SOL_COHORT, binary, COGNITIVE_V1_SOL_CORE,
                                            plan=loaded_plan, slots=loaded_slots)
            self.assertEqual(binding['cohort_id'], COGNITIVE_V1_SOL_COHORT)
            self.assertEqual(binding['core_commit'], COGNITIVE_V1_SOL_CORE)
            self.assertEqual(binding['binary_sha256'], digest)

    def test_new_plan_slot_identity_and_scope_mutations_rejected(self):
        def cohort_id(plan, slots):
            plan['cohort_id'] = COGNITIVE_V1_FORMAL_COHORT

        def task_order(plan, slots):
            plan['tasks'] = list(reversed(COGNITIVE_V1_TASKS))

        def slot_task_order(plan, slots):
            plan['slots'].reverse()

        def attempts(plan, slots):
            plan['attempts_per_task'] = 2

        def concurrency(plan, slots):
            plan['n_concurrent_trials'] = 2

        def max_inflight(plan, slots):
            plan['max_inflight'] = 3

        def slot_count(plan, slots):
            plan['slots'].pop()

        def cross_cohort_slot(plan, slots):
            plan['slots'][0]['slot_id'] = f'{COGNITIVE_V1_FORMAL_COHORT}/configure-git-webserver/a01'
            slots[0]['slot_id'] = plan['slots'][0]['slot_id']

        def other_task_slot(plan, slots):
            plan['slots'][0]['task_id'] = 'extract-elf'
            slots[0]['task_id'] = 'extract-elf'

        def attempt_index(plan, slots):
            plan['slots'][0]['attempt_index'] = 2
            slots[0]['attempt_index'] = 2

        def slot_id_attempt(plan, slots):
            suffix = f'/{COGNITIVE_V1_TASKS[0]}/a02'
            plan['slots'][0]['slot_id'] = COGNITIVE_V1_SOL_COHORT + suffix
            slots[0]['slot_id'] = plan['slots'][0]['slot_id']

        def ordinal_swap(plan, slots):
            plan['slots'][0]['ordinal'], plan['slots'][1]['ordinal'] = 2, 1
            slots[0]['ordinal'], slots[1]['ordinal'] = 2, 1

        def state_started(plan, slots):
            plan['slots'][0]['state'] = 'STARTED'
            slots[0]['state'] = 'STARTED'

        def original_trial(plan, slots):
            plan['slots'][0]['original_trial_id'] = 'trial-abcd1234'
            slots[0]['original_trial_id'] = 'trial-abcd1234'

        def replacement_trial(plan, slots):
            plan['slots'][0]['replacement_trial_ids'] = ['trial-replacement']
            slots[0]['replacement_trial_ids'] = ['trial-replacement']

        def slot_core(plan, slots):
            plan['slots'][1]['core_sha'] = COGNITIVE_CORE_V1
            slots[1]['core_sha'] = COGNITIVE_CORE_V1

        def slot_binary(plan, slots):
            plan['slots'][2]['binary_sha256'] = '0' * 64
            slots[2]['binary_sha256'] = '0' * 64

        mutations = (
            ('cohort id', cohort_id), ('task order', task_order), ('ledger slot order', slot_task_order),
            ('attempts', attempts), ('concurrency', concurrency), ('max inflight', max_inflight),
            ('slot count', slot_count), ('cross cohort slot', cross_cohort_slot), ('other task slot', other_task_slot),
            ('slot attempt', attempt_index), ('slot id attempt', slot_id_attempt), ('ordinal', ordinal_swap),
            ('not started', state_started), ('original trial id', original_trial),
            ('replacement trials', replacement_trial), ('slot core', slot_core), ('slot binary', slot_binary),
        )
        for name, mutate in mutations:
            with self.subTest(mutation=name), tempfile.TemporaryDirectory() as root:
                ws = Path(root)
                cohort_dir, plan, slots, binary, digest = write_sol_fixture(ws)
                mutate(plan, slots)
                rewrite_sol_fixture(cohort_dir, plan, slots)
                with self.assertRaises(ValueError):
                    loaded_plan, loaded_slots = load_plan(ws, COGNITIVE_V1_SOL_COHORT)
                    validate_core_binding(ws, COGNITIVE_V1_SOL_COHORT, binary, COGNITIVE_V1_SOL_CORE,
                                          plan=loaded_plan, slots=loaded_slots)

    def test_new_cohort_ledger_row_mutation_rejected_because_rows_must_match_plan(self):
        def ledger_state(plan, slots):
            slots[0]['state'] = 'STARTED'

        def ledger_ordinal(plan, slots):
            slots[0]['ordinal'] = 9

        def ledger_core(plan, slots):
            slots[3]['core_sha'] = COGNITIVE_CORE_V1

        def ledger_order(plan, slots):
            slots.reverse()

        def ledger_task(plan, slots):
            slots[1]['task_id'] = 'extract-elf'

        for name, mutate in (('state', ledger_state), ('ordinal', ledger_ordinal), ('core', ledger_core),
                             ('order', ledger_order), ('task', ledger_task)):
            with self.subTest(mutation=name), tempfile.TemporaryDirectory() as root:
                ws = Path(root)
                cohort_dir, plan, slots, binary, digest = write_sol_fixture(ws)
                mutate(plan, slots)
                # Plan stays authoritative; only the append-only Slot ledger diverges.
                (cohort_dir / 'PLANNED_SLOT_LEDGER.jsonl').write_text(''.join(json.dumps(s) + '\n' for s in slots))
                with self.assertRaises(ValueError):
                    load_plan(ws, COGNITIVE_V1_SOL_COHORT)

    def test_legacy_cohorts_keep_slot_id_only_ledger_comparison(self):
        with tempfile.TemporaryDirectory() as root:
            ws = Path(root)
            cohort = 'tb2-w13-singlepass-r3-20261106'
            root_dir = ws / 'bench/evidence' / cohort
            root_dir.mkdir(parents=True)
            (root_dir / 'COHORT_PLAN.yaml').write_text(json.dumps({'cohort_id': cohort, 'slots': [{'slot_id': 's1'}]}))
            (root_dir / 'PLANNED_SLOT_LEDGER.jsonl').write_text(
                json.dumps({'slot_id': 's1', 'state': 'STARTED', 'ordinal': 7}) + '\n')
            plan, slots = load_plan(ws, cohort)
            self.assertEqual([s['slot_id'] for s in slots], ['s1'])
            with self.assertRaisesRegex(ValueError, 'unknown TB2 cohort_id'):
                load_plan(ws, 'brand-new-unregistered-cohort')

    def test_new_cohort_binding_rejects_wrong_core_paths_and_binary_hashes(self):
        def wrong_legacy_core(ws, cohort_dir, binary):
            with self.assertRaisesRegex(ValueError, 'requires runtime_core'):
                validate_core_binding(ws, COGNITIVE_V1_SOL_COHORT, binary, LEGACY_RUNTIME_CORE)

        def wrong_previous_core(ws, cohort_dir, binary):
            with self.assertRaisesRegex(ValueError, 'requires runtime_core'):
                validate_core_binding(ws, COGNITIVE_V1_SOL_COHORT, binary, COGNITIVE_CORE_V1)

        def binding_core(ws, cohort_dir, binary):
            (cohort_dir / 'CORE_BINDING.json').write_text(json.dumps({
                'cohort_id': COGNITIVE_V1_SOL_COHORT, 'core_commit': COGNITIVE_CORE_V1,
                'binary_path': str(binary), 'binary_sha256': hashlib.sha256(binary.read_bytes()).hexdigest(),
            }))
            with self.assertRaises(ValueError):
                validate_core_binding(ws, COGNITIVE_V1_SOL_COHORT, binary, COGNITIVE_V1_SOL_CORE)

        def binding_cohort(ws, cohort_dir, binary):
            (cohort_dir / 'CORE_BINDING.json').write_text(json.dumps({
                'cohort_id': COGNITIVE_V1_FORMAL_COHORT, 'core_commit': COGNITIVE_V1_SOL_CORE,
                'binary_path': str(binary), 'binary_sha256': hashlib.sha256(binary.read_bytes()).hexdigest(),
            }))
            with self.assertRaises(ValueError):
                validate_core_binding(ws, COGNITIVE_V1_SOL_COHORT, binary, COGNITIVE_V1_SOL_CORE)

        def binding_hash(ws, cohort_dir, binary):
            (cohort_dir / 'CORE_BINDING.json').write_text(json.dumps({
                'cohort_id': COGNITIVE_V1_SOL_COHORT, 'core_commit': COGNITIVE_V1_SOL_CORE,
                'binary_path': str(binary), 'binary_sha256': '1' * 64,
            }))
            with self.assertRaisesRegex(ValueError, 'SHA-256'):
                validate_core_binding(ws, COGNITIVE_V1_SOL_COHORT, binary, COGNITIVE_V1_SOL_CORE)

        def binding_path(ws, cohort_dir, binary):
            other = cohort_dir / 'build/lcx-go-other'
            other.write_bytes(b'other-binary')
            (cohort_dir / 'CORE_BINDING.json').write_text(json.dumps({
                'cohort_id': COGNITIVE_V1_SOL_COHORT, 'core_commit': COGNITIVE_V1_SOL_CORE,
                'binary_path': str(other), 'binary_sha256': hashlib.sha256(binary.read_bytes()).hexdigest(),
            }))
            with self.assertRaises(ValueError):
                validate_core_binding(ws, COGNITIVE_V1_SOL_COHORT, binary, COGNITIVE_V1_SOL_CORE)

        def binding_declares_cross_cohort(ws, cohort_dir, binary):
            (cohort_dir / 'CORE_BINDING.json').write_text(json.dumps({
                'cohort_id': COGNITIVE_V1_SOL_COHORT, 'core_commit': COGNITIVE_V1_SOL_CORE,
                'binary_path': str(binary), 'binary_sha256': C73D173_BINARY_SHA256,
            }))
            with self.assertRaises(ValueError):
                validate_core_binding(ws, COGNITIVE_V1_SOL_COHORT, binary, COGNITIVE_V1_SOL_CORE)

        def missing_binary(ws, cohort_dir, binary):
            binary.unlink()
            with self.assertRaises(FileNotFoundError):
                validate_core_binding(ws, COGNITIVE_V1_SOL_COHORT, binary, COGNITIVE_V1_SOL_CORE)

        def historical_binary(ws, cohort_dir, binary):
            legacy_sha = sorted(KNOWN_LEGACY_BINARY_SHA256S)[0]
            (cohort_dir / 'CORE_BINDING.json').write_text(json.dumps({
                'cohort_id': COGNITIVE_V1_SOL_COHORT, 'core_commit': COGNITIVE_V1_SOL_CORE,
                'binary_path': str(binary), 'binary_sha256': legacy_sha,
            }))
            with patch('hashlib.sha256') as fake:
                fake.return_value.hexdigest.return_value = legacy_sha
                with self.assertRaisesRegex(ValueError, 'historical Core binary'):
                    validate_core_binding(ws, COGNITIVE_V1_SOL_COHORT, binary, COGNITIVE_V1_SOL_CORE)

        cases = (('legacy runtime core', wrong_legacy_core), ('previous runtime core', wrong_previous_core),
                 ('binding core', binding_core), ('binding cohort', binding_cohort),
                 ('binding hash', binding_hash), ('binding path', binding_path),
                 ('binding declares cross cohort binary', binding_declares_cross_cohort),
                 ('missing binary', missing_binary), ('historical binary', historical_binary))
        for name, case in cases:
            with self.subTest(case=name), tempfile.TemporaryDirectory() as root:
                ws = Path(root)
                cohort_dir, plan, slots, binary, digest = write_sol_fixture(ws)
                case(ws, cohort_dir, binary)

    def test_new_cohort_rejects_previous_cognitive_v1_binary_but_formal_still_accepts_it(self):
        previous_bytes = b'frozen-previous-cognitive-core-binary'
        real_sha256 = hashlib.sha256
        def digest(data=b''):
            if data == previous_bytes:
                return Mock(hexdigest=lambda: C73D173_BINARY_SHA256)
            return real_sha256(data)

        with tempfile.TemporaryDirectory() as root, patch('pipeline.hashlib.sha256', side_effect=digest):
            ws = Path(root)
            binary = ws / 'lcx-go-c73d173'
            binary.write_bytes(previous_bytes)
            # Historical Core keeps accepting its own frozen binary digest.
            old_root, old_plan, old_slots = write_cognitive_v1_fixture(ws, binary, C73D173_BINARY_SHA256)
            validate_core_binding(ws, COGNITIVE_V1_FORMAL_COHORT, binary,
                                  COGNITIVE_CORE_V1, plan=old_plan, slots=old_slots)
            # The same bytes and digest cannot be admitted under the new Core.
            cohort_dir, plan, slots, binary, _ = write_sol_fixture(ws, binary_path=binary)
            with self.assertRaises(ValueError):
                validate_core_binding(ws, COGNITIVE_V1_SOL_COHORT, binary, COGNITIVE_V1_SOL_CORE,
                                      plan=plan, slots=slots)

    def test_new_cohort_slot_ledger_must_match_plan_when_supplied_separately(self):
        with tempfile.TemporaryDirectory() as root:
            ws = Path(root)
            cohort_dir, plan, slots, binary, digest = write_sol_fixture(ws)
            loaded_plan, loaded_slots = load_plan(ws, COGNITIVE_V1_SOL_COHORT)

            def cross_cohort(slot_rows):
                return [{**row, 'slot_id': f'{COGNITIVE_V1_FORMAL_COHORT}/{row["task_id"]}/a01'} for row in slot_rows]

            def previous_core(slot_rows):
                return [{**row, 'core_sha': COGNITIVE_CORE_V1} for row in slot_rows]

            def previous_binary(slot_rows):
                return [{**row, 'binary_sha256': C73D173_BINARY_SHA256} for row in slot_rows]

            def started(slot_rows):
                return [{**row, 'state': 'STARTED'} for row in slot_rows]

            def reordered(slot_rows):
                return list(reversed(slot_rows))

            for name, mutate in (('cross cohort', cross_cohort), ('previous core', previous_core),
                                 ('previous binary', previous_binary), ('started', started),
                                 ('reordered', reordered)):
                with self.subTest(case=name):
                    with self.assertRaises(ValueError):
                        validate_core_binding(ws, COGNITIVE_V1_SOL_COHORT, binary, COGNITIVE_V1_SOL_CORE,
                                              plan=loaded_plan, slots=mutate(loaded_slots))
            validate_core_binding(ws, COGNITIVE_V1_SOL_COHORT, binary, COGNITIVE_V1_SOL_CORE,
                                  plan=loaded_plan, slots=loaded_slots)


if __name__=='__main__':unittest.main()

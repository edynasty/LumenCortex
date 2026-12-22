"""Minimal W13 lifecycle glue with explicit never-started-only continuation."""
import asyncio
import hashlib
import json
import os
from pathlib import Path
import re
import sys
import threading
from ledger import Ledger


# Isolated environment-fixed cohorts: own evidence folder (== cohort id) and attempts per task.
LEGACY_DEFAULT_COHORT = 'tb2-formal-baseline-20261105-r1'
LEGACY_RUNTIME_CORE = '937e16177b1e73334c0912199eb835703615aa91'
COGNITIVE_CORE_V1 = 'c73d17359f5d9dd16ef88b0de4525862593fddaa'
COGNITIVE_V1_FORMAL_COHORT = 'cognitive-core-v1-tb2-formal-20261116'
COGNITIVE_V1_SOL_CORE = 'e5c2da5e61ae06c1bc040e8a450e8cb31d6220bc'
COGNITIVE_V1_SOL_COHORT = 'cognitive-core-v1-tb2-e5c2da5-20261118'
COGNITIVE_V1_MINIMAL_COHORT = 'cognitive-core-v1-tb2-e5c2da5-minimal-wp1-wp2-20261121'
# TB2-Minimal security profile (Owner OD-M1, recovery plan R2 a / R3): the profile is explicit
# cohort data, never a default, and it is the only value a new cohort may declare.
TB2_MINIMAL_SECURITY_PROFILE = 'tb2-minimal'
COGNITIVE_CORE_V1_TB2_MINIMAL_FORMAL_COHORT = 'cognitive-core-v1-tb2-minimal-formal-20261123'
COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT = 'cognitive-core-v1-tb2-minimal-stagec-20261123'
CORE_2_0_TB2_W13_COHORT = 'core-2.0-tb2-w13-20261222'
MINIMAL_PROFILE_COHORTS = frozenset({COGNITIVE_CORE_V1_TB2_MINIMAL_FORMAL_COHORT,
                                     COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT,
                                     CORE_2_0_TB2_W13_COHORT})
COHORT_SECURITY_PROFILES = {cohort: TB2_MINIMAL_SECURITY_PROFILE for cohort in MINIMAL_PROFILE_COHORTS}
SECURITY_PROFILES = frozenset({TB2_MINIMAL_SECURITY_PROFILE})
AGENT_MODE_LC = 'lc'
AGENT_MODE_SCRIPTED = 'scripted'
AGENT_MODES = frozenset({AGENT_MODE_LC, AGENT_MODE_SCRIPTED})
STAGEC_VARIANTS = ('reference', 'negative')
STRICT_COGNITIVE_COHORTS = frozenset({COGNITIVE_V1_SOL_COHORT, COGNITIVE_V1_MINIMAL_COHORT})
COGNITIVE_V1_TASKS = (
    'configure-git-webserver',
    'pytorch-model-cli',
    'raman-fitting',
    'sanitize-git-repo',
)
W13_TASKS = (
    'cobol-modernization',
    'configure-git-webserver',
    'extract-elf',
    'fix-git',
    'hf-model-inference',
    'multi-source-data-merger',
    'prove-plus-comm',
    'pytorch-model-cli',
    'raman-fitting',
    'sanitize-git-repo',
    'sqlite-with-gcov',
    'tune-mjcf',
    'vulnerable-secret',
)
# R5 subject (Owner 2026-11-24): latest main b21049c + e5c2da5 Cognitive Core CLI activation and Run
# posture, integrated as 185b7d9 (main first parent); offline double build byte-identical.
COGNITIVE_CORE_R5_CORE = '185b7d91e2c760ebac537df20aac8a3b2c6ac920'
COGNITIVE_CORE_R5_BINARY_SHA256 = '071b62828324874137a9fec318718c9fa4e9eec24b3b3269a6655c558d39957a'
# Core 2.0 W13 subject (2026-12-22): 48a681ec (identical Go tree to 45844550), reproducible alpine musl static double build, conc=2 memory-probed.
CORE_2_0_TB2_W13_CORE = '48a681ec816f8f8b895b2364db32977d157cc034'
CORE_2_0_TB2_W13_BINARY_SHA256 = 'f0bb4747ef8df40036e4ea99ca7c2643538633923bb23c04128811915c5cbcbe'
CORE_2_0_TB2_W13_CONCURRENCY = 2
COHORT_RUNTIME_CORES = {
    COGNITIVE_V1_FORMAL_COHORT: COGNITIVE_CORE_V1,
    COGNITIVE_V1_SOL_COHORT: COGNITIVE_V1_SOL_CORE,
    COGNITIVE_V1_MINIMAL_COHORT: COGNITIVE_V1_SOL_CORE,
    COGNITIVE_CORE_V1_TB2_MINIMAL_FORMAL_COHORT: COGNITIVE_CORE_R5_CORE,
    COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT: COGNITIVE_V1_SOL_CORE,
    CORE_2_0_TB2_W13_COHORT: CORE_2_0_TB2_W13_CORE,
}
COHORT_TASKS = {
    COGNITIVE_V1_FORMAL_COHORT: COGNITIVE_V1_TASKS,
    COGNITIVE_V1_SOL_COHORT: COGNITIVE_V1_TASKS,
    COGNITIVE_V1_MINIMAL_COHORT: COGNITIVE_V1_TASKS,
    COGNITIVE_CORE_V1_TB2_MINIMAL_FORMAL_COHORT: COGNITIVE_V1_TASKS,
    COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT: COGNITIVE_V1_TASKS,
    CORE_2_0_TB2_W13_COHORT: W13_TASKS,
}
COHORT_CONCURRENCY = {
    COGNITIVE_V1_FORMAL_COHORT: 4,
    COGNITIVE_V1_SOL_COHORT: 4,
    COGNITIVE_V1_MINIMAL_COHORT: 4,
    COGNITIVE_CORE_V1_TB2_MINIMAL_FORMAL_COHORT: 4,
    COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT: 1,
    CORE_2_0_TB2_W13_COHORT: CORE_2_0_TB2_W13_CONCURRENCY,
}
COGNITION_DISABLED_COHORTS = frozenset({CORE_2_0_TB2_W13_COHORT, 'native-strict-synthetic'})
COGNITIVE_V1_MINIMAL_BINARY_SHA256 = 'cff9662096d0cc952a04356e35d66ced06f1e946d54be580096e44a3164233ea'
# Each TB2-Minimal cohort runs exactly one frozen Core binary.
MINIMAL_COHORT_BINARIES = {
    COGNITIVE_CORE_V1_TB2_MINIMAL_FORMAL_COHORT: COGNITIVE_CORE_R5_BINARY_SHA256,
    COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT: COGNITIVE_V1_MINIMAL_BINARY_SHA256,
    CORE_2_0_TB2_W13_COHORT: CORE_2_0_TB2_W13_BINARY_SHA256,
}
KNOWN_LEGACY_BINARY_SHA256S = frozenset({
    '4b4534606844efc8ae6f7797a35ec76fef38197fc90e17d7d384efc120c907d5',
    '7ed88214eb426a667bb3955365001dd6a0536707fd8f25b01291eae8062c7eed',
    'd18ae89b14748cee9b59fefe974b0f6ae5e033d965ab18b91efb240396bb9700',
    '580da191706db48226d2851c4bd16378e682561fdb4082ed4d477d0a8db0d9bb',
})
ENV_FIXED_COHORTS = {'tb2-w13-envfixed-r2-20261105': 3, 'tb2-w13-singlepass-r3-20261106': 1,
                     'tb2-targeted-failure-r4-20261106': 1, 'tb2-pytorch-fair-retest-r4-1-20261106': 1,
                     COGNITIVE_V1_FORMAL_COHORT: 1, COGNITIVE_V1_SOL_COHORT: 1, COGNITIVE_V1_MINIMAL_COHORT: 1,
                     COGNITIVE_CORE_V1_TB2_MINIMAL_FORMAL_COHORT: 1,
                     # Stage C: one reference and one negative run per task (attempt-major expansion).
                     COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT: 2,
                     CORE_2_0_TB2_W13_COHORT: 1}
# Owner-scoped task subsets of the frozen 13: only these may run fewer tasks than the Delivery source covers.
SUBSET_COHORTS = {'tb2-targeted-failure-r4-20261106', 'tb2-pytorch-fair-retest-r4-1-20261106',
                  COGNITIVE_V1_FORMAL_COHORT, COGNITIVE_V1_SOL_COHORT, COGNITIVE_V1_MINIMAL_COHORT,
                  COGNITIVE_CORE_V1_TB2_MINIMAL_FORMAL_COHORT, COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT}

# Historical and local diagnostic entry points have explicit legacy bindings;
# a new nonempty id must never acquire one through a default dict lookup.
LEGACY_COHORT_CORES = {
    LEGACY_DEFAULT_COHORT: LEGACY_RUNTIME_CORE,
    'tb2-w13-envfixed-r2-20261105': LEGACY_RUNTIME_CORE,
    'tb2-w13-singlepass-r3-20261106': LEGACY_RUNTIME_CORE,
    'tb2-targeted-failure-r4-20261106': LEGACY_RUNTIME_CORE,
    'tb2-pytorch-fair-retest-r4-1-20261106': LEGACY_RUNTIME_CORE,
    'native-strict-synthetic': LEGACY_RUNTIME_CORE,
    'local-route-acceptance': LEGACY_RUNTIME_CORE,
}


def workspace_root(anchor=None):
    """Locate the outer LumenCortex workspace containing both ``LumenCortex/`` and ``wt/``.

    Works identically whether invoked from ``wt/<slug>/benchmarks/tb2/...`` or from the
    main monorepo ``LumenCortex/benchmarks/tb2/...``.
    """
    start = Path(anchor).resolve() if anchor is not None else Path(__file__).resolve()
    if start.is_file():
        start = start.parent
    candidates = (start, *start.parents)
    for candidate in candidates:
        if (candidate / 'LumenCortex').is_dir() and (candidate / 'wt').is_dir():
            return candidate
    repo = start
    for candidate in candidates:
        if (candidate / 'benchmarks' / 'tb2').is_dir():
            repo = candidate
            break
    for candidate in (repo.parent, *repo.parents[:2]):
        if (candidate / 'bench').is_dir():
            return candidate
    return repo.parents[1] if repo.parent.name == 'wt' else repo.parent


def tasks_for_cohort(cohort_id):
    if cohort_id in COHORT_TASKS:
        return COHORT_TASKS[cohort_id]
    raise ValueError('unknown TB2 cohort_id: ' + str(cohort_id))


def concurrency_for_cohort(cohort_id):
    if cohort_id in COHORT_CONCURRENCY:
        return COHORT_CONCURRENCY[cohort_id]
    raise ValueError('unknown TB2 cohort_id: ' + str(cohort_id))


def cognition_env_for_cohort(cohort_id=None):
    return '0' if cohort_id in COGNITION_DISABLED_COHORTS else '1'


def runtime_core_for_cohort(cohort_id=None):
    if cohort_id is None or cohort_id == '':
        return LEGACY_RUNTIME_CORE
    if cohort_id in COHORT_RUNTIME_CORES:
        return COHORT_RUNTIME_CORES[cohort_id]
    if cohort_id in LEGACY_COHORT_CORES:
        return LEGACY_COHORT_CORES[cohort_id]
    raise ValueError('unknown TB2 cohort_id: ' + str(cohort_id))


def _is_sha256(value):
    return isinstance(value, str) and len(value) == 64 and all(c in '0123456789abcdef' for c in value)


def security_profile_for_cohort(cohort_id):
    """The admitted security profile of a registered cohort; ``None`` keeps every historical behaviour."""
    if cohort_id is None or cohort_id == '':
        return None
    return COHORT_SECURITY_PROFILES.get(cohort_id)


def validate_security_profile(cohort_id, plan):
    """R2 a: a new cohort must declare the profile explicitly; only ``tb2-minimal`` is accepted."""
    declared = plan.get('security_profile')
    if declared is not None and declared not in SECURITY_PROFILES:
        raise ValueError('unknown security_profile: ' + repr(declared))
    if cohort_id in MINIMAL_PROFILE_COHORTS:
        if declared != TB2_MINIMAL_SECURITY_PROFILE:
            raise ValueError('new minimal cohort must declare security_profile "tb2-minimal"')
        return declared
    if declared is not None:
        raise ValueError('security_profile is only registered for a TB2-Minimal cohort')
    return None


def validate_agent_mode(cohort_id, plan):
    """R2 f: a scripted Agent exists only for the dedicated Stage C cohort; formal cohorts stay LC."""
    mode = plan.get('agent_mode')
    if mode is None:
        mode = AGENT_MODE_LC
    if mode not in AGENT_MODES:
        raise ValueError('unknown agent_mode: ' + repr(mode))
    if mode == AGENT_MODE_SCRIPTED and cohort_id != COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT:
        raise ValueError('scripted Agent is only allowed in the Stage C cohort')
    if cohort_id == COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT and mode != AGENT_MODE_SCRIPTED:
        raise ValueError('Stage C cohort requires the scripted Agent')
    return mode


def stagec_slots(plan):
    """The Stage C ``{task: {variant: slot}}`` mapping, refusing anything outside the Stage C shape."""
    slots = plan.get('slots') or []
    mapping = {}
    for slot in slots:
        task, variant = slot.get('task_id'), slot.get('variant')
        if task not in COGNITIVE_V1_TASKS or variant not in STAGEC_VARIANTS:
            raise ValueError('Stage C Slot is not a reference/negative row of the four tasks')
        if mapping.setdefault(task, {}).setdefault(variant, slot) is not slot:
            raise ValueError('duplicate Stage C Slot variant')
    if sorted(mapping) != sorted(COGNITIVE_V1_TASKS) or any(set(row) != set(STAGEC_VARIANTS) for row in mapping.values()):
        raise ValueError('Stage C cohort requires one reference and one negative Slot per task')
    return mapping


def infrastructure_invalid(trial_dir):
    """R2 e: the host-private OOM marker, so certification never reports it as a model FAIL."""
    from secure_docker import EVIDENCE_DIRNAME
    import verifier_integrity
    path = Path(trial_dir) / verifier_integrity.PRIVATE_DIRNAME / EVIDENCE_DIRNAME / 'infra-invalid.json'
    try:
        handle = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | getattr(os, 'O_CLOEXEC', 0))
    except OSError:
        return None
    with os.fdopen(handle, 'rb') as stream:
        try:
            value = json.loads(stream.read())
        except ValueError:
            return {'reason': 'UNREADABLE_MARKER'}
    if not isinstance(value, dict) or value.get('reason') != 'OOM_KILLED':
        return None
    return value


def load_plan(workspace, cohort_id=LEGACY_DEFAULT_COHORT):
    if cohort_id == LEGACY_DEFAULT_COHORT:
        folder = 'tb2-formal-baseline-20261105'
    elif cohort_id in ENV_FIXED_COHORTS:
        folder = cohort_id
    else:
        raise ValueError('unknown TB2 cohort_id: ' + str(cohort_id))
    root = Path(workspace) / ('bench/evidence/' + folder)
    plan = json.loads((root / 'COHORT_PLAN.yaml').read_text())
    if cohort_id != LEGACY_DEFAULT_COHORT and plan.get('cohort_id') != cohort_id:
        raise ValueError('cohort plan id differs from requested cohort_id')
    slots = [json.loads(line) for line in (root / 'PLANNED_SLOT_LEDGER.jsonl').read_text().splitlines() if line.strip()]
    if [s['slot_id'] for s in slots] != [s['slot_id'] for s in plan['slots']]:
        raise ValueError('frozen Slot ledgers disagree')
    if (cohort_id in STRICT_COGNITIVE_COHORTS or cohort_id in MINIMAL_PROFILE_COHORTS) and slots != plan['slots']:
        raise ValueError('frozen Slot ledgers disagree on cohort data')
    return plan, slots


def validate_core_binding(workspace, cohort_id, binary_path, runtime_core, *, plan=None, slots=None):
    runtime_core_for_cohort(cohort_id)
    expected_core = COHORT_RUNTIME_CORES.get(cohort_id)
    if expected_core is None:
        return None
    if runtime_core != expected_core:
        raise ValueError(f'cohort {cohort_id} requires runtime_core {expected_core}, got {runtime_core!r}')
    root = Path(workspace).resolve() / 'bench/evidence' / cohort_id
    binding_path = root / 'CORE_BINDING.json'
    if not binding_path.is_file():
        raise FileNotFoundError('missing CORE_BINDING.json for cohort ' + cohort_id)
    binding = json.loads(binding_path.read_text())
    if binding.get('cohort_id') != cohort_id or binding.get('core_commit') != expected_core:
        raise ValueError('CORE_BINDING.json mismatches cohort_id or core_commit')
    expected_sha = binding.get('binary_sha256')
    if not _is_sha256(expected_sha):
        raise ValueError('CORE_BINDING.json missing valid 64-hex binary_sha256')
    resolved_binary = Path(binary_path).resolve()
    if not resolved_binary.is_file():
        raise FileNotFoundError('missing Core binary: ' + str(resolved_binary))
    if Path(binding.get('binary_path', '')).resolve() != resolved_binary:
        raise ValueError('CORE_BINDING.json binary_path differs from job binary_path')
    actual_sha = hashlib.sha256(resolved_binary.read_bytes()).hexdigest()
    if actual_sha in KNOWN_LEGACY_BINARY_SHA256S:
        raise ValueError(f'refusing historical Core binary SHA-256: {actual_sha}')
    if actual_sha != expected_sha:
        raise ValueError(f'Core binary SHA-256 mismatch: expected {expected_sha}, got {actual_sha}')
    if (cohort_id == COGNITIVE_V1_SOL_COHORT
            and actual_sha == '573c0c3fb4ac8ea2a2511b810dabc14276347f3b1a281800422c3dcbdc285612'):
        raise ValueError('refusing historical Cognitive Core binary SHA-256')
    if cohort_id == COGNITIVE_V1_MINIMAL_COHORT and actual_sha != COGNITIVE_V1_MINIMAL_BINARY_SHA256:
        raise ValueError('minimal cohort frozen Core binary mismatch')
    if cohort_id in MINIMAL_PROFILE_COHORTS:
        frozen_binary = MINIMAL_COHORT_BINARIES.get(cohort_id)
        if not _is_sha256(frozen_binary) or actual_sha != frozen_binary:
            raise ValueError('TB2-Minimal cohort frozen Core binary mismatch')
    cohort_tasks = tasks_for_cohort(cohort_id)
    cohort_concurrency = concurrency_for_cohort(cohort_id)
    if plan is not None:
        if plan.get('cohort_id') != cohort_id:
            raise ValueError('cohort plan id differs from cohort_id')
        validate_security_profile(cohort_id, plan)
        mode = validate_agent_mode(cohort_id, plan)
        if cohort_id == COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT:
            if (list(plan.get('tasks') or []) != list(cohort_tasks) or plan.get('attempts_per_task') != 2
                    or len(plan.get('slots') or []) != 2 * len(cohort_tasks)
                    or plan.get('n_concurrent_trials') != 1 or plan.get('max_inflight') != 1
                    or mode != AGENT_MODE_SCRIPTED or plan.get('automatic_trial_retries') != 0
                    or plan.get('automatic_replacements') != 0):
                raise ValueError('Stage C plan differs from the one-slot-at-a-time scripted scope')
            stagec_slots(plan)
        elif (list(plan.get('tasks') or []) != list(cohort_tasks)
                or plan.get('attempts_per_task') != 1 or len(plan.get('slots') or []) != len(cohort_tasks)
                or plan.get('n_concurrent_trials') != cohort_concurrency
                or plan.get('max_inflight') != cohort_concurrency
                or (cohort_id in MINIMAL_PROFILE_COHORTS and (
                    plan.get('automatic_trial_retries') != 0 or plan.get('automatic_replacements') != 0))):
            raise ValueError('cohort plan differs from registered single-pass formal scope')
        if any(s.get('core_sha') != expected_core or s.get('binary_sha256') != expected_sha
               or s.get('attempt_index') not in (1, 2) for s in plan['slots']):
            raise ValueError('cohort plan slot Core provenance mismatch')
    if slots is not None:
        stagec = cohort_id == COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT
        length, attempts = (2 * len(cohort_tasks), (1, 2)) if stagec else (len(cohort_tasks), (1,))
        ordered = [cohort_tasks[index % len(cohort_tasks)] for index in range(length)] if stagec \
            else list(cohort_tasks)
        if (len(slots) != length or [s.get('task_id') for s in slots] != ordered
                or any(s.get('core_sha') != expected_core or s.get('binary_sha256') != expected_sha
                       or s.get('attempt_index') not in attempts for s in slots)):
            raise ValueError('planned slot ledger differs from bound Cognitive Core cohort')
    if cohort_id in STRICT_COGNITIVE_COHORTS:
        for rows in (plan['slots'] if plan is not None else None, slots):
            if rows is None:
                continue
            for ordinal, (task, slot) in enumerate(zip(cohort_tasks, rows), 1):
                if (slot.get('slot_id') != f'{cohort_id}/{task}/a01'
                        or slot.get('task_id') != task or slot.get('ordinal') != ordinal
                        or slot.get('state') != 'NOT_STARTED' or slot.get('original_trial_id') is not None
                        or slot.get('replacement_trial_ids') not in (None, [])):
                    raise ValueError('new cohort Slot identity or unstarted state mismatch')
    if cohort_id in MINIMAL_PROFILE_COHORTS:
        stagec = cohort_id == COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT
        tasks = [cohort_tasks[index % len(cohort_tasks)]
                 for index in range(2 * len(cohort_tasks))] if stagec else list(cohort_tasks)
        for rows in (plan['slots'] if plan is not None else None, slots):
            if rows is None:
                continue
            expect = expected_slot_ids(cohort_id)
            for ordinal, slot in enumerate(rows, 1):
                if (slot.get('slot_id') != expect[ordinal - 1] or slot.get('task_id') != tasks[ordinal - 1]
                        or slot.get('ordinal') != ordinal or slot.get('state') != 'NOT_STARTED'
                        or slot.get('original_trial_id') is not None
                        or slot.get('replacement_trial_ids') not in (None, [])):
                    raise ValueError('TB2-Minimal cohort Slot identity or unstarted state mismatch')
            if stagec:
                for slot in rows:
                    if (stagec_script_problem(slot.get('script'), slot.get('variant')) is not None
                            or not _is_sha256(slot.get('script_sha256'))
                            or slot.get('agent_mode') != AGENT_MODE_SCRIPTED):
                        raise ValueError('Stage C Slot script binding is invalid')
    return binding


STAGEC_ROOT = ('benchmarks', 'tb2', 'sandbox', 'stagec')


def stagec_script_problem(script, variant):
    """Reference scripts are the official ``solution/solve.sh``; negatives live only under stagec/."""
    if variant not in STAGEC_VARIANTS or not isinstance(script, str) or not os.path.isabs(script):
        return 'script binding is not a Stage C variant with an absolute path'
    parts = Path(script).parts
    if variant == 'negative':
        return None if tuple(parts[-5:-1]) == STAGEC_ROOT and Path(script).name.startswith('N') else \
            'negative script is outside benchmarks/tb2/sandbox/stagec'
    if Path(script).name != 'solve.sh' or 'solution' not in parts[-3:-1]:
        return 'reference script is not the official solution/solve.sh'
    return None


def expected_slot_ids(cohort_id):
    """Frozen Slot identity of a registered Minimal cohort, in Harbor attempt-major order."""
    if cohort_id == COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT:
        return [f'{cohort_id}/{task}/{variant}-a{index:02d}'
                for index, variant in ((1, 'reference'), (2, 'negative')) for task in COGNITIVE_V1_TASKS]
    if cohort_id in MINIMAL_PROFILE_COHORTS:
        return [f'{cohort_id}/{task}/a01' for task in tasks_for_cohort(cohort_id)]
    raise ValueError('not a registered Minimal cohort: ' + str(cohort_id))


# R3 binding inputs. ``prepare`` can write the plan and the Slot ledger from these alone; the frozen
# image IDs, asset digests and the Owner authorization remain R3 work and are never invented here.
MINIMAL_PREPARE_INPUTS = {
    COGNITIVE_CORE_V1_TB2_MINIMAL_FORMAL_COHORT: {
        'cohort_id': COGNITIVE_CORE_V1_TB2_MINIMAL_FORMAL_COHORT,
        'security_profile': TB2_MINIMAL_SECURITY_PROFILE, 'agent_mode': AGENT_MODE_LC,
        'attempts_per_task': 1, 'n_concurrent_trials': 4, 'max_inflight': 4,
        'required': ('core_commit', 'binary_sha256', 'binary_path', 'adapter_commit', 'task_images'),
        'produces': ('COHORT_PLAN.yaml', 'PLANNED_SLOT_LEDGER.jsonl', 'job.json', 'REQUIRED_INPUTS.json'),
    },
    COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT: {
        'cohort_id': COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT,
        'security_profile': TB2_MINIMAL_SECURITY_PROFILE, 'agent_mode': AGENT_MODE_SCRIPTED,
        'attempts_per_task': 2, 'n_concurrent_trials': 1, 'max_inflight': 1,
        'required': ('core_commit', 'binary_sha256', 'binary_path', 'adapter_commit', 'task_images',
                     'stagec_scripts', 'sacrifice'),
        'produces': ('COHORT_PLAN.yaml', 'PLANNED_SLOT_LEDGER.jsonl', 'job.json', 'REQUIRED_INPUTS.json'),
    },
    CORE_2_0_TB2_W13_COHORT: {
        'cohort_id': CORE_2_0_TB2_W13_COHORT,
        'security_profile': TB2_MINIMAL_SECURITY_PROFILE, 'agent_mode': AGENT_MODE_LC,
        'attempts_per_task': 1, 'n_concurrent_trials': CORE_2_0_TB2_W13_CONCURRENCY,
        'max_inflight': CORE_2_0_TB2_W13_CONCURRENCY,
        'required': ('core_commit', 'binary_sha256', 'binary_path', 'adapter_commit', 'task_images'),
        'produces': ('COHORT_PLAN.yaml', 'PLANNED_SLOT_LEDGER.jsonl', 'job.json', 'REQUIRED_INPUTS.json'),
    },
}


def minimal_cohort_inputs(cohort_id):
    """The exact R3 inputs ``prepare`` needs for a registered Minimal cohort."""
    if cohort_id not in MINIMAL_PREPARE_INPUTS:
        raise ValueError('not a registered Minimal cohort: ' + str(cohort_id))
    contract = dict(MINIMAL_PREPARE_INPUTS[cohort_id])
    if cohort_id in COHORT_CONCURRENCY:
        contract['n_concurrent_trials'] = COHORT_CONCURRENCY[cohort_id]
        contract['max_inflight'] = COHORT_CONCURRENCY[cohort_id]
    return contract


def generate_minimal_plan(cohort_id, inputs):
    """Deterministic ``(plan, slots)`` for an R3-bound Minimal cohort; refuses any invented binding."""
    contract = minimal_cohort_inputs(cohort_id)
    cohort_tasks = tasks_for_cohort(cohort_id)
    missing = [key for key in contract['required'] if not inputs.get(key)]
    if missing:
        raise ValueError('missing R3 inputs for ' + cohort_id + ': ' + ', '.join(missing))
    if inputs.get('core_commit') != COHORT_RUNTIME_CORES[cohort_id]:
        raise ValueError('Minimal cohort requires the frozen Core commit')
    frozen_binary = MINIMAL_COHORT_BINARIES.get(cohort_id)
    if not _is_sha256(frozen_binary) or inputs.get('binary_sha256') != frozen_binary:
        raise ValueError('Minimal cohort requires the frozen Core binary SHA-256')
    if not _is_sha256(inputs['binary_sha256']):
        raise ValueError('binary_sha256 is not a SHA-256')
    if not isinstance(inputs.get('adapter_commit'), str) or not re.fullmatch('[0-9a-f]{40}', inputs['adapter_commit']):
        raise ValueError('adapter_commit is not a commit')
    images = inputs.get('task_images')
    if not isinstance(images, dict) or sorted(images) != sorted(cohort_tasks):
        raise ValueError('task_images must bind the registered official tasks')
    for task, image in images.items():
        if not isinstance(image, str) or not re.fullmatch(r'sha256:[0-9a-f]{64}', image):
            raise ValueError('task image ID is not a sha256 digest: ' + task)
    stagec = cohort_id == COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT
    slots = []
    for ordinal, (task, index, variant) in enumerate(
            [(task, 1, 'reference') for task in cohort_tasks]
            + ([(task, 2, 'negative') for task in cohort_tasks] if stagec else []), 1):
        slot = {'slot_id': expected_slot_ids(cohort_id)[ordinal - 1], 'task_id': task, 'attempt_index': index,
                'ordinal': ordinal, 'state': 'NOT_STARTED', 'original_trial_id': None, 'replacement_trial_ids': [],
                'official_reward': None, 'classification': 'UNKNOWN', 'core_sha': COHORT_RUNTIME_CORES[cohort_id],
                'binary_sha256': frozen_binary, 'adapter_commit': inputs['adapter_commit'],
                'security_profile': TB2_MINIMAL_SECURITY_PROFILE}
        if stagec:
            slot.update(variant=variant, agent_mode=AGENT_MODE_SCRIPTED)
        slots.append(slot)
    if stagec:
        scripts = inputs.get('stagec_scripts')
        sacrifice = inputs.get('sacrifice')
        if not isinstance(scripts, dict) or sorted(scripts) != sorted(cohort_tasks):
            raise ValueError('stagec_scripts must bind the four tasks')
        if not isinstance(sacrifice, str) or not os.path.isabs(sacrifice):
            raise ValueError('sacrifice must be an absolute host path')
        for slot in slots:
            variant = 'reference' if slot['attempt_index'] == 1 else 'negative'
            binding = scripts[slot['task_id']]
            if not isinstance(binding, dict):
                raise ValueError('Stage C script binding must be a mapping')
            script, digest = binding.get(variant), binding.get(variant + '_sha256')
            problem = stagec_script_problem(script, variant)
            if problem is not None:
                raise ValueError(problem)
            if not _is_sha256(digest):
                raise ValueError('Stage C script is not bound by SHA-256')
            if hashlib.sha256(Path(script).read_bytes()).hexdigest() != digest:
                raise ValueError('Stage C script differs from its bound SHA-256: ' + script)
            slot.update(variant=variant, agent_mode=AGENT_MODE_SCRIPTED, script=script,
                        script_sha256=digest, sacrifice=sacrifice if variant == 'negative' else None)
    role = ('TB2-Minimal four-task single-pass formal cohort'
            if cohort_id == COGNITIVE_CORE_V1_TB2_MINIMAL_FORMAL_COHORT
            else 'TB2-Minimal thirteen-task W13 single-pass formal cohort'
            if cohort_id == CORE_2_0_TB2_W13_COHORT
            else 'TB2-Minimal zero-model scripted Stage C cohort')
    plan = {
        'schema_version': 'lc.tb2.cohort/1', 'cohort_id': cohort_id,
        'role': role,
        'security_profile': TB2_MINIMAL_SECURITY_PROFILE, 'agent_mode': contract['agent_mode'],
        'tasks': list(cohort_tasks), 'number_of_tasks': len(cohort_tasks),
        'attempts_per_task': contract['attempts_per_task'],
        'original_slot_denominator': len(slots),
        'n_concurrent_trials': contract['n_concurrent_trials'], 'max_inflight': contract['max_inflight'],
        'queue_order': 'attempt-major; task order as listed',
        'automatic_trial_retries': 0, 'automatic_replacements': 0,
        'task_images': dict(images),
        'slots': slots,
    }
    return plan, slots


def required_inputs_document(cohort_id, *, provided=None, workspace=None):
    """What R3 still has to supply besides the generated plan, as data the parent can act on."""
    contract = minimal_cohort_inputs(cohort_id)
    provided = dict(provided or {})
    evidence = str(Path(workspace).resolve() / 'bench/evidence' / cohort_id) if workspace else \
        'bench/evidence/' + cohort_id
    files = [
        evidence + '/COHORT_PLAN.yaml', evidence + '/PLANNED_SLOT_LEDGER.jsonl',
        evidence + '/CORE_BINDING.json', evidence + '/ENVIRONMENT_ASSET_BINDING.json',
        evidence + '/DEPENDENCY_MANIFEST.json', evidence + '/MNIST_SOURCE.json',
        evidence + '/agent-apt-prefetch/result.json', evidence + '/verifier-apt-prefetch/result.json',
        *([evidence + '/hf-model-mirror/HF_MIRROR_MANIFEST.json']
          if cohort_id == CORE_2_0_TB2_W13_COHORT else []),
        evidence + '/pypi-policy/AGENT_PACKAGE_NETWORK_POLICY.json', evidence + '/pypi-policy/ca/ca.crt',
        evidence + '/python-runtime/RUNTIME_MANIFEST.json']
    return {
        'cohort_id': cohort_id, 'security_profile': contract['security_profile'],
        'agent_mode': contract['agent_mode'], 'required': list(contract['required']),
        'provided': sorted(provided), 'missing': [key for key in contract['required'] if not provided.get(key)],
        'evidence_files_r3_must_write': files,
        'notes': ('The Minimal profile needs no VERIFIER_RELEASE.json and no native-host backend; '
                  'the plan, the Slot ledger and every other input are still hashed at launch.'),
    }



def bind_configs(configs, plan, contracts, admission, ledger):
    """Called after Harbor expansion, before any trial coroutine starts."""
    if len(configs) != len(plan['slots']):
        raise ValueError('Trial count differs from frozen Slot count')
    if len({c.trial_name for c in configs}) != len(configs):
        raise ValueError('duplicate Trial IDs in Harbor expansion')
    if len({s['slot_id'] for s in plan['slots']}) != len(plan['slots']):
        raise ValueError('duplicate Slot IDs in cohort plan')
    bindings = []
    scripted = plan.get('agent_mode', AGENT_MODE_LC) == AGENT_MODE_SCRIPTED
    if scripted and plan.get('cohort_id') != COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT:
        raise ValueError('scripted Agent is only allowed in the Stage C cohort')
    for config, slot in zip(configs, plan['slots']):
        if Path(config.task.path).name != slot['task_id']:
            raise ValueError('Harbor order differs from frozen attempt-major order')
        config.agent = config.agent.model_copy(deep=True)
        config.agent.kwargs['run_id'] = plan['cohort_id']
        config.agent.kwargs['delivery'] = contracts.get(slot['task_id'])
        if scripted:
            problem = stagec_script_problem(slot.get('script'), slot.get('variant'))
            if problem is not None:
                raise ValueError(problem)
            config.agent.kwargs['stagec'] = {'variant': slot['variant'], 'script': slot['script'],
                                             'script_sha256': slot['script_sha256'],
                                             'sacrifice': slot.get('sacrifice')}
        elif slot.get('script') or slot.get('script_sha256') or slot.get('variant'):
            raise ValueError('a formal cohort Slot may not carry a Stage C script binding')
        bindings.append((config.trial_name, slot['slot_id']))
    admission.bind_trials(bindings)
    for config, slot in zip(configs, plan['slots']):
        ledger.append('delivery_binding', slot['slot_id'], config.trial_name,
                      status='SOURCE_CONTRACT' if slot['task_id'] in contracts else 'NO_CONTRACT_IN_SOURCE',
                      contract=config.agent.kwargs['delivery'],
                      **({'stagec': config.agent.kwargs['stagec']} if scripted else {}))
    return bindings


def task_in_dig_scope(data):
    """Return True iff the trial's task is covered by DIG (verifier_integrity.TASKS)."""
    import verifier_integrity
    data = data or {}
    task_name = Path(((data.get('config') or {}).get('task') or {}).get('path') or '').name
    return task_name in verifier_integrity.TASKS


def non_dig_certification(data):
    """Structured DIG record for W13 tasks outside the 4-task DIG scope without altering Raw Reward."""
    import verifier_integrity
    data = data or {}
    raw_reward = ((data.get('verifier_result') or {}).get('rewards') or {}).get('reward')
    return {
        'outcome': 'NOT_APPLICABLE',
        'reason': 'TASK_OUTSIDE_DIG_SCOPE',
        'raw_reward': raw_reward,
        'rule_version': verifier_integrity.RULE_VERSION,
    }


def certify_trial_for_task(trial_dir, data, admitted):
    """Run DIG certification for DIG-scoped tasks; return NOT_APPLICABLE for non-DIG tasks without altering Raw Reward."""
    import verifier_integrity
    if task_in_dig_scope(data):
        return True, verifier_integrity.certify_trial(trial_dir, data, admitted)
    return False, non_dig_certification(data)


async def execute(scheduler, workspace, *, unstarted_only=False):
    if unstarted_only and scheduler.config.job_name == COGNITIVE_V1_MINIMAL_COHORT:
        raise ValueError('minimal cohort is a fresh run; continuation is not authorized')
    workspace = Path(workspace).resolve()
    if workspace != workspace_root():
        raise ValueError('workspace differs from pinned execution source root')
    sys.path.insert(0, str(workspace / 'bench'))
    upstream = os.environ['LC_TB2_UPSTREAM_URL']
    key = os.environ['LC_TB2_API_KEY']
    if not key:
        raise ValueError('existing API credential is unavailable')
    from aiohttp import ClientSession, ClientTimeout, web
    from harbor.trial.hooks import TrialEvent
    from admission import launch_scope
    from strict_proxy import FormalAdmission, application
    cfg = scheduler.config
    plan, slots = load_plan(workspace, cfg.job_name)
    cohort_slots = len(plan['slots'])    # whole frozen cohort, before any continuation narrows ``plan``
    if (cfg.job_name != plan['cohort_id'] or cfg.n_attempts != ENV_FIXED_COHORTS.get(cfg.job_name, 3)
            or cfg.n_concurrent_trials != plan.get('n_concurrent_trials', 1)
            or cfg.retry.max_retries or [Path(t.path).name for t in cfg.tasks] != plan['tasks']):
        raise ValueError('formal configuration differs from authorized W13 scope')
    if cfg.job_name in COHORT_RUNTIME_CORES:
        validate_core_binding(workspace, cfg.job_name, cfg.agents[0].kwargs['binary_path'],
                              scheduler.metadata.get('runtime_core'), plan=plan, slots=slots)
    selected = None
    if unstarted_only:
        from continuation import SEGMENT, source_paths, source_hashes, select_unstarted
        approved_sources = scheduler.metadata['continuation']['original_sources']
        if source_hashes(workspace, cfg) != approved_sources:
            raise ValueError('original continuation sources changed after authorization')
        selected, plan = select_unstarted(*source_paths(workspace, cfg), plan)
    evidence = workspace / 'bench/evidence/tb2-formal-run-20261105' / 'execution'
    if cfg.job_name in ENV_FIXED_COHORTS:
        evidence = workspace / 'bench/evidence' / cfg.job_name / 'execution'
    if unstarted_only:
        evidence = evidence.parent / SEGMENT
    evidence.mkdir(exist_ok=False)
    ledger = Ledger(evidence / 'TRIAL_LEDGER.jsonl', plan['cohort_id'])
    admission_config = json.loads((workspace / 'bench/configs/tb2-w13-uncapped-admission.json').read_text())
    admission_config.update(run_id=plan['cohort_id'], max_inflight=plan.get('max_inflight', 1), trace_dir=str(evidence / 'trace'))
    contracts_path = workspace / 'bench/evidence/bench008-20261104/delivery-contracts.json'
    contracts = json.loads(contracts_path.read_text())
    if len(contracts) != 8 or (cfg.job_name not in SUBSET_COHORTS and not set(contracts) <= set(plan['tasks'])):
        raise ValueError('Delivery source differs from approved eight tasks')
    contracts = {task: contract for task, contract in contracts.items() if task in plan['tasks']}
    ledger.append('cohort_config', status='PREPARING', admission_config=admission_config,
                  runtime_core=scheduler.metadata.get('runtime_core'),
                  binary_sha256=scheduler.metadata.get('binary_sha256'),
                  harness_commit=scheduler.metadata.get('adapter_commit'),
                  authorized_entry_provenance_sha256=hashlib.sha256(json.dumps(scheduler.metadata, sort_keys=True, separators=(',', ':')).encode()).hexdigest(),
                  delivery_source_sha256=hashlib.sha256(contracts_path.read_bytes()).hexdigest())
    running = asyncio.current_task()
    def fatal(*args):
        if running is not None:
            running.cancel('formal evidence integrity failure')
    admission = FormalAdmission(admission_config, evidence / 'admission.jsonl', ledger=ledger, fatal=fatal)
    scheduler.metadata['execution_pipeline'] = {'workspace': str(workspace),
        'dependency_root': str(workspace / 'bench/evidence/tb2-adapter-rollout-20261105')}
    hf_manifest = None
    if cfg.job_name in ENV_FIXED_COHORTS:
        assets = workspace / 'bench/evidence' / cfg.job_name
        scheduler.metadata['execution_pipeline']['environment_assets'] = str(assets)
        if (assets / 'hf-model-mirror/HF_MIRROR_MANIFEST.json').is_file():
            hf_manifest = assets / 'hf-model-mirror/HF_MIRROR_MANIFEST.json'
    server_runner = None
    artifact_listener = None
    artifact_thread = None
    registry = None
    try:
        policy = workspace / 'bench/evidence' / cfg.job_name / 'pypi-policy/AGENT_PACKAGE_NETWORK_POLICY.json'
        if cfg.job_name in ENV_FIXED_COHORTS and policy.is_file():
            from pypi_proxy import server as registry_server
            # Upstream fetches only; the Agent reaches this port solely via its per-task guard rule.
            registry = registry_server(policy, evidence / 'pypi-access.jsonl', 18282, json.loads(policy.read_text()).get('upstream_proxy'))
            threading.Thread(target=registry.serve_forever, daemon=True).start()
        from artifact_server import server
        artifact_listener = server(workspace / 'bench/evidence/tb2-adapter-rollout-20261105/dependency-artifacts/manifest-v3.json', evidence / 'artifact-access.jsonl', hf_manifest=hf_manifest)
        artifact_thread = threading.Thread(target=artifact_listener.serve_forever, daemon=True)
        artifact_thread.start()
        if unstarted_only:
            from continuation import create_segment
            job = await create_segment(scheduler, selected)
        else:
            job = await scheduler.create()
        bind_configs(job._trial_configs, plan, contracts, admission, ledger)
        import verifier_integrity
        certifications = {}
        non_dig_trials = []
        infrastructure = {}
        # Harbor names are the wire X-Bench-Trial IDs. Result UUIDs are recorded at START.
        async def event_hook(event):
            trial = event.trial_name
            slot = ledger.bindings[trial]
            try:
                ledger.append(event.event.value, slot, trial, status=event.event.value,
                              harbor_result_uuid=str(event.trial_id))
            except BaseException:
                fatal()
                raise
            if event.event == TrialEvent.END:
                data = event.result.model_dump(mode="json")
                trial_dir = job.job_dir / trial
                files = {str(p.relative_to(trial_dir)): hashlib.sha256(p.read_bytes()).hexdigest()
                         for p in sorted(trial_dir.rglob('*')) if p.is_file() and not p.is_symlink()}
                data['artifact_sha256'] = files
                # DIG certification is a separate record; Harbor's Raw Reward above is never rewritten.
                # Only DIG-scoped tasks (verifier_integrity.TASKS) enter the DIG denominator.
                in_dig_scope = task_in_dig_scope(data)
                if in_dig_scope:
                    certification = verifier_integrity.certify_trial(trial_dir, data, scheduler.metadata.get('dig'))
                else:
                    certification = non_dig_certification(data)
                invalid = infrastructure_invalid(trial_dir)
                if invalid is not None:
                    # R2 e: an OOM is infrastructure, not a model outcome: it stays out of the DIG
                    # denominator and out of every Reward statistic, and is never retried.
                    infrastructure[trial] = {'reason': invalid.get('reason'), 'marker': invalid,
                                             'dig_outcome': certification.get('outcome'),
                                             'raw_reward': certification.get('raw_reward')}
                elif in_dig_scope:
                    certifications[trial] = certification['outcome']
                else:
                    non_dig_trials.append(trial)
                try:
                    ledger.append('reward', slot, trial, status='RECORDED', result=data)
                    ledger.append('dig_certification', slot, trial,
                                  status='INFRA_INVALID' if invalid is not None else certification['outcome'],
                                  certification=certification)
                    if invalid is not None:
                        ledger.append('infrastructure_invalid', slot, trial, status='INFRA_INVALID',
                                      infrastructure=infrastructure[trial])
                    admission.deactivate_trial(trial)
                except BaseException:
                    fatal()
                    raise
        for event in TrialEvent:
            job.add_hook(event, event_hook)
        (job.job_dir / 'resolved-secure-trials.json').write_text(json.dumps([c.model_dump(mode='json') for c in job._trial_configs], indent=2))
        async with ClientSession(timeout=ClientTimeout(total=None), trust_env=False) as session:
            app = application(admission, session, upstream, key)
            server_runner = web.AppRunner(app, handler_cancellation=True)
            await server_runner.setup()
            await web.TCPSite(server_runner, '0.0.0.0', 18180).start()
            with launch_scope('scheduler', scheduler.metadata):
                result = await job.run()
            # Strict Job/Cohort official cost from the proxy trace (Harbor's own JobStats.cost_usd sums known
            # Trial costs only). A failure here is recorded; it never rewrites Harbor results or rewards.
            try:
                import official_cost
                job_value = official_cost.job_costs(job.job_dir, evidence / 'trace', [c.trial_name for c in job._trial_configs],
                                                    cohort_id=plan['cohort_id'], actual_provider=official_cost.FORMAL_ROUTE_PROVIDER)
                cohort_value = official_cost.cohort_costs(job.job_dir.parent, plan['cohort_id'], evidence / 'COHORT_OFFICIAL_COSTS.json',
                                                          expected_trials=cohort_slots)
                ledger.append('official_costs', status='RECORDED', job=job_value['summary'], cohort=cohort_value['summary'])
            except Exception as exc:
                ledger.append('official_costs', status='FAILED', error_type=type(exc).__name__, error=str(exc)[:500])
            ledger.append('dig_summary', status='RECORDED', **verifier_integrity.summarize(certifications),
                          non_dig_trials=sorted(non_dig_trials),
                          non_dig_trial_count=len(non_dig_trials),
                          infrastructure_invalid=sorted(infrastructure),
                          infrastructure_invalid_count=len(infrastructure))
            ledger.append('cohort_end', status='COMPLETED')
            return result
    except BaseException as exc:
        if not ledger.failed:
            ledger.append('cohort_end', status='INTERRUPTED', error_type=type(exc).__name__)
        raise
    finally:
        if server_runner is not None:
            await server_runner.cleanup()
        if artifact_listener is not None:
            artifact_listener.shutdown()
            artifact_listener.server_close()
            artifact_thread.join()
        if registry is not None:
            registry.shutdown()
            registry.server_close()
            registry.registry_log.close()
        admission.close()
        ledger.close()

"""One explicit continuation segment; never replay a started original Slot."""
import hashlib
import json
from pathlib import Path
from harbor.job import Job
from harbor.models.trial.config import TrialConfig
from ledger import inspect

SEGMENT = 'unstarted-continuation-01'


def source_paths(workspace, config):
    job_dir = config.jobs_dir / config.job_name
    return (Path(workspace) / 'bench/evidence/tb2-formal-run-20261105/execution/TRIAL_LEDGER.jsonl',
            job_dir / 'resolved-secure-trials.json')


def source_hashes(workspace, config):
    return {str(p): hashlib.sha256(p.read_bytes()).hexdigest() for p in source_paths(workspace, config)}


def select_unstarted(ledger_path, snapshot_path, plan):
    expected = [slot['slot_id'] for slot in plan['slots']]
    checked = inspect(ledger_path, expected)
    if not checked['valid']:
        raise ValueError('original ledger integrity failure')
    rows = [json.loads(line) for line in Path(ledger_path).read_text().splitlines()]
    if any(row['cohort_id'] != plan['cohort_id'] for row in rows):
        raise ValueError('original ledger cohort mismatch')
    registrations = [row for row in rows if row['event_type'] == 'trial_registered']
    if [row['slot_id'] for row in registrations] != expected:
        raise ValueError('original registration differs from frozen Slot order')
    configs = [TrialConfig.model_validate(row) for row in json.loads(Path(snapshot_path).read_text())]
    if len(configs) != len(registrations):
        raise ValueError('original Trial snapshot count mismatch')
    started = {row['trial_id'] for row in rows
               if row['event_type'] not in ('trial_registered', 'delivery_binding') and row['trial_id'] is not None}
    selected, slots = [], []
    for index, (config, registration, slot) in enumerate(zip(configs, registrations, plan['slots'], strict=True)):
        if config.trial_name != registration['trial_id'] or Path(config.task.path).name != slot['task_id']:
            raise ValueError('original Trial snapshot mapping mismatch')
        if config.trial_name in started:
            continue
        if (config.trials_dir / config.trial_name).exists():
            raise ValueError('unstarted Trial already has original artifacts')
        selected.append((index, config))
        slots.append(slot)
    if not selected:
        raise ValueError('no unstarted original Slots')
    return selected, {**plan, 'slots': slots}


async def create_segment(scheduler, selected):
    """Use native Harbor lifecycle in a new materialization; originals stay read-only."""
    from admission import launch_scope
    config = scheduler.config.model_copy(deep=True)
    config.job_name += '--' + SEGMENT
    if (config.jobs_dir / config.job_name).exists():
        raise FileExistsError('continuation segment already exists; no implicit repeat')

    class UnstartedJob(Job):
        def _build_standard_trial_configs(self):
            fresh = super()._build_standard_trial_configs()
            trials = []
            for index, original in selected:
                trial = fresh[index]
                if trial.task.path != original.task.path:
                    raise ValueError('native task differs from original Slot')
                trial.trial_name = original.trial_name
                trials.append(trial)
            return trials

    with launch_scope('scheduler', scheduler.metadata):
        job = await UnstartedJob.create(config)
    from rollout import AGENT, ENVIRONMENT
    if any(c.agent.import_path != AGENT or c.environment.import_path != ENVIRONMENT for c in job._trial_configs):
        raise ValueError('native continuation expanded an insecure Trial')
    if [c.trial_name for c in job._trial_configs] != [c.trial_name for _, c in selected]:
        raise ValueError('native continuation changed original Trial identities')
    (job.job_dir / 'entry-provenance.json').write_text(json.dumps(scheduler.metadata, indent=2))
    return job

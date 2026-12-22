"""Canonical future TB2 scheduler; no legacy fallback and no implicit paid run."""
import argparse
import hashlib
import importlib
import json
from pathlib import Path
import subprocess
import sys

from harbor.job import Job
from harbor.models.job.config import JobConfig
from admission import launch_scope
from configure import configure
from verifier_policy import binding as verifier_policy_binding
from pipeline import (
    COHORT_CONCURRENCY,
    COHORT_RUNTIME_CORES,
    COGNITIVE_CORE_V1_TB2_MINIMAL_FORMAL_COHORT,
    COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT,
    COGNITIVE_V1_FORMAL_COHORT,
    COGNITIVE_V1_MINIMAL_COHORT,
    COGNITIVE_V1_SOL_COHORT,
    COGNITIVE_V1_TASKS,
    CORE_2_0_TB2_W13_COHORT,
    ENV_FIXED_COHORTS,
    MINIMAL_PROFILE_COHORTS,
    STRICT_COGNITIVE_COHORTS,
    W13_TASKS,
    concurrency_for_cohort,
    runtime_core_for_cohort,
    load_plan,
    tasks_for_cohort,
    validate_core_binding,
    workspace_root,
)
from verifier_release import load_release

HERE=Path(__file__).resolve().parent
ROOT=HERE.parents[2]
AGENT='benchmark_agent:LcxBenchmark'
SCRIPTED_AGENT='scripted_stagec_agent:ScriptedStageC'
ENVIRONMENT='secure_docker:SecureDocker'
# Harbor expands attempt-major, so Stage C runs one reference and one negative Slot per task.
CONCURRENCY = COHORT_CONCURRENCY


def expected_agent(cohort_id):
    return SCRIPTED_AGENT if cohort_id == COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT else AGENT


def sha(path):
    return hashlib.sha256(Path(path).read_bytes()).hexdigest()


def provenance(binary, *, cohort_id=None):
    if Path(sys.argv[0]).resolve()!=HERE/'entry.py':
        raise RuntimeError('new TB2 cohorts must use the activated default entry')
    runtime_core = runtime_core_for_cohort(cohort_id)
    import benchmark_agent
    import secure_docker
    import verifier_integrity
    for module_name,expected in [('benchmark_agent',HERE.parent/'adapters/benchmark_agent.py'),
            ('bench005_agent',HERE.parent/'adapters/bench005_agent.py'),
            ('bench002_agent',HERE.parent/'adapters/bench002_agent.py'),
            ('lcx_agent',HERE.parent/'adapters/lcx_agent.py'),
            ('scripted_stagec_agent',HERE.parent/'adapters/scripted_stagec_agent.py'),
            ('minimal_probe',HERE/'minimal_probe.py'),
            ('secure_docker',HERE/'secure_docker.py'),('configure',HERE/'configure.py'),('admission',HERE/'admission.py'),
            ('verifier_policy',HERE/'verifier_policy.py'),('verifier_observability',HERE/'verifier_observability.py'),
            *[(name, HERE/(name + '.py')) for name in
              ('verifier_backend', 'verifier_probe_control', 'verifier_release', 'verifier_targets')]]:
        if Path(importlib.import_module(module_name).__file__).resolve()!=expected:
            raise RuntimeError('shadowed future adapter component: '+module_name)
    commit=subprocess.run(['git','rev-parse','HEAD'],cwd=ROOT,check=True,capture_output=True,text=True).stdout.strip()
    files=[HERE/name for name in ('guard.sh','secure_docker.py','admission.py','configure.py','rollout.py')]
    files.extend(HERE/name for name in ('verifier_policy.py', 'verifier_observability.py', 'verifier_probe_control.py'))
    files.extend(HERE/'verifier_probe'/name for name in ('Dockerfile', 'go.mod', 'main.go', 'authorize_production.go', 'tcp_linux.go'))
    files += [HERE.parent/'adapters'/name for name in ('benchmark_agent.py','bench005_agent.py','bench002_agent.py',
                                                      'lcx_agent.py','scripted_stagec_agent.py')]
    files.append(HERE.parent/'configs/tb2-w13-uncapped-admission.json')
    files.extend([HERE/'entry.py',HERE/'activate.py'])
    files.extend(HERE/name for name in ('pipeline.py', 'ledger.py', 'strict_proxy.py', 'dependencies.py'))
    # DIG lc-tb2-dig/2.2: gate code and its frozen inputs (the sanitize tree only once generated, LIVE-19).
    files.extend(HERE/name for name in ('verifier_integrity.py', 'verifier-write-manifest.json',
                                        'verifier-deb-filelists.json', 'sanitize-d6987af-tree.json')
                 if name != 'sanitize-d6987af-tree.json' or (HERE/name).is_file())
    files.extend(HERE/name for name in ('verifier_release.py', 'verifier_targets.py', 'stage_c_wp1_adapter.py',
                                        'verifier_backend.py', 'verifier_getgen.py'))
    files.extend([HERE/'verifier_probe'/'production_targets.json', HERE/'verifier_probe'/'authorize_loopback.go'])
    files.append(HERE/'artifact_server.py')
    files.append(HERE/'pypi_proxy.py')
    files.extend([HERE/'official_cost.py', HERE/'cache_usage.py', HERE/'model_prices.json'])
    # Exactly the evidence files the registry lists (and hash-checks), not whatever else sits in price_evidence/.
    files.extend(sorted({HERE/source['evidence_path'] for entry in json.loads((HERE/'model_prices.json').read_text())['entries']
                         for source in entry['price_sources']}))
    files.append(HERE/'continuation.py')
    files.append(HERE/'environment_assets.py')
    workspace = workspace_root(ROOT)
    external = {str(workspace/'bench'/name): sha(workspace/'bench'/name)
                for name in ('bench002_proxy.py', 'trace_capture.py')}
    toplevel=subprocess.run(['git','rev-parse','--show-toplevel'],cwd=ROOT,check=True,capture_output=True,text=True).stdout.strip()
    if Path(toplevel).resolve()!=ROOT:
        raise RuntimeError('entry is not bound to expected Core worktree')
    return {'entry':str(Path(sys.argv[0]).resolve()),'invoked_entry':str(Path(sys.argv[0]).absolute()),'rollout_path':str(Path(__file__).resolve()),'adapter':AGENT,'environment':ENVIRONMENT,'adapter_commit':commit,
        'runtime_core':runtime_core,'binary_path':str(Path(binary).resolve()),'binary_sha256':sha(binary),
        'adapter_version':sha(benchmark_agent.__file__),'sandbox_policy_sha256':sha(HERE/'guard.sh'),
        'environment_sha256':sha(HERE/'secure_docker.py'),
        'verifier_policy': verifier_policy_binding(),
        'external_sources': external,
        # DIG identity every Trial record must match at certification (R2IR-B-F4); the sanitize tree is
        # bound as None while it is not generated (LIVE-19) and any later file then fails closed.
        'dig': verifier_integrity.admission_binding(),
        'sources':{str(p.relative_to(ROOT)):sha(p) for p in files},
        **({'cohort_id': cohort_id} if cohort_id in STRICT_COGNITIVE_COHORTS
           or cohort_id in MINIMAL_PROFILE_COHORTS else {})}

def validate_config(config):
    expected = expected_agent(config.job_name)
    if len(config.agents)!=1 or config.agents[0].import_path!=expected:
        raise ValueError('new TB2 refuses historical/alternate Runner or Agent')
    if config.environment.import_path!=ENVIRONMENT:
        raise ValueError('new TB2 requires secure Docker environment')
    if config.environment.mounts or config.environment.extra_docker_compose or config.environment.kwargs!={'model_port':18180,'artifact_port':18281}:
        raise ValueError('unsupported sandbox override')
    if config.source_jobs or config.datasets or config.is_regrade:
        raise ValueError('new TB2 cannot resume/regrade or load unvalidated dataset routes')
    if config.n_attempts<1 or config.n_concurrent_trials<1:
        raise ValueError('invalid bounded cohort')
    if config.retry.max_retries or config.user_agent is not None or config.install_only:
        raise ValueError('new TB2 forbids implicit retry or alternate execution bridge')
    agent=config.agents[0]
    if agent.name is not None or agent.env or agent.load_trajectory or agent.resume_trajectory:
        raise ValueError('alternate agent dispatch/environment/replay forbidden')
    if not agent.kwargs.get('binary_path'):
        raise ValueError('pinned Core binary_path required')
    if config.environment.env or config.environment.extra_allowed_hosts or config.environment.force_build:
        raise ValueError('sandbox environment/build/network override forbidden')
    return config


def validate_minimal_slot_bindings(slots, plan, release, job_hash, assets_hash, policy_hash):
    expected = {'adapter_commit': release['harness_commit'],
                'helper_binary_sha256': release['helper_binary_sha256'], 'helper_image_digest': release['image_digest'],
                'helper_target_manifest_sha256': release['targets_sha256'], 'job_config_sha256': job_hash,
                'environment_asset_sha256': assets_hash, 'verifier_policy_projection_sha256': policy_hash}
    if (plan.get('automatic_trial_retries') != 0 or plan.get('automatic_replacements') != 0
            or any(any(row.get(k) != v for k, v in expected.items()) or 'entry_provenance_sha256' in row for row in slots)):
        raise ValueError('minimal cohort Slot release, assets, policy or exact job binding mismatch')


def validate_minimal_profile_slots(slots, plan, job_hash):
    """R2 a/f: every Slot of a TB2-Minimal cohort carries the admitted profile and no foreign binding."""
    profile = plan.get('security_profile')
    if profile != 'tb2-minimal' or plan.get('automatic_trial_retries') != 0 or plan.get('automatic_replacements') != 0:
        raise ValueError('Minimal cohort plan is not the authorized profile scope')
    for row in slots:
        if any(row.get(key) not in (None, profile) for key in ('security_profile',)) or 'entry_provenance_sha256' in row:
            raise ValueError('Minimal-profile Slot binding mismatch')
        if row.get('security_profile') != profile:
            raise ValueError('Minimal-profile Slot is not bound to the cohort profile')
    return True


class SecureScheduler:
    def __init__(self, source, *, workspace=None):
        self.config=validate_config(JobConfig.model_validate(configure(source)))
        self.metadata=provenance(self.config.agents[0].kwargs['binary_path'], cohort_id=self.config.job_name)
        self.metadata['task_images']=[]
        ws = Path(workspace).resolve() if workspace else workspace_root(ROOT)
        if self.config.job_name == COGNITIVE_V1_MINIMAL_COHORT:
            self.metadata['verifier_release'] = load_release(ws, self.config.job_name, self.metadata)
        import tomllib
        for task in self.config.tasks:
            spec=tomllib.loads((Path(task.path)/'task.toml').read_text())['environment']
            image=spec['docker_image']
            inspected=subprocess.run(['docker','image','inspect',image],capture_output=True,text=True,check=True)
            actual=json.loads(inspected.stdout)[0]
            self.metadata['task_images'].append({'task':Path(task.path).name,'configured_image':image,
                'image_id':actual['Id'],'repo_digests':actual.get('RepoDigests',[]),
                'architecture':actual['Architecture']})
        root = ws / 'bench/evidence' / self.config.job_name
        names = {'tb2-w13-envfixed-r2-20261105': ('COHORT_PLAN.yaml', 'PLANNED_SLOT_LEDGER.jsonl', 'DEPENDENCY_MANIFEST.json',
                     'MNIST_SOURCE.json', 'agent-apt-prefetch/result.json'),
                 'tb2-w13-singlepass-r3-20261106': ('COHORT_PLAN.yaml', 'PLANNED_SLOT_LEDGER.jsonl', 'DEPENDENCY_MANIFEST.json',
                     'MNIST_SOURCE.json', 'agent-apt-prefetch/result.json', 'verifier-apt-prefetch/result.json',
                     'hf-model-mirror/HF_MIRROR_MANIFEST.json'),
                 'tb2-targeted-failure-r4-20261106': ('COHORT_PLAN.yaml', 'PLANNED_SLOT_LEDGER.jsonl', 'DEPENDENCY_MANIFEST.json',
                     'MNIST_SOURCE.json', 'agent-apt-prefetch/result.json', 'verifier-apt-prefetch/result.json',
                     'pypi-policy/AGENT_PACKAGE_NETWORK_POLICY.json', 'python-runtime/RUNTIME_MANIFEST.json'),
                 'tb2-pytorch-fair-retest-r4-1-20261106': ('COHORT_PLAN.yaml', 'PLANNED_SLOT_LEDGER.jsonl', 'DEPENDENCY_MANIFEST.json',
                     'MNIST_SOURCE.json', 'agent-apt-prefetch/result.json', 'verifier-apt-prefetch/result.json',
                     'pypi-policy/AGENT_PACKAGE_NETWORK_POLICY.json', 'pypi-policy/ca/ca.crt',
                     'python-runtime/RUNTIME_MANIFEST.json'),
                 COGNITIVE_V1_FORMAL_COHORT: ('CORE_BINDING.json', 'COHORT_PLAN.yaml', 'PLANNED_SLOT_LEDGER.jsonl',
                     'DEPENDENCY_MANIFEST.json', 'MNIST_SOURCE.json', 'agent-apt-prefetch/result.json',
                     'verifier-apt-prefetch/result.json', 'pypi-policy/AGENT_PACKAGE_NETWORK_POLICY.json',
                     'pypi-policy/ca/ca.crt', 'python-runtime/RUNTIME_MANIFEST.json'),
                 COGNITIVE_V1_SOL_COHORT: ('CORE_BINDING.json', 'COHORT_PLAN.yaml', 'PLANNED_SLOT_LEDGER.jsonl',
                     'DEPENDENCY_MANIFEST.json', 'MNIST_SOURCE.json', 'agent-apt-prefetch/result.json',
                     'verifier-apt-prefetch/result.json', 'pypi-policy/AGENT_PACKAGE_NETWORK_POLICY.json',
                     'pypi-policy/ca/ca.crt', 'python-runtime/RUNTIME_MANIFEST.json',
                     'ENVIRONMENT_ASSET_BINDING.json'),
                 COGNITIVE_V1_MINIMAL_COHORT: ('CORE_BINDING.json', 'COHORT_PLAN.yaml', 'PLANNED_SLOT_LEDGER.jsonl',
                     'DEPENDENCY_MANIFEST.json', 'MNIST_SOURCE.json', 'agent-apt-prefetch/result.json',
                     'verifier-apt-prefetch/result.json', 'pypi-policy/AGENT_PACKAGE_NETWORK_POLICY.json',
                     'pypi-policy/ca/ca.crt', 'python-runtime/RUNTIME_MANIFEST.json',
                     'ENVIRONMENT_ASSET_BINDING.json'),
                 # TB2-Minimal cohorts need no VERIFIER_RELEASE.json and no helper image: the Minimal
                 # transition in SecureDocker is the Verifier path.
                 COGNITIVE_CORE_V1_TB2_MINIMAL_FORMAL_COHORT: ('CORE_BINDING.json', 'COHORT_PLAN.yaml',
                     'PLANNED_SLOT_LEDGER.jsonl', 'DEPENDENCY_MANIFEST.json', 'MNIST_SOURCE.json',
                     'agent-apt-prefetch/result.json', 'verifier-apt-prefetch/result.json',
                     'pypi-policy/AGENT_PACKAGE_NETWORK_POLICY.json', 'pypi-policy/ca/ca.crt',
                     'python-runtime/RUNTIME_MANIFEST.json', 'ENVIRONMENT_ASSET_BINDING.json'),
                 COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT: ('CORE_BINDING.json', 'COHORT_PLAN.yaml',
                     'PLANNED_SLOT_LEDGER.jsonl', 'DEPENDENCY_MANIFEST.json', 'MNIST_SOURCE.json',
                     'agent-apt-prefetch/result.json', 'verifier-apt-prefetch/result.json',
                     'pypi-policy/AGENT_PACKAGE_NETWORK_POLICY.json', 'pypi-policy/ca/ca.crt',
                     'python-runtime/RUNTIME_MANIFEST.json', 'ENVIRONMENT_ASSET_BINDING.json'),
                 CORE_2_0_TB2_W13_COHORT: ('CORE_BINDING.json', 'COHORT_PLAN.yaml',
                     'PLANNED_SLOT_LEDGER.jsonl', 'DEPENDENCY_MANIFEST.json', 'MNIST_SOURCE.json',
                     'agent-apt-prefetch/result.json', 'verifier-apt-prefetch/result.json',
                     'hf-model-mirror/HF_MIRROR_MANIFEST.json',
                     'pypi-policy/AGENT_PACKAGE_NETWORK_POLICY.json', 'pypi-policy/ca/ca.crt',
                     'python-runtime/RUNTIME_MANIFEST.json', 'ENVIRONMENT_ASSET_BINDING.json')}.get(self.config.job_name)
        if self.config.job_name in COHORT_RUNTIME_CORES:
            plan, slots = load_plan(ws, self.config.job_name)
            expected_tasks = tasks_for_cohort(self.config.job_name)
            concurrency = concurrency_for_cohort(self.config.job_name)
            if (self.config.n_attempts != ENV_FIXED_COHORTS.get(self.config.job_name)
                    or self.config.n_concurrent_trials != concurrency
                    or [Path(t.path).name for t in self.config.tasks] != list(expected_tasks)):
                raise ValueError('formal configuration differs from authorized cohort scope')
            validate_core_binding(ws, self.config.job_name, self.config.agents[0].kwargs['binary_path'],
                                  self.metadata['runtime_core'], plan=plan, slots=slots)
            if ((self.config.job_name in STRICT_COGNITIVE_COHORTS
                    or self.config.job_name == CORE_2_0_TB2_W13_COHORT)
                    and any(slot.get('adapter_commit') != self.metadata['adapter_commit'] for slot in slots)):
                raise ValueError('new cohort Slot Harness commit mismatch')
            if plan.get('max_inflight') != concurrency:
                raise ValueError('cohort plan concurrency differs from the registered cohort')
        if names:
            self.metadata['environment_inputs'] = {str(root/name):sha(root/name) for name in names}
            consumed = (
                'tb2-adapter-rollout-20261105/dependency-artifacts/manifest-v3.json',
                'tb2-adapter-rollout-20261105/apt-merged/result.json',
                'tb2-formal-baseline-20261105/DEPENDENCY_LOCKS.json',
            )
            self.metadata['environment_inputs'].update({str(ws/'bench/evidence'/name):
                sha(ws/'bench/evidence'/name) for name in consumed})
            if (self.config.job_name in STRICT_COGNITIVE_COHORTS
                    or self.config.job_name == CORE_2_0_TB2_W13_COHORT):
                assets = json.loads((root/'ENVIRONMENT_ASSET_BINDING.json').read_text())
                if assets.get('cohort_id') != self.config.job_name or not isinstance(assets.get('files'), dict):
                    raise ValueError('new cohort environment asset binding mismatch')
                for filename, expected_hash in assets['files'].items():
                    if sha(filename) != expected_hash:
                        raise ValueError('new cohort environment asset SHA-256 mismatch: ' + filename)
                self.metadata['environment_inputs'].update(assets['files'])
            if self.config.job_name in MINIMAL_PROFILE_COHORTS:
                validate_minimal_profile_slots(slots, plan, sha_json(self.config.model_dump(mode='json')))
                inspected_images = {row['task']: row['image_id'] for row in self.metadata['task_images']}
                if plan.get('task_images') != inspected_images:
                    raise ValueError('Minimal cohort plan task_images differ from inspected local images')
            if self.config.job_name == COGNITIVE_V1_MINIMAL_COHORT:
                release = self.metadata['verifier_release']
                validate_minimal_slot_bindings(
                    slots, plan, release, sha_json(self.config.model_dump(mode='json')),
                    self.metadata['environment_inputs'][str(root/'ENVIRONMENT_ASSET_BINDING.json')],
                    self.metadata['verifier_policy']['policy_projection_sha256'])
                self.metadata['environment_inputs'].update({
                    str(root/'VERIFIER_RELEASE.json'): release['release_sha256'],
                    release['helper_binary']: release['helper_binary_sha256'],
                    release['build_manifest']: release['build_manifest_sha256'],
                    release['targets']: release['targets_sha256'],
                    str(HERE/'verifier_probe'/'Dockerfile'): release['dockerfile_sha256'],
                })

    async def create(self):
        validate_config(self.config)
        if (self.config.jobs_dir/self.config.job_name).exists():
            raise FileExistsError('new cohort cannot resume an existing Job ID')
        with launch_scope('scheduler',self.metadata):
            job=await Job.create(self.config)
        expected = expected_agent(self.config.job_name)
        for trial in job._trial_configs:
            if trial.agent.import_path!=expected or trial.environment.import_path!=ENVIRONMENT:
                raise RuntimeError('native scheduler expanded an insecure trial')
        if len({t.trial_name for t in job._trial_configs}) != len(job._trial_configs):
            raise RuntimeError('native scheduler expanded duplicate Trial IDs')
        if self.config.job_name in COHORT_RUNTIME_CORES:
            expected_tasks = tasks_for_cohort(self.config.job_name)
            expected_trials = len(expected_tasks)
            if self.config.job_name == COGNITIVE_CORE_V1_TB2_MINIMAL_STAGEC_COHORT:
                expected_trials = 2 * len(expected_tasks)
            if (len(job._trial_configs) != expected_trials
                    or [Path(t.task.path).name for t in job._trial_configs]
                    != [expected_tasks[i % len(expected_tasks)] for i in range(expected_trials)]):
                raise RuntimeError('native scheduler expanded unexpected tasks/trials for Cognitive Core cohort')
            # Stage C script bindings come only from the frozen plan, attached by ``pipeline.bind_configs``
            # after this expansion; a Trial that already carries one was injected through the source config.
            if (self.config.job_name in MINIMAL_PROFILE_COHORTS
                    and any('stagec' in trial.agent.kwargs for trial in job._trial_configs)):
                raise RuntimeError('native scheduler expanded a Trial with an unplanned Stage C binding')
        (job.job_dir/'entry-provenance.json').write_text(json.dumps(self.metadata,indent=2))
        (job.job_dir/'resolved-secure-trials.json').write_text(json.dumps([t.model_dump(mode='json') for t in job._trial_configs],indent=2))
        return job

    async def run_authorized(self, authorization, workspace=None, *, unstarted_only=False):
        # A local Owner scope record, not a signing system or self-authorization.
        # This task never creates a valid formal execution authorization.
        if unstarted_only and self.config.job_name == COGNITIVE_V1_MINIMAL_COHORT:
            raise ValueError('minimal cohort is a fresh run; continuation is not authorized')
        if unstarted_only:
            if workspace is None:
                raise ValueError('continuation requires the canonical workspace')
            workspace = Path(workspace).resolve()
            from continuation import source_hashes
            self.metadata['continuation'] = {'mode': 'never-started-only',
                'original_sources': source_hashes(workspace, self.config)}
        if self.config.job_name in COHORT_RUNTIME_CORES:
            if workspace is None:
                raise PermissionError('Cognitive Core cohort requires canonical workspace binding')
            ws = Path(workspace).resolve()
            validate_core_binding(ws, self.config.job_name, self.config.agents[0].kwargs['binary_path'],
                                  self.metadata.get('runtime_core'))
            if (authorization.get('core_commit') != self.metadata.get('runtime_core')
                    or authorization.get('binary_sha256') != self.metadata.get('binary_sha256')):
                raise PermissionError('Owner authorization must bind exact Core commit and binary SHA-256')
            if (self.config.job_name == COGNITIVE_V1_MINIMAL_COHORT
                    and load_release(ws, self.config.job_name, self.metadata) != self.metadata.get('verifier_release')):
                raise PermissionError('verifier release changed after admission')
        for filename, expected_hash in self.metadata.get('environment_inputs', {}).items():
            if sha(filename) != expected_hash:
                raise ValueError('new cohort environment input changed')
        expected=sha_json(self.config.model_dump(mode='json'))
        if (authorization.get('kind')!='formal-tb2-cohort'
                or not authorization.get('owner_decision')
                or authorization.get('job_config_sha256')!=expected
                or authorization.get('entry_provenance_sha256')!=sha_json(self.metadata)):
            raise PermissionError('explicit Owner authorization for this exact future cohort required')
        if workspace is not None:
            from pipeline import execute
            return await execute(self, workspace, unstarted_only=unstarted_only)
        job=await self.create()
        with launch_scope('scheduler',self.metadata):
            return await job.run()

    async def run_environment_acceptance(self):
        # Native Harbor gets ONLY synthetic local acceptance tasks, no official
        # test scripts. Both flags plus synthetic task marker are mandatory.
        if not self.config.verifier.disable:
            raise ValueError('acceptance cannot execute official verifier')
        for task in self.config.tasks:
            if not (Path(task.path)/'.local-sandbox-acceptance').is_file():
                raise ValueError('local scheduler acceptance requires synthetic task')
        job=await self.create()
        with launch_scope('scheduler',self.metadata):
            result=await job.run()
        return job,result


def sha_json(value):
    # Harbor's RetryConfig stores these as sets; dump order varies by process.
    if isinstance(value, dict) and isinstance(value.get('retry'), dict):
        value = {**value, 'retry': dict(value['retry'])}
        for name in ('include_exceptions', 'exclude_exceptions'):
            if value['retry'].get(name) is not None:
                value['retry'][name] = sorted(value['retry'][name])
    return hashlib.sha256(json.dumps(value,sort_keys=True,separators=(',',':')).encode()).hexdigest()


def prepare(source,output):
    cohort = (source or {}).get('job_name') if isinstance(source, dict) else None
    ws = workspace_root(ROOT)
    if cohort in MINIMAL_PROFILE_COHORTS and not (ws/'bench/evidence'/cohort/'COHORT_PLAN.yaml').is_file():
        return prepare_minimal(source, output)
    scheduler=SecureScheduler(source)
    output=Path(output);output.mkdir(parents=True,exist_ok=False)
    (output/'job.json').write_text(scheduler.config.model_dump_json(indent=2))
    (output/'entry-provenance.json').write_text(json.dumps(scheduler.metadata,indent=2))
    (output/'NOT_AUTHORIZED').write_text('Preparation only. This rollout does not authorize formal TB2.\n')


def prepare_minimal(source, output):
    """Write the plan, the Slot ledger, job.json and the exact missing R3 inputs; never a fake binding."""
    from pipeline import (generate_minimal_plan, minimal_cohort_inputs, required_inputs_document)
    cohort = source['job_name']
    contract = minimal_cohort_inputs(cohort)
    inputs = dict(source.get('cohort_inputs') or {})
    config = validate_config(JobConfig.model_validate(configure(source)))
    output = Path(output)
    output.mkdir(parents=True, exist_ok=True)
    if (output/'COHORT_PLAN.yaml').exists() or (output/'REQUIRED_INPUTS.json').exists():
        raise FileExistsError('prepare output already holds a cohort preparation')
    missing = [key for key in contract['required'] if not inputs.get(key)]
    if not missing:
        plan, slots = generate_minimal_plan(cohort, inputs)
        (output/'COHORT_PLAN.yaml').write_text(json.dumps(plan, indent=2))
        (output/'PLANNED_SLOT_LEDGER.jsonl').write_text(''.join(json.dumps(slot) + '\n' for slot in slots))
    (output/'job.json').write_text(config.model_dump_json(indent=2))
    (output/'REQUIRED_INPUTS.json').write_text(json.dumps(
        required_inputs_document(cohort, provided=inputs, workspace=workspace_root(ROOT)), indent=2))
    (output/'NOT_AUTHORIZED').write_text('Preparation only. This rollout does not authorize formal TB2.\n')
    return {'cohort_id': cohort, 'plan_written': not missing, 'missing': missing,
            'produces': list(contract['produces'])}


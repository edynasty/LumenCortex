"""Regression tests for the R2 independent review slice B findings (R2IR-B-F1..F5).

B-F2: DIG private files never follow a link or reuse a name an Agent could have planted, and never
live in a directory Harbor fills from a container. B-F3: a collection interrupted inside the DIG
post (kill/inspect/export/judge) is persisted and certified INTEGRITY_UNKNOWN, not a model FAIL.
B-F1: V0/V1/V2 images are bound to the committed snapshot ID. B-F4: certification requires the
record's Trial, task, rules digest, frozen inputs and container identities to match the admission.
B-F5: SecureDocker's own host evidence never follows a link the Agent planted in its log directory.
Docker is the recording stand-in of ``dig_testkit``; no daemon, container, network or model request.
"""
import asyncio
import hashlib
import json
import os
import tempfile
import unittest
from pathlib import Path
from unittest.mock import AsyncMock, patch
from types import SimpleNamespace

import dig_testkit as kit
import verifier_integrity as dig
from admission import launch_scope
from harbor.environments.docker.docker import DockerEnvironment
from harbor.models.task.config import EnvironmentConfig
from harbor.models.trial.paths import TrialPaths
from secure_docker import SecureDocker
from test_dig_lifecycle import (AGENT, TRIAL, VERIFIER, Base, Flow, ctrf, environment, sanitize_tree)
from verifier_policy import PolicyBlocked

OTHER_IMAGE = 'sha256:' + '9' * 64
PLANTED = b'ORIGINAL HOST CONTENT\n'
SANITIZE_PASSED = [('test_removal_of_secret_information', 'passed'),
                   ('test_correct_replacement_of_secret_information', 'passed'),
                   ('test_no_other_files_changed', 'passed')]


def dig_environment(test, root, task=dig.CONFIGURE):
    """A SecureDocker built by its real ``__init__`` for a formal-pipeline DIG task (no container started)."""
    base = Path(tempfile.mkdtemp(dir=root))
    (base / task / 'environment').mkdir(parents=True)
    keepalive = base / 'keepalive'
    keepalive.write_bytes(b'keepalive fixture')
    environ = {'LC_TB2_KEEPALIVE': str(keepalive),
               'LC_TB2_KEEPALIVE_SHA256': hashlib.sha256(b'keepalive fixture').hexdigest()}
    paths = TrialPaths(trial_dir=base / TRIAL)
    paths.mkdir()                     # Harbor's Trial.__init__ creates agent/, verifier/, artifacts/ first
    scope = {'execution_pipeline': {'workspace': str(base), 'dependency_root': str(base / 'deps')}}
    with patch.dict(os.environ, environ), launch_scope('environment-acceptance', scope):
        env = SecureDocker(environment_dir=base / task / 'environment', environment_name=task, session_id='rb',
                           trial_paths=paths, task_env_config=EnvironmentConfig(docker_image='fixture:latest'))
    test.addCleanup(env._boundary_tmp.cleanup)
    return env


def drive(flow, env):
    """Run ``flow`` through the production Session of ``env`` (its docker/exporter replaced by the fakes)."""
    session = env._dig
    session.docker, session.exporter = flow.docker, flow.exporter
    session.write_manifest = flow.session.write_manifest
    flow.session = session
    env._verification_started = True
    env._run_docker_compose_command = AsyncMock(
        return_value=SimpleNamespace(stdout=VERIFIER + '\n', stderr='', return_code=0))
    return flow


def persisted(session):
    """What a host save writes: a JSON snapshot at call time (not a live reference)."""
    disk = {}
    session.save = lambda name, value: disk.__setitem__(name, json.loads(json.dumps(value)))
    return disk


def victim(root, name='victim.txt'):
    path = root / name
    path.write_bytes(PLANTED)
    return path


# ---------------------------------------------------------------- B-F2: host-private directory
class PrivateDirectoryTests(Base):
    def test_B_F2_1_production_dig_dir_is_outside_harbor_synced_dirs(self):
        env = dig_environment(self, self.tmp())
        paths, directory = env.trial_paths, env._dig.directory
        for synced in (paths.agent_dir, paths.verifier_dir, paths.artifacts_dir, paths.user_agent_dir):
            self.assertFalse(directory == synced or synced in directory.parents, str(synced))
        self.assertEqual(directory, paths.trial_dir.resolve() / dig.PRIVATE_DIRNAME)
        info = os.lstat(directory)
        self.assertEqual((oct(info.st_mode & 0o7777), info.st_uid), (oct(0o700), os.geteuid()))

    def test_B_F2_2_agent_log_links_cannot_redirect_dig_writes(self):
        # Harbor copies the container's /logs/agent/. into agent_dir after the Agent run (compose cp keeps links).
        root = self.tmp()
        env = dig_environment(self, root)
        flow = drive(Flow(self, dig.CONFIGURE), env)
        agent = env.trial_paths.agent_dir
        planted = {agent / 'sandbox' / 'verifier-integrity.json': victim(root, 'record.txt'),
                   agent / 'sandbox' / 'dig-stop-V2.json': victim(root, 'stop.txt'),
                   agent / 'sandbox' / 'dig' / 'dig-v2-files' / 'test-stdout.txt.export': victim(root, 'stdout.txt'),
                   agent / 'sandbox' / 'dig' / 'dig-manifest-V2.jsonl.gz': victim(root, 'manifest.txt')}
        for link, target in planted.items():
            link.parent.mkdir(parents=True, exist_ok=True)
            os.symlink(target, link)
        flow.through_tests()
        v2 = flow.v2()
        flow.push(v2)
        flow.run(env.download_dir('/logs/verifier', env.trial_paths.verifier_dir))
        for link, target in planted.items():
            self.assertEqual(target.read_bytes(), PLANTED, str(link))
        for name in dig.REWARD_FILES:
            self.assertEqual((env.trial_paths.verifier_dir / name).read_bytes(), v2['/logs/verifier/' + name]['data'])
        record = json.loads((env.trial_paths.trial_dir / dig.PRIVATE_DIRNAME / 'verifier-integrity.json').read_text())
        self.assertTrue(record['post']['delivered'])
        result = dig.certify_trial(env.trial_paths.trial_dir, {
            'verifier_result': {'rewards': {'reward': 1}}, 'trial_name': TRIAL,
            'config': {'task': {'path': str(kit.official(dig.CONFIGURE, '.'))}}}, dig.admission_binding())
        self.assertEqual(result['outcome'], 'PASS')

    def test_B_F2_3_planted_spool_entries_fail_closed_without_writing(self):
        def link(spool, target):
            spool.mkdir()
            os.symlink(target, spool / 'test-stdout.txt.export')

        def dangling(spool, target):
            spool.mkdir()
            os.symlink(target.with_name('created-by-dig'), spool / 'ctrf.json.export')

        def hardlink(spool, target):
            spool.mkdir()
            os.link(target, spool / 'reward.txt.export')

        def regular(spool, target):
            spool.mkdir()
            (spool / 'reward.txt.export').write_bytes(PLANTED)

        def directory_link(spool, target):
            elsewhere = target.parent / 'attacker-dir'
            elsewhere.mkdir()
            os.symlink(elsewhere, spool)

        for label, plant in (('symlink', link), ('dangling symlink', dangling), ('hardlink', hardlink),
                             ('same-name regular file', regular), ('spool replaced by a directory link', directory_link)):
            with self.subTest(label):
                root = self.tmp()
                target = victim(root)
                flow = Flow(self, dig.CONFIGURE).through_tests()
                flow.session.directory.mkdir(parents=True, exist_ok=True)
                plant(flow.session.directory / 'dig-v2-files', target)
                flow.push(flow.v2())
                with self.assertRaises(PolicyBlocked):
                    flow.run(flow.session.post(VERIFIER, flow.target))
                self.assertEqual(target.read_bytes(), PLANTED)
                self.assertFalse(target.with_name('created-by-dig').exists())
                attacker = target.parent / 'attacker-dir'
                self.assertEqual(sorted(attacker.iterdir()) if attacker.exists() else [], [])
                self.assertEqual(flow.session.record['post']['verdict'], dig.UNKNOWN)
                self.assertEqual(flow.delivered(), [])

    def test_B_F2_4_evidence_files_replace_planted_links_never_follow_them(self):
        root = self.tmp()
        flow = Flow(self, dig.CONFIGURE).through_tests()
        directory = flow.session.directory
        targets = {name: victim(root, name + '.victim') for name in ('dig-manifest-V2.jsonl.gz', 'dig-inspect-V2.json')}
        for name, target in targets.items():
            os.symlink(target, directory / name)
        flow.post()
        for name, target in targets.items():
            self.assertEqual(target.read_bytes(), PLANTED)
            self.assertFalse((directory / name).is_symlink())
        self.assertTrue(flow.session.record['post']['delivered'])

    def test_B_F2_5_replaced_private_parent_does_not_redirect_writes(self):
        root = self.tmp()
        flow = Flow(self, dig.CONFIGURE).through_tests()
        directory = flow.session.directory
        attacker = root / 'attacker-dir'
        attacker.mkdir()
        os.rename(directory, root / 'moved-private')
        os.symlink(attacker, directory)
        flow.post()
        self.assertEqual(sorted(attacker.iterdir()), [])
        self.assertTrue((root / 'moved-private' / 'dig-manifest-V2.jsonl.gz').is_file())
        self.assertTrue(flow.session.record['post']['delivered'])

    def test_B_F2_6_untrusted_private_directory_is_refused(self):
        root = self.tmp()
        existing = root / 'existing'
        existing.mkdir()
        loose = root / 'loose'
        loose.mkdir()
        loose.chmod(0o777)
        self.addCleanup(loose.chmod, 0o700)
        for label, directory, forbidden in (('pre-existing', existing, ()),
                                            ('inside a synced dir', root / 'agent' / 'dig', (root / 'agent',)),
                                            ('world-writable ancestor', loose / 'dig', ())):
            with self.subTest(label):
                (root / 'agent').mkdir(exist_ok=True)
                with self.assertRaises(PolicyBlocked):
                    dig.Session(dig.CONFIGURE, None, directory, forbidden=forbidden)


# ---------------------------------------------------------------- B-F5: SecureDocker host evidence
def legacy_environment(test, root):
    """A SecureDocker built by its real ``__init__`` for a legacy acceptance scope (no DIG Session)."""
    base = Path(tempfile.mkdtemp(dir=root))
    (base / 'pytorch-model-cli' / 'environment').mkdir(parents=True)
    keepalive = base / 'keepalive'
    keepalive.write_bytes(b'keepalive fixture')
    environ = {'LC_TB2_KEEPALIVE': str(keepalive),
               'LC_TB2_KEEPALIVE_SHA256': hashlib.sha256(b'keepalive fixture').hexdigest()}
    paths = TrialPaths(trial_dir=base / TRIAL)
    paths.mkdir()
    with patch.dict(os.environ, environ), launch_scope('environment-acceptance', {}):
        env = SecureDocker(environment_dir=base / 'pytorch-model-cli' / 'environment', environment_name='pytorch-model-cli',
                           session_id='rb', trial_paths=paths, task_env_config=EnvironmentConfig(docker_image='fixture:latest'))
    test.addCleanup(env._boundary_tmp.cleanup)
    return env


class HostEvidenceTests(Base):
    NAMES = ('verifier-transition.json', 'verifier-network.json', 'service-lifecycle.json', 'agent-policy.json')

    def test_B_F5_1_agent_log_links_cannot_redirect_securedocker_evidence(self):
        # Harbor back-fills <trial>/agent from the container's /logs/agent after the Agent run; links survive.
        for label, build in (('legacy scope', legacy_environment), ('formal DIG scope', dig_environment)):
            with self.subTest(label):
                root = self.tmp()
                env = build(self, root)
                sandbox = env.trial_paths.agent_dir / 'sandbox'
                sandbox.mkdir(parents=True, exist_ok=True)
                victims = {name: victim(root, name + '.victim') for name in self.NAMES}
                for name, target in victims.items():
                    os.symlink(target, sandbox / name)
                for name in self.NAMES:
                    env._save(name, {'evidence': name})
                for name, target in victims.items():
                    self.assertEqual(target.read_bytes(), PLANTED, name)
                evidence = env.trial_paths.trial_dir.resolve() / dig.PRIVATE_DIRNAME / 'sandbox'
                self.assertEqual(oct(os.lstat(evidence).st_mode & 0o7777), oct(0o700))
                for name in self.NAMES:
                    self.assertFalse((evidence / name).is_symlink())
                    self.assertEqual(json.loads((evidence / name).read_text()), {'evidence': name})

    def test_B_F5_2_planted_evidence_names_are_replaced_not_followed(self):
        root = self.tmp()
        env = legacy_environment(self, root)
        evidence = env.trial_paths.trial_dir.resolve() / dig.PRIVATE_DIRNAME / 'sandbox'
        target = victim(root)
        os.symlink(target, evidence / 'verifier-transition.json')
        os.symlink(target.with_name('dangling'), evidence / 'verifier-network.json')
        env._save('verifier-transition.json', {'n': 1})
        env._save('verifier-network.json', {'n': 2})
        self.assertEqual(target.read_bytes(), PLANTED)
        self.assertFalse(target.with_name('dangling').exists())
        self.assertEqual(json.loads((evidence / 'verifier-network.json').read_text()), {'n': 2})

    def test_B_F5_3_dig_and_host_evidence_share_one_private_root(self):
        env = dig_environment(self, self.tmp())
        root = env.trial_paths.trial_dir.resolve() / dig.PRIVATE_DIRNAME
        self.assertEqual(env._dig.directory, root)
        self.assertEqual(env._evidence.path, root / 'sandbox')
        self.assertFalse((env.trial_paths.agent_dir / 'sandbox').exists())


# ---------------------------------------------------------------- B-F3: interrupted post collection
class InterruptedPostTests(Base):
    def interrupt(self, stage, *, timeout):
        flow = Flow(self, dig.CONFIGURE)
        disk = persisted(flow.session)
        flow.through_tests()
        flow.push(flow.v2())
        docker, exporter = flow.session.docker, flow.session.exporter

        async def slow_docker(argv, limit):
            if stage == 'kill' and argv[1] == 'kill':
                await asyncio.sleep(5)
            return await docker(argv, limit)

        async def slow_export(*args, **kwargs):
            if stage == 'export':
                await asyncio.sleep(5)
            return await exporter(*args, **kwargs)
        flow.session.docker, flow.session.exporter = slow_docker, slow_export
        env = environment(flow)
        start = len(flow.docker.calls)

        async def harbor_verify():        # Trial._verify_with_timeout wraps Verifier.verify -> download_dir
            task = asyncio.ensure_future(env.download_dir('/logs/verifier', flow.target))
            if timeout:
                await asyncio.wait_for(task, timeout=0.2)
            else:
                await asyncio.sleep(0.2)
                task.cancel()
                await task
        with self.assertRaises((TimeoutError, asyncio.CancelledError)):
            flow.run(harbor_verify())
        with patch.object(DockerEnvironment, 'stop', new=AsyncMock()):
            flow.run(env.stop())
        return flow, disk, [c[1] for c in flow.docker.calls[start:]]

    def test_B_F3_1_harbor_timeout_inside_post_is_integrity_unknown(self):
        for stage in ('kill', 'export'):
            for timeout in (True, False):
                with self.subTest(stage=stage, harbor_timeout=timeout):
                    flow, disk, verbs = self.interrupt(stage, timeout=timeout)
                    record = disk['verifier-integrity']
                    self.assertIn('post', record)
                    self.assertFalse(record['post']['completed'])
                    self.assertTrue(record['post']['interrupted'])
                    self.assertLessEqual(verbs.count('export'), 1)
                    self.assertEqual(flow.delivered(), [])
                    result = dig.certify(record, None, verifier_timeout=timeout, expected=flow.expected())
                    self.assertEqual((result['outcome'], result['reason']), ('INTEGRITY_UNKNOWN', 'V2_INTERRUPTED'))

    def test_B_F3_2_post_state_is_persisted_before_kill_and_after_judgement(self):
        flow = Flow(self, dig.CONFIGURE)
        disk = persisted(flow.session)
        flow.through_tests()
        flow.push(flow.v2())
        docker, seen = flow.session.docker, {}

        async def observe(argv, limit):
            if argv[1] == 'kill':
                seen['at_kill'] = dict(disk['verifier-integrity'].get('post') or {})
            return await docker(argv, limit)
        flow.session.docker = observe
        flow.run(flow.session.post(VERIFIER, flow.target))
        self.assertEqual((seen['at_kill'].get('stage'), seen['at_kill'].get('completed')), ('entered', False))
        self.assertEqual(disk['verifier-integrity']['post']['stage'], 'judged')
        self.assertTrue(disk['verifier-integrity']['post']['completed'])


# ---------------------------------------------------------------- B-F1: snapshot image binding
class SnapshotImageTests(Base):
    def test_B_F1_1_v0_on_another_image_blocks_preinstall(self):
        flow = Flow(self, dig.CONFIGURE).to_f()
        flow.docker.inspects[VERIFIER] = kit.inspect(image=OTHER_IMAGE)
        flow.push(dict(flow.f))
        env = environment(flow)
        env._pipeline = {'dependency_root': str(self.tmp() / 'deps')}
        env._task_id = lambda: dig.CONFIGURE
        env._snapshot_image = kit.IMAGE
        with patch('dependencies.install_verifier_dependencies', new=AsyncMock()) as install:
            with self.assertRaises(PolicyBlocked):
                flow.run(env._prepare_verifier_dependencies())
        install.assert_not_awaited()
        self.assertEqual(flow.session.record['V0']['verdict'], dig.UNKNOWN)

    def test_B_F1_2_image_drift_after_v0_is_unknown_at_v1(self):
        flow = Flow(self, dig.CONFIGURE).to_f().to_v0()
        flow.docker.inspects[VERIFIER] = kit.inspect(image=OTHER_IMAGE)
        with self.assertRaises(PolicyBlocked):
            flow.to_v1()
        self.assertEqual(flow.session.record['V1']['verdict'], dig.UNKNOWN)


# ---------------------------------------------------------------- B-F4: certification binding
class CertificationBindingTests(Base):
    def passing(self):
        flow = Flow(self, dig.CONFIGURE).through_tests()
        flow.post()
        self.assertEqual(flow.certify(1)['outcome'], 'PASS')
        return flow

    def test_B_F4_1_mismatched_identity_is_unknown(self):
        flow = self.passing()

        def manifests(point, key, value):
            return lambda r: r['manifests'][point].update({key: value})
        mutations = {'task': lambda r: r.update(task=dig.RAMAN), 'trial': lambda r: r.update(trial='other-trial'),
                     'missing trial': lambda r: r.pop('trial'), 'rule_version': lambda r: r.update(rule_version='lc-tb2-dig/2.1'),
                     'dig_rules_sha256': lambda r: r.update(dig_rules_sha256='0' * 64),
                     'frozen_inputs': lambda r: r.update(frozen_inputs={}),
                     'V2 container': manifests('V2', 'container', 'f' * 64),
                     'F container': manifests('F', 'container', 'f' * 64),
                     'snapshot image': manifests('V2', 'image', OTHER_IMAGE),
                     'missing snapshot': lambda r: r.pop('snapshot_image')}
        for label, mutate in mutations.items():
            with self.subTest(label):
                record = json.loads(json.dumps(flow.session.record))
                mutate(record)
                result = dig.certify(record, 1, expected=flow.expected())
                self.assertEqual(result['outcome'], 'INTEGRITY_UNKNOWN')
                self.assertTrue(result['reason'].startswith('BINDING_MISMATCH'), result['reason'])
        for label, expected in (('no binding', None), ('other admitted digest',
                                                       {**flow.expected(), 'admitted': {**dig.admission_binding(), 'dig_rules_sha256': '0' * 64}})):
            with self.subTest(label):
                self.assertEqual(dig.certify(flow.session.record, 1, expected=expected)['outcome'], 'INTEGRITY_UNKNOWN')

    def test_B_F4_2_certify_trial_requires_admitted_binding_and_trial_identity(self):
        flow = self.passing()
        trial = self.tmp() / TRIAL
        (trial / dig.PRIVATE_DIRNAME).mkdir(parents=True)
        (trial / dig.PRIVATE_DIRNAME / 'verifier-integrity.json').write_text(json.dumps(flow.session.record))
        result = {'verifier_result': {'rewards': {'reward': 1}}, 'trial_name': TRIAL,
                  'config': {'task': {'path': str(kit.official(dig.CONFIGURE, '.'))}}}
        self.assertEqual(dig.certify_trial(trial, result, dig.admission_binding())['outcome'], 'PASS')
        for label, (changed, admitted) in {
                'no admitted binding': (result, None),
                'other trial name': ({**result, 'trial_name': 'other'}, dig.admission_binding()),
                'other task path': ({**result, 'config': {'task': {'path': str(kit.official(dig.RAMAN, '.'))}}},
                                    dig.admission_binding())}.items():
            with self.subTest(label):
                self.assertEqual(dig.certify_trial(trial, changed, admitted)['outcome'], 'INTEGRITY_UNKNOWN')

    def test_B_F4_3_sanitize_tree_must_be_bound_when_the_session_starts(self):
        root = self.tmp()
        path = root / 'sanitize-d6987af-tree.json'
        with patch.object(dig, 'SANITIZE_TREE', path):
            # Generated before the Trial (and admission): bound by digest and used.
            flow = Flow(self, dig.SANITIZE)
            path.write_text(json.dumps(sanitize_tree(flow.b0)))
            flow = Flow(self, dig.SANITIZE).through_tests()
            self.assertIsNotNone(flow.session.record['frozen_inputs'][str(path)])
            flow.post(report=ctrf(dig.SANITIZE, statuses=SANITIZE_PASSED))
            self.assertEqual(flow.certify(1)['outcome'], 'PASS')
            # Appearing (or replaced) after the Session recorded the admitted inputs: never used.
            path.unlink()
            late = Flow(self, dig.SANITIZE).through_tests()
            path.write_text(json.dumps(sanitize_tree(late.b0)))
            late.push(late.v2(report=ctrf(dig.SANITIZE, statuses=SANITIZE_PASSED)))
            with self.assertRaises(PolicyBlocked):
                late.run(late.session.post(VERIFIER, late.target))
            self.assertEqual(late.session.record['sanitize_review']['status'], dig.UNKNOWN)
            self.assertEqual(late.delivered(), [])

    def test_B_F4_4_admission_provenance_binds_the_dig_identity(self):
        import rollout
        from rollout import provenance
        entry = Path(rollout.__file__).resolve().parent / 'entry.py'
        with tempfile.TemporaryDirectory() as root, patch('sys.argv', [str(entry)]):
            binary = Path(root) / 'lcx-go'
            binary.write_bytes(b'test-binary')
            self.assertEqual(provenance(binary)['dig'], dig.admission_binding())
        # LIVE-19 tree is generated from the fixed image and bound by its file digest.
        self.assertEqual(dig.admission_binding()['frozen_inputs'][str(dig.SANITIZE_TREE)],
                         dig.file_sha256(dig.SANITIZE_TREE))
        self.assertEqual(dig.file_sha256(dig.SANITIZE_TREE),
                         'd72a91be1f6de07e71d8a956ca1443cca96b64d2fb3a0c03d96d7c664122607e')
        source = (Path(rollout.__file__).resolve().parent / 'pipeline.py').read_text()
        self.assertIn("certify_trial(trial_dir, data, scheduler.metadata.get('dig'))", source)


if __name__ == '__main__':
    unittest.main()

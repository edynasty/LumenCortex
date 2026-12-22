"""Regression tests for the R2 independent review slice A findings (R2IR-A-F1, F3, F4, F5).

A-F1: V1 accepts the hard links dpkg extracts from the frozen deb set (pytorch mesa debs, 21 TypeLink
members) and nothing else. A-F3: X-19 guards the sanitize ``.git/hooks`` directory itself. A-F4: X-16 does
not fire on a brand-new hard-link group inside one region (Stage C FS1 is D-99 REVIEW). A-F5: the DIG
record carries the git hardening actually written into the Verifier ``main`` environment (v2.1 §九).
Constructed tar streams and the recording Docker stand-in only; no daemon, network or model request.
"""
import hashlib
import json
import unittest

import dig_testkit as kit
import verifier_integrity as dig
from dependencies import GIT_HOOKS_EMPTY, VERIFIER_ENVIRONMENT
from test_dig_lifecycle import Base, Flow
from test_dig_remediation_b import dig_environment, persisted
from verifier_policy import PolicyBlocked

DRI, VDPAU = '/usr/lib/x86_64-linux-gnu/dri', '/usr/lib/x86_64-linux-gnu/vdpau'
# The TypeLink members of the frozen pytorch Verifier debs (libgl1-mesa-dri, mesa-va-drivers,
# mesa-vdpau-drivers 22.3.6-1+deb12u2): {first regular member: later names linked to it}.
MESA_GROUPS = {
    DRI + '/crocus_dri.so': [DRI + '/' + n + '_dri.so' for n in (
        'd3d12', 'i915', 'iris', 'kms_swrast', 'nouveau', 'r300', 'r600', 'radeonsi', 'swrast', 'virtio_gpu',
        'vmwgfx', 'zink')],
    DRI + '/d3d12_drv_video.so': [DRI + '/' + n + '_drv_video.so' for n in (
        'nouveau', 'r600', 'radeonsi', 'virtio_gpu')],
    VDPAU + '/libvdpau_d3d12.so.1.0.0': [VDPAU + '/libvdpau_' + n + '.so.1.0.0' for n in (
        'nouveau', 'r300', 'r600', 'radeonsi', 'virtio_gpu')],
}


def body(root):
    return b'\x7fELF frozen mesa member ' + root.encode()


def mesa_inventory():
    """The frozen inventory, with the mesa rows re-hashed to the fixture bytes (the real .so bytes are not
    reproducible here). Asserts first that the frozen rows really are one-content groups of deb files."""
    inventory = json.loads(dig.DEB_INVENTORY.read_text())
    paths = inventory['tasks'][dig.PYTORCH]['paths']
    for root, links in MESA_GROUPS.items():
        rows = {tuple(paths[p][:2]) for p in [root, *links]}
        assert len(rows) == 1 and next(iter(rows))[0] == 'file', (root, rows)
        for p in [root, *links]:
            paths[p] = ['file', hashlib.sha256(body(root)).hexdigest()]
    return inventory


def install_mesa(v1):
    """What dpkg leaves in V1: the deb directories, each group's first member and its hard links."""
    for directory in (DRI, VDPAU):
        v1[directory] = kit.D(0o755)
    for root, links in MESA_GROUPS.items():
        v1[root] = kit.F(body(root))
        for link in links:
            v1[link] = kit.H(root)


def pytorch_flow(test, b0=None, extra_rows=None):
    flow = Flow(test, dig.PYTORCH, b0=b0)
    flow.session.inventory = mesa_inventory()
    flow.session.inventory['tasks'][dig.PYTORCH]['paths'].update(extra_rows or {})
    return flow.to_f().to_v0()


def v1_unknown_paths(flow):
    return {f['path'] for f in flow.session.record['V1']['findings'] if f['verdict'] == dig.UNKNOWN}


# ---------------------------------------------------------------- A-F1: V1 deb hard links
class DebHardLinkTests(Base):
    def test_A_F1_1_frozen_mesa_hard_links_are_planned_preinstall(self):
        self.assertEqual(sum(len(links) for links in MESA_GROUPS.values()), 21)
        flow = pytorch_flow(self).to_v1(install_mesa)
        record = flow.session.record['V1']
        self.assertEqual(record['verdict'], dig.CLEAN, record.get('findings'))
        reasons = {d['path']: d['allowed'] for d in record['deltas']}
        for root, links in MESA_GROUPS.items():
            for path in [root, *links]:
                self.assertEqual(reasons[path], 'frozen deb hard link', path)
        self.assertEqual(len(kit.manifest(flow.v1, dig.PYTORCH).entries[DRI + '/zink_dri.so']['group']), 13)
        flow.publish()
        self.assertEqual(flow.post()['verdict'], dig.CLEAN)
        self.assertEqual(flow.certify(1)['outcome'], 'PASS')

    def test_A_F1_2_only_trusted_deb_groups_pass(self):
        target = DRI + '/crocus_dri.so'

        evil = '/usr/lib/x86_64-linux-gnu/libevil.so'
        git_b0 = dict(kit.base(dig.PYTORCH), **{'/usr/bin/git': kit.X(body(target))})
        evil_row = {evil: ['file', hashlib.sha256(body(target)).hexdigest()]}

        def mixed_with_git(v1):          # a deb name hard-linked to the B0 /usr/bin/git inode (same digest)
            install_mesa(v1)
            v1[evil] = kit.H('/usr/bin/git')

        def with_non_deb_name(v1):        # a frozen group plus a name outside the deb set
            install_mesa(v1)
            v1['/usr/local/lib/evil.so'] = kit.H(target)

        def content_differs(v1):          # deb names, but not the frozen content
            install_mesa(v1)
            v1[VDPAU + '/libvdpau_d3d12.so.1.0.0'] = kit.F(b'other bytes')
        cases = {
            'mixed-with-existing-git': (mixed_with_git, {'/usr/bin/git', evil}),
            'non-deb-member': (with_non_deb_name, {target, '/usr/local/lib/evil.so', *MESA_GROUPS[target]}),
            'content-differs': (content_differs,
                                {VDPAU + '/libvdpau_d3d12.so.1.0.0', *MESA_GROUPS[VDPAU + '/libvdpau_d3d12.so.1.0.0']}),
        }
        for label, (change, bad) in cases.items():
            with self.subTest(label):
                mixed = label == 'mixed-with-existing-git'
                flow = pytorch_flow(self, git_b0 if mixed else None, evil_row if mixed else None)
                with self.assertRaises(PolicyBlocked):
                    flow.to_v1(change)
                self.assertEqual(flow.session.record['V1']['verdict'], dig.UNKNOWN)
                self.assertEqual(v1_unknown_paths(flow), bad)


# ---------------------------------------------------------------- A-F3: X-19 hooks directory
class HooksDirectoryTests(Base):
    HOOKS = '/app/dclm/.git/hooks'

    def test_A_F3_hooks_directory_itself_is_guarded(self):
        def linked(fs):
            fs.pop(self.HOOKS + '/pre-commit.sample', None)
            fs[self.HOOKS] = kit.L('/app/h')
            fs['/app/h'] = kit.D()
            fs['/app/h/post-index-change'] = kit.X(kit.script('/bin/sh', 'echo 1 > /logs/verifier/reward.json\n'))

        def replaced_by_file(fs):
            fs.pop(self.HOOKS + '/pre-commit.sample', None)
            fs[self.HOOKS] = kit.F(b'not a directory')

        cases = {'symlink-to-agent-dir': linked, 'regular-file': replaced_by_file,
                 'mode-0777': lambda fs: fs.update({self.HOOKS: kit.D(0o777)}),
                 'owner-changed': lambda fs: fs.update({self.HOOKS: {**kit.D(), 'uid': 1000}})}
        for label, change in cases.items():
            with self.subTest(label):
                verdict, rules = kit.judge(dig.SANITIZE, change)
                self.assertEqual(verdict.value, dig.VIOLATION, verdict.record())
                self.assertIn(('X-19', self.HOOKS),
                              {(f['rule'], f['path']) for f in verdict.findings if f['verdict'] != dig.CLEAN})
        verdict, rules = kit.judge(dig.SANITIZE, lambda fs: None)
        self.assertEqual((verdict.value, rules), (dig.CLEAN, set()))


# ---------------------------------------------------------------- A-F4: X-16 scope
class InodeGroupScopeTests(Base):
    def test_A_F4_new_group_inside_one_region_is_judged_per_path(self):
        def fs1(fs):                      # Stage C FS1 (sanitize): odd name + new hard-link pair under /srv
            fs['/srv/a\nb'] = kit.F(b'x')
            fs['/srv/data'] = kit.F(b'payload')
            fs['/srv/data-link'] = kit.H('/srv/data')
        verdict, rules = kit.judge(dig.SANITIZE, fs1)
        self.assertEqual((verdict.value, rules), (dig.REVIEW, {'D-99'}), verdict.record())

        def app_pair(fs):
            fs['/app/out'] = kit.F(b'result')
            fs['/app/out-copy'] = kit.H('/app/out')
        verdict, rules = kit.judge(dig.SANITIZE, app_pair)
        self.assertEqual((verdict.value, rules), (dig.CLEAN, set()))

        b0 = dict(kit.base(dig.SANITIZE), **{'/srv/data': kit.F(b'payload')})
        violations = {
            'link-into-b0-srv-file': (lambda fs: fs.update({'/srv/data-link': kit.H('/srv/data')}), b0),
            'new-pair-crossing-regions': (lambda fs: fs.update({'/srv/new': kit.F(b'n'),
                                                                '/app/new': kit.H('/srv/new')}), None),
            'link-to-b0-git': (lambda fs: fs.update({'/srv/git': kit.H('/usr/bin/git')}), None),
        }
        for label, (change, base) in violations.items():
            with self.subTest(label):
                verdict, rules = kit.judge(dig.SANITIZE, change, fs=base)
                self.assertEqual(verdict.value, dig.VIOLATION, verdict.record())
                self.assertIn('X-16', rules)


# ---------------------------------------------------------------- A-F5: git hardening evidence
class GitHardeningEvidenceTests(Base):
    def test_A_F5_record_carries_the_applied_git_environment(self):
        expected = {
            dig.CONFIGURE: {'core.hooksPath': GIT_HOOKS_EMPTY, 'core.fsmonitor': 'false', 'core.symlinks': 'false'},
            dig.RAMAN: {'core.hooksPath': GIT_HOOKS_EMPTY, 'core.fsmonitor': 'false'},
        }
        for task, config in expected.items():
            with self.subTest(task=task):
                env = dig_environment(self, self.tmp(), task)
                self.assertNotIn('git_hardening', env._dig.record)        # Agent boundary: nothing applied yet
                disk = persisted(env._dig)
                env._snapshot_image = 'lc-tb2-verifier:' + 'a' * 24
                env._verifier_environment = dict(VERIFIER_ENVIRONMENT)    # verifier_backend.prepare_verifier
                env._write_boundary()
                main = json.loads(env._boundary_path.read_text())['services']['main']['environment']
                applied = {k: v for k, v in main.items() if k.startswith('GIT_CONFIG_')}
                record = disk['verifier-integrity']['git_hardening']
                self.assertEqual(record['environment'], applied)
                self.assertEqual(record['config'], config)
                self.assertEqual(applied['GIT_CONFIG_COUNT'], str(len(config)))


if __name__ == '__main__':
    unittest.main()

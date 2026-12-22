"""R2IR-A-F2 (lc-tb2-dig/2.2.1): V1 accepts the measured outputs of the frozen debs' maintainer scripts and
dpkg triggers, and nothing that merely resembles them. Offline: constructed tar streams only."""
import unittest

import verifier_integrity as dig
from dig_testkit import D, F, L, base, inventory, manifest, sha, write_manifest

TASK = dig.PYTORCH
PASSWD = b'root:x:0:0:root:/root:/bin/bash\ndaemon:x:1:1:daemon:/usr/sbin:/usr/sbin/nologin\n'
MESSAGEBUS = b'messagebus:x:100:101::/nonexistent:/usr/sbin/nologin\n'
OWNERS = {'/usr/bin/dbus-daemon': ['file', 'd' * 64], '/usr/bin/update-mime-database': ['file', 'e' * 64],
          '/etc/init.d/dbus': ['file', 'f' * 64], '/usr/lib/python3.11/os.py': ['file', 'a' * 64]}


def v1_unknown(change, paths=OWNERS, fs=None):
    """Paths V1 rejects after ``change`` (V0 = ``base`` plus ``fs``)."""
    before = base(TASK)
    before.update(fs or {})
    v0 = manifest(before, TASK)
    ctx = dig.Context(TASK, v0, inventory(TASK, paths=paths), write_manifest())
    after = dict(before)
    change(after)
    verdict = dig.judge_preinstall(v0, manifest(after, TASK), ctx, {})
    return {finding['path'] for finding in verdict.findings}


class MergedUsrTests(unittest.TestCase):
    LIB = {'/lib/x86_64-linux-gnu/libkeyutils.so.1.10': ['file', sha(b'keyutils')],
           '/lib/x86_64-linux-gnu/libkeyutils.so.1': ['symlink', 'libkeyutils.so.1.10']}

    def test_deb_lib_member_exported_under_usr_is_the_frozen_member(self):
        def install(fs):
            fs['/usr/lib/x86_64-linux-gnu/libkeyutils.so.1.10'] = F(b'keyutils')
            fs['/usr/lib/x86_64-linux-gnu/libkeyutils.so.1'] = L('libkeyutils.so.1.10')
        self.assertEqual(v1_unknown(install, self.LIB), set())

    def test_aliased_member_with_other_content_is_unknown(self):
        def install(fs):
            fs['/usr/lib/x86_64-linux-gnu/libkeyutils.so.1.10'] = F(b'not the deb')
        self.assertEqual(v1_unknown(install, self.LIB), {'/usr/lib/x86_64-linux-gnu/libkeyutils.so.1.10'})

    def test_no_alias_without_the_merged_usr_link(self):
        fs = base(TASK)
        fs['/lib'] = D()
        v0 = manifest(fs, TASK)
        ctx = dig.Context(TASK, v0, inventory(TASK, paths=self.LIB), write_manifest())
        self.assertNotIn('/usr/lib/x86_64-linux-gnu/libkeyutils.so.1.10', ctx.deb_paths)


class BytecodeTests(unittest.TestCase):
    def test_bytecode_of_a_frozen_source(self):
        def compile_(fs):
            fs['/usr/lib/python3.11/__pycache__'] = D()
            fs['/usr/lib/python3.11/__pycache__/os.cpython-311.pyc'] = F(b'\xa7\r\r\ncode')
        self.assertEqual(v1_unknown(compile_, fs={'/usr/lib/python3.11': D()}), set())

    def test_bytecode_of_a_frozen_linked_source(self):
        paths = {**OWNERS, '/usr/lib/python3.11/sitecustomize.py': ['symlink', '/etc/python3.11/sitecustomize.py'],
                 '/usr/lib/python3.11/dangling.py': ['symlink', '/tmp/agent.py'],
                 '/etc/python3.11/sitecustomize.py': ['file', 'c' * 64]}
        def compile_(fs):
            fs['/usr/lib/python3.11/__pycache__/sitecustomize.cpython-311.pyc'] = F(b'code')
            fs['/usr/lib/python3.11/__pycache__/dangling.cpython-311.pyc'] = F(b'code')
        self.assertEqual(v1_unknown(compile_, paths, fs={'/usr/lib/python3.11': D(), '/usr/lib/python3.11/__pycache__': D()}),
                         {'/usr/lib/python3.11/__pycache__/dangling.cpython-311.pyc'})

    def test_bytecode_without_a_frozen_source_is_unknown(self):
        def plant(fs):
            fs['/usr/lib/python3.11/__pycache__'] = D()
            fs['/usr/lib/python3.11/__pycache__/sitecustomize.cpython-311.pyc'] = F(b'code')
        self.assertIn('/usr/lib/python3.11/__pycache__/sitecustomize.cpython-311.pyc', v1_unknown(plant))

    def test_bytecode_symlink_is_unknown(self):
        def plant(fs):
            fs['/usr/lib/python3.11/__pycache__'] = D()
            fs['/usr/lib/python3.11/__pycache__/os.cpython-311.pyc'] = L('/tmp/evil.pyc')
        self.assertIn('/usr/lib/python3.11/__pycache__/os.cpython-311.pyc', v1_unknown(plant))


class GeneratorTests(unittest.TestCase):
    def test_mime_cache_requires_the_frozen_generator(self):
        def update(fs):
            fs['/usr/share/mime'] = D()
            fs['/usr/share/mime/mime.cache'] = F(b'cache')
        self.assertEqual(v1_unknown(update), set())
        without = {k: v for k, v in OWNERS.items() if k != '/usr/bin/update-mime-database'}
        self.assertEqual(v1_unknown(update, without), {'/usr/share/mime', '/usr/share/mime/mime.cache'})

    def test_mime_source_packages_and_links_are_not_generated(self):
        def plant(fs):
            fs['/usr/share/mime'] = D()
            fs['/usr/share/mime/packages'] = D()
            fs['/usr/share/mime/packages/evil.xml'] = F(b'<mime-info/>')
            fs['/usr/share/mime/globs'] = L('/etc/shadow')
        self.assertEqual(v1_unknown(plant), {'/usr/share/mime/packages', '/usr/share/mime/packages/evil.xml',
                                             '/usr/share/mime/globs'})

    def test_ldconfig_aux_cache_needs_some_frozen_deb(self):
        def trigger(fs):
            fs['/var/cache/ldconfig/aux-cache'] = F(b'aux')
        cache = {'/var/cache/ldconfig': D()}
        self.assertEqual(v1_unknown(trigger, fs=cache), set())
        self.assertEqual(v1_unknown(trigger, {}, fs=cache), {'/var/cache/ldconfig/aux-cache'})

    def test_generated_file_is_never_deleted(self):
        fs = {'/var/cache/ldconfig': D(), '/var/cache/ldconfig/aux-cache': F(b'aux')}
        self.assertEqual(v1_unknown(lambda after: after.pop('/var/cache/ldconfig/aux-cache'), fs=fs),
                         {'/var/cache/ldconfig/aux-cache'})

    def test_rc_link_to_a_frozen_init_script(self):
        rc = {'/etc/rc2.d': D()}
        self.assertEqual(v1_unknown(lambda fs: fs.update({'/etc/rc2.d/S01dbus': L('../init.d/dbus')}), fs=rc), set())
        self.assertEqual(v1_unknown(lambda fs: fs.update({'/etc/rc2.d/S01dbus': L('../init.d/evil')}), fs=rc),
                         {'/etc/rc2.d/S01dbus'})


class AccountTests(unittest.TestCase):
    def account(self, appended, paths=OWNERS, backup=PASSWD):
        def adduser(fs):
            fs['/etc/passwd'] = F(PASSWD + appended)
            fs['/etc/passwd-'] = F(backup, mode=0o600)
        return v1_unknown(adduser, paths)

    def test_frozen_postinst_system_account_and_backup(self):
        self.assertEqual(self.account(MESSAGEBUS), set())

    def test_other_or_privileged_account_is_unknown(self):
        self.assertEqual(self.account(b'evil:x:100:101::/nonexistent:/usr/sbin/nologin\n'),
                         {'/etc/passwd', '/etc/passwd-'})
        self.assertEqual(self.account(b'messagebus:x:0:0::/root:/bin/bash\n'), {'/etc/passwd', '/etc/passwd-'})

    def test_account_needs_the_owning_frozen_deb(self):
        without = {k: v for k, v in OWNERS.items() if k != '/usr/bin/dbus-daemon'}
        self.assertEqual(self.account(MESSAGEBUS, without), {'/etc/passwd', '/etc/passwd-'})

    def test_backup_must_be_the_previous_file(self):
        self.assertEqual(self.account(MESSAGEBUS, backup=b'root:x:0:0::/:/bin/sh\n'), {'/etc/passwd-'})

    def test_rewritten_existing_line_is_unknown(self):
        def edit(fs):
            fs['/etc/passwd'] = F(PASSWD.replace(b'/bin/bash', b'/bin/sh') + MESSAGEBUS)
        self.assertIn('/etc/passwd', v1_unknown(edit))


if __name__ == '__main__':
    unittest.main()

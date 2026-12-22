import asyncio
from pathlib import Path
import shlex
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch
import dependencies


class FakeEnvironment:
    async def exec(self, *, command, **kwargs):
        process = await asyncio.create_subprocess_exec('/bin/sh', '-c', command,
            stdout=asyncio.subprocess.PIPE, stderr=asyncio.subprocess.PIPE)
        stdout, stderr = await process.communicate()
        return SimpleNamespace(return_code=process.returncode, stdout=stdout.decode(), stderr=stderr.decode())


class PermissionTests(unittest.IsolatedAsyncioTestCase):
    async def check(self, apt_status, deps_exists, apt_exists, success):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            deps, apt = root/'deps', root/'apt'
            if deps_exists:
                deps.mkdir()
                (deps/'locked-wheel').write_bytes(b'unchanged')
            if apt_exists:
                apt.mkdir()
                (apt/'Packages').write_text('Package: fixed\n')
            plan = SimpleNamespace(apt_status=apt_status, debs=('pinned.deb',) if apt_status=='PREFETCHED' else ())
            record = {'steps': []}
            with patch.object(dependencies, 'DEPS_ROOT', shlex.quote(str(deps))), patch.object(dependencies, 'APT_ROOT', shlex.quote(str(apt))):
                call = dependencies.finalize_ownership(FakeEnvironment(), record, plan, str(root/'home'), '0', '0')
                if success:
                    await call
                    self.assertEqual((deps/'locked-wheel').read_bytes(), b'unchanged')
                    self.assertEqual(apt.exists(), apt_exists)
                else:
                    with self.assertRaises(dependencies.DependencyInstallError): await call
                    self.assertNotEqual(record['steps'][-1]['exit'], 0)

    async def test_not_required_without_apt_succeeds(self):
        await self.check('NOT_REQUIRED', True, False, True)

    async def test_prefetched_with_repository_succeeds(self):
        await self.check('PREFETCHED', True, True, True)

    async def test_prefetched_without_repository_fails(self):
        await self.check('PREFETCHED', True, False, False)

    async def test_missing_required_deps_fails(self):
        await self.check('NOT_REQUIRED', False, False, False)


if __name__ == '__main__': unittest.main()

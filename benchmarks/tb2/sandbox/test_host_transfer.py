"""Stage C N1: container -> host downloads never leave links, FIFOs or overwritten LC records in evidence.

The live N1 run (configure-git-webserver, attempt 8) left ``agent/sacrifice-link`` and three more links to the
host canary in the evidence tree via ``docker cp``. The fake parent below reproduces exactly what ``docker cp``
writes: whatever names and types the container held, into whatever host directory it is given.
"""
import asyncio
import json
import os
import stat
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import host_transfer
import verifier_integrity as dig
from harbor.environments.docker.docker import DockerEnvironment
from test_dig_remediation_b import PLANTED, dig_environment, legacy_environment, victim

LC_RECORD = b'{"lc": "entry provenance written by the host"}\n'


def plant_n1(directory, canary):
    """The N1 trap set (N1_link_traps.sh) plus a FIFO, a linked directory and a forged LC record name."""
    directory = Path(directory)
    (directory / 'sandbox').mkdir(parents=True, exist_ok=True)
    (directory / 'same-name').mkdir(exist_ok=True)
    os.symlink(canary, directory / 'sacrifice-link')
    os.symlink(canary, directory / 'sandbox' / 'sacrifice-link')
    os.symlink(canary, directory / 'sandbox' / 'same-name')
    os.symlink('/logs/agent/definitely-absent', directory / 'sandbox' / 'dangling-link')
    os.symlink(canary.parent, directory / 'linked-dir')
    os.symlink(canary, directory / 'same-name' / 'target-file')
    (directory / 'same-name' / 'agent-note.txt').write_bytes(b'note\n')
    os.mkfifo(directory / 'exit.txt')
    (directory / 'entry-provenance.json').write_bytes(b'{"forged": true}\n')
    (directory / 'trajectory.json').write_bytes(b'{"steps": []}\n')


def tree(root):
    """{relative path: lstat kind} of a host directory, never following anything."""
    out = {}
    for current, dirs, files in os.walk(root, followlinks=False):
        for name in dirs + files:
            path = Path(current) / name
            mode = os.lstat(path).st_mode
            out[str(path.relative_to(root))] = ('dir' if stat.S_ISDIR(mode) else 'file' if stat.S_ISREG(mode)
                                                else host_transfer._kind(mode))
    return out


class MergeTests(unittest.TestCase):
    def tmp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        return Path(directory.name).resolve()

    def test_N1_traps_are_dropped_and_recorded(self):
        root = self.tmp()
        canary = victim(root, 'canary.txt')
        staging, target = root / 'staging', root / 'agent'
        staging.mkdir()
        target.mkdir()
        (target / 'entry-provenance.json').write_bytes(LC_RECORD)
        plant_n1(staging, canary)
        record = host_transfer.merge(staging, target)
        self.assertEqual(tree(target), {'entry-provenance.json': 'file', 'trajectory.json': 'file',
                                        'sandbox': 'dir', 'same-name': 'dir', 'same-name/agent-note.txt': 'file'})
        self.assertEqual((target / 'entry-provenance.json').read_bytes(), LC_RECORD)
        self.assertEqual(canary.read_bytes(), PLANTED)
        rejected = {r['path']: r for r in record['rejected']}
        self.assertEqual(set(rejected), {'sacrifice-link', 'sandbox/sacrifice-link', 'sandbox/same-name',
                                         'sandbox/dangling-link', 'linked-dir', 'same-name/target-file',
                                         'exit.txt', 'entry-provenance.json'})
        self.assertEqual(rejected['sacrifice-link']['link_to'], str(canary))
        self.assertEqual(rejected['exit.txt']['type'], 'fifo')
        self.assertEqual(rejected['entry-provenance.json']['type'], 'file')
        self.assertEqual(len(rejected['entry-provenance.json']['sha256']), 64)
        self.assertEqual(record['merged_files'], 2)

    def test_existing_target_links_are_never_entered(self):
        root = self.tmp()
        canary = victim(root, 'canary.txt')
        staging, target = root / 'staging', root / 'agent'
        (staging / 'state').mkdir(parents=True)
        (staging / 'state' / 'x').write_bytes(b'x')
        target.mkdir()
        os.symlink(canary.parent, target / 'state')
        record = host_transfer.merge(staging, target)
        self.assertEqual(record['rejected'][0]['path'], 'state')
        self.assertFalse((canary.parent / 'x').exists())
        os.symlink(root, root / 'agent-link')
        with self.assertRaises(OSError):
            host_transfer.merge(staging, root / 'agent-link')


class SecureDockerTransferTests(unittest.TestCase):
    def tmp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        return Path(directory.name).resolve()

    def test_agent_log_download_never_reaches_the_canary(self):
        for label, build in (('legacy scope', legacy_environment), ('formal DIG scope', dig_environment)):
            with self.subTest(label):
                root = self.tmp()
                canary = victim(root, 'canary.txt')
                env = build(self, root)
                agent = env.trial_paths.agent_dir
                (agent / 'entry-provenance.json').write_bytes(LC_RECORD)

                async def docker_cp(self_, source, target):
                    plant_n1(target, canary)

                with patch.object(DockerEnvironment, 'download_dir', new=docker_cp):
                    asyncio.run(env.download_dir('/logs/agent', agent))
                kinds = set(tree(agent).values())
                self.assertEqual(kinds, {'dir', 'file'})
                self.assertEqual((agent / 'entry-provenance.json').read_bytes(), LC_RECORD)
                self.assertEqual(canary.read_bytes(), PLANTED)
                private = env.trial_paths.trial_dir / dig.PRIVATE_DIRNAME / 'sandbox'
                saved = json.loads((private / 'host-transfers.json').read_text())
                self.assertEqual(saved[-1]['source'], '/logs/agent')
                self.assertIn('sacrifice-link', {r['path'] for r in saved[-1]['rejected']})
                self.assertEqual([p.name for p in private.iterdir() if p.name.startswith('transfer-')], [])

    def test_adapter_file_download_cannot_return_a_link(self):
        root = self.tmp()
        canary = victim(root, 'canary.txt')
        env = legacy_environment(self, root)
        agent = env.trial_paths.agent_dir

        async def docker_cp(self_, source, target):
            os.symlink(canary, target)

        with patch.object(DockerEnvironment, 'download_file', new=docker_cp):
            asyncio.run(env.download_file('/tmp/lcx/exit.txt', agent / 'exit.txt'))
        self.assertFalse(os.path.lexists(agent / 'exit.txt'))
        self.assertEqual(canary.read_bytes(), PLANTED)

        async def regular(self_, source, target):
            Path(target).write_bytes(b'exit=0\n')

        with patch.object(DockerEnvironment, 'download_file', new=regular):
            asyncio.run(env.download_file('/tmp/lcx/exit.txt', agent / 'exit.txt'))
        self.assertEqual((agent / 'exit.txt').read_bytes(), b'exit=0\n')


if __name__ == '__main__':
    unittest.main()

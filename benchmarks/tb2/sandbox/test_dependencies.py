import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
from dependencies import build_plan, DependencyInstallError, Artifact


class DependencyTests(unittest.TestCase):
    def test_lock_must_match_frozen_hash_not_just_current_bytes(self):
        with tempfile.TemporaryDirectory() as root:
            base=Path(root);deps=base/'deps';deps.mkdir()
            frozen=base/'tb2-formal-baseline-20261105';frozen.mkdir()
            (frozen/'DEPENDENCY_LOCKS.json').write_text(json.dumps([{'task':'synthetic','sha256':'0'*64}]))
            lock=deps/'requirements.lock';lock.write_text('pytest==8.4.1 \\\n --hash=sha256:'+'a'*64+'\n')
            apt=deps/'apt.json';apt.write_text(json.dumps([{'task':'synthetic','status':'NOT_REQUIRED','files':[]}]))
            manifest=deps/'manifest.json';manifest.write_text('[]')
            row={'file':'wheel','sha256':'a'*64};fake=Artifact('file',lock,'a'*64,lock.stat().st_size)
            with patch('dependencies._locate',return_value=(deps,deps,apt)),patch('dependencies.resolve_lock',return_value=lock),patch('dependencies._load_manifest',return_value=(manifest,{'/artifacts/uv':row,'/artifacts/uvx':row,'/artifacts/python-runtime.tar.gz':row},{'a'*64:row})),patch('dependencies._artifact',return_value=fake):
                with self.assertRaisesRegex(DependencyInstallError,'differs from frozen baseline'):
                    build_plan(deps,'synthetic',verify=False)


if __name__=='__main__':unittest.main()

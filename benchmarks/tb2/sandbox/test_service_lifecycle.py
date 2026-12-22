import hashlib
import json
from pathlib import Path
import tempfile
import threading
import unittest
import urllib.error
import urllib.request

from artifact_server import server
from secure_docker import launch_candidates


class ServiceSelectionTests(unittest.TestCase):
    def test_title_rewritten_daemon_never_relaunches_the_emulator(self):
        candidates = launch_candidates({'argv': ['sshd: /usr/sbin/sshd -D [listener] 0 of 10-100 startups'],
                                        'exe': '/run/rosetta/rosetta'})
        self.assertEqual(candidates, [['/usr/sbin/sshd', '-D'], ['sshd']])
        self.assertEqual(launch_candidates({'argv': ['python3', 'app.py'], 'exe': '/run/rosetta/rosetta'}),
                         [['python3', 'app.py']])


class HfMirrorTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        root = Path(self.tmp.name)
        (root / 'files').mkdir()
        body = b'{"architectures": []}'
        (root / 'files' / 'config.json').write_bytes(body)
        tree = [{'type': 'file', 'path': 'config.json', 'oid': 'x', 'size': len(body)}]
        (root / 'tree.json').write_text(json.dumps(tree))
        (root / 'info.json').write_text('{"id": "org/model"}')
        sha = lambda p: hashlib.sha256((root / p).read_bytes()).hexdigest()
        (root / 'm.json').write_text(json.dumps({'repo_id': 'org/model', 'aliases': ['model'], 'revision': 'a' * 40,
            'revision_api': 'info.json', 'revision_api_sha256': sha('info.json'), 'tree_api': 'tree.json',
            'tree_api_sha256': sha('tree.json'), 'files': [{'path': 'config.json', 'bytes': len(body),
            'sha256': hashlib.sha256(body).hexdigest(), 'lfs_sha256': None, 'git_blob_oid': 'x'}]}))
        (root / 'deps.json').write_text('[]')
        self.httpd = server(root / 'deps.json', root / 'log.jsonl', 0, root / 'm.json')
        threading.Thread(target=self.httpd.serve_forever, daemon=True).start()
        self.base = 'http://127.0.0.1:%d' % self.httpd.server_address[1]
        self.opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))

    def tearDown(self):
        self.httpd.shutdown()
        self.httpd.server_close()
        self.tmp.cleanup()

    def status(self, path, method='GET'):
        try:
            response = self.opener.open(urllib.request.Request(self.base + path, method=method))
            return response.status, response.headers
        except urllib.error.HTTPError as exc:
            return exc.code, exc.headers

    def test_pinned_file_and_hub_error_codes(self):
        code, headers = self.status('/hf/model/resolve/main/config.json', 'HEAD')
        self.assertEqual((code, headers['X-Repo-Commit']), (200, 'a' * 40))
        code, headers = self.status('/hf/org/model/resolve/main/missing.json')
        self.assertEqual((code, headers['X-Error-Code']), (404, 'EntryNotFound'))
        code, headers = self.status('/hf/api/models/model/tree/main/absent?recursive=False')
        self.assertEqual((code, headers['X-Error-Code']), (404, 'EntryNotFound'))
        self.assertEqual(self.status('/hf/org/model/resolve/' + 'b' * 40 + '/config.json')[0], 404)
        self.assertEqual(self.status('/hf/other/repo/resolve/main/config.json')[1]['X-Error-Code'], 'RepoNotFound')
        self.assertEqual(self.status('/hf/org/model/resolve/main/config.json', 'POST')[0], 403)

    def test_tampered_mirror_file_refuses_to_start(self):
        (Path(self.tmp.name) / 'files' / 'config.json').write_bytes(b'{"tampered": true}')
        with self.assertRaises(ValueError):
            server(Path(self.tmp.name) / 'deps.json', Path(self.tmp.name) / 'log2.jsonl', 0, Path(self.tmp.name) / 'm.json')


if __name__ == '__main__':
    unittest.main()

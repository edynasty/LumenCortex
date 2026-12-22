import json
from pathlib import Path
import socket
import ssl
import tempfile
import threading
import time
import unittest
from unittest.mock import patch

from pipeline import workspace_root
from pypi_proxy import Registries, certificate_authority, server

POLICY = json.loads((workspace_root() / 'bench/evidence/tb2-pytorch-fair-retest-r4-1-20261106/'
                     'pypi-policy/AGENT_PACKAGE_NETWORK_POLICY.json').read_text())
HASHED = '/packages/3a/4b/' + 'c' * 60 + '/'


class RegistryRuleTests(unittest.TestCase):
    rules = Registries(POLICY['registries'])

    def test_any_project_name_and_version_is_a_registry_route(self):
        for host, path in [('pypi.org', '/simple/'), ('pypi.org', '/simple/never-heard-of-it/'),
                           ('pypi.org', '/simple/Some.Project_x'), ('pypi.org', '/pypi/whatever/json'),
                           ('pypi.org', '/pypi/whatever/0.0.1rc1/json'),
                           ('files.pythonhosted.org', HASHED + 'anything-9.9.9-py3-none-any.whl'),
                           ('files.pythonhosted.org', HASHED + 'anything-9.9.9-py3-none-any.whl.metadata'),
                           ('files.pythonhosted.org', HASHED + 'anything-9.9.9.tar.gz'),
                           ('files.pythonhosted.org', '/packages/source/a/anything/anything-1.0.zip'),
                           ('download.pytorch.org', '/whl/cpu/'), ('download.pytorch.org', '/whl/cpu/some-lib/'),
                           ('download.pytorch.org', '/whl/Some_Lib-1.0-py3-none-any.whl'),
                           ('download-r2.pytorch.org', '/whl/cpu/x-2.7.1%2Bcpu-cp313-cp313-manylinux_2_28_x86_64.whl'),
                           ('download-r2.pytorch.org', '/whl/cpu/x-2.7.1%2Bcpu-cp313-cp313-manylinux_2_28_x86_64.whl.metadata')]:
            self.assertIsNone(self.rules.allowed(host, path), (host, path))

    def test_non_registry_targets_refused(self):
        for host, path in [('www.google.com', '/search'), ('github.com', '/'), ('pypi.org', '/project/numpy/'),
                           ('pypi.org', '/search/?q=x'), ('pypi.org', '/simple/x/?q=1'), ('pypi.org', '/simple/../x/'),
                           ('pypi.org', '/simple/%2e%2e/'), ('pypi.org', '/simple/a%2Fb/'), ('pypi.org', 'https://pypi.org/simple/'),
                           ('files.pythonhosted.org', HASHED + 'notes.txt'), ('files.pythonhosted.org', '/'),
                           ('download.pytorch.org', '/whl/cu121/'), ('download.pytorch.org', '/'),
                           ('download.pytorch.org', '/libtorch/cpu/libtorch.zip'), ('download-r2.pytorch.org', '/whl/cpu/')]:
            self.assertIsNotNone(self.rules.allowed(host, path), (host, path))


class TunnelTests(unittest.TestCase):
    """Refusals happen before any upstream request; the upstream proxy is a dead port."""

    @classmethod
    def setUpClass(cls):
        cls.tmp = tempfile.TemporaryDirectory()
        root = Path(cls.tmp.name)
        cls.ca, _ = certificate_authority(root / 'ca')
        (root / 'policy.json').write_text(json.dumps({**POLICY, 'ca_cert': 'ca/ca.crt', 'ca_key': 'ca/ca.key'}))
        cls.log = root / 'access.jsonl'
        cls.httpd = server(root / 'policy.json', cls.log, 0, 'http://127.0.0.1:9')
        cls.port = cls.httpd.server_address[1]
        threading.Thread(target=cls.httpd.serve_forever, daemon=True).start()

    @classmethod
    def tearDownClass(cls):
        cls.httpd.shutdown()
        cls.httpd.server_close()
        cls.httpd.registry_log.close()
        cls.tmp.cleanup()

    def raw(self, request):
        with socket.create_connection(('127.0.0.1', self.port), 5) as conn:
            conn.sendall(request.encode())
            return int(conn.recv(256).split()[1])

    def tunnel(self, host):
        conn = socket.create_connection(('127.0.0.1', self.port), 5)
        conn.sendall(('CONNECT %s:443 HTTP/1.1\r\nHost: %s:443\r\n\r\n' % (host, host)).encode())
        head = conn.recv(256)
        self.assertEqual(int(head.split()[1]), 200)
        context = ssl.create_default_context(cafile=str(self.ca))
        return context.wrap_socket(conn, server_hostname=host)

    def inner(self, tls, method, path, host='pypi.org'):
        tls.sendall(('%s %s HTTP/1.1\r\nHost: %s\r\n\r\n' % (method, path, host)).encode())
        return int(tls.recv(256).split()[1])

    def test_non_registry_connect_and_plain_requests_refused(self):
        self.assertEqual(self.raw('CONNECT example.com:443 HTTP/1.1\r\n\r\n'), 403)
        rows = [json.loads(line) for line in self.log.read_text().splitlines()]
        self.assertTrue(any(r['event'] == 'refused' and r['target'] == 'example.com:443' and r['reason'] for r in rows))
        self.assertEqual(self.raw('CONNECT www.google.com:443 HTTP/1.1\r\n\r\n'), 403)
        self.assertEqual(self.raw('CONNECT 151.101.0.223:443 HTTP/1.1\r\n\r\n'), 403)
        self.assertEqual(self.raw('CONNECT [2a04:4e42::223]:443 HTTP/1.1\r\n\r\n'), 403)
        self.assertEqual(self.raw('CONNECT pypi.org:80 HTTP/1.1\r\n\r\n'), 403)
        self.assertEqual(self.raw('GET http://pypi.org/simple/ HTTP/1.1\r\nHost: pypi.org\r\n\r\n'), 403)
        self.assertEqual(self.raw('GET /simple/numpy/ HTTP/1.1\r\nHost: pypi.org\r\n\r\n'), 403)

    def test_registry_tunnel_is_tls_terminated_and_path_checked(self):
        with self.tunnel('pypi.org') as tls:
            self.assertEqual(tls.getpeercert()['subject'][0][0][1], 'pypi.org')
            self.assertEqual(self.inner(tls, 'GET', '/project/numpy/'), 403)
        with self.tunnel('pypi.org') as tls:
            # Host header spoofing does not change the tunnel's registry.
            self.assertEqual(self.inner(tls, 'GET', '/search?q=x', host='www.google.com'), 403)
        with self.tunnel('pypi.org') as tls:
            self.assertEqual(self.inner(tls, 'POST', '/simple/numpy/'), 405)
        with self.tunnel('pypi.org') as tls:
            self.assertEqual(self.inner(tls, 'CONNECT', 'example.com:443'), 405)

    def test_allowed_route_goes_upstream_and_failures_are_logged(self):
        with self.tunnel('pypi.org') as tls:
            tls.settimeout(10)
            tls.sendall(b'GET /simple/anything/ HTTP/1.1\r\nHost: pypi.org\r\n\r\n')
            self.assertEqual(tls.recv(256), b'')  # dead upstream proxy: connection closed, not a fake 200
        rows = [json.loads(line) for line in self.log.read_text().splitlines()]
        self.assertTrue(any(r['event'] == 'upstream_error' and r['path'] == '/simple/anything/' for r in rows))
        self.assertFalse(any(r['event'] == 'request' and r.get('status') == 200 for r in rows))
        self.assertTrue(any(r['event'] == 'connect' and r['host'] == 'pypi.org' for r in rows))

    def test_client_closing_mid_body_is_not_an_upstream_error(self):
        class Body:
            status, reason = 200, 'OK'
            sent = 0

            def getheader(self, name, default=None):
                return {'Content-Length': str(64 << 20), 'Content-Type': 'text/html'}.get(name, default)

            def read(self, n=-1):
                Body.sent += 1
                return b'x' * (1 << 20) if Body.sent <= 64 else b''

        class Upstream:
            def __init__(self, *args, **kwargs):
                pass

            def set_tunnel(self, *args):
                pass

            def request(self, *args, **kwargs):
                pass

            def getresponse(self):
                return Body()

            def close(self):
                pass

        with patch('pypi_proxy.http.client.HTTPSConnection', Upstream):
            with self.tunnel('pypi.org') as tls:
                tls.sendall(b'GET /simple/closer/ HTTP/1.1\r\nHost: pypi.org\r\n\r\n')
                self.assertEqual(int(tls.recv(256).split()[1]), 200)
            deadline = time.time() + 20
            while time.time() < deadline:
                rows = [json.loads(line) for line in self.log.read_text().splitlines()]
                mine = [r for r in rows if r.get('path') == '/simple/closer/']
                if mine:
                    break
                time.sleep(0.1)
        self.assertEqual([(r['event'], r['status']) for r in mine], [('client_disconnected', 200)])
        self.assertLess(mine[0]['bytes'], 64 << 20)


if __name__ == '__main__':
    unittest.main()

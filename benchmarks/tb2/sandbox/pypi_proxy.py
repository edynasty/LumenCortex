"""Generic Python package registry proxy for Agent containers; never a general web proxy.

Agents reach it as ``HTTPS_PROXY``. Only ``CONNECT <registry-host>:443`` for the
hosts in the policy's ``registries`` is accepted; TLS is terminated with a
per-cohort CA that the Agent container trusts, so every inner request path is
checked against that registry's path rules (simple index PEP 503/691, JSON
metadata, distribution files and PEP 658 ``.metadata``). Package names and
versions are never restricted. Redirects are not followed here: a ``Location``
is passed back only if its host and path are themselves allowed. Every CONNECT
and request is logged as JSON lines (time, method, host, path, upstream,
status, bytes, body SHA-256, refusal reason). A client that closes mid-body is
``client_disconnected`` (upstream status kept); only upstream faults are
``upstream_error``.

Adding a registry is a policy change: a new ``registries`` row, reviewed and
bound into the cohort's provenance hash like every other environment input.
"""
import argparse
import datetime
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import http.client
import ipaddress
import json
from pathlib import Path
import re
import socketserver
import ssl
import threading
import time
from urllib.parse import unquote, urlsplit

FORWARD_REQUEST = ('Accept', 'Accept-Encoding', 'Range', 'If-None-Match', 'If-Modified-Since', 'User-Agent', 'Cache-Control')
FORWARD_RESPONSE = ('Content-Type', 'Content-Length', 'Content-Encoding', 'Content-Range', 'Accept-Ranges', 'ETag',
                    'Last-Modified', 'Cache-Control', 'Age', 'Expires', 'Vary')


class ClientGone(Exception):
    """Writing to the Agent-side socket failed; the upstream response was fine."""


class Registries:
    def __init__(self, rows):
        self.rules = {row['host']: [re.compile(p) for p in row['paths']] for row in rows}
        self.names = {row['host']: row['name'] for row in rows}

    def allowed(self, host, path):
        """None if ``host``/``path`` is a registry route, else the refusal reason."""
        if host not in self.rules:
            return 'host not a registered package registry'
        if not path.startswith('/') or '?' in path or '#' in path:
            return 'query/fragment or non origin-form path'
        decoded = unquote(path)
        if '%2f' in path.lower() or '%5c' in path.lower() or '\\' in decoded or '//' in decoded \
                or any(part in ('.', '..') for part in decoded.split('/')):
            return 'path traversal or encoded separator'
        if not any(rule.fullmatch(path) for rule in self.rules[host]):
            return 'path not a package-registry route'
        return None


def certificate_authority(directory, days=30):
    """Create a fresh CA (key 0600) for one cohort; returns (cert path, key path)."""
    from cryptography import x509
    from cryptography.hazmat.primitives import hashes, serialization
    from cryptography.hazmat.primitives.asymmetric import ec
    from cryptography.x509.oid import NameOID
    directory = Path(directory)
    directory.mkdir(parents=True, exist_ok=False)
    key = ec.generate_private_key(ec.SECP256R1())
    name = x509.Name([x509.NameAttribute(NameOID.COMMON_NAME, 'LumenCortex TB2 package registry CA')])
    now = datetime.datetime.now(datetime.timezone.utc)
    cert = (x509.CertificateBuilder().subject_name(name).issuer_name(name).public_key(key.public_key())
            .serial_number(x509.random_serial_number()).not_valid_before(now - datetime.timedelta(minutes=5))
            .not_valid_after(now + datetime.timedelta(days=days))
            .add_extension(x509.BasicConstraints(ca=True, path_length=0), critical=True)
            .add_extension(x509.KeyUsage(digital_signature=False, content_commitment=False, key_encipherment=False,
                                         data_encipherment=False, key_agreement=False, key_cert_sign=True, crl_sign=True,
                                         encipher_only=False, decipher_only=False), critical=True)
            .add_extension(x509.SubjectKeyIdentifier.from_public_key(key.public_key()), critical=False)
            .sign(key, hashes.SHA256()))
    key_path, cert_path = directory / 'ca.key', directory / 'ca.crt'
    key_path.touch(mode=0o600)
    key_path.write_bytes(key.private_bytes(serialization.Encoding.PEM, serialization.PrivateFormat.PKCS8,
                                           serialization.NoEncryption()))
    cert_path.write_bytes(cert.public_bytes(serialization.Encoding.PEM))
    return cert_path, key_path


def _leaf_contexts(hosts, ca_cert, ca_key, workdir):
    """One TLS server context per registry host, signed by the cohort CA."""
    from cryptography import x509
    from cryptography.hazmat.primitives import hashes, serialization
    from cryptography.hazmat.primitives.asymmetric import ec
    from cryptography.x509.oid import ExtendedKeyUsageOID, NameOID
    authority = x509.load_pem_x509_certificate(Path(ca_cert).read_bytes())
    signer = serialization.load_pem_private_key(Path(ca_key).read_bytes(), None)
    now = datetime.datetime.now(datetime.timezone.utc)
    contexts = {}
    for host in hosts:
        key = ec.generate_private_key(ec.SECP256R1())
        cert = (x509.CertificateBuilder().subject_name(x509.Name([x509.NameAttribute(NameOID.COMMON_NAME, host)]))
                .issuer_name(authority.subject).public_key(key.public_key()).serial_number(x509.random_serial_number())
                .not_valid_before(now - datetime.timedelta(minutes=5)).not_valid_after(authority.not_valid_after_utc)
                .add_extension(x509.SubjectAlternativeName([x509.DNSName(host)]), critical=False)
                .add_extension(x509.BasicConstraints(ca=False, path_length=None), critical=True)
                .add_extension(x509.ExtendedKeyUsage([ExtendedKeyUsageOID.SERVER_AUTH]), critical=False)
                .add_extension(x509.KeyUsage(digital_signature=True, content_commitment=False, key_encipherment=False,
                                             data_encipherment=False, key_agreement=False, key_cert_sign=False,
                                             crl_sign=False, encipher_only=False, decipher_only=False), critical=True)
                .add_extension(x509.SubjectKeyIdentifier.from_public_key(key.public_key()), critical=False)
                .add_extension(x509.AuthorityKeyIdentifier.from_issuer_public_key(signer.public_key()), critical=False)
                .sign(signer, hashes.SHA256()))
        chain = Path(workdir) / (host + '.pem')
        chain.touch(mode=0o600)
        chain.write_bytes(key.private_bytes(serialization.Encoding.PEM, serialization.PrivateFormat.PKCS8,
                                            serialization.NoEncryption())
                          + cert.public_bytes(serialization.Encoding.PEM))
        context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        context.minimum_version = ssl.TLSVersion.TLSv1_2
        context.set_alpn_protocols(['http/1.1'])
        context.load_cert_chain(chain)
        chain.unlink()
        contexts[host] = context
    return contexts


def _upstream_context():
    try:
        import certifi
        return ssl.create_default_context(cafile=certifi.where())
    except ImportError:
        return ssl.create_default_context()


def server(policy_path, log_path, port, upstream_proxy=None):
    import tempfile
    policy = json.loads(Path(policy_path).read_text())
    base = Path(policy_path).parent
    registries = Registries(policy['registries'])
    with tempfile.TemporaryDirectory(prefix='lc-registry-') as workdir:
        contexts = _leaf_contexts(list(registries.rules), base / policy['ca_cert'], base / policy['ca_key'], workdir)
    upstream_tls = _upstream_context()
    tunnel = urlsplit(upstream_proxy) if upstream_proxy else None
    lock = threading.Lock()
    log = Path(log_path).open('a')

    def record(**row):
        row['ts'] = time.time()
        with lock:
            log.write(json.dumps(row, sort_keys=True) + '\n')
            log.flush()

    def upstream_connection(host):
        if tunnel is None:
            return http.client.HTTPSConnection(host, 443, timeout=120, context=upstream_tls)
        connection = http.client.HTTPSConnection(tunnel.hostname, tunnel.port, timeout=120, context=upstream_tls)
        connection.set_tunnel(host, 443)
        return connection

    class Handler(BaseHTTPRequestHandler):
        protocol_version = 'HTTP/1.1'
        tunnel_host = None

        timeout = 300  # idle keep-alive tunnels end; the TLS socket inherits it

        def log_message(self, *args):
            pass

        def refuse(self, code, reason, **extra):
            record(event='refused', method=self.command, host=self.tunnel_host, target=self.path[:300], status=code,
                   reason=reason, client=self.client_address[0], **extra)
            body = (reason + '\n').encode()
            self.send_response(code)
            self.send_header('Content-Type', 'text/plain')
            self.send_header('Content-Length', str(len(body)))
            self.end_headers()
            if self.command != 'HEAD':
                self.wfile.write(body)

        def do_CONNECT(self):
            if self.tunnel_host is not None:
                return self.refuse(405, 'nested CONNECT refused')
            host, _, port = self.path.rpartition(':')
            host = host.strip('[]').lower()
            try:
                ipaddress.ip_address(host)
                literal = True
            except ValueError:
                literal = False
            if literal or port != '443' or host not in contexts:
                self.refuse(403, 'CONNECT target not a registered package registry on 443')
                self.close_connection = True
                return
            self.send_response(200, 'Connection Established')
            self.end_headers()
            self.wfile.flush()
            try:
                tls = contexts[host].wrap_socket(self.connection, server_side=True)
            except (ssl.SSLError, OSError) as exc:
                record(event='tls_failed', host=host, client=self.client_address[0], error=type(exc).__name__ + ': ' + str(exc)[:200])
                self.close_connection = True
                return
            record(event='connect', host=host, status=200, client=self.client_address[0])
            self.tunnel_host = host
            self.connection = tls
            self.rfile = tls.makefile('rb', self.rbufsize)
            self.wfile = socketserver._SocketWriter(tls)
            self.close_connection = False
            try:
                while not self.close_connection:
                    self.handle_one_request()
            finally:
                self.wfile.flush()
                tls.close()

        def serve(self):
            if self.tunnel_host is None:
                self.close_connection = True
                return self.refuse(403, 'only CONNECT to a package registry is accepted')
            reason = registries.allowed(self.tunnel_host, self.path)
            if reason:
                return self.refuse(403, reason)
            headers = {name: self.headers[name] for name in FORWARD_REQUEST if self.headers.get(name)}
            headers['Host'] = self.tunnel_host
            upstream = 'https://' + self.tunnel_host + self.path
            digest, size, response = hashlib.sha256(), 0, None
            connection = upstream_connection(self.tunnel_host)

            def send(data):
                try:
                    self.wfile.write(data)
                except OSError as exc:
                    raise ClientGone(exc) from exc
            try:
                connection.request(self.command, self.path, headers=headers)
                response = connection.getresponse()
                location = response.getheader('Location')
                if location:
                    target = urlsplit(location if '://' in location else 'https://' + self.tunnel_host + location)
                    why = 'redirect scheme not https' if target.scheme != 'https' else \
                        registries.allowed((target.hostname or '').lower(), target.path + ('?' + target.query if target.query else ''))
                    if why:
                        response.read()
                        return self.refuse(502, 'redirect refused: ' + why, upstream=upstream, location=location[:300])
                self.send_response(response.status, response.reason)
                for name in FORWARD_RESPONSE:
                    value = response.getheader(name)
                    if value is not None:
                        self.send_header(name, value)
                if location:
                    self.send_header('Location', location)
                chunked = response.getheader('Content-Length') is None and self.command != 'HEAD' \
                    and response.status not in (204, 304)
                if chunked:
                    self.send_header('Transfer-Encoding', 'chunked')
                self.end_headers()
                while self.command != 'HEAD':
                    chunk = response.read(1 << 20)
                    if not chunk:
                        break
                    digest.update(chunk)
                    size += len(chunk)
                    send(b'%x\r\n%s\r\n' % (len(chunk), chunk) if chunked else chunk)
                if chunked:
                    send(b'0\r\n\r\n')
            except ClientGone as gone:
                # The client closed mid-body; upstream was fine. Status is what was already sent to the client.
                record(event='client_disconnected', method=self.command, host=self.tunnel_host, path=self.path, upstream=upstream,
                       status=response.status, bytes=size, error=type(gone.__cause__).__name__ + ': ' + str(gone.__cause__)[:200])
                self.close_connection = True
                return
            except (OSError, http.client.HTTPException) as exc:
                record(event='upstream_error', method=self.command, host=self.tunnel_host, path=self.path, upstream=upstream,
                       status=502, bytes=size, error=type(exc).__name__ + ': ' + str(exc)[:200])
                self.close_connection = True
                return
            finally:
                connection.close()
            record(event='request', method=self.command, host=self.tunnel_host, path=self.path, upstream=upstream,
                   registry=registries.names[self.tunnel_host], status=response.status, bytes=size,
                   sha256=digest.hexdigest() if self.command == 'GET' else None, range=headers.get('Range'),
                   accept=headers.get('Accept'), content_type=response.getheader('Content-Type'),
                   location=location, client=self.client_address[0])

        do_GET = do_HEAD = serve

        def do_other(self):
            self.refuse(405, 'method refused')

        do_POST = do_PUT = do_DELETE = do_PATCH = do_OPTIONS = do_TRACE = do_other

    httpd = ThreadingHTTPServer(('0.0.0.0', port), Handler)
    httpd.daemon_threads = True
    httpd.registry_log = log
    return httpd


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = parser.add_subparsers(dest='command', required=True)
    ca = sub.add_parser('ca-init')
    ca.add_argument('--output', type=Path, required=True)
    serve = sub.add_parser('serve')
    serve.add_argument('--policy', type=Path, required=True)
    serve.add_argument('--log', type=Path, required=True)
    serve.add_argument('--port', type=int, default=18282)
    args = parser.parse_args()
    if args.command == 'ca-init':
        print(*certificate_authority(args.output))
    else:
        policy = json.loads(args.policy.read_text())
        server(args.policy, args.log, args.port, policy.get('upstream_proxy')).serve_forever()

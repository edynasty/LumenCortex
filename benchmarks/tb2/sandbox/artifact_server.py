"""No CONNECT/forward proxy: serve only hash-pinned, pre-fetched dependency bytes.

Optionally also serves ONE frozen Hugging Face model revision under ``/hf/`` in
the subset of the Hub HTTP protocol that ``huggingface_hub`` uses for
``HF_ENDPOINT`` downloads (revision info, HEAD/GET ``resolve``). Every file is
verified against its recorded SHA-256 at startup; nothing is fetched remotely.
"""
import argparse
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
from pathlib import Path
import shutil
from urllib.parse import unquote, urlsplit


def _hf_mirror(manifest):
    manifest = Path(manifest).resolve()
    spec = json.loads(manifest.read_text())
    root = manifest.parent / 'files'
    revision = spec['revision']
    if len(revision) != 40 or any(c not in '0123456789abcdef' for c in revision):
        raise ValueError('HF mirror must pin a full commit sha')
    files = {}
    for row in spec['files']:
        path = row['path']
        if path.startswith('/') or '..' in path.split('/'):
            raise ValueError('invalid HF mirror path')
        source = (root / path).resolve()
        if not source.is_relative_to(root) or source.is_symlink():
            raise ValueError('HF mirror file escapes mirror directory')
        digest = hashlib.sha256()
        with source.open('rb') as handle:
            for block in iter(lambda: handle.read(1 << 20), b''):
                digest.update(block)
        if digest.hexdigest() != row['sha256'] or source.stat().st_size != row['bytes']:
            raise ValueError('HF mirror digest mismatch: ' + path)
        files[path] = (source, row['bytes'], row['lfs_sha256'] or row['git_blob_oid'])
    info = (manifest.parent / spec['revision_api']).read_bytes()
    tree = (manifest.parent / spec['tree_api']).read_bytes()
    if (hashlib.sha256(info).hexdigest() != spec['revision_api_sha256']
            or hashlib.sha256(tree).hexdigest() != spec['tree_api_sha256']):
        raise ValueError('HF revision/tree API snapshot digest mismatch')
    tree = json.loads(tree)
    if {e['path'] for e in tree if e['type'] == 'file'} != set(files):
        raise ValueError('HF tree snapshot differs from pinned files')
    return {'repos': {spec['repo_id'], *spec.get('aliases', [])}, 'revision': revision,
            'files': files, 'info': info, 'tree': tree}


def server(manifest, log, port=18281, hf_manifest=None):
    manifest = Path(manifest).resolve()
    rows = json.loads(manifest.read_text())
    blobs = {}
    for row in rows:
        route = row["path"]
        if (not route.startswith("/artifacts/") or ".." in route or "?" in route
                or any(s in route.lower() for s in ("solution.sh", "test_outputs.py", "terminal-bench"))):
            raise ValueError("invalid dependency artifact route")
        file = (manifest.parent / row["file"]).resolve()
        if not file.is_relative_to(manifest.parent) or file.is_symlink():
            raise ValueError("dependency file escapes artifact directory")
        body = file.read_bytes()
        if hashlib.sha256(body).hexdigest() != row["sha256"]:
            raise ValueError("dependency digest mismatch")
        if route in blobs:
            raise ValueError("duplicate artifact route")
        blobs[route] = body
    hf = _hf_mirror(hf_manifest) if hf_manifest else None

    def hf_route(command, raw):
        """(status, headers, body bytes | (path, offset, length) | None) for /hf/ routes."""
        path = unquote(urlsplit(raw).path)[len('/hf/'):]
        if command not in ('GET', 'HEAD'):
            return 403, {}, None
        if path.startswith('api/models/'):
            rest = path[len('api/models/'):]
            repo = next((r for r in hf['repos'] if rest == r or rest.startswith(r + '/')), None)
            if repo is None:
                return 404, {'X-Error-Code': 'RepoNotFound'}, None
            tail = rest[len(repo):].strip('/')
            if tail in ('', 'revision/main', 'revision/' + hf['revision']):
                return 200, {'Content-Type': 'application/json'}, hf['info']
            if tail.startswith('tree/'):
                revision, _, folder = tail[len('tree/'):].partition('/')
                if revision not in ('main', hf['revision']):
                    return 404, {'X-Error-Code': 'RevisionNotFound'}, None
                folder = folder.strip('/')
                recursive = 'recursive=true' in urlsplit(raw).query.lower()
                entries = [e for e in hf['tree'] if (e['path'].startswith(folder + '/') if folder else True)
                           and (recursive or '/' not in e['path'][len(folder) + 1 if folder else 0:])]
                if folder and not entries:
                    message = json.dumps({'error': folder + ' does not exist on "' + revision + '"'}).encode()
                    return 404, {'X-Error-Code': 'EntryNotFound', 'Content-Type': 'application/json'}, message
                return 200, {'Content-Type': 'application/json'}, json.dumps(entries).encode()
            return 404, {'X-Error-Code': 'EntryNotFound'}, None
        for repo in hf['repos']:
            prefix = repo + '/resolve/'
            if not path.startswith(prefix):
                continue
            revision, _, filename = path[len(prefix):].partition('/')
            if revision not in ('main', hf['revision']):
                return 404, {'X-Error-Code': 'RevisionNotFound'}, None
            if filename not in hf['files']:
                return 404, {'X-Error-Code': 'EntryNotFound', 'X-Repo-Commit': hf['revision']}, None
            source, size, etag = hf['files'][filename]
            headers = {'X-Repo-Commit': hf['revision'], 'ETag': '"' + etag + '"',
                       'Content-Type': 'application/octet-stream', 'Accept-Ranges': 'bytes'}
            return 200, headers, (source, 0, size)
        return 404, {'X-Error-Code': 'RepoNotFound'}, None

    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def handle_request(self):
            headers, payload = {}, None
            if hf is not None and self.path.startswith('/hf/'):
                status, headers, payload = hf_route(self.command, self.path)
                if isinstance(payload, tuple) and self.headers.get('Range', '').startswith('bytes='):
                    start = self.headers['Range'][6:].split('-')[0]
                    if start.isdigit() and int(start) < payload[2]:
                        status, payload = 206, (payload[0], int(start), payload[2] - int(start))
                        headers['Content-Range'] = 'bytes %s-%d/%d' % (start, payload[2] + payload[1] - 1, payload[1] + payload[2])
            else:
                payload = blobs.get(self.path) if self.command == "GET" else None
                status = 200 if payload is not None else 403
            length = payload[2] if isinstance(payload, tuple) else len(payload or b'')
            with Path(log).open("a") as out:
                out.write(json.dumps({"method": self.command, "path": self.path,
                    "status": status, "bytes": length if self.command != 'HEAD' else 0,
                    "client": self.client_address[0]}) + "\n")
            self.send_response(status)
            for name, value in headers.items():
                self.send_header(name, value)
            self.send_header("Content-Length", str(length))
            self.end_headers()
            if self.command == 'HEAD' or payload is None:
                return
            if isinstance(payload, tuple):
                with payload[0].open('rb') as handle:
                    handle.seek(payload[1])
                    shutil.copyfileobj(handle, self.wfile, 1 << 20)
            else:
                self.wfile.write(payload)

        do_GET = do_POST = do_CONNECT = do_HEAD = do_PUT = do_DELETE = handle_request

    return ThreadingHTTPServer(("0.0.0.0", port), Handler)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("manifest", type=Path)
    parser.add_argument("--log", required=True, type=Path)
    parser.add_argument("--port", type=int, default=18281)
    parser.add_argument("--hf-manifest", type=Path)
    args = parser.parse_args()
    server(args.manifest, args.log, args.port, args.hf_manifest).serve_forever()

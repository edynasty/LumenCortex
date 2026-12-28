"""Offline install.sh integration tests: python3 scripts/install_test.py."""
import hashlib
from http.server import BaseHTTPRequestHandler, HTTPServer
import io
import os
from pathlib import Path
import subprocess
import tarfile
import tempfile
import threading
import unittest


INSTALLER = Path(__file__).with_name("install.sh")
TAG = "v1.2.3"
RELEASES = "/mirror/core/releases"
DOWNLOAD = f"{RELEASES}/download/{TAG}/"
ARCH = {"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64"}
HOST = os.uname()
ASSET = f"lcx_{TAG[1:]}_{HOST.sysname.lower()}_{ARCH.get(HOST.machine)}.tar.gz"


def archive(exit_code=0, traversal=False, comment=""):
    script = (f'#!/bin/sh\n# {comment}\n[ "$*" = --version ] || exit 2\n'
              f'echo probed >> "$HOME/probe"\necho lcx {TAG[1:]}\nexit {exit_code}\n').encode()
    data = io.BytesIO()
    with tarfile.open(fileobj=data, mode="w:gz") as tar:
        for name in (["../escaped", "lcx"] if traversal else ["lcx"]):
            entry = tarfile.TarInfo(name)
            entry.mode = 0o755
            entry.size = len(script)
            tar.addfile(entry, io.BytesIO(script))
    return data.getvalue()


class Mirror(BaseHTTPRequestHandler):
    def do_GET(self):
        fixture = self.server.fixture
        fixture.requests.append(self.path)
        if self.headers.get("Authorization") or self.headers.get("Cookie"):
            fixture.authenticated.append(self.path)
        if self.path == RELEASES + "/latest" or self.path == fixture.redirect:
            self.send_response(302)
            self.send_header("Location", fixture.location if self.path != fixture.redirect else fixture.destination)
            self.end_headers()
            return
        body = fixture.files.get(self.path)
        if body is None:
            self.send_error(404)
            return
        self.send_response(200)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        if self.command == "GET":
            self.wfile.write(body)

    do_HEAD = do_GET

    def log_message(self, *args):
        pass


@unittest.skipUnless(HOST.sysname in ("Darwin", "Linux") and HOST.machine in ARCH,
                     "requires a supported installer platform")
class InstallTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.home = Path(temp.name)
        self.target = self.home / "custom bin" / "lcx"
        self.target.parent.mkdir()
        self.target.write_bytes(b"previous binary")
        self.requests = []
        self.redirect = None
        self.authenticated = []
        self.files = {}
        self.publish(archive())
        self.location = RELEASES + "/tag/" + TAG
        server = HTTPServer(("127.0.0.1", 0), Mirror)
        server.fixture = self
        self.origin = f"http://127.0.0.1:{server.server_port}"
        thread = threading.Thread(target=server.serve_forever, args=(0.02,))
        thread.start()
        self.addCleanup(server.server_close)
        self.addCleanup(thread.join)
        self.addCleanup(server.shutdown)

    def publish(self, data):
        self.files[DOWNLOAD + ASSET] = data
        self.files[DOWNLOAD + "SHA256SUMS"] = f"{hashlib.sha256(data).hexdigest()}  {ASSET}\n".encode()

    def install(self, *args, version="", error=False):
        env = dict(PATH=os.environ["PATH"], HOME=str(self.home), TMPDIR=str(self.home),
                   LCX_INSTALL_DIR=str(self.target.parent), LCX_VERSION=version,
                   LCX_RELEASE_URL=self.origin + "/mirror/core", GH_TOKEN="dummy", GITHUB_TOKEN="dummy",
                   all_proxy=self.origin, no_proxy="127.0.0.1")
        result = subprocess.run(["sh", "-s", "--", *args], input=INSTALLER.read_bytes(),
                                cwd=self.home, env=env, capture_output=True, timeout=15)
        output = (result.stdout + result.stderr).decode(errors="replace")
        self.assertFalse(self.authenticated)
        self.assertNotIn("dummy", output)
        if error:
            self.assertNotEqual(result.returncode, 0, output)
            self.assertEqual(self.target.read_bytes(), b"previous binary")
        else:
            self.assertEqual(result.returncode, 0, output)
            self.assertTrue((self.home / "probe").exists(), "missing staged --version probe")
            self.assertEqual(subprocess.check_output([self.target, "--version"], env=env),
                             f"lcx {TAG[1:]}\n".encode())
        return output

    def test_latest(self):
        self.install()
        self.assertCountEqual(self.requests, [RELEASES + "/latest", *self.files])

    def test_pinned_flag(self):
        self.install("--version", TAG)
        self.assertCountEqual(self.requests, self.files.keys())

    def test_pinned_environment(self):
        self.install(version=TAG)
        self.assertCountEqual(self.requests, self.files.keys())

    def test_desktop_latest(self):
        self.location = RELEASES + "/tag/desktop%2Fv2.0.0"
        entries = "".join(f'<entry><link rel="alternate" href="{self.origin}{RELEASES}/tag/{tag}"/></entry>'
                          for tag in ("desktop%2Fv2.0.0", "v2.0.0-rc.1", TAG, "v1.1.0"))
        self.files[RELEASES + ".atom"] = f'<feed xmlns="http://www.w3.org/2005/Atom">{entries}</feed>'.encode()
        self.install()
        self.assertCountEqual(self.requests, [RELEASES + "/latest", *self.files])

    def test_empty_release(self):
        self.location = RELEASES
        self.assertIn("no public lcx release published yet", self.install(error=True))
        self.assertEqual(self.requests, [RELEASES + "/latest"])

    def test_tampered_archive(self):
        # Still a valid, runnable archive: only the published checksum should reject it.
        self.files[DOWNLOAD + ASSET] = archive(comment="tampered")
        self.assertRegex(self.install(error=True).lower(), r"checksum|sha-?256")
        self.assertIn(DOWNLOAD + ASSET, self.requests)
        self.assertFalse((self.home / "probe").exists())

    def test_traversal(self):
        self.publish(archive(traversal=True))
        self.install(error=True)
        self.assertIn(DOWNLOAD + ASSET, self.requests)
        self.assertFalse((self.home / "probe").exists())
        self.assertFalse(list(self.home.rglob("escaped")))

    def test_plaintext_redirect_to_other_authority(self):
        self.redirect = DOWNLOAD + "SHA256SUMS"
        self.destination = self.origin.replace("127.0.0.1", "localhost") + "/other"
        self.files["/other"] = self.files[self.redirect]
        self.assertIn("redirect", self.install(error=True))
        self.assertNotIn("/other", self.requests)

    def test_hung_smoke(self):
        self.publish(archive(comment="hang\nexec sleep 12"))
        self.assertIn("timed out", self.install(error=True))

    def test_failed_smoke(self):
        self.publish(archive(exit_code=1))
        self.install(error=True)
        self.assertTrue((self.home / "probe").exists())


if __name__ == "__main__":
    unittest.main()

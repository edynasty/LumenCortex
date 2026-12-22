import hashlib
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import AsyncMock, Mock, patch

from listener_scan import InventoryError, inventory
from secure_docker import HERE, LISTENER_SCAN_SHA256, PolicyBlocked, SecureDocker


class ProcTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.proc = Path(tmp.name)
        (self.proc / "1/net").mkdir(parents=True)
        (self.proc / "1/fd").mkdir()
        self.tables()

    def tables(self, v4=(), v6=()):
        for name, rows, address in (("tcp", v4, "0100007F"), ("tcp6", v6, "0" * 32)):
            (self.proc / "1/net" / name).write_text("sl local_address rem_address st inode\n" + "".join(
                f"0: {address}:{port:04X} {address}:0000 0A 0:0 0:0 0 0 0 {inode}\n" for port, inode in rows))

    def proc_entry(self, pid, ppid, argv, fds=(), exe="/usr/bin/app", env=None):
        d = self.proc / str(pid)
        (d / "fd").mkdir(parents=True)
        (d / "stat").write_text(f"{pid} (x)y) S {ppid} " + "0 " * 17 + "317")
        (d / "status").write_text(f"PPid:\t{ppid}\nUid:\t33 33 33 33\nGid:\t44 44 44 44\n")
        (d / "cmdline").write_bytes(argv)
        (d / "exe").symlink_to(exe)
        (d / "cwd").symlink_to("/app")
        if env is not None:
            (d / "environ").write_bytes(env)
        for fd, inode in enumerate(fds):
            (d / "fd" / str(fd)).symlink_to(f"socket:[{inode}]")
        return d

    def test_shared_tree_ipv4_ipv6_multisocket_exact_inode_and_root_env_only(self):
        self.tables([(80, 100), (80, 103)], [(81, 101), (82, 102)])
        # Parent reloader has identical argv but holds no socket. Its child also
        # has a differently named worker sharing the listener FD.
        self.proc_entry(10, 1, b"server\0", env=b"APP=x\0SESSION_TOKEN=private-fixture\0")
        self.proc_entry(11, 10, b"server\0", (100, 101))
        self.proc_entry(12, 11, b"worker\0", (100, 101))
        self.proc_entry(20, 1, b"lcx\0", (102,), exe="/tmp/lcx/lcx-go")
        (self.proc / "40/fd").mkdir(parents=True)  # No other metadata is readable.
        result = inventory(self.proc, restart=True)
        self.assertEqual(result["unowned"], [("tcp", "0100007F", 80, 103)])
        self.assertEqual(result["excluded_holders"], [20])
        root, = result["services"]
        self.assertEqual((root["pid"], root["ports"], root["uid"], root["gid"], root["env"]["APP"]),
                         (10, [80, 81], 33, 44, "x"))
        self.assertEqual(result["counts"]["environments"], 1)
        self.assertEqual(result["counts"]["metadata"], 4)
        readiness = inventory(self.proc, restart=False)
        self.assertEqual((readiness["counts"]["metadata"], readiness["counts"]["environments"]), (0, 0))

    def test_unreadable_fd_root_env_and_identity_fail(self):
        self.tables([(80, 100)])
        d = self.proc_entry(10, 1, b"server\0", (100,), env=b"")
        with patch("listener_scan.os.readlink", side_effect=PermissionError):
            with self.assertRaises(PermissionError):
                inventory(self.proc, restart=True)
        original = Path.read_bytes

        def denied(path):
            if path.name == "environ":
                raise PermissionError
            return original(path)

        with patch.object(Path, "read_bytes", denied), self.assertRaisesRegex(InventoryError, "root_environ_denied"):
            inventory(self.proc, restart=True)
        (d / "status").write_text("PPid: 1\n")
        with self.assertRaises(KeyError):
            inventory(self.proc, restart=True)  # Unknown credentials are never root.

    def test_native_reader_recovers_guest_argv_not_binfmt_launcher(self):
        self.tables([(22, 100)])
        emulator = "/run/rosetta/rosetta"
        title = "sshd: /usr/sbin/sshd -D [listener]"
        self.proc_entry(10, 1, b"\0".join(x.encode() for x in (emulator, "/usr/sbin/sshd", title)),
                        (100,), exe=emulator, env=b"")
        root, = inventory(self.proc, restart=True)["services"]
        self.assertEqual(root["argv"], [title])

    def test_process_exit_and_fd_close_do_not_manufacture_ownership(self):
        self.tables([(80, 100)])
        d = self.proc_entry(10, 1, b"server\0", (100, 100), env=b"")
        (self.proc / "99").mkdir()  # PID enumerated, its FD directory already gone.
        readlink = os.readlink

        def closed(path):
            if path == d / "fd/1":
                raise FileNotFoundError
            return readlink(path)

        with patch("listener_scan.os.readlink", closed):
            self.assertEqual(inventory(self.proc, restart=True)["services"][0]["ports"], [80])
        with patch("listener_scan.os.readlink", side_effect=FileNotFoundError):
            self.assertEqual(inventory(self.proc, restart=True)["unowned"][0][-1], 100)

    def test_many_unrelated_fds_need_no_metadata_or_env(self):
        self.tables([(3333, 42)])
        self.proc_entry(10, 1, b"server\0", (42,), env=b"")
        for pid in range(100, 148):
            d = self.proc / str(pid) / "fd"
            d.mkdir(parents=True)
            for fd in range(48):
                (d / str(fd)).symlink_to("/dev/null")
        counts = inventory(self.proc, restart=True)["counts"]
        self.assertEqual(counts, dict(fds=2305, pids=50, metadata=1, environments=1))


class StrictTests(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        self.env = object.__new__(SecureDocker)
        self.env._main_id = AsyncMock(return_value="a" * 64)
        self.env._guard_id = AsyncMock(return_value="b" * 64)
        self.env._save = Mock()
        self.env._minimal = True
        self.env._verification_started = False
        self.env._security_profile = "tb2-minimal"
        self.env.stop_service = AsyncMock()

    async def test_timeout_stops_before_stop_snapshot_or_upload_and_saves_reason(self):
        self.env._scan_listeners = AsyncMock(side_effect=TimeoutError)
        with self.assertRaisesRegex(PolicyBlocked, "TimeoutError"):
            await self.env._begin_verification()
        self.assertFalse(self.env._verification_started)
        self.env.stop_service.assert_not_awaited()
        _, diag = self.env._save.call_args.args
        self.assertEqual((diag["status"], diag["timeout_sec"]), ("BLOCKED", 30))
        with self.assertRaisesRegex(PolicyBlocked, "TimeoutError"):
            await self.env._inventory_verifier_listeners({}, strict=False)

    async def test_redaction_and_unattributed_socket_same_port_as_owned(self):
        owned = ["tcp", "0100007F", 80, 7]
        other = ["tcp", "00000000", 80, 9]
        service = dict(pid=3, ports=[80], env={"APP_TOKEN": "not-for-evidence", "CUSTOM": "also-private"})
        scan = dict(unowned=[], services=[service], counts={}, excluded_holders=[],
                    holders=[dict(pid=3, ports=[80], sockets=[owned])])
        self.env._scan_listeners = AsyncMock(return_value=scan)
        lifecycle = {}
        await self.env._inventory_verifier_listeners(lifecycle, strict=True)
        self.assertEqual(set(lifecycle["services_to_relaunch"][0]["env"].values()), {"<redacted>"})
        self.assertEqual(self.env._services[0]["env"]["CUSTOM"], "also-private")
        scan["unowned"] = [other]
        with self.assertRaisesRegex(PolicyBlocked, "unattributed_socket"):
            await self.env._inventory_verifier_listeners(lifecycle, strict=True)
        self.assertEqual(self.env._services, [])

    def test_reader_is_bound_by_admitted_source(self):
        self.assertEqual(hashlib.sha256((HERE / "listener_scan.py").read_bytes()).hexdigest(), LISTENER_SCAN_SHA256)

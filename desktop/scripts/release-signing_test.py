"""Offline recording fixtures. Never signs code, mounts an image or contacts Apple."""
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import plistlib
import shutil
import subprocess
import tempfile
import unittest
from unittest.mock import patch

HERE = Path(__file__).resolve().parent
SPEC = importlib.util.spec_from_file_location("release_signing", HERE / "release-signing.py")
sign = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(sign)
COMMIT = "c" * 40
CERT = "F" * 40
TEAM = "TEST000000"
VER = "0.3.0"
SETTINGS = {"LCX_DEVELOPER_ID_SHA1": CERT, "LCX_TEAM_ID": TEAM, "LCX_NOTARY_PROFILE": "fixture-only"}
APP_JOB = "4f12839a-34ea-401a-a820-a2bccd0165e3"
DMG_JOB = "b4af1974-ae5a-4178-8331-4ef0531b47c1"
INFO = {"appVersion": VER, "coreModule": sign.MODULE, "coreVersion": "v" + VER, "coreLocal": False,
        "commit": COMMIT, "coreRuntimeVersion": VER + "-preview", "goVersion": "go1.26.5"}


def make_app(app, companion=True):
    contents = app / "Contents"
    (contents / "MacOS").mkdir(parents=True)
    (contents / "Info.plist").write_bytes(plistlib.dumps({
        "CFBundleIdentifier": sign.APP_ID, "CFBundleExecutable": "LumenCortex",
        "CFBundleVersion": VER, "CFBundleShortVersionString": VER}))
    binary = contents / "MacOS" / "LumenCortex"
    binary.write_text("#!/bin/sh\necho '" + json.dumps(INFO) + "'\n")
    binary.chmod(0o700)
    if companion:
        daemon = contents / "MacOS" / "lcx"
        daemon.write_text("#!/bin/sh\necho 'lcx " + INFO["coreRuntimeVersion"] + "'\n")
        daemon.chmod(0o700)


class AppleTools:
    """Only deterministic fixture outputs. No fallback to subprocess or PATH."""

    def __init__(self, fault="", companion_suffix=""):
        self.fault = fault
        self.companion_suffix = companion_suffix
        self.calls = []

    def __call__(self, tool, *args, display=False):
        self.calls.append((tool, args))
        fault = self.fault
        if fault and fault in args:
            raise sign.Rejected("simulated tool failure")
        path = Path(args[-1])
        dmg_target = Path(args[2]) if (tool == sign.XCRUN and args[:2] == ("notarytool", "submit")) else path
        image_trace = os.environ.get("DMG_TRACE_FILE")
        attached_file = os.environ.get("DMG_ATTACHED_FILE")
        if dmg_target.suffix == ".dmg" and (tool in (sign.CODESIGN, sign.SPCTL) or (tool == sign.XCRUN and args[0] in ("notarytool", "stapler"))):
            if attached_file and Path(attached_file).exists() and Path(attached_file).read_text().strip():
                if image_trace:
                    with Path(image_trace).open("a", encoding="utf-8") as handle:
                        handle.write("sign-while-attached\n")
            if image_trace:
                with Path(image_trace).open("a", encoding="utf-8") as handle:
                    handle.write(f"sign:{Path(tool).name}:{args[0]}\n")
        if tool == sign.XCRUN:
            if args[0] == "--find":
                return "fixture"
            if args[0] == "stapler":
                if args[1] == "staple":
                    if path.suffix == ".dmg":
                        path.write_bytes(path.read_bytes() + b"-stapled")
                    else:
                        (path / "Contents" / "ticket").write_text("stapled")
                return ""
            assert args[0] == "notarytool" and "--keychain-profile" in args
            if args[1] == "submit":
                assert "--wait" in args and "--output-format" in args
                self.upload = args[2]
                self.job = APP_JOB if self.upload.suffix == ".zip" or fault == "reuse" else DMG_JOB
                if fault == "malformed":
                    return "not JSON"
                return json.dumps({"status": "Invalid" if fault == "invalid" else "Accepted", "id": self.job})
            assert args[1] == "log" and args[2] == self.job
            return json.dumps({"status": "Rejected" if fault == "badlog" else "Accepted", "statusCode": 0,
                               "archiveFilename": self.upload.name, "jobId": DMG_JOB if fault == "job" else self.job,
                               "sha256": "0" * 64 if fault == "digest" else sign.sha(self.upload)})
        if tool == sign.LIPO:
            companion = path.name == "lcx"
            return "arm64" if fault == "thin" or (fault == "thincompanion" and companion) else "arm64 x86_64"
        if tool == sign.DITTO:
            assert (Path(args[-2]) / "Contents" / "ticket").exists() is False
            path.write_bytes(b"signed-app-upload")
            return ""
        if tool == sign.CODESIGN:
            image = path.suffix == ".dmg"
            if "--sign" in args:
                assert "--timestamp" in args and "--deep" not in args and CERT in args
                assert image or "runtime" in args
                return ""
            if "--verify" in args:
                assert "--strict" in args
                if image:
                    assert "--all-architectures" not in args and "--deep" not in args
                elif any(str(a).startswith("-R=") for a in args):
                    assert "--all-architectures" in args and "--deep" in args
                    assert "anchor apple generic" in args[-2] and CERT in args[-2] and TEAM in args[-2]
                else:
                    assert "--all-architectures" in args
                return ""
            assert "--display" in args and display and (image or "--arch" in args)
            companion = path.name == "lcx"
            ident = sign.COMPANION_ID if companion and fault != "companionid" else sign.APP_ID
            details = "Identifier=" + ident + (".dmg" if image else "") + "\nTeamIdentifier=" + TEAM
            if fault != "timestamp":
                details += "\nTimestamp=2026-01-01"
            if not image and not (fault == "runtime" and "x86_64" in args) and not (fault == "companionruntime" and companion):
                details += "\nCodeDirectory v=20500 flags=0x10000(runtime)"
            return details
        if tool == sign.SPCTL:
            assert display
            return "source=Developer ID" if fault == "gatekeeper" else "source=Notarized Developer ID"
        if tool == sign.POLICY:
            assert args[0] == "distribution"
            return ""
        if Path(tool).name == "lcx":
            assert args == ("--version",)
            version = "0.0.0" if fault == "companionversion" else INFO["coreRuntimeVersion"]
            return f"lcx {version}{self.companion_suffix}\n"
        assert Path(tool).name == "LumenCortex" and args == ("--version",)
        return json.dumps(dict(INFO, **{"coreLocal": fault == "replace", "probe": fault == "probe",
                                       "commit": "wrong" if fault == "commit" else COMMIT}))


class Tests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.env = {"PATH": "/usr/bin:/bin:/usr/sbin:/sbin", "HOME": str(self.root), "TMPDIR": str(self.root)}
        settings = patch.dict(os.environ, SETTINGS, clear=True)
        settings.start()
        self.addCleanup(settings.stop)

    def test_cli_rejects_before_build(self):
        for script, flags, reason, expected_rc in [
            ("release-check", ["--skip-tests"], "local-only", 2),
            ("release-check", [], "fingerprint", 1),
            ("release-candidate", ["--arch", "universal"], "fingerprint", 1),
            ("release-candidate", ["--arch", "universal", "--skip-check"], "local-only", 2),
            ("release-candidate", ["--arch", "arm64"], "universal", 2),
            ("release-candidate", ["--mode", "local"], "duplicate", 2),
            ("release-candidate", ["--core-git", "fake"], "preflight", 2),
            ("release-candidate", ["--overlay", "fake"], "overlay", 2),
        ]:
            with self.subTest(script=script, flags=flags):
                result = subprocess.run(["/bin/bash", HERE / (script + ".sh"), "--mode", "release", *flags],
                                        env=self.env, capture_output=True, text=True)
                self.assertEqual(result.returncode, expected_rc, result.stderr)
                self.assertIn(reason, result.stderr)
                self.assertNotIn("Build", result.stdout)

    def test_cli_help_and_malformed_arguments(self):
        for script, final_flag in [
            ("release-check", "--skip-tests"),
            ("release-candidate", "--skip-check"),
        ]:
            for help_flag in ("-h", "--help"):
                with self.subTest(script=script, help_flag=help_flag):
                    result = subprocess.run(["/bin/bash", HERE / (script + ".sh"), help_flag],
                                            env=self.env, capture_output=True, text=True)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertIn("Usage:", result.stdout)
                    self.assertIn(final_flag, result.stdout)
                    self.assertEqual(result.stderr, "")
        malformed = [
            ("release-check", ["--mode", "release", "--help"]),
            ("release-check", ["--help", "--mode=release"]),
            ("release-check", ["--help", "-h"]),
            ("release-check", ["--skip-tests", "--help"]),
            ("release-check", ["--unknown", "--help"]),
            ("release-check", ["--mode"]),
            ("release-check", ["--mode="]),
            ("release-check", ["--mode", ""]),
            ("release-check", ["--mode", "other"]),
            ("release-check", ["--mode", "local", "--mode", "release"]),
            ("release-check", ["--mode=release", "--mode", "local"]),
            ("release-check", ["--skip-tests", "--mode=release"]),
            ("release-check", ["--mode=release", "--allow-dirty"]),
            ("release-check", ["--core-git"]),
            ("release-check", ["--core-git="]),
            ("release-check", ["--core-git", ""]),
            ("release-check", ["--core-git", "--skip-tests"]),
            ("release-check", ["--mode", "release", "--core-git", "a", "--core-git", "b"]),
            ("release-check", ["--mode", "local", "--core-git", "fake"]),
            ("release-check", ["--signing"]),
            ("release-check", ["--signing="]),
            ("release-check", ["--signing", "other"]),
            ("release-check", ["--mode", "local", "--signing", "ad-hoc"]),
            ("release-check", ["--mode", "release", "--signing", "ad-hoc", "--signing", "developer-id"]),
            ("release-check", ["--mode", "release", "--signing", "ad-hoc", "--skip-tests"]),
            ("release-check", ["--unknown"]),
            ("release-candidate", ["--mode", "release", "--help"]),
            ("release-candidate", ["--help", "--mode=release"]),
            ("release-candidate", ["--help", "-h"]),
            ("release-candidate", ["--arch", "universal", "--help"]),
            ("release-candidate", ["--unknown", "--help"]),
            ("release-candidate", ["--mode"]),
            ("release-candidate", ["--mode="]),
            ("release-candidate", ["--mode", ""]),
            ("release-candidate", ["--mode", "other"]),
            ("release-candidate", ["--mode=local", "--mode", "release"]),
            ("release-candidate", ["--arch"]),
            ("release-candidate", ["--arch="]),
            ("release-candidate", ["--arch", ""]),
            ("release-candidate", ["--arch", "i386"]),
            ("release-candidate", ["--arch", "arm64", "--arch", "universal"]),
            ("release-candidate", ["--core"]),
            ("release-candidate", ["--core="]),
            ("release-candidate", ["--core", "--skip-check"]),
            ("release-candidate", ["--core", "a", "--core", "b"]),
            ("release-candidate", ["--core-ref"]),
            ("release-candidate", ["--core-ref="]),
            ("release-candidate", ["--core-ref", "--skip-check"]),
            ("release-candidate", ["--core-ref", "a", "--core-ref", "b"]),
            ("release-candidate", ["--core-git"]),
            ("release-candidate", ["--core-git="]),
            ("release-candidate", ["--core-git", "--skip-check"]),
            ("release-candidate", ["--overlay"]),
            ("release-candidate", ["--overlay="]),
            ("release-candidate", ["--overlay", ""]),
            ("release-candidate", ["--overlay", "--skip-check"]),
            ("release-candidate", ["--skip-check", "--mode=release", "--arch", "universal"]),
            ("release-candidate", ["--mode=release", "--arch=arm64"]),
            ("release-candidate", ["--mode=release", "--core", "a", "--arch", "universal"]),
            ("release-candidate", ["--mode=release", "--core-ref", "HEAD", "--arch", "universal"]),
            ("release-candidate", ["--mode=release", "--overlay", "foo", "--arch", "universal"]),
            ("release-candidate", ["--signing"]),
            ("release-candidate", ["--signing="]),
            ("release-candidate", ["--signing", "other"]),
            ("release-candidate", ["--mode", "local", "--signing", "ad-hoc"]),
            ("release-candidate", ["--mode", "release", "--signing", "ad-hoc", "--signing", "developer-id"]),
            ("release-candidate", ["--mode", "release", "--signing", "ad-hoc", "--arch", "arm64"]),
            ("release-candidate", ["--mode", "release", "--signing", "ad-hoc", "--skip-check", "--arch", "universal"]),
            ("release-candidate", ["--unknown"]),
        ]
        for script, args in malformed:
            with self.subTest(script=script, args=args):
                result = subprocess.run(["/bin/bash", HERE / (script + ".sh"), *args],
                                        env=self.env, capture_output=True, text=True)
                self.assertEqual(result.returncode, 2, f"{script} {args}: {result.stderr}")
                self.assertIn("FAIL:", result.stderr)
                self.assertEqual(result.stdout, "")

    def test_signature_verify_flags_app_vs_dmg(self):
        tools = AppleTools()
        with patch.object(sign, "run", tools):
            work = self.root / "sig-flags"
            app = work / sign.APP
            make_app(app)
            sign.sign_app(work, app, VER, COMMIT)
            dmg, archive = work / "disk.dmg", work / "backup.zip"
            dmg.write_bytes(b"image")
            archive.write_bytes(b"zip")
            sign.sign_image(work, dmg, archive)
        app_verify = [args for tool, args in tools.calls if tool == sign.CODESIGN and "--verify" in args and Path(args[-1]) == app]
        dmg_verify = [args for tool, args in tools.calls if tool == sign.CODESIGN and "--verify" in args and Path(args[-1]) == dmg]
        self.assertTrue(app_verify)
        self.assertTrue(dmg_verify)
        for args in app_verify:
            self.assertIn("--strict", args)
            self.assertIn("--all-architectures", args)
            self.assertIn("--deep", args)
            self.assertTrue(any(str(a).startswith("-R=") and CERT in str(a) and TEAM in str(a) for a in args))
        for args in dmg_verify:
            self.assertIn("--strict", args)
            self.assertNotIn("--all-architectures", args)
            self.assertNotIn("--deep", args)
            self.assertTrue(any(str(a).startswith("-R=") and CERT in str(a) and TEAM in str(a) for a in args))
        spctl_dmg = [args for tool, args in tools.calls if tool == sign.SPCTL and Path(args[-1]) == dmg]
        self.assertTrue(any("open" in args and "context:primary-signature" in args for args in spctl_dmg))

    def test_unified_version_lockstep_retained(self):
        tools = AppleTools()
        with patch.object(sign, "run", tools):
            work = self.root / "lockstep"
            app = work / sign.APP
            make_app(app)
            plist = app / "Contents/Info.plist"
            plist.write_bytes(plistlib.dumps({
                "CFBundleIdentifier": sign.APP_ID, "CFBundleExecutable": "LumenCortex",
                "CFBundleVersion": "0.3.1", "CFBundleShortVersionString": "0.3.1"}))
            with self.assertRaisesRegex(sign.Rejected, "binary identity mismatch"):
                sign.identity(app, "0.3.1", COMMIT)

    def test_companion_version_with_and_without_vcs(self):
        stamp = " (123abc4567, 2026-12-28T05:30:51Z)"
        for i, suffix in enumerate(("", "+dirty", stamp, stamp + "+dirty")):
            work = self.root / str(i)
            app = work / sign.APP
            make_app(app)
            with self.subTest(suffix=suffix), patch.object(sign, "run", AppleTools(companion_suffix=suffix)):
                sign.verify_app_adhoc(work, app, VER, COMMIT)
                record = sign.read(work, "app")["companion"]
                self.assertEqual(record["path"], "Contents/MacOS/lcx")
                self.assertEqual(record["identifier"], "com.wails.lumencortex-desktop.lcx")
        for suffix in ("-other", "\nunexpected", stamp + " extra"):
            with self.subTest(suffix=suffix), patch.object(sign, "run", AppleTools(companion_suffix=suffix)):
                with self.assertRaisesRegex(sign.Rejected, "companion version mismatch"):
                    sign.identity(app, VER, COMMIT)

    def test_missing_or_invalid_selector(self):
        for key in SETTINGS:
            with self.subTest(key=key), patch.dict(os.environ, {key: "--bad"}):
                with self.assertRaises(sign.Rejected):
                    sign.selectors()

    def test_no_tool_diagnostics_or_profile_in_error(self):
        error = subprocess.CompletedProcess([], 17, b"", b"fixture-only: private diagnostic")
        with patch.object(sign.subprocess, "run", return_value=error):
            with self.assertRaisesRegex(sign.Rejected, r"^xcrun notarytool failed \(exit 17\)$"):
                sign.run(sign.XCRUN, "notarytool", "submit", "fixture-only")

    def test_fail_closed(self):
        for fault in ("--sign", "--verify", "submit", "log", "invalid", "malformed", "badlog", "job",
                      "digest", "staple", "validate", "--assess", "gatekeeper", "distribution", "runtime",
                      "timestamp", "thin", "commit", "probe", "replace", "nested", "reuse", "copy", "zip", "dmg",
                      "thincompanion", "companionid", "companionruntime", "nocompanion", "extraexec",
                      "companioncopy", "companionversion"):
            with self.subTest(fault=fault), patch.object(sign, "run", AppleTools(fault)):
                work = self.root / fault
                app = work / sign.APP
                make_app(app, companion=fault != "nocompanion")
                if fault == "nested":
                    (app / "Contents/Frameworks").mkdir()
                if fault == "extraexec":
                    (app / "Contents/MacOS/helper").write_text("#!/bin/sh\n")
                with self.assertRaises((sign.Rejected, json.JSONDecodeError)):
                    sign.sign_app(work, app, VER, COMMIT)
                    dmg, archive = work / "disk.dmg", work / "backup.zip"
                    dmg.write_bytes(b"image")
                    archive.write_bytes(b"zip")
                    sign.sign_image(work, dmg, archive)
                    for kind in ("dmg", "zip"):
                        copy = work / kind / sign.APP
                        shutil.copytree(app, copy)
                        if fault == "copy" and kind == "zip":
                            (copy / "Contents/ticket").write_text("changed")
                        if fault == "companioncopy" and kind == "dmg":
                            (copy / sign.COMPANION).write_text("#!/bin/sh\necho swapped\n")
                        sign.verify_copy(work, copy, kind)
                    if fault in ("dmg", "zip"):
                        (dmg if fault == "dmg" else archive).write_bytes(b"changed")
                    sign.seal(work, app, dmg, archive)
                self.assertFalse((work / "verified-distribution.json").exists())

    def test_companion_signed_first_verified_and_recorded(self):
        tools = AppleTools()
        with patch.object(sign, "run", tools):
            work = self.root / "companion"
            app = work / sign.APP
            make_app(app)
            sign.sign_app(work, app, VER, COMMIT)
        companion = app / sign.COMPANION
        signs = [Path(args[-1]) for tool, args in tools.calls if tool == sign.CODESIGN and "--sign" in args]
        self.assertEqual(signs, [companion, app], "the companion must be signed on its own before the bundle")
        companion_sign = next(args for tool, args in tools.calls
                              if tool == sign.CODESIGN and "--sign" in args and Path(args[-1]) == companion)
        self.assertIn(sign.COMPANION_ID, companion_sign)
        self.assertIn("runtime", companion_sign)
        verified = [Path(args[-1]) for tool, args in tools.calls if tool == sign.CODESIGN and "--verify" in args]
        self.assertIn(companion, verified)
        displayed = {(Path(args[-1]), args[args.index("--arch") + 1]) for tool, args in tools.calls
                     if tool == sign.CODESIGN and "--display" in args}
        self.assertTrue({(companion, "arm64"), (companion, "x86_64")} <= displayed)
        lipo = [Path(args[-1]) for tool, args in tools.calls if tool == sign.LIPO]
        self.assertIn(companion, lipo)
        record = sign.read(work, "app")
        self.assertEqual(record["companion"], {"path": sign.COMPANION, "identifier": sign.COMPANION_ID,
                                               "sha256": sign.sha(companion), "archs": ["arm64", "x86_64"]})

    def test_bundle_digest_requires_and_covers_companion(self):
        app = self.root / "digest" / sign.APP
        make_app(app)
        before = sign.bundle_id(app)
        (app / sign.COMPANION).write_text("#!/bin/sh\necho other\n")
        self.assertNotEqual(before, sign.bundle_id(app))
        (app / sign.COMPANION).chmod(0o600)
        with self.assertRaisesRegex(sign.Rejected, "not executable"):
            sign.bundle_id(app)
        (app / sign.COMPANION).unlink()
        with self.assertRaisesRegex(sign.Rejected, "missing lcx companion"):
            sign.bundle_id(app)
        (app / "Contents/MacOS/lcx-other").write_text("x")
        with self.assertRaisesRegex(sign.Rejected, "unexpected executable"):
            sign.bundle_id(app)

    def candidate(self, mode, fault="", auto_attach=False, dmg_case="", want_error="", signing="developer-id"):
        # Use the real shell orchestration and inline manifest/notes writers in
        # an isolated tree. Replace the external tools there, never in source.
        tag = ("-attach" if auto_attach else "") + ("-adhoc" if signing == "ad-hoc" else "")
        fixture = self.root / ("fixture-" + mode + fault + tag + dmg_case)
        scripts = fixture / "scripts"
        scripts.mkdir(parents=True)
        make_app(fixture / sign.APP)
        core = fixture / "core"
        core.mkdir()
        (core / "go.mod").write_text("module " + sign.MODULE + "\n")
        shutil.copy(HERE / "release-candidate.sh", scripts)
        (scripts / "release-lib.sh").write_text((HERE / "release-lib.sh").read_text() + FIXTURES)
        helper = (HERE / "release-signing.py").read_text()
        self.assertEqual(helper.count('if __name__ == "__main__":'), 1)
        (scripts / "release-signing.py").write_text(
            helper.replace(
                'if __name__ == "__main__":',
                'import runpy\nrun = runpy.run_path(os.environ["TEST_FILE"])["AppleTools"]'
                '(os.environ["FAULT"])\nif __name__ == "__main__":'))
        expected_check = "--mode release --with-visual" + (" --signing ad-hoc" if signing == "ad-hoc" else "")
        for name, body in {
            "verify-macos-bundle.sh": 'test -f "$1/Contents/Info.plist"',
            "release-check.sh": f'test "$*" = "{expected_check}"',
            "build-macos.sh": 'mkdir -p build/local && cp -R "$FIX/LumenCortex Desktop.app" build/local/',
        }.items():
            script = scripts / name
            script.write_text("#!/bin/bash\nset -eu\n" + body + "\n")
            script.chmod(0o700)
        flags = ["--core", str(core), "--skip-check"] if mode == "local" else (
            ["--signing", "ad-hoc"] if signing == "ad-hoc" else []
        )
        trace_file = fixture / "dmg-trace.log"
        attached_file = fixture / "dmg-attached.txt"
        env = dict(self.env, FIX=str(fixture), TEST_FILE=str(Path(__file__).resolve()), FAULT=fault,
                   DMG_AUTO_ATTACH="1" if auto_attach else "0",
                   DMG_TRACE_FILE=str(trace_file), DMG_ATTACHED_FILE=str(attached_file), DMG_CASE=dmg_case)
        if mode == "release" and signing != "ad-hoc":
            env.update(SETTINGS)
        result = subprocess.run(["/bin/bash", scripts / "release-candidate.sh", "--mode", mode,
                                 "--arch", "universal", *flags], cwd=fixture, env=env,
                                capture_output=True, text=True, timeout=20)
        self.assertNotIn(SETTINGS["LCX_NOTARY_PROFILE"], result.stdout + result.stderr)
        out = fixture / "build" / ("releases/0.3.0" if mode == "release"
                                   else "candidates/0.3.0-" + COMMIT[:12])
        trace = trace_file.read_text().splitlines() if trace_file.exists() else []
        if fault or want_error:
            diagnostics = result.stdout + result.stderr
            self.assertNotEqual(result.returncode, 0, f"unexpected promotion={out.exists()}; trace={trace}")
            expected_err = want_error or "notary log does not match"
            self.assertIn(expected_err, diagnostics, f"{diagnostics}\ntrace={trace}")
            self.assertFalse(out.exists(), trace)
            return trace
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertNotIn("sign-while-attached", trace)
        return out

    def test_dmg_auto_attach_detached_before_signing_and_preserves_unrelated(self):
        out = self.candidate("release", auto_attach=True)
        fixture = out.parents[2]
        trace = (fixture / "dmg-trace.log").read_text().splitlines()
        self.assertIn("create", trace)
        self.assertIn("detach:/dev/disk42", trace)
        self.assertNotIn("detach:/dev/disk99", trace)
        self.assertIn("sign:codesign:--timestamp", trace)
        self.assertIn("sign:xcrun:notarytool", trace)
        self.assertIn("sign:xcrun:stapler", trace)
        i_create = trace.index("create")
        i_detach = trace.index("detach:/dev/disk42")
        i_first_verify = trace.index("verify")
        self.assertEqual(trace[:i_first_verify + 2],
                         ["create", "info:attached", "detach:/dev/disk42", "verify", "info:clear"])
        i_sign = trace.index("sign:codesign:--timestamp")
        self.assertEqual(i_sign, i_first_verify + 2)
        i_staple = trace.index("sign:xcrun:stapler")
        i_attach = trace.index("attach")
        self.assertLess(i_create, i_detach)
        self.assertLess(i_detach, i_first_verify)
        self.assertLess(i_first_verify, i_sign)
        self.assertLess(i_sign, i_staple)
        post_staple_verifies = [i for i, e in enumerate(trace) if e == "verify" and i > i_staple]
        self.assertTrue(post_staple_verifies and post_staple_verifies[0] < i_attach)
        prev = Path.cwd()
        try:
            os.chdir(out)
            sign.publication(VER, COMMIT)
        finally:
            os.chdir(prev)

    def test_dmg_forced_detach_and_multiple_exact_attachment_records(self):
        for case, detach in [
            ("force", ["detach:/dev/disk42", "detach-forced:/dev/disk42"]),
            ("multiple", ["detach:/dev/disk42", "detach:/dev/disk43"]),
        ]:
            with self.subTest(case=case):
                out = self.candidate("release", auto_attach=True, dmg_case=case)
                trace = (out.parents[2] / "dmg-trace.log").read_text().splitlines()
                self.assertEqual(trace[:len(detach) + 5], [
                    "create", "info:attached", *detach, "verify", "info:clear", "sign:codesign:--timestamp",
                ])
                self.assertFalse(any("/dev/disk99" in event for event in trace), trace)

    def test_dmg_pre_sign_gate_refuses_unproven_detachment(self):
        self.check_dmg_refusals([
            ("both_fail", "cannot detach target disk image",
             ["info:attached", "detach:/dev/disk42", "detach-forced:/dev/disk42"]),
            ("still_attached", "target disk image remains attached",
             ["info:attached", "detach:/dev/disk42", "verify", "info:attached"]),
            ("reattach", "target disk image remains attached",
             ["info:attached", "detach:/dev/disk42", "verify", "info:attached"]),
        ])

    def test_dmg_pre_sign_gate_refuses_invalid_inventories(self):
        self.check_dmg_refusals([
            ("info_error", "cannot read disk image attachment inventory", ["info:unavailable"]),
            ("info_empty", "cannot read disk image attachment inventory", ["info:empty"]),
            ("info_bad", "cannot read disk image attachment inventory", ["info:malformed"]),
            ("no_images_key", "cannot read disk image attachment inventory", ["info:attached"]),
            ("no_devices", "cannot read disk image attachment inventory", ["info:attached"]),
            ("final_info_error", "cannot read disk image attachment inventory",
             ["info:attached", "detach:/dev/disk42", "verify", "info:unavailable"]),
        ])

    def check_dmg_refusals(self, cases):
        for case, error, before_failure in cases:
            with self.subTest(case=case):
                trace = self.candidate("release", auto_attach=True, dmg_case=case, want_error=error)
                self.assertEqual(trace[:len(before_failure) + 1], ["create", *before_failure])
                self.assertFalse(any(event.startswith("sign") or "/dev/disk99" in event
                                     for event in trace), trace)
                self.assertNotIn("attach", trace)

    def test_dmg_integrity_retries_remain_bounded(self):
        trace = self.candidate("release", dmg_case="bad_integrity", want_error="hdiutil verify failed")
        self.assertEqual(trace.count("verify"), 5, trace)
        self.assertFalse(any(event.startswith("sign") for event in trace), trace)
        out = self.candidate("release", dmg_case="transient_integrity")
        trace = (out.parents[2] / "dmg-trace.log").read_text().splitlines()
        self.assertEqual(trace[:7], [
            "create", "info:clear", "verify", "info:clear", "verify", "info:clear", "sign:codesign:--timestamp",
        ])

    def test_rejected_receipt_never_publishes(self):
        self.candidate("release", "badlog")

    def test_local_stays_ad_hoc(self):
        out = self.candidate("local")
        m = json.loads((out / "manifest.json").read_text())
        self.assertEqual(m["signing"], "ad-hoc")
        self.assertFalse(m["notarized"] or m["release"] or m["core"]["published"])
        self.assertNotIn("distribution", m)
        self.assertIn("not notarized", (out / "RELEASE_NOTES.md").read_text())

    def test_mock_release_and_publication_drift(self):
        out = self.candidate("release")
        m = json.loads((out / "manifest.json").read_text())
        self.assertTrue(m["notarized"] and m["release"])
        self.assertEqual(m["signing"], "developer-id")
        self.assertEqual(m["distribution"]["app"]["job"], APP_JOB)
        self.assertEqual(m["distribution"]["dmg"]["job"], DMG_JOB)
        self.assertNotEqual(m["distribution"]["dmg"]["submittedSHA256"], m["artifacts"][0]["sha256"])
        for item in m["artifacts"]:
            data = (out / item["name"]).read_bytes()
            self.assertEqual(item["sha256"], hashlib.sha256(data).hexdigest())
            self.assertEqual(item["size"], len(data))
        notes = (out / "RELEASE_NOTES.md").read_text()
        self.assertIn("stapled app", notes)
        self.assertNotIn("not notarized", notes)
        self.assertNotIn(SETTINGS["LCX_NOTARY_PROFILE"], json.dumps(m))
        prev = Path.cwd()
        try:
            os.chdir(out)
            sign.publication(VER, COMMIT)
            with self.assertRaises(sign.Rejected):
                sign.publication(VER, "d" * 40)
            self.assertEqual(m["distribution"]["app"]["companion"]["path"], sign.COMPANION)
            Path("manifest.json").write_text(json.dumps(dict(m, gitTag="v" + VER)))
            with self.assertRaisesRegex(sign.Rejected, "wrong publication identity"):
                sign.publication(VER, COMMIT)
            bad = json.loads(json.dumps(m))
            bad["distribution"]["app"]["companion"]["archs"] = ["arm64"]
            Path("manifest.json").write_text(json.dumps(bad))
            with self.assertRaisesRegex(sign.Rejected, "companion"):
                sign.publication(VER, COMMIT)
            Path("manifest.json").write_text(json.dumps(m))
            sign.publication(VER, COMMIT)
            Path(m["artifacts"][1]["name"]).write_bytes(b"different")
            with self.assertRaises(sign.Rejected):
                sign.publication(VER, COMMIT)
        finally:
            os.chdir(prev)

    def test_wails_doctype_plist_without_xml_prolog(self):
        tools = AppleTools()
        with patch.object(sign, "run", tools):
            work = self.root / "wails-plist"
            app = work / sign.APP
            make_app(app)
            (app / "Contents/Info.plist").write_text(
                '<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" '
                '"http://www.apple.com/DTDs/PropertyList-1.0.dtd">\n'
                '<plist version="1.0"><dict>'
                f'<key>CFBundleIdentifier</key><string>{sign.APP_ID}</string>'
                '<key>CFBundleExecutable</key><string>LumenCortex</string>'
                f'<key>CFBundleVersion</key><string>{VER}</string>'
                f'<key>CFBundleShortVersionString</key><string>{VER}</string>'
                '</dict></plist>\n',
                encoding="utf-8",
            )
            sign.identity_adhoc(app, VER, COMMIT)

    def test_adhoc_fail_closed(self):
        for fault in ("--verify", "thin", "thincompanion", "commit", "probe", "replace",
                      "nested", "nocompanion", "extraexec", "copy", "companioncopy", "companionid", "companionversion"):
            with self.subTest(fault=fault), patch.object(sign, "run", AppleTools(fault)):
                work = self.root / ("adhoc-" + fault)
                app = work / sign.APP
                make_app(app, companion=fault != "nocompanion")
                if fault == "nested":
                    (app / "Contents/Frameworks").mkdir()
                if fault == "extraexec":
                    (app / "Contents/MacOS/helper").write_text("#!/bin/sh\n")
                with self.assertRaises(sign.Rejected):
                    sign.verify_app_adhoc(work, app, VER, COMMIT)
                    dmg, archive = work / "disk.dmg", work / "backup.zip"
                    dmg.write_bytes(b"image")
                    archive.write_bytes(b"zip")
                    for kind in ("dmg", "zip"):
                        copy = work / kind / sign.APP
                        shutil.copytree(app, copy)
                        if fault == "copy" and kind == "zip":
                            (copy / "Contents/Info.plist").write_bytes(b"changed")
                        if fault == "companioncopy" and kind == "dmg":
                            (copy / sign.COMPANION).write_text("#!/bin/sh\necho swapped\n")
                        sign.verify_copy_adhoc(work, copy, kind)
                    sign.seal_adhoc(work, app, dmg, archive)
                self.assertFalse((work / "verified-adhoc.json").exists())

    def test_mock_adhoc_release_and_publication_checks(self):
        out = self.candidate("release", signing="ad-hoc", auto_attach=True)
        m = json.loads((out / "manifest.json").read_text())
        self.assertTrue(m["release"] and m["buildMode"] == "release")
        self.assertEqual(m["signing"], "ad-hoc")
        self.assertFalse(m["notarized"])
        self.assertNotIn("distribution", m)
        self.assertEqual(m["companion"]["path"], sign.COMPANION)
        self.assertEqual(m["companion"]["archs"], sign.UNIVERSAL)
        notes = (out / "RELEASE_NOTES.md").read_text()
        self.assertIn("ad-hoc", notes.lower())
        self.assertIn("not notarized", notes.lower())
        self.assertNotIn("Developer ID Application", notes)
        self.assertNotIn("Apple accepted", notes)
        trace = (out.parents[2] / "dmg-trace.log").read_text().splitlines()
        self.assertIn("detach:/dev/disk42", trace)
        self.assertFalse(any(e.startswith("sign:") for e in trace), trace)
        prev = Path.cwd()
        try:
            os.chdir(out)
            sign.publication_adhoc(VER, COMMIT)
            with self.assertRaises(sign.Rejected):
                sign.publication_adhoc(VER, "d" * 40)
            for label, mutate in [
                ("root-tag", lambda d: d.update(gitTag="v" + VER)),
                ("forged-dev-id", lambda d: d.update(signing="developer-id")),
                ("forged-notarized", lambda d: d.update(notarized=True)),
                ("forged-distribution", lambda d: d.update(distribution={"app": {}})),
                ("bad-companion-arch", lambda d: d["companion"].update(archs=["arm64"])),
                ("bad-companion-id", lambda d: d["companion"].update(identifier=sign.APP_ID)),
                ("bad-companion-path", lambda d: d["companion"].update(path=sign.MAIN)),
            ]:
                with self.subTest(label=label):
                    bad = json.loads(json.dumps(m))
                    mutate(bad)
                    Path("manifest.json").write_text(json.dumps(bad))
                    with self.assertRaises(sign.Rejected):
                        sign.publication_adhoc(VER, COMMIT)
            Path("manifest.json").write_text(json.dumps(m))
            orig_notes = Path("RELEASE_NOTES.md").read_text()
            Path("RELEASE_NOTES.md").write_text(orig_notes + "\nApple accepted\n")
            with self.assertRaisesRegex(sign.Rejected, "ad-hoc and not notarized"):
                sign.publication_adhoc(VER, COMMIT)
            Path("RELEASE_NOTES.md").write_text(orig_notes)
            sign.publication_adhoc(VER, COMMIT)
            Path(m["artifacts"][0]["name"]).write_bytes(b"tampered")
            with self.assertRaisesRegex(sign.Rejected, "manifest drift"):
                sign.publication_adhoc(VER, COMMIT)
        finally:
            os.chdir(prev)


FIXTURES = r"""
lcx_read_version() { echo 0.3.0; }
lcx_core_pin() { echo 'v0.3.0|'; }
lcx_wails_path() { echo /usr/bin/true; }
lcx_launch_check() { echo launched >"$3"; echo 'alive (fixture)'; }
git() {
  case "$1 $2" in
    'rev-parse --show-toplevel') echo "$FIX" ;;
    "-C $FIX") [[ "$3" == archive && "$6" == desktop ]] ;;
    'rev-parse '*|'-C '*) echo cccccccccccccccccccccccccccccccccccccccc ;;
    'status '*|'worktree remove') ;;
    'describe '*) echo desktop/v0.3.0 ;;
    'worktree add') mkdir -p "$5/desktop/scripts"; cp "$FIX/scripts/release-check.sh" "$5/desktop/scripts/" ;;
    '--no-pager log') echo example ;;
    *) exit 89 ;;
  esac
}
tar() {
  mkdir -p "$3/desktop/frontend"
  cp -R "$FIX/scripts" "$3/desktop/scripts"
  echo '{}' >"$3/desktop/wails.json"
}
go() {
  case "$1" in
    list) echo v0.3.0 ;;
    version) echo 'go version go1.26.5' ;;
    mod) if [[ "$2" == edit && "$3" == -json ]]; then echo '{}'; fi ;;
    env|build|vet|test) ;;
    *) exit 89 ;;
  esac
}
npx() { :; }
node() { echo v24; }
npm() { echo 11; }
sw_vers() { echo mock; }
xcode-select() { echo mock; }
unzip() { :; }
ditto() {
  case "$1" in
    -c) test -f "$app/Contents/ticket" || [[ "$mode" == local ]] || [[ "$signing" == ad-hoc ]]; echo zip >"${!#}" ;;
    -x) cp -R "$app" "$4/" ;;
    *) cp -R "$1" "$2" ;;
  esac
}
sleep() { :; }
hdiutil() {
  local target_arg attached_path
  case "$1" in
    create)
      target_arg="${!#}"
      echo image >"$target_arg"
      echo create >>"$DMG_TRACE_FILE"
      if [[ "${DMG_AUTO_ATTACH:-0}" == 1 ]]; then
        attached_path="$(cd "$(dirname "$target_arg")" && pwd -P)/$(basename "$target_arg")"
        printf '%s\n' "$attached_path" >"$DMG_ATTACHED_FILE"
      fi ;;
    info)
      attached_path=""
      [[ -f "${DMG_ATTACHED_FILE:-}" ]] && attached_path="$(cat "$DMG_ATTACHED_FILE")"
      case "$DMG_CASE" in
        info_error|final_info_error)
          if [[ "$DMG_CASE" == info_error ]] || grep -qx verify "$DMG_TRACE_FILE"; then
            echo info:unavailable >>"$DMG_TRACE_FILE"; return 1
          fi ;;
        info_empty) echo info:empty >>"$DMG_TRACE_FILE"; return 0 ;;
        info_bad) echo info:malformed >>"$DMG_TRACE_FILE"; printf 'not a plist'; return 0 ;;
      esac
      if [[ -n "$attached_path" ]]; then
        echo info:attached >>"$DMG_TRACE_FILE"
      else
        echo info:clear >>"$DMG_TRACE_FILE"
      fi
      /usr/bin/python3 -I -B -c '
import os, plistlib, sys
path, case, two = sys.argv[1:]
images = [{
    "image-path": "/tmp/unrelated-other.dmg",
    "system-entities": [{"dev-entry": "/dev/disk99"}, {"dev-entry": "/dev/disk99s1"}],
}]
if path:
    def record(p, n):
        return {"image-path": p, "system-entities": [
            {"dev-entry": n}, {"dev-entry": n + "s1"},
        ]}
    images.append(record(path, "/dev/disk42"))
    if case == "no_devices":
        images[-1]["system-entities"] = []
    if two == "yes":
        alias = os.path.dirname(path) + "/../" + os.path.basename(os.path.dirname(path))
        images.append(record(alias + "/" + os.path.basename(path), "/dev/disk43"))
sys.stdout.buffer.write(plistlib.dumps({} if case == "no_images_key" else {"images": images}))
' "$attached_path" "$DMG_CASE" "$(if [[ "$DMG_CASE" == multiple && ! -e "$FIX/second-detached" ]]; then echo yes; fi)" ;;
    verify)
      echo verify >>"$DMG_TRACE_FILE"
      if [[ "$DMG_CASE" == reattach && ! -e "$FIX/reattached" ]]; then
        attached_path="$(cd "$(dirname "$dmg")" && pwd -P)/$(basename "$dmg")"
        printf '%s\n' "$attached_path" >"$DMG_ATTACHED_FILE"
        : >"$FIX/reattached"
      fi
      [[ "$DMG_CASE" != bad_integrity ]] || return 1
      if [[ "$DMG_CASE" == transient_integrity && ! -e "$FIX/verify-retried" ]]; then
        : >"$FIX/verify-retried"
        return 1
      fi
      return 0 ;;
    attach)
      echo attach >>"$DMG_TRACE_FILE"
      cp -R "$dmg_stage/." "$6/" ;;
    detach)
      case "$2" in
        /dev/disk99*)
          echo "detach:$2" >>"$DMG_TRACE_FILE"
          return 99 ;;
        /dev/disk42|/dev/disk43)
          if [[ "$*" == *" -force "* ]]; then
            echo "detach-forced:$2" >>"$DMG_TRACE_FILE"
          else
            echo "detach:$2" >>"$DMG_TRACE_FILE"
            [[ "$DMG_CASE" != force ]] || return 1
          fi
          [[ "$DMG_CASE" != both_fail ]] || return 1
          if [[ "$DMG_CASE" == multiple && "$2" == /dev/disk42 ]]; then
            return 0  # Leave the second attachment visible until it is detached too.
          fi
          if [[ "$2" == /dev/disk43 ]]; then
            : >"$FIX/second-detached"
          fi
          if [[ "$DMG_CASE" != still_attached ]]; then
            : >"$DMG_ATTACHED_FILE"
          fi
          return 0 ;;
        *)
          echo "detach:mnt" >>"$DMG_TRACE_FILE" ;;
      esac ;;
    *) exit 89 ;;
  esac
}
"""

if __name__ == "__main__":
    unittest.main(verbosity=2)

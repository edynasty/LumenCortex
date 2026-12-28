#!/usr/bin/env python3
"""Release signing and publication verification for release-candidate.sh.

Default mode enforces Apple Developer ID Application signing, hardened runtime,
notarization and stapling using only the three selector environment variables below
(signing keys and notary credentials stay in the operator's keychain).

Explicit ad-hoc release commands (`preflight-adhoc`, `identity-adhoc`, `app-adhoc`,
`copy-adhoc`, `seal-adhoc`, `publish-adhoc`) verify an unnotarized ad-hoc Universal
release under OD-NEW-05 without requiring Apple credentials and strictly forbid any
claim of Developer ID signing, notarization, or Gatekeeper approval.
"""
import hashlib
import json
import os
from pathlib import Path
import plistlib
import re
import subprocess
import sys
import uuid

APP_ID = "com.wails.lumencortex-desktop"
APP = "LumenCortex Desktop.app"
MAIN = "Contents/MacOS/LumenCortex"
# The audited companion: lcx, the external daemon the app reaches Core through (DT-08). It is the
# only nested code allowed, signed on its own before the outer bundle.
COMPANION = "Contents/MacOS/lcx"
COMPANION_ID = APP_ID + ".lcx"
UNIVERSAL = ["arm64", "x86_64"]
MODULE = "github.com/edynasty/LumenCortex"
CODESIGN = "/usr/bin/codesign"
XCRUN = "/usr/bin/xcrun"
SPCTL = "/usr/sbin/spctl"
POLICY = "/usr/bin/syspolicy_check"
LIPO = "/usr/bin/lipo"
DITTO = "/usr/bin/ditto"


class Rejected(Exception):
    pass


def require(ok, reason):
    if not ok:
        raise Rejected(reason)


def selectors():
    cert = os.environ.get("LCX_DEVELOPER_ID_SHA1", "").upper()
    team = os.environ.get("LCX_TEAM_ID", "")
    profile = os.environ.get("LCX_NOTARY_PROFILE", "")
    require(re.fullmatch("[0-9A-F]{40}", cert), "Developer ID certificate fingerprint required")
    require(re.fullmatch("[A-Z0-9]{10}", team), "Apple Team ID required")
    require(re.fullmatch("[A-Za-z0-9][A-Za-z0-9_.-]{0,79}", profile), "keychain profile alias required")
    return cert, team, profile


def run(*args, display=False):
    # Never print command lines, keychain aliases, tool output or notary logs.
    env = {k: os.environ[k] for k in ("HOME", "TMPDIR") if k in os.environ}
    env.update(PATH="/usr/bin:/bin:/usr/sbin:/sbin", LC_ALL="C")
    p = subprocess.run(args, env=env, stdin=subprocess.DEVNULL, capture_output=True)
    require(p.returncode == 0, f"{Path(args[0]).name} {args[1]} failed (exit {p.returncode})")
    return (p.stderr if display else p.stdout).decode("utf-8", errors="replace")


def preflight():
    selectors()
    for tool in (CODESIGN, XCRUN, SPCTL, POLICY, LIPO, DITTO):
        require(os.access(tool, os.X_OK), f"missing Apple tool {tool}")
    for tool in ("notarytool", "stapler"):
        run(XCRUN, "--find", tool)


def preflight_adhoc():
    for tool in (CODESIGN, LIPO, DITTO):
        require(os.access(tool, os.X_OK), f"missing Apple tool {tool}")


def sha(path):
    require(not path.is_symlink() and path.is_file() and path.stat().st_size, "invalid artifact")
    with path.open("rb") as f:
        return stream_sha(f)


def stream_sha(f):
    h = hashlib.sha256()
    for chunk in iter(lambda: f.read(1 << 20), b""):
        h.update(chunk)
    return h.hexdigest()


def inspect_bundle(app, *, digest=False):
    # The bundle ships exactly two Mach-O files: the app and the audited lcx companion. Do not
    # deep-sign unreviewed nested code.
    require(app.is_dir() and not app.is_symlink(), "wrong app")
    files = []
    seen = set()
    for p in sorted(app.rglob("*")):
        name = p.relative_to(app).as_posix()
        require(not p.is_symlink(), "unexpected app symlink")
        if p.is_dir():
            require(name not in ("Contents/Frameworks", "Contents/PlugIns", "Contents/XPCServices",
                                 "Contents/Helpers", "Contents/Library"), "nested code requires explicit signing")
            continue
        require(p.is_file(), "non-regular app resource")
        if name in (MAIN, COMPANION):
            require(os.access(p, os.X_OK), "bundle executable is not executable")
            seen.add(name)
        else:
            require(not name.startswith("Contents/MacOS/"), "unexpected executable")
            with p.open("rb") as f:
                require(f.read(4).hex() not in (
                    "feedface", "feedfacf", "cefaedfe", "cffaedfe",
                    "cafebabe", "bebafeca", "cafebabf", "bfbafeca"), "nested Mach-O")
        if digest:
            with p.open("rb") as f:
                files.append([name, stream_sha(f)])
    require(MAIN in seen, "missing app executable")
    require(COMPANION in seen, "missing lcx companion")
    return files


def bundle_id(app):
    require(app.name == APP, "wrong app")
    files = inspect_bundle(app, digest=True)
    return hashlib.sha256(json.dumps(files).encode()).hexdigest()


def load_plist(path):
    # Wails v2 emits XML Info.plist starting with `<!DOCTYPE plist ...>` without an `<?xml` prolog,
    # which macOS /usr/bin/python3 (3.9) plistlib.load() auto-detection rejects unless FMT_XML is passed.
    raw = path.read_bytes()
    fmt = plistlib.FMT_BINARY if raw.startswith(b"bplist00") else plistlib.FMT_XML
    return plistlib.loads(raw, fmt=fmt)


def companion_identity(app, archs, runtime_version):
    companion = app / COMPANION
    for arch in archs:
        details = run(CODESIGN, "--display", "--verbose=4", "--arch", arch, companion, display=True)
        require("Identifier=" + COMPANION_ID in details.splitlines(), "wrong lcx companion identifier")
    output = run(companion.resolve(), "--version")
    require(re.fullmatch(r"lcx " + re.escape(runtime_version) + r"(?: \([0-9a-f]+, [^()\s]+\))?(?:\+dirty)?\n?", output),
            "lcx companion version mismatch")


def identity(app, version, commit):
    info = load_plist(app / "Contents/Info.plist")
    require(info["CFBundleIdentifier"] == APP_ID and info["CFBundleExecutable"] == "LumenCortex"
            and info["CFBundleVersion"] == info["CFBundleShortVersionString"] == version, "wrong plist")
    binary = app / MAIN
    require(sorted(run(LIPO, "-archs", binary).split()) == UNIVERSAL, "not Universal 2")
    companion = app / COMPANION
    require(not companion.is_symlink() and companion.is_file() and os.access(companion, os.X_OK),
            "missing lcx companion")
    require(sorted(run(LIPO, "-archs", companion).split()) == UNIVERSAL, "lcx companion not Universal 2")
    data = json.loads(run(binary.resolve(), "--version"))
    require(data["appVersion"] == version and data["commit"] == commit and data["coreModule"] == MODULE
            and data["coreVersion"] == "v" + version and data["coreLocal"] is False
            and not data.get("coreLocalPath") and data.get("probe", False) is False
            and data["coreRuntimeVersion"].split("-")[0] == version, "binary identity mismatch")
    companion_identity(app, UNIVERSAL, data["coreRuntimeVersion"])


def signature(path, image=False, identifier=APP_ID):
    cert, team, _ = selectors()
    # Require an Apple-issued Developer ID Application leaf, not merely a
    # valid signature or a matching display name, on every architecture.
    req = (f'anchor apple generic and certificate 1[field.1.2.840.113635.100.6.2.6] exists '
           f'and certificate leaf[field.1.2.840.113635.100.6.1.13] exists '
           f'and certificate leaf[subject.OU] = "{team}" and certificate leaf = H"{cert}"')
    verify_opts = ["--verify", "--strict"]
    if not image:
        # Universal Mach-O slice and nested bundle checks apply to .app bundles, not flat DMGs.
        verify_opts.extend(["--all-architectures", "--deep"])
    run(CODESIGN, *verify_opts, "-R=" + req, path)
    for arch in ([None] if image else ["arm64", "x86_64"]):
        opts = ["--arch", arch] if arch else []
        out = run(CODESIGN, "--display", "--verbose=4", *opts, path, display=True)
        expected = identifier + (".dmg" if image else "")
        require("Identifier=" + expected in out.splitlines() and "TeamIdentifier=" + team in out.splitlines()
                and re.search(r"(?m)^Timestamp=.+$", out), "invalid signing identity or timestamp")
        if not image:
            require(re.search(r"flags=0x[0-9a-fA-F]+\([^)]*\bruntime\b", out), "runtime not hardened")
    if not image and identifier == APP_ID:
        # The companion carries its own Developer ID signature, identifier and hardened runtime.
        signature(Path(path) / COMPANION, identifier=COMPANION_ID)


def assess(path, image=False):
    signature(path, image)
    run(XCRUN, "stapler", "validate", path)
    opts = ["open", "--context", "context:primary-signature"] if image else ["execute"]
    out = run(SPCTL, "--assess", "--type", *opts, "--verbose=4", path, display=True)
    require("source=Notarized Developer ID" in out.splitlines(), "Gatekeeper did not confirm notarization")
    if not image:
        run(POLICY, "distribution", path)


def notarize(upload, target):
    before = sha(upload)
    auth = ["--keychain-profile", selectors()[2]]
    result = json.loads(run(XCRUN, "notarytool", "submit", upload, *auth, "--wait",
                            "--timeout", "30m", "--output-format", "json"))
    job = str(uuid.UUID(result["id"]))
    require(result["status"] == "Accepted", f"not accepted: {job}")
    log = json.loads(run(XCRUN, "notarytool", "log", job, *auth))
    require(log["status"] == "Accepted" and log["statusCode"] == 0
            and str(uuid.UUID(log["jobId"])) == job and log["archiveFilename"] == upload.name
            and log["sha256"].lower() == before == sha(upload), "notary log does not match submission")
    run(XCRUN, "stapler", "staple", target)
    assess(target, target == upload)
    return {"job": job, "status": "Accepted", "submittedSHA256": before,
            "stapled": True, "staplerValidated": True, "gatekeeper": "Notarized Developer ID"}


def save(work, name, value):
    with (work / (name + ".json")).open("x") as f:
        json.dump(value, f, sort_keys=True)


def read(work, name):
    with (work / (name + ".json")).open() as f:
        return json.load(f)


def sign_app(work, app, version, commit):
    cert, team, _ = selectors()
    bundle_id(app)
    identity(app, version, commit)
    # Nested code first: the outer signature seals the already signed companion.
    run(CODESIGN, "--force", "--timestamp", "--options", "runtime", "--sign", cert,
        "--identifier", COMPANION_ID, app / COMPANION)
    run(CODESIGN, "--force", "--timestamp", "--options", "runtime", "--sign", cert, app)
    signature(app)
    upload = work / "notary-upload.zip"
    run(DITTO, "-c", "-k", "--sequesterRsrc", "--keepParent", app, upload)
    proof = notarize(upload, app)
    identity(app, version, commit)
    save(work, "app", dict(proof, bundleSHA256=bundle_id(app), version=version, commit=commit,
                           team=team, certificateSHA1=cert, hardenedRuntime=True,
                           companion={"path": COMPANION, "identifier": COMPANION_ID,
                                      "sha256": sha(app / COMPANION), "archs": UNIVERSAL}))


def sign_image(work, dmg, zip_path):
    cert, team, _ = selectors()
    app = read(work, "app")
    require((app["certificateSHA1"], app["team"]) == (cert, team), "different signer")
    run(CODESIGN, "--timestamp", "--sign", cert, "--identifier", APP_ID + ".dmg", dmg)
    signature(dmg, True)
    proof = notarize(dmg, dmg)
    require(proof["job"] != app["job"], "duplicate submission")
    save(work, "distribution", {"app": app, "dmg": dict(proof, sha256=sha(dmg)),
                                "zip": {"sha256": sha(zip_path), "stapledApp": True}})


def verify_copy(work, app, kind):
    require(kind in ("zip", "dmg"), "unknown container")
    expected = read(work, "app")
    digest = bundle_id(app)
    require(digest == expected["bundleSHA256"], "packaged app differs from stapled original")
    require(sha(app / COMPANION) == expected["companion"]["sha256"], "packaged lcx companion differs")
    assess(app)
    identity(app, expected["version"], expected["commit"])
    save(work, "verified-" + kind, digest)


def seal(work, app, dmg, zip_path):
    proof = read(work, "distribution")
    require(read(work, "app") == proof["app"], "app evidence changed")
    require(bundle_id(app) == proof["app"]["bundleSHA256"] == read(work, "verified-zip")
            == read(work, "verified-dmg"), "app mismatch")
    require(sha(dmg) == proof["dmg"]["sha256"] and sha(zip_path) == proof["zip"]["sha256"],
            "container changed after verification")
    save(work, "verified-distribution", proof)


def publication(version, commit):
    """Ensure the exact five CI upload paths still match this invocation."""
    base = "LumenCortex-Desktop-" + version + "-macos-universal."
    with Path("manifest.json").open() as f:
        m = json.load(f)
    proof = m["distribution"]
    require(m["release"] is True and m["buildMode"] == "release" and not m["dirty"] and not m["overlay"]
            and m["gitCommit"] == proof["app"]["commit"] == commit and m["arch"] == "universal"
            and m["version"] == proof["app"]["version"] == version and m["gitTag"] == "desktop/v" + version
            and m["core"]["published"] and m["core"]["releasePinned"] and not m["core"]["local"]
            and m["core"]["version"] == m["core"]["artifactVersion"] == "v" + version
            and m["signing"] == "developer-id" and m["notarized"] is True
            and proof["app"]["hardenedRuntime"] and proof["zip"]["stapledApp"]
            and proof["app"]["job"] != proof["dmg"]["job"], "wrong publication identity")
    companion = proof["app"]["companion"]
    require(companion["path"] == COMPANION and companion["identifier"] == COMPANION_ID
            and companion["archs"] == UNIVERSAL and re.fullmatch("[a-f0-9]{64}", companion["sha256"]),
            "invalid lcx companion record")
    for key in ("app", "dmg"):
        receipt = proof[key]
        require(receipt["status"] == "Accepted" and receipt["stapled"] and receipt["staplerValidated"]
                and receipt["gatekeeper"] == "Notarized Developer ID"
                and re.fullmatch("[a-f0-9]{64}", receipt["submittedSHA256"])
                and str(uuid.UUID(receipt["job"])) == receipt["job"], "invalid receipt")
    artifacts = []
    for ext in ("dmg", "zip"):
        path = Path(base + ext)
        digest = sha(path)
        require(digest == proof[ext]["sha256"], "artifact drift")
        artifacts.append({"name": path.name, "size": path.stat().st_size, "sha256": digest})
    require(m["artifacts"] == artifacts, "manifest drift")
    sums = "".join(a["sha256"] + "  " + a["name"] + "\n" for a in artifacts)
    require(Path("SHA256SUMS").read_text() == sums and sums in Path("RELEASE_NOTES.md").read_text(),
            "publication checksum mismatch")


def signature_adhoc(app):
    run(CODESIGN, "--verify", "--strict", "--all-architectures", Path(app) / COMPANION)
    run(CODESIGN, "--verify", "--deep", "--strict", "--all-architectures", app)


def identity_adhoc(app, version, commit):
    digest = bundle_id(app)
    identity(app, version, commit)
    signature_adhoc(app)
    return digest


def verify_app_adhoc(work, app, version, commit):
    digest = identity_adhoc(app, version, commit)
    save(work, "app", {"bundleSHA256": digest, "version": version, "commit": commit,
                       "signing": "ad-hoc", "notarized": False,
                       "companion": {"path": COMPANION, "identifier": COMPANION_ID,
                                     "sha256": sha(app / COMPANION), "archs": UNIVERSAL}})


def verify_copy_adhoc(work, app, kind):
    require(kind in ("zip", "dmg"), "unknown container")
    expected = read(work, "app")
    digest = bundle_id(app)
    require(digest == expected["bundleSHA256"], "packaged app differs from verified original")
    require(sha(app / COMPANION) == expected["companion"]["sha256"], "packaged lcx companion differs")
    signature_adhoc(app)
    identity(app, expected["version"], expected["commit"])
    save(work, "verified-" + kind, digest)


def seal_adhoc(work, app, dmg, zip_path):
    app_record = read(work, "app")
    require(bundle_id(app) == app_record["bundleSHA256"] == read(work, "verified-zip")
            == read(work, "verified-dmg"), "app mismatch")
    proof = {"app": app_record, "dmg": {"sha256": sha(dmg)}, "zip": {"sha256": sha(zip_path)}}
    save(work, "verified-adhoc", proof)


def publication_adhoc(version, commit):
    """Verify the five-file ad-hoc Universal release set (OD-NEW-05)."""
    base = "LumenCortex-Desktop-" + version + "-macos-universal."
    with Path("manifest.json").open() as f:
        m = json.load(f)
    require(m["release"] is True and m["buildMode"] == "release" and not m["dirty"] and not m["overlay"]
            and m["gitCommit"] == commit and m["arch"] == "universal"
            and m["version"] == version and m["gitTag"] == "desktop/v" + version
            and m["core"]["published"] is True and m["core"]["releasePinned"] is True
            and m["core"]["local"] is False and not m["core"].get("localPath")
            and m["core"]["version"] == m["core"]["artifactVersion"] == "v" + version
            and m["core"]["runtimeVersion"].split("-")[0] == version
            and m["signing"] == "ad-hoc" and m["notarized"] is False
            and "distribution" not in m, "wrong ad-hoc publication identity")
    companion = m["companion"]
    require(companion["path"] == COMPANION and companion["identifier"] == COMPANION_ID
            and companion["archs"] == UNIVERSAL and re.fullmatch("[a-f0-9]{64}", companion["sha256"]),
            "invalid lcx companion record")
    artifacts = []
    for ext in ("dmg", "zip"):
        path = Path(base + ext)
        digest = sha(path)
        artifacts.append({"name": path.name, "size": path.stat().st_size, "sha256": digest})
    require(m["artifacts"] == artifacts, "manifest drift")
    sums = "".join(a["sha256"] + "  " + a["name"] + "\n" for a in artifacts)
    notes = Path("RELEASE_NOTES.md").read_text()
    require(Path("SHA256SUMS").read_text() == sums and sums in notes,
            "publication checksum mismatch")
    notes_lower = notes.lower()
    require("ad-hoc" in notes_lower and "not notarized" in notes_lower
            and "apple accepted" not in notes_lower
            and "developer id application" not in notes_lower,
            "release notes must truthfully declare ad-hoc and not notarized")


if __name__ == "__main__":
    try:
        command, *args = sys.argv[1:]
        paths = [Path(x) for x in args]
        if command == "preflight":
            preflight()
        elif command == "preflight-adhoc":
            preflight_adhoc()
        elif command == "publish":
            publication(*args)
        elif command == "publish-adhoc":
            publication_adhoc(*args)
        elif command == "companion":
            inspect_bundle(paths[0])
            companion_identity(paths[0], args[1].split(), args[2])
        elif command == "identity-adhoc":
            identity_adhoc(paths[0], *args[1:])
        elif command == "app":
            sign_app(*paths[:2], *args[2:])
        elif command == "app-adhoc":
            verify_app_adhoc(*paths[:2], *args[2:])
        elif command == "image":
            sign_image(*paths)
        elif command == "copy":
            verify_copy(*paths[:2], *args[2:])
        elif command == "copy-adhoc":
            verify_copy_adhoc(*paths[:2], *args[2:])
        elif command == "seal":
            seal(*paths)
        elif command == "seal-adhoc":
            seal_adhoc(*paths)
        else:
            raise Rejected("unknown operation")
    except Rejected as e:
        sys.exit("release signing: " + str(e))
    except (KeyError, OSError, ValueError, TypeError, AttributeError, plistlib.InvalidFileException):
        sys.exit("release signing: missing or malformed evidence")

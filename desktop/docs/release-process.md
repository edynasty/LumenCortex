# LumenCortex Desktop release process

Core and Desktop share one repository with separate Go modules and tags. Run Desktop commands
from `desktop/`. Development uses `replace github.com/edynasty/LumenCortex => ../`; remove it
with `go mod edit -dropreplace=github.com/edynasty/LumenCortex` before pinning a release.
Every stage below is implemented by a script in
`scripts/`; the tag-triggered GitHub workflow calls the same scripts, so CI and local runs cannot
drift apart.

**Local builds and candidates are always ad-hoc and not notarized.** `--mode release` has two
signing paths:

- `--signing developer-id` (the script default): a protected Mac, Developer ID Application signing
  and fresh Apple tickets (sections 3 and 4). The real credential-backed qualification is still
  pending; engineering fixtures are not proof of Apple acceptance.
- `--signing ad-hoc` (`OD-NEW-05`): an unnotarized ad-hoc Universal release. This is what the
  `desktop/vX.Y.Z` tag workflow (`desktop-release.yml`) publishes today.

## Artifact types

| Artifact | Where | What it is |
| --- | --- | --- |
| Wails scratch | `build/bin/` | Local and probe builds clean this directory before packaging so stale companions cannot ship. `wails dev` deletes its binary on exit. Never kept, never trusted. |
| Local build | `build/local/LumenCortex Desktop.app` | Verified build of the working tree (`scripts/build-macos.sh`); commit recorded as `<sha>-dirty` when the tree has changes. Previous build in `build/local/.previous/`. Not a release. |
| Local candidate | `build/candidates/<version>-<commit12>/` | Isolated build of an exact commit against a local Core checkout. File names carry `-local.<commit7>`; the manifest says `buildMode: local`. Not a release. |
| Release build | `build/releases/<version>/` | Isolated build of the tag `desktop/v<version>` with a SemVer Core pin, checked in a clean worktree. Only `--mode release` writes here. |
| Published release | GitHub Release for tag `desktop/vX.Y.Z` | Universal DMG + ZIP + `SHA256SUMS` + `manifest.json` + `RELEASE_NOTES.md`. |

The DMG is the installer: open it and drag **LumenCortex Desktop.app** to Applications. A `.pkg` is
unnecessary for a self-contained per-user app.

## Single version source

`wails.json` `info.productVersion` is the only place the app version is written.

- Wails writes it into the bundle's `CFBundleShortVersionString` and `CFBundleVersion`.
- `scripts/build-macos.sh` reads it and compiles it into the binary with
  `-ldflags "-X main.appVersion=<version> -X main.appCommit=<sha> -X main.appBuiltAt=<UTC RFC 3339>"`.
- The About box and `LumenCortex --version` show the same value, together with the Core module
  version from `runtime/debug.ReadBuildInfo`, Core's runtime version constant and the Go version.

Change it only with:

```bash
scripts/bump-version.sh 0.2.0     # edits wails.json and prints the follow-up steps
```

A Desktop release tag must be exactly `desktop/v` + `productVersion` (the root Core module is
released first, as `v` + the same version); `scripts/release-check.sh` fails otherwise,
and `scripts/verify-macos-bundle.sh` fails when the binary and Info.plist disagree.

### Binary diagnostics

```bash
"build/local/LumenCortex Desktop.app/Contents/MacOS/LumenCortex" --version
"build/local/LumenCortex Desktop.app/Contents/MacOS/LumenCortex" --self-check
```

`--version` prints one JSON object: `appVersion`, `commit`, `builtAt`, `coreModule`,
`coreVersion`, `coreLocal`/`coreLocalPath` (set when the build used a `replace`),
`coreRuntimeVersion`, `goVersion`, `goos`/`goarch`. `--self-check` opens no Core Engine: the app
reaches Core only through the external lcx daemon (DT-08), so the check finds lcx the way the
app does (`LCX_WAVE0_DAEMON`, then `Contents/MacOS/lcx` beside the binary, then `PATH`), starts a
private daemon instance in a fresh short `/tmp` root with an isolated `HOME`, registers a client
limited to `daemon.detach.v1`, requires `daemon.health` over the Unix socket to answer `ready`, then
runs `lcx daemon stop --confirm`, waits for the daemon process to exit and removes the root. It
prints the build identity plus a `daemon` object (`executable`, `source`, `serverInstanceId`, `pid`,
`hostApi`, `state`, `stopped`) and exits non-zero on failure. Neither mode opens a window.

### Bundled daemon

Every bundle ships `Contents/MacOS/lcx`, built by `scripts/build-macos.sh` (and the probe and
candidate builds) from the Core module `go.mod`/`go.sum` lock (`-mod=readonly`, `-trimpath`, cgo on)
for the bundle's architecture; `universal` compiles arm64 and amd64 separately and joins them with
`lipo`. It is signed on its own (ad hoc, identifier `com.wails.lumencortex-desktop.lcx`) before
the outer bundle, so `codesign --verify --deep --strict` covers it. Signing stays honest ad hoc
(`codesign --sign -`): no Developer ID and no notarization are claimed for local builds and
candidates. The verifier checks the companion identifier on every slice and compares its
`--version` product version with the app's `coreRuntimeVersion`. The optional ` (<sha>, <time>)`
and `+dirty` suffixes describe the build, not the product version. Update this companion by
replacing the complete Desktop app, never by updating a binary inside the signed bundle.

## Software Update

Settings → About → Software Update checks for a newer stable `desktop/vX.Y.Z` release. Desktop also checks quietly 30 seconds after launch, at most once every six hours. Downloads are opt-in. If the app is on a disk image or in a protected directory, move it to a writable Applications folder first. Installation pauses new work, waits for active tasks after confirmation, and never force-stops a daemon. Close active terminals or debug sessions if the background service declines to stop.

To enable installation, build the **receiving app** with `LCX_UPDATE_PUBLIC_KEY` set to the standard base64 encoding of a trusted 32-byte Ed25519 public key. For `scripts/release-candidate.sh --mode release`, set that variable and `LCX_UPDATE_KEY_FILE` pointing to the matching PKCS#8 PEM private key outside the checkout. The signing tool reads the key from stdin. Keep the key off the distribution server and out of build logs. Do not publish it. The `manifest.json` asset carries `update` (the exact UTF-8 JSON string covering version, platform, ZIP URL, size, SHA-256 and notes) and `updateSignature` (base64 Ed25519 signature of those bytes). This does not replace Apple code signing or notarization. Builds without a pin and releases without a valid signature cannot perform an automatic install; the manual DMG path remains available.

Desktop atomically exchanges the two complete bundles after quit. The helper keeps the previous app until the new window acknowledges startup. If launch fails it restores and reopens the old app. If a filesystem error also prevents restoration, preserve `.lcx-update-*/LumenCortex Desktop.app` beside the installation for manual recovery.

## 1. Local development build

```bash
scripts/build-macos.sh                 # use go.mod (the development replace or a published Core pin)
scripts/build-local-macos.sh           # build against the repository root
```

Both verify the bundle afterwards: structure, executable, architecture, ad-hoc signature, bundle
identifier, icon, Info.plist version, the companion `Contents/MacOS/lcx` (present, executable,
Mach-O of the requested architecture(s), own signature valid), the binary's `--version` agreement and
`--self-check` against that bundled daemon. Only a
bundle that passes replaces `build/local/LumenCortex Desktop.app` (the replaced one moves to
`build/local/.previous/`); a failed build leaves both untouched.

`wails dev` builds into `build/bin` and deletes the development binary from that bundle when it
exits. It cannot affect `build/local`.

## 2. Local release candidate

```bash
# Pre-flight: repository state, version/tag agreement, Core pin, toolchain, Go + frontend tests.
scripts/release-check.sh --mode local

# Isolated build + packaging + verification, against the repository root.
scripts/release-candidate.sh --mode local --arch arm64

# The same, but pinned to the root module's committed state instead of its working tree, and with
# an explicit pre-commit overlay of files that are not committed yet.
scripts/release-candidate.sh --mode local --arch arm64 --core-ref HEAD \
  --overlay main.go --overlay version.go --overlay wails.json --overlay scripts
```

`release-candidate.sh`:

- extracts the **exact HEAD commit** with `git archive` into a temporary directory, so uncommitted
  work in the working tree cannot leak into an artifact (that is what `--overlay` is for, in local
  mode only: it names the few pre-commit paths that are deliberately copied over the extracted tree
  and records them in `manifest.json`);
- never writes into `build/bin`, `build/local` or `/Applications`;
- writes local candidates to `build/candidates/<version>-<commit12>/` and release builds to
  `build/releases/<version>/`, so a candidate never lands where a release is expected;
- refuses to overwrite a non-empty output directory; `--force` moves it to
  `<root>/.backup/<name>-<timestamp>`. A release directory whose manifest records another commit is
  never replaced: bump the version instead;
- assembles everything in `<root>/.staging/` and moves it into place only after every verification
  passed, so a failure keeps the previous artifacts intact; it prints the `build.log` path;
- for `--mode local`, points the Desktop module at the root module with a local `replace` and
  records the Core commit, so the result is explicitly a **non-release** candidate.

Artifacts per output directory:

```text
build/releases/<version>/                         build/candidates/<version>-<commit12>/
  LumenCortex-Desktop-<version>-macos-<arch>.dmg    LumenCortex-Desktop-<version>-local.<commit7>-macos-<arch>.dmg
  LumenCortex-Desktop-<version>-macos-<arch>.zip    LumenCortex-Desktop-<version>-local.<commit7>-macos-<arch>.zip
  SHA256SUMS, manifest.json, RELEASE_NOTES.md, build.log, launch.log
```

Verification performed before the artifacts are published into that directory:

1. bundle structure, executable, architecture and signature (`codesign --verify --deep --strict`);
2. Info.plist identifier, executable and version, and `iconfile.icns` present;
3. the bundled binary's `--version` matches the Info.plist version;
4. `Contents/MacOS/lcx` is present, executable, of the bundle's architecture(s) and validly signed,
   and `--self-check` starts that bundled daemon, gets a ready `daemon.health` and stops it;
5. `hdiutil verify` on the DMG;
6. the DMG mounts read-only, contains an `Applications` symlink and the app inside passes the same
   checks;
7. `unzip -tq` plus extraction; the extracted app passes the same checks;
8. launch check: the extracted app is started with an isolated `HOME` and a private daemon instance
   (short `/tmp` runtime/state directories), confirmed alive for `LCX_LAUNCH_SECONDS` (default 8),
   then terminated with `SIGTERM`; the daemon it started is stopped with `lcx daemon stop --confirm`.

`manifest.json` records version, commit, `dirty: false`, build mode, architecture, the Core module
version and whether it is release-pinned, the toolchain, artifact sizes and SHA-256 values,
the overlay (if any) and the launch result. Local candidates always record `signing: "ad-hoc"`
and `notarized: false`. A public manifest records `developer-id` and `notarized: true` only after
the checks below. The additive `distribution` field records the team, public certificate fingerprint,
pre-staple submission IDs and digests, app file-set digest and final DMG/ZIP digests.

### Pre-flight check details

`scripts/release-check.sh` refuses:

- tracked modifications, or untracked files that are not ignored (`--allow-dirty` downgrades this to
  a warning and is rejected in `--mode release`);
- a Desktop tag on HEAD that is not `desktop/v` + `productVersion`;
- in `--mode release`: a missing tag, a Core pseudo-version, any `replace`, a `go.work`, a
  Core module that cannot be downloaded, or (for public release without `--core-git`) a non-stable
  version or Core pin that does not match `v<productVersion>`;
- a Node.js older than 22, or a missing Wails CLI.

It then runs `go build ./...`, `go vet ./...`, `go test -count=1 ./...`, `npx tsc --noEmit`,
`npm test`, `npm run build`, and optionally `npm run visual:test` (`--with-visual`).

## 3. Developer ID signing

This section and section 4 apply to `--signing developer-id` only. No committed workflow uses
signing credentials today; a Developer ID release needs the protected setup below. On a dedicated, disposable Apple Silicon
Mac with a trusted toolchain (full current Xcode, macOS 14+), the operator must pre-provision an
unlocked signing keychain with a valid **Developer ID Application** identity and a notarytool
keychain profile for the same team. Use a constrained runner account, a clean tool PATH and tightly
controlled key access; destroy the session and revoke access after the job. Never pass private
keys, passwords, Apple IDs or API tokens to these scripts, logs, workflow variables or artifacts.

Set only these selectors on the runner or in the protected `macos-release` environment:

- `LCX_DEVELOPER_ID_SHA1`: 40 hexadecimal digits identifying the exact public leaf certificate.
- `LCX_TEAM_ID`: ten uppercase alphanumeric characters.
- `LCX_NOTARY_PROFILE`: non-secret local keychain alias (letters, digits, underscore, dot, hyphen).

A Developer ID tag workflow requires protected stable tags and an approval-gated release environment. Restrict
the `lcx-macos-release` runner group to the trusted release workflow, never pull requests or
untrusted refs. Use the `lcx-release` label only there. Do not provision it unless this isolation
is enforced and the tag, build dependencies and release actions have been reviewed.

`scripts/release-check.sh` is source preflight, not a distribution verdict. Release mode rejects
`--skip-tests`. The `--core-git` option remains only for a non-publishable local pin preflight.
Public `release-candidate.sh` rejects `--skip-check`, local Core overrides and overlays. It repeats
the full clean-tag preflight with visual tests. The final app must be the Wails layout plus exactly
one audited companion, `Contents/MacOS/lcx` (the DT-08 daemon), bundle ID
`com.wails.lumencortex-desktop`, Universal 2 for both executables, exact version, commit and
matching released Core. Any other nested code requires an explicit inside-out signing design.
`scripts/release-signing.py` signs the companion first (identifier
`com.wails.lumencortex-desktop.lcx`), then the bundle, verifies both signatures and records the
companion's path, identifier, architectures and SHA-256 in the `distribution` evidence; every
packaged copy must carry the same companion digest.
Signing uses hardened runtime and a secure timestamp, with no added entitlement or deep signing.
Verification requires the exact Apple Developer ID certificate, Team ID, timestamp and runtime
flags on both slices. See [Apple distribution signing](https://developer.apple.com/documentation/xcode/creating-distribution-signed-code-for-the-mac/).

## 4. Notarization and delivery verification

The existing packaging flow invokes `scripts/release-signing.py` via the system Python in isolated
mode. It submits a temporary ZIP containing the signed app, waits for acceptance, verifies the
Apple log against the exact job, filename and submitted SHA-256, then staples and validates the app.
It builds the final ZIP and disk image from that stapled app. ZIP files cannot be stapled. The
DMG receives its own timestamped Developer ID signature, separate submission and staple. A timeout,
malformed response or unavailable credentials stop publication. Never infer acceptance from process
exit alone. Raw notary logs are not published; authorized operators can retrieve details by job ID.

Both packaged app copies must match the stapled original, pass strict signature and ticket checks,
Gatekeeper and `syspolicy_check distribution`. The DMG must pass image verification and Gatekeeper's
primary-signature assessment. Final artifact sizes and hashes are computed **after** stapling;
the publication check requires a matching commit, tag, version, manifest, checksums and release
notes for exactly the named universal assets. The original bundle diagnostics, isolated launch
and archive checks remain mandatory. See [Apple notarization](https://developer.apple.com/documentation/security/customizing-the-notarization-workflow)
and [packaging guidance](https://developer.apple.com/documentation/xcode/packaging-mac-software-for-distribution).

Run `/usr/bin/python3 -I -B scripts/release-signing_test.py` on macOS for offline recording fixtures.
Before actual distribution, qualify both downloads on a fresh Mac, including offline launch of their
stapled apps, restore/upgrade, and compare final checksums to the approved evidence. Fixtures do
not satisfy this requirement or authorize a tag, signing, submission or publication.

## 5. Formal release

Order is fixed: **Core first, Desktop second.**

1. **Core** (root module, tag `v<productVersion>`): finish the change, run `scripts/release-check.sh --mode local` from
   the repository root, commit, create the annotated tag `vX.Y.Z` on that commit (check first that
   `git tag -l vX.Y.Z` and `git ls-remote --tags origin vX.Y.Z` are both empty), then run
   `scripts/release-check.sh --mode release`. The tag must agree with the numeric core of
   `runtime.GoRuntimePreviewVersion` (for example `0.1.0-preview` ↔ `v0.1.0`).
2. **Desktop pin** (`desktop/` submodule): publish and verify the approved Core tag first. Pin precisely that same stable
   version in `go.mod` and `go.sum`, without a workspace override or replacement. Use
   `scripts/bump-version.sh` for Desktop. Review and commit the pin and version change only when
   separately authorized. `scripts/verify-core-dev-pin.sh` accepts this locked state when the pin,
   `productVersion` and a local `vX.Y.Z` tag agree. Restore the development `replace` in a later commit.
3. **Desktop tag**: check that `desktop/vX.Y.Z` does not exist locally or on `origin`, then create the
   annotated tag on the pin commit. Never move or recreate an existing tag; a fix is a new version.
4. **Build** (separately authorized only): `scripts/release-candidate.sh --mode release --arch universal`.
   On a clean tagged checkout this runs the full preflight and builds the exact commit into
   `build/releases/X.Y.Z/`. The default `--signing developer-id` uses the signing key and
   **submits artifacts to Apple**; add `--signing ad-hoc` for the unnotarized `OD-NEW-05` path.
5. **Record**: write the commit, tags, artifact paths and SHA-256 values in a report.
6. **Publish** (owner): after the approved Core publication, push the Desktop commit and tag. The
   `macOS release` workflow re-runs the check against the published Core module, builds the
   isolated ad-hoc universal artifacts and attaches DMG, ZIP, `SHA256SUMS`, `manifest.json` and
   `RELEASE_NOTES.md` to the GitHub Release. Download them and verify `SHA256SUMS` before calling
   the release delivered.

Core and Desktop are separate Go modules in one repository with separate tags; for unified public releases
(including `v0.3.0`), Desktop `desktop/vX.Y.Z` must pin the matching published stable Core tag `vX.Y.Z`.
Whether future independent Desktop patch releases (for example Desktop `desktop/v0.3.1` over Core `v0.3.0`)
should be allowed is an open future product-policy question requiring an explicit owner decision.
Never tag a dirty tree, and never create or push tags without owner authorization.

## 6. Upgrade and data compatibility

- Install or replace an app:

  ```bash
  scripts/install-local-macos.sh build/releases/0.1.0/LumenCortex-Desktop-0.1.0-macos-arm64.dmg
  scripts/install-local-macos.sh <dmg-or-app> /path/to/Applications
  ```

  The helper verifies the source before writing, moves an existing installation to
  `<destination>/.lumencortex-backups/<name>-<timestamp>.app` instead of overwriting it, and
  verifies the installed copy. The default destination is `~/Applications`.

- Workspace data is not stored in the app bundle. Replacing the app does not touch it.
- Core migrates an older workspace database forward on first open. A database written by a newer
  Core is refused (`ErrSchemaTooNew`) rather than modified, so back up a workspace before
  downgrading, and use `lcx db downgrade --to <schema>` with the newer binary when a downgrade is
  intended.
- Global configuration lives under the user's config directory (`~/.config/lumencortex`), not in the
  bundle.

## Release checklist

- [ ] `scripts/release-check.sh --mode release` passes on the exact tag commit.
- [ ] Core tag published before Desktop pins it; no `replace`, no `go.work`, no pseudo-version.
- [ ] `scripts/release-candidate.sh --mode release --arch universal` produced DMG, ZIP, `SHA256SUMS`,
      `manifest.json`, `RELEASE_NOTES.md`.
- [ ] Launch check and all bundle/DMG/ZIP verifications passed.
- [ ] `developer-id` only: genuine signing, Apple receipt linkage and staple validation recorded.
- [ ] `ad-hoc` only: manifest records `signing: "ad-hoc"`, `notarized: false`.
- [ ] Both downloads verified.
- [ ] Tag pushed; CI artifacts downloaded and checksums verified.

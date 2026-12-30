#!/usr/bin/env bash
# Build, verify and package a macOS release candidate from the exact HEAD commit.
#
# The source is extracted with `git archive` into a temporary directory, so uncommitted work in the
# working tree can never leak into an artifact, and neither the Wails scratch directory build/bin nor
# the local build build/local is touched. Output (all ignored):
#
#   --mode release  build/releases/<version>/                       LumenCortex-Desktop-<version>-macos-<arch>.*
#   --mode local    build/candidates/<version>-<commit12>/          LumenCortex-Desktop-<version>-local.<commit7>-macos-<arch>.*
#
# each with SHA256SUMS, manifest.json, RELEASE_NOTES.md, build.log and launch.log. Artifacts are
# assembled in a staging directory and moved into place only after every verification passed, so a
# failed build leaves the previous artifacts untouched.
#
# Usage: scripts/release-candidate.sh [--mode local|release] [--signing developer-id|ad-hoc]
#                                     [--arch arm64|universal] [--force]
#                                     [--skip-check] [--core <path>] [--core-ref <rev>]
#                                     [--overlay <path>]...
#
#   --mode local    (default) The Core pin may be a pseudo-version or a local replace; the build uses
#                   the repository root and the artifacts are recorded as non-release.
#   --signing <kind> Release mode only: developer-id (default) signs and notarizes with Apple
#                   Developer ID; ad-hoc publishes an unnotarized ad-hoc Universal release (OD-NEW-05).
#   --core-ref <rev> Build against a Core revision extracted from the repository root instead of its
#                   working tree, so uncommitted Core work cannot leak into the artifact either.
#   --overlay <path> Local mode only. Copy a working-tree path over the extracted HEAD tree before
#                   building, to verify a change set before it is committed; every overlaid path is
#                   recorded in manifest.json, and nothing else from the working tree is included.
#   --mode release  Requires the exact tag desktop/v<productVersion> on HEAD and a SemVer Core pin. The
#                   pre-flight runs in a temporary clean worktree of HEAD. This checkout must also
#                   be clean: signing and packaging logic must come from the same revision.
#   Public release: universal only, matching published Core tag, no local overrides.
#   Signing and keychain prerequisites: docs/release-process.md.
#   --force         Move an existing output directory to <output root>/.backup/<name>-<ts> instead of
#                   refusing. A release directory built from a different commit is never replaced.
#   --skip-check    Local candidates only. Public builds always run the full visual release gate.
set -Eeuo pipefail

cd "$(dirname "$0")/.."
# shellcheck source=scripts/release-lib.sh
source scripts/release-lib.sh

usage_error() {
  printf 'FAIL: %s\n' "$*" >&2
  exit 2
}

if [[ $# -eq 1 && ( "$1" == -h || "$1" == --help ) ]]; then
  sed -n '2,36p' "$0" | sed 's/^# \{0,1\}//'
  exit 0
fi

mode=local
signing=developer-id
seen_mode=
seen_signing=
seen_arch=
seen_core=
seen_core_ref=
seen_core_git=
arch=arm64
force=0
skip_check=0
core_source="${LCX_CORE_SOURCE:-..}"
core_ref=""
custom_core=0
core_git=""
overlays=()
while [[ $# -gt 0 ]]; do
  case "$1" in
    --mode|--mode=*)
      [[ -z "$seen_mode" ]] || usage_error "duplicate --mode"
      seen_mode=1
      if [[ "$1" == --mode ]]; then
        [[ $# -ge 2 ]] || usage_error "--mode requires a value"
        mode="$2"; shift 2
      else
        mode="${1#*=}"; shift
      fi
      [[ -n "$mode" ]] || usage_error "--mode requires a value"
      [[ "$mode" == local || "$mode" == release ]] || usage_error "--mode must be local or release (got: $mode)" ;;
    --signing|--signing=*)
      [[ -z "$seen_signing" ]] || usage_error "duplicate --signing"
      seen_signing=1
      if [[ "$1" == --signing ]]; then
        [[ $# -ge 2 ]] || usage_error "--signing requires a value"
        signing="$2"; shift 2
      else
        signing="${1#*=}"; shift
      fi
      [[ -n "$signing" ]] || usage_error "--signing requires a value"
      [[ "$signing" == developer-id || "$signing" == ad-hoc ]] || usage_error "--signing must be developer-id or ad-hoc (got: $signing)" ;;
    --arch|--arch=*)
      [[ -z "$seen_arch" ]] || usage_error "duplicate --arch"
      seen_arch=1
      if [[ "$1" == --arch ]]; then
        [[ $# -ge 2 ]] || usage_error "--arch requires a value"
        arch="$2"; shift 2
      else
        arch="${1#*=}"; shift
      fi
      [[ -n "$arch" ]] || usage_error "--arch requires a value"
      case "$arch" in
        arm64|x86_64|universal) ;;
        *) usage_error "unsupported architecture: $arch (expected arm64, x86_64, or universal)" ;;
      esac ;;
    --core|--core=*)
      [[ -z "$seen_core" ]] || usage_error "duplicate --core"
      seen_core=1; custom_core=1
      if [[ "$1" == --core ]]; then
        [[ $# -ge 2 ]] || usage_error "--core requires a value"
        core_source="$2"; shift 2
      else
        core_source="${1#*=}"; shift
      fi
      [[ -n "$core_source" && "$core_source" != -* ]] || usage_error "--core requires a value" ;;
    --core-ref|--core-ref=*)
      [[ -z "$seen_core_ref" ]] || usage_error "duplicate --core-ref"
      seen_core_ref=1
      if [[ "$1" == --core-ref ]]; then
        [[ $# -ge 2 ]] || usage_error "--core-ref requires a value"
        core_ref="$2"; shift 2
      else
        core_ref="${1#*=}"; shift
      fi
      [[ -n "$core_ref" && "$core_ref" != -* ]] || usage_error "--core-ref requires a value" ;;
    --core-git|--core-git=*)
      [[ -z "$seen_core_git" ]] || usage_error "duplicate --core-git"
      seen_core_git=1
      if [[ "$1" == --core-git ]]; then
        [[ $# -ge 2 ]] || usage_error "--core-git requires a value"
        core_git="$2"; shift 2
      else
        core_git="${1#*=}"; shift
      fi
      [[ -n "$core_git" && "$core_git" != -* ]] || usage_error "--core-git requires a value" ;;
    --overlay|--overlay=*)
      if [[ "$1" == --overlay ]]; then
        [[ $# -ge 2 ]] || usage_error "--overlay requires a value"
        overlay_val="$2"; shift 2
      else
        overlay_val="${1#*=}"; shift
      fi
      [[ -n "$overlay_val" && "$overlay_val" != -* ]] || usage_error "--overlay requires a value"
      overlays+=("$overlay_val") ;;
    --force) force=1; shift ;;
    --skip-check) skip_check=1; shift ;;
    -h|--help) usage_error "$1 must be the only argument" ;;
    *) usage_error "unknown argument: $1" ;;
  esac
done
if [[ "$mode" == release && "${#overlays[@]}" -gt 0 ]]; then
  usage_error "--overlay is for local candidates; a release is built from the tagged commit only"
fi
if [[ -n "$seen_signing" && "$mode" != release ]]; then
  usage_error "--signing is only valid with --mode release"
fi
[[ -z "$core_git" ]] || usage_error "--core-git is limited to standalone preflight, not packaging"
if [[ "$mode" == release ]]; then
  [[ "$skip_check" == 0 ]] || usage_error "--skip-check is local-only"
  [[ "$custom_core" == 0 && -z "$core_ref" ]] || usage_error "local Core overrides are forbidden"
  [[ "$arch" == universal ]] || usage_error "public distribution requires --arch universal"
fi

distribution() {
  /usr/bin/python3 -I -B scripts/release-signing.py "$@"
}
if [[ "$mode" == release ]]; then
  [[ -z "${GOFLAGS:-}" ]] || lcx_die "unset GOFLAGS for release"
  export GOENV=off LCX_ALLOW_PROBE_BUNDLE=0 LCX_EXPECT_BUNDLE_ID=com.wails.lumencortex-desktop
  export PATH="/usr/bin:/bin:/usr/sbin:/sbin:$PATH"
  if [[ "$signing" == ad-hoc ]]; then
    distribution preflight-adhoc
  else
    distribution preflight
  fi
  active_workspace="$(go env GOWORK)" || lcx_die "cannot check workspace mode"
  [[ ! -e go.work && ! -e ../go.work && ( -z "$active_workspace" || "$active_workspace" == off ) ]] ||
    lcx_die "a workspace override cannot enter a release"
fi

version="$(lcx_read_version .)"
lcx_semver "$version" || lcx_die "wails.json info.productVersion is not SemVer: '${version}'"
commit="$(git rev-parse HEAD)"
tag="$(lcx_desktop_tag "$version")"
if [[ "$mode" == "release" && "$tag" != "desktop/v$version" ]]; then
  lcx_die "release mode requires tag desktop/v$version on HEAD (found: ${tag:-none})"
fi

if [[ "$mode" == release ]]; then
  [[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || lcx_die "stable Desktop version required"
  source_status="$(git status --porcelain --untracked-files=normal)"
  [[ -z "$source_status" ]] || lcx_die "public release requires a clean checkout"
  out_root="build/releases"
  out_name="$version"
  base="LumenCortex-Desktop-${version}-macos-${arch}"
else
  out_root="build/candidates"
  out_name="$version-${commit:0:12}"
  base="LumenCortex-Desktop-${version}-local.${commit:0:7}-macos-${arch}"
fi
out_dir="$out_root/$out_name"
backup_root="$out_root/.backup"

# Fail before the long build when the destination is taken. A published version is immutable: a
# release directory recorded for another commit is never replaced, even with --force.
if [[ -d "$out_dir" && -n "$(ls -A "$out_dir" 2>/dev/null)" ]]; then
  if [[ "$mode" == release ]]; then
    [[ -f "$out_dir/manifest.json" ]] || lcx_die "cannot establish existing release identity"
    existing="$(/usr/bin/python3 -c 'import json,sys; m=json.load(open(sys.argv[1])); print(m.get("buildMode",""), m.get("gitCommit",""))' "$out_dir/manifest.json" 2>/dev/null || true)"
    if [[ "$existing" != "release $commit" ]]; then
      lcx_die "$out_dir already holds release $version from commit ${existing#* }; bump the version instead of rebuilding it from $commit"
    fi
  fi
  [[ "$force" -eq 1 ]] ||
    lcx_die "refusing to overwrite non-empty $out_dir (pass --force to move it to $backup_root/$out_name-<timestamp>)"
fi

export LCX_CORE_TAG_COMMIT=""
core_desc=""
core_local_commit=""

check_worktree=""
if [[ "$skip_check" -eq 0 ]]; then
  if [[ "$mode" == local ]]; then
    # The artifact is built from HEAD only, so a dirty working tree is recorded, not fatal.
    scripts/release-check.sh --mode local --allow-dirty
  else
    # Check the exact tagged revision in a second clean worktree without local build outputs.
    check_worktree="$(mktemp -d "${TMPDIR:-/tmp}/lcx-release-check.XXXXXX")"
    git worktree add --detach --quiet "$check_worktree/tree" "$commit"
    check_args=(--mode release --with-visual)
    if [[ "$signing" == ad-hoc ]]; then
      check_args+=(--signing ad-hoc)
    fi
    if ! (cd "$check_worktree/tree/desktop" && scripts/release-check.sh "${check_args[@]}"); then
      git worktree remove --force "$check_worktree/tree" || true
      rm -rf "$check_worktree"
      lcx_die "release check failed in a clean worktree of $commit"
    fi
    git worktree remove --force "$check_worktree/tree"
    rm -rf "$check_worktree"
    check_worktree=""
  fi
fi

mkdir -p "$out_root/.staging"
# The signing tool runs from the extracted source tree, not this checkout.
staging="$(mktemp -d "$PWD/$out_root/.staging/$out_name.XXXXXX")"
log="$staging/build.log"
exec > >(tee -a "$log") 2>&1
on_error() {
  status=$?
  printf '\nFAILED (exit %s). Build log: %s\nPrevious artifacts in %s are unchanged.\n' "$status" "$log" "$out_dir" >&2
  exit "$status"
}
trap on_error ERR

work="$(mktemp -d "${TMPDIR:-/tmp}/lcx-rc.XXXXXX")"
mnt=""
dmg=""
# A mounted DMG must be detached before the temporary tree can be removed; a busy volume is retried
# and then force-detached, and if it is still mounted the tree is left in place rather than deleted.
detach_dmg() {
  [[ -n "$mnt" ]] || return 0
  for _ in 1 2 3 4 5; do
    if hdiutil detach "$mnt" -quiet >/dev/null 2>&1; then
      return 0
    fi
    sleep 1
  done
  hdiutil detach "$mnt" -force -quiet >/dev/null 2>&1
}
cleanup() {
  detach_dmg || { printf 'warning: could not detach image; retaining %s\n' "$work" >&2; return 0; }
  if [[ -n "$dmg" && -f "$dmg" ]]; then
    lcx_detach_image "$dmg" || true
  fi
  if [[ -n "$mnt" ]] && mount | grep -q " on ${mnt} "; then
    printf 'warning: DMG is still mounted at %s; leaving %s in place\n' "$mnt" "$work" >&2
    return 0
  fi
  rm -rf "$work"
}
trap cleanup EXIT

lcx_step "Source (commit $commit, mode $mode, arch $arch)"
repo_root="$(git rev-parse --show-toplevel)"
src="$work/src/desktop"
mkdir -p "$work/src"
git -C "$repo_root" archive --format=tar "$commit" desktop | tar -x -C "$work/src"
[[ -f "$src/wails.json" ]] || lcx_die "git archive did not produce a project tree"
if [[ "${#overlays[@]}" -gt 0 ]]; then
  for path in "${overlays[@]}"; do
    [[ -e "$path" ]] || lcx_die "overlay path does not exist: $path"
    [[ "$path" != /* && "/$path/" != */../* ]] || lcx_die "overlay paths must stay within desktop/: $path"
    mkdir -p "$src/$(dirname "$path")"
    if [[ -d "$path" ]]; then
      mkdir -p "$src/$path"
      ditto "$path" "$src/$path"
    else
      ditto "$path" "$src/$path"
    fi
  done
  printf 'overlay (pre-commit files recorded in the manifest): %s\n' "${overlays[*]}"
fi
if [[ "$mode" == local ]]; then
  core_dir="$(cd "$core_source" && pwd)"
  [[ -f "$core_dir/go.mod" ]] || lcx_die "Core checkout has no go.mod: $core_dir"
  grep -q '^module github.com/edynasty/LumenCortex$' "$core_dir/go.mod" ||
    lcx_die "not a LumenCortex Core module: $core_dir"
  if [[ -n "$core_ref" ]]; then
    core_local_commit="$(git -C "$core_dir" rev-parse "${core_ref}^{commit}" 2>/dev/null)" ||
      lcx_die "unknown Core revision: $core_ref"
    core_dir_archive="$work/core"
    mkdir -p "$core_dir_archive"
    git -C "$core_dir" archive --format=tar "$core_local_commit" | tar -x -C "$core_dir_archive"
    core_dir="$core_dir_archive"
    core_desc="$core_source@$core_local_commit"
    printf 'core: %s at %s (local replace, non-release)\n' "$core_source" "$core_local_commit"
  else
    core_local_commit="$(git -C "$core_dir" rev-parse HEAD 2>/dev/null || printf 'unknown')"
    core_desc="$core_dir (working tree)"
    printf 'core: %s at %s (working tree, local replace, non-release)\n' "$core_dir" "$core_local_commit"
  fi
  (cd "$src" && go mod edit -replace="github.com/edynasty/LumenCortex=$core_dir")
  printf 'source: git archive of %s\n' "$commit"
else
  (cd "$src" && lcx_require_no_replace)
  resolved="$(cd "$src" && lcx_core_pin)" || lcx_die "Core resolution failed"
  [[ "$resolved" == "v$version|" ]] || lcx_die "expected matching stable Core without replace"
  printf 'source: git archive of %s (tag %s)\ncore: published module pin\n' "$commit" "$tag"
fi

lcx_step "Build"
(
  cd "$src"
  LCX_BUILD_ARCH="$arch" LCX_APP_VERSION="$version" LCX_APP_COMMIT="$commit" \
    scripts/build-macos.sh -clean
)
app="$src/build/local/LumenCortex Desktop.app"
[[ -d "$app" ]] || lcx_die "build produced no app bundle: $app"

if [[ "$skip_check" -eq 0 ]]; then
  # The pre-flight check ran against the working tree; these run against the extracted commit plus
  # the declared overlay, which is what actually ships. wails build already installed node_modules.
  lcx_step "Artifact source checks"
  (cd "$src" && go build ./... && go vet ./... && go test -count=1 ./...)
  (cd "$src/frontend" && npx tsc --noEmit && npm test)
fi

if [[ "$mode" == release ]]; then
  if [[ "$signing" == ad-hoc ]]; then
    lcx_step "Ad-hoc app identity and signature verification"
    distribution app-adhoc "$work" "$app" "$version" "$commit"
    scripts/verify-macos-bundle.sh "$app" "$arch" "$version"
  else
    lcx_step "Developer ID and app notarization"
    distribution app "$work" "$app" "$version" "$commit"
    scripts/verify-macos-bundle.sh "$app" "$arch" "$version"
  fi
fi

verify_dmg() {
  # hdiutil verify can fail transiently while the image is attached. Retain the bounded retry
  # for integrity checks, but do not use integrity as evidence of detachment.
  local phase="${1:-ordinary}" verify_attempt=0
  while :; do
    if [[ "$phase" == pre-sign ]]; then
      lcx_detach_image "$dmg" || exit 1
    else
      lcx_detach_image "$dmg" || true
    fi
    if hdiutil verify "$dmg" >/dev/null; then
      return 0
    fi
    verify_attempt=$((verify_attempt + 1))
    [[ "$verify_attempt" -lt 5 ]] || lcx_die "hdiutil verify failed for $dmg"
    sleep 2
  done
}

lcx_step "Package"
dmg="$staging/${base}.dmg"
zip_path="$staging/${base}.zip"
dmg_stage="$work/dmg"
mkdir -p "$dmg_stage"
ditto "$app" "$dmg_stage/LumenCortex Desktop.app"
ln -s /Applications "$dmg_stage/Applications"
hdiutil create -quiet -volname "LumenCortex Desktop ${version}" -srcfolder "$dmg_stage" -ov -format UDZO "$dmg"
ditto -c -k --sequesterRsrc --keepParent "$app" "$zip_path"
if [[ "$mode" == release ]]; then
  verify_dmg pre-sign
  # Use a fresh authoritative snapshot immediately before signing; do not detach here.
  lcx_require_image_detached "$dmg" || exit 1
  if [[ "$signing" != ad-hoc ]]; then
    lcx_step "Developer ID and disk image notarization"
    distribution image "$work" "$dmg" "$zip_path"
  fi
fi
printf 'dmg: %s\nzip: %s\n' "$dmg" "$zip_path"

lcx_step "Verify DMG"
verify_dmg
lcx_ok "hdiutil verify"
mnt="$work/mnt"
mkdir -p "$mnt"
mnt="$(cd "$mnt" && pwd -P)"
attach_attempt=0
until hdiutil attach -readonly -nobrowse -noautoopen -mountpoint "$mnt" "$dmg" >/dev/null 2>&1; do
  attach_attempt=$((attach_attempt + 1))
  [[ "$attach_attempt" -lt 5 ]] || lcx_die "cannot mount $dmg read-only"
  lcx_detach_image "$dmg" || true
  sleep 2
done
[[ -L "$mnt/Applications" ]] || lcx_die "DMG has no /Applications symlink"
[[ "$(readlink "$mnt/Applications")" == "/Applications" ]] || lcx_die "DMG Applications link does not point at /Applications"
if [[ "$mode" == release ]]; then
  if [[ "$signing" == ad-hoc ]]; then
    distribution copy-adhoc "$work" "$mnt/LumenCortex Desktop.app" dmg
  else
    distribution copy "$work" "$mnt/LumenCortex Desktop.app" dmg
  fi
fi
scripts/verify-macos-bundle.sh "$mnt/LumenCortex Desktop.app" "$arch" "$version"
detach_dmg || lcx_die "failed to detach verified disk image"
mnt=""

lcx_step "Verify ZIP"
unzip -tq "$zip_path" >/dev/null
lcx_ok "zip integrity"
extract="$work/extract"
mkdir -p "$extract"
ditto -x -k "$zip_path" "$extract"
if [[ "$mode" == release ]]; then
  if [[ "$signing" == ad-hoc ]]; then
    distribution copy-adhoc "$work" "$extract/LumenCortex Desktop.app" zip
  else
    distribution copy "$work" "$extract/LumenCortex Desktop.app" zip
  fi
fi
scripts/verify-macos-bundle.sh "$extract/LumenCortex Desktop.app" "$arch" "$version"

lcx_step "Launch check"
launch_log="$work/launch.log"
launch_seconds="${LCX_LAUNCH_SECONDS:-8}"
if [[ "$mode" == release ]]; then launch_seconds=8; fi
if launch_result="$(lcx_launch_check "$extract/LumenCortex Desktop.app" "$launch_seconds" "$launch_log")"; then
  lcx_ok "launch check: $launch_result"
  cp "$launch_log" "$staging/launch.log"
else
  lcx_die "launch check failed (log: $launch_log)"
fi

if [[ "$mode" == release ]]; then
  if [[ "$signing" == ad-hoc ]]; then
    distribution seal-adhoc "$work" "$app" "$dmg" "$zip_path"
  else
    distribution seal "$work" "$app" "$dmg" "$zip_path"
  fi
fi
lcx_step "Checksums"
(
  cd "$staging"
  shasum -a 256 "$(basename "$dmg")" "$(basename "$zip_path")" > SHA256SUMS
)
cat "$staging/SHA256SUMS"

lcx_step "Manifest and release notes"
app_json="$("$app/Contents/MacOS/LumenCortex" --version)"
app_field() {
  printf '%s' "$app_json" | /usr/bin/python3 -c 'import json,sys; print(json.load(sys.stdin).get(sys.argv[1], ""))' "$1"
}
core_artifact_version="$(app_field coreVersion)"
if [[ "$mode" == release ]]; then
  core_required_version="$(cd "$src" && go list -m -f '{{.Version}}' github.com/edynasty/LumenCortex)"
  [[ "$core_required_version" == "v$version" ]] || lcx_die "Core pin drifted during build"
else
  core_required_version="$(cd "$src" && go list -m -f '{{.Version}}' github.com/edynasty/LumenCortex 2>/dev/null || true)"
fi
core_version="${core_required_version:-$core_artifact_version}"
core_local="$(app_field coreLocal)"
core_local_path="$(app_field coreLocalPath)"
core_runtime="$(app_field coreRuntimeVersion)"
artifact_go="$(app_field goVersion)"
wails_path="$(lcx_wails_path)"
wails_version=""
if [[ -n "$wails_path" ]]; then wails_version="$("$wails_path" version 2>/dev/null | sed -n '1p')"; fi
release_pinned=false
if [[ "$mode" == release && "$core_local" != "True" && "$core_local" != "true" ]] && ! lcx_pseudo_version "$core_version"; then
  release_pinned=true
fi

# The previous tag is the newest one reachable from HEAD's parent: describing HEAD itself returns the
# tag being released and an empty change list.
prev_tag="$(git describe --tags --match 'desktop/v*' --abbrev=0 HEAD^ 2>/dev/null || true)"
if [[ -n "$prev_tag" ]]; then
  change_range="$prev_tag..HEAD"
  changes_scope="since $prev_tag"
else
  change_range="HEAD"
  changes_scope="since the first commit (no previous tag)"
fi
git --no-pager log -n 40 --pretty=format:'- %h %s' "$change_range" > "$staging/changes.txt" || true

LCX_DISTRIBUTION_PROOF="$work/verified-distribution.json" \
LCX_ADHOC_PROOF="$work/verified-adhoc.json" \
LCX_SIGNING="$signing" \
LCX_MANIFEST_PATH="$staging/manifest.json" \
LCX_VERSION="$version" \
LCX_MODE="$mode" \
LCX_COMMIT="$commit" \
LCX_TAG="$tag" \
LCX_ARCH="$arch" \
LCX_CORE_VERSION="$core_version" \
LCX_CORE_ARTIFACT_VERSION="$core_artifact_version" \
LCX_CORE_LOCAL="$core_local" \
LCX_CORE_LOCAL_PATH="$core_local_path" \
LCX_CORE_LOCAL_DESC="${core_desc:-}" \
LCX_CORE_LOCAL_COMMIT="${core_local_commit:-}" \
LCX_CORE_RUNTIME="$core_runtime" \
LCX_CORE_RELEASE_PINNED="$release_pinned" \
LCX_ARTIFACT_GO="$artifact_go" \
LCX_GO="$(go version | awk '{print $3}')" \
LCX_NODE="$(node --version)" \
LCX_NPM="$(npm --version)" \
LCX_WAILS="$wails_version" \
LCX_MACOS="$(sw_vers -productVersion)" \
LCX_XCODE="$(xcode-select -p)" \
LCX_DMG="$dmg" \
LCX_ZIP="$zip_path" \
LCX_LAUNCH_RESULT="$launch_result" \
LCX_OVERLAY="${overlays[*]:-}" \
/usr/bin/python3 -I -B - <<'PY'
import hashlib, json, os
from datetime import datetime, timezone

def artifact(path):
    digest = hashlib.sha256()
    with open(path, "rb") as handle:
        for chunk in iter(lambda: handle.read(1 << 20), b""):
            digest.update(chunk)
    return {"name": os.path.basename(path), "size": os.path.getsize(path), "sha256": digest.hexdigest()}

env = os.environ
manifest = {
    "schema": 1,
    "app": "LumenCortex Desktop",
    "version": env["LCX_VERSION"],
    "buildMode": env["LCX_MODE"],
    "release": env["LCX_MODE"] == "release",
    "gitCommit": env["LCX_COMMIT"],
    "gitTag": env["LCX_TAG"] or None,
    "dirty": False,
    "overlay": env["LCX_OVERLAY"].split() if env["LCX_OVERLAY"] else [],
    "arch": env["LCX_ARCH"],
    "builtAt": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
    "core": {
        "module": "github.com/edynasty/LumenCortex",
        "version": env["LCX_CORE_VERSION"],
        "artifactVersion": env["LCX_CORE_ARTIFACT_VERSION"],
        "releasePinned": env["LCX_CORE_RELEASE_PINNED"] == "true",
        "local": env["LCX_CORE_LOCAL"] in ("True", "true"),
        "localPath": env["LCX_CORE_LOCAL_DESC"] or env["LCX_CORE_LOCAL_PATH"] or None,
        "localCommit": env["LCX_CORE_LOCAL_COMMIT"] or None,
        "published": env["LCX_MODE"] == "release" and not env["LCX_CORE_TAG_COMMIT"],
        "tagCommit": env["LCX_CORE_TAG_COMMIT"] or None,
        "runtimeVersion": env["LCX_CORE_RUNTIME"],
    },
    "toolchain": {
        "go": env["LCX_GO"],
        "artifactGo": env["LCX_ARTIFACT_GO"],
        "node": env["LCX_NODE"],
        "npm": env["LCX_NPM"],
        "wails": env["LCX_WAILS"],
        "macOS": env["LCX_MACOS"],
        "xcode": env["LCX_XCODE"],
    },
    "signing": "ad-hoc",
    "notarized": False,
    "artifacts": [artifact(env["LCX_DMG"]), artifact(env["LCX_ZIP"])],
    "verification": {
        "bundle": "ok",
        "dmg": "ok",
        "zip": "ok",
        "launch": env["LCX_LAUNCH_RESULT"],
    },
}
if manifest["release"]:
    core = manifest["core"]
    if env.get("LCX_SIGNING") == "ad-hoc":
        with open(env["LCX_ADHOC_PROOF"], encoding="utf-8") as proof_file:
            proof = json.load(proof_file)
        app = proof["app"]
        if not (app["commit"] == manifest["gitCommit"] and app["version"] == manifest["version"]
                and core["releasePinned"] and core["published"] and not core["localPath"]
                and core["version"] == core["artifactVersion"] == "v" + manifest["version"]
                and [a["sha256"] for a in manifest["artifacts"]] ==
                    [proof["dmg"]["sha256"], proof["zip"]["sha256"]]):
            raise SystemExit("ad-hoc release identity or artifact evidence mismatch")
        manifest.update(signing="ad-hoc", notarized=False, companion=app["companion"])
    else:
        with open(env["LCX_DISTRIBUTION_PROOF"], encoding="utf-8") as proof_file:
            proof = json.load(proof_file)
        app = proof["app"]
        if not (app["commit"] == manifest["gitCommit"] and app["version"] == manifest["version"]
                and core["releasePinned"] and core["published"] and not core["localPath"]
                and core["version"] == core["artifactVersion"] == "v" + manifest["version"]
                and app["status"] == proof["dmg"]["status"] == "Accepted"
                and app["staplerValidated"] and proof["dmg"]["staplerValidated"]
                and [a["sha256"] for a in manifest["artifacts"]] ==
                    [proof["dmg"]["sha256"], proof["zip"]["sha256"]]):
            raise SystemExit("release identity or notarization evidence mismatch")
        manifest.update(signing="developer-id", notarized=True, distribution=proof)
with open(env["LCX_MANIFEST_PATH"], "x", encoding="utf-8") as handle:
    json.dump(manifest, handle, indent=2, ensure_ascii=False)
    handle.write("\n")
PY

LCX_NOTES_PATH="$staging/RELEASE_NOTES.md" \
LCX_VERSION="$version" \
LCX_MODE="$mode" \
LCX_SIGNING="$signing" \
LCX_COMMIT="$commit" \
LCX_TAG="$tag" \
LCX_ARCH="$arch" \
LCX_CORE_VERSION="$core_version" \
LCX_CORE_ARTIFACT_VERSION="$core_artifact_version" \
LCX_CORE_RUNTIME="$core_runtime" \
LCX_CORE_LOCAL_PATH="$core_local_path" \
LCX_CORE_LOCAL_DESC="${core_desc:-}" \
LCX_CORE_RELEASE_PINNED="$release_pinned" \
LCX_CHANGES_SCOPE="$changes_scope" \
LCX_STAGING="$staging" \
LCX_OVERLAY="${overlays[*]:-}" \
LCX_DMG_NAME="$(basename "$dmg")" \
LCX_ZIP_NAME="$(basename "$zip_path")" \
/usr/bin/python3 -I -B - <<'PY'
import os

env = os.environ
staging = env["LCX_STAGING"]
with open(os.path.join(staging, "changes.txt"), encoding="utf-8") as handle:
    changes = handle.read().strip() or "- (no commits)"
with open(os.path.join(staging, "SHA256SUMS"), encoding="utf-8") as handle:
    checksums = handle.read().strip()
if env["LCX_CORE_LOCAL_DESC"] or env["LCX_CORE_LOCAL_PATH"]:
    core_source = "local replace: " + (env["LCX_CORE_LOCAL_DESC"] or env["LCX_CORE_LOCAL_PATH"])
elif env["LCX_CORE_TAG_COMMIT"]:
    core_source = "tag at Core commit %s, not yet pushed" % env["LCX_CORE_TAG_COMMIT"]
else:
    core_source = "published tag"
core_line = "%s (%s)" % (env["LCX_CORE_VERSION"], core_source)
if env["LCX_CORE_ARTIFACT_VERSION"] != env["LCX_CORE_VERSION"]:
    core_line += ", binary reports " + env["LCX_CORE_ARTIFACT_VERSION"]
if env["LCX_MODE"] != "release":
    status = ("Local release candidate. Not a release: it is built from the exact commit below "
              "with a local Core checkout and is intended for local testing only.")
elif env["LCX_CORE_TAG_COMMIT"]:
    status = ("Release build of the tag below, made locally before the tags were pushed. Push the "
              "Core tag and this tag unchanged before distributing it.")
else:
    status = "Release build of the tag below."
overlay_line = ""
if env.get("LCX_OVERLAY"):
    overlay_line = "\n- Pre-commit overlay (not yet in the commit): " + env["LCX_OVERLAY"].replace(" ", ", ")

signing_status = """- Signing: **ad-hoc** (`codesign --sign -`). This is not Developer ID signing.
- Notarization: **not notarized** (no Apple notary ticket, nothing stapled).

macOS Gatekeeper treats a downloaded ad-hoc-signed app as untrusted. For local use, right-click the
app and choose Open, or build it yourself with `scripts/release-candidate.sh`."""
if env["LCX_MODE"] == "release" and env.get("LCX_SIGNING", "developer-id") != "ad-hoc":
    signing_status = ("Developer ID Application with hardened runtime and secure timestamp. "
                      "Apple accepted the app and disk image. Both tickets were stapled and "
                      "verified. The ZIP contains the stapled app; ZIP files are not stapled.")

notes = f"""# LumenCortex Desktop {env['LCX_VERSION']}

{status}

- Commit: `{env['LCX_COMMIT']}` ({('tag `' + env['LCX_TAG'] + '`') if env['LCX_TAG'] else 'untagged'})
- Architecture: {env['LCX_ARCH']}
- Core module: {core_line}
- Core runtime: {env['LCX_CORE_RUNTIME']}
- Build mode: {env['LCX_MODE']}{overlay_line}

## Changes {env['LCX_CHANGES_SCOPE']}

{changes}

## Artifacts

| File | SHA-256 |
| --- | --- |
| `{env['LCX_DMG_NAME']}` | see `SHA256SUMS` |
| `{env['LCX_ZIP_NAME']}` | see `SHA256SUMS` |

```
{checksums}
```

## Signing and notarization

{signing_status}

## Install

1. Open `{env['LCX_DMG_NAME']}` and drag **LumenCortex Desktop.app** to Applications, or run
   `scripts/install-local-macos.sh <dmg-or-app> [destination]` (default `~/Applications`).
2. The first launch creates the app's configuration under your home directory. Workspaces keep
   their state in `<workspace>/.lumencortex`.

## Upgrade

- Quit the app, then replace the bundle. `scripts/install-local-macos.sh` moves the previous app to
  `<destination>/.lumencortex-backups/<name>-<timestamp>.app` instead of overwriting it.
- Workspace data is not stored in the app bundle, so replacing the app does not touch it. Core
  migrates an older workspace database forward on first open; a database written by a newer Core is
  refused (`ErrSchemaTooNew`) rather than modified, so back up a workspace before downgrading.
"""
with open(env["LCX_NOTES_PATH"], "w", encoding="utf-8") as handle:
    handle.write(notes)
PY

(cd "$staging" && shasum -a 256 -c SHA256SUMS)
if [[ "$mode" == release ]]; then
  if [[ -n "${LCX_UPDATE_PUBLIC_KEY:-}" || -n "${LCX_UPDATE_KEY_FILE:-}" ]]; then
    [[ -n "${LCX_UPDATE_PUBLIC_KEY:-}" && -f "${LCX_UPDATE_KEY_FILE:-}" ]] || lcx_die "update signing requires both the public key and a private key file"
    CGO_ENABLED=0 go -C "$src" run -mod=readonly ./cmd/sign-update "$staging" < "$LCX_UPDATE_KEY_FILE"
  fi
  if [[ "$signing" == ad-hoc ]]; then
    (cd "$staging" && /usr/bin/python3 -I -B "$src/scripts/release-signing.py" publish-adhoc "$version" "$commit")
  else
    (cd "$staging" && /usr/bin/python3 -I -B "$src/scripts/release-signing.py" publish "$version" "$commit")
  fi
  [[ "$(git rev-parse HEAD)" == "$commit" && "$(git rev-parse "refs/tags/$tag^{commit}")" == "$commit" ]] ||
    lcx_die "source identity moved during packaging"
fi

lcx_step "Publish"
if [[ -d "$out_dir" ]]; then
  if [[ -n "$(ls -A "$out_dir" 2>/dev/null)" ]]; then
    [[ "$force" -eq 1 ]] ||
      lcx_die "refusing to overwrite non-empty $out_dir (pass --force to move it to $backup_root)"
    mkdir -p "$backup_root"
    backup="$backup_root/${out_name}-$(date -u +%Y%m%dT%H%M%SZ)"
    mv "$out_dir" "$backup"
    printf 'moved previous artifacts to %s\n' "$backup"
  else
    rmdir "$out_dir"
  fi
fi
mkdir -p "$out_root"
mv "$staging" "$out_dir"
lcx_ok "release candidate published"

printf '\n%s %s:\n' "$([[ "$mode" == release ]] && printf 'Release' || printf 'Local candidate (not a release)')" "$version"
printf '  directory: %s\n' "$out_dir"
printf '  dmg:       %s\n' "$out_dir/${base}.dmg"
printf '  zip:       %s\n' "$out_dir/${base}.zip"
printf '  checksums: %s\n' "$out_dir/SHA256SUMS"
printf '  manifest:  %s\n' "$out_dir/manifest.json"
printf '  notes:     %s\n' "$out_dir/RELEASE_NOTES.md"
printf '  log:       %s\n' "$out_dir/build.log"

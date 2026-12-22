#!/usr/bin/env bash
# Shared helpers for the Desktop release scripts. Sourced, never executed.
#
# Bash 3.2 compatible: macOS still ships /bin/bash 3.2, so no mapfile, associative arrays, or
# ${var,,}.
# shellcheck shell=bash

lcx_die() {
  printf 'FAIL: %s\n' "$*" >&2
  exit 1
}

lcx_step() {
  printf '\n== %s ==\n' "$*"
}

lcx_ok() {
  printf 'OK: %s\n' "$*"
}

# lcx_read_version <repo-root> prints wails.json info.productVersion.
lcx_read_version() {
  /usr/bin/plutil -extract info.productVersion raw -o - "$1/wails.json" 2>/dev/null || true
}

# lcx_wails_path prints the wails CLI path, or nothing.
lcx_wails_path() {
  local wails
  wails="$(command -v wails || true)"
  if [[ -z "$wails" ]]; then
    wails="$(go env GOPATH 2>/dev/null || true)/bin/wails"
    [[ -x "$wails" ]] || wails=""
  fi
  printf '%s' "$wails"
}

# lcx_semver <version> succeeds for X.Y.Z or X.Y.Z-prerelease.
lcx_semver() {
  [[ "$1" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]
}

# lcx_pseudo_version <version> succeeds for a Go pseudo-version (v0.0.0-<timestamp>-<rev>).
lcx_pseudo_version() {
  [[ "$1" =~ ^v[0-9]+\.[0-9]+\.[0-9]+-[0-9]{14}-[0-9a-f]{12}$ ]]
}

# lcx_arch_check <arch> validates the build architecture.
lcx_arch_check() {
  case "$1" in
    arm64|x86_64|universal) ;;
    *) lcx_die "unsupported architecture: $1 (expected arm64, x86_64, or universal)" ;;
  esac
}

# lcx_toolchain_report prints the toolchain used for a build or check.
lcx_toolchain_report() {
  local wails wails_version node npm
  wails="$(lcx_wails_path)"
  wails_version="missing"
  if [[ -n "$wails" ]]; then
    wails_version="$("$wails" version 2>/dev/null | sed -n '1p')"
  fi
  node="$(node --version 2>/dev/null || printf 'missing')"
  npm="$(npm --version 2>/dev/null || printf 'missing')"
  printf 'go: %s\n' "$(go version 2>/dev/null || printf 'missing')"
  printf 'node: %s\n' "$node"
  printf 'npm: %s\n' "$npm"
  printf 'wails: %s\n' "$wails_version"
  printf 'macOS: %s (%s)\n' "$(sw_vers -productVersion 2>/dev/null || printf 'unknown')" "$(uname -m)"
  printf 'xcode: %s\n' "$(xcode-select -p 2>/dev/null || printf 'missing')"
}

# lcx_core_pin prints "<version>|<replace-path>|<replace-version>" for the Core module.
lcx_core_pin() {
  go list -m -f '{{.Version}}|{{if .Replace}}{{.Replace.Path}}|{{.Replace.Version}}{{end}}' \
    github.com/edynasty/LumenCortex 2>/dev/null
}

# Match only Desktop tags: a root vX.Y.Z on the same commit is a different module.
lcx_desktop_tag() {
  git describe --tags --exact-match --match "desktop/v$1" HEAD 2>/dev/null ||
    git describe --tags --exact-match --match 'desktop/v*' HEAD 2>/dev/null || true
}

lcx_require_no_replace() {
  go mod edit -json | /usr/bin/python3 -I -B -c 'import json,sys; sys.exit(bool(json.load(sys.stdin).get("Replace")))' ||
    lcx_die "release mode forbids go.mod replace directives"
}

# lcx_core_runtime_version prints Core's runtime version constant from the checkout at $1.
lcx_core_runtime_version() {
  sed -n 's/^const GoRuntimePreviewVersion = "\(.*\)"$/\1/p' "$1/runtime/engine.go" | sed -n '1p'
}

# lcx_use_unpublished_core <core-checkout> <version>
# Resolves the pinned Core tag <version> from a local Core checkout instead of the module proxy, for
# a release built before the Core tag is pushed. The download alone runs with git's url.insteadOf
# pointing the Core URL at the checkout (as a prefix rule it would also rewrite
# .../LumenCortex-Desktop, so it never leaks into this shell); afterwards the module is in the
# module cache and GOPRIVATE keeps the proxy and checksum database out of the remaining go
# commands. The module's go.sum hash depends only on the tagged tree, so it is the same hash the
# checksum database records once that tag is pushed unchanged. Fails unless the checkout has the
# tag and the downloaded module comes from the tagged commit. Exports LCX_CORE_TAG_COMMIT.
lcx_use_unpublished_core() {
  local dir="$1" version="$2" origin
  [[ -d "$dir" ]] || lcx_die "Core checkout not found: $dir"
  dir="$(cd "$dir" && pwd -P)"
  grep -q '^module github.com/edynasty/LumenCortex$' "$dir/go.mod" 2>/dev/null ||
    lcx_die "not a LumenCortex Core module: $dir"
  LCX_CORE_TAG_COMMIT="$(git -C "$dir" rev-parse -q --verify "refs/tags/$version^{commit}" 2>/dev/null)" ||
    lcx_die "Core checkout $dir has no tag $version"
  export GOPRIVATE="github.com/edynasty/LumenCortex"
  export LCX_CORE_TAG_COMMIT
  origin="$(GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0="url.file://$dir.insteadOf" \
    GIT_CONFIG_VALUE_0="https://github.com/edynasty/LumenCortex" \
    go mod download -json "github.com/edynasty/LumenCortex@$version" |
    /usr/bin/python3 -c 'import json,sys; print((json.load(sys.stdin).get("Origin") or {}).get("Hash", ""))')" ||
    lcx_die "cannot resolve Core $version from $dir"
  [[ "$origin" == "$LCX_CORE_TAG_COMMIT" ]] ||
    lcx_die "module cache has Core $version from commit '${origin:-unknown}', but tag $version in $dir is $LCX_CORE_TAG_COMMIT"
  printf 'core: %s resolved from unpublished local tag (%s at %s)\n' "$version" "$dir" "$LCX_CORE_TAG_COMMIT"
}

# Print the whole-disk device for each attachment record of the exact canonical image.
# Empty output proves absence only when both hdiutil and the full plist validation succeed.
lcx_image_attachments() (
  set -o pipefail
  if ! hdiutil info -plist | /usr/bin/python3 -I -B -c '
import os, plistlib, re, sys

def inventory(raw, target):
    data = plistlib.loads(raw)
    if not isinstance(data, dict) or not isinstance(data.get("images"), list):
        raise ValueError("missing images inventory")
    devices = {}
    for item in data["images"]:
        if not isinstance(item, dict):
            raise ValueError("invalid image record")
        path = item.get("image-path")
        entities = item.get("system-entities")
        if (not isinstance(path, str) or not os.path.isabs(path) or "\0" in path
                or not isinstance(entities, list) or any(not isinstance(e, dict) for e in entities)):
            raise ValueError("invalid image record")
        if os.path.realpath(path) != target:
            continue
        # Partition entries are not independent attachments. The first whole disk in
        # a record is the primary image device; re-read the inventory before signing.
        whole = next((p for e in entities for p in [e.get("dev-entry")]
                      if isinstance(p, str) and re.fullmatch(r"/dev/disk[0-9]+", p)), None)
        if whole is None:
            raise ValueError("target attachment has no whole-disk device")
        devices[whole] = None
    return devices

try:
    devices = inventory(sys.stdin.buffer.read(), os.path.realpath(sys.argv[1]))
except (ValueError, TypeError, OSError, OverflowError, plistlib.InvalidFileException):
    sys.exit(1)
for device in devices:
    print(device)
' "$1"; then
    printf 'FAIL: cannot read disk image attachment inventory for %s\n' "$1" >&2
    return 1
  fi
)

lcx_detach_image() {
  local devices dev
  devices="$(lcx_image_attachments "$1")" || return 1
  [[ -n "$devices" ]] || return 0
  while IFS= read -r dev; do
    printf 'detaching stale attachment %s of %s\n' "$dev" "$1"
    if ! hdiutil detach "$dev" -quiet && ! hdiutil detach "$dev" -force -quiet; then
      printf 'FAIL: cannot detach target disk image %s (%s)\n' "$1" "$dev" >&2
      return 1
    fi
  done <<< "$devices"
}

lcx_require_image_detached() {
  local devices
  devices="$(lcx_image_attachments "$1")" || return 1
  if [[ -n "$devices" ]]; then
    printf 'FAIL: target disk image remains attached: %s\n' "$1" >&2
    return 1
  fi
}

# lcx_build_companion <app-bundle> <arm64|x86_64|universal>
# Build in the resolved Core checkout for local replacements, or use Desktop's published pin.
# Install the daemon as
# <app-bundle>/Contents/MacOS/lcx-go and signs it ad hoc on its own. universal compiles arm64 and amd64
# separately (cgo on) and joins them with lipo. The minimum macOS is MACOSX_DEPLOYMENT_TARGET (default
# 11.0, Go's own floor). The caller re-signs the outer bundle afterwards.
lcx_build_companion() {
  local bundle="$1" arch="$2" dir goarch
  local pkg="github.com/edynasty/LumenCortex/cmd/lcx-go" out="$1/Contents/MacOS/lcx-go"
  local goarchs slices="" min="${MACOSX_DEPLOYMENT_TARGET:-11.0}"
  local core_dir build_dir=.
  core_dir="$(go list -m -f '{{with .Replace}}{{if not .Version}}{{.Dir}}{{end}}{{end}}' github.com/edynasty/LumenCortex)" || return 1
  if [[ -n "$core_dir" ]]; then
    build_dir="$core_dir"
    pkg=./cmd/lcx-go
  fi
  case "$arch" in
    arm64) goarchs="arm64" ;;
    x86_64) goarchs="amd64" ;;
    universal) goarchs="arm64 amd64" ;;
    *) printf 'companion: unsupported architecture: %s\n' "$arch" >&2; return 1 ;;
  esac
  [[ -d "$bundle/Contents/MacOS" ]] || { printf 'companion: no %s/Contents/MacOS\n' "$bundle" >&2; return 1; }
  dir="$(mktemp -d "${TMPDIR:-/tmp}/lcx-companion.XXXXXX")" || return 1
  for goarch in $goarchs; do
    # The minimum macOS goes into the cgo flags too: they key Go's build cache, so no object compiled
    # for another deployment target is reused.
    if ! CGO_ENABLED=1 GOOS=darwin GOARCH="$goarch" MACOSX_DEPLOYMENT_TARGET="$min" \
        CGO_CFLAGS="${CGO_CFLAGS:--O2 -g} -mmacosx-version-min=$min" \
        CGO_LDFLAGS="${CGO_LDFLAGS:--O2 -g} -mmacosx-version-min=$min" \
        go -C "$build_dir" build -mod=readonly -trimpath -o "$dir/lcx-go-$goarch" "$pkg"; then
      printf 'companion: go build %s (GOARCH=%s) failed\n' "$pkg" "$goarch" >&2
      rm -rf "$dir"
      return 1
    fi
    slices="$slices $dir/lcx-go-$goarch"
  done
  # shellcheck disable=SC2086 # the slice paths come from mktemp and contain no spaces
  if ! /usr/bin/lipo -create -output "$dir/lcx-go" $slices; then
    printf 'companion: lipo -create failed\n' >&2
    rm -rf "$dir"
    return 1
  fi
  rm -f "$out"
  /usr/bin/install -m 0755 "$dir/lcx-go" "$out" || { rm -rf "$dir"; return 1; }
  rm -rf "$dir"
  /usr/bin/codesign --force --sign - --identifier com.wails.lumencortex-desktop.lcx-go "$out" >/dev/null || { printf 'companion: codesign %s failed\n' "$out" >&2; return 1; }
  /usr/bin/codesign --verify --strict "$out" >/dev/null 2>&1 || { printf 'companion: signature of %s does not verify\n' "$out" >&2; return 1; }
}

# lcx_stop_companion_daemon <lcx-go> <runtime-dir> <state-dir> <home>
# Stops the private daemon instance of <runtime-dir>/<state-dir>, if one was started, and waits up to
# 10 s for its process to exit. It never touches another instance.
lcx_stop_companion_daemon() {
  local bin="$1" run="$2" state="$3" home="$4" out dpid i
  [[ -x "$bin" && -e "$run/daemon.lock" ]] || return 0
  out="$(env -u LCX_DAEMON_TOKEN HOME="$home" XDG_CONFIG_HOME="$home/.config" \
    "$bin" daemon stop --confirm --runtime-dir "$run" --state-dir "$state" 2>/dev/null || true)"
  dpid="$(printf '%s' "$out" | sed -n 's/.*"pid":[[:space:]]*\([0-9][0-9]*\).*/\1/p' | sed -n '1p')"
  [[ -n "$dpid" ]] || return 0
  for ((i = 0; i < 20; i++)); do
    kill -0 "$dpid" 2>/dev/null || return 0
    sleep 0.5
  done
  printf 'launch check: daemon pid %s did not exit after daemon stop\n' "$dpid" >&2
  return 1
}

# lcx_launch_check <app-bundle> <seconds> <log-path>
# Launches the packaged app with an isolated HOME, confirms it stays alive, then stops it. It never
# installs anything and never touches the user's data directories. The app reaches Core through its
# bundled lcx-go daemon (DT-08): the launch uses a private daemon instance in a short /tmp root and
# stops it afterwards, so no lcx-go process outlives the check.
lcx_launch_check() {
  local app="$1" seconds="$2" log="$3"
  local exe home pid i droot companion status=0 message
  exe="$(/usr/bin/plutil -extract CFBundleExecutable raw -o - "$app/Contents/Info.plist" 2>/dev/null || true)"
  [[ -n "$exe" ]] || { printf 'launch check: no CFBundleExecutable in %s\n' "$app" >&2; return 1; }
  [[ -x "$app/Contents/MacOS/$exe" ]] || { printf 'launch check: not executable: %s\n' "$app/Contents/MacOS/$exe" >&2; return 1; }
  companion="$app/Contents/MacOS/lcx-go"
  home="$(mktemp -d "${TMPDIR:-/tmp}/lcx-launch-home.XXXXXX")"
  droot="$(mktemp -d /tmp/lcxl-XXXXXX)"
  mkdir -p "$home/.config"
  env -u LCX_WAVE0_DAEMON -u LCX_DAEMON_TOKEN HOME="$home" XDG_CONFIG_HOME="$home/.config" \
    LCX_DESKTOP_DAEMON_RUNTIME_DIR="$droot/r" LCX_DESKTOP_DAEMON_STATE_DIR="$droot/s" \
    LCX_DESKTOP_DAEMON_CLIENT_FILE="$droot/client.json" \
    "$app/Contents/MacOS/$exe" >"$log" 2>&1 &
  pid=$!
  for ((i = 0; i < seconds; i++)); do
    sleep 1
    if ! kill -0 "$pid" 2>/dev/null; then
      wait "$pid" 2>/dev/null || true
      message="$(printf 'launch check: process exited within %ss' "$i")"
      status=1
      break
    fi
  done
  if [[ "$status" -eq 0 ]]; then
    kill -TERM "$pid" 2>/dev/null || true
    for ((i = 0; i < 10; i++)); do
      kill -0 "$pid" 2>/dev/null || break
      sleep 1
    done
    if kill -0 "$pid" 2>/dev/null; then
      kill -KILL "$pid" 2>/dev/null || true
      message="$(printf 'launch check: alive %ss but SIGTERM did not stop it (SIGKILL used)' "$seconds")"
      status=1
    fi
    wait "$pid" 2>/dev/null || true
  fi
  if ! lcx_stop_companion_daemon "$companion" "$droot/r" "$droot/s" "$home" && [[ "$status" -eq 0 ]]; then
    message="launch check: the app's lcx-go daemon did not stop"
    status=1
  fi

  rm -rf "$home" "$droot"
  if [[ "$status" -ne 0 ]]; then
    printf '%s\n' "$message" >&2
    return 1
  fi
  printf 'alive %ss; terminated with SIGTERM' "$seconds"
}

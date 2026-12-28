#!/usr/bin/env bash
# Verify that a macOS .app bundle produced by `wails build` is complete, correctly versioned and
# launchable.
#
# Fails when Contents/MacOS is empty, CFBundleExecutable is missing or empty, the declared
# executable is absent/not executable, the binary is not Mach-O, the architecture does not match,
# the ad-hoc signature does not verify, the icon resource is missing, the Info.plist version or
# identifier disagrees with wails.json, the bundled binary's `--version` disagrees with the bundle,
# the companion daemon Contents/MacOS/lcx (DT-08) is missing, not executable, of the wrong
# architecture or not validly signed, or the bundled binary's `--self-check` (which starts that bundled
# daemon in a throwaway instance, requires a ready daemon.health and stops it) fails.
#
# Usage: scripts/verify-macos-bundle.sh ["build/local/LumenCortex Desktop.app"] [arm64|x86_64|universal] [expected-version]
set -euo pipefail

bundle="${1:-build/local/LumenCortex Desktop.app}"
expected_arch="${2:-$(uname -m)}"
expected_version="${3:-}"

# The identifier is Wails' derivation: "com.wails." + the lowercased project name with runs of
# non-alphanumerics replaced by "-" (wails v2.16 pkg/buildassets safeBundleID). wails.json's name is
# "LumenCortex Desktop"; override for a fork.
expected_bundle_id="${LCX_EXPECT_BUNDLE_ID:-com.wails.lumencortex-desktop}"

fail() {
  printf 'FAIL: %s\n' "$*" >&2
  exit 1
}

plist_value() {
  /usr/bin/plutil -extract "$1" raw -o - "$bundle/Contents/Info.plist" 2>/dev/null || true
}

[[ -d "$bundle" ]] || fail "app bundle not found: $bundle (run: wails build -platform darwin/$expected_arch)"
[[ -f "$bundle/Contents/Info.plist" ]] || fail "missing $bundle/Contents/Info.plist (incomplete bundle)"
[[ -d "$bundle/Contents/Resources" ]] || fail "missing $bundle/Contents/Resources (incomplete bundle)"

executable="$(plist_value CFBundleExecutable)"
[[ -n "$executable" ]] || fail "CFBundleExecutable is missing or empty in $bundle/Contents/Info.plist"
[[ "$executable" == LumenCortex ]] || fail "unexpected CFBundleExecutable: $executable"

binary="$bundle/Contents/MacOS/$executable"
[[ -d "$bundle/Contents/MacOS" ]] || fail "missing $bundle/Contents/MacOS (incomplete bundle)"
[[ -f "$binary" && ! -L "$binary" ]] || fail "declared executable is missing or a symlink: $binary (run wails build)"
[[ -s "$binary" ]] || fail "declared executable is empty: $binary"
[[ -x "$binary" ]] || fail "declared executable is not executable: $binary"

bundle_id="$(plist_value CFBundleIdentifier)"
[[ "$bundle_id" == "$expected_bundle_id" ]] ||
  fail "bundle identifier mismatch: Info.plist has '${bundle_id:-missing}', expected '$expected_bundle_id'"

short_version="$(plist_value CFBundleShortVersionString)"
bundle_version="$(plist_value CFBundleVersion)"
[[ -n "$short_version" ]] || fail "CFBundleShortVersionString is missing or empty"
[[ "$short_version" == "$bundle_version" ]] ||
  fail "Info.plist version mismatch: CFBundleShortVersionString='$short_version' CFBundleVersion='$bundle_version'"
if [[ -n "$expected_version" && "$short_version" != "$expected_version" ]]; then
  fail "Info.plist version '$short_version' does not match expected '$expected_version'"
fi

icon_name="$(plist_value CFBundleIconFile)"
[[ -n "$icon_name" ]] || fail "CFBundleIconFile is missing or empty"
icon_path="$bundle/Contents/Resources/${icon_name%.icns}.icns"
[[ -s "$icon_path" ]] || fail "bundle icon resource is missing or empty: $icon_path"

file_output="$(/usr/bin/file "$binary")"
case "$file_output" in
  *Mach-O*) ;;
  *) fail "not a Mach-O executable: $binary ($file_output)" ;;
esac

# require_archs <mach-o>: prints the file's architectures, failing unless they cover expected_arch.
require_archs() {
  local file="$1" found
  found="$(/usr/bin/lipo -archs "$file" 2>/dev/null || true)"
  [[ -n "$found" ]] || fail "cannot read architectures from $file"
  if [[ "$expected_arch" == "universal" ]]; then
    case " $found " in *" arm64 "*) ;; *) fail "architecture mismatch: expected universal (arm64 + x86_64), found '$found' in $file" ;; esac
    case " $found " in *" x86_64 "*) ;; *) fail "architecture mismatch: expected universal (arm64 + x86_64), found '$found' in $file" ;; esac
  else
    case " $found " in
      *" $expected_arch "*) ;;
      *) fail "architecture mismatch: expected $expected_arch, found '$found' in $file" ;;
    esac
  fi
  printf '%s' "$found"
}
archs="$(require_archs "$binary")"

# The companion daemon (DT-08): the app reaches Core only through this lcx.
companion="$bundle/Contents/MacOS/lcx"
[[ -f "$companion" && ! -L "$companion" ]] || fail "companion daemon executable is missing: $companion (build it with scripts/build-macos.sh)"
[[ -s "$companion" ]] || fail "companion daemon executable is empty: $companion"
[[ -x "$companion" ]] || fail "companion daemon executable is not executable: $companion"
case "$(/usr/bin/file "$companion")" in
  *Mach-O*) ;;
  *) fail "companion daemon is not a Mach-O executable: $companion" ;;
esac
companion_archs="$(require_archs "$companion")"
/usr/bin/codesign --verify --strict "$companion" >/dev/null 2>&1 ||
  fail "companion daemon signature does not verify: $companion"

/usr/bin/codesign --verify --deep --strict "$bundle" >/dev/null 2>&1 ||
  fail "code signature does not verify: $bundle (run wails build to re-sign)"

# The bundled binary must agree with its own Info.plist and must be able to run its bundled daemon.
# --self-check uses a throwaway daemon instance and HOME under /tmp, so verifying a bundle never
# touches user data or a user's daemon.
version_json="$("$binary" --version 2>/dev/null)" || fail "bundled binary --version failed: $binary"
version_fields="$(
  printf '%s' "$version_json" | /usr/bin/python3 -c '
import json, sys
info = json.load(sys.stdin)
print("\t".join(str(info.get(key, "")) for key in
      ("appVersion", "commit", "coreVersion", "coreRuntimeVersion", "goVersion")) + "\t" + ("probe" if info.get("probe") is True else "normal"))
' 2>/dev/null
)" || fail "bundled binary --version did not print the expected JSON: $version_json"
IFS=$'\t' read -r binary_version binary_commit core_version core_runtime go_version build_kind <<<"$version_fields"
[[ "$binary_version" == "$short_version" ]] ||
  fail "binary reports appVersion '$binary_version' but Info.plist says '$short_version'"
[[ -n "$binary_commit" ]] || fail "binary --version reports no commit"
[[ -n "$core_version" ]] || fail "binary --version reports no Core module version"
[[ -n "$core_runtime" ]] || fail "binary --version reports no Core runtime version"
[[ -n "$go_version" ]] || fail "binary --version reports no Go version"
/usr/bin/python3 -I "$(dirname "$0")/release-signing.py" companion "$bundle" "$companion_archs" "$core_runtime"
# A UI probe build drives the app from outside; it must never pass as a normal build or a release.
if [[ "$build_kind" == "probe" && "${LCX_ALLOW_PROBE_BUNDLE:-0}" != "1" ]]; then
  fail "bundle is a UI probe build (--version reports probe: true); refusing it unless LCX_ALLOW_PROBE_BUNDLE=1 is set"
fi

# Unset LCX_WAVE0_DAEMON so the check must use the lcx beside the binary, not one from the caller.
self_check_json="$(env -u LCX_WAVE0_DAEMON -u LCX_DAEMON_TOKEN "$binary" --self-check 2>/dev/null)" ||
  fail "bundled binary --self-check failed: $self_check_json"
self_check_ok="$(
  printf '%s' "$self_check_json" | /usr/bin/python3 -c '
import json, os, sys
result = json.load(sys.stdin)
daemon = result.get("daemon")
ok = (result.get("ok") is True and isinstance(daemon, dict) and daemon.get("state") == "ready"
      and daemon.get("stopped") is True and daemon.get("source") == "bundle"
      and os.path.realpath(str(daemon.get("executable", ""))) == os.path.realpath(sys.argv[1]))
print("ok" if ok else "failed")
' "$companion" 2>/dev/null
)" || fail "bundled binary --self-check did not print the expected JSON: $self_check_json"
[[ "$self_check_ok" == "ok" ]] ||
  fail "bundled binary --self-check did not start, health-check and stop the bundled daemon: $self_check_json"

printf 'OK: %s\n' "$bundle"
printf '    identifier: %s\n' "$bundle_id"
printf '    version: %s (%s)\n' "$short_version" "$binary_version"
printf '    executable: Contents/MacOS/%s\n' "$executable"
printf '    architecture: %s\n' "$archs"
printf '    companion: Contents/MacOS/lcx (%s)\n' "$companion_archs"
printf '    commit: %s\n' "$binary_commit"
printf '    core: %s (runtime %s)\n' "$core_version" "$core_runtime"
printf '    build: %s\n' "$build_kind"
printf '    self-check: ok (bundled daemon started, ready, stopped)\n'

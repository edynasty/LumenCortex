#!/usr/bin/env bash
# Build the UI probe bundle: the normal app compiled with the uiprobe tag, under its own bundle
# identifier and display name, installed to build/probe/. It never touches build/local/. The bundle is
# refused by scripts/verify-macos-bundle.sh unless LCX_ALLOW_PROBE_BUNDLE=1 is set, so a probe build
# cannot pass as a normal build or a release. Like the normal build it ships Contents/MacOS/lcx, the
# daemon the app reaches Core through (DT-08). See scripts/ui-probe/README.md.
set -euo pipefail

cd "$(dirname "$0")/.."
# shellcheck source=scripts/release-lib.sh
source scripts/release-lib.sh
export GOWORK=off

wails="$(command -v wails || true)"
[[ -n "$wails" ]] || wails="$(go env GOPATH 2>/dev/null || true)/bin/wails"
[[ -x "$wails" ]] || { echo "wails not found (install: go install github.com/wailsapp/wails/v2/cmd/wails@v2.16.0)" >&2; exit 1; }

arch="${LCX_BUILD_ARCH:-$(uname -m)}"
lcx_arch_check "$arch"
version="$(plutil -extract info.productVersion raw -o - wails.json 2>/dev/null || true)"
[[ -n "$version" ]] || { echo "wails.json has no info.productVersion" >&2; exit 2; }
commit="$(git rev-parse HEAD 2>/dev/null || printf 'unknown')"
if [[ "$commit" != unknown && -n "$(git status --porcelain --untracked-files=no 2>/dev/null)" ]]; then
  commit="$commit-dirty"
fi
built_at="$(date -u +%Y-%m-%dT%H:%M:%SZ)"

probe_id="com.wails.lumencortex-desktop.probe"
probe_name="LumenCortex Desktop Probe"
bundle="build/bin/LumenCortex Desktop.app"
binary="$bundle/Contents/MacOS/LumenCortex"
started="$(date +%s)"

if ! "$wails" build -clean -platform "darwin/$arch" -tags uiprobe \
    -ldflags "-X main.appVersion=$version -X main.appCommit=$commit -X main.appBuiltAt=$built_at" 2>&1 | tee /tmp/lcx-probe-build.log; then
  echo "probe build failed" >&2
  exit 1
fi
[[ -x "$binary" && "$(stat -f '%m' "$binary")" -ge "$started" ]] || { echo "no fresh probe binary at $binary" >&2; exit 1; }

# Give the probe its own identity, so its WebKit storage and preferences are keyed apart from the
# real app; replacing Info.plist invalidates the signature, so the bundle is re-signed.
plist="$bundle/Contents/Info.plist"
/usr/libexec/PlistBuddy -c "Set :CFBundleIdentifier $probe_id" "$plist"
/usr/libexec/PlistBuddy -c "Set :CFBundleName $probe_name" "$plist" 2>/dev/null || /usr/libexec/PlistBuddy -c "Add :CFBundleName string $probe_name" "$plist"
/usr/libexec/PlistBuddy -c "Set :CFBundleDisplayName $probe_name" "$plist" 2>/dev/null || /usr/libexec/PlistBuddy -c "Add :CFBundleDisplayName string $probe_name" "$plist"
cp build/darwin/iconfile.icns "$bundle/Contents/Resources/iconfile.icns"
lcx_build_companion "$bundle" "$arch" || { echo "could not build the bundled lcx daemon" >&2; exit 1; }
codesign --force -s - "$bundle" >/dev/null

LCX_ALLOW_PROBE_BUNDLE=1 LCX_EXPECT_BUNDLE_ID="$probe_id" scripts/verify-macos-bundle.sh "$bundle" "$arch" "$version"

mkdir -p build/probe
staging="build/probe/.staging-$$"
rm -rf "$staging"; mkdir -p "$staging"
ditto "$bundle" "$staging/$probe_name.app"
rm -rf "build/probe/$probe_name.app"
mv "$staging/$probe_name.app" "build/probe/$probe_name.app"
rmdir "$staging"
printf 'Probe build (not a release, never a normal build): build/probe/%s.app\n' "$probe_name"

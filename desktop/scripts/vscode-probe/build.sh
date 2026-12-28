#!/usr/bin/env bash
# Build the VS Code workbench probe: the probe frontend only, embedded as the app's assets, compiled
# with the existing uiprobe tag and given its own bundle identity. Production files are untouched:
# frontend/package.json, frontend/src, main.go and the production build scripts are not used here.
# Any existing frontend/dist is moved aside and restored afterwards; the probe build needs the embed
# directory to contain exactly its own index.html.
set -euo pipefail

cd "$(dirname "$0")/../.."
# shellcheck source=scripts/release-lib.sh
source scripts/release-lib.sh
export GOWORK=off

probe_dir="frontend/vscode-probe"
staging="build/vscode-probe"
dist_backup="$staging/dist.previous"
probe_id="com.wails.lumencortex-desktop.probe"
probe_name="LumenCortex Desktop Probe"
bundle="build/bin/LumenCortex Desktop.app"
binary="$bundle/Contents/MacOS/LumenCortex"

wails="$(command -v wails || true)"
[[ -n "$wails" ]] || wails="$(go env GOPATH 2>/dev/null || true)/bin/wails"
[[ -x "$wails" ]] || { echo "wails not found (install: go install github.com/wailsapp/wails/v2/cmd/wails@v2.16.0)" >&2; exit 1; }

restore_dist() {
  if [[ -d "$dist_backup" ]]; then
    rm -rf frontend/dist
    mv "$dist_backup" frontend/dist
  else
    rm -rf frontend/dist
  fi
}
mkdir -p "$staging"

# 1. Probe frontend (own manifest, lockfile and Vite config).
if [[ ! -d "$probe_dir/node_modules" ]]; then
  (cd "$probe_dir" && npm ci --no-audit --no-fund)
fi
# npm's install-script allowlist can skip esbuild's postinstall; vite then has no binary.
if [[ ! -x "$probe_dir/node_modules/esbuild/bin/esbuild" ]]; then
  node "$probe_dir/node_modules/esbuild/install.js"
fi
(cd "$probe_dir" && npm run build)

# 2. Stage the probe bundle as the embedded assets (exactly one index.html at the root).
if [[ -d frontend/dist ]]; then
  rm -rf "$dist_backup"
  mv frontend/dist "$dist_backup"
  trap restore_dist EXIT
fi
cp -R "$probe_dir/dist" frontend/dist
trap restore_dist EXIT

# 3. Compile the probe app: -s skips the production frontend build, -tags uiprobe enables the probe.
arch="${LCX_BUILD_ARCH:-$(uname -m)}"
version="$(plutil -extract info.productVersion raw -o - wails.json 2>/dev/null || true)"
[[ -n "$version" ]] || { echo "wails.json has no info.productVersion" >&2; exit 2; }
commit="$(git rev-parse HEAD 2>/dev/null || printf 'unknown')"
if [[ "$commit" != unknown && -n "$(git status --porcelain --untracked-files=no 2>/dev/null)" ]]; then
  commit="$commit-dirty"
fi
built_at="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
started="$(date +%s)"

"$wails" build -clean -s -platform "darwin/$arch" -tags uiprobe \
  -ldflags "-X main.appVersion=$version -X main.appCommit=$commit -X main.appBuiltAt=$built_at" 2>&1 | tee /tmp/lcx-vscode-probe-build.log
[[ -x "$binary" && "$(stat -f '%m' "$binary")" -ge "$started" ]] || { echo "no fresh probe binary at $binary" >&2; exit 1; }

# 4. Probe identity, signature and verification (same rules as scripts/build-probe-macos.sh).
plist="$bundle/Contents/Info.plist"
/usr/libexec/PlistBuddy -c "Set :CFBundleIdentifier $probe_id" "$plist"
/usr/libexec/PlistBuddy -c "Set :CFBundleName $probe_name" "$plist" 2>/dev/null || /usr/libexec/PlistBuddy -c "Add :CFBundleName string $probe_name" "$plist"
/usr/libexec/PlistBuddy -c "Set :CFBundleDisplayName $probe_name" "$plist" 2>/dev/null || /usr/libexec/PlistBuddy -c "Add :CFBundleDisplayName string $probe_name" "$plist"
cp build/darwin/iconfile.icns "$bundle/Contents/Resources/iconfile.icns"
lcx_build_companion "$bundle" "$arch" || lcx_die "could not build the bundled lcx daemon"
codesign --force -s - "$bundle" >/dev/null

LCX_ALLOW_PROBE_BUNDLE=1 LCX_EXPECT_BUNDLE_ID="$probe_id" scripts/verify-macos-bundle.sh "$bundle" "$arch" "$version"

mkdir -p build/probe
probe_stage="build/probe/.vscode-staging-$$"
rm -rf "$probe_stage"
mkdir -p "$probe_stage"
ditto "$bundle" "$probe_stage/$probe_name.app"
rm -rf "build/probe/$probe_name.app"
mv "$probe_stage/$probe_name.app" "build/probe/$probe_name.app"
rmdir "$probe_stage"
printf 'VS Code workbench probe build: build/probe/%s.app\n' "$probe_name"

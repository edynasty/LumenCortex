#!/usr/bin/env bash
# Build the native macOS application bundle, verify it, and install it as the local build.
#
# Output directories:
#   build/bin/     Wails' scratch directory. `wails dev` and `wails build` both write here, and
#                  `wails dev` deletes its binary on exit, so nothing here is kept or trusted.
#   build/local/   The verified local build: LumenCortex Desktop.app, replaced only after the new
#                  bundle passed scripts/verify-macos-bundle.sh. The bundle it replaces is kept in
#                  build/local/.previous/. A failed build leaves both untouched.
# Neither is a release; release artifacts come only from scripts/release-candidate.sh.
#
# The app version comes from wails.json info.productVersion (the single source of truth); it is
# written into Info.plist by Wails and compiled into the binary with -ldflags, together with the
# commit and the UTC build time. LCX_APP_VERSION and LCX_APP_COMMIT override both for an isolated
# release build that extracted an exact commit. A build of a working tree with uncommitted changes
# records its commit as <sha>-dirty.
#
# The bundle also ships Contents/MacOS/lcx, the external daemon the app reaches Core through
# (DT-08). It is built for the same architecture(s) from the Core module this tree is locked to
# (scripts/release-lib.sh lcx_build_companion) and signed ad hoc on its own before the outer bundle.
#
# Extra arguments are passed to `wails build` (for example -v 2). A caller-provided -ldflags
# replaces the version injection.
# Usage: scripts/build-macos.sh
set -euo pipefail

cd "$(dirname "$0")/.."
# shellcheck source=scripts/release-lib.sh
source scripts/release-lib.sh
export GOWORK=off

wails="$(command -v wails || true)"
if [[ -z "$wails" ]]; then
  gobin="$(go env GOPATH 2>/dev/null || true)/bin/wails"
  if [[ -x "$gobin" ]]; then
    wails="$gobin"
  else
    cat >&2 <<'EOF'
wails not found.
Install it and add the Go bin directory to PATH:
  go install github.com/wailsapp/wails/v2/cmd/wails@v2.16.0
  export PATH="$HOME/go/bin:$PATH"
EOF
    exit 1
  fi
fi

node_version="$(node -p 'process.versions.node' 2>/dev/null || true)"
node_major="${node_version%%.*}"
if [[ -z "$node_version" || ! "$node_major" =~ ^[0-9]+$ || "$node_major" -lt 22 ]]; then
  echo "Node.js 22 or newer is required for the production frontend build (found: ${node_version:-missing}). Put a supported Node version first in PATH." >&2
  exit 2
fi

arch="${LCX_BUILD_ARCH:-$(uname -m)}"
case "$arch" in
  arm64|x86_64|universal) ;;
  *) echo "unsupported macOS build architecture: $arch (expected arm64, x86_64, or universal)" >&2; exit 2 ;;
esac

version="${LCX_APP_VERSION:-$(plutil -extract info.productVersion raw -o - wails.json 2>/dev/null || true)}"
if [[ -z "$version" ]]; then
  echo "wails.json has no info.productVersion (run scripts/bump-version.sh X.Y.Z)" >&2
  exit 2
fi
if [[ -n "${LCX_APP_COMMIT:-}" ]]; then
  commit="$LCX_APP_COMMIT"
else
  commit="$(git rev-parse HEAD 2>/dev/null || printf 'unknown')"
  if [[ "$commit" != unknown && -n "$(git status --porcelain --untracked-files=no 2>/dev/null)" ]]; then
    commit="$commit-dirty"
  fi
fi
# Wails otherwise reuses nested code left by previous builds in its scratch directory.
set_clean=1
has_ldflags=0
skip_frontend=0
for arg in "$@"; do
  case "$arg" in
    -clean) set_clean=0 ;;
    -ldflags) has_ldflags=1 ;;
    -s|-skipfrontend) skip_frontend=1 ;;
  esac
done
build_args=("$@")
if [[ "$has_ldflags" -eq 0 ]]; then
  built_at="${LCX_APP_BUILT_AT:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
  key="${LCX_UPDATE_PUBLIC_KEY:-}"
  if [[ -n "$key" && ! "$key" =~ ^[A-Za-z0-9+/]{43}=$ ]]; then
    echo 'LCX_UPDATE_PUBLIC_KEY must contain a base64-encoded 32-byte Ed25519 public key' >&2
    exit 2
  fi
  build_args=(-trimpath -ldflags "-s -w -X main.appVersion=$version -X main.appCommit=$commit -X main.appBuiltAt=$built_at -X main.updatePublicKey=$key" "$@")
fi
if [[ "$set_clean" -eq 1 ]]; then
  build_args=(-clean "${build_args[@]}")
fi

# Wails builds into build/bin, the same bundle `wails dev` uses and empties on exit. Wails v2.16 can
# print an internal frontend failure while returning exit code 0; require explicit success markers
# so an old bundle can never make a failed build appear successful.
bundle="build/bin/LumenCortex Desktop.app"
binary="$bundle/Contents/MacOS/LumenCortex"
build_started="$(date +%s)"
build_log="$(mktemp "${TMPDIR:-/tmp}/lcx-wails-build.XXXXXX")"
clean_log="$build_log.clean"
trap 'rm -f "$build_log" "$clean_log"' EXIT
if [[ "$skip_frontend" -eq 1 && ! -s frontend/dist/index.html ]]; then
  echo "Skipping the frontend requires a prebuilt frontend/dist/index.html" >&2
  exit 1
fi
if ! "$wails" build -platform "darwin/$arch" "${build_args[@]}" 2>&1 | tee "$build_log"; then
  echo "Wails build command failed; see output above." >&2
  exit 1
fi
sed -E $'s/\x1B\\[[0-9;]*[[:alpha:]]//g' "$build_log" > "$clean_log"
phase_done() {
  awk -v phase="$1:" '
    index($0, phase) {
      rest = substr($0, index($0, phase) + length(phase))
      if (rest ~ /^[[:space:]]*Done\.[[:space:]]*$/) { ok = 1; exit }
      in_phase = 1
      next
    }
    in_phase && /^[[:space:]]*Done\.[[:space:]]*$/ { ok = 1; exit }
    in_phase && /^[[:space:]]*• / { in_phase = 0 }
    END { exit !ok }
  ' "$clean_log"
}
if [[ "$skip_frontend" -eq 0 ]] && ! phase_done 'Compiling frontend'; then
  echo "Wails did not confirm frontend compilation; refusing to validate a possibly stale app bundle." >&2
  exit 1
fi
for phase in 'Compiling application' 'Packaging application' 'Self-signing application'; do
  if ! phase_done "$phase"; then
    echo "Wails did not confirm '${phase}' succeeded; refusing to validate a possibly stale app bundle." >&2
    exit 1
  fi
done
[[ -x "$binary" ]] || { echo "Wails did not produce an executable: $binary" >&2; exit 1; }
binary_mtime="$(stat -f '%m' "$binary")"
if [[ "$binary_mtime" -lt "$build_started" ]]; then
  echo "Wails left an older executable in place; refusing to validate a stale app bundle." >&2
  exit 1
fi

# `wails build` writes Contents/Resources/iconfile.icns itself by nearest-neighbour
# resampling of the single 1024 px build/appicon.png (wails v2.16 pkg/commands/build/
# packager.go, icns.Encode). Install the curated per-size set instead — generated by
# scripts/generate-app-icon.mjs with a dedicated high-contrast small master so the mark
# stays legible at 16-32 px — and re-sign: replacing bundle resources invalidates the
# ad-hoc signature.
icns="build/darwin/iconfile.icns"
[[ -f "$icns" ]] || { echo "missing $icns (run: node scripts/generate-app-icon.mjs)" >&2; exit 1; }
cp "$icns" "$bundle/Contents/Resources/iconfile.icns"
# The companion daemon is nested code: it is signed on its own first, then the outer bundle seals it.
lcx_build_companion "$bundle" "$arch" || { echo "could not build the bundled lcx daemon" >&2; exit 1; }
codesign --force --sign - "$bundle" >/dev/null

scripts/verify-macos-bundle.sh "$bundle" "$arch" "$version"

# Install the verified bundle as the local build. The staging copy and the swap stay inside
# build/local, so each mv is a rename on one volume.
local_dir="build/local"
local_app="$local_dir/LumenCortex Desktop.app"
staging="$local_dir/.staging-$$"
rm -rf "$staging"
mkdir -p "$staging"
ditto "$bundle" "$staging/LumenCortex Desktop.app"
if [[ -d "$local_app" ]]; then
  rm -rf "$local_dir/.previous"
  mkdir -p "$local_dir/.previous"
  mv "$local_app" "$local_dir/.previous/"
fi
mv "$staging/LumenCortex Desktop.app" "$local_app"
rmdir "$staging"
printf 'Local build (not a release): %s\n    version %s, commit %s\n' "$local_app" "$version" "$commit"

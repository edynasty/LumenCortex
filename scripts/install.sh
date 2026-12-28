#!/bin/sh
# Install the standalone lcx CLI from public GitHub release assets.
set -eu
export LC_ALL=C
umask 077
unset TAR_OPTIONS GZIP CDPATH

die() { printf 'lcx install: %s\n' "$*" >&2; exit 1; }
no_release() { die 'no public lcx release published yet'; }
stable='^v(0|[1-9][0-9]*)[.](0|[1-9][0-9]*)[.](0|[1-9][0-9]*)$'

# Check each hop, including the authority of signed CDN URLs. Never print a URL.
check_url() {
    case $1 in *[[:space:]]*|*'#'*|*'\'*) die 'invalid release URL' ;; esac
    authority=${1#*://}; authority=${authority%%[/?]*}
    case $authority in ''|*@*) die 'invalid release host' ;; esac
    case $1 in
        https://*) return ;;
        http://*)
            if printf '%s\n' "$authority" | grep -Eq '^(localhost|127\.0\.0\.1|\[::1\])(:[0-9]+)?$'; then return; fi ;;
    esac
    die 'release URL requires HTTPS except on loopback'
}

# ulimit also covers chunked responses on curl versions predating 8.4.
fetch() {
    url=$1; file=$2; limit=$3; hops=0
    while :; do
        check_url "$url"
        reply=$(ulimit -f "$((limit / 512))" && curl -q -sg --connect-timeout 10 --max-time 120 \
            --max-filesize "$limit" -D "$tmp/headers" -o "$file" -w '%{http_code} %{redirect_url}' "$url") ||
            die 'release request failed or exceeded size limit'
        [ "$(wc -c < "$file")" -le "$limit" ] || die 'release response too large'
        status=${reply%% *}; location=${reply#* }
        case $status in
            200) [ "$file" != "$tmp/latest" ] || die 'expected a release redirect'; return ;;
            302|303|307|308|301)
                if [ "$file" = "$tmp/latest" ]; then
                    [ "$status" != 301 ] || die 'unexpected latest release redirect'
                    return
                fi
                hops=$((hops + 1)); [ "$hops" -le 5 ] || die 'too many redirects'
                case $location in
                    https://*) ;;
                    http://"$authority"/*) case $url in http://*) ;; *) die 'unsafe release redirect' ;; esac ;;
                    *) die 'unsafe release redirect' ;;
                esac
                url=$location ;;
            403|429)
                if [ "$status" = 429 ] || grep -Eiq '^(x-ratelimit-remaining:[[:space:]]*0|retry-after:)' "$tmp/headers"; then
                    die "HTTP $status: rate-limited by upstream proxy/host"
                fi
                die "HTTP $status fetching release" ;;
            *) die "HTTP $status fetching release" ;;
        esac
    done
}

# Decode printable ASCII before matching a stable tag or Desktop prefix.
tag_decoder='
    function decode(s,    pos, code, out) {
        while ((pos = index(s, "%"))) {
            code = tolower(substr(s, pos + 1, 2))
            if (code !~ /^[0-9a-f][0-9a-f]$/) return ""
            code = (index(hex, substr(code, 1, 1))-1)*16 + index(hex, substr(code, 2))-1
            if (code < 33 || code > 126) return ""
            out = out substr(s, 1, pos-1) sprintf("%c", code)
            s = substr(s, pos + 3)
        }
        return out s
    }
    BEGIN { hex = "0123456789abcdef" }
'

# GitHub Atom entries link to the release tag; titles and content are free text.
feed_tag() {
    awk -v stable="$stable" "$tag_decoder"'
        BEGIN { RS = "<" }
        /^entry([[:space:]>])/ { entry = 1; tag = ""; skip = 0 }
        entry && /^(link[[:space:]])/ && match($0, /[[:space:]]href[[:space:]]*=[[:space:]]*["\047][^"\047]+["\047]/) {
            href = substr($0, RSTART, RLENGTH-1)
            if (sub(/^.*\/releases\/tag\//, "", href) && (href = decode(href)) ~ stable) tag = href
        }
        entry && tolower($0) ~ /^([a-z]+:)?(draft|prerelease)>[[:space:]]*(true|yes|1)/ { skip = 1 }
        /^\/entry>/ { if (entry && !skip && tag != "") { print tag; exit }; entry = 0 }
    ' "$tmp/feed"
}

discover() {
    fetch "$base/releases/latest" "$tmp/latest" 1048576
    location=${location%%\?*}
    case ${location%/} in
        "$base/releases") no_release ;;
        "$base/releases/tag/"*) tag=$(printf '%s\n' "${location#"$base/releases/tag/"}" | awk "$tag_decoder"'{ print decode($0) }') ;;
        *) die 'unexpected latest release redirect' ;;
    esac
    case $tag in
        desktop/*)
            fetch "$base/releases.atom" "$tmp/feed" 1048576
            tag=$(feed_tag); [ -n "$tag" ] || no_release ;;
    esac
}

stage() {
    name=lcx_${version}_${os}_${arch}.tar.gz
    assets=$base/releases/download/$tag
    fetch "$assets/SHA256SUMS" "$tmp/sums" 1048576
    expected=$(awk -v name="$name" '
        NF == 2 && ($2 == name || $2 == "*" name) { count++; digest = $1 }
        END {
            if (count != 1 || length(digest) != 64 || digest ~ /[^[:xdigit:]]/) exit 1
            print tolower(digest)
        }
    ' "$tmp/sums") || die 'missing, invalid or duplicate SHA256SUMS entry'
    fetch "$assets/$name" "$tmp/archive" 134217728
    if command -v sha256sum >/dev/null 2>&1; then
        actual=$(sha256sum < "$tmp/archive")
    else
        actual=$(shasum -a 256 < "$tmp/archive")
    fi
    [ "${actual%% *}" = "$expected" ] || die 'SHA-256 mismatch'

    # Allow 1 MiB for tar metadata and padding. Never extract member paths or modes.
    (ulimit -f 526336 && gzip -dc < "$tmp/archive" > "$tmp/tar") 2>/dev/null || die 'invalid or oversized archive'
    (ulimit -f 8 && tar -tf "$tmp/tar" > "$tmp/list" && tar -tvf "$tmp/tar" > "$tmp/types") 2>/dev/null &&
        awk 'END { exit !(NR == 1 && $0 == "lcx") }' "$tmp/list" &&
        grep -q '^-' "$tmp/types" || die 'expected only one regular lcx archive member'
    (ulimit -f 524288 && tar -xOf "$tmp/tar" lcx > "$tmp/lcx") 2>/dev/null || die 'cannot extract lcx'
    [ -s "$tmp/lcx" ] && [ "$(wc -c < "$tmp/lcx")" -le 268435456 ] || die 'invalid lcx size'
    chmod 755 "$tmp/lcx"
    # macOS does not ship timeout(1). Reap both the probe and its watchdog.
    (ulimit -f 8 && exec "$tmp/lcx" --version) </dev/null > "$tmp/version" 2>/dev/null &
    probe=$!
    (
        sleep 10 & timer=$!
        trap 'kill "$timer" 2>/dev/null || :; wait "$timer" || :; exit 0' TERM
        wait "$timer"
        : > "$tmp/timeout"
        kill -KILL "$probe"
    ) </dev/null >/dev/null 2>&1 &
    watchdog=$!
    result=0
    wait "$probe" 2>/dev/null || result=$?
    kill "$watchdog" 2>/dev/null || :
    wait "$watchdog" 2>/dev/null || :
    [ ! -e "$tmp/timeout" ] || die 'staged lcx --version timed out'
    [ "$result" = 0 ] && awk -v want="$version" 'END { exit !(NR == 1 && $1 == "lcx" && $2 == want) }' "$tmp/version" ||
        die 'staged lcx --version failed or reported the wrong version'
}

check_dir() {
    case $1/ in *.[aA][pP][pP]/[cC][oO][nN][tT][eE][nN][tT][sS]/*) die 'refusing to install inside a Desktop .app/Contents bundle' ;; esac
}

main() {
    tag=${LCX_VERSION:-}
    if [ "$#" -gt 0 ]; then
        [ "$#" -eq 2 ] && [ "$1" = --version ] && [ -n "$2" ] || die 'usage: install.sh [--version vX.Y.Z]'
        tag=$2
    fi
    case $(uname -s) in Darwin) os=darwin ;; Linux) os=linux ;; *) die 'unsupported OS' ;; esac
    case $(uname -m) in arm64|aarch64) arch=arm64 ;; x86_64|amd64) arch=amd64 ;; *) die 'unsupported architecture' ;; esac
    base=${LCX_RELEASE_URL:-https://github.com/edynasty/LumenCortex}; base=${base%/}
    case $base in *'?'*) die 'invalid release base URL' ;; esac
    check_url "$base"
    dir=${LCX_INSTALL_DIR:-$HOME/.local/bin}
    case $dir in /*) ;; *) dir=$PWD/$dir ;; esac
    check_dir "$dir"
    mkdir -p "$dir"
    dir=$(cd -P "$dir" && pwd -P)
    check_dir "$dir"
    tmp=$(mktemp -d "$dir/.lcx-install.XXXXXXXX")
    trap 'rm -rf "$tmp"' EXIT
    trap 'exit 1' HUP INT TERM
    if [ -z "$tag" ]; then discover; fi
    case $tag in *[!v0-9.]*) die 'expected a stable release vX.Y.Z' ;; esac
    printf '%s\n' "$tag" | grep -Eq "$stable" || die 'expected a stable release vX.Y.Z'
    version=${tag#v}
    stage
    if [ -L "$dir/lcx" ] || { [ -e "$dir/lcx" ] && [ ! -f "$dir/lcx" ]; }; then
        die 'refusing to replace a symlink or non-regular file'
    fi
    mv -f "$tmp/lcx" "$dir/lcx"
    printf 'Installed lcx %s at %s/lcx\n' "$version" "$dir"
}

main "$@"

#!/bin/bash
# Local ONLY. Offline non-root Linux guest with a physically checked-out Git snapshot. NOT GitHub Actions.
set -euo pipefail
test "$#" -eq 3 || { echo 'usage: replay_guest.sh ABS_SOURCE_CHECKOUT ABS_HARNESS ABS_NEW_OUTPUT'; exit 2; }
src="$1"; harness="$2"; out="$3"; C='3ff6cc881249d32097a5b91af4a3216881539df5'; T='281975a82689d56e4f30358c18847358b51bb946'; image='sha256:e0cffc405270b9114fac7706d07c373727d1b42b0e47c525b9cd1ab1097779ff'
test "$(git -C "$src" rev-parse HEAD)" = "$C"; test "$(git -C "$src" rev-parse HEAD^{tree})" = "$T"; test -z "$(git -C "$src" status --porcelain --ignored=matching --untracked-files=all)"; test -d "$harness";test -d "$out";test -z "$(ls -A "$out")"
test "$(docker image inspect "$image" -f '{{.Id}}')" = "$image"; d="$(mktemp -d "${TMPDIR:-/tmp}/lc-f4-ci-snapshot-XXXXXX")";touch "$d/.owned_ci_fixture";chmod 0755 "$d"
trap 'if [[ -f "$d/.owned_ci_fixture" ]];then chmod -R u+w "$d"; rm -rf "$d"; fi' EXIT
printf 'identity before snapshot: %s %s; Linux guest image=%s, no external network, no credentials or privileged devices\n' "$C" "$T" "$image"
git init -q --bare "$d/pub"; git -C "$d/pub" fetch -q --depth=1 --no-tags --no-recurse-submodules "file://$src" "$C:refs/heads/owned-exact";test "$(git -C "$d/pub" rev-parse refs/heads/owned-exact^{tree})" = "$T"
# Copy only the public locked module zip/mod/info triples. No whole user cache, SSH, Git or environment credentials.
python3 -IB - "$(go env GOMODCACHE)" "$d/proxy" "$src/go.sum" <<'PY'
from pathlib import Path
import sys,shutil,json
cache=Path(sys.argv[1])/'cache'/'download';target=Path(sys.argv[2]); names=sorted({(l.split()[0],l.split()[1].removesuffix('/go.mod')) for l in Path(sys.argv[3]).read_text().splitlines()})
for module,version in names:
 assert not any('..' in x or x.startswith('/') for x in (module,version))
 base=Path(module)/'@v';(target/base).mkdir(parents=True,exist_ok=True)
 for ext in ('.info','.mod','.zip'):
  f=cache/base/(version+ext);assert f.is_file() and not f.is_symlink(),str(f);shutil.copyfile(f,target/base/f.name)
print('precisely',len(names),'locked module versions from local cache')
PY
cp "$harness/run_scoped.py" "$harness/ALLOWLIST.json" "$d/"; chmod -R a+rX "$d"; umask 022
# UID:GID match the pre-created empty host output; all Git working trees and caches in the guest are owned by that non-root UID.
uidnum="$(id -u)";gidnum="$(id -g)"; test "$uidnum" -ne 0
docker run --rm --pull=never --platform linux/amd64 --network none --read-only --cap-drop ALL --security-opt no-new-privileges --user "$uidnum:$gidnum" --cpus 4 --memory 4g --pids-limit 640 --tmpfs /tmp:rw,nosuid,nodev,exec,mode=1777,size=2850m --mount "type=bind,source=$d,target=/fixture,readonly" --mount "type=bind,source=$out,target=/receipts" -e HOME=/tmp/owned -e XDG_CACHE_HOME=/tmp/owned/cache -e GOCACHE=/tmp/owned/gocache -e GOMODCACHE=/tmp/owned/gomod -e GOPATH=/tmp/owned/gopath -e GOWORK=off -e GOTOOLCHAIN=local -e GOENV=off -e CGO_ENABLED=1 -e GOPROXY=file:///fixture/proxy -e GOSUMDB=off --entrypoint /bin/bash "$image" -c '
set -euo pipefail; mkdir -p "$HOME" /tmp/src; git -C /tmp/src init -q;git -C /tmp/src fetch -q --depth=1 --no-tags --no-recurse-submodules file:///fixture/pub refs/heads/owned-exact;git -C /tmp/src checkout -q --detach FETCH_HEAD
cd /tmp/src
test "$(git rev-parse HEAD)" = 3ff6cc881249d32097a5b91af4a3216881539df5 && test "$(git rev-parse HEAD^{tree})" = 281975a82689d56e4f30358c18847358b51bb946; test -z "$(git status --porcelain)"
go version; git --version; go mod download; go mod verify; test -z "$(git status --porcelain)"
mkdir -p /receipts/normal /receipts/race
set +e
python3 -IB /fixture/run_scoped.py --mode normal --checkout /tmp/src --output /receipts/normal
n=$?
python3 -IB /fixture/run_scoped.py --mode race --checkout /tmp/src --output /receipts/race
r=$?
echo "GUEST_NORMAL_EXIT=$n GUEST_RACE_EXIT=$r"; test "$n" -eq 0 && test "$r" -eq 0
'

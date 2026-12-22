"""Trusted offline environment inputs; never task solutions or official tests."""
import hashlib
import json
from pathlib import Path
import shlex
from dependencies import _run, DependencyInstallError, _artifact, _load_manifest


async def install_agent_assets(environment, dependency_root, assets_root, task_id):
    root = Path(dependency_root)
    _, routes, _ = _load_manifest(root/'dependency-artifacts')
    record = {'task_id': task_id, 'network': 'denied', 'steps': [], 'uploads': []}
    # uv is a generic task tool, not a model-produced deliverable.
    for name in ('uv', 'uvx'):
        artifact = _artifact(name, routes['/artifacts/'+name], root/'dependency-artifacts')
        if hashlib.sha256(artifact.source.read_bytes()).hexdigest() != artifact.sha256:
            raise DependencyInstallError('Agent uv digest mismatch')
        target = '/tmp/lc-agent-'+name
        await environment.upload_file(artifact.source, target)
        await _run(environment, record, 'install-agent-'+name,
            'set -eu; echo '+shlex.quote(artifact.sha256+'  '+target)+' | sha256sum -c -; '
            +'install -m755 '+target+' /usr/local/bin/'+name)
    await _run(environment, record, 'agent-uv-version', 'uv --version; uvx --version')
    rows = json.loads((Path(assets_root)/'agent-apt-prefetch/result.json').read_text())
    row = next((r for r in rows if r['task']==task_id), None)
    if row is None:
        return record
    if row['status']!='PREFETCHED' or not row['files']:
        raise DependencyInstallError('Agent tool closure missing')
    # Tools only: daemons are installed stopped; configuring/starting them is the Agent's task.
    await _install_local_apt(environment, record, '/opt/lc-agent-apt', Path(assets_root)/'agent-apt-prefetch', row, 'agent')
    await _run(environment, record, 'agent-tool-availability', AGENT_TOOL_CHECKS[task_id])
    return record


AGENT_TOOL_CHECKS = {
    'sqlite-with-gcov': 'set -eu; command -v gcc make ld ar gcov jimsh tclsh; dpkg-query -W gcc make binutils libc6-dev tcl jimsh',
    'configure-git-webserver': 'set -eu; command -v git ssh sshd nginx; dpkg-query -W git nginx openssh-server openssh-client; '
        + 'for p in /proc/[0-9]*; do tr "\\0" " " < "$p/cmdline" 2>/dev/null; echo; done | grep -Eq "^(sshd|nginx)|/(sshd|nginx)( |$)" && { echo daemon already running >&2; exit 1; }; true',
}
AGENT_TOOL_CHECKS['pytorch-model-cli'] = ('set -eu; command -v gcc g++ cc c++ make ld ar; dpkg-query -W build-essential gcc g++ make binutils libc6-dev; '
    + 'cd "$(mktemp -d)"; printf "int main(void){return 0;}" > t.c; gcc t.c -o t && ./t; printf "int main(){return 0;}" > t.cpp; g++ t.cpp -o tp && ./tp')
VERIFIER_TOOL_CHECKS = {'configure-git-webserver': 'set -eu; command -v expect tclsh8.6; dpkg-query -W expect'}
# verify.sh's own `apt-get update` then reads only the local hash-pinned repository: no
# public mirror is contacted. Official sources are renamed, never edited or deleted.
# Writes never follow a link (DIG Design v2 §7.2): staged in the LC root, then `rm -f` + `mv -T`.
VERIFIER_SOURCES_LIST = '/etc/apt/sources.list.d/00-lc-verifier-local.list'
VERIFIER_SOURCES_TEXT = 'deb [trusted=yes] file:/opt/lc-verifier-apt ./\n'
VERIFIER_LOCAL_SOURCES = ('set -eu; mkdir -p /etc/apt/sources.list.d; test ! -L /etc/apt/sources.list.d; '
    + 'printf "deb [trusted=yes] file:/opt/lc-verifier-apt ./\\n" > /opt/lc-verifier-apt/sources.stage; '
    + 'if [ -f /etc/apt/sources.list ]; then mv -T /etc/apt/sources.list /etc/apt/sources.list.lc-tb2-disabled; fi; '
    + 'for f in /etc/apt/sources.list.d/*; do case "$f" in */00-lc-verifier-local.list|*.lc-tb2-disabled) continue;; esac; '
    + '{ [ -e "$f" ] || [ -L "$f" ]; } && mv -T "$f" "$f.lc-tb2-disabled"; done; '
    + 'chmod 0644 /opt/lc-verifier-apt/sources.stage; rm -f ' + VERIFIER_SOURCES_LIST + '; '
    + 'mv -T /opt/lc-verifier-apt/sources.stage ' + VERIFIER_SOURCES_LIST + '; apt-get update; apt-get install -y expect')


def verifier_data_expected(task_id):
    """Planned writes of ``install_verifier_data`` outside the LC roots (DIG V1, Design v2 §7.5 item 2)."""
    if task_id != 'configure-git-webserver':
        return {}
    return {VERIFIER_SOURCES_LIST: ['file', hashlib.sha256(VERIFIER_SOURCES_TEXT.encode()).hexdigest()]}


async def _install_local_apt(environment, record, apt, prefetch_root, row, role):
    """Authenticated-at-prefetch .debs, re-hashed here, installed from a file: repo only."""
    await _run(environment, record, 'prepare-'+role+'-local-repository', 'mkdir -p '+apt+'/pool')
    for item in row['files']:
        source = Path(prefetch_root)/item['file']
        if hashlib.sha256(source.read_bytes()).hexdigest()!=item['sha256']:
            raise DependencyInstallError(role+' deb digest mismatch')
        target = apt+'/pool/'+source.name
        await environment.upload_file(source, target)
        await _run(environment, record, 'verify-'+role+'-deb', 'echo '+shlex.quote(item['sha256']+'  '+target)+' | sha256sum -c -')
        record['uploads'].append(item)
    await _run(environment, record, 'index-'+role+'-local-repository',
        'set -eu; cd '+apt+'; : > Packages; for f in pool/*.deb; do dpkg-deb -f "$f" >> Packages; '
        +'printf "Filename: %s\\nSize: %s\\nSHA256: %s\\n\\n" "$f" "$(stat -c%s "$f")" "$(sha256sum "$f" | cut -d\' \' -f1)" >> Packages; done; '
        +'chmod -R a+rX '+apt+'; printf "deb [trusted=yes] file:'+apt+' ./\\n" > '+apt+'/sources.list; mkdir -p '+apt+'/empty')
    options = '-o Dir::Etc::sourcelist='+apt+'/sources.list -o Dir::Etc::sourceparts='+apt+'/empty'
    packages = ' '.join(shlex.quote(p) for p in row['requested'])
    # policy-rc.d keeps maintainer scripts from starting any daemon during install.
    await _run(environment, record, 'install-'+role+'-offline-packages',
        'set -eu; had=0; [ -e /usr/sbin/policy-rc.d ] && had=1; '
        +'[ $had = 1 ] || { printf "#!/bin/sh\\nexit 101\\n" > /usr/sbin/policy-rc.d; chmod 755 /usr/sbin/policy-rc.d; }; '
        +'DEBIAN_FRONTEND=noninteractive apt-get '+options+' update; '
        +'DEBIAN_FRONTEND=noninteractive apt-get '+options+' install -y '+packages+'; apt-get check; [ $had = 1 ] || rm -f /usr/sbin/policy-rc.d', timeout=900)


async def install_verifier_data(environment, assets_root, task_id):
    if task_id == 'configure-git-webserver':
        # verify.sh's own `apt-get install -y expect` then finds it installed offline.
        rows = json.loads((Path(assets_root)/'verifier-apt-prefetch/result.json').read_text())
        row = next(r for r in rows if r['task']==task_id)
        if row['status']!='PREFETCHED' or not row['files']:
            raise DependencyInstallError('Verifier expect closure missing')
        record = {'network': 'denied', 'steps': [], 'uploads': []}
        await _install_local_apt(environment, record, '/opt/lc-verifier-apt', Path(assets_root)/'verifier-apt-prefetch', row, 'verifier')
        await _run(environment, record, 'verifier-tool-availability', VERIFIER_TOOL_CHECKS[task_id])
        await _run(environment, record, 'verifier-apt-local-sources-only', VERIFIER_LOCAL_SOURCES, timeout=300)
        return record
    if task_id != 'pytorch-model-cli':
        return None
    root = Path(assets_root)
    manifest = json.loads((root/'MNIST_SOURCE.json').read_text())
    record = {'source': manifest['source'], 'network': 'denied', 'steps': [], 'files': manifest['files']}
    target_root = '/app/data/MNIST/raw'
    await _run(environment, record, 'prepare-mnist-cache', 'mkdir -p '+target_root)
    for row in manifest['files']:
        source = Path(manifest['reuse_from'])/row['file']
        if hashlib.sha256(source.read_bytes()).hexdigest()!=row['sha256']:
            raise DependencyInstallError('MNIST source digest mismatch')
        target = target_root+'/'+row['file']
        # Dataset cache only; no cli_tool, weights.json or prediction.txt is provided.
        await environment.upload_file(source, target)
        await _run(environment, record, 'verify-and-extract-mnist',
            'set -eu; echo '+shlex.quote(row['sha256']+'  '+target)+' | sha256sum -c -; '
            +'echo '+shlex.quote(row['md5']+'  '+target)+' | md5sum -c -; '
            +'gzip -dfk '+shlex.quote(target)+'; echo '+shlex.quote(row['rawSha256']+'  '+target[:-3])+' | sha256sum -c -')
    return record

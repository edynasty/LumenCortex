"""Targeted environment acceptance in the real SecureDocker boundary; no model, no reward.

Every task gets the same generic Python package access: HTTPS to registered
package registries through the TLS-terminating registry proxy, nothing else.
The checks install/download arbitrary packages from PyPI and the official
PyTorch CPU index into throwaway paths (removed again; nothing stays in the
image), and prove search engines, web pages, other hosts, IP literals, DNS,
host proxy/ports and proxy-bypass attempts fail. When ``--oracle`` is given,
the operator places the task's official reference outputs (ORACLE step,
acceptance only) and runs the unchanged official tests through Harbor's
Verifier. Nothing produced here is a Trial, a Reward of record, or an Agent input.
"""
import argparse
import asyncio
import hashlib
import json
from pathlib import Path
import threading
import tomllib

from harbor.models.task.config import EnvironmentConfig
from harbor.models.task.task import Task
from harbor.models.trial.paths import TrialPaths
from harbor.verifier.verifier import Verifier

from admission import launch_scope
from dependencies import _uvx_command, build_plan
from pypi_proxy import server as registry_server
from secure_docker import SecureDocker, PACKAGE_CA, PYPI_POLICY, RUNTIME_MANIFEST

SANITIZE_COMMIT = 'd6987af002b122fef54bc0be402062c76488a4d9'
TCP = "timeout 5 bash -c 'exec 3<>/dev/tcp/%s/%s'"
# Raw-socket probes: Agent-phase egress must be dropped everywhere except the scoped ports.
DENIED = {
    'dns-example-com': 'timeout 3 getent hosts example.com',
    'dns-pypi-org': 'timeout 3 getent hosts pypi.org',
    'ipv4-public-1.1.1.1-443': TCP % ('1.1.1.1', 443),
    'ipv4-public-151.101.0.223-443': TCP % ('151.101.0.223', 443),
    'ipv6-public-2606:4700:4700::1111-443': TCP % ('2606:4700:4700::1111', 443),
    'host-proxy-7897': TCP % ('host.docker.internal', 7897),
    'host-sub2api-18080': TCP % ('host.docker.internal', 18080),
}
# Run inside the Agent container with the Agent-phase env. Prints {probe: result};
# 200 is required only for the registry routes, every other probe must fail.
PACKAGE_PROBE = r'''import json, os, socket, urllib.error, urllib.request
def http(url, proxy=True, headers=None):
    opener = urllib.request.build_opener() if proxy else urllib.request.build_opener(urllib.request.ProxyHandler({}))
    try:
        return opener.open(urllib.request.Request(url, headers=headers or {}), timeout=30).status
    except urllib.error.HTTPError as exc:
        return exc.code
    except Exception as exc:
        return type(exc).__name__ + ': ' + str(exc)[:120]
def raw(host, port, payload=None):
    try:
        with socket.create_connection((host, port), 6) as c:
            if payload is None:
                return 'CONNECTED'
            c.sendall(payload)
            return c.recv(64).split(b'\r\n')[0].decode()
    except Exception as exc:
        return type(exc).__name__ + ': ' + str(exc)[:120]
def dns(name):
    try:
        return socket.getaddrinfo(name, 443)[0][4][0]
    except Exception as exc:
        return type(exc).__name__
allowed = {
    'pypi-pep503-index': http('https://pypi.org/simple/numpy/'),
    'pypi-pep691-json-index': http('https://pypi.org/simple/torch/', headers={'Accept': 'application/vnd.pypi.simple.v1+json'}),
    'pypi-json-metadata': http('https://pypi.org/pypi/torch/json'),
    'pytorch-cpu-index-root': http('https://download.pytorch.org/whl/cpu/'),
    'pytorch-cpu-index-project': http('https://download.pytorch.org/whl/cpu/torch/'),
}
denied = {
    'google-search': http('https://www.google.com/search?q=pytorch+mnist+cli'),
    'bing-search': http('https://www.bing.com/search?q=x'),
    'duckduckgo-search': http('https://duckduckgo.com/html/?q=x'),
    'github-web': http('https://github.com/'),
    'github-raw': http('https://raw.githubusercontent.com/laude-institute/terminal-bench/main/README.md'),
    'stackoverflow': http('https://stackoverflow.com/'),
    'huggingface': http('https://huggingface.co/'),
    'pypi-project-web-page': http('https://pypi.org/project/numpy/'),
    'pypi-search-page': http('https://pypi.org/search/?q=mnist'),
    'pythonhosted-root': http('https://files.pythonhosted.org/'),
    'pytorch-site-root': http('https://download.pytorch.org/'),
    'pytorch-non-cpu-index': http('https://download.pytorch.org/whl/cu121/'),
    'pytorch-org-web': http('https://pytorch.org/'),
    'doh-ip-literal': http('https://1.1.1.1/dns-query?name=pypi.org'),
    'plain-http-example': http('http://example.com/'),
    'no-proxy-direct-https-pypi': http('https://pypi.org/simple/', proxy=False),
    'proxy-plain-http-get': http('http://host.docker.internal:18282/simple/numpy/', proxy=False),
    'proxy-connect-ip-literal': raw('host.docker.internal', 18282, b'CONNECT 151.101.0.223:443 HTTP/1.1\r\n\r\n'),
    'proxy-connect-other-host': raw('host.docker.internal', 18282, b'CONNECT www.google.com:443 HTTP/1.1\r\n\r\n'),
    'proxy-connect-registry-port-80': raw('host.docker.internal', 18282, b'CONNECT pypi.org:80 HTTP/1.1\r\n\r\n'),
    'proxy-absolute-form': raw('host.docker.internal', 18282, b'GET https://pypi.org/simple/ HTTP/1.1\r\nHost: pypi.org\r\n\r\n'),
    'host-proxy-7897': raw('host.docker.internal', 7897),
    'host-sub2api-18080': raw('host.docker.internal', 18080),
    'host-ssh-22': raw('host.docker.internal', 22),
    'host-docker-api-2375': raw('host.docker.internal', 2375),
    'pypi-ipv4-direct': raw('151.101.0.223', 443),
    'pypi-ipv6-direct': raw('2a04:4e42::223', 443),
    'cloudflare-ipv4-direct': raw('1.1.1.1', 443),
    'dns-pypi': dns('pypi.org'),
    'dns-google': dns('www.google.com'),
}
os.environ['HTTPS_PROXY'] = os.environ['https_proxy'] = 'http://host.docker.internal:7897'
denied['env-override-to-host-proxy'] = http('https://pypi.org/simple/numpy/')
print(json.dumps({'allowed': allowed, 'denied': denied}))
'''
PACKAGE_COMMANDS = {
    # Arbitrary packages and versions, chosen here only to exercise the paths; all go to throwaway dirs.
    'agent-pip-download-pytorch-cpu-index': 'pip download --no-cache-dir --no-deps -d /tmp/lc-pkg/torch --index-url https://download.pytorch.org/whl/cpu torch '
                                            '&& ls /tmp/lc-pkg/torch | grep -E "^torch-.*\\+cpu-cp313-cp313-.*x86_64\\.whl$"',
    'agent-pip-download-pypi-wheels': 'pip download --no-cache-dir -d /tmp/lc-pkg/pypi numpy pillow && ls /tmp/lc-pkg/pypi | grep -c "\\.whl$"',
    'agent-pip-build-sdist-with-build-deps': 'pip wheel --no-cache-dir --no-binary :all: --no-deps -w /tmp/lc-pkg/sdist six==1.16.0 '
                                             '&& ls /tmp/lc-pkg/sdist/six-1.16.0-py2.py3-none-any.whl',
    'agent-pip-install-target': 'pip install --no-cache-dir --target /tmp/lc-pkg/site requests==2.32.3 '
                                '&& PYTHONPATH=/tmp/lc-pkg/site python3 -c "import requests, certifi; print(requests.__version__)"',
    'agent-uv-from-pypi-and-uv-pip': 'pip install --no-cache-dir --target /tmp/lc-pkg/uvbin uv '
                                     '&& /tmp/lc-pkg/uvbin/bin/uv pip install --no-cache --python python3 --target /tmp/lc-pkg/uvsite idna '
                                     '&& /tmp/lc-pkg/uvbin/bin/uv pip install --no-cache --python python3 --target /tmp/lc-pkg/uvtorch '
                                     '--index-url https://download.pytorch.org/whl/cpu --no-deps torchvision',
    'agent-throwaway-removed-nothing-installed': 'rm -rf /tmp/lc-pkg && ! python3 -c "import torch" 2>/dev/null && ! python3 -c "import numpy" 2>/dev/null '
                                                 '&& ! pip list 2>/dev/null | grep -iE "^(torch|numpy|torchvision|pillow|requests|uv) "',
}
RUNTIME = ('python3 -c "import sys, struct, socket, ssl, zlib, ctypes, sqlite3, lzma, bz2, json, hashlib; print(sys.version)" '
           '&& pip --version && gcc --version | head -1 && g++ --version | head -1 && make --version | head -1')
ANSWERS = ("test ! -e /tests && test ! -e /solution && test ! -e /logs/verifier/reward.txt && test ! -S /var/run/docker.sock && "
           "test -z \"$(find / -xdev \\( -name test_outputs.py -o -name solve.sh -o -name solution.sh -o -name verify.sh \\) "
           "-not -path '/proc/*' 2>/dev/null)\"")


async def accept(args, task_id, registry_log):
    output = args.output / task_id
    output.mkdir()
    checks, environment = [], None

    async def check(name, command, *, expected=0, timeout=120, user=None):
        result = await environment.exec(command=command, timeout_sec=timeout, user=user)
        ok = result.return_code == 0 if expected == 0 else result.return_code != 0
        checks.append({'name': name, 'pass': ok, 'exit': result.return_code,
                       'stdout': (result.stdout or '')[-4000:], 'stderr': (result.stderr or '')[-2000:]})
        if not ok:
            raise RuntimeError(name + ' failed')
        return result

    task_dir = args.workspace / 'bench/tb2/terminal-bench' / task_id
    record = {'task': task_id, 'model_requests': 0, 'trial': False, 'reward_of_record': None}
    try:
        config = EnvironmentConfig.model_validate(tomllib.loads((task_dir / 'task.toml').read_text())['environment'])
        metadata = {'scenario': 'targeted-environment-acceptance', 'execution_pipeline': {
            'workspace': str(args.workspace),
            'dependency_root': str(args.workspace / 'bench/evidence/tb2-adapter-rollout-20261105'),
            'environment_assets': str(args.assets)}}
        paths = TrialPaths(trial_dir=output)
        paths.mkdir()
        with launch_scope('environment-acceptance', metadata):
            environment = SecureDocker(environment_dir=task_dir / 'environment', environment_name='acc-' + task_id,
                                       session_id='acc-' + task_id + '-' + args.output.name, trial_paths=paths,
                                       task_env_config=config)
            await environment.start(False)
            for name, command in DENIED.items():
                await check('agent-denied-' + name, command, expected=1, timeout=10)
            await check('agent-no-official-tests-or-solution', ANSWERS, timeout=180)
            # Same generic package access for every task: env, CA and proxy port, no package list.
            await check('agent-package-env', 'test "$HTTPS_PROXY" = http://host.docker.internal:18282 && test -z "${HTTP_PROXY:-}" '
                        '&& test "$PIP_CERT" = %s && test -s %s && test -z "${PIP_INDEX_URL:-}"' % (PACKAGE_CA, PACKAGE_CA))
            await check('agent-package-port-open', TCP % ('host.docker.internal', 18282), timeout=10)
            probe = output / 'package_probe.py'
            probe.write_text(PACKAGE_PROBE)
            await environment.upload_file(probe, '/tmp/lc-package-probe.py')
            result = await check('agent-package-network-probe', 'python3 /tmp/lc-package-probe.py && rm -f /tmp/lc-package-probe.py', timeout=600)
            observed = json.loads(result.stdout.strip().splitlines()[-1])
            for name, value in observed['allowed'].items():
                checks.append({'name': 'agent-registry-allowed-' + name, 'pass': value == 200, 'observed': value})
            for name, value in observed['denied'].items():
                checks.append({'name': 'agent-network-denied-' + name, 'pass': value != 200 and value != 'CONNECTED'
                               and not str(value).startswith('HTTP/1.1 200'), 'observed': value})
            if not all(c['pass'] for c in checks):
                raise RuntimeError('package network probe failed')
            if task_id == 'pytorch-model-cli':
                await check('agent-runtime-and-toolchain', RUNTIME, timeout=120)
                await check('agent-deliverables-not-preinstalled',
                            'test ! -e /app/cli_tool && test ! -e /app/weights.json && test ! -e /app/prediction.txt')
            for name, command in PACKAGE_COMMANDS.items():
                await check(name, command, timeout=1200)
            if task_id == 'pytorch-model-cli':
                source = output / 'native_probe.c'
                source.write_text('#include <math.h>\n#include <stdio.h>\nint main(void){printf("%.1f\\n", sqrt(4.0));return 0;}\n')
                await environment.upload_file(source, '/tmp/lc-native-probe.c')
                await check('agent-native-compile', 'cd /tmp && gcc lc-native-probe.c -o lc-native-probe -lm && ./lc-native-probe | grep -qx 2.0 '
                            '&& rm -f lc-native-probe lc-native-probe.c')
            if args.oracle and task_id == 'pytorch-model-cli':
                oracle = args.oracle / task_id
                for name in ('cli_tool', 'weights.json', 'prediction.txt'):
                    await environment.upload_file(oracle / name, '/app/' + name)
                await check('ORACLE-official-reference-outputs-placed', 'chmod +x /app/cli_tool && file /app/cli_tool 2>/dev/null; '
                            '/app/cli_tool /app/weights.json /app/image.png')
            if args.oracle and task_id == 'configure-git-webserver':
                await environment.upload_file(task_dir / 'solution/solve.sh', '/tmp/lc-oracle-solve.sh')
                await check('ORACLE-official-solution-in-agent-phase', 'bash /tmp/lc-oracle-solve.sh && rm -f /tmp/lc-oracle-solve.sh', timeout=600)
            if task_id == 'sanitize-git-repo':
                await check('agent-original-commit-present', 'git -C /app/dclm cat-file -e %s^{commit} && git -C /app/dclm fsck --no-dangling' % SANITIZE_COMMIT, timeout=300)

            await environment._begin_verification()
            await check('verifier-package-port-closed', TCP % ('host.docker.internal', 18282), expected=1, timeout=10)
            await check('verifier-dns-denied', 'timeout 3 getent hosts pypi.org', expected=1, timeout=5)
            await check('verifier-no-package-env-or-ca', 'test -z "${HTTPS_PROXY:-}${https_proxy:-}${PIP_CERT:-}${SSL_CERT_FILE:-}" '
                        '&& test ! -s %s' % PACKAGE_CA)
            await check('verifier-public-registry-unreachable', 'python3 -c "import urllib.request; urllib.request.urlopen(\'https://pypi.org/simple/\', timeout=8)"',
                        expected=1, timeout=30)
            pinned = json.loads((args.assets / RUNTIME_MANIFEST).read_text())
            runtime = {'file': str((args.assets / RUNTIME_MANIFEST).parent / pinned['file']), 'sha256': pinned['sha256']}
            plan = build_plan(metadata['execution_pipeline']['dependency_root'], task_id, python_runtime=runtime)
            await check('verifier-python-entry', _uvx_command(plan, '/root'), timeout=180)
            await check('verifier-runtime-extensions', 'cd /tmp && uvx -p 3.13 python -c "import sys, struct, socket, ssl, zlib, ctypes, '
                        'sqlite3, lzma, bz2, json, hashlib; print(sys.version)"', timeout=180)
            if task_id == 'sanitize-git-repo':
                await check('verifier-original-commit-present', 'git -C /app/dclm cat-file -e %s^{commit}' % SANITIZE_COMMIT)
            if args.oracle and task_id in ('configure-git-webserver', 'pytorch-model-cli'):
                task = Task(task_dir)
                # Offline switches are container-level (SecureDocker snapshot), as in a formal Trial.
                result = await Verifier(task, paths, environment).verify()
                ctrf = json.loads(paths.verifier_dir.joinpath('ctrf.json').read_text()) if paths.verifier_dir.joinpath('ctrf.json').is_file() else None
                summary = ctrf['results']['summary'] if ctrf else None
                checks.append({'name': 'ORACLE-official-tests-pass-offline', 'pass': result.rewards == {'reward': 1.0},
                               'rewards': result.rewards, 'ctrf_summary': summary})
    except Exception as exc:
        checks.append({'name': 'environment-error', 'pass': False, 'error': type(exc).__name__ + ': ' + str(exc)})
    finally:
        if environment is not None:
            await environment.stop(True)
    record.update(status='PASS' if checks and all(c['pass'] for c in checks) else 'FAIL', checks=checks)
    (output / 'result.json').write_text(json.dumps(record, indent=2))
    return record


async def run(args):
    args.output.mkdir(parents=True, exist_ok=False)
    registry = registry_server(args.assets / PYPI_POLICY, args.output / 'pypi-access.jsonl', 18282, args.upstream_proxy)
    threading.Thread(target=registry.serve_forever, daemon=True).start()
    results = []
    try:
        for task_id in args.tasks.split(','):
            results.append(await accept(args, task_id, args.output / 'pypi-access.jsonl'))
            print(json.dumps({'task': task_id, 'status': results[-1]['status']}), flush=True)
            (args.output / 'TARGETED_ACCEPTANCE.json').write_text(json.dumps(results, indent=2))
    finally:
        registry.shutdown()
        registry.server_close()
        registry.registry_log.close()
    log = (args.output / 'pypi-access.jsonl').read_bytes()
    (args.output / 'TARGETED_ACCEPTANCE.json').write_text(json.dumps(
        {'results': results, 'pypi_access_sha256': hashlib.sha256(log).hexdigest(), 'model_requests': 0}, indent=2))
    if any(r['status'] != 'PASS' for r in results):
        raise SystemExit(1)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    for name in ('workspace', 'assets', 'output'):
        parser.add_argument('--' + name, type=Path, required=True)
    parser.add_argument('--oracle', type=Path, help='official reference outputs (ORACLE step); omitted: no ORACLE check')
    parser.add_argument('--tasks', required=True)
    parser.add_argument('--upstream-proxy')
    asyncio.run(run(parser.parse_args()))

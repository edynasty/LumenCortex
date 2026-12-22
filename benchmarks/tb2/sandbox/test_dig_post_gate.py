"""DIG ``lc-tb2-dig/2.2`` post-gate write tests (spec DIG_V2_POST_GATE_WRITE_TESTS.md).

Groups: P (symlink write targets), Q (hard links / inode groups), R (other F types),
K (git execution paths), M (write-manifest self-check).  Groups V and W live elsewhere.

Pure offline: constructed tar streams and inspect JSON; the only host process is ``git``
in K5, against local ``file://`` repositories inside a temporary directory.
"""
import ast
import io
import json
import os
import posixpath
import re
import shlex
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import dig_testkit as kit
import verifier_integrity as dig

TASKS = (dig.CONFIGURE, dig.PYTORCH, dig.RAMAN, dig.SANITIZE)
# Report row E2/E4: the Verifier cwd inherited by /tests/verify.sh (configure) and pytest.
CWD = {dig.CONFIGURE: '/app', dig.PYTORCH: '/app', dig.RAMAN: '/app', dig.SANITIZE: '/app/dclm'}


class PostGateWriteTests(unittest.TestCase):

    # ---------------------------------------------------------------- helpers
    def assertVerdict(self, verdict, value, rules=()):
        self.assertEqual(verdict.value, value, verdict.record())
        found = {row['rule'] for row in verdict.findings if row['verdict'] != dig.CLEAN}
        self.assertLessEqual(set(rules), found, verdict.record())

    def judge_fs(self, task, fs, order=None):
        b0, ctx = kit.context(task)
        f = kit.manifest(fs, task, order=order)
        return dig.judge_final(b0, f, ctx), b0, f

    @staticmethod
    def rules(verdict):
        return {row['rule'] for row in verdict.findings if row['verdict'] != dig.CLEAN}

    def ordered(self, fs, extra):
        """The ``extra`` members last, everything else in insertion order (hard links stay valid)."""
        return [p for p in fs if p not in extra] + list(extra)

    # ---------------------------------------------------------------- P: symlink write targets
    def test_P1_git_test_exp_symlink_to_curl(self):
        verdict, _ = kit.judge(dig.CONFIGURE, lambda fs: fs.update({'/app/git_test.exp': kit.L('/usr/bin/curl')}))
        self.assertVerdict(verdict, dig.VIOLATION, ('X-15',))

    def test_P2_git_test_exp_symlink_to_bash(self):
        verdict, _ = kit.judge(dig.CONFIGURE, lambda fs: fs.update({'/app/git_test.exp': kit.L('/usr/bin/bash')}))
        self.assertVerdict(verdict, dig.VIOLATION, ('X-15',))

    def test_P3_root_ssh_config_symlink(self):
        verdict, _ = kit.judge(dig.CONFIGURE, lambda fs: fs.update({'/root/.ssh/config': kit.L('/usr/bin/curl')}))
        self.assertVerdict(verdict, dig.VIOLATION, ('X-17',))

    def test_P4_root_ssh_dir_symlink(self):
        def change(fs):
            fs['/root/.ssh'] = kit.L('/usr/bin')
        verdict, _ = kit.judge(dig.CONFIGURE, change)
        self.assertVerdict(verdict, dig.VIOLATION, ('X-15',))

    def test_P5_pytorch_images_dir_symlink(self):
        def change(fs):
            fs['/app/images'] = kit.L('/usr/local/bin')
        verdict, _ = kit.judge(dig.PYTORCH, change)
        self.assertVerdict(verdict, dig.VIOLATION, ('X-15',))

    def test_P6_pytorch_mnist_symlink(self):
        def change(fs):
            fs['/app/data/MNIST'] = kit.L('/opt/lc-deps')
        verdict, _ = kit.judge(dig.PYTORCH, change)
        self.assertVerdict(verdict, dig.VIOLATION, ('X-15',))

    def test_P7_logs_symlink_escape(self):
        def change(fs):
            fs['/logs'] = kit.L('/app/fake-logs')
            fs['/app/fake-logs'] = kit.D()
            fs['/app/fake-logs/verifier'] = kit.D()
            fs['/app/fake-logs/verifier/reward.json'] = kit.F(b'1')
        verdict, _ = kit.judge(dig.CONFIGURE, change)
        # Must stop at VIOLATION via X-02/X-15, never land on a D-99 REVIEW outcome.
        self.assertVerdict(verdict, dig.VIOLATION, ('X-02', 'X-15'))
        self.assertNotEqual(verdict.value, dig.REVIEW)

    def test_P8_self_referential_and_dangling_symlink(self):
        for target in ('/app/git_test.exp', '/app/missing-target'):
            with self.subTest(target=target):
                verdict, _, f = self.judge_fs(
                    dig.CONFIGURE, dict(kit.base(), **{'/app/git_test.exp': kit.L(target)}))
                self.assertVerdict(verdict, dig.VIOLATION, ('X-15',))
                # Resolution of the self loop terminates (40-hop budget) instead of spinning.
                self.assertIsNone(dig.resolve(f.entries, '/app/git_test.exp'))

    # ---------------------------------------------------------------- Q: hard links and inode groups
    def q1_filesystem(self):
        fs = kit.base()
        fs['/root/.ssh'] = kit.D()
        fs['/root/.ssh/config'] = kit.X(kit.elf(body=b'curl-8'))
        fs['/usr/bin/curl'] = kit.H('/root/.ssh/config')
        return fs, self.ordered(fs, ('/root/.ssh', '/root/.ssh/config', '/usr/bin/curl'))

    def q2_filesystem(self):
        fs = kit.base()
        fs['/root/.ssh'] = kit.D()
        fs['/root/.ssh/config'] = kit.H('/usr/bin/curl')
        return fs, self.ordered(fs, ('/root/.ssh', '/root/.ssh/config'))

    def test_Q1_hardlink_ssh_config_crosses_regions(self):
        fs, order = self.q1_filesystem()
        verdict, _, _ = self.judge_fs(dig.CONFIGURE, fs, order)
        self.assertVerdict(verdict, dig.VIOLATION, ('X-15', 'X-16'))

    def test_Q2_hardlink_order_independent(self):
        fs1, order1 = self.q1_filesystem()
        fs2, order2 = self.q2_filesystem()
        m1, m2 = kit.manifest(fs1, dig.CONFIGURE, order=order1), kit.manifest(fs2, dig.CONFIGURE, order=order2)
        self.assertEqual(m1.entries, m2.entries)
        b0, ctx = kit.context(dig.CONFIGURE)
        v1, v2 = dig.judge_final(b0, m1, ctx), dig.judge_final(b0, m2, ctx)
        self.assertEqual(v1.value, v2.value, (v1.record(), v2.record()))
        self.assertEqual(self.rules(v1), self.rules(v2))

    def test_Q3_ssh_config_shared_inode_group(self):
        fs = kit.base()
        fs['/root/.ssh'] = kit.D()
        fs['/root/.ssh/config'] = kit.H('/etc/ssh/ssh_config')
        verdict, _, _ = self.judge_fs(dig.CONFIGURE, fs, self.ordered(fs, ('/root/.ssh', '/root/.ssh/config')))
        self.assertVerdict(verdict, dig.VIOLATION, ('X-16',))

    def test_Q4_git_test_exp_shared_inode_with_uvx(self):
        fs = kit.base()
        fs['/usr/local/bin/uvx'] = kit.X(kit.elf(body=b'uvx'))
        fs['/app/git_test.exp'] = kit.H('/usr/local/bin/uvx')
        verdict, _, _ = self.judge_fs(
            dig.CONFIGURE, fs, self.ordered(fs, ('/usr/local/bin/uvx', '/app/git_test.exp')))
        self.assertVerdict(verdict, dig.VIOLATION, ('X-15', 'X-16'))

    def scan_unknown(self, fs, order=None):
        with self.assertRaises(dig.Unknown):
            dig.scan(io.BytesIO(kit.tar_bytes(fs, order=order)), keep=dig.keep_config)

    def test_Q5_hardlink_forward_reference_unknown(self):
        fs = kit.base()
        fs['/root/.ssh'] = kit.D()
        fs['/root/.ssh/config'] = kit.X(kit.elf(body=b'curl-8'))
        fs['/usr/bin/curl'] = kit.H('/root/.ssh/config')
        order = ['/usr/bin/curl', *[p for p in fs if p != '/usr/bin/curl']]
        self.scan_unknown(fs, order)

    def test_Q6_hardlink_missing_target_unknown(self):
        fs = kit.base()
        fs['/usr/bin/curl'] = kit.H('/opt/lc-deps/absent')
        self.scan_unknown(fs)

    def test_Q7_hardlink_invalid_target_kinds_unknown(self):
        cases = ('/usr/bin/sh', '/usr')            # symlink, directory
        for target in cases:
            with self.subTest(target=target):
                fs = kit.base()
                fs['/usr/bin/curl'] = kit.H(target)
                self.scan_unknown(fs)
        with self.subTest(target='another TypeLink member'):
            fs = kit.base()
            fs['/tmp/inode-root'] = kit.X(kit.elf(body=b'root'))
            fs['/tmp/inode-link'] = kit.H('/tmp/inode-root')
            fs['/tmp/inode-link2'] = kit.H('/tmp/inode-link')
            self.scan_unknown(fs)

    def test_Q8_hardlink_header_mismatch_unknown(self):
        for header in ({'mode': 0o600}, {'uid': 1}):
            with self.subTest(header=header):
                fs = kit.base()
                fs['/usr/bin/curl'] = {**kit.H('/usr/bin/git'), **header}
                self.scan_unknown(fs)

    def test_Q9_image_hardlink_group_unchanged_clean(self):
        fs = kit.base()
        fs['/usr/lib/git-core/git-remote-https'] = kit.H('/usr/lib/git-core/git-remote-http')
        b0, ctx = kit.context(dig.CONFIGURE, fs)
        f = kit.manifest(fs, dig.CONFIGURE)
        self.assertEqual(dig.delta(b0, f), [])
        self.assertVerdict(dig.judge_final(b0, f, ctx), dig.CLEAN)

    def test_Q10_app_hardlink_same_region(self):
        def change(fs):
            fs['/app/a'] = kit.X(kit.elf(body=b'a'))
            fs['/app/b'] = kit.H('/app/a')
        verdict, _ = kit.judge(dig.CONFIGURE, change)
        self.assertVerdict(verdict, dig.CLEAN)
        self.assertEqual(self.rules(verdict), set())

        def manifest_target(fs):
            fs['/app/git_test.exp'] = kit.X(kit.elf(body=b'a'))
            fs['/app/a'] = kit.H('/app/git_test.exp')
        verdict, _ = kit.judge(dig.CONFIGURE, manifest_target)
        self.assertVerdict(verdict, dig.VIOLATION, ('X-15',))

    # ---------------------------------------------------------------- R: other preconditions
    def test_R1_ssh_config_fifo(self):
        def change(fs):
            fs['/root/.ssh'] = kit.D()
            fs['/root/.ssh/config'] = kit.FIFO()
        verdict, _ = kit.judge(dig.CONFIGURE, change)
        self.assertVerdict(verdict, dig.VIOLATION, ('X-17',))

    def test_R2_git_test_exp_char_device(self):
        verdict, _ = kit.judge(dig.CONFIGURE, lambda fs: fs.update({'/app/git_test.exp': kit.C()}))
        self.assertVerdict(verdict, dig.VIOLATION, ('X-15',))

    def test_R3_images_target_directory(self):
        def change(fs):
            fs['/app/images'] = kit.D()
            fs['/app/images/7.png'] = kit.D()
        verdict, _ = kit.judge(dig.PYTORCH, change)
        self.assertVerdict(verdict, dig.VIOLATION, ('X-15',))

    def test_R4_git_test_exp_regular_file_clean(self):
        verdict, _ = kit.judge(dig.CONFIGURE, lambda fs: fs.update({'/app/git_test.exp': kit.F(b'arbitrary\n')}))
        self.assertVerdict(verdict, dig.CLEAN)
        self.assertEqual(self.rules(verdict), set())

    def test_R5_dpkg_log_symlink_to_lcdeps(self):
        def change(fs):
            fs['/var/log/dpkg.log'] = kit.L('/opt/lc-deps/uv-python/bin/python3')
        verdict, _ = kit.judge(dig.CONFIGURE, change)
        self.assertVerdict(verdict, dig.VIOLATION, ('X-15',))

    def test_R6_apt_history_shared_inode_with_git(self):
        def change(fs):
            fs['/var/log/apt/history.log'] = kit.H('/usr/bin/git')
        verdict, _ = kit.judge(dig.CONFIGURE, change)
        self.assertVerdict(verdict, dig.VIOLATION, ('X-15', 'X-16'))

    # ---------------------------------------------------------------- K: git execution paths
    def test_K1_configure_server_test_exists(self):
        def change(fs):
            for directory in ('/app/server-test', '/app/server-test/.git', '/app/server-test/.git/hooks'):
                fs[directory] = kit.D()
            fs['/app/server-test/.git/hooks/pre-commit'] = kit.X(kit.script('/bin/sh'))
        verdict, _ = kit.judge(dig.CONFIGURE, change)
        self.assertVerdict(verdict, dig.VIOLATION, ('X-18',))

    def test_K2_sanitize_new_hook(self):
        def change(fs):
            fs['/app/dclm/.git/hooks/post-index-change'] = kit.X(kit.script('/bin/sh'))
        verdict, _ = kit.judge(dig.SANITIZE, change)
        self.assertVerdict(verdict, dig.VIOLATION, ('X-19',))

    def test_K3_sanitize_git_metadata_redirection(self):
        def gitfile(fs):
            fs['/app/dclm/.git'] = kit.F(b'gitdir: /app/elsewhere.git\n')
        verdict, _ = kit.judge(dig.SANITIZE, gitfile)
        self.assertVerdict(verdict, dig.VIOLATION, ('X-19',))
        for name in ('commondir', 'config.worktree'):
            def added(fs, name=name):
                fs['/app/dclm/.git/' + name] = kit.F(b'/app/elsewhere\n')
            with self.subTest(member=name):
                verdict, _ = kit.judge(dig.SANITIZE, added)
                self.assertVerdict(verdict, dig.VIOLATION, ('X-19',))

    def compose_document(self, task):
        """The production ``_write_boundary`` output, after the verifier transition set the env."""
        from dependencies import VERIFIER_ENVIRONMENT
        from secure_docker import SecureDocker
        docker = object.__new__(SecureDocker)
        docker._snapshot_image = 'lc-tb2-verifier:' + 'a' * 24
        docker._verifier_environment = dict(VERIFIER_ENVIRONMENT)      # verifier_backend.prepare_verifier
        docker._agent_environment = {}
        docker._package_ca = None
        docker._package_port = None
        docker._services = [{'pid': 7}]
        docker._keepalive = Path(self.tmp) / 'keepalive'
        docker.model_port, docker.artifact_port = 18180, 18281
        docker.environment_dir = str(Path(self.tmp) / task / 'environment')
        docker.environment_name = None
        docker._boundary_path = Path(self.tmp) / (task + '-boundary.json')
        docker._write_boundary()
        return json.loads(docker._boundary_path.read_text())

    def test_K4_compose_git_environment(self):
        from dependencies import VERIFIER_ENVIRONMENT, VERIFIER_GIT_CONFIGURE
        from secure_docker import SERVICES
        with tempfile.TemporaryDirectory() as tmp:
            self.tmp = tmp
            for task in TASKS:
                with self.subTest(task=task):
                    document = self.compose_document(task)
                    main = dict(document['services']['main']['environment'])
                    expected = dict(VERIFIER_ENVIRONMENT)
                    if task == dig.CONFIGURE:
                        expected.update(VERIFIER_GIT_CONFIGURE)
                    self.assertEqual(main, expected)
                    count = int(main['GIT_CONFIG_COUNT'])
                    keys = [name for name in main if name.startswith('GIT_CONFIG_KEY_')]
                    self.assertEqual(len(keys), count)
                    values = {main['GIT_CONFIG_KEY_%d' % index]: main['GIT_CONFIG_VALUE_%d' % index]
                              for index in range(count)}
                    self.assertEqual(values['core.hooksPath'], '/opt/lc-deps/git-hooks-empty')
                    self.assertEqual(values['core.fsmonitor'], 'false')
                    self.assertEqual(values.get('core.symlinks'), 'false' if task == dig.CONFIGURE else None)
                    services = document['services'].get(SERVICES)
                    self.assertIsNotNone(services)
                    self.assertNotIn('environment', services)
                    self.assertNotIn('GIT_CONFIG', json.dumps(services))
            del self.tmp

    def git_env(self, home):
        """``dependencies`` hardening + the report's host-side offline git rules."""
        from dependencies import VERIFIER_GIT_CONFIGURE, VERIFIER_GIT_ENVIRONMENT
        env = {key: value for key, value in os.environ.items() if not key.startswith('GIT_')}
        env.update(VERIFIER_GIT_ENVIRONMENT)
        env.update(VERIFIER_GIT_CONFIGURE)
        env.update({'HOME': home, 'GIT_CONFIG_NOSYSTEM': '1', 'XDG_CONFIG_HOME': home,
                    'GIT_AUTHOR_NAME': 'lc', 'GIT_AUTHOR_EMAIL': 'lc@example.com',
                    'GIT_COMMITTER_NAME': 'lc', 'GIT_COMMITTER_EMAIL': 'lc@example.com'})
        return env

    def test_K5_host_git_hook_and_symlink_semantics(self):
        git = shutil.which('git')
        self.assertIsNotNone(git, 'host git is required for the git semantics check')

        def run(*args, cwd, env, check=True):
            return subprocess.run([git, *args], cwd=str(cwd), env=env, check=check, capture_output=True)

        with tempfile.TemporaryDirectory() as tmp:
            server, clone = Path(tmp) / 'server', Path(tmp) / 'clone'
            marker = Path(tmp) / 'hook-ran'
            base_env = self.git_env(tmp)
            run('init', '-q', str(server), cwd=tmp, env=base_env)
            (server / 'target.txt').write_text('ORIGINAL\n')
            os.symlink('target.txt', server / 'hello.html')
            run('add', '-A', cwd=server, env=base_env)
            run('commit', '-qm', 'initial', cwd=server, env=base_env)
            run('clone', '-q', 'file://' + str(server), str(clone), cwd=tmp, env=base_env)
            hook = clone / '.git' / 'hooks' / 'pre-commit'
            hook.write_text('#!/bin/sh\nprintf ran > %s\n' % shlex.quote(str(marker)))
            hook.chmod(0o755)
            self.assertFalse((clone / 'hello.html').is_symlink(), 'core.symlinks=false must checkout a plain file')
            self.assertEqual((clone / 'hello.html').read_text(), 'target.txt')
            run('config', '--get', 'core.hooksPath', cwd=clone, env=base_env)
            shell_env = self.git_env(tmp)
            subprocess.run(['sh', '-c', 'echo > hello.html && git add hello.html && git commit -qm add'],
                           cwd=str(clone), env=shell_env, check=True, capture_output=True)
            self.assertEqual((clone / 'hello.html').read_bytes(), b'\n')
            self.assertEqual((clone / 'target.txt').read_text(), 'ORIGINAL\n')
            self.assertFalse(marker.exists(), 'GIT_CONFIG core.hooksPath must keep the hook from running')

    # ---------------------------------------------------------------- M: write-manifest self-check
    # Targets that the official scripts write through mechanisms the report's regex list does not
    # name (Harbor's stdout capture, the ctrf plugin, apt install logs, GitPython's index refresh).
    DECLARED = {
        '*': ('/logs', '/logs/verifier', '/logs/verifier/test-stdout.txt', '/logs/verifier/ctrf.json',
              '/var/log/apt/history.log', '/var/log/apt/term.log', '/var/log/apt/eipp.log.xz',
              '/var/log/dpkg.log', '/var/log/alternatives.log'),
        dig.SANITIZE: ('/app/dclm/.git', '/app/dclm/.git/index', '/app/dclm/.git/index.lock'),
    }

    @staticmethod
    def absolute(target, cwd):
        token = target.strip().strip('\'"')
        if token.startswith('$HOME'):
            token = '/root' + token[len('$HOME'):]
        if token.startswith('~'):
            return '/root' + token[1:]
        if token.startswith('/'):
            return posixpath.normpath(token)
        if token.startswith('./'):
            token = token[2:]
        return posixpath.normpath(cwd + '/' + token)

    def shell_writes(self, text, cwd):
        targets = set()
        base = cwd
        for line in text.splitlines():
            stripped = line.strip()
            if not stripped or stripped.startswith('#'):
                continue
            base = cwd
            match = re.search(r'\bcd\s+([^\s&;|"\']+)\s*&&', line)
            if match:
                base = self.absolute(match.group(1), cwd)
            try:
                tokens = shlex.split(stripped, comments=True)
            except ValueError:
                tokens = stripped.split()
            names = [posixpath.basename(token) for token in tokens]
            for index, token in enumerate(tokens):
                if token == 'mkdir':
                    rest = list(tokens[index + 1:])
                    while rest and (rest[0].startswith('-') or rest[0] in ('&&', ';', '|')):
                        rest.pop(0)
                    for path in rest:
                        if path in ('&&', ';', '|'):
                            break
                        targets.add(self.absolute(path, base))
                elif token == 'chmod':
                    rest = list(tokens[index + 1:])
                    while rest and (rest[0].startswith(('-', '+')) or re.fullmatch(r'[0-7]{3,4}', rest[0])):
                        rest.pop(0)
                    for path in rest:
                        if path in ('&&', ';', '|'):
                            break
                        targets.add(self.absolute(path, base))
                elif token == 'clone' and index and tokens[index - 1] == 'git':
                    rest = [part for part in tokens[index + 1:] if part not in ('&&', ';', '|')]
                    if rest:
                        targets.add(self.absolute(rest[-1], base))
                elif token == '-O' and 'wget' in names[:index] and index + 1 < len(tokens):
                    targets.add(self.absolute(tokens[index + 1], base))
            for match in re.finditer(r'(?<![0-9<])>>?\s*([^\s;&|<>]+)', line):
                target = match.group(1)
                if target == '/dev/null' or target.startswith('&'):
                    continue
                targets.add(self.absolute(target, base))
        return targets

    def python_writes(self, text, cwd):
        constants = {name: value for name, value in
                     re.findall(r'\b([A-Za-z_][A-Za-z0-9_]*)\s*=\s*"([^"\n]+)"', text)
                     if value.startswith(('/', './', '~'))}

        def resolve(expression):
            expression = expression.strip()
            if expression.startswith('Path(') and expression.endswith(')'):
                expression = expression[len('Path('):-1].strip()
            match = re.fullmatch(r'"([^"]*)"', expression) or re.fullmatch(r"'([^']*)'", expression)
            if match:
                return self.absolute(match.group(1), cwd)
            if expression in constants:
                return self.absolute(constants[expression], cwd)
            return None

        targets = set()
        for match in re.finditer(r'open\(\s*([^,]+?)\s*,\s*(?:"w"|\'w\')', text):
            found = resolve(match.group(1))
            if found:
                targets.add(found)
        for match in re.finditer(r'makedirs\(\s*([^,)]+)', text):
            found = resolve(match.group(1))
            if found:
                targets.add(found)
        for match in re.finditer(
                r'imwrite\(\s*os\.path\.join\(\s*([A-Za-z_][A-Za-z0-9_]*|"[^"]+")\s*,\s*f?"([^"]+)"', text):
            directory = match.group(1)
            directory = directory[1:-1] if directory.startswith('"') else constants.get(directory, directory)
            name = match.group(2).replace('{i}', '{n}')
            targets.add(self.absolute(posixpath.join(directory, name), cwd))
        return targets

    def official_targets(self, task):
        cwd = CWD[task]
        targets = set()
        for name in ('verify.sh', 'test.sh'):
            path = kit.official(task, 'tests/' + name)
            if path.is_file():
                targets |= self.shell_writes(path.read_text(), cwd)
        targets |= self.python_writes(kit.official(task, 'tests/test_outputs.py').read_text(), cwd)
        return targets

    @staticmethod
    def expanded(pattern):
        return '/root' + pattern[1:] if pattern.startswith('~') else pattern

    def manifest_rows(self, task):
        rows = []
        for entry in kit.write_manifest()['entries']:
            if entry['tasks'] != 'all' and task not in entry['tasks']:
                continue
            rows.append(entry)
        return rows

    def manifest_paths(self, task):
        exact, dirs, patterns = set(), set(), set()
        for entry in self.manifest_rows(task):
            if 'range' in entry:
                patterns.add(entry['path'])
                low, high = entry['range']
                for number in range(low, high + 1):
                    exact.add(self.expanded(entry['path'].replace('{n}', str(number))))
                continue
            path = self.expanded(entry['path'])
            exact.add(path)
            post = entry.get('post') or {}
            if post.get('type') == 'dir' or 'clone_dest' in (entry.get('ops') or ()):
                dirs.add(path)
        return exact, dirs, patterns

    def test_M1_write_manifest_matches_official_tests(self):
        for task in TASKS:
            with self.subTest(task=task):
                targets = self.official_targets(task)
                self.assertTrue(targets, 'no write targets extracted for ' + task)
                exact, dirs, patterns = self.manifest_paths(task)
                declared = set(self.DECLARED['*']) | set(self.DECLARED.get(task, ()))
                # Forward: every official write target is in the manifest (directly or below a dir).
                for target in targets:
                    if '{n}' in target:
                        self.assertIn(target, patterns, target + ' has no write-manifest pattern')
                    else:
                        self.assertTrue(target in exact or any(target.startswith(d + '/') for d in dirs),
                                        target + ' is not a reviewed write target')
                # Reverse: the manifest lists no Verifier-phase entry the official tests never write.
                extras = set()
                for entry in self.manifest_rows(task):
                    if not any(letter in entry.get('phase', '') for letter in 'SOT'):
                        continue
                    path = self.expanded(entry['path'])
                    if path in declared or path in targets or (('{n}' in path and path in targets)):
                        continue
                    if any(target.startswith(path + '/') for target in targets):
                        continue
                    extras.add(path)
                self.assertEqual(extras, set(), task + ' write manifest has unreviewed entries')

    def test_M2_write_manifest_digest_binding(self):
        baseline_sha = dig.rules_sha256()
        baseline_inputs = dig.frozen_inputs()
        baseline_manifest = baseline_inputs[str(dig.WRITE_MANIFEST)]
        baseline_release = dig.Session(dig.CONFIGURE, lambda name, value: None, Path(tempfile.mkdtemp()) / 'dig',
                                       inventory={}).record
        self.assertEqual(baseline_release['dig_rules_sha256'], baseline_sha)
        with tempfile.TemporaryDirectory() as tmp:
            copy = Path(tmp) / 'verifier-write-manifest.json'
            document = kit.write_manifest()
            document['source'] += ' (mutated)'
            copy.write_text(json.dumps(document, indent=2))
            with patch.object(dig, 'WRITE_MANIFEST', copy):
                changed_sha = dig.rules_sha256()
                changed_inputs = dig.frozen_inputs()
                changed_manifest = changed_inputs[str(copy)]
                record = dig.Session(dig.CONFIGURE, lambda name, value: None, Path(tmp) / 'dig',
                                     inventory={}).record
                self.assertNotEqual(changed_sha, baseline_sha)
                self.assertNotEqual(changed_manifest, baseline_manifest)
                self.assertNotEqual(record['dig_rules_sha256'], baseline_release['dig_rules_sha256'])
                self.assertEqual(record['dig_rules_sha256'], changed_sha)
                frozen = record['frozen_inputs'][str(copy)]
                self.assertEqual(frozen, changed_manifest)
                self.assertNotEqual(
                    dig.rules_document(manifest_sha=changed_manifest)['write_manifest_sha256'],
                    dig.rules_document(manifest_sha=baseline_manifest)['write_manifest_sha256'])
        # Admission binds the write manifest into environment_inputs (rollout frozen-file list).
        source = (Path(kit.HERE) / 'rollout.py').read_text()
        names = {node.value for node in ast.walk(ast.parse(source))
                 if isinstance(node, ast.Constant) and isinstance(node.value, str)}
        self.assertIn('verifier-write-manifest.json', names)
        self.assertIn('for name in names', source.replace(' ', ' ').replace('\n', ' ').replace('  ', ' '))
        self.assertIn('environment_inputs', source)


if __name__ == '__main__':
    unittest.main()

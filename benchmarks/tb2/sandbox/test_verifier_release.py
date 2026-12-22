"""Focused WP1/WP2 tests: target parsing, release binding, backend preflight and Stage C publication.

Synthetic fixtures only: no Docker, no network, no live Verifier.
"""
import asyncio
import hashlib
import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import AsyncMock, patch

import verifier_release
from pipeline import (COGNITIVE_V1_MINIMAL_BINARY_SHA256, COGNITIVE_V1_MINIMAL_COHORT, COGNITIVE_V1_SOL_CORE,
                      COGNITIVE_V1_SOL_COHORT)
from stage_c_wp1_adapter import publish_stage_c_marker
from verifier_backend import VerifierBackend
from verifier_observability import OPERATIONS, transition
from verifier_policy import PolicyBlocked, canonical
from verifier_targets import TARGET_SCHEMA, parse_targets

DEFAULT_TARGETS = b'{"schema":"tb2-verifier-targets/v1","targets":[]}\n'
PORTS = {op: port for op, (_, _, port, _) in OPERATIONS.items()}
ADDRESSES = {4: ('10.0.0.2', '10.0.0.53'), 6: ('fd00::2', 'fd00::53')}
ROUTE = {'dev': 'eth0'}
ROUTE_SHA = hashlib.sha256(canonical(ROUTE).encode()).hexdigest()
PROVENANCE = {'runtime_core': COGNITIVE_V1_SOL_CORE, 'binary_sha256': COGNITIVE_V1_MINIMAL_BINARY_SHA256,
              'adapter_commit': 'e' * 40}


def target(operation, family, **overrides):
    src, dst = ADDRESSES[family]
    row = {'phase': 'verifier', 'operation': operation, 'source_family': family, 'source_address': src,
           'destination_address': dst, 'destination_port': PORTS[operation], 'interface': 'eth0',
           'route_profile': ROUTE_SHA}
    row.update(overrides)
    return row


def complete_document():
    return {'schema': TARGET_SCHEMA,
            'targets': [target(op, fam) for op in OPERATIONS for fam in (4, 6)]}


def dump(document):
    return json.dumps(document).encode()


class TargetParsingTests(unittest.TestCase):
    def test_default_file_is_empty_and_rejected_when_complete_required(self):
        self.assertEqual(parse_targets(DEFAULT_TARGETS, require_complete=False), [])
        with self.assertRaisesRegex(PolicyBlocked, 'PRODUCTION_TARGET_UNAUTHORIZED'):
            parse_targets(DEFAULT_TARGETS)

    def test_complete_targets_accepted(self):
        self.assertEqual(len(parse_targets(dump(complete_document()))), 8)

    def test_malformed_documents_rejected(self):
        cases = {
            'duplicate top-level key': b'{"schema":"tb2-verifier-targets/v1","schema":"x","targets":[]}',
            'extra top-level key': dump({'schema': TARGET_SCHEMA, 'targets': [], 'extra': 1}),
            'bad schema': dump({'schema': 'other', 'targets': []}),
            'not json': b'{',
            'not utf-8': b'\xff',
        }
        for label, data in cases.items():
            with self.subTest(label), self.assertRaises(PolicyBlocked):
                parse_targets(data, require_complete=False)

    def test_bad_target_rows_rejected(self):
        bad = {
            'extra key': target('dns_udp', 4, extra=1),
            'wrong phase': target('dns_udp', 4, phase='guard'),
            'unapproved operation': {**target('dns_udp', 4), 'operation': 'raw_socket'},
            'wrong port': target('dns_udp', 4, destination_port=5353),
            'family mismatch': target('dns_udp', 4, destination_address='fd00::53'),
            'bad family': {**target('dns_udp', 4), 'source_family': 5},
            'integer family': {**target('dns_udp', 4), 'source_family': True},
            'ipv4-mapped': target('dns_udp', 6, source_address='::ffff:10.0.0.2'),
            'multicast': target('dns_udp', 4, destination_address='224.0.0.251'),
            'unspecified': target('dns_udp', 4, source_address='0.0.0.0'),
            'link-local': target('dns_udp', 6, source_address='fe80::2'),
            'scope id': target('dns_udp', 6, source_address='fd00::2%eth0'),
            'noncanonical': target('dns_udp', 6, source_address='FD00:0::2'),
            'integer address': target('dns_udp', 4, source_address=167772162),
            'bad interface': target('dns_udp', 4, interface='eth0 ;'),
            'loopback model port': target('verifier_model_port', 4, source_address='127.0.0.1',
                                          destination_address='127.0.0.1'),
            'lo model port': target('verifier_model_port', 4, interface='lo'),
            'bad route profile': target('dns_udp', 4, route_profile='abc'),
        }
        for label, row in bad.items():
            with self.subTest(label), self.assertRaises(PolicyBlocked):
                parse_targets(dump({'schema': TARGET_SCHEMA, 'targets': [row]}), require_complete=False)

    def test_duplicate_and_missing_targets_rejected(self):
        duplicate = {'schema': TARGET_SCHEMA, 'targets': [target('dns_udp', 4), target('dns_udp', 4)]}
        with self.assertRaisesRegex(PolicyBlocked, 'duplicate'):
            parse_targets(dump(duplicate), require_complete=False)
        partial = {'schema': TARGET_SCHEMA, 'targets': [target('dns_udp', 4)]}
        with self.assertRaisesRegex(PolicyBlocked, 'cover every operation'):
            parse_targets(dump(partial))


class ReleaseBindingTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        root = Path(self.tmp.name).resolve()
        self.workspace = root / 'ws'
        self.evidence = self.workspace / 'bench/evidence' / COGNITIVE_V1_MINIMAL_COHORT
        self.evidence.mkdir(parents=True)
        self.build_dir = self.workspace / 'bench/evidence/verifier-build'
        self.build_dir.mkdir(parents=True)
        self.helper = self.build_dir / 'verifier-probe-linux-amd64'
        self.helper.write_bytes(b'synthetic helper')
        self.dockerfile = root / 'Dockerfile'
        self.dockerfile.write_bytes(b'synthetic dockerfile')
        self.manifest = self.build_dir / 'build-manifest.json'
        self.targets = root / 'production_targets.json'
        self.targets.write_bytes(dump(complete_document()))
        self.patches = [patch.object(verifier_release, 'DOCKERFILE_PATH', self.dockerfile),
                        patch.object(verifier_release, 'TARGETS_PATH', self.targets)]
        for item in self.patches:
            item.start()
        self.addCleanup(self.tmp.cleanup)
        self.addCleanup(lambda: [item.stop() for item in self.patches])

    def digest(self, path):
        return hashlib.sha256(path.read_bytes()).hexdigest()

    def release(self, **overrides):
        image_digest = 'sha256:' + 'f' * 64
        self.manifest.write_text(json.dumps({'helper_binary_sha256': self.digest(self.helper),
                                             'image_digest': image_digest, 'image_id': 'sha256:' + '1' * 64,
                                             'dockerfile_sha256': self.digest(self.dockerfile)}))
        document = {
            'schema': 'tb2-verifier-release/v1', 'cohort_id': COGNITIVE_V1_MINIMAL_COHORT,
            'state': 'approved-runtime-inputs', 'harness_commit': 'e' * 40, 'core_commit': COGNITIVE_V1_SOL_CORE,
            'core_binary_sha256': COGNITIVE_V1_MINIMAL_BINARY_SHA256, 'helper_source_commit': 'e' * 40,
            'helper_binary': str(self.helper), 'helper_binary_sha256': self.digest(self.helper),
            'architecture': 'amd64', 'image_reference': 'registry.example/verifier@' + image_digest,
            'image_digest': image_digest, 'image_id': 'sha256:' + '1' * 64,
            'dockerfile_sha256': self.digest(self.dockerfile), 'build_manifest': str(self.manifest),
            'build_manifest_sha256': self.digest(self.manifest), 'target_schema': TARGET_SCHEMA,
            'targets': str(self.targets), 'targets_sha256': self.digest(self.targets),
            'allowed_operations': list(OPERATIONS), 'r4_manifest_sha256': verifier_release.R4_MANIFEST_SHA256,
            'other_rules': [], 'route_profile': {ROUTE_SHA: ROUTE},
        }
        document.update(overrides)
        return document

    def write_release(self, document):
        (self.evidence / 'VERIFIER_RELEASE.json').write_text(json.dumps(document))

    def load(self, provenance=PROVENANCE):
        return verifier_release.load_release(self.workspace, COGNITIVE_V1_MINIMAL_COHORT, provenance)

    def test_missing_release_blocks(self):
        with self.assertRaisesRegex(PolicyBlocked, 'missing VERIFIER_RELEASE.json'):
            self.load()

    def test_other_cohort_has_no_release_path(self):
        with self.assertRaisesRegex(PolicyBlocked, 'only defined'):
            verifier_release.load_release(self.workspace, COGNITIVE_V1_SOL_COHORT, PROVENANCE)

    def test_draft_and_unknown_fields_blocked(self):
        self.write_release(self.release(state='draft'))
        with self.assertRaisesRegex(PolicyBlocked, 'not approved'):
            self.load()
        self.write_release({**self.release(), 'extra': 1})
        with self.assertRaisesRegex(PolicyBlocked, 'keys differ'):
            self.load()

    def test_hash_provenance_and_pin_mismatches_block(self):
        cases = {
            'helper hash': self.release(helper_binary_sha256='0' * 64),
            'dockerfile hash': self.release(dockerfile_sha256='0' * 64),
            'build manifest hash': self.release(build_manifest_sha256='0' * 64),
            'target hash': self.release(targets_sha256='0' * 64),
            'operation order': self.release(allowed_operations=list(reversed(OPERATIONS))),
            'digest form': self.release(image_reference='registry.example/verifier:latest'),
            'digest suffix': self.release(image_reference='registry.example/verifier@sha256:' + '2' * 64),
            'core commit pin': self.release(core_commit='9' * 40),
            'core binary pin': self.release(core_binary_sha256='0' * 64),
            'r4 pin': self.release(r4_manifest_sha256='0' * 64),
            'helper source vs adapter': self.release(helper_source_commit='8' * 40),
        }
        for label, document in cases.items():
            self.write_release(document)
            with self.subTest(label), self.assertRaises(PolicyBlocked):
                self.load()

    def test_provenance_mismatch_blocks(self):
        self.write_release(self.release())
        for key, value in (('adapter_commit', '7' * 40), ('runtime_core', '7' * 40), ('binary_sha256', '0' * 64)):
            with self.subTest(key), self.assertRaises(PolicyBlocked):
                self.load({**PROVENANCE, key: value})

    def test_build_record_must_bind_released_artifacts(self):
        document = self.release()
        self.manifest.write_text(json.dumps({'helper_binary_sha256': '0' * 64}))
        document['build_manifest_sha256'] = self.digest(self.manifest)
        self.write_release(document)
        with self.assertRaisesRegex(PolicyBlocked, 'build manifest does not record'):
            self.load()

    def test_artifact_outside_workspace_or_symlinked_blocks(self):
        outside = self.workspace.parent / 'outside-helper'
        outside.write_bytes(b'synthetic helper')
        document = self.release(helper_binary=str(outside), helper_binary_sha256=self.digest(outside))
        self.write_release(document)
        with self.assertRaisesRegex(PolicyBlocked, 'escapes'):
            self.load()
        link = self.build_dir / 'link-helper'
        link.symlink_to(self.helper)
        self.write_release(self.release(helper_binary=str(link), helper_binary_sha256=self.digest(self.helper)))
        with self.assertRaisesRegex(PolicyBlocked, 'symlinks|canonical'):
            self.load()

    def test_writable_artifact_blocks(self):
        self.write_release(self.release())
        self.helper.chmod(0o666)
        with self.assertRaisesRegex(PolicyBlocked, 'writable'):
            self.load()

    def test_default_empty_target_file_blocks_even_approved_release(self):
        self.targets.write_bytes(DEFAULT_TARGETS)
        self.write_release(self.release(targets_sha256=hashlib.sha256(DEFAULT_TARGETS).hexdigest()))
        with self.assertRaisesRegex(PolicyBlocked, 'PRODUCTION_TARGET_UNAUTHORIZED'):
            self.load()

    def test_synthetic_approved_release_loads_and_is_rehashed(self):
        self.write_release(self.release())
        loaded = self.load()
        self.assertEqual(loaded['state'], 'approved-runtime-inputs')
        self.assertEqual(len(loaded['release_sha256']), 64)


class VerifierBackendPreflightTests(unittest.TestCase):
    def test_non_linux_host_fails_closed_before_any_docker_call(self):
        backend = VerifierBackend(object(), {'synthetic': True})
        with patch('verifier_backend.platform.system', return_value='Darwin'):
            with self.assertRaisesRegex(PolicyBlocked, 'OD-04 requires native Linux'):
                asyncio.run(backend.preflight())

    def test_linux_preflight_blocks_without_cgroup_v2(self):
        backend = VerifierBackend(object(), {'synthetic': True})
        with patch('verifier_backend.platform.system', return_value='Linux'), patch('verifier_backend.Path.is_file', return_value=False):
            with self.assertRaisesRegex(PolicyBlocked, 'cgroup v2'):
                asyncio.run(backend.preflight())

    def test_missing_release_refuses_backend(self):
        with self.assertRaisesRegex(PolicyBlocked, 'OD-04'):
            VerifierBackend(object(), None)

    def test_transition_with_darwin_backend_saves_blocked_evidence(self):
        saved = {}
        backend = VerifierBackend(object(), {'synthetic': True})
        with patch('verifier_backend.platform.system', return_value='Darwin'):
            with self.assertRaises(PolicyBlocked):
                asyncio.run(transition(backend, lambda name, value: saved.__setitem__(name, value)))
        self.assertEqual(saved['verifier-network']['status'], 'BLOCKED')
        self.assertIs(saved['verifier-network']['pass'], False)


class StageCMarkerTests(unittest.TestCase):
    def setUp(self):
        self.environment = type('Env', (), {})()
        self.environment._launch_scope = {'kind': 'environment-acceptance',
                                          'metadata': {'cohort_id': COGNITIVE_V1_MINIMAL_COHORT}}
        self.environment._pipeline = {'workspace': '/tmp/ws'}
        self.environment._current_verifier_network = passing_result()
        self.environment.upload_dir = AsyncMock()
        self.publication = '/tmp/publication'

    def publish(self):
        return asyncio.run(publish_stage_c_marker(self.environment, self.publication))

    def test_publishes_and_returns_current_transition_result(self):
        result = self.publish()
        self.environment.upload_dir.assert_awaited_once_with(self.publication, '/tests')
        self.assertIs(result, self.environment._current_verifier_network)

    def test_failed_current_result_raises_after_formal_upload_only(self):
        self.environment._current_verifier_network = {**passing_result(), 'pass': False}
        with self.assertRaises(PolicyBlocked):
            self.publish()

    def test_wrong_scope_cohort_or_pipeline_never_uploads(self):
        self.environment._launch_scope = {'kind': 'scheduler', 'metadata': {'cohort_id': COGNITIVE_V1_MINIMAL_COHORT}}
        with self.assertRaises(PolicyBlocked):
            self.publish()
        self.environment._launch_scope = {'kind': 'environment-acceptance',
                                          'metadata': {'cohort_id': COGNITIVE_V1_SOL_COHORT}}
        with self.assertRaises(PolicyBlocked):
            self.publish()
        self.environment._launch_scope = {'kind': 'environment-acceptance',
                                          'metadata': {'cohort_id': COGNITIVE_V1_MINIMAL_COHORT}}
        self.environment._pipeline = None
        with self.assertRaises(PolicyBlocked):
            self.publish()
        self.environment.upload_dir.assert_not_awaited()


def passing_result():
    checks = {'dns': {'udp': {'category': 'security_denied', 'pass': True},
                      'tcp': {'category': 'security_denied', 'pass': True}},
              'ports': {'verifier-model': {'category': 'security_denied', 'pass': True},
                        'verifier-registry': {'category': 'security_denied', 'pass': True}}}
    return {'status': 'PASS', 'pass': True, 'policy_valid': True, **checks}


if __name__ == '__main__':
    unittest.main()

"""Host-side verifier release binding: strict, fail-closed, rehashed at point of use."""
import hashlib
import json
import os
import re
from pathlib import Path

from verifier_observability import OPERATIONS
from verifier_policy import PolicyBlocked
from verifier_targets import TARGET_SCHEMA, parse_targets

RELEASE_SCHEMA = 'tb2-verifier-release/v1'
RELEASE_STATE = 'approved-runtime-inputs'
RELEASE_KEYS = frozenset({'schema', 'cohort_id', 'state', 'harness_commit', 'core_commit', 'core_binary_sha256',
                          'helper_source_commit', 'helper_binary', 'helper_binary_sha256', 'architecture',
                          'image_reference', 'image_digest', 'image_id', 'dockerfile_sha256', 'build_manifest',
                          'build_manifest_sha256', 'target_schema', 'targets', 'targets_sha256',
                          'allowed_operations', 'r4_manifest_sha256', 'other_rules', 'route_profile'})
ARCHITECTURES = ('amd64', 'arm64')
R4_MANIFEST_SHA256 = 'cf69ebf1e1c81ce4a810acb7cc9f907b791f5d616d9c0d66f036f8e4645605c2'
SANDBOX = Path(__file__).resolve().parent
TARGETS_PATH = SANDBOX / 'verifier_probe' / 'production_targets.json'
DOCKERFILE_PATH = SANDBOX / 'verifier_probe' / 'Dockerfile'
HEX40 = re.compile('[0-9a-f]{40}')
HEX64 = re.compile('[0-9a-f]{64}')
IMAGE_REFERENCE = re.compile('[^@\\s]+@sha256:[0-9a-f]{64}')


def _no_duplicate_keys(pairs):
    keys = [key for key, _ in pairs]
    if len(keys) != len(set(keys)):
        raise PolicyBlocked('duplicate key in verifier release manifest')
    return dict(pairs)


def _checked_bytes(value, label, workspace):
    """Read one artifact exactly once, rejecting relative paths, root escapes, symlinks and writable artifacts."""
    if not isinstance(value, str) or not Path(value).is_absolute():
        raise PolicyBlocked(label + ' must be an absolute path')
    path = Path(value)
    if path.is_symlink() or any(parent.is_symlink() for parent in path.parents if parent.is_relative_to(workspace)):
        raise PolicyBlocked(label + ' must not traverse symlinks')
    if path.resolve(strict=True) != path:
        raise PolicyBlocked(label + ' must resolve to its canonical path')
    if not path.is_file() or not path.is_relative_to(workspace):
        raise PolicyBlocked(label + ' escapes the canonical workspace or is not a file')
    mode = os.stat(path).st_mode
    if mode & 0o022:
        raise PolicyBlocked(label + ' is group- or other-writable')
    return path.read_bytes()


def _fixed_bytes(path, label):
    """Read a repo-fixed artifact once; reject writable or symlinked copies."""
    if path.is_symlink() or path.resolve(strict=True) != path or not path.is_file():
        raise PolicyBlocked(label + ' must be a canonical regular file')
    if os.stat(path).st_mode & 0o022:
        raise PolicyBlocked(label + ' is group- or other-writable')
    return path.read_bytes()


def load_release(workspace, cohort_id, provenance):
    """Return the approved release manifest from the fixed cohort location, or raise PolicyBlocked."""
    from pipeline import COGNITIVE_V1_MINIMAL_BINARY_SHA256, COGNITIVE_V1_MINIMAL_COHORT, COGNITIVE_V1_SOL_CORE
    if cohort_id != COGNITIVE_V1_MINIMAL_COHORT:
        raise PolicyBlocked('verifier release is only defined for the minimal WP1/WP2 cohort')
    if not isinstance(provenance, dict):
        raise PolicyBlocked('verifier release provenance must be a mapping')
    workspace = Path(workspace).resolve()
    path = workspace / 'bench/evidence' / cohort_id / 'VERIFIER_RELEASE.json'
    if not path.is_file() or path.is_symlink():
        raise PolicyBlocked('missing VERIFIER_RELEASE.json for cohort ' + cohort_id)
    release_bytes = _fixed_bytes(path, 'VERIFIER_RELEASE.json')
    try:
        release = json.loads(release_bytes, object_pairs_hook=_no_duplicate_keys)
    except ValueError:
        raise PolicyBlocked('VERIFIER_RELEASE.json is not valid JSON')
    if not isinstance(release, dict) or set(release) != RELEASE_KEYS:
        raise PolicyBlocked('VERIFIER_RELEASE.json keys differ from the reviewed schema')
    if release['schema'] != RELEASE_SCHEMA or release['cohort_id'] != cohort_id:
        raise PolicyBlocked('VERIFIER_RELEASE.json schema or cohort_id mismatch')
    if release['state'] != RELEASE_STATE:
        raise PolicyBlocked('verifier release is not approved (state ' + str(release['state']) + ')')
    for key in ('harness_commit', 'core_commit', 'helper_source_commit'):
        if not isinstance(release[key], str) or not HEX40.fullmatch(release[key]):
            raise PolicyBlocked('verifier release ' + key + ' is not a commit')
    if release['core_commit'] != COGNITIVE_V1_SOL_CORE or provenance.get('runtime_core') != release['core_commit']:
        raise PolicyBlocked('verifier release Core commit differs from the frozen minimal cohort Core')
    if release['core_binary_sha256'] != COGNITIVE_V1_MINIMAL_BINARY_SHA256 or provenance.get('binary_sha256') != release['core_binary_sha256']:
        raise PolicyBlocked('verifier release Core binary differs from the frozen minimal cohort binary')
    if provenance.get('adapter_commit') != release['helper_source_commit'] or release['helper_source_commit'] != release['harness_commit']:
        raise PolicyBlocked('verifier release Helper source and Harness must equal the admitted adapter commit')
    if release['r4_manifest_sha256'] != R4_MANIFEST_SHA256:
        raise PolicyBlocked('verifier release R4 manifest SHA-256 differs from the frozen value')
    if release['architecture'] not in ARCHITECTURES:
        raise PolicyBlocked('verifier release architecture is not supported')
    if not isinstance(release['image_reference'], str) or not IMAGE_REFERENCE.fullmatch(release['image_reference']):
        raise PolicyBlocked('verifier release image_reference must be repo@sha256 digest form')
    for key in ('image_digest', 'image_id'):
        if not isinstance(release[key], str) or not re.fullmatch('sha256:[0-9a-f]{64}', release[key]):
            raise PolicyBlocked('verifier release ' + key + ' is not a sha256 identifier')
    if release['image_reference'].rsplit('@', 1)[1] != release['image_digest']:
        raise PolicyBlocked('verifier release image_reference digest differs from image_digest')
    helper_bytes = _checked_bytes(release['helper_binary'], 'helper_binary', workspace)
    if hashlib.sha256(helper_bytes).hexdigest() != release['helper_binary_sha256']:
        raise PolicyBlocked('helper binary SHA-256 differs from release')
    if hashlib.sha256(_fixed_bytes(DOCKERFILE_PATH, 'Dockerfile')).hexdigest() != release['dockerfile_sha256']:
        raise PolicyBlocked('Dockerfile SHA-256 differs from release')
    build_bytes = _checked_bytes(release['build_manifest'], 'build_manifest', workspace)
    if hashlib.sha256(build_bytes).hexdigest() != release['build_manifest_sha256']:
        raise PolicyBlocked('build manifest SHA-256 differs from release')
    try:
        build = json.loads(build_bytes, object_pairs_hook=_no_duplicate_keys)
    except ValueError:
        raise PolicyBlocked('build manifest is not valid JSON')
    if not isinstance(build, dict) or any(build.get(key) != release[key] for key in
                                          ('helper_binary_sha256', 'image_digest', 'image_id', 'dockerfile_sha256')):
        raise PolicyBlocked('build manifest does not record the released helper, image and Dockerfile')
    if release['target_schema'] != TARGET_SCHEMA or release['targets'] != str(TARGETS_PATH):
        raise PolicyBlocked('verifier release targets must be the reviewed repo target file')
    targets_bytes = _fixed_bytes(TARGETS_PATH, 'production_targets.json')
    if hashlib.sha256(targets_bytes).hexdigest() != release['targets_sha256']:
        raise PolicyBlocked('production target file SHA-256 differs from release')
    rows = parse_targets(targets_bytes, require_complete=True)
    profiles = release['route_profile']
    from verifier_policy import canonical

    if (not isinstance(profiles, dict) or set(profiles) != {row['route_profile'] for row in rows}
            or any(not isinstance(profile, dict) or hashlib.sha256(canonical(profile).encode()).hexdigest() != digest
                   for digest, profile in profiles.items())):
        raise PolicyBlocked('invalid or unbound reviewed route profile')
    if release['allowed_operations'] != list(OPERATIONS):
        raise PolicyBlocked('verifier release allowed_operations differ from the reviewed order')
    if not isinstance(release['other_rules'], list):
        raise PolicyBlocked('verifier release other_rules must be a list')
    return {**release, 'release_sha256': hashlib.sha256(release_bytes).hexdigest()}

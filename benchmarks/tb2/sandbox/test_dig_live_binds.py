"""LIVE-SC-4: DIG ``boundary`` against the container inspect Docker Desktop actually returns.

Stage C attempt 4 (2026-11-24): every Agent ``main`` container carried the two trusted read-only
binds in ``HostConfig.Binds`` (Compose long-syntax ``type: bind``), and DIG F judged all eight Trials
UNKNOWN with ``B0 HostConfig.Binds is not empty``. Pure data; no daemon, container or network.
"""
import copy
import unittest

import verifier_integrity as dig

KEEPALIVE = '/w/bench/evidence/tb2-sandbox-network-20261105/build/lc-tb2-keepalive'
CA = '/w/bench/evidence/cognitive-core-v1-tb2-minimal-stagec-20261123/pypi-policy/ca/ca.crt'


def inspect(binds, mounts, **host):
    return {'Config': {'Volumes': None}, 'Mounts': mounts,
            'HostConfig': {'Binds': binds, 'Tmpfs': None, 'VolumesFrom': None, 'Mounts': None, **host}}


def mount(destination, rw=False, kind='bind'):
    return {'Type': kind, 'Source': '/src', 'Destination': destination, 'Mode': 'ro', 'RW': rw,
            'Propagation': 'rprivate'}


# Shape of the live B0/F inspect (order varied between Trials).
LIVE = inspect([CA + ':/etc/lc-tb2/package-registry-ca.pem:ro', KEEPALIVE + ':/lc-trusted-keepalive:ro'],
               [mount('/lc-trusted-keepalive'), mount('/etc/lc-tb2/package-registry-ca.pem')])


class TrustedBindTests(unittest.TestCase):
    def test_live_trusted_read_only_binds_are_accepted(self):
        dig.boundary(LIVE, 'B0')
        reordered = copy.deepcopy(LIVE)
        reordered['HostConfig']['Binds'].reverse()
        dig.boundary(reordered, 'F')
        dig.boundary(inspect([KEEPALIVE + ':/lc-trusted-keepalive:ro'], [mount('/lc-trusted-keepalive')]), 'V0')
        dig.boundary(inspect(None, None), 'V0')

    def test_any_other_host_state_is_unknown(self):
        cases = {
            'writable bind': inspect([KEEPALIVE + ':/lc-trusted-keepalive'], [mount('/lc-trusted-keepalive')]),
            'rw option': inspect([KEEPALIVE + ':/lc-trusted-keepalive:rw'], [mount('/lc-trusted-keepalive')]),
            'other target': inspect(['/w/out:/app/out:ro'], [mount('/app/out')]),
            'relative source': inspect(['vol:/lc-trusted-keepalive:ro'], [mount('/lc-trusted-keepalive')]),
            'duplicate target': inspect([KEEPALIVE + ':/lc-trusted-keepalive:ro'] * 2,
                                        [mount('/lc-trusted-keepalive')] * 2),
            'mount without bind': inspect([KEEPALIVE + ':/lc-trusted-keepalive:ro'],
                                          [mount('/lc-trusted-keepalive'), mount('/etc/lc-tb2/package-registry-ca.pem')]),
            'writable mount': inspect([KEEPALIVE + ':/lc-trusted-keepalive:ro'], [mount('/lc-trusted-keepalive', rw=True)]),
            'volume mount': inspect([KEEPALIVE + ':/lc-trusted-keepalive:ro'],
                                    [mount('/lc-trusted-keepalive'), mount('/data', kind='volume')]),
            'HostConfig.Mounts': inspect(None, None, Mounts=[{'Type': 'volume', 'Target': '/data'}]),
            'tmpfs': inspect(None, None, Tmpfs={'/run': ''}),
            'non-string bind': inspect([None], []),
        }
        for name, document in cases.items():
            with self.subTest(case=name), self.assertRaises(dig.Unknown):
                dig.boundary(document, 'B0')


class InitLayerTests(unittest.TestCase):
    """LIVE-SC-5: the recreated Verifier main gets Docker's init-layer ``/etc/mtab -> /proc/mounts``."""

    @staticmethod
    def manifest(mtab):
        entries = {'/etc': {'type': 'dir', 'mode': 0o755, 'uid': 0, 'gid': 0},
                   '/etc/mtab': mtab}
        info = copy.deepcopy(LIVE)
        info['Config']['Env'] = ['PATH=/usr/bin:/bin', 'HOME=/root']
        return dig.Manifest(entries, inspect=info)

    def test_docker_rewritten_mtab_target_is_not_a_difference(self):
        link = {'type': 'symlink', 'mode': 0o777, 'uid': 0, 'gid': 0, 'mtime': 1}
        f = self.manifest({**link, 'link_to': '../proc/self/mounts'})
        v0 = self.manifest({**link, 'link_to': '/proc/mounts', 'mtime': 2})
        self.assertEqual(dig.same_state(f, v0), [])

    def test_mtab_type_change_is_still_unknown(self):
        f = self.manifest({'type': 'symlink', 'mode': 0o777, 'uid': 0, 'gid': 0, 'link_to': '/proc/mounts'})
        v0 = self.manifest({'type': 'file', 'mode': 0o644, 'uid': 0, 'gid': 0, 'size': 0, 'sha256': 'e' * 64})
        with self.assertRaises(dig.Unknown):
            dig.same_state(f, v0)


if __name__ == '__main__':
    unittest.main()

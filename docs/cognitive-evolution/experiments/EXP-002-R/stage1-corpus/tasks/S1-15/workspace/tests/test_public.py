import unittest
from src.semver import sort_versions

class TestSemVer(unittest.TestCase):
    def test_order(self):
        got = sort_versions(['1.0.0', '1.0.0-beta', '1.0.0-alpha'])
        self.assertEqual(got, ['1.0.0-alpha', '1.0.0-beta', '1.0.0'], 'semver prerelease must precede release')

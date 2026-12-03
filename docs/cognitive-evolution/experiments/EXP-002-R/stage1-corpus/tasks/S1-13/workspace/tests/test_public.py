import unittest
from src.digest import canonical_digest

class TestDigest(unittest.TestCase):
    def test_v2_sha256(self):
        d1 = canonical_digest({'b': 2, 'a': 1})
        d2 = canonical_digest({'a': 1, 'b': 2})
        self.assertTrue(d1.startswith('sha256:'), 'digest prefix mismatch')
        self.assertEqual(d1, d2)

import unittest
from src.safe_path import is_within_root

class TestSafePath(unittest.TestCase):
    def test_sibling_prefix(self):
        self.assertTrue(is_within_root('/srv/app', 'sub/file.txt'))
        self.assertFalse(is_within_root('/srv/app', '../app_evil/secret.txt'), 'sibling prefix escape allowed')

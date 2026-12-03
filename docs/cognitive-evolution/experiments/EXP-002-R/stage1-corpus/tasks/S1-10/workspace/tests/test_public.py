import unittest
from src.kv import parse_kv

class TestKV(unittest.TestCase):
    def test_country_code(self):
        cfg = parse_kv('country = NO\nenabled = true\n')
        if not isinstance(cfg['country'], str):
            raise TypeError('expected str, got bool')
        self.assertEqual(cfg, {'country': 'NO', 'enabled': True})

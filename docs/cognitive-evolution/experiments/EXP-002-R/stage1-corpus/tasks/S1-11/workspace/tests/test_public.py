import unittest
from src.cache_cfg import read_ttl_seconds

class TestCacheCfg(unittest.TestCase):
    def test_v2_schema(self):
        ini = '[storage.cache]\nttl_ms = 2500\n'
        self.assertAlmostEqual(read_ttl_seconds(ini), 2.5)

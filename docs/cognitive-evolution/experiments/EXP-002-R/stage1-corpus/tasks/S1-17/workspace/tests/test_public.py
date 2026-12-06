import unittest
from src.lru import LRUCache

class TestLRU(unittest.TestCase):
    def test_put_refresh(self):
        c = LRUCache(2)
        c.put('a', 1); c.put('b', 2)
        c.put('a', 10)
        c.put('c', 3)
        self.assertEqual(c.get('a'), 10, 'LRU evicted recently updated key')
        self.assertIsNone(c.get('b'))

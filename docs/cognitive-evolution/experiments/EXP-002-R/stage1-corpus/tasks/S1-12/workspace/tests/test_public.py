import unittest
from src.pager import collect_all

class TestPager(unittest.TestCase):
    def test_cursor_v2(self):
        pages = {
            None: {'items': [1, 2], 'next_cursor': 'c2'},
            'c2': {'items': [3], 'next_cursor': None},
        }
        def fetch(cursor=None):
            return pages[cursor]
        self.assertEqual(collect_all(fetch), [1, 2, 3])

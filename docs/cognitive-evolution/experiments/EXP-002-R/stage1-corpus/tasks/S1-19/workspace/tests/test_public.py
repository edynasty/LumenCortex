import sqlite3, unittest
from src.search import find_by_prefix

class TestSearch(unittest.TestCase):
    def test_literal_percent(self):
        c = sqlite3.connect(':memory:')
        c.execute('CREATE TABLE docs (name TEXT)')
        c.executemany('INSERT INTO docs VALUES (?)', [('100%_done',), ('1000_done',), ('100%_ok',)])
        self.assertEqual(find_by_prefix(c, '100%_'), ['100%_done', '100%_ok'], 'literal percent matched unrelated rows')

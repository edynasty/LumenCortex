import unittest
from src.store import open_db, delete_project

class TestStore(unittest.TestCase):
    def test_cascade(self):
        conn = open_db(':memory:')
        conn.execute('INSERT INTO projects(id, name) VALUES (1, "p1")')
        conn.execute('INSERT INTO items(id, project_id, title) VALUES (10, 1, "t1")')
        conn.commit()
        delete_project(conn, 1)
        rem = conn.execute('SELECT COUNT(*) FROM items WHERE project_id = 1').fetchone()[0]
        self.assertEqual(rem, 0, 'orphan rows remain after parent delete')

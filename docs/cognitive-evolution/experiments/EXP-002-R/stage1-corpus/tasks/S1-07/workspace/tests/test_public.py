import os, unittest
from src.events import extract_account_ids

class TestEvents(unittest.TestCase):
    def test_mixed(self):
        p = os.path.join(os.path.dirname(__file__), '..', 'data', 'events.json')
        self.assertEqual(extract_account_ids(p), ['acc_v2_1', 'acc_v1_2'])

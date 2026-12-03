import os, unittest
from src.ledger import load_accounts

class TestLedger(unittest.TestCase):
    def test_sample(self):
        p = os.path.join(os.path.dirname(__file__), '..', 'data', 'sample.csv')
        self.assertEqual(load_accounts(p), {'acc_100': 4500, 'acc_200': 1200})

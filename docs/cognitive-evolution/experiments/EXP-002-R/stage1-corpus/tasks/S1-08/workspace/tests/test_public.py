import threading, unittest
from src.bank import Account, transfer

class TestBank(unittest.TestCase):
    def test_no_deadlock(self):
        a, b = Account('a', 100), Account('b', 100)
        t1 = threading.Thread(target=transfer, args=(a, b, 10), daemon=True)
        t2 = threading.Thread(target=transfer, args=(b, a, 5), daemon=True)
        t1.start(); t2.start()
        t1.join(timeout=0.5); t2.join(timeout=0.5)
        if t1.is_alive() or t2.is_alive():
            raise TimeoutError('worker pool stalled')
        self.assertEqual((a.balance, b.balance), (95, 105))

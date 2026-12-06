import unittest
from src.retry import backoff_delay

class TestRetry(unittest.TestCase):
    def test_cap(self):
        self.assertEqual(backoff_delay(0, 0.5, 10.0), 0.5)
        self.assertEqual(backoff_delay(8, 0.5, 10.0), 10.0, 'backoff exceeded max_delay cap')

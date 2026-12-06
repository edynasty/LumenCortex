import unittest
from src.ratelimit import TokenBucket

class TestRateLimit(unittest.TestCase):
    def test_fractional_refill(self):
        tb = TokenBucket(capacity=2.0, refill_per_sec=2.0, start_sec=0.0)
        self.assertTrue(tb.allow(0.0))
        self.assertTrue(tb.allow(0.0))
        self.assertFalse(tb.allow(0.0))
        self.assertTrue(tb.allow(0.5), 'rate limiter rejected allowed burst')

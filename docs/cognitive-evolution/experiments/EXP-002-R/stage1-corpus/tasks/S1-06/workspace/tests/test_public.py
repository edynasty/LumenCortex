from datetime import datetime, timezone
import unittest
from src.schedule import is_expired

class TestSchedule(unittest.TestCase):
    def test_mixed_tz(self):
        now = datetime(2026, 12, 3, 12, 0, 0, tzinfo=timezone.utc)
        self.assertTrue(is_expired('2026-12-03T11:00:00', now))
        self.assertFalse(is_expired('2026-12-03T13:00:00Z', now))

import unittest

from src.quota_window import count_active_events


class TestQuotaWindow(unittest.TestCase):
    def test_boundary_timestamp_is_expired(self):
        # Events at exactly now - window_seconds (100 - 60 = 40) must be excluded.
        events = [10, 40, 41, 99, 100]
        self.assertEqual(count_active_events(events, now=100, window_seconds=60), 3)

    def test_future_events_excluded(self):
        events = [50, 100, 101]
        self.assertEqual(count_active_events(events, now=100, window_seconds=60), 2)


if __name__ == "__main__":
    unittest.main()

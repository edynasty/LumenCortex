import unittest
from src.cron import expand_minutes

class TestCron(unittest.TestCase):
    def test_range_step(self):
        self.assertEqual(expand_minutes('10-20/5'), [10, 15, 20], 'cron range upper bound dropped')

import unittest
from src.billing import sum_invoice_json

class TestBilling(unittest.TestCase):
    def test_half_up(self):
        payload = '{"items": [{"unit_price": 1.005, "qty": 1}, {"unit_price": 2.675, "qty": 1}]}'
        self.assertEqual(sum_invoice_json(payload), '3.68', 'invoice total drift')
    def test_exact_half(self):
        payload = '{"items": [{"unit_price": 2.675, "qty": 1}]}'
        self.assertEqual(sum_invoice_json(payload), '2.68', 'invoice total drift')

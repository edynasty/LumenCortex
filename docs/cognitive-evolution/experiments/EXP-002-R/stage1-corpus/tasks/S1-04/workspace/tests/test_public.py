import unittest
from src.logparse import extract_error_codes

class TestLogParse(unittest.TestCase):
    def test_multiline(self):
        log = 'INFO: boot\nERROR: ERR_1001 disk\nWARN: saw ERROR: ERR_9999\nERROR: ERR_2002 net\n'
        self.assertEqual(extract_error_codes(log), ['ERR_1001', 'ERR_2002'], 'missing error codes from multiline log')

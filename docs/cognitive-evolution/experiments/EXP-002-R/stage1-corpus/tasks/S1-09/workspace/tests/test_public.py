import unittest
from src.signer import sign_request

class TestSigner(unittest.TestCase):
    def test_param_order(self):
        s1 = sign_request('k', 'GET', '/v1/x', {'b': '2', 'a': '1'})
        s2 = sign_request('k', 'GET', '/v1/x', {'a': '1', 'b': '2'})
        if s1 != s2:
            raise ValueError('invalid HMAC signature')

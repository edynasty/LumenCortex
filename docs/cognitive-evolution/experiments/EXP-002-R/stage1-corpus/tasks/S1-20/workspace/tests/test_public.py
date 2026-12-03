import hashlib, unittest
from src.merkle import merkle_root

class TestMerkle(unittest.TestCase):
    def test_domain_separation(self):
        r_two = merkle_root([b'a', b'b'])
        forged_leaf = hashlib.sha256(b'a').digest() + hashlib.sha256(b'b').digest()
        r_forged = merkle_root([forged_leaf])
        self.assertNotEqual(r_two, r_forged, 'second-preimage collision between leaf and internal node')

import unittest

from src.tag_filter import normalize_tags


class TestTagFilter(unittest.TestCase):
    def test_normalize_trims_and_lowercases(self):
        self.assertEqual(
            normalize_tags(["  Alpha ", "beta", "ALPHA"]),
            ["alpha", "beta"],
            "normalized_tag_mismatch",
        )


if __name__ == "__main__":
    unittest.main()

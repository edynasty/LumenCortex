import copy
import unittest
from rollout import sha_json


class BindingHashTests(unittest.TestCase):
    def test_retry_exception_order_is_not_authorization_semantics(self):
        config = {'tasks': ['a', 'b'], 'retry': {'max_retries': 0,
            'exclude_exceptions': ['Timeout', 'Auth'], 'include_exceptions': None}}
        original = copy.deepcopy(config)
        reordered = copy.deepcopy(config)
        reordered['retry']['exclude_exceptions'].reverse()
        self.assertEqual(sha_json(config), sha_json(reordered))
        self.assertEqual(config, original)
        changed = copy.deepcopy(config)
        changed['retry']['max_retries'] = 1
        self.assertNotEqual(sha_json(config), sha_json(changed))
        changed = copy.deepcopy(config)
        changed['tasks'].reverse()
        self.assertNotEqual(sha_json(config), sha_json(changed))


if __name__ == '__main__': unittest.main()

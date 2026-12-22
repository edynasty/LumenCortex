import json
from pathlib import Path
import tempfile
import unittest
from ledger import Ledger, inspect


class LedgerTests(unittest.TestCase):
    def test_duplicate_mapping_and_reward_are_rejected(self):
        with tempfile.TemporaryDirectory() as root:
            path = Path(root) / 'ledger.jsonl'
            ledger = Ledger(path, 'cohort')
            ledger.append('trial_registered', 'slot', 'trial')
            for slot, trial in [('slot', 'other'), ('other', 'trial')]:
                with self.assertRaises(ValueError):
                    ledger.append('trial_registered', slot, trial)
            with self.assertRaises(ValueError):
                ledger.append('request_start', 'slot', 'unknown')
            ledger.append('reward', 'slot', 'trial', reward=1)
            with self.assertRaises(ValueError):
                ledger.append('reward', 'slot', 'trial', reward=0)
            ledger.close()
            with self.assertRaises(FileExistsError):
                Ledger(path, 'cohort')
            self.assertEqual(inspect(path, ['slot'])['completed_slots'], ['slot'])

    def test_interruption_preserves_prefix_and_reports_missing_slots(self):
        with tempfile.TemporaryDirectory() as root:
            path = Path(root) / 'ledger.jsonl'
            ledger = Ledger(path, 'cohort')
            ledger.append('trial_registered', 'slot', 'trial')
            ledger.append('request_start', 'slot', 'trial', 'request')
            ledger.close()
            before = path.read_bytes()
            result = inspect(path, ['slot', 'not-registered'])
            self.assertEqual(result['unfinished_trials'], ['trial'])
            self.assertEqual(result['missing_result_slots'], ['not-registered', 'slot'])
            self.assertEqual(path.read_bytes(), before)
            with path.open('ab') as f:
                f.write(b'{"partial":')
            result = inspect(path, ['slot'])
            self.assertFalse(result['valid'])
            self.assertEqual(result['verified_events'], 2)
            self.assertEqual(result['last_valid_event']['request_id'], 'request')

    def test_tampering_is_detected_at_first_bad_event(self):
        with tempfile.TemporaryDirectory() as root:
            path = Path(root) / 'ledger.jsonl'
            ledger = Ledger(path, 'cohort')
            ledger.append('trial_registered', 'slot', 'trial')
            ledger.append('reward', 'slot', 'trial', reward=0)
            ledger.close()
            lines = path.read_text().splitlines()
            row = json.loads(lines[1]); row['data']['reward'] = 1
            path.write_text(lines[0] + '\n' + json.dumps(row) + '\n')
            result = inspect(path, ['slot'])
            self.assertFalse(result['valid'])
            self.assertEqual(result['verified_events'], 1)
            self.assertEqual(result['completed_slots'], [])


if __name__ == '__main__':
    unittest.main()

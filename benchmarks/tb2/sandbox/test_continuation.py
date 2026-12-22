import json
from pathlib import Path
import tempfile
import unittest
from harbor.models.trial.config import TrialConfig
from ledger import Ledger
from continuation import select_unstarted


class ContinuationTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.plan = {'cohort_id': 'original', 'slots': [
            {'slot_id': 's1', 'task_id': 'task'}, {'slot_id': 's2', 'task_id': 'task'},
            {'slot_id': 's3', 'task_id': 'task'}]}
        self.trials = [TrialConfig(task={'path': str(self.root/'task')}, trial_name='trial'+str(i),
            trials_dir=self.root/'jobs') for i in range(3)]
        self.snapshot = self.root/'snapshot.json'
        self.snapshot.write_text(json.dumps([t.model_dump(mode='json') for t in self.trials]))
        self.path = self.root/'ledger'
        with_ledger = Ledger(self.path, 'original')
        for trial, slot in zip(self.trials, self.plan['slots']):
            with_ledger.append('trial_registered', slot['slot_id'], trial.trial_name)
        with_ledger.append('start', 's1', 'trial0')
        with_ledger.append('reward', 's1', 'trial0', result={'reward': 0})
        with_ledger.append('environment-start', 's2', 'trial1')
        with_ledger.close()

    def test_excludes_completed_and_interrupted_keeps_original_identity(self):
        before = self.path.read_bytes(), self.snapshot.read_bytes()
        trials, plan = select_unstarted(self.path, self.snapshot, self.plan)
        self.assertEqual([t.trial_name for _, t in trials], ['trial2'])
        self.assertEqual(plan['slots'], [{'slot_id': 's3', 'task_id': 'task'}])
        self.assertEqual((self.path.read_bytes(), self.snapshot.read_bytes()), before)

    def test_rejects_tampered_ledger_and_changed_snapshot_mapping(self):
        original = self.path.read_bytes()
        self.path.write_bytes(original.replace(b'original', b'changed', 1))
        with self.assertRaisesRegex(ValueError, 'integrity'):
            select_unstarted(self.path, self.snapshot, self.plan)
        self.path.write_bytes(original)
        rows = json.loads(self.snapshot.read_text())
        rows[2]['trial_name'] = 'replacement'
        self.snapshot.write_text(json.dumps(rows))
        with self.assertRaisesRegex(ValueError, 'mapping'):
            select_unstarted(self.path, self.snapshot, self.plan)

    def test_rejects_artifacts_for_supposedly_unstarted_trial(self):
        (self.trials[2].trials_dir / 'trial2').mkdir(parents=True)
        with self.assertRaisesRegex(ValueError, 'artifacts'):
            select_unstarted(self.path, self.snapshot, self.plan)


if __name__ == '__main__': unittest.main()

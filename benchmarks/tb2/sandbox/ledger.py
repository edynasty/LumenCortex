"""One cohort's append-only audit ledger. Recovery is read-only, never replay."""
import hashlib
import json
import os
from pathlib import Path
import time


def digest(row):
    return hashlib.sha256(json.dumps(row, sort_keys=True, separators=(',', ':'), ensure_ascii=False).encode()).hexdigest()


class Ledger:
    def __init__(self, path, cohort_id):
        self.path = Path(path)
        self.cohort_id = cohort_id
        self.file = self.path.open('x', encoding='utf-8')
        os.chmod(self.path, 0o600)
        self.previous_hash = None
        self.sequence = 0
        self.bindings = {}
        self.scored = set()
        self.failed = False

    def append(self, event_type, slot_id=None, trial_id=None, request_id=None,
               status=None, trace_reference=None, **data):
        if self.failed:
            raise OSError('ledger failed; dispatch stopped')
        if event_type == 'trial_registered':
            if not trial_id or not slot_id or trial_id in self.bindings or slot_id in self.bindings.values():
                raise ValueError('duplicate or invalid Trial/Slot binding')
        elif trial_id is not None and self.bindings.get(trial_id) != slot_id:
            raise ValueError('unknown or mismatched Trial/Slot')
        if event_type == 'reward' and (slot_id is None or slot_id in self.scored):
            raise ValueError('duplicate or unbound Reward')
        row = dict(sequence=self.sequence, cohort_id=self.cohort_id, slot_id=slot_id,
                   trial_id=trial_id, request_id=request_id, event_type=event_type,
                   timestamp=time.time(), status=status, trace_reference=trace_reference,
                   previous_hash=self.previous_hash, data=data)
        row['event_hash'] = digest(row)
        try:
            self.file.write(json.dumps(row, ensure_ascii=False, separators=(',', ':')) + '\n')
            self.file.flush()
            os.fsync(self.file.fileno())
        except BaseException:
            self.failed = True
            raise
        self.sequence += 1
        self.previous_hash = row['event_hash']
        if event_type == 'trial_registered':
            self.bindings[trial_id] = slot_id
        if event_type == 'reward':
            self.scored.add(slot_id)
        return row

    def close(self):
        self.file.close()


def inspect(path, expected_slots=()):
    """Return the verified prefix and unfinished mappings; never opens for write."""
    rows, bindings, completed, anomalies = [], {}, set(), []
    previous = None
    with Path(path).open('rb') as handle:
        for sequence, line in enumerate(handle):
            try:
                if not line.endswith(b'\n'):
                    raise ValueError('partial ledger tail')
                row = json.loads(line)
                actual = row.pop('event_hash')
                if row['sequence'] != sequence or row['previous_hash'] != previous or digest(row) != actual:
                    raise ValueError('invalid hash chain')
                row['event_hash'] = actual
                if row['event_type'] == 'trial_registered':
                    if row['trial_id'] in bindings or row['slot_id'] in bindings.values():
                        raise ValueError('duplicate mapping')
                    bindings[row['trial_id']] = row['slot_id']
                elif row['trial_id'] is not None and bindings.get(row['trial_id']) != row['slot_id']:
                    raise ValueError('unknown mapping')
                if row['event_type'] == 'reward':
                    if row['slot_id'] in completed:
                        raise ValueError('duplicate reward')
                    completed.add(row['slot_id'])
                if row['event_type'] == 'integrity_failure':
                    anomalies.append({'sequence': sequence, 'trial_id': row['trial_id']})
                rows.append(row)
                previous = actual
            except (ValueError, KeyError, TypeError) as exc:
                anomalies.append({'sequence': sequence, 'error': str(exc)})
                break
    return {'valid': not anomalies, 'verified_events': len(rows), 'last_valid_event': rows[-1] if rows else None,
            'bindings': bindings, 'completed_slots': sorted(completed),
            'unfinished_trials': sorted(t for t, s in bindings.items() if s not in completed),
            'missing_result_slots': sorted(set(expected_slots) - completed), 'integrity_anomalies': anomalies}

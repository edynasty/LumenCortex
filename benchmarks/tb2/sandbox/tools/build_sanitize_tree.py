"""Generator for ``sanitize-d6987af-tree.json`` (DIG-31, OD-DIG22-2; run once for LIVE-19).

Input is a repository that contains commit ``d6987af`` taken from the fixed official
sanitize-git-repo image (never the Agent's ``.git``). The tree is read with ``git ls-tree``
from that commit object, so the work tree of the input repository is not consulted.

Usage: python -I -B build_sanitize_tree.py REPOSITORY OUTPUT
"""
import hashlib
import json
import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from verifier_integrity import SANITIZE_COMMIT  # noqa: E402

KINDS = {'100644': 'blob', '100755': 'blob', '120000': 'symlink', '160000': 'gitlink'}


def tree(repository):
    raw = subprocess.run(['git', '-C', str(repository), '-c', 'core.hooksPath=/dev/null', 'ls-tree', '-r', '-z',
                          '--full-tree', SANITIZE_COMMIT], capture_output=True, check=True).stdout
    entries = {}
    for row in raw.split(b'\0'):
        if not row:
            continue
        meta, path = row.split(b'\t', 1)
        mode, _, blob = meta.decode().split()
        if mode not in KINDS:
            raise SystemExit('unsupported tree mode ' + mode)
        entries[path.decode('utf-8', 'surrogateescape')] = [KINDS[mode], blob]
    body = json.dumps(entries, sort_keys=True, separators=(',', ':')).encode()
    return {'schema': 'lc-tb2-dig-sanitize-tree/1', 'commit': SANITIZE_COMMIT, 'entries': entries,
            'entries_sha256': hashlib.sha256(body).hexdigest()}


if __name__ == '__main__':
    Path(sys.argv[2]).write_text(json.dumps(tree(sys.argv[1]), sort_keys=True, separators=(',', ':')) + '\n')

#!/usr/bin/env python3
"""External behavioral verifier for S1-07 (strictly outside agent workspace)."""
import importlib.util
import os
import sys

def load_module(ws_dir: str, rel_path: str, name: str):
    p = os.path.join(ws_dir, rel_path)
    if not os.path.isfile(p):
        raise AssertionError(f"missing expected module: {rel_path}")
    spec = importlib.util.spec_from_file_location(name, p)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod

def main():
    if len(sys.argv) != 2:
        print("usage: verifier.py <workspace_dir>", file=sys.stderr)
        sys.exit(2)
    ws = os.path.abspath(sys.argv[1])
    import tempfile
    mod = load_module(ws, 'src/events.py', 'events')
    with tempfile.TemporaryDirectory() as td:
        p = os.path.join(td, 'e.json')
        with open(p, 'w', encoding='utf-8') as f:
            f.write('[{"meta":{"account_id":"a1"}},{"account_id":"a2"},{"meta":{"account_id":"a3"}}]')
        assert mod.extract_account_ids(p) == ['a1', 'a2', 'a3']

    print("VERIFIER_PASS:S1-07")

if __name__ == "__main__":
    main()

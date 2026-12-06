#!/usr/bin/env python3
"""External behavioral verifier for S1-01 (strictly outside agent workspace)."""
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
    mod = load_module(ws, 'src/ledger.py', 'ledger')
    with tempfile.TemporaryDirectory() as td:
        p1 = os.path.join(td, 'bom.csv')
        with open(p1, 'wb') as f:
            f.write(b'\xef\xbb\xbfaccount_id,balance_cents\nalpha,991\nbeta,-42\n')
        assert mod.load_accounts(p1) == {'alpha': 991, 'beta': -42}, 'BOM csv failed'
        p2 = os.path.join(td, 'plain.csv')
        with open(p2, 'w', encoding='utf-8') as f:
            f.write('account_id,balance_cents\ngamma,0\n')
        assert mod.load_accounts(p2) == {'gamma': 0}, 'plain csv failed'

    print("VERIFIER_PASS:S1-01")

if __name__ == "__main__":
    main()

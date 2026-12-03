#!/usr/bin/env python3
"""External behavioral verifier for S1-19 (strictly outside agent workspace)."""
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
    import sqlite3
    mod = load_module(ws, 'src/search.py', 'search')
    c = sqlite3.connect(':memory:')
    c.execute('CREATE TABLE docs (name TEXT)')
    c.executemany('INSERT INTO docs VALUES (?)', [
        ('50%_off',), ('500_off',), ('50%Xoff',), ('a\\b_1',), ('a\\bX1',)
    ])
    assert mod.find_by_prefix(c, '50%_') == ['50%_off']
    assert mod.find_by_prefix(c, 'a\\b_') == ['a\\b_1']

    print("VERIFIER_PASS:S1-19")

if __name__ == "__main__":
    main()

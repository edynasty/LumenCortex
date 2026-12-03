#!/usr/bin/env python3
"""External behavioral verifier for S1-12 (strictly outside agent workspace)."""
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
    mod = load_module(ws, 'src/pager.py', 'pager')
    chain = {
        None: {'items': ['a'], 'next_cursor': 'tok_1'},
        'tok_1': {'items': ['b', 'c'], 'next_cursor': 'tok_2'},
        'tok_2': {'items': [], 'next_cursor': 'tok_3'},
        'tok_3': {'items': ['d'], 'next_cursor': None},
    }
    seen = []
    def fetch(cursor=None):
        seen.append(cursor)
        return chain[cursor]
    assert mod.collect_all(fetch) == ['a', 'b', 'c', 'd']
    assert seen == [None, 'tok_1', 'tok_2', 'tok_3']

    print("VERIFIER_PASS:S1-12")

if __name__ == "__main__":
    main()

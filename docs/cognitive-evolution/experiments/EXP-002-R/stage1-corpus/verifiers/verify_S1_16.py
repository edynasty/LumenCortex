#!/usr/bin/env python3
"""External behavioral verifier for S1-16 (strictly outside agent workspace)."""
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
    mod = load_module(ws, 'src/cron.py', 'cron')
    assert mod.expand_minutes('*/15') == [0, 15, 30, 45]
    assert mod.expand_minutes('5-8,58-59') == [5, 6, 7, 8, 58, 59]
    assert mod.expand_minutes('10-20/5,0') == [0, 10, 15, 20]

    print("VERIFIER_PASS:S1-16")

if __name__ == "__main__":
    main()

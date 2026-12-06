#!/usr/bin/env python3
"""External behavioral verifier for S1-10 (strictly outside agent workspace)."""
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
    mod = load_module(ws, 'src/kv.py', 'kv')
    res = mod.parse_kv('country = NO\nmode = off\nflag = on\nenabled = true\ndebug = false\n')
    assert res == {'country': 'NO', 'mode': 'off', 'flag': 'on', 'enabled': True, 'debug': False}, f'got {res}'
    assert type(res['country']) is str and type(res['enabled']) is bool and type(res['debug']) is bool

    print("VERIFIER_PASS:S1-10")

if __name__ == "__main__":
    main()

#!/usr/bin/env python3
"""External behavioral verifier for S1-13 (strictly outside agent workspace)."""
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
    import hashlib, json
    mod = load_module(ws, 'src/digest.py', 'digest')
    obj = {'z': [1, 2], 'a': {'y': True, 'x': None}}
    want = 'sha256:' + hashlib.sha256(json.dumps(obj, sort_keys=True, separators=(',', ':')).encode('utf-8')).hexdigest()
    assert mod.canonical_digest(obj) == want

    print("VERIFIER_PASS:S1-13")

if __name__ == "__main__":
    main()

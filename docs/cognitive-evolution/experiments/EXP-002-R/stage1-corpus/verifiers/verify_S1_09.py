#!/usr/bin/env python3
"""External behavioral verifier for S1-09 (strictly outside agent workspace)."""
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
    import hashlib, hmac
    mod = load_module(ws, 'src/signer.py', 'signer')
    s1 = mod.sign_request('sec', 'post', '/pay', {'z': '9', 'a': '1', 'm': '5'})
    s2 = mod.sign_request('sec', 'POST', '/pay', {'a': '1', 'm': '5', 'z': '9'})
    expected = hmac.new(b'sec', b'POST\n/pay\na=1&m=5&z=9', hashlib.sha256).hexdigest()
    assert s1 == s2 == expected, f'got {s1} vs {expected}'

    print("VERIFIER_PASS:S1-09")

if __name__ == "__main__":
    main()

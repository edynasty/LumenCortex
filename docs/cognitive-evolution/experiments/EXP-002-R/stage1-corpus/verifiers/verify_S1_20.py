#!/usr/bin/env python3
"""External behavioral verifier for S1-20 (strictly outside agent workspace)."""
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
    import hashlib
    mod = load_module(ws, 'src/merkle.py', 'merkle')
    h_a = hashlib.sha256(b'\x00' + b'a').digest()
    h_b = hashlib.sha256(b'\x00' + b'b').digest()
    want_two = hashlib.sha256(b'\x01' + h_a + h_b).digest()
    assert mod.merkle_root([b'a', b'b']) == want_two
    assert mod.merkle_root([h_a + h_b]) != want_two
    assert mod.merkle_root([b'only']) == hashlib.sha256(b'\x00only').digest()

    print("VERIFIER_PASS:S1-20")

if __name__ == "__main__":
    main()

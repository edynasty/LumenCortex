#!/usr/bin/env python3
"""External behavioral verifier for S1-17 (strictly outside agent workspace)."""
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
    mod = load_module(ws, 'src/lru.py', 'lru')
    c = mod.LRUCache(2)
    c.put('k1', 1); c.put('k2', 2); c.put('k1', 11); c.put('k3', 3)
    assert c.get('k2') is None and c.get('k1') == 11 and c.get('k3') == 3
    c.put('k4', 4)
    assert c.get('k1') is None and c.get('k3') == 3 and c.get('k4') == 4

    print("VERIFIER_PASS:S1-17")

if __name__ == "__main__":
    main()

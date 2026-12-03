#!/usr/bin/env python3
"""External behavioral verifier for S1-11 (strictly outside agent workspace)."""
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
    mod = load_module(ws, 'src/cache_cfg.py', 'cache_cfg')
    assert abs(mod.read_ttl_seconds('[storage.cache]\nttl_ms = 1500\n') - 1.5) < 1e-9
    assert abs(mod.read_ttl_seconds('[storage.cache]\nttl_ms = 250\n') - 0.25) < 1e-9

    print("VERIFIER_PASS:S1-11")

if __name__ == "__main__":
    main()

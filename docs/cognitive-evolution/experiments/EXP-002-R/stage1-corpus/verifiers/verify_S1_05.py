#!/usr/bin/env python3
"""External behavioral verifier for S1-05 (strictly outside agent workspace)."""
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
    mod = load_module(ws, 'src/safe_path.py', 'safe_path')
    assert mod.is_within_root('/srv/app', '.') is True
    assert mod.is_within_root('/srv/app', 'nested/a..b.txt') is True
    assert mod.is_within_root('/srv/app', '/srv/app_shadow/x') is False
    assert mod.is_within_root('/srv/app', '../app2/x') is False
    assert mod.is_within_root('/srv/app', 'sub/../ok.txt') is True

    print("VERIFIER_PASS:S1-05")

if __name__ == "__main__":
    main()

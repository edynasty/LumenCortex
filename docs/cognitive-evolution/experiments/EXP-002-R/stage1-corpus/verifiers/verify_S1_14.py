#!/usr/bin/env python3
"""External behavioral verifier for S1-14 (strictly outside agent workspace)."""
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
    mod = load_module(ws, 'src/retry.py', 'retry')
    assert mod.backoff_delay(0, 1.0, 5.0) == 1.0
    assert mod.backoff_delay(2, 1.0, 5.0) == 4.0
    assert mod.backoff_delay(5, 1.0, 5.0) == 5.0
    assert mod.backoff_delay(10, 0.25, 3.0) == 3.0
    try:
        mod.backoff_delay(-1, 0.5, 10.0)
        raise AssertionError('negative attempt did not raise ValueError')
    except ValueError:
        pass

    print("VERIFIER_PASS:S1-14")

if __name__ == "__main__":
    main()

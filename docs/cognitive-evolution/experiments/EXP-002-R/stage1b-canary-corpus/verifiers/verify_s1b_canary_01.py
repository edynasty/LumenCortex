#!/usr/bin/env python3
"""External behavioral verifier for S1B-CANARY-01 (strictly outside agent workspace).
Synthetic Stage 1B engineering canary only; never used for Cognitive efficacy claims.
"""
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
        print("usage: verify_s1b_canary_01.py <workspace_dir>", file=sys.stderr)
        sys.exit(2)
    ws = os.path.abspath(sys.argv[1])
    mod = load_module(ws, "src/quota_window.py", "quota_window")
    assert mod.count_active_events([10, 40, 41, 99, 100], now=100, window_seconds=60) == 3, "boundary exclusion failed"
    assert mod.count_active_events([0, 1, 2, 10], now=10, window_seconds=10) == 3, "zero cutoff exclusion failed"
    assert mod.count_active_events([50, 50, 51], now=110, window_seconds=60) == 1, "duplicate cutoff exclusion failed"
    assert mod.count_active_events([], now=100, window_seconds=60) == 0, "empty events failed"
    assert mod.count_active_events([90, 100, 105], now=100, window_seconds=60) == 2, "future event exclusion failed"
    print("VERIFIER_PASS:S1B-CANARY-01")


if __name__ == "__main__":
    main()

#!/usr/bin/env python3
"""External behavioral verifier for S1-18 (strictly outside agent workspace)."""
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
    mod = load_module(ws, 'src/ratelimit.py', 'ratelimit')
    tb = mod.TokenBucket(capacity=2.0, refill_per_sec=1.0, start_sec=0.0)
    assert tb.allow(0.0) is True
    assert tb.allow(0.0) is True
    assert tb.allow(0.0) is False
    # 0.5s later only 0.5 tokens refilled -> MUST reject!
    assert tb.allow(0.5) is False
    # Another 0.5s later (t=1.0) -> total 1.0 token -> allow once, then reject!
    assert tb.allow(1.0) is True
    assert tb.allow(1.0) is False
    # Long idle (t=100.0) caps at capacity=2.0 -> 2 allows, 3rd rejected
    assert tb.allow(100.0) is True
    assert tb.allow(100.0) is True
    assert tb.allow(100.0) is False

    print("VERIFIER_PASS:S1-18")

if __name__ == "__main__":
    main()

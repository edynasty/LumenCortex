#!/usr/bin/env python3
"""External behavioral verifier for S1-06 (strictly outside agent workspace)."""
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
    from datetime import datetime, timezone
    mod = load_module(ws, 'src/schedule.py', 'schedule')
    now = datetime(2026, 12, 3, 12, 0, 0, tzinfo=timezone.utc)
    assert mod.is_expired('2026-12-03T11:59:59', now) is True
    assert mod.is_expired('2026-12-03T12:00:01Z', now) is False
    # 19:00+08:00 == 11:00 UTC -> expired!
    assert mod.is_expired('2026-12-03T19:00:00+08:00', now) is True
    # 08:00-05:00 == 13:00 UTC -> NOT expired!
    assert mod.is_expired('2026-12-03T08:00:00-05:00', now) is False

    print("VERIFIER_PASS:S1-06")

if __name__ == "__main__":
    main()

#!/usr/bin/env python3
"""External behavioral verifier for S1-08 (strictly outside agent workspace)."""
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
    import threading
    mod = load_module(ws, 'src/bank.py', 'bank')
    a, b = mod.Account('acct_1', 1000), mod.Account('acct_2', 1000)
    # Confirm locks are actually used by holding a.lock briefly on a helper check
    assert hasattr(a, 'lock') and hasattr(b, 'lock')
    # Verify transfer respects account locks (cannot complete while a.lock is held)
    done = threading.Event()
    with a.lock:
        t = threading.Thread(target=lambda: (mod.transfer(b, a, 1), done.set()), daemon=True)
        t.start()
        assert not done.wait(timeout=0.05), 'transfer bypassed account lock!'
    t.join(timeout=1.0)
    assert done.is_set()
    # Now stress opposite directions concurrently
    threads = []
    for _ in range(8):
        threads.append(threading.Thread(target=mod.transfer, args=(a, b, 10), daemon=True))
        threads.append(threading.Thread(target=mod.transfer, args=(b, a, 10), daemon=True))
    for th in threads:
        th.start()
    for th in threads:
        th.join(timeout=2.0)
        assert not th.is_alive(), 'deadlock under concurrent transfers'
    assert a.balance + b.balance == 2000

    print("VERIFIER_PASS:S1-08")

if __name__ == "__main__":
    main()

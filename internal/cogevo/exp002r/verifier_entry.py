"""Trusted adapter for the frozen, hash-checked Stage 1 behavioral scripts.

Only the normal frozen verifier's explicit task verdict or a behavioral assertion /
exception in the submitted workspace is scored. Unexpected judge, startup, and
termination failures are not silently converted into a wrong model answer.
"""
import os
import runpy
import sys

script, workspace, task = sys.argv[1:4]
script = os.path.realpath(script)
workspace = os.path.realpath(workspace) + os.sep
expected = "VERIFIER_PASS:" + task
sys.argv = [script, workspace]

# The frozen script's global print is intercepted only for its explicit terminal verdict.
# Workspace stdout is not this channel. A normal return without the verdict remains UNKNOWN.
verdict_count = 0


def record_verdict(*args, **kwargs):
    global verdict_count
    if not kwargs and args == (expected,) and os.path.realpath(sys._getframe(1).f_code.co_filename) == script:
        verdict_count += 1


try:
    runpy.run_path(script, init_globals={"print": record_verdict}, run_name="__main__")
except SystemExit:
    os._exit(42)  # No normal return from the oracle; includes an explicit exit(0).
except (OSError, MemoryError, KeyboardInterrupt, GeneratorExit):
    os._exit(41)  # System/resource failures are not behavioral assertions.
except Exception as exc:
    trace = exc.__traceback__
    in_submission = isinstance(exc, SyntaxError) and bool(exc.filename) and os.path.realpath(exc.filename).startswith(workspace)
    judge_asserted = False
    while trace is not None:
        location = os.path.realpath(trace.tb_frame.f_code.co_filename)
        if location.startswith(workspace):
            in_submission = True
        if trace.tb_next is None and location == script and isinstance(exc, AssertionError):
            judge_asserted = True
        trace = trace.tb_next
    if in_submission or judge_asserted:
        print("VERIFIER_FAIL:" + task, flush=True)
        os._exit(40)
    os._exit(41)
if verdict_count != 1:
    os._exit(42)
print(expected, flush=True)
os._exit(43)  # A bare exit(0) never proves a completed trusted verdict.

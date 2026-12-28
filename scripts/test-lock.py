"""Run a gate under an exclusive checkout lock shared by its workers (Darwin/Linux)."""

import fcntl
import json
import os
import shlex
import subprocess
import sys
import time


root, shell, script, *args = sys.argv[1:]
wait = "--wait-lock" in args
if wait and "--no-lock" in args:
    sys.exit("test.sh: --wait-lock and --no-lock are mutually exclusive")


def acquire():
    # Linked worktrees have distinct git dirs. Outside Git (disposable runner
    # fixtures), keep the inode inside the disposable module instead.
    worktree = subprocess.run(
        ["git", "-C", root, "rev-parse", "--absolute-git-dir"], capture_output=True, text=True
    )
    if worktree.returncode and os.path.exists(os.path.join(root, ".git")):
        sys.exit(worktree.stderr.strip())
    lock_dir = worktree.stdout.rstrip("\n") if not worktree.returncode else root
    fd = os.open(os.path.join(lock_dir, ".lcx-test.lock"), os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o600)
    # Keep the same open file description across forks and execs. If the shell
    # dies, a surviving worker still holds the gate until the last close. Never
    # unlink the inode: queued waiters and newcomers must lock the same file.
    try:
        fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
    except BlockingIOError:
        try:
            info = json.loads(os.pread(fd, 65536, 0))
            age = max(0, int(time.time()) - info["started_at"])
            owner = f'pid={info["pid"]} age={age}s argv={info["argv"]}'
        except (ValueError, KeyError, TypeError):
            owner = "holder starting"
        print(f"test.sh: active gate ({owner})", file=sys.stderr)
        if not wait:
            sys.exit("test.sh: use --wait-lock to queue behind it")
        fcntl.flock(fd, fcntl.LOCK_EX)

    metadata = json.dumps(dict(pid=os.getpid(), started_at=int(time.time()),
                               argv=" ".join(map(shlex.quote, [script, *args])))).encode()
    os.ftruncate(fd, 0)
    os.write(fd, metadata)
    os.set_inheritable(fd, True)


if not any(arg in args for arg in ("--no-lock", "-h", "--help")):
    acquire()
# Keep the gate's original PID, process group and exit status. Re-enter once.
os.execvp(shell, [shell, script, "--no-lock", *[a for a in args if a not in ("--no-lock", "--wait-lock")]])

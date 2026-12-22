"""One-shot procfs reader. Only its JSON success payload can contain restart environments."""
import errno
import json
import os
from pathlib import Path
import signal
import sys


class InventoryError(Exception):
    pass


def sockets(proc):
    found = {}
    for family in ("tcp", "tcp6"):
        try:
            lines = (proc / "1/net" / family).read_text().splitlines()
        except FileNotFoundError:
            if family == "tcp6" and not (proc / "sys/net/ipv6").exists():
                continue
            raise
        if not lines or "local_address" not in lines[0] or "inode" not in lines[0]:
            raise InventoryError("socket_table_invalid")
        for line in lines[1:]:
            fields = line.split()
            if fields[3] != "0A":
                continue
            address, port = fields[1].split(":")
            inode = int(fields[9])
            if inode <= 0 or inode in found:
                raise InventoryError("socket_inode_ambiguous")
            found[inode] = (family, address, int(port, 16), inode)
    return found


def argv(path):
    args = [os.fsdecode(item) for item in (path / "cmdline").read_bytes().rstrip(b"\0").split(b"\0")]
    # A native reader sees binfmt's interpreter and guest binary before the
    # original argv[0]. Never restart Rosetta itself or duplicate the guest name.
    if args[0] == "/run/rosetta/rosetta" and os.readlink(path / "exe") == args[0]:
        if len(args) < 3 or not args[1].startswith("/"):
            raise InventoryError("ambiguous_emulated_argv")
        return args[2:]
    return args


def identity(path):
    # comm can contain both spaces and parentheses. Field 22 is the process start time.
    stat = (path / "stat").read_bytes().rsplit(b") ", 1)[1].split()
    return int(stat[1]), int(stat[19])


def inventory(proc, *, restart):
    listening = sockets(proc)
    held, witnesses = {}, {}
    counts = dict(pids=0, fds=0, metadata=0, environments=0)
    for d in proc.iterdir() if listening else ():
        if not d.name.isdecimal():
            continue
        pid = int(d.name)
        counts["pids"] += 1
        try:
            for fd in (d / "fd").iterdir():
                counts["fds"] += 1
                try:
                    target = os.readlink(fd)
                except FileNotFoundError:
                    continue
                if not target.startswith("socket:[") or not target.endswith("]"):
                    continue
                ino = int(target[8:-1])
                if ino in listening:
                    held.setdefault(pid, set()).add(ino)
                    witnesses[pid, ino] = fd
        except (FileNotFoundError, ProcessLookupError):
            continue

    processes, services, excluded, identities = {}, {}, [], {}

    def process(pid):
        if pid not in processes:
            d = proc / str(pid)
            identities[pid] = identity(d)
            status = dict(line.split(":", 1) for line in (d / "status").read_text(errors="replace").splitlines()
                          if ":" in line)
            uid = list(map(int, status["Uid"].split()))
            gid = list(map(int, status["Gid"].split()))
            if uid[0] != uid[1] or gid[0] != gid[1] or int(status["PPid"]) != identities[pid][0]:
                raise InventoryError("ambiguous_process_identity")
            processes[pid] = dict(pid=pid, ppid=identities[pid][0], uid=uid[0], gid=gid[0],
                                  exe=os.readlink(d / "exe"), cwd=os.readlink(d / "cwd"), argv=argv(d))
            counts["metadata"] += 1
        return processes[pid]

    if restart:
        for pid, inodes in held.items():
            node = process(pid)
            seen = {pid}
            while node["ppid"] > 1:
                parent = node["ppid"]
                if parent in seen:
                    raise InventoryError("unstable_process_tree")
                if parent not in held and argv(proc / str(parent)) != node["argv"]:
                    break
                seen.add(parent)
                node = process(parent)
            exe = node["exe"]
            if not exe or exe.endswith(" (deleted)") or not node["argv"][0]:
                raise InventoryError("unrelaunchable_identity")
            if exe == "/lc-trusted-keepalive" or exe.startswith("/tmp/lcx/"):
                excluded.append(pid)
                continue
            if node["pid"] == 1:
                raise InventoryError("unexpected_pid_one_listener")
            services.setdefault(node["pid"], set()).update(listening[i][2] for i in inodes)

    roots = []
    for pid, ports in sorted(services.items()):
        try:
            raw = (proc / str(pid) / "environ").read_bytes()
        except PermissionError:
            raise InventoryError("root_environ_denied") from None
        env = dict(os.fsdecode(item).split("=", 1) for item in raw.split(b"\0") if b"=" in item)
        roots.append(dict(processes[pid], env=env, ports=sorted(ports)))
        counts["environments"] += 1

    if any(identity(proc / str(pid)) != value for pid, value in identities.items()):
        raise InventoryError("process_identity_changed")
    if any(os.readlink(fd) != "socket:[%d]" % ino for (_, ino), fd in witnesses.items()):
        raise InventoryError("holder_changed")
    if sockets(proc) != listening:
        raise InventoryError("socket_table_changed")
    owned = {i for inodes in held.values() for i in inodes}
    return {"holders": [dict(processes.get(pid, {"pid": pid}), ports=sorted({listening[i][2] for i in inodes}),
                             sockets=[listening[i] for i in sorted(inodes)]) for pid, inodes in sorted(held.items())],
            "unowned": [listening[i] for i in sorted(listening.keys() - owned)],
            "excluded_holders": sorted(excluded), "services": roots, "counts": counts}


def main():
    signal.alarm(25)  # Also bound the one-shot container if its Docker client disappears.
    for attempt in range(2):
        try:
            result = inventory(Path("/proc"), restart=sys.argv[1] == "restart")
            print(json.dumps(result))
            return 0
        except (OSError, InventoryError, ValueError, KeyError, IndexError) as exc:
            reason = str(exc) if isinstance(exc, InventoryError) else type(exc).__name__
            transient = (getattr(exc, "errno", None) in (errno.ENOENT, errno.ESRCH)
                         or reason in ("holder_changed", "process_identity_changed", "socket_table_changed"))
            if attempt or not transient:
                print(json.dumps({"error": reason, "errno": getattr(exc, "errno", None)}))
                return 1


if __name__ == "__main__":
    sys.exit(main())

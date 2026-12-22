"""Host side of every non-DIG container -> host download (Stage C N1 evidence boundary).

``docker cp`` reproduces what the container wrote: symlinks to arbitrary host paths, FIFOs, sockets, and
files whose names collide with records LC already wrote on the host (``entry-provenance.json``,
``MODEL_USAGE_LEDGER.jsonl``, ``stagec.json``, ...). Host code reads these trees afterwards (the adapter's
``result.json``/``exit.txt``, Harbor's ``trajectory.json``, evidence exporters), so a link would make LC read
or report a host file and a FIFO would block the event loop.

A download therefore lands in a fresh LC-private staging directory and is merged into the Harbor target
through directory fds without following any link: regular files are hard-linked in (``link`` never replaces
an existing name), real directories are recreated, and everything else (links, FIFOs, sockets, devices, a
name the target already holds) is recorded with its lstat facts and dropped. Nothing is ever written through
a container-supplied name, and no existing host file is overwritten.
"""
import hashlib
import os
import stat

DIRECTORY = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | getattr(os, 'O_CLOEXEC', 0)
READ = os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | getattr(os, 'O_CLOEXEC', 0)
KINDS = ((stat.S_ISLNK, 'symlink'), (stat.S_ISFIFO, 'fifo'), (stat.S_ISSOCK, 'socket'),
         (stat.S_ISCHR, 'char-device'), (stat.S_ISBLK, 'block-device'))


def _kind(mode):
    return next((name for test, name in KINDS if test(mode)), 'unknown')


def _sha256(dir_fd, name):
    fd = os.open(name, READ, dir_fd=dir_fd)
    with os.fdopen(fd, 'rb') as handle:
        if not stat.S_ISREG(os.fstat(handle.fileno()).st_mode):
            return None
        digest = hashlib.sha256()
        for chunk in iter(lambda: handle.read(1 << 20), b''):
            digest.update(chunk)
        return digest.hexdigest()


def merge(staging, target):
    """Merge the staged download tree into ``target`` (created if absent); returns the transfer record."""
    os.makedirs(target, exist_ok=True)
    record = {'target': str(target), 'merged_files': 0, 'rejected': []}
    source_fd, target_fd = os.open(staging, DIRECTORY), os.open(target, DIRECTORY)
    try:
        _merge(source_fd, target_fd, '', record)
    finally:
        os.close(source_fd)
        os.close(target_fd)
    return record


def _merge(source_fd, target_fd, prefix, record):
    for name in sorted(os.listdir(source_fd)):
        path = prefix + name
        info = os.stat(name, dir_fd=source_fd, follow_symlinks=False)
        if stat.S_ISDIR(info.st_mode):
            try:
                os.mkdir(name, 0o755, dir_fd=target_fd)
            except FileExistsError:
                pass
            try:
                child_target = os.open(name, DIRECTORY, dir_fd=target_fd)
            except OSError:
                record['rejected'].append({'path': path, 'type': 'dir',
                                           'reason': 'target name exists and is not a real directory'})
                continue
            child_source = os.open(name, DIRECTORY, dir_fd=source_fd)
            try:
                _merge(child_source, child_target, path + '/', record)
            finally:
                os.close(child_source)
                os.close(child_target)
        elif stat.S_ISREG(info.st_mode):
            try:
                os.link(name, name, src_dir_fd=source_fd, dst_dir_fd=target_fd)
                record['merged_files'] += 1
            except FileExistsError:
                record['rejected'].append({'path': path, 'type': 'file', 'size': info.st_size,
                                           'sha256': _sha256(source_fd, name),
                                           'reason': 'target name already exists; host copy kept'})
        else:
            entry = {'path': path, 'type': _kind(info.st_mode), 'reason': 'not a regular file or directory'}
            if stat.S_ISLNK(info.st_mode):
                entry['link_to'] = os.readlink(name, dir_fd=source_fd)
            record['rejected'].append(entry)

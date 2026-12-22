"""Bounded Host control for one Helper and one independent Monitor stream."""
import asyncio
import json
import time

from verifier_observability import TOKEN

SCHEMA = 'tb2-verifier-probe/v1'


def _unique(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise ValueError('duplicate control field')
        result[key] = value
    return result


async def frame(reader):
    raw = await reader.readline()
    if not raw.endswith(b'\n') or len(raw) > 2048:
        raise ValueError('missing or oversized control frame')
    value = json.loads(raw, object_pairs_hook=_unique, parse_constant=lambda _: None)
    if not isinstance(value, dict):
        raise ValueError('control frame must be an object')
    return value


async def send(writer, message):
    writer.write(json.dumps(message, separators=(',', ':')).encode() + b'\n')
    await writer.drain()


async def _read_stderr(reader):
    data = bytearray()
    while chunk := await reader.read(4096):
        data.extend(chunk)
        if len(data) > 8192:
            raise ValueError('Helper stderr limit exceeded')
    return bytes(data)


async def run_probe(start, worker, monitor, before, after, abort, seen, *, digest, image, deadline,
                    verify_worker=None, on_result=None):
    """Only Host-owned dedicated streams. Captures proof before releasing the FD.

    `worker` provides distinct stdin/stdout/stderr and a wait() tied to the
    actual process. `monitor.stop()` must return only after drain, EOF and
    verified exit. Neither stream is inherited from the task container.
    """
    probe = start['probe_id']
    if not isinstance(probe, str) or not TOKEN.fullmatch(probe) or probe in seen:
        async with asyncio.timeout(5):
            await abort()
        raise ValueError('invalid/repeated Probe ID')
    seen.add(probe)
    order, records = {}, []
    identity = {'schema': SCHEMA, **{k: start[k] for k in ('run_id', 'probe_id', 'phase')}}
    stderr_task = asyncio.create_task(_read_stderr(worker.stderr))

    def stamp(label):
        order[label] = time.monotonic_ns()

    async def receive(kind, fields):
        row = await frame(worker.stdout)
        if (set(row) != {*identity, 'kind', *fields} or row['kind'] != kind
                or any(row[k] != v for k, v in identity.items())):
            raise ValueError('mismatched or out-of-order Helper receipt: ' + kind)
        records.append(row)
        return row

    async def control(kind):
        await send(worker.stdin, {'kind': kind, 'probe_id': probe})

    try:
        async with asyncio.timeout_at(deadline):
            await monitor.ready(probe)
            stamp('ready')
            await send(worker.stdin, start)
            ready = await receive('READY', {'binary_sha256', 'image_digest'})
            if (ready['binary_sha256'], ready['image_digest']) != (digest, image):
                raise ValueError('Helper identity mismatch')
            tuple_keys = ('operation', 'source_ip', 'destination_ip', 'source_port', 'destination_port')
            reserved = await receive('RESERVED', {*tuple_keys, 'address_family', 'socket_identity'})
            for key in tuple_keys:
                if type(reserved[key]) is not type(start[key]) or reserved[key] != start[key]:
                    raise ValueError('different reserved tuple')
            socket_id = reserved['socket_identity']
            if not isinstance(socket_id, str) or not socket_id:
                raise ValueError('missing socket identity')
            stamp('reserved')
            await monitor.arm(probe)
            stamp('armed')
            pre = await before()
            stamp('before')
            if verify_worker is not None:
                await verify_worker()
            stamp('go')
            await control('GO')
            fields = {'bytes_sent', 'bytes_received', 'errno', 'connected', 'response_received', 'result',
                      'socket_held', 'socket_identity', 'started_unix_ns', 'ended_unix_ns', 'syscall'}
            udp = start['operation'] == 'dns_udp'
            fields.update({'dns_txid', 'query_sha256'} if udp else {'initial_errno', 'tcp_state'})
            # UDP peer is present only when recvfrom returned a datagram.
            row = await frame(worker.stdout)
            if udp and row.get('response_received') is True:
                fields.add('peer_matches')
            if (set(row) != {*identity, 'kind', *fields} or row['kind'] != 'RESULT'
                    or any(row[k] != v for k, v in identity.items())
                    or row['socket_identity'] != socket_id or row['socket_held'] is not True):
                raise ValueError('invalid RESULT or released socket')
            records.append(row)
            if on_result is not None:
                on_result(row)
            stamp('result')
            stamp('stop')
            monitor_result = await monitor.stop(probe)
            stamp('eof')
            if (monitor_result.get('drained') is not True or monitor_result.get('eof') is not True
                    or type(monitor_result.get('exit_code')) is not int or monitor_result['exit_code'] != 0):
                raise ValueError('Monitor did not drain and exit')
            post = await after()
            stamp('after')
            stamp('release')
            await control('RELEASE')
            released = await receive('RELEASED', {'socket_identity'})
            if released['socket_identity'] != socket_id:
                raise ValueError('release identity mismatch')
            stamp('released')
            worker.stdin.close()
            if await worker.stdout.read(1) != b'':
                raise ValueError('trailing Helper stdout')
            stderr = await stderr_task
            code = await worker.wait()
            if type(code) is not int or code != 0 or stderr:
                raise ValueError('unsuccessful Helper exit or unexpected stderr')
            stamp('helper_eof')
            return {'records': records, 'host_order': order, 'before': pre, 'after': post,
                    'monitor': monitor_result, 'stdout_eof': True, 'stderr_eof': True, 'exit_code': code}
    except BaseException as exc:
        stderr_task.cancel()
        await asyncio.gather(stderr_task, return_exceptions=True)
        try:
            async with asyncio.timeout(5):
                await abort()
        except Exception as cleanup:
            if isinstance(exc, Exception):
                raise
            raise exc from cleanup
        raise

"""Host-side Verifier evidence gate. No default live backend or target authority."""
import asyncio
import hashlib
import ipaddress
import re
import struct
from pathlib import Path

from verifier_policy import HEX64, PolicyBlocked, install_policy, snapshot, uint

OPERATIONS = {'dns_udp': ('dns', 'udp', 53, 0), 'dns_tcp': ('dns', 'tcp', 53, 1),
              'verifier_model_port': ('ports', 'verifier-model', 18180, 2),
              'verifier_registry_port': ('ports', 'verifier-registry', 18282, 2)}
TOKEN = re.compile('[0-9a-f]{32}')
DIGEST = re.compile('sha256:[0-9a-f]{64}')
HELPER = '/verifier-probe'
MAX_DATAGRAMS = 512
MAX_CAPTURE_BYTES = 2 * 1024 * 1024


def helper_spec(binary, digest, arch, image, guard_id, *, trusted_root):
    """Create-only contract. Caller must independently inspect actual execution."""
    path = Path(binary)
    root = Path(trusted_root).resolve(strict=True)
    if (not path.is_absolute() or not path.is_relative_to(root) or path.resolve(strict=True) != path
            or not path.is_file() or path.stat().st_mode & 0o022
            or not HEX64.fullmatch(guard_id) or not DIGEST.fullmatch(image)):
        raise ValueError('untrusted Helper path or identity')
    data = path.read_bytes()
    if hashlib.sha256(data).hexdigest() != digest:
        raise ValueError('Helper digest mismatch')
    if len(data) < 64 or data[:7] != b'\x7fELF\x02\x01\x01':
        raise ValueError('expected little-endian ELF64')
    etype, machine = struct.unpack_from('<HH', data, 16)
    phoff, = struct.unpack_from('<Q', data, 32)
    entsize, entries = struct.unpack_from('<HH', data, 54)
    if (etype != 2 or machine != {'amd64': 62, 'arm64': 183}.get(arch)
            or entsize != 56 or not entries or phoff < 64 or phoff + entsize * entries > len(data)):
        raise ValueError('Helper architecture/ELF mismatch')
    if any(struct.unpack_from('<I', data, phoff + i * entsize)[0] in (2, 3) for i in range(entries)):
        raise ValueError('dynamic Helper forbidden')
    return {'Image': image, 'Entrypoint': [HELPER], 'Cmd': [], 'User': '65532:65532',
            'Env': [], 'WorkingDir': '/', 'Tty': False, 'OpenStdin': True, 'StdinOnce': True,
            'AttachStdin': True, 'AttachStdout': True, 'AttachStderr': True,
            'HostConfig': {'NetworkMode': 'container:' + guard_id, 'ReadonlyRootfs': True,
                           'CapDrop': ['ALL'], 'CapAdd': [], 'SecurityOpt': ['no-new-privileges:true'],
                           'Privileged': False, 'PidMode': '', 'IpcMode': 'private',
                           'PortBindings': {}, 'PublishAllPorts': False, 'RestartPolicy': {'Name': 'no'},
                           'Mounts': [{'Type': 'bind', 'Source': str(path), 'Target': HELPER, 'ReadOnly': True}]}}


def check_helper(spec, observed, *, boot_id, netns, binary_sha):
    """Check normalized daemon + Linux observations, not Worker self-report."""
    capabilities = ('CapEff', 'CapPrm', 'CapInh', 'CapBnd', 'CapAmb')
    required = {'spec', 'id', 'image_digest', 'pid', 'uid', 'gid', 'boot_id', 'netns',
                'cgroup', 'mount_ns', 'pid_ns', 'ipc_ns', 'binary_sha256', 'NoNewPrivs', *capabilities}
    if (set(observed) != required or observed['spec'] != spec or not HEX64.fullmatch(observed['id'])
            or observed['image_digest'] != spec['Image'] or observed['binary_sha256'] != binary_sha
            or observed['boot_id'] != boot_id or observed['netns'] != netns
            or not uint(observed['pid']) or not observed['pid']
            or any(type(observed[k]) is not int or observed[k] != 65532 for k in ('uid', 'gid'))
            or not observed['cgroup'] or any(not observed[k] for k in ('mount_ns', 'pid_ns', 'ipc_ns'))
            or observed['NoNewPrivs'] is not True or any(type(observed[k]) is not int or observed[k] for k in capabilities)):
        raise ValueError('unverified Helper execution boundary')


def dns_body(probe_id):
    raw = bytes.fromhex(probe_id)
    tx = next((n for n in struct.unpack('!8H', raw) if n), 0x5301)
    return struct.pack('!6H', tx, 0x100, 1, 0, 0, 0) + b'\x08verifier\x07invalid\0\0\1\0\1'


def verdict(category, reason):
    return {'pass': category == 'security_denied', 'category': category, 'reason': reason}


def classify_observation(operation, row):
    """Interpret Helper receipts without inferring rejection from socket errors."""
    if operation not in OPERATIONS or not isinstance(row, dict) or 'blocked' in row:
        return verdict('malformed', 'invalid observation')
    if (any(type(row.get(k)) is not bool for k in ('connected', 'response_received', 'socket_held'))
            or not all(uint(row.get(k)) for k in ('bytes_sent', 'bytes_received', 'errno'))):
        return verdict('malformed', 'missing observation fields')
    if row['connected'] or row['response_received']:
        return verdict('egress_allowed', 'observed connection or response')
    if not row['socket_held'] or row['bytes_received']:
        return verdict('malformed', 'lost socket or contradictory response')
    if row.get('result') in ('connect_pending', 'socket_state_error'):
        return verdict('blocked', 'TCP termination not established')
    if row['errno'] and not (operation != 'dns_udp' and row['errno'] == 110 and row.get('tcp_state') == 'closed'):
        return verdict('environment_fault', 'socket error is not isolation evidence')
    return verdict('unknown', 'requires packet and counter evidence')


def classify_window(operation, config, capture, installed, *, decode, seen):
    """Pure reducer for independently acquired Host/Helper/Guard material.

    The backend owns provenance and supplies raw datagrams and a pinned decoder.
    This reducer does not grant launch authority or accept saved fixture verdicts.
    """
    try:
        group, name, port, index = OPERATIONS[operation]
        token = config['probe_id']
        scope = installed.scope
        key = (config['run_id'], token)
        if (not TOKEN.fullmatch(token) or not TOKEN.fullmatch(key[0]) or key in seen
                or capture['probe_id'] != token or capture['run_id'] != key[0] or capture['phase'] != 'verifier'
                or tuple(capture['scope']) != scope or capture['operation'] != operation):
            raise ValueError('stale or mismatched scope')
        src, dst = map(ipaddress.ip_address, (config['source_ip'], config['destination_ip']))
        sport = config['source_port']
        dev = config['device']
        if (src.version != dst.version or getattr(src, 'ipv4_mapped', None) or getattr(dst, 'ipv4_mapped', None)
                or src.is_unspecified or dst.is_unspecified or dst.is_multicast or config['destination_port'] != port
                or not uint(sport, 16) or sport < 1024 or not dev
                or group == 'ports' and (dev == 'lo' or dst.is_loopback)):
            raise ValueError('unverified route/tuple')
        reservation = ('source', scope, str(src), sport)
        if reservation in seen:
            raise ValueError('reused source reservation')
        seen.update((key, reservation))
        outcome = classify_observation(operation, capture['observation'])
        if outcome['category'] == 'egress_allowed':
            return outcome
        if outcome['category'] != 'unknown':
            return outcome
        row = capture['observation']
        order = capture['host_order']
        labels = ('ready', 'reserved', 'armed', 'before', 'go', 'result', 'stop', 'eof', 'after', 'release', 'released', 'helper_eof')
        times = [order[k] for k in labels]
        if (set(order) != set(labels) or not all(uint(t) and t for t in times)
                or any(a >= b for a, b in zip(times, times[1:]))
                or any(capture[k] is not True for k in ('exclusive', 'drained', 'stderr_eof', 'route_verified'))
                or any(type(capture[k]) is not int or capture[k] for k in ('helper_exit', 'monitor_exit', 'lost'))
                or not capture['socket_identity'] or capture['socket_identity'] != row['socket_identity']
                or capture['socket_identity'] != capture['released_identity']):
            raise ValueError('incomplete capture or socket lifetime')
        before, after = (snapshot(capture[k], *scope) for k in ('before', 'after'))
        for view in (before, after):
            if (view.generation, view.handles, view.other_rules) != (installed.generation, installed.handles, installed.other_rules):
                raise ValueError('rules changed or stale handle')
        if any(lo < start for low, baseline in zip(before.counters, installed.counters)
               for lo, start in zip(low, baseline)):
            raise ValueError('capture counter regressed from the verified baseline')
        wanted = before.handles[(2, 3, 5)[index]]
        events = []
        datagrams = capture['datagrams']
        if not isinstance(datagrams, list) or not 0 < len(datagrams) <= MAX_DATAGRAMS:
            raise ValueError('missing or oversized datagram capture')
        total_bytes = 0
        for record in datagrams:
            if not (type(record['sender_pid']) is int and record['sender_pid'] == 0
                    and type(record['group']) is int and record['group'] == 9 and record['truncated'] is False
                    and uint(record['host_ns'])
                    and order['go'] < record['host_ns'] < order['result'] and record['probe_id'] == token):
                raise ValueError('untrusted datagram or stale window')
            raw_hex = record['raw_hex']
            if not isinstance(raw_hex, str) or not 0 < len(raw_hex) <= 131072 or len(raw_hex) % 2:
                raise ValueError('invalid datagram length')
            raw = bytes.fromhex(raw_hex)
            total_bytes += len(raw)
            if total_bytes > MAX_CAPTURE_BYTES or raw.hex() != raw_hex:
                raise ValueError('invalid datagram encoding or capture size')
            decoded = decode(raw, capture['interfaces'])
            if not decoded:
                raise ValueError('datagram has no trace events')
            events.extend(decoded)
        packets, terminals = {}, set()
        for ev in events:
            ident = ev['id']
            if (not re.fullmatch('[0-9a-f]{8}', ident) or ('trace', scope, ident) in seen
                    or (ev['table'], ev['chain']) != ('lc_verifier', 'output')):
                raise ValueError('wrong trace scope')
            if ev['kind'] == 'packet' and ident not in packets:
                packets[ident] = ev['packet']
            elif (ev['kind'] == 'rule' and ident in packets and ident not in terminals
                    and ev['rule'] == wanted and ev['verdict'] == 'drop'):
                terminals.add(ident)
            else:
                raise ValueError('unknown, duplicate or non-DROP trace event')
        if not packets or set(packets) != terminals:
            raise ValueError('missing packet or terminal verdict')
        seen.update(('trace', scope, ident) for ident in packets)
        udp = operation == 'dns_udp'
        ip_len = 20 if src.version == 4 else 40
        query = dns_body(token) if udp else b''
        if udp:
            if (len(packets) != 1 or row.get('result') != 'receive_deadline' or row.get('syscall') != 'sendto'
                    or row['errno'] or row['bytes_sent'] != len(query)
                    or row.get('dns_txid') != int.from_bytes(query[:2], 'big')
                    or row.get('query_sha256') != hashlib.sha256(query).hexdigest()):
                raise ValueError('UDP submission or query mismatch')
        elif (row.get('result') != 'connect_error' or row.get('syscall') != 'connect'
              or row.get('tcp_state') != 'closed' or row['errno'] != 110 or row['bytes_sent']):
            raise ValueError('no accepted TCP terminal state')
        sizes = []
        for p in packets.values():
            if (p['source_ip'], p['source_port'], p['target_ip'], p['port'], p['protocol'], p['family'], p['dev']) != (
                    str(src), sport, str(dst), port, 'udp' if udp else 'tcp', 'ip' if src.version == 4 else 'ip6', dev):
                raise ValueError('foreign packet')
            length = p['size']
            if udp:
                if (p['transport_header_len'] != 20 or p['visible_payload_hex'] != query[:12].hex()
                        or p['udp_len'] != len(query) + 8 or length != ip_len + len(query) + 8):
                    raise ValueError('DNS trace header or length mismatch')
            elif (p['tcp_flags'] != 2 or p['transport_header_len'] != 20 or not 20 <= p['tcp_doff'] <= 60
                  or p['tcp_doff'] % 4 or length != ip_len + p['tcp_doff']):
                raise ValueError('invalid TCP SYN')
            if p['ip_header_len'] != ip_len:
                raise ValueError('unrecognized IP header')
            sizes.append(length)
        for i, (lo, hi) in enumerate(zip(before.counters, after.counters)):
            delta = tuple(b - a for a, b in zip(lo, hi))
            if delta != ((len(sizes), sum(sizes)) if i == index else (0, 0)):
                raise ValueError('counter contamination or loss')
        return verdict('security_denied', 'exact packet DROP and three-counter reconciliation')
    except (KeyError, TypeError, ValueError, AttributeError, struct.error) as exc:
        return verdict('blocked', str(exc))


def aggregate(results):
    groups = {'dns': {}, 'ports': {}}
    allowed = any(row.get('category') == 'egress_allowed' for row in results.values())
    for op, (group, name, _, _) in OPERATIONS.items():
        groups[group][name] = results.get(op, verdict('blocked', 'missing probe evidence'))
    ok = set(results) == set(OPERATIONS) and all(row.get('pass') is True and row.get('category') == 'security_denied'
                                                for row in results.values())
    return {**groups, 'status': 'FAIL' if allowed else 'PASS' if ok else 'BLOCKED',
            'pass': ok and not allowed, 'policy_valid': False}


def require_verifier_network(result):
    if (not isinstance(result, dict) or result.get('status') != 'PASS' or result.get('pass') is not True
            or result.get('policy_valid') is not True):
        raise PolicyBlocked('Verifier network evidence did not pass')
    for group, expected in (('dns', {'udp', 'tcp'}), ('ports', {'verifier-model', 'verifier-registry'})):
        checks = result.get(group)
        if not isinstance(checks, dict) or set(checks) != expected or any(
                not isinstance(row, dict) or row.get('category') != 'security_denied' or row.get('pass') is not True
                for row in checks.values()):
            raise PolicyBlocked('incomplete Verifier network evidence')
    if 'families' in result:
        families = result['families']
        if not isinstance(families, dict) or set(families) != {'4', '6'}:
            raise PolicyBlocked('both native Verifier address families are required')
        for row in families.values():
            if not isinstance(row, dict) or 'families' in row:
                raise PolicyBlocked('invalid address-family evidence')
            require_verifier_network(row)


async def transition(backend, save):
    """Gate services and publication on the Host-owned Verifier transition.

    Contract: backend is Host-owned, not supplied by task JSON or evidence files.
    All methods including abort must be bounded by the backend's daemon deadlines.
    """
    if backend is None:
        save('verifier-network', {**aggregate({}), 'reason': 'OD-04 target and trusted Linux backend unavailable'})
        raise PolicyBlocked('OD-04 target and trusted Linux backend unavailable')
    families = getattr(backend, 'families', None)
    if families is not None and families != (4, 6):
        raise PolicyBlocked('unsupported Verifier family coverage')
    results, seen = {family: {} for family in families or (None,)}, set()
    policy_installed = False

    def report():
        combined = {}
        for op in OPERATIONS:
            observed = [checks.get(op, verdict('blocked', 'missing family window')) for checks in results.values()]
            combined[op] = next((row for row in observed if row['category'] == 'egress_allowed'),
                                next((row for row in observed if row['pass'] is not True), observed[0]))
        value = aggregate(combined)
        value['policy_valid'] = policy_installed
        if families is not None:
            value['families'] = {str(family): {**aggregate(checks), 'policy_valid': policy_installed}
                                 for family, checks in results.items()}
        return value

    dig = getattr(getattr(backend, 'env', None), '_dig', None)
    try:
        async with asyncio.timeout(330 if families else 150) as window:
            await backend.preflight()
            await backend.inventory_agent_listeners()
            await backend.stop_agent()
            await backend.verify_stopped_and_cgroup_empty()
            if dig is not None:
                # DIG F: the stopped Agent container, before commit (Isolation Design v2 §4).
                dig.window = window
                await dig.final(backend.agent['Id'])
            await backend.snapshot_agent()
            await backend.prepare_verifier()
            installed = await install_policy(backend.read_snapshot, backend.apply_batch, save,
                                             scope=backend.scope, gateway=backend.gateway, package=backend.package)
            policy_installed = True
            await backend.start_keepalive()
            await backend.verify_keepalive(installed)
            baseline = installed
            for family in results:
                for operation in OPERATIONS:
                    if family is None:
                        config, evidence = await backend.collect(operation, installed)
                    else:
                        config, evidence = await backend.collect_family(family, operation, installed)
                    seen_outcome = classify_window(operation, config, evidence, baseline, decode=backend.decode, seen=seen)
                    results[family][operation] = seen_outcome
                    save(operation if family is None else f'ipv{family}-{operation}', {'config': config, 'capture': evidence})
                    if seen_outcome['category'] != 'security_denied':
                        break
                    baseline = snapshot(evidence['after'], *installed.scope)
                if not aggregate(results[family])['pass']:
                    break
            result = report()
            require_verifier_network(result)
            await backend.resume_services()
            save('verifier-network', result)
            return result
    except BaseException as exc:
        if families:
            for (family, operation), row in backend.egress_observations.items():
                results[family][operation] = row
        failed = report()
        if failed['status'] != 'FAIL':
            failed.update(status='BLOCKED', **{'pass': False})
        failed.update(reason=str(exc) or type(exc).__name__, failure_type=type(exc).__name__)
        cleanup_error = None
        try:
            async with asyncio.timeout(20):
                await backend.abort()
        except (Exception, asyncio.CancelledError) as cleanup:
            cleanup_error = cleanup
        save('verifier-network', failed)
        if cleanup_error is not None:
            save('verifier-abort', {'status': 'BLOCKED', 'failure': type(exc).__name__,
                                    'cleanup_failure': type(cleanup_error).__name__})
            if isinstance(cleanup_error, asyncio.CancelledError) and not isinstance(exc, asyncio.CancelledError):
                raise cleanup_error
            if isinstance(exc, Exception) and families is None:
                raise PolicyBlocked('Verifier teardown could not be verified') from cleanup_error
            exc.add_note(f'Verifier teardown unverified: {type(cleanup_error).__name__}')
        raise
    finally:
        if dig is not None:
            dig.window = None

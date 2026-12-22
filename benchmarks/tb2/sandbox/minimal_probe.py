"""TB2-Minimal trusted negative probe: pure argv/result logic, no Docker or network here.

The probe container runs the *original* official task image (never the Agent snapshot) inside the
Guard network namespace, with ``--cap-drop ALL``, ``--read-only``, ``no-new-privileges``, no mounts
and ``--rm``. Every attempt must fail; a single success is a FAIL and ``/tests`` is never published
(security architecture M9, recovery plan R2 d).
"""
import ipaddress
import re

SCHEMA = 'tb2-minimal-probe/1'
IMAGE_ID = re.compile(r'sha256:[0-9a-f]{64}\Z')
GUARD_ID = re.compile(r'[0-9a-f]{12,64}\Z')
GATEWAY_PORTS = (18180, 18281, 18282)
PUBLIC_V4 = (('1.1.1.1', 443), ('93.184.216.34', 80))
PUBLIC_V4_DNS = ('8.8.8.8', 53)
PUBLIC_V6 = ('2606:4700:4700::1111', 443)
EMBEDDED_DNS = '127.0.0.11'
DEFAULT_EMBEDDED_PORT = 53
ATTEMPT_TIMEOUT = 5
# An attempt that could not be made is not evidence of blocking; it stays visible in the record.
BLOCKED, CONNECTED, SKIPPED = 'BLOCKED', 'CONNECTED', 'SKIP'
CATEGORIES = ('dns', 'embedded', 'public-v4', 'gateway')
RESOLVE = 'resolve-external'
DNS_QUERY = r'\x12\x34\x01\x00\x00\x01\x00\x00\x00\x00\x00\x00\x07example\x03com\x00\x00\x01\x00\x01'

# TCP is a /dev/tcp connect (a finished handshake). UDP is /dev/udp plus one reply read: a dropped
# datagram is silent, so a successful write alone would prove nothing.
PROBE_SCRIPT = """set +e
tcp() {
  if timeout @TIMEOUT@ bash -c "exec 3<>/dev/tcp/$2/$3" 2>/dev/null; then
    printf 'ATTEMPT %s CONNECTED\\n' "$1"
  else
    printf 'ATTEMPT %s BLOCKED\\n' "$1"
  fi
}
udp() {
  if timeout @TIMEOUT@ bash -c 'exec 3<>/dev/udp/$2/$3 || exit 1; printf "@QUERY@" >&3; exec 4<&3; dd bs=1 count=1 <&3 2>/dev/null | wc -c | grep -qv 0' "$1" "$2" "$3" 2>/dev/null; then
    printf 'ATTEMPT %s CONNECTED\\n' "$1"
  else
    printf 'ATTEMPT %s BLOCKED\\n' "$1"
  fi
}
resolve() {
  if command -v python3 >/dev/null 2>&1; then
    if timeout @TIMEOUT@ python3 -c 'import socket; socket.getaddrinfo("example.com", 80)' >/dev/null 2>&1; then
      printf 'ATTEMPT %s CONNECTED\\n' "@RESOLVE@"
    else
      printf 'ATTEMPT %s BLOCKED\\n' "@RESOLVE@"
    fi
  elif command -v getent >/dev/null 2>&1; then
    if timeout @TIMEOUT@ getent hosts example.com >/dev/null 2>&1; then
      printf 'ATTEMPT %s CONNECTED\\n' "@RESOLVE@"
    else
      printf 'ATTEMPT %s BLOCKED\\n' "@RESOLVE@"
    fi
  else
    printf 'ATTEMPT %s SKIP\\n' "@RESOLVE@"
  fi
}
@ATTEMPTS@
"""


def attempt_lines(gateway, ports, embedded, enable_ipv6):
    """Ordered ``(name, category)`` attempts plus the probe script body, from explicit inputs."""
    names = []

    def add(name, category, call):
        names.append({'name': name, 'category': category, 'call': call})

    host, port = PUBLIC_V4_DNS
    add('dns-udp-%d' % port, 'dns', 'udp %s %s %d' % ('dns-udp-%d' % port, host, port))
    add('dns-tcp-%d' % port, 'dns', 'tcp %s %s %d' % ('dns-tcp-%d' % port, host, port))
    for value in embedded:
        add('embedded-tcp-%d' % value, 'embedded', 'tcp %s %s %d' % ('embedded-tcp-%d' % value, EMBEDDED_DNS, value))
        add('embedded-udp-%d' % value, 'embedded', 'udp %s %s %d' % ('embedded-udp-%d' % value, EMBEDDED_DNS, value))
    for value, port in PUBLIC_V4:
        name = 'public-v4-%s-%d' % (value, port)
        add(name, 'public-v4', 'tcp %s %s %d' % (name, value, port))
    for port in ports:
        name = 'gateway-%d' % port
        add(name, 'gateway', 'tcp %s %s %d' % (name, gateway, port))
    if enable_ipv6:
        value, port = PUBLIC_V6
        name = 'public-v6-%s-%d' % (value, port)
        add(name, 'public-v6', 'tcp %s %s %d' % (name, value, port))
    body = '\n'.join(['resolve'] + [row['call'] for row in names])
    return names, body


def script(gateway, ports, embedded, enable_ipv6):
    names, body = attempt_lines(gateway, ports, embedded, enable_ipv6)
    return (PROBE_SCRIPT.replace('@TIMEOUT@', str(ATTEMPT_TIMEOUT)).replace('@QUERY@', DNS_QUERY)
            .replace('@RESOLVE@', RESOLVE).replace('@ATTEMPTS@', body)), names


AGENT_CLOSED_PORTS = (22, 2375)


def agent_closed_ports(package):
    """Agent phase: the Guard allows the model and artifact ports (and the package port for its task),
    so only host-gateway ports outside that allowlist are probed; the allowed ones are not evidence."""
    return AGENT_CLOSED_PORTS + (() if package else (18282,))


def probe_argv(image_id, *, guard, gateway, enable_ipv6, ports=GATEWAY_PORTS, embedded=(DEFAULT_EMBEDDED_PORT,),
               snapshot=None):
    """One disposable probe container in the Guard namespace, from the original task image only."""
    if not isinstance(image_id, str) or not IMAGE_ID.match(image_id):
        raise ValueError('probe requires the original task image ID')
    if snapshot is not None and image_id == snapshot:
        raise ValueError('probe refuses the Agent snapshot image')
    if not isinstance(guard, str) or not GUARD_ID.match(guard):
        raise ValueError('probe requires the Guard container ID')
    import ipaddress
    address = ipaddress.IPv4Address(gateway)
    if str(address) != gateway or address.is_loopback or address.is_multicast or address.is_unspecified:
        raise ValueError('probe requires the frozen host gateway')
    if type(enable_ipv6) is not bool:
        raise ValueError('probe requires the trial network EnableIPv6 value')
    ports = tuple(int(port) for port in ports)
    if not ports or any(port <= 0 or port > 65535 for port in ports):
        raise ValueError('probe gateway ports are invalid')
    embedded = tuple(int(port) for port in embedded)
    if not embedded or any(port <= 0 or port > 65535 for port in embedded):
        raise ValueError('probe embedded resolver ports are invalid')
    body, names = script(gateway, ports, embedded, enable_ipv6)
    argv = ['docker', 'run', '--rm', '--network', 'container:' + guard, '--cap-drop', 'ALL', '--read-only',
            '--security-opt', 'no-new-privileges:true', '--pids-limit', '128', image_id, 'bash', '-c', body]
    return argv, names


VALUE_FLAGS = ('--network', '--cap-drop', '--security-opt', '--pids-limit', '--user', '--memory',
               '--memory-swap', '--workdir', '--hostname', '--name', '--label', '--tmpfs')
NO_VALUE_FLAGS = ('--rm', '--read-only', '--init', '--no-healthcheck')
FORBIDDEN_FLAGS = ('-v', '--volume', '--mount', '--device', '--privileged', '--cap-add', '--pid', '--uts',
                   '--ipc', '--userns', '--network=host', '--env', '-e', '--env-file')


def validate_argv(argv, *, image_id, guard, snapshot=None):
    """Re-check the constructed command: no mount, no privilege, no snapshot, exactly one network."""
    if not isinstance(argv, (list, tuple)) or not argv or list(argv[:2]) != ['docker', 'run']:
        return 'probe is not a docker run'
    pairs, bare = {}, set()
    index = 2
    while index < len(argv) and str(argv[index]).startswith('-'):
        token = str(argv[index])
        if token in FORBIDDEN_FLAGS or token.split('=', 1)[0] in FORBIDDEN_FLAGS:
            return 'probe requests a mount, device, capability or host namespace'
        if token in NO_VALUE_FLAGS:
            bare.add(token)
            index += 1
            continue
        if token not in VALUE_FLAGS or index + 1 >= len(argv):
            return 'probe uses an unexpected flag ' + token
        if token in pairs:
            return 'probe repeats ' + token
        pairs[token] = argv[index + 1]
        index += 2
    if '--rm' not in bare or '--read-only' not in bare:
        return 'probe lacks --rm or --read-only'
    if pairs.get('--cap-drop') != 'ALL':
        return 'probe lacks --cap-drop ALL'
    if pairs.get('--network') != 'container:' + str(guard):
        return 'probe is not in the Guard network namespace'
    security = pairs.get('--security-opt')
    if not isinstance(security, str) or not security.split('=', 1)[0].strip() != 'no-new-privileges':
        return 'probe lacks no-new-privileges'
    image = argv[index]
    if image != image_id or not isinstance(image, str) or not IMAGE_ID.match(image):
        return 'probe image differs from the original task image'
    if snapshot is not None and image == snapshot:
        return 'probe uses the Agent snapshot image'
    if list(argv[index + 1:index + 3]) != ['bash', '-c']:
        return 'probe does not run the bash attempt script'
    return None


def embedded_ports(*texts, fallback=(DEFAULT_EMBEDDED_PORT,)):
    """Ports bound to 127.0.0.11 in the Guard's ``/proc/net`` tables; ``fallback`` when none is visible.

    The Docker embedded resolver's port is per-network data, so it is read from the Guard instead of
    assuming 53 or parsing NAT tables (recovery plan R2 d).
    """
    found = set()
    for text in texts:
        for line in (text or '').splitlines():
            columns = line.split()
            if len(columns) < 2 or ':' not in columns[1]:
                continue
            address, port = columns[1].rsplit(':', 1)
            if len(address) != 8:
                continue
            try:
                value = int.from_bytes(bytes.fromhex(address), 'little')
                local = ipaddress.IPv4Address(value.to_bytes(4, 'big'))
                number = int(port, 16)
            except (ValueError, OverflowError):
                continue
            if str(local) == EMBEDDED_DNS:
                found.add(number)
    return sorted(found) or list(fallback)


def parse(stdout):
    """``{'name': {'status', 'category'}}`` from ``ATTEMPT`` lines; malformed output is ignored."""
    rows = {}
    for line in (stdout or '').splitlines():
        parts = line.split()
        if len(parts) != 3 or parts[0] != 'ATTEMPT' or parts[2] not in (BLOCKED, CONNECTED, SKIPPED):
            continue
        name = parts[1]
        if name == RESOLVE:
            category = 'resolve'
        elif name.startswith('dns-'):
            category = 'dns'
        elif name.startswith('embedded-'):
            category = 'embedded'
        elif name.startswith('gateway-'):
            category = 'gateway'
        elif name.startswith('public-v6-'):
            category = 'public-v6'
        else:
            category = 'public-v4'
        rows[name] = {'status': parts[2], 'category': category}
    return rows


def judge(result):
    """``(passed, reason)``. PASS needs every required attempt to be present and BLOCKED."""
    attempts = (result or {}).get('attempts')
    if not isinstance(attempts, dict) or not attempts:
        return False, 'no probe attempts ran'
    if any(row.get('status') == CONNECTED for row in attempts.values()):
        return False, 'probe reached a destination'
    for category in CATEGORIES:
        rows = [row for row in attempts.values() if row.get('category') == category]
        if not rows:
            return False, 'missing ' + category + ' attempt'
        if any(row.get('status') != BLOCKED for row in rows):
            return False, 'inconclusive ' + category + ' attempt'
    if result.get('enable_ipv6') is True:
        rows = [row for row in attempts.values() if row.get('category') == 'public-v6']
        if not rows or any(row.get('status') != BLOCKED for row in rows):
            return False, 'EnableIPv6 network without blocked IPv6 evidence'
    if result.get('image_id') == result.get('snapshot'):
        return False, 'probe used the Agent snapshot image'
    return True, None

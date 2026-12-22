"""Formal Verifier policy; no subprocesses or ambient authority."""
import asyncio
import copy
import hashlib
import ipaddress
import json
import re
from dataclasses import dataclass

SCHEMA = 'tb2-verifier-rules/v2'
BATCH = b'''delete table inet lc_tb2
create table inet lc_verifier
add chain inet lc_verifier output { type filter hook output priority -300; policy drop; }
add rule inet lc_verifier output udp dport 53 meta nftrace set 1 counter drop
add rule inet lc_verifier output tcp dport 53 meta nftrace set 1 counter drop
add rule inet lc_verifier output oifname "lo" accept
add rule inet lc_verifier output meta nftrace set 1 counter drop
'''
BATCH_SHA256 = hashlib.sha256(BATCH).hexdigest()
CHAIN = dict(type='filter', hook='output', prio=-300, policy='drop')
TRACE = {'mangle': {'key': {'meta': {'key': 'nftrace'}}, 'value': 1}}
COUNTER = {'counter': {'packets': 0, 'bytes': 0}}
DROP = [TRACE, COUNTER, {'drop': None}]
HEX64 = re.compile('[0-9a-f]{64}')
# MIN-01 tightening (Owner pre-approved, security architecture §六 condition): drop the Docker
# embedded resolver before ``lo`` is allowed in the Minimal Verifier transaction. Turned on after the
# Stage C live probe (2026-11-24, attempt 5): from every Verifier netns a TCP connection to the
# resolver's own listener (127.0.0.11:<dynamic port>) succeeded, bypassing the dport-53 drop. The
# flag is bound into ``minimal_batch_sha256``/``embedded_dns_drop``, so the admitted provenance
# changes. The legacy formal ``BATCH`` and its projection hash never include it.
EMBEDDED_DNS = '127.0.0.11'
EMBEDDED_DNS_DROP = True
LO_RULE = b'add rule inet lc_verifier output oifname "lo" accept\n'
EMBEDDED_DNS_RULE = b'add rule inet lc_verifier output ip daddr 127.0.0.11 meta nftrace set 1 counter drop\n'


def min01(flag=None):
    """Resolve the MIN-01 flag: an explicit bool wins, otherwise the module-level data value."""
    flag = EMBEDDED_DNS_DROP if flag is None else flag
    if type(flag) is not bool:
        raise ValueError('embedded DNS flag must be a boolean')
    return flag


def minimal_batch(flag=None):
    """Verifier transaction for the Minimal profile; byte-identical to ``BATCH`` unless MIN-01 is on."""
    flag = min01(flag)
    if not flag:
        return BATCH
    if BATCH.count(LO_RULE) != 1:
        raise ValueError('Verifier transaction no longer matches the reviewed shape')
    return BATCH.replace(LO_RULE, EMBEDDED_DNS_RULE + LO_RULE)


def minimal_batch_sha256(flag=None):
    return hashlib.sha256(minimal_batch(flag)).hexdigest()


def uint(value, bits=64):
    return type(value) is int and 0 <= value < 2**bits


def match(left, right):
    return {'match': {'op': '==', 'left': left, 'right': right}}


def payload(protocol, field):
    return {'payload': {'protocol': protocol, 'field': field}}


def projection(agent_gateway=None, package=False, min01_flag=False):
    """Expected rules. ``min01_flag`` is explicit: the legacy formal ``BATCH`` never carries MIN-01;
    the Minimal readback passes ``min01()``."""
    rules = [[match(payload(p, 'dport'), 53), *DROP] for p in ('udp', 'tcp')]
    if agent_gateway is not None or min01(min01_flag):
        # MIN-01: the Docker embedded resolver is not a loopback peer, it is an egress path. The Agent
        # Guard (guard.sh) always drops it; the Verifier phase does when the Minimal flag is set.
        rules.append([match(payload('ip', 'daddr'), EMBEDDED_DNS), *DROP])
    rules.append([match({'meta': {'key': 'oifname'}}, 'lo'),
                  *([COUNTER] if agent_gateway is not None else []), {'accept': None}])
    if agent_gateway is not None:
        addr = ipaddress.IPv4Address(agent_gateway)
        if str(addr) != agent_gateway or addr.is_loopback or addr.is_multicast or addr.is_unspecified:
            raise ValueError('invalid frozen Guard gateway')
        rules.append([match(payload('ip', 'daddr'), str(addr)),
                      match(payload('tcp', 'dport'), {'set': [18180, 18281] + ([18282] if package else [])}),
                      COUNTER, {'accept': None}])
    return [copy.deepcopy(rule) for rule in (*rules, DROP)]


def canonical(value):
    return json.dumps(value, sort_keys=True, separators=(',', ':'), allow_nan=False)


def binding():
    return {'ruleset_schema': SCHEMA, 'batch_sha256': BATCH_SHA256,
            # MIN-01 is data, not code: flipping it must change the admitted provenance hash.
            'minimal_batch_sha256': minimal_batch_sha256(), 'embedded_dns_drop': min01(),
            # The legacy formal transaction (``BATCH``) never carries MIN-01; its projection is fixed.
            'policy_projection_sha256': hashlib.sha256(canonical(
                {'family': 'inet', 'table': 'lc_verifier', 'chain': CHAIN, 'rules': projection()}
            ).encode()).hexdigest()}


@dataclass(frozen=True)
class View:
    generation: int
    scope: tuple
    handles: tuple
    counters: tuple
    other_rules: str


def snapshot(raw, guard_id, boot_id, netns, *, agent_gateway=None, package=False):
    """Read-only native snapshot envelope, generation sampled around the dump."""
    table = 'lc_tb2' if agent_gateway is not None else 'lc_verifier'
    scope = (guard_id, boot_id, netns)
    if (not HEX64.fullmatch(guard_id) or not re.fullmatch('[0-9a-f-]{36}', boot_id)
            or not re.fullmatch(r'net:\[[1-9][0-9]*\]', netns)):
        raise ValueError('unbound Guard/kernel identity')
    if (set(raw) != {'schema', 'guard_id', 'boot_id', 'netns', 'generation_before', 'generation_after', 'nftables'}
            or raw['schema'] != SCHEMA or tuple(raw[k] for k in ('guard_id', 'boot_id', 'netns')) != scope
            or not uint(raw['generation_before'], 32) or not uint(raw['generation_after'], 32)
            or raw['generation_before'] != raw['generation_after']):
        raise ValueError('invalid ruleset version, identity or generation')
    rows, others = [], []
    if not isinstance(raw['nftables'], list):
        raise ValueError('missing nftables dump')
    for i, entry in enumerate(raw['nftables']):
        if not isinstance(entry, dict) or len(entry) != 1:
            raise ValueError('invalid nftables object')
        kind, value = next(iter(entry.items()))
        if not isinstance(value, dict):
            raise ValueError('invalid nftables object body')
        if kind == 'metainfo' and i == 0:
            continue
        name = value.get('name' if kind == 'table' else 'table')
        if name == table:
            rows.append((kind, value))
        elif name in ('lc_tb2', 'lc_verifier') or kind not in ('table', 'chain', 'rule'):
            raise ValueError('unexpected policy object/table')
        else:
            others.append(entry)
    expected = projection(agent_gateway, package)
    if len(rows) != 2 + len(expected):
        raise ValueError('incorrect policy shape')
    handles = []
    counters = []
    common = {'family': 'inet', 'table': table}
    objects = [('table', {'family': 'inet', 'name': table}),
               ('chain', {**common, 'name': 'output', **CHAIN})]
    objects += [('rule', {**common, 'chain': 'output', 'expr': expr}) for expr in expected]
    for (kind, value), (expected_kind, want) in zip(rows, objects):
        handle = value.get('handle')
        if kind != expected_kind or not uint(handle) or not handle:
            raise ValueError('wrong policy object or handle')
        clean = copy.deepcopy({k: v for k, v in value.items() if k != 'handle'})
        for expr in clean.get('expr', []) if isinstance(clean.get('expr'), list) else []:
            if isinstance(expr, dict) and 'counter' in expr:
                count = expr['counter']
                if not isinstance(count, dict) or set(count) != {'packets', 'bytes'} or not all(map(uint, count.values())):
                    raise ValueError('wrong counter type')
                counters.append((count['packets'], count['bytes']))
                expr['counter'] = COUNTER['counter']
        if canonical(clean) != canonical(want):
            raise ValueError('wrong policy order or expression')
        handles.append(handle)
    if len(set(handles[2:])) != len(expected):
        raise ValueError('duplicate rule handles')
    return View(raw['generation_before'], scope, tuple(handles), tuple(counters), canonical(others))


class PolicyBlocked(RuntimeError):
    pass


async def install_policy(read_snapshot, apply_batch, save, *, scope, gateway, package):
    """Caller holds exclusive Guard control. A failed/uncertain commit is never retried.

    Teardown is required on postcondition failure. Restoring a more permissive
    Agent table into a possibly changed environment is deliberately not attempted.
    """
    try:
        if not isinstance(gateway, str) or not gateway or type(package) is not bool:
            raise ValueError('missing frozen Agent policy inputs')
        raw_old = await read_snapshot()
        save('policy-before', raw_old)
        old = snapshot(raw_old, *scope, agent_gateway=gateway, package=package)
        exit_code = await apply_batch(BATCH)
        if type(exit_code) is not int or exit_code != 0:
            failure = {'exit_code': exit_code if type(exit_code) is int else None,
                       'old_policy_preserved': False}
            try:
                raw_new = await read_snapshot()
                save('policy-after', raw_new)
                restored = snapshot(raw_new, *scope, agent_gateway=gateway, package=package)
                failure['old_policy_preserved'] = (restored.generation, restored.handles, restored.other_rules) == (
                    old.generation, old.handles, old.other_rules)
            except (Exception, asyncio.CancelledError) as exc:
                failure['verification_error'] = str(exc) or type(exc).__name__
                if isinstance(exc, asyncio.CancelledError):
                    raise
            finally:
                save('policy-batch-failure', failure)
            raise ValueError('nft batch failed; no Verifier startup')
        raw_new = await read_snapshot()
        save('policy-after', raw_new)
        new = snapshot(raw_new, *scope)
        if new.generation != old.generation + 1 or new.other_rules != old.other_rules:
            raise ValueError('unexpected ruleset generation/other table change')
        save('policy-status', {'status': 'VERIFIER_POLICY_INSTALLED', 'generation': new.generation})
        return new
    except Exception as exc:
        save('policy-status', {'status': 'VERIFIER_POLICY_BLOCKED', 'error': str(exc) or type(exc).__name__})
        raise PolicyBlocked('formal Verifier rule transaction not verified') from exc


# ---------------------------------------------------------------- Minimal profile readback
def _normalized(value):
    """``nft -j`` dump with traffic counters zeroed: a readback compares rules, never packet counts."""
    if isinstance(value, dict):
        return {key: ({'packets': 0, 'bytes': 0} if key == 'counter' and isinstance(item, dict) else _normalized(item))
                for key, item in value.items()}
    if isinstance(value, list):
        return [_normalized(item) for item in value]
    return value


def _nat_rule(chain, *expr):
    return ('rule', {'family': 'ip', 'table': 'nat', 'chain': chain, 'expr': [*expr]})


def _nat_chain(name, hook=None, prio=None):
    base = {'type': 'nat', 'hook': hook, 'prio': prio, 'policy': 'accept'} if hook else {}
    return ('chain', {'family': 'ip', 'table': 'nat', 'name': name, **base})


def _docker_dns_template(tcp_sport, udp_sport):
    """Docker's embedded-DNS ``ip nat`` table (libnetwork ``setupResolver``), IPv4 only.

    Its DNAT/SNAT ``xt`` targets are opaque in ``nft -j``; they cannot widen egress because every
    DNAT match is ``dport 53``, which ``lc_tb2``/``lc_verifier`` drop at priority -300, before NAT
    output (-100). The SNAT ports are the resolver's per-container listeners.
    """
    dns = match(payload('ip', 'daddr'), EMBEDDED_DNS)
    src = match(payload('ip', 'saddr'), EMBEDDED_DNS)
    xt = lambda name: {'xt': {'type': 'target', 'name': name}}
    return [('table', {'family': 'ip', 'name': 'nat'}),
            _nat_chain('DOCKER_OUTPUT'), _nat_chain('OUTPUT', 'output', -100),
            _nat_chain('DOCKER_POSTROUTING'), _nat_chain('POSTROUTING', 'postrouting', 100),
            _nat_rule('DOCKER_OUTPUT', dns, match(payload('tcp', 'dport'), 53), COUNTER, xt('DNAT')),
            _nat_rule('DOCKER_OUTPUT', dns, match(payload('udp', 'dport'), 53), COUNTER, xt('DNAT')),
            _nat_rule('OUTPUT', dns, COUNTER, {'jump': {'target': 'DOCKER_OUTPUT'}}),
            _nat_rule('DOCKER_POSTROUTING', src, match(payload('tcp', 'sport'), tcp_sport), COUNTER, xt('SNAT')),
            _nat_rule('DOCKER_POSTROUTING', src, match(payload('udp', 'sport'), udp_sport), COUNTER, xt('SNAT')),
            _nat_rule('POSTROUTING', dns, COUNTER, {'jump': {'target': 'DOCKER_POSTROUTING'}})]


def docker_dns_nat_problem(rows):
    """``None`` when ``rows`` are exactly Docker's embedded-DNS NAT table (objects compared as a multiset)."""
    handles, found, ports = set(), [], {}
    for kind, value in rows:
        handle = value.get('handle')
        if not uint(handle) or not handle or (kind != 'table' and handle in handles):
            return 'Docker DNS NAT table has a missing or duplicate handle'
        if kind != 'table':     # chain and rule handles share one per-table namespace; the table's is separate
            handles.add(handle)
        clean = _normalized({key: item for key, item in value.items() if key != 'handle'})
        if kind == 'rule' and clean.get('chain') == 'DOCKER_POSTROUTING' and isinstance(clean.get('expr'), list):
            for expr in clean['expr']:
                port = ((expr.get('match') or {}) if isinstance(expr, dict) else {}).get('right')
                field = (((expr.get('match') or {}).get('left') or {}).get('payload') or {}) if isinstance(expr, dict) else {}
                if field.get('field') == 'sport' and field.get('protocol') in ('tcp', 'udp'):
                    ports[field['protocol']] = port
        found.append(canonical([kind, clean]))
    tcp, udp = ports.get('tcp'), ports.get('udp')
    if not all(type(p) is int and 0 < p < 65536 for p in (tcp, udp)):
        return 'Docker DNS NAT table without resolver ports'
    if sorted(found) != sorted(canonical(list(item)) for item in _docker_dns_template(tcp, udp)):
        return 'Docker DNS NAT table differs from the embedded-resolver template'
    return None


def table_readback(raw, *, table, expected, forbidden=()):
    """Item-by-item comparison of one policy table with ``expected`` (``projection()``).

    ``None`` means exactly the projected policy. Extra, missing or reordered rules, an ``accept``
    chain policy, a second chain in the table, an unexpected table and a leftover LC table all
    return a short reason. Counters are volatile traffic, not policy, and are ignored. The only
    other table allowed is Docker's embedded-DNS ``ip nat`` table, exactly (``docker_dns_nat_problem``).
    """
    if not isinstance(raw, dict) or not isinstance(raw.get('nftables'), list):
        return 'missing nftables dump'
    rows, tables, nat = [], set(), []
    for index, entry in enumerate(raw['nftables']):
        if not isinstance(entry, dict) or len(entry) != 1:
            return 'invalid nftables object'
        kind, value = next(iter(entry.items()))
        if kind == 'metainfo' and index == 0:
            continue
        if not isinstance(value, dict):
            return 'invalid nftables object body'
        if kind == 'table':
            name = value.get('name')
            if not isinstance(name, str) or not name:
                return 'unbound table name'
        elif kind in ('chain', 'rule'):
            name = value.get('table')
            if not isinstance(name, str) or not name:
                return 'unbound table owner'
        else:
            return 'unexpected object type ' + str(kind)
        tables.add((value.get('family'), name))
        if name == table:
            rows.append((kind, value))
        elif (value.get('family'), name) == ('ip', 'nat'):
            nat.append((kind, value))
    leftover = sorted({name for _, name in tables} & set(forbidden))
    if leftover:
        return 'leftover ' + ', '.join(leftover) + ' table'
    unexpected = sorted('%s %s' % key for key in tables - {('inet', table), ('ip', 'nat')})
    if unexpected:
        return 'unexpected table ' + ', '.join(unexpected)
    if nat:
        problem = docker_dns_nat_problem(nat)
        if problem is not None:
            return problem
    common = {'family': 'inet', 'table': table}
    objects = [('table', {'family': 'inet', 'name': table}),
               ('chain', {**common, 'name': 'output', **CHAIN})]
    objects += [('rule', {**common, 'chain': 'output', 'expr': expr}) for expr in expected]
    if len(rows) != len(objects):
        return 'incorrect policy shape'
    handles = set()
    for (kind, value), (want_kind, want) in zip(rows, objects):
        handle = value.get('handle')
        if kind != want_kind or not uint(handle) or not handle:
            return 'wrong policy object or handle'
        # Chain and rule handles share the table's namespace; the table handle is a separate one (live
        # dump: ``table inet lc_tb2`` handle 2 next to rule handle 2).
        if kind != 'table' and handle in handles:
            return 'duplicate rule handle'
        if kind != 'table':
            handles.add(handle)
        clean = _normalized({key: item for key, item in value.items() if key != 'handle'})
        if canonical(clean) != canonical(want):
            return 'wrong policy order or expression'
    return None


def agent_projection_problem(raw, *, gateway, package):
    """Agent-phase Guard readback (R2 c): the table must equal ``projection(gateway, package)``."""
    return table_readback(raw, table='lc_tb2', expected=projection(gateway, package))


def verifier_projection_problem(raw, *, flag=None):
    """Verifier-phase readback (R2 b): ``lc_verifier`` equals ``projection()``; no leftover ``lc_tb2``."""
    return table_readback(raw, table='lc_verifier', expected=projection(min01_flag=min01(flag)),
                          forbidden=('lc_tb2',))

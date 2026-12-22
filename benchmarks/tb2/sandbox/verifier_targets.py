"""Strict parser for the Host-reviewed verifier probe target authority."""
import ipaddress
import json
import re

from verifier_observability import OPERATIONS
from verifier_policy import PolicyBlocked

TARGET_SCHEMA = 'tb2-verifier-targets/v1'
TARGET_KEYS = frozenset({'phase', 'operation', 'source_family', 'source_address', 'destination_address',
                         'destination_port', 'interface', 'route_profile'})
PHASE = 'verifier'
FAMILIES = (4, 6)
INTERFACE = re.compile('[A-Za-z0-9_.-]{1,15}')
SHA256 = re.compile('[0-9a-f]{64}')


def _no_duplicate_keys(pairs):
    keys = [key for key, _ in pairs]
    if len(keys) != len(set(keys)):
        raise PolicyBlocked('duplicate key in verifier target file')
    return dict(pairs)


def _address(text, family):
    if not isinstance(text, str) or '%' in text:
        raise PolicyBlocked('invalid verifier target address')
    try:
        address = ipaddress.ip_address(text)
    except ValueError:
        raise PolicyBlocked('invalid verifier target address')
    if address.version != family or str(address) != text:
        raise PolicyBlocked('verifier target address family or form mismatch')
    if (address.is_multicast or address.is_unspecified or address.is_link_local
            or (address.version == 6 and address.ipv4_mapped is not None)):
        raise PolicyBlocked('verifier target address class is not allowed')
    return address


def _target(row):
    if not isinstance(row, dict) or set(row) != TARGET_KEYS:
        raise PolicyBlocked('verifier target object keys differ from the reviewed schema')
    if row['phase'] != PHASE:
        raise PolicyBlocked('verifier target phase is not verifier')
    operation = row['operation']
    if not isinstance(operation, str) or operation not in OPERATIONS:
        raise PolicyBlocked('verifier target operation is not approved')
    _, _, port, _ = OPERATIONS[operation]
    family = row['source_family']
    if type(family) is not int or family not in FAMILIES:
        raise PolicyBlocked('verifier target source family is invalid')
    if row['destination_port'] != port or type(row['destination_port']) is not int:
        raise PolicyBlocked('verifier target port is not the approved port')
    source = _address(row['source_address'], family)
    destination = _address(row['destination_address'], family)
    if not isinstance(row['interface'], str) or not INTERFACE.fullmatch(row['interface']):
        raise PolicyBlocked('verifier target interface is invalid')
    if operation in ('verifier_model_port', 'verifier_registry_port'):
        if row['interface'] == 'lo' or source.is_loopback or destination.is_loopback:
            raise PolicyBlocked('verifier model and registry targets may not use loopback')
    if not isinstance(row['route_profile'], str) or not SHA256.fullmatch(row['route_profile']):
        raise PolicyBlocked('verifier target route profile is not a reviewed sha256')
    return row


def parse_targets(data, *, require_complete=True):
    """Parse the exact target file; require_complete demands every operation for both families."""
    if isinstance(data, bytes):
        try:
            data = data.decode('utf-8')
        except UnicodeDecodeError:
            raise PolicyBlocked('verifier target file is not UTF-8')
    try:
        document = json.loads(data, object_pairs_hook=_no_duplicate_keys)
    except ValueError:
        raise PolicyBlocked('verifier target file is not valid JSON')
    if not isinstance(document, dict) or set(document) != {'schema', 'targets'}:
        raise PolicyBlocked('verifier target file keys differ from the reviewed schema')
    if document['schema'] != TARGET_SCHEMA or not isinstance(document['targets'], list):
        raise PolicyBlocked('verifier target schema or targets list is invalid')
    targets = [_target(row) for row in document['targets']]
    keys = [(row['phase'], row['operation'], row['source_family'], row['source_address']) for row in targets]
    if len(keys) != len(set(keys)):
        raise PolicyBlocked('duplicate verifier target')
    if require_complete and not targets:
        raise PolicyBlocked('PRODUCTION_TARGET_UNAUTHORIZED: no reviewed production targets')
    if require_complete:
        expected = {(PHASE, operation, family) for operation in OPERATIONS for family in FAMILIES}
        if {key[:3] for key in keys} != expected:
            raise PolicyBlocked('verifier targets do not cover every operation and family')
    return targets

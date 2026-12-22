"""Prompt-cache fields of one Chat Completions ``usage`` object, read without turning UNKNOWN into 0.

Accepted fields (the wire is OpenAI Chat Completions; semantics checked against the saved provider docs):

* ``prompt_tokens_details.cached_tokens`` -- OpenAI: the cached share of ``prompt_tokens``;
* ``prompt_cache_hit_tokens`` / ``prompt_cache_miss_tokens`` -- DeepSeek: ``prompt_tokens = hit + miss``.

Anthropic ``cache_read_input_tokens`` / ``cache_creation_input_tokens`` are not Chat Completions fields (their
``input_tokens`` excludes the cache), and ``cache_creation_tokens`` is a cache write, not a hit; neither is read.

Precedence: hit + miss, then hit, then miss, then ``cached_tokens``. A hit stated twice
(``cached_tokens`` and ``prompt_cache_hit_tokens``) is counted once and must agree. Values are never clamped,
summed across fields or guessed: an out-of-range or conflicting report is INCONSISTENT and its cache is unknown.
"""
import hashlib
import json

FIELDS = (('prompt_tokens_details', 'cached_tokens'), ('prompt_cache_hit_tokens',), ('prompt_cache_miss_tokens',))
_NAMES = {path: '.'.join(path) for path in FIELDS}
KNOWN = frozenset({'REPORTED_HIT_AND_MISS', 'REPORTED_HIT_ONLY', 'REPORTED_MISS_ONLY', 'REPORTED_CACHED_TOKENS',
                   'REPORTED_ZERO_HIT'})
STATUSES = tuple(sorted(KNOWN)) + ('ABSENT', 'NULL', 'UNPARSEABLE', 'INCONSISTENT', 'NO_USAGE')


def _field(usage, path):
    """(state, value): absent / null / unparseable / reported; ``value`` is the raw value when present."""
    value = usage
    for name in path:
        if not isinstance(value, dict) or name not in value:
            return 'absent', None
        value = value[name]
    if value is None:
        return 'null', None
    if isinstance(value, bool) or not isinstance(value, int) or value < 0:
        return 'unparseable', value
    return 'reported', value


def raw_usage_sha256(usage):
    """Hash of the usage object exactly as parsed (key order kept), so a ledger row is traceable to its bytes' content."""
    return hashlib.sha256(json.dumps(usage, separators=(',', ':'), ensure_ascii=False).encode()).hexdigest()


def cache_fields(usage, input_tokens):
    """Cache columns for a usage object whose ``prompt_tokens`` (``input_tokens``) is a reported non-negative int."""
    raw = {_NAMES[p]: dict(zip(('state', 'value'), _field(usage, p))) for p in FIELDS}
    cached, hit, miss = (raw[_NAMES[p]] for p in FIELDS)
    states = {r['state'] for r in raw.values()}

    def result(status, hit_value=None, miss_value=None, source=None, consistency=None, derived=()):
        known = status in KNOWN
        return {'cached_input_tokens': hit_value if known else None,
                'cache_miss_input_tokens': miss_value if known else None,
                'cache_hit_rate': (hit_value / input_tokens if input_tokens else None) if known else None,
                'cache_usage_status': status, 'cache_usage_source': source, 'cache_consistency': consistency,
                'cache_derived_fields': list(derived), 'cache_raw_fields': raw}

    if 'unparseable' in states:
        return result('UNPARSEABLE', consistency='UNPARSEABLE')
    if states <= {'absent'}:
        return result('ABSENT')
    if states <= {'absent', 'null'}:
        return result('NULL')
    duplicate = cached['state'] == hit['state'] == 'reported'
    if duplicate and cached['value'] != hit['value']:
        return result('INCONSISTENT', consistency='INCONSISTENT_DUPLICATE_HIT',
                      source='prompt_tokens_details.cached_tokens!=prompt_cache_hit_tokens')
    hit_value = hit['value'] if hit['state'] == 'reported' else (cached['value'] if cached['state'] == 'reported' else None)
    hit_name = 'prompt_cache_hit_tokens' if hit['state'] == 'reported' else 'prompt_tokens_details.cached_tokens'
    if duplicate:
        hit_name = 'prompt_cache_hit_tokens=prompt_tokens_details.cached_tokens'
    if hit_value is not None and miss['state'] == 'reported':
        if hit_value + miss['value'] != input_tokens:
            return result('INCONSISTENT', consistency='INCONSISTENT_HIT_PLUS_MISS_NE_INPUT',
                          source=hit_name + '+prompt_cache_miss_tokens')
        status = 'REPORTED_HIT_AND_MISS'
        value = (hit_value, miss['value'], hit_name + '+prompt_cache_miss_tokens', ())
    elif hit_value is not None:
        if hit_value > input_tokens:
            return result('INCONSISTENT', consistency='INCONSISTENT_HIT_GT_INPUT', source=hit_name)
        status = 'REPORTED_HIT_ONLY' if hit['state'] == 'reported' else 'REPORTED_CACHED_TOKENS'
        value = (hit_value, input_tokens - hit_value, hit_name, ('cache_miss_input_tokens = input_tokens - hit',))
    else:
        if miss['value'] > input_tokens:
            return result('INCONSISTENT', consistency='INCONSISTENT_MISS_GT_INPUT', source='prompt_cache_miss_tokens')
        status = 'REPORTED_MISS_ONLY'
        value = (input_tokens - miss['value'], miss['value'], 'prompt_cache_miss_tokens',
                 ('cached_input_tokens = input_tokens - miss',))
    if value[0] == 0:
        status = 'REPORTED_ZERO_HIT'
    return result(status, value[0], value[1], value[2], 'VALID', value[3])


NO_USAGE = {'cached_input_tokens': None, 'cache_miss_input_tokens': None, 'cache_hit_rate': None,
            'cache_usage_status': 'NO_USAGE', 'cache_usage_source': None, 'cache_consistency': None,
            'cache_derived_fields': [], 'cache_raw_fields': None}


def cache_summary(rows):
    """Known-only cache totals over usage-bearing rows. The rate is over the cache-known sample only and says so;
    ``cache_hit_rate`` for the whole scope exists only when every usage-bearing row's cache is known. With no
    cache-known row the ``known_*`` sums are None, not 0 (an empty sample is not a zero hit)."""
    usable = [r for r in rows if r.get('input_tokens') is not None]
    known = [r for r in usable if r.get('cache_usage_status') in KNOWN]
    counts = {}
    for r in rows:
        counts[r.get('cache_usage_status') or 'NO_USAGE'] = counts.get(r.get('cache_usage_status') or 'NO_USAGE', 0) + 1
    return rate_fields({'known_cached_input_tokens': sum(r['cached_input_tokens'] for r in known),
                        'known_cache_miss_input_tokens': sum(r['cache_miss_input_tokens'] for r in known),
                        'cache_known_input_tokens': sum(r['input_tokens'] for r in known),
                        'cache_hit_rate_sample_requests': len(known),
                        'cache_unknown_requests': len(usable) - len(known),
                        'cache_status_counts': dict(sorted(counts.items()))}, len(usable))


SAMPLE_KEYS = ('known_cached_input_tokens', 'known_cache_miss_input_tokens', 'cache_known_input_tokens')


def rate_fields(value, usable_requests):
    """Recompute the rate fields of a (rolled-up) cache summary from its sums; an empty known sample has no sums."""
    if not value.get('cache_hit_rate_sample_requests'):
        value.update(dict.fromkeys(SAMPLE_KEYS))
    sample = value.get('cache_known_input_tokens')
    known = value.get('known_cached_input_tokens')
    rate = known / sample if known is not None and sample else None
    complete = usable_requests is not None and value.get('cache_hit_rate_sample_requests') == usable_requests
    value.update(cache_hit_rate_known_sample=rate,
                 cache_hit_rate=rate if complete and usable_requests else None,
                 cache_hit_rate_scope=None if rate is None else ('ALL_USAGE_REQUESTS' if complete else 'KNOWN_SAMPLE_ONLY'))
    return value


def _int(usage, name):
    value = usage.get(name) if isinstance(usage, dict) else None
    return value if isinstance(value, int) and not isinstance(value, bool) and value >= 0 else None


def usage_rollup(usages):
    """Totals over raw ``usage`` objects (one per request; None/{} for a request without usage) for the analysis
    scripts. Token sums are over usage-bearing requests only and ``usage_missing_requests`` says how many were left
    out; ``cached_input_tokens`` / ``cache_miss_input_tokens`` are None unless every usage-bearing request's cache is
    known, while the ``known_*`` sums and the labelled rate always exist. Nothing absent is counted as 0."""
    rows = []
    for usage in usages:
        prompt, completion = _int(usage, 'prompt_tokens'), _int(usage, 'completion_tokens')
        if prompt is None or completion is None:
            rows.append({'input_tokens': None, **NO_USAGE})
            continue
        rows.append({'input_tokens': prompt, 'output_tokens': completion, **cache_fields(usage, prompt)})
    usable = [r for r in rows if r['input_tokens'] is not None]
    complete = all(r['cache_usage_status'] in KNOWN for r in usable)
    value = cache_summary(rows)
    value.update(requests=len(rows), usage_missing_requests=len(rows) - len(usable),
                 input_tokens=sum(r['input_tokens'] for r in usable),
                 output_tokens=sum(r['output_tokens'] for r in usable),
                 max_input_tokens=max((r['input_tokens'] for r in usable), default=None),
                 cached_input_tokens=value['known_cached_input_tokens'] if complete else None,
                 cache_miss_input_tokens=value['known_cache_miss_input_tokens'] if complete else None,
                 cache_coverage=len([r for r in usable if r['cache_usage_status'] in KNOWN]) / len(usable) if usable else None)
    return value

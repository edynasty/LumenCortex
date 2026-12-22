"""Per-request usage ledger and DeepSeek V4.1 Flash Off-Peak Benchmark Reference Cost for LC TB2 Trials.

Usage comes only from the raw response bytes captured by the model proxy
(``trace/<trial>/attempts/<request>.json`` and its SSE blob): the provider's final
``usage`` chunk. Nothing is estimated. Every proxied HTTP request is a row, so a
request the upstream served but Core rejected and retried is still counted.

Cost is a standardized comparison metric between harnesses, not an actual charge
(Owner rule 2026-11-06). Every request whose wire model is a DeepSeek V4.1 Flash
alias in ``model_prices.json`` (``combo/deepseek-v4.1-flash``, ``deepseek-v4.1-flash``)
is priced at one fixed price, ``DEEPSEEK_V4_1_FLASH_OFF_PEAK``: DeepSeek's official
off-peak rate, the same rate SpecPi's published costs use (USD per 1M tokens: input
cache miss 0.15, input cache hit 0.003, output 0.60). The price never depends on the
request time or on the upstream provider. It is registered under a separate
``lc-tb2`` LiteLLM key through ``litellm.register_model`` and every request is priced
by Harbor's installed-agent function (``Codex._compute_cost_from_pricing`` ->
``litellm.cost_per_token``). The key is a pricing alias only: the request's model,
route and ``actual_provider`` (UNKNOWN for Sub2API's combo group) are recorded
unchanged and never select a price. LiteLLM's own entries never price a request.

``deepseek_offpeak_reference_cost_usd`` is the comparison cost; ``actual_billed_cost_usd``
(the gateway's real charge) is out of scope and stays None/UNKNOWN. Status:

* request: COMPLETE (cached count reported), UPPER_BOUND (cached count not reported:
  Harbor prices all input as cache miss, ``cost_basis: ALL_INPUT_UNCACHED``), or
  UNKNOWN (no usage, no reference price, conflicting records);
* Trial/Job/Cohort: PARTIAL when any request (or Trial) is UNKNOWN -- then the cost is
  None and only ``known_reference_cost_usd`` (the priced subtotal) is given; else
  UPPER_BOUND when any request is UPPER_BOUND; else COMPLETE. UNKNOWN is never 0.

``input_tokens`` follows Harbor's semantics (it includes cached tokens); ``output_tokens``
includes reasoning tokens. ``total_tokens`` is input + output; a provider-reported
``total_tokens`` that differs is kept as ``provider_reported_total_tokens`` with the delta.

Cache fields come from ``cache_usage.cache_fields`` (one parser for every TB2 script):
``cached_input_tokens`` / ``cache_miss_input_tokens`` / ``cache_hit_rate`` are None unless
``cache_usage_status`` is a REPORTED_* status; ABSENT, NULL, UNPARSEABLE, INCONSISTENT and
NO_USAGE are never priced as a 0-token hit. Summaries keep complete totals (None if any
usage-bearing request's cache is unknown) apart from ``known_*`` sums, and label the rate
``KNOWN_SAMPLE_ONLY`` unless every usage-bearing request is cache-known.
``cache_savings_usd`` is Harbor's all-uncached cost minus the priced cost, cache-known rows only.
"""
from datetime import date, datetime
import hashlib
import json
import logging
import os
from pathlib import Path
from types import SimpleNamespace

os.environ.setdefault('LITELLM_LOCAL_MODEL_COST_MAP', 'True')

import cache_usage

SCHEMA = 'lc-tb2-model-usage/5'                       # /5: cache_usage_status vocabulary, cache miss/hit-rate/raw usage
COSTS_SCHEMA = 'lc-tb2-offpeak-reference-costs/2'     # /2: known-only cache sums, coverage and labelled hit rate
REGISTRY_SCHEMA = 'lc-tb2-model-prices/3'
PRICE_REGISTRY = Path(__file__).with_name('model_prices.json')
OFFICIAL_FUNCTION = 'harbor.agents.installed.codex.Codex._compute_cost_from_pricing -> litellm.cost_per_token'
PRICING_BASIS = 'DEEPSEEK_V4_1_FLASH_OFF_PEAK'
COST_FIELD = 'deepseek_offpeak_reference_cost_usd'
UNKNOWN = 'UNKNOWN'
# The formal route is Sub2API's combo group over third-party upstream accounts: the provider that served a
# request is not attributable from the captured response. It is recorded and never affects the reference price.
FORMAL_ROUTE_PROVIDER = UNKNOWN
_ENTRY_FIELDS = ('id', 'pricing_basis', 'pricing_version', 'pricing_effective_date', 'canonical_model_id', 'litellm_key')
_SOURCE_FIELDS = ('role', 'url', 'retrieved_at', 'evidence_path', 'evidence_sha256')
_RATE_KEYS = (('input_cache_miss', 'input_cost_per_token'), ('input_cache_hit', 'cache_read_input_token_cost'),
              ('output', 'output_cost_per_token'))
# DeepSeek V4.1 Flash official off-peak rate (USD per 1M tokens), the only price this basis allows.
OFF_PEAK_USD_PER_1M = {'input_cache_miss': 0.15, 'input_cache_hit': 0.003, 'output': 0.60}
EVIDENCE_DIR = 'price_evidence'
_TIME_DEPENDENT = 'off_peak_pricing'
_FLAT_ENTRY_FIELDS = frozenset({'litellm_provider', 'mode', 'input_cost_per_token', 'output_cost_per_token',
                                'cache_read_input_token_cost', 'cache_creation_input_token_cost',
                                'max_tokens', 'max_input_tokens', 'max_output_tokens'})
_TOKEN_KEYS = ('model_requests', 'successful_requests', 'failed_requests', 'usage_missing_requests', 'priced_requests',
               'input_tokens', 'cached_input_tokens', 'cache_miss_input_tokens', 'cache_reported_requests',
               'cache_unknown_requests', 'known_cached_input_tokens', 'known_cache_miss_input_tokens',
               'cache_known_input_tokens', 'cache_hit_rate_sample_requests', 'known_cache_savings_usd', 'output_tokens',
               'reasoning_tokens', 'total_tokens', 'provider_reported_total_tokens', 'total_tokens_delta',
               'total_tokens_delta_requests')


def pricing_key(model):
    """Harbor's resolution order; None when LiteLLM has no entry."""
    import litellm
    if not model:
        return None
    return next((k for k in (model, model.split('/', 1)[-1]) if litellm.model_cost.get(k)), None)


def official_cost(model, prompt_tokens, completion_tokens, cached_tokens):
    """Harbor's own function; the registered price is flat (no off_peak_pricing), so the clock never matters."""
    from harbor.agents.installed.codex import Codex
    caller = SimpleNamespace(model_name=model, logger=logging.getLogger('lc.official_cost'))
    return Codex._compute_cost_from_pricing(caller, prompt_tokens=prompt_tokens, completion_tokens=completion_tokens,
                                            cached_tokens=cached_tokens, cache_write_tokens=0, model_name=model)


def _is_price(value):
    return isinstance(value, (int, float)) and not isinstance(value, bool)


def _prices_are_numbers(value, priced=False):
    """Every price (also nested, e.g. tiered_pricing) is a number; LiteLLM would read anything else as 0 or skip it."""
    if isinstance(value, list):
        return all(_prices_are_numbers(item, priced) for item in value)
    if isinstance(value, dict):
        return all(_prices_are_numbers(item, priced or (isinstance(key, str) and '_cost' in key)) for key, item in value.items())
    return _is_price(value) if priced else True


def load_price_registry(path=PRICE_REGISTRY):
    """Fixed benchmark prices with saved evidence. Each entry is registered with LiteLLM and must be priceable by Harbor."""
    import litellm
    data = json.loads(Path(path).read_text())
    if not isinstance(data, dict) or data.get('schema') != REGISTRY_SCHEMA or not isinstance(data.get('entries'), list):
        raise ValueError('price registry schema differs from ' + REGISTRY_SCHEMA)
    entries, aliases = [], {}
    for entry in data['entries']:
        # Malformed shapes are ValueError too, so a caller that tolerates a bad registry sees one error type.
        if not isinstance(entry, dict) or not isinstance(entry.get('litellm_entry'), dict) \
                or not isinstance(entry.get('usd_per_1m_tokens'), dict) \
                or not isinstance(entry.get('wire_models'), list) or not entry['wire_models'] \
                or not all(isinstance(m, str) and m for m in entry['wire_models']) \
                or not isinstance(entry.get('price_sources'), list) or not entry['price_sources'] \
                or not all(isinstance(s, dict) for s in entry['price_sources']) \
                or not all(isinstance(entry.get(f), str) and entry[f] for f in _ENTRY_FIELDS):
            raise ValueError('price entry %r is malformed or incomplete' % (entry.get('id') if isinstance(entry, dict) else entry))
        if entry['pricing_basis'] != PRICING_BASIS:
            raise ValueError('price entry %r has pricing_basis %r, not %s' % (entry['id'], entry['pricing_basis'], PRICING_BASIS))
        prices = entry['litellm_entry']
        provider_prefix = '%s/lc-tb2/' % prices.get('litellm_provider')
        if not (entry['litellm_key'].startswith('lc-tb2/') or entry['litellm_key'].startswith(provider_prefix)):
            raise ValueError('price entry %r needs an lc-tb2/ (or <litellm_provider>/lc-tb2/) LiteLLM key' % entry['id'])
        # A missing cache price would make LiteLLM bill cached input at the full input rate; state it explicitly.
        if not all(_is_price(prices.get(f)) for _, f in _RATE_KEYS) \
                or not isinstance(prices.get('litellm_provider'), str) or not prices['litellm_provider'] \
                or not _prices_are_numbers(prices):
            raise ValueError('price entry %r is not a complete LiteLLM model_cost entry' % entry['id'])
        if _TIME_DEPENDENT in prices:
            raise ValueError('price entry %r is time-of-day dependent; a benchmark price is one fixed rate' % entry['id'])
        # Only the flat rates and descriptive metadata: any tiered, threshold (e.g. *_above_200k_tokens), priority or
        # other rate field would let LiteLLM charge something other than the one off-peak price.
        extra = set(prices) - _FLAT_ENTRY_FIELDS
        if extra or prices.get('cache_creation_input_token_cost', 0) != 0:
            raise ValueError('price entry %r has fields beyond one flat rate: %s' % (entry['id'], sorted(extra) or
                                                                                     ['cache_creation_input_token_cost']))
        stated = entry['usd_per_1m_tokens']
        if set(stated) != {name for name, _ in _RATE_KEYS} \
                or not all(_is_price(stated[name]) and abs(stated[name] - prices[f] * 1e6) <= 1e-9 for name, f in _RATE_KEYS):
            raise ValueError('price entry %r usd_per_1m_tokens differs from its LiteLLM per-token prices' % entry['id'])
        if any(abs(stated[name] - OFF_PEAK_USD_PER_1M[name]) > 1e-12 for name in OFF_PEAK_USD_PER_1M):
            raise ValueError('price entry %r is not the %s rate %r' % (entry['id'], PRICING_BASIS, OFF_PEAK_USD_PER_1M))
        try:
            date.fromisoformat(entry['pricing_effective_date'])
        except ValueError:
            raise ValueError('price entry %r pricing_effective_date is not an ISO date' % entry['id']) from None
        evidence_root = (Path(path).parent / EVIDENCE_DIR).resolve()
        for source in entry['price_sources']:
            if not all(isinstance(source.get(f), str) and source[f] for f in _SOURCE_FIELDS):
                raise ValueError('price entry %r has a price source without %s' % (entry['id'], ', '.join(_SOURCE_FIELDS)))
            try:
                datetime.fromisoformat(source['retrieved_at'])
            except ValueError:
                raise ValueError('price entry %r source retrieved_at is not an ISO time' % entry['id']) from None
            evidence = (Path(path).parent / source['evidence_path']).resolve()
            if not evidence.is_relative_to(evidence_root):
                raise ValueError('price entry %r evidence %s is outside %s/' % (entry['id'], source['evidence_path'], EVIDENCE_DIR))
            if not evidence.is_file() or hashlib.sha256(evidence.read_bytes()).hexdigest() != source['evidence_sha256']:
                raise ValueError('price entry %r evidence %s is missing or differs from its sha256' % (entry['id'], source['evidence_path']))
        for other in entries:
            if other['litellm_key'] == entry['litellm_key'] or other['id'] == entry['id']:
                raise ValueError('duplicate price entry ' + entry['id'])
        for model in entry['wire_models']:
            if model in aliases:
                raise ValueError('wire model %s has two benchmark prices (%s, %s)' % (model, aliases[model], entry['id']))
            aliases[model] = entry['id']
        existing = litellm.model_cost.get(entry['litellm_key'])
        if existing is not None and any(existing.get(k) != v for k, v in prices.items()):
            raise ValueError('LiteLLM already holds a different price for ' + entry['litellm_key'])
        litellm.register_model({entry['litellm_key']: dict(prices)})
        if pricing_key(entry['litellm_key']) != entry['litellm_key'] or official_cost(entry['litellm_key'], 1000, 100, 0) is None:
            raise ValueError('Harbor pricing cannot use registered entry ' + entry['id'])
        entries.append(entry)
    return entries


def resolve_price(request_model, response_models, registry):
    """(pricing_key, mapping record or None, UNKNOWN reason or None) for the wire model the request named.

    A response that names a model outside the entry's aliases is not priced: the benchmark price is for one model."""
    if not request_model:
        return None, None, 'model_unknown'
    entry = next((e for e in registry if request_model in e['wire_models']), None)
    if entry is None:
        return None, None, 'no_reference_price'
    if any(m not in entry['wire_models'] and m != entry['canonical_model_id'] for m in response_models or []):
        return None, None, 'response_model_outside_price_alias'
    return entry['litellm_key'], {'kind': 'BENCHMARK_PRICING_ALIAS', 'entry_id': entry['id'], 'wire_model': request_model,
                                  'canonical_model_id': entry['canonical_model_id'], 'pricing_basis': entry['pricing_basis'],
                                  'pricing_version': entry['pricing_version'],
                                  'pricing_effective_date': entry['pricing_effective_date'],
                                  'pricing_source': entry['price_sources'][0]['url']}, None


def parse_response(raw):
    """(usage, models, finish_reason, error, done) from raw SSE or a JSON body."""
    usage, models, finish, error, done = None, [], None, None, False
    text = raw.decode('utf-8', 'replace')
    events = [line[5:].strip() for line in text.splitlines() if line.startswith('data:')]
    if not events and text.strip():
        events = [text.strip()]
    for data in events:
        if data == '[DONE]':
            done = True
            continue
        try:
            chunk = json.loads(data)
        except ValueError:
            continue
        if not isinstance(chunk, dict):
            continue
        if chunk.get('model') and chunk['model'] not in models:
            models.append(chunk['model'])
        if chunk.get('usage'):
            usage = chunk['usage']
        if chunk.get('error'):
            error = chunk['error']
        for choice in chunk.get('choices') or []:
            if choice.get('finish_reason'):
                finish = choice['finish_reason']
    return usage, models, finish, error, done


def _count(container, *path):
    """(value, state): state is reported / absent / null / unparseable; value only when reported."""
    value = container
    for name in path:
        if not isinstance(value, dict) or name not in value:
            return None, 'absent'
        value = value[name]
    if value is None:
        return None, 'null'
    if isinstance(value, bool) or not isinstance(value, int) or value < 0:
        return None, 'unparseable'
    return value, 'reported'


def _usage_fields(usage):
    if not isinstance(usage, dict):
        return None
    prompt, _ = _count(usage, 'prompt_tokens')
    completion, _ = _count(usage, 'completion_tokens')
    if prompt is None or completion is None:
        return None
    cache = cache_usage.cache_fields(usage, prompt)
    reasoning, reasoning_state = _count(usage, 'completion_tokens_details', 'reasoning_tokens')
    reported_total, total_state = _count(usage, 'total_tokens')
    # A field the provider did not report (or reported unparseably / inconsistently) is UNKNOWN, never 0.
    # total_tokens is input + output (input includes cached, output includes reasoning); a different provider
    # total is kept apart. ``raw_usage`` is the provider's object as parsed, hashed into ``raw_usage_sha256``.
    return {'input_tokens': prompt, 'output_tokens': completion,
            'reasoning_tokens': reasoning, 'total_tokens': prompt + completion,
            'provider_reported_total_tokens': reported_total,
            'total_tokens_delta': None if reported_total is None else reported_total - prompt - completion,
            **cache, 'raw_usage': usage, 'raw_usage_sha256': cache_usage.raw_usage_sha256(usage),
            'field_states': {'cached_input_tokens': _CACHE_FIELD_STATE[cache['cache_usage_status']],
                             'reasoning_tokens': reasoning_state, 'provider_reported_total_tokens': total_state}}


# Coarse per-field state of the cache count (the detailed reason is ``cache_usage_status``).
_CACHE_FIELD_STATE = dict({s: 'reported' for s in cache_usage.KNOWN}, ABSENT='absent', NULL='null',
                          UNPARSEABLE='unparseable', INCONSISTENT='inconsistent')


_NO_USAGE = {'input_tokens': None, 'output_tokens': None, 'reasoning_tokens': None,
             'total_tokens': None, 'provider_reported_total_tokens': None, 'total_tokens_delta': None,
             **cache_usage.NO_USAGE, 'raw_usage': None, 'raw_usage_sha256': None, 'cache_savings_usd': None,
             'field_states': None}


def _unknown(row, cost_status, **fields):
    row.update(_NO_USAGE)
    row.update(fields, cost_status=cost_status, reference_cost_status=UNKNOWN, cost_basis=None, **{COST_FIELD: None})
    return row


def request_rows(trace_dir, *, run_id, session_id=None, actual_provider=FORMAL_ROUTE_PROVIDER, route=None, registry=None):
    """One row per proxied HTTP request of one Trial, including failures and open requests."""
    if registry is None:
        registry = load_price_registry()
    trace_dir = Path(trace_dir)
    started = {}
    index = trace_dir / 'attempts' / 'index.jsonl'
    for line in (index.read_text().splitlines() if index.is_file() else []):
        row = json.loads(line)
        started.setdefault((row['request_id'], row.get('attempt', 0)), []).append(row)
    records = {}
    for path in sorted((trace_dir / 'attempts').glob('*.json')):
        record = json.loads(path.read_text())
        records.setdefault((record['request_id'], record.get('attempt', 0)), []).append((path, record))
    rows = []
    for key in sorted(set(started) | set(records), key=lambda k: (started.get(k, [{}])[0].get('began_at') or 0, k)):
        request_id, attempt = key
        found = records.get(key, [])
        row = {'schema': SCHEMA, 'request_id': request_id, 'attempt': attempt, 'run_id': run_id,
               'trial_id': (found[0][1] if found else started[key][0]).get('trial_id'), 'session_id': session_id,
               'actual_provider': actual_provider, 'route': route, 'pricing_basis': PRICING_BASIS,
               'actual_billed_cost_usd': None, 'actual_billed_cost_status': UNKNOWN,
               'pricing_key': None, 'price_mapping': None, 'price_unknown_reason': None, 'pricing_version': None,
               'pricing_effective_date': None, 'pricing_source': None,
               # The gateway exposes no route/account label in the response; nothing is inferred in its place.
               'provider_route_id': None,
               'duplicate_start_records': max(0, len(started.get(key, [])) - 1)}
        if len(found) > 1 and len({json.dumps(r, sort_keys=True) for _, r in found}) > 1:
            rows.append(_unknown(row, 'UNKNOWN_DUPLICATE_CONFLICT', status='DUPLICATE_CONFLICT', usage_source='MISSING'))
            continue
        if not found:
            rows.append(_unknown(row, 'UNKNOWN_USAGE_MISSING', http_status=None, classification='OPEN_OR_UNCLOSED',
                                 usage_source='MISSING'))
            continue
        record = found[0][1]
        protocol = record.get('protocol') or {}
        raw_usage, models, finish, error = None, [], protocol.get('finish_reason'), protocol.get('error')
        blob = (record.get('response_ref') or {}).get('blob')
        source = 'MISSING'
        if blob and (trace_dir / blob).is_file():
            raw = (trace_dir / blob).read_bytes()
            if hashlib.sha256(raw).hexdigest() != record['response_ref']['sha256']:
                raise ValueError('raw response blob hash mismatch: ' + request_id)
            raw_usage, models, finish_raw, error_raw, _ = parse_response(raw)
            finish, error = finish_raw or finish, error_raw or error
            if raw_usage:
                source = 'raw_sse_final_usage_chunk' if protocol.get('stream') else 'raw_json_usage'
        if raw_usage is None and protocol.get('usage'):
            raw_usage, source = protocol['usage'], 'trace_protocol_usage'
        fields = _usage_fields(raw_usage)
        request_model = None
        request_blob = (record.get('request_ref') or {}).get('blob')
        if request_blob and (trace_dir / request_blob).is_file():
            try:
                request_model = json.loads((trace_dir / request_blob).read_bytes()).get('model')
            except ValueError:
                pass
        # The wire model the request named is the priced model; without a request body only the response names it.
        model = request_model or (models[-1] if models else None)
        row.update(http_status=record.get('status'), classification=record.get('classification'),
                   request_model=request_model, response_models=models, model=model, finish_reason=finish,
                   error=error if error is None or isinstance(error, (str, dict)) else str(error),
                   began_at=record.get('began_at'), ended_at=record.get('ended_at'),
                   upstream_request_id=(record.get('headers_safe') or {}).get('x-request-id'),
                   raw_response_sha256=(record.get('response_ref') or {}).get('sha256'),
                   usage_source=source if fields else 'MISSING',
                   protocol_usage_matches_raw=(protocol.get('usage') == raw_usage) if protocol.get('usage') and source.startswith('raw') else None)
        key, mapping, reason = resolve_price(model, models, registry)
        row.update(pricing_key=key, price_mapping=mapping, price_unknown_reason=reason,
                   pricing_version=mapping and mapping['pricing_version'],
                   pricing_effective_date=mapping and mapping['pricing_effective_date'],
                   pricing_source=mapping and mapping['pricing_source'])
        if fields is None:
            rows.append(_unknown(row, 'UNKNOWN_USAGE_MISSING'))
            continue
        row.update(fields)
        # Harbor's function prices an unknown cache count as no cache (``cached_tokens or 0``): all input at the
        # cache-miss rate, an upper bound. Reasoning is part of completion_tokens and is not passed again.
        cost = official_cost(key, fields['input_tokens'], fields['output_tokens'], fields['cached_input_tokens']) if key else None
        reported = fields['cached_input_tokens'] is not None
        # Savings = Harbor's cost with every input token uncached minus the cost actually computed, both from the
        # same function; only for a known cache count.
        savings = None
        if cost is not None and reported:
            uncached = official_cost(key, fields['input_tokens'], fields['output_tokens'], 0)
            savings = None if uncached is None else uncached - cost
        row.update(cost_status='PRICED' if cost is not None else ('UNKNOWN_MODEL_PRICE' if key is None else 'UNKNOWN_PRICING_FAILED'),
                   reference_cost_status=UNKNOWN if cost is None else ('COMPLETE' if reported else 'UPPER_BOUND'),
                   cost_basis=None if cost is None else ('CACHE_REPORTED' if reported else 'ALL_INPUT_UNCACHED'),
                   cache_savings_usd=savings, **{COST_FIELD: cost})
        rows.append(row)
    return rows


def _sum(values):
    values = [v for v in values if v is not None]
    return sum(values) if values else None


def _ratio(part, whole):
    return None if part is None or not whole else part / whole


def _status(parts, unknown):
    """Aggregate status from part statuses: any UNKNOWN/PARTIAL -> PARTIAL, any UPPER_BOUND -> UPPER_BOUND."""
    if unknown or not parts or any(s in (UNKNOWN, 'PARTIAL', 'NO_REQUESTS') for s in parts):
        return 'PARTIAL'
    return 'UPPER_BOUND' if 'UPPER_BOUND' in parts else 'COMPLETE'


def _basis(values):
    values = {v for v in values if v}
    if not values:
        return None
    return values.pop() if len(values) == 1 else 'MIXED_CACHE_REPORTED_AND_ALL_INPUT_UNCACHED'


def summarize(rows):
    """Totals reconstructible from ``rows``; the reference cost is None unless every request is priced."""
    usable = [r for r in rows if r.get('input_tokens') is not None]
    priced = [r for r in rows if r.get(COST_FIELD) is not None]
    reasoning = [r.get('reasoning_tokens') for r in usable]
    reported_totals = [r.get('provider_reported_total_tokens') for r in usable]
    status = 'NO_REQUESTS' if not rows else _status([r['reference_cost_status'] for r in rows], False)
    known = _sum(r[COST_FIELD] for r in priced)
    return {
        'trials': 1,
        'model_requests': len(rows),
        'successful_requests': sum(1 for r in rows if r.get('http_status') == 200 and r.get('classification') == 'completed'),
        'failed_requests': sum(1 for r in rows if not (r.get('http_status') == 200 and r.get('classification') == 'completed')),
        'usage_missing_requests': len(rows) - len(usable),
        'priced_requests': len(priced),
        'input_tokens': sum(r['input_tokens'] for r in usable),
        # Complete totals only when there is a usage-bearing request and every one has a known cache; the known_*
        # sums always exist (with cache_unknown_requests saying how much they leave out). No sample is not a zero.
        'cached_input_tokens': sum(r['cached_input_tokens'] for r in usable)
        if usable and all(r['cached_input_tokens'] is not None for r in usable) else None,
        'cache_miss_input_tokens': sum(r['cache_miss_input_tokens'] for r in usable)
        if usable and all(r['cache_miss_input_tokens'] is not None for r in usable) else None,
        'cache_reported_requests': sum(1 for r in usable if r['cached_input_tokens'] is not None),
        **cache_usage.cache_summary(rows),
        'known_cache_savings_usd': _sum(r.get('cache_savings_usd') for r in priced),
        'output_tokens': sum(r['output_tokens'] for r in usable),
        'reasoning_tokens': sum(reasoning) if usable and all(v is not None for v in reasoning) else None,
        'total_tokens': sum(r['total_tokens'] for r in usable),
        'provider_reported_total_tokens': sum(reported_totals) if all(v is not None for v in reported_totals) else None,
        'total_tokens_delta': sum(r['total_tokens_delta'] for r in usable)
        if all(r.get('total_tokens_delta') is not None for r in usable) else None,
        'total_tokens_delta_requests': sum(1 for r in usable if r.get('total_tokens_delta')),
        'models': sorted({r.get('model') for r in rows if r.get('model')}),
        'pricing_keys': sorted({r.get('pricing_key') for r in rows if r.get('pricing_key')}),
        'cost_statuses': sorted({r['cost_status'] for r in rows}),
        'price_unknown_reasons': sorted({r['price_unknown_reason'] for r in rows if r.get('price_unknown_reason')}),
        'pricing_basis': PRICING_BASIS,
        'reference_cost_status': status,
        COST_FIELD: known if status in ('COMPLETE', 'UPPER_BOUND') else None,
        'known_reference_cost_usd': known,
        'cost_basis': _basis(r.get('cost_basis') for r in priced),
        'actual_billed_cost_usd': None,
        'actual_billed_cost_status': UNKNOWN,
        'no_trace_trials': 0,
    } | _coverage(len(rows), len(priced), len(usable), sum(1 for r in usable if r['cached_input_tokens'] is not None))


def _coverage(requests, priced, usable, cache_reported):
    return {'cost_coverage': _ratio(priced, requests), 'cache_coverage': _ratio(cache_reported, usable)}


def no_trace_summary():
    """A Trial without a proxy trace: whether and how much it requested is unprovable, so every count is UNKNOWN."""
    value = summarize([])
    value.update({k: None for k in _TOKEN_KEYS}, cost_coverage=None, cache_coverage=None, cost_statuses=['UNKNOWN_NO_TRACE'],
                 reference_cost_status='PARTIAL', known_reference_cost_usd=None, no_trace_trials=1,
                 cache_status_counts={}, cache_hit_rate_known_sample=None, cache_hit_rate=None, cache_hit_rate_scope=None)
    return value


def roll_up(parts):
    """Job/Cohort totals from Trial (or Job) summaries; any UNKNOWN part keeps the reference cost None (PARTIAL)."""
    total = {k: sum(p[k] for p in parts) if parts and all(p.get(k) is not None for p in parts) else None for k in _TOKEN_KEYS}
    # Complete cache totals are over usage-bearing requests: a part with no usage-bearing request (every request
    # failed) has no cache sample and neither completes nor voids them; a part of unknown size (no trace) voids them.
    sampled = [p for p in parts if p.get('model_requests') is None or p['model_requests'] - p['usage_missing_requests']]
    for key in ('cached_input_tokens', 'cache_miss_input_tokens'):
        total[key] = sum(p[key] for p in sampled) if sampled and all(p.get(key) is not None for p in sampled) else None
    status = _status([p['reference_cost_status'] for p in parts], False)
    known = _sum(p['known_reference_cost_usd'] for p in parts)
    usable = None if total['model_requests'] is None else total['model_requests'] - total['usage_missing_requests']
    total.update(trials=sum(p.get('trials', 1) for p in parts),
                 pricing_basis=PRICING_BASIS, reference_cost_status=status,
                 known_reference_cost_usd=known, cost_basis=_basis(p.get('cost_basis') for p in parts),
                 actual_billed_cost_usd=None, actual_billed_cost_status=UNKNOWN,
                 no_trace_trials=sum(p.get('no_trace_trials', 0) for p in parts),
                 cost_statuses=sorted({s for p in parts for s in p['cost_statuses']}),
                 price_unknown_reasons=sorted({s for p in parts for s in p.get('price_unknown_reasons', [])}),
                 models=sorted({m for p in parts for m in p['models']}),
                 pricing_keys=sorted({k for p in parts for k in p.get('pricing_keys', [])}),
                 **{COST_FIELD: known if status in ('COMPLETE', 'UPPER_BOUND') else None})
    total.update(_coverage(total['model_requests'], total['priced_requests'], usable, total['cache_reported_requests']))
    counts = {}
    for p in parts:
        for name, n in (p.get('cache_status_counts') or {}).items():
            counts[name] = counts.get(name, 0) + n
    total['cache_status_counts'] = dict(sorted(counts.items()))
    # Known-only sums skip an UNKNOWN part (e.g. a Trial without trace) instead of becoming None; the rate built
    # from them is then labelled KNOWN_SAMPLE_ONLY because ``usable`` is None or larger than the sample.
    for key in _KNOWN_KEYS:
        total[key] = _sum(p.get(key) for p in parts)
    return cache_usage.rate_fields(total, usable)


_KNOWN_KEYS = ('known_cached_input_tokens', 'known_cache_miss_input_tokens', 'cache_known_input_tokens',
               'cache_hit_rate_sample_requests', 'known_cache_savings_usd')


def populate_context(context, rows, ledger_path):
    """Harbor-native fields on AgentContext plus a stable reference to the request-level sidecar.

    Harbor's ``cost_usd`` carries the Off-Peak Benchmark Reference Cost (None when PARTIAL); it is not the
    gateway's charge, which stays UNKNOWN."""
    from harbor.models.agent.context import ModelUsage
    summary = summarize(rows)
    context.n_input_tokens = summary['input_tokens']
    context.n_cache_tokens = summary['cached_input_tokens']
    context.n_output_tokens = summary['output_tokens']
    context.cost_usd = summary[COST_FIELD]
    by_model = {}
    for row in rows:
        if row.get('model'):
            by_model.setdefault(row['model'], []).append(row)
    # A request with no attributable model (e.g. still open) leaves every model's cost UNKNOWN.
    unattributed = any(not row.get('model') for row in rows)
    # Harbor's ModelUsage.n_cache_tokens is a required int and cannot say UNKNOWN; when any request's cache count
    # is unknown (unreported, or no usage at all) the per-model breakdown is left to the request-level ledger.
    if summary['cache_unknown_requests'] or summary['usage_missing_requests'] or summary['cached_input_tokens'] is None:
        context.model_usage = None
    else:
        context.model_usage = {model: ModelUsage(**{name: sum(r[field] for r in group if r.get(field) is not None)
                                                    for name, field in (('n_input_tokens', 'input_tokens'),
                                                                        ('n_cache_tokens', 'cached_input_tokens'),
                                                                        ('n_output_tokens', 'output_tokens'))},
                                                 cost_usd=None if unattributed else summarize(group)[COST_FIELD])
                               for model, group in by_model.items()} or None
    data = Path(ledger_path).read_bytes()
    return {'schema': SCHEMA, 'path': str(ledger_path), 'sha256': hashlib.sha256(data).hexdigest(),
            'official_function': OFFICIAL_FUNCTION,
            'cost_usd_basis': '%s (%s benchmark reference price, status %s), not an actual charge'
                              % (COST_FIELD, PRICING_BASIS, summary['reference_cost_status']),
            'summary': summary}


def write_ledger(rows, path):
    path = Path(path)
    path.write_text(''.join(json.dumps(r, sort_keys=True) + '\n' for r in rows))
    return path


def job_costs(job_dir, trace_root, trial_names, *, cohort_id, actual_provider=FORMAL_ROUTE_PROVIDER, route=None, registry=None):
    """Strict Job sidecar re-derived from the proxy trace of every Trial in the Job (not from Harbor results)."""
    if registry is None:
        registry = load_price_registry()
    trials = {}
    for name in sorted(trial_names):
        trace = Path(trace_root) / name
        trials[name] = summarize(request_rows(trace, run_id=cohort_id, actual_provider=actual_provider, route=route,
                                              registry=registry)) if trace.is_dir() else no_trace_summary()
    value = {'schema': COSTS_SCHEMA, 'level': 'job', 'cohort_id': cohort_id, 'job_name': Path(job_dir).name,
             'official_function': OFFICIAL_FUNCTION, 'pricing_basis': PRICING_BASIS, 'trials': trials,
             'summary': roll_up(list(trials.values()))}
    (Path(job_dir) / 'OFFICIAL_COSTS.json').write_text(json.dumps(value, indent=2, sort_keys=True) + '\n')
    return value


def cohort_costs(jobs_dir, cohort_id, output, *, expected_trials):
    """Cohort sidecar: roll-up of every Job sidecar of this cohort under ``jobs_dir``.

    ``expected_trials`` is the cohort's frozen Slot count. A Job without a sidecar (historical, interrupted, or
    whose cost step failed) would silently drop out, so a Trial count that differs makes the cohort PARTIAL."""
    jobs, found = {}, 0
    for path in sorted(Path(jobs_dir).glob('*/OFFICIAL_COSTS.json')):
        value = json.loads(path.read_text())
        if value.get('schema') == COSTS_SCHEMA and value.get('cohort_id') == cohort_id:
            jobs[value['job_name']] = value['summary']
            found += len(value['trials'])
    summary = roll_up(list(jobs.values())) if jobs else None
    if summary is not None:
        # Token/request totals cover only Trials with a sidecar; a partial cohort is labelled, and its cost is None.
        summary['token_coverage'] = 'COMPLETE' if found == expected_trials else 'PARTIAL'
        summary['trial_coverage'] = _ratio(found, expected_trials)
        if found != expected_trials:
            summary.update(reference_cost_status='PARTIAL', cost_statuses=sorted(set(summary['cost_statuses'])
                                                                                 | {'UNKNOWN_TRIALS_WITHOUT_COST_SIDECAR'}),
                           # Missing Trials: complete cache totals, unknown count and coverage are unknown; the
                           # known_* sums stay and the hit rate covers a known sample only.
                           cached_input_tokens=None, cache_miss_input_tokens=None, cache_unknown_requests=None,
                           cache_coverage=None, **{COST_FIELD: None})
            cache_usage.rate_fields(summary, None)
    value = {'schema': COSTS_SCHEMA, 'level': 'cohort', 'cohort_id': cohort_id, 'official_function': OFFICIAL_FUNCTION,
             'pricing_basis': PRICING_BASIS, 'expected_trials': expected_trials, 'trials_with_sidecar': found,
             'jobs': jobs, 'summary': summary}
    Path(output).write_text(json.dumps(value, indent=2, sort_keys=True) + '\n')
    return value

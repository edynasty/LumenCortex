"""Cache usage: one parser from the raw SSE to the Cohort sidecar; real strict proxy over a fake upstream, no model request.

The ``# N`` comment above a test names the cache scenarios (LC-TB2-CACHE-OBSERVABILITY-FIX-001, section 9) it covers.
"""
import contextlib
import hashlib
import io
import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest import mock

import cache_usage
import official_cost
from test_official_cost import COST, MODEL, OFF_CACHE, OFF_IN, OFF_OUT, REFERENCE_KEY, REGISTRY, Harness, oracle, sse

from harbor.models.agent.context import AgentContext

TB2 = Path(__file__).resolve().parents[1]
sys.path[:0] = [str(TB2), str(TB2 / 'analysis')]
import analyze_tb2  # noqa: E402
import collect_w13  # noqa: E402
import export_w13_evidence  # noqa: E402


def u(prompt=1000, completion=10, **cache):
    value = {'prompt_tokens': prompt, 'completion_tokens': completion, 'total_tokens': prompt + completion}
    value.update(cache)
    return value


def fields(usage):
    return official_cost._usage_fields(usage)


def summary_of(f):
    return (f['cached_input_tokens'], f['cache_miss_input_tokens'], f['cache_usage_status'], f['cache_consistency'])


class CacheFieldTests(unittest.TestCase):
    # 1, 5: OpenAI cached_tokens (a hit), miss derived and marked as derived
    def test_cached_tokens_is_a_hit_with_a_derived_miss(self):
        f = fields(u(prompt_tokens_details={'cached_tokens': 600}))
        self.assertEqual(summary_of(f), (600, 400, 'REPORTED_CACHED_TOKENS', 'VALID'))
        self.assertEqual((f['cache_usage_source'], f['cache_derived_fields']),
                         ('prompt_tokens_details.cached_tokens', ['cache_miss_input_tokens = input_tokens - hit']))
        self.assertAlmostEqual(f['cache_hit_rate'], 0.6)

    # 2, 5: DeepSeek hit only
    def test_hit_only(self):
        f = fields(u(prompt_cache_hit_tokens=700))
        self.assertEqual(summary_of(f), (700, 300, 'REPORTED_HIT_ONLY', 'VALID'))
        self.assertEqual(f['cache_usage_source'], 'prompt_cache_hit_tokens')

    # 3, 6: DeepSeek miss only -> hit derived
    def test_miss_only(self):
        f = fields(u(prompt_cache_miss_tokens=250))
        self.assertEqual(summary_of(f), (750, 250, 'REPORTED_MISS_ONLY', 'VALID'))
        self.assertEqual(f['cache_derived_fields'], ['cached_input_tokens = input_tokens - miss'])

    # 4: hit and miss, checked against prompt_tokens, nothing derived
    def test_hit_and_miss(self):
        f = fields(u(prompt_cache_hit_tokens=900, prompt_cache_miss_tokens=100))
        self.assertEqual(summary_of(f), (900, 100, 'REPORTED_HIT_AND_MISS', 'VALID'))
        self.assertEqual((f['cache_usage_source'], f['cache_derived_fields']),
                         ('prompt_cache_hit_tokens+prompt_cache_miss_tokens', []))

    # 7: an explicit zero is a known zero hit (priced, COMPLETE), unlike an absent field
    def test_explicit_zero_hit(self):
        for cache in ({'prompt_tokens_details': {'cached_tokens': 0}}, {'prompt_cache_hit_tokens': 0},
                      {'prompt_cache_hit_tokens': 0, 'prompt_cache_miss_tokens': 1000}, {'prompt_cache_miss_tokens': 1000}):
            f = fields(u(**cache))
            self.assertEqual(summary_of(f), (0, 1000, 'REPORTED_ZERO_HIT', 'VALID'), cache)
            self.assertEqual(f['cache_hit_rate'], 0.0)

    # 8, 9, 10: absent / null / wrong type stay unknown -- never 0, raw value kept
    def test_absent_null_and_unparseable_are_unknown(self):
        cases = [({}, 'ABSENT'), ({'prompt_tokens_details': {}}, 'ABSENT'), ({'prompt_tokens_details': None}, 'ABSENT'),
                 ({'prompt_cache_hit_tokens': None}, 'NULL'),
                 ({'prompt_tokens_details': {'cached_tokens': None}, 'prompt_cache_miss_tokens': None}, 'NULL'),
                 ({'prompt_cache_hit_tokens': '3'}, 'UNPARSEABLE'), ({'prompt_cache_hit_tokens': True}, 'UNPARSEABLE'),
                 ({'prompt_cache_miss_tokens': -1}, 'UNPARSEABLE'), ({'prompt_tokens_details': {'cached_tokens': 1.5}}, 'UNPARSEABLE'),
                 # an unparseable field poisons a valid one: the report as a whole is not trusted
                 ({'prompt_cache_hit_tokens': 5, 'prompt_cache_miss_tokens': 'x'}, 'UNPARSEABLE')]
        for cache, status in cases:
            f = fields(u(**cache))
            self.assertEqual((f['cached_input_tokens'], f['cache_miss_input_tokens'], f['cache_hit_rate'], f['cache_usage_status']),
                             (None, None, None, status), cache)
        f = fields(u(prompt_cache_hit_tokens='3'))
        self.assertEqual(f['cache_raw_fields']['prompt_cache_hit_tokens'], {'state': 'unparseable', 'value': '3'})

    # 11, 12: hit + miss != input is INCONSISTENT -- no clamping, no rate, raw values kept
    def test_hit_plus_miss_must_equal_input(self):
        for hit, miss, why in ((900, 200, 'INCONSISTENT_HIT_PLUS_MISS_NE_INPUT'), (500, 100, 'INCONSISTENT_HIT_PLUS_MISS_NE_INPUT')):
            f = fields(u(prompt_cache_hit_tokens=hit, prompt_cache_miss_tokens=miss))
            self.assertEqual(summary_of(f) + (f['cache_hit_rate'],), (None, None, 'INCONSISTENT', why, None))
            self.assertEqual((f['cache_raw_fields']['prompt_cache_hit_tokens']['value'],
                              f['cache_raw_fields']['prompt_cache_miss_tokens']['value']), (hit, miss))
        for cache, why in (({'prompt_cache_hit_tokens': 1001}, 'INCONSISTENT_HIT_GT_INPUT'),
                           ({'prompt_tokens_details': {'cached_tokens': 1001}}, 'INCONSISTENT_HIT_GT_INPUT'),
                           ({'prompt_cache_miss_tokens': 1001}, 'INCONSISTENT_MISS_GT_INPUT')):
            self.assertEqual(summary_of(fields(u(**cache))), (None, None, 'INCONSISTENT', why), cache)

    # 13: the same hit stated twice is counted once; disagreeing duplicates are INCONSISTENT
    def test_duplicate_hit_fields(self):
        f = fields(u(prompt_tokens_details={'cached_tokens': 800}, prompt_cache_hit_tokens=800, prompt_cache_miss_tokens=200))
        self.assertEqual(summary_of(f), (800, 200, 'REPORTED_HIT_AND_MISS', 'VALID'))
        self.assertEqual(f['cache_usage_source'], 'prompt_cache_hit_tokens=prompt_tokens_details.cached_tokens+prompt_cache_miss_tokens')
        f = fields(u(prompt_tokens_details={'cached_tokens': 800}, prompt_cache_hit_tokens=800))
        self.assertEqual(summary_of(f), (800, 200, 'REPORTED_HIT_ONLY', 'VALID'))
        f = fields(u(prompt_tokens_details={'cached_tokens': 800}, prompt_cache_hit_tokens=700))
        self.assertEqual(summary_of(f), (None, None, 'INCONSISTENT', 'INCONSISTENT_DUPLICATE_HIT'))
        # Anthropic-style fields are not Chat Completions cache hits and are never read (no double count either).
        f = fields(u(cache_read_input_tokens=500, cache_creation_input_tokens=300,
                     prompt_tokens_details={'cache_creation_tokens': 300, 'cache_write_tokens': 300}))
        self.assertEqual(summary_of(f), (None, None, 'ABSENT', None))

    # 20 (partial): parse the post-conversion usage shapes actually captured in R3/R4/R4.1. Sub2API's conversion is
    # not executed here; its zero-vs-absent behaviour is characterized separately (SUB2API_CHARACTERIZATION, logged).
    def test_observed_sub2api_output_shapes(self):
        shapes = {
            # resp_<hex24> id, Anthropic upstream via Sub2API's Responses->Chat converter: cache reported
            'anthropic_via_responses_cached': ({'prompt_tokens': 9357, 'completion_tokens': 230, 'total_tokens': 9587,
                                                'prompt_tokens_details': {'cached_tokens': 4608},
                                                'completion_tokens_details': {'reasoning_tokens': 130}},
                                               (4608, 4749, 'REPORTED_CACHED_TOKENS', 'VALID')),
            # same converter, cached 0 collapsed to an absent prompt_tokens_details by Sub2API: UNKNOWN, not 0
            'anthropic_via_responses_absent': ({'prompt_tokens': 4706, 'completion_tokens': 147, 'total_tokens': 4853},
                                               (None, None, 'ABSENT', None)),
            # raw Chat Completions passthrough with the upstream's own ``cost``: cost is never used to infer cache
            'raw_cc_with_cost': ({'prompt_tokens': 69658, 'completion_tokens': 1129, 'total_tokens': 70787, 'cost': 0.0006778686,
                                  'completion_tokens_details': {'reasoning_tokens': 628}},
                                 (None, None, 'ABSENT', None)),
            # R4.1: chatcmpl-<timestamp...> id, usage with prompt/completion/total only
            'r4_1_chatcmpl': ({'prompt_tokens': 3706, 'completion_tokens': 7, 'total_tokens': 3713}, (None, None, 'ABSENT', None)),
        }
        for name, (usage, expected) in shapes.items():
            f = fields(usage)
            self.assertEqual(summary_of(f), expected, name)
            self.assertEqual((f['raw_usage'], f['raw_usage_sha256']), (usage, cache_usage.raw_usage_sha256(usage)), name)


class CacheTraceTests(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.root = Path(self.tmp.name)

    async def asyncTearDown(self):
        self.tmp.cleanup()

    # 14, 15, 21, 22: several chunks, usage in the final chunk; upstream bytes == captured blob; parsed usage == upstream object
    async def test_final_usage_chunk_survives_capture_and_parse_unchanged(self):
        upstream_usage = u(5000, 40, prompt_cache_hit_tokens=4000, prompt_cache_miss_tokens=1000,
                           prompt_tokens_details={'cached_tokens': 4000})
        early = {'id': 'r', 'model': MODEL, 'choices': [], 'usage': u(5000, 1)}          # an interim usage chunk
        body = (b'data: ' + json.dumps(early).encode() + b'\n\n') + sse(MODEL, upstream_usage, content='a' * 50)
        async with Harness(self.root / 'a', 'job-a', ['t1']) as h:
            self.assertEqual(await h.call('t1', 'ok', body), 200)
        row, = h.rows('t1')
        trace = self.root / 'a' / 'trace' / 't1'
        record = json.loads(next((trace / 'attempts').glob('*.json')).read_text())
        blob = (trace / record['response_ref']['blob']).read_bytes()
        self.assertEqual(blob, body)                                                     # 21: byte-identical capture
        self.assertEqual(row['raw_response_sha256'], hashlib.sha256(body).hexdigest())
        self.assertEqual((row['usage_source'], row['raw_usage']), ('raw_sse_final_usage_chunk', upstream_usage))   # 14, 15, 22
        self.assertEqual(row['raw_usage_sha256'], cache_usage.raw_usage_sha256(upstream_usage))
        self.assertEqual((row['cached_input_tokens'], row['cache_miss_input_tokens'], row['cache_usage_status'], row['output_tokens']),
                         (4000, 1000, 'REPORTED_HIT_AND_MISS', 40))

    # 16, 17, 18, 19, 24: a cut stream and HTTP 401/429/502 have no usage -> NO_USAGE, never a zero-token hit
    async def test_failures_carry_no_cache_and_are_not_zero(self):
        async with Harness(self.root / 'b', 'job-b', ['t1']) as h:
            await h.call('t1', 'ok', sse(MODEL, u(1000, 10, prompt_cache_hit_tokens=800)))
            for status in (401, 429, 502):
                await h.call('t1', 'status', status)
            await h.call('t1', 'cut', b'data: {"id":"r","model":"%s","choices":[{"index":0,"delta":{"content":"x"}}]}\n\n' % MODEL.encode())
        rows = h.rows('t1')
        self.assertEqual(len(rows), 5)
        for row in rows[1:]:
            self.assertEqual((row['cache_usage_status'], row['cached_input_tokens'], row['cache_miss_input_tokens'],
                              row['cache_hit_rate'], row['input_tokens'], row[COST]), ('NO_USAGE', None, None, None, None, None))
        summary = official_cost.summarize(rows)
        self.assertEqual((summary['usage_missing_requests'], summary['cache_unknown_requests'], summary['known_cached_input_tokens'],
                          summary['cache_hit_rate_sample_requests'], summary['reference_cost_status']), (4, 0, 800, 1, 'PARTIAL'))
        self.assertEqual(summary['cache_status_counts'], {'NO_USAGE': 4, 'REPORTED_HIT_ONLY': 1})
        # Every usage-bearing request is cache-known, so the rate covers them all; the failures are not in it as zeros.
        self.assertEqual((summary['cache_hit_rate'], summary['cache_hit_rate_scope']), (0.8, 'ALL_USAGE_REQUESTS'))
        # Only failed requests: no usage sample is not a zero cache, and Harbor gets no cache number either.
        failed = official_cost.summarize(rows[1:])
        self.assertEqual((failed['cached_input_tokens'], failed['cache_miss_input_tokens'], failed['known_cached_input_tokens'],
                          failed['cache_coverage'], failed['reference_cost_status']), (None, None, None, None, 'PARTIAL'))
        for scope in (rows[1:2], rows):
            context = AgentContext()
            official_cost.populate_context(context, scope, official_cost.write_ledger(scope, self.root / 'f.jsonl'))
            self.assertIsNone(context.model_usage)
        self.assertEqual((context.n_input_tokens, context.n_cache_tokens), (1000, 800))
        context = AgentContext()
        official_cost.populate_context(context, rows[1:2], official_cost.write_ledger(rows[1:2], self.root / 'f.jsonl'))
        self.assertEqual((context.n_cache_tokens, context.cost_usd), (None, None))

    # 23, 7, 8: Harbor's function prices a known hit at the cache rate; unknown -> all input uncached, UPPER_BOUND
    async def test_harbor_cost_uses_the_cache_price(self):
        async with Harness(self.root / 'c', 'job-c', ['t1']) as h:
            await h.call('t1', 'ok', sse(MODEL, u(10000, 100, prompt_cache_hit_tokens=9000, prompt_cache_miss_tokens=1000)))
            await h.call('t1', 'ok', sse(MODEL, u(10000, 100, prompt_cache_hit_tokens=0)))
            await h.call('t1', 'ok', sse(MODEL, u(10000, 100)))
        hit, zero, absent = h.rows('t1')
        self.assertEqual(hit['pricing_key'], REFERENCE_KEY)
        self.assertAlmostEqual(hit[COST], 1000 * OFF_IN + 9000 * OFF_CACHE + 100 * OFF_OUT, places=15)
        self.assertAlmostEqual(hit['cache_savings_usd'], 9000 * (OFF_IN - OFF_CACHE), places=15)
        self.assertEqual((hit['reference_cost_status'], hit['cost_basis']), ('COMPLETE', 'CACHE_REPORTED'))
        self.assertEqual((zero['reference_cost_status'], zero['cache_savings_usd']), ('COMPLETE', 0.0))
        self.assertAlmostEqual(zero[COST], oracle(10000, 100, 0), places=15)
        self.assertEqual((absent['cache_usage_status'], absent['reference_cost_status'], absent['cost_basis'], absent['cache_savings_usd']),
                         ('ABSENT', 'UPPER_BOUND', 'ALL_INPUT_UNCACHED', None))
        self.assertAlmostEqual(absent[COST], oracle(10000, 100, None), places=15)

    # 24, 25: several requests -> known-only cache sums, UNKNOWN kept, rate labelled as a known sample; Harbor fields not 0
    async def test_request_summary_keeps_unknown_apart(self):
        async with Harness(self.root / 'd', 'job-d', ['t1']) as h:
            await h.call('t1', 'ok', sse(MODEL, u(1000, 10, prompt_tokens_details={'cached_tokens': 0})))
            await h.call('t1', 'ok', sse(MODEL, u(2000, 10, prompt_tokens_details={'cached_tokens': 1500})))
            await h.call('t1', 'ok', sse(MODEL, u(3000, 10)))
            await h.call('t1', 'ok', sse(MODEL, u(4000, 10, prompt_cache_hit_tokens=5000)))       # inconsistent
        rows = h.rows('t1')
        s = official_cost.summarize(rows)
        self.assertEqual((s['input_tokens'], s['cached_input_tokens'], s['cache_miss_input_tokens'], s['known_cached_input_tokens'],
                          s['known_cache_miss_input_tokens'], s['cache_known_input_tokens'], s['cache_hit_rate_sample_requests'],
                          s['cache_unknown_requests'], s['cache_reported_requests']),
                         (10000, None, None, 1500, 1500, 3000, 2, 2, 2))
        self.assertEqual((s['cache_hit_rate'], s['cache_hit_rate_known_sample'], s['cache_hit_rate_scope'], s['cache_coverage']),
                         (None, 0.5, 'KNOWN_SAMPLE_ONLY', 0.5))
        self.assertEqual(s['cache_status_counts'], {'ABSENT': 1, 'INCONSISTENT': 1, 'REPORTED_CACHED_TOKENS': 1, 'REPORTED_ZERO_HIT': 1})
        self.assertEqual((s['reference_cost_status'], s['cost_basis']), ('UPPER_BOUND', 'MIXED_CACHE_REPORTED_AND_ALL_INPUT_UNCACHED'))
        self.assertAlmostEqual(s['known_cache_savings_usd'], 1500 * (OFF_IN - OFF_CACHE), places=15)
        context = AgentContext()
        official_cost.populate_context(context, rows, official_cost.write_ledger(rows, self.root / 'l.jsonl'))
        self.assertEqual((context.n_input_tokens, context.n_cache_tokens, context.model_usage), (10000, None, None))
        ledger = [json.loads(line) for line in (self.root / 'l.jsonl').read_text().splitlines()]
        self.assertEqual([r['cache_usage_status'] for r in ledger],
                         ['REPORTED_ZERO_HIT', 'REPORTED_CACHED_TOKENS', 'ABSENT', 'INCONSISTENT'])
        self.assertEqual(ledger[3]['cache_raw_fields']['prompt_cache_hit_tokens']['value'], 5000)

    # 8, 24, 27: the R4.1 shape -- no request reports a cache field: every cache sum and rate is None, not 0
    async def test_all_absent_has_no_cache_numbers(self):
        async with Harness(self.root / 'g', 'job-g', ['t1']) as h:
            for prompt in (3706, 4000):
                await h.call('t1', 'ok', sse(MODEL, u(prompt, 7)))
        s = official_cost.summarize(h.rows('t1'))
        self.assertEqual({k: s[k] for k in ('cached_input_tokens', 'known_cached_input_tokens', 'known_cache_miss_input_tokens',
                                            'cache_known_input_tokens', 'cache_hit_rate', 'cache_hit_rate_known_sample',
                                            'known_cache_savings_usd', 'cache_hit_rate_sample_requests', 'cache_unknown_requests')},
                         dict(cached_input_tokens=None, known_cached_input_tokens=None, known_cache_miss_input_tokens=None,
                              cache_known_input_tokens=None, cache_hit_rate=None, cache_hit_rate_known_sample=None,
                              known_cache_savings_usd=None, cache_hit_rate_sample_requests=0, cache_unknown_requests=2))
        job = official_cost.roll_up([s, s])
        self.assertEqual((job['known_cached_input_tokens'], job['cache_hit_rate_known_sample'], job['known_cache_savings_usd'],
                          job['reference_cost_status']), (None, None, None, 'UPPER_BOUND'))
        t = cache_usage.usage_rollup([u(3706, 7), u(4000, 7)])
        self.assertEqual((t['cached_input_tokens'], t['known_cached_input_tokens'], t['cache_hit_rate_known_sample']), (None, None, None))

    # 26, 27, 28: Trial -> Job -> Cohort; known sums survive an unknown Trial; a missing sidecar keeps the rate a sample
    async def test_trial_job_and_cohort_roll_up(self):
        plan = {'t1': [u(1000, 10, prompt_cache_hit_tokens=600, prompt_cache_miss_tokens=400)],
                't2': [u(2000, 10, prompt_tokens_details={'cached_tokens': 1000}), u(500, 10, prompt_cache_hit_tokens=0)]}
        async with Harness(self.root / 'e', 'job-e', list(plan)) as h:
            for trial, usages in plan.items():
                for value in usages:
                    await h.call(trial, 'ok', sse(MODEL, value))
        trials = [official_cost.summarize(h.rows(t)) for t in plan]
        job = official_cost.roll_up(trials)                                                # 26
        self.assertEqual((job['trials'], job['cached_input_tokens'], job['cache_miss_input_tokens'], job['known_cached_input_tokens'],
                          job['cache_hit_rate_sample_requests'], job['cache_hit_rate_scope']), (2, 1600, 1900, 1600, 3, 'ALL_USAGE_REQUESTS'))
        self.assertAlmostEqual(job['cache_hit_rate'], 1600 / 3500)
        self.assertEqual(job['cache_status_counts'], {'REPORTED_CACHED_TOKENS': 1, 'REPORTED_HIT_AND_MISS': 1, 'REPORTED_ZERO_HIT': 1})
        jobs_dir = self.root / 'jobs'
        (jobs_dir / 'job-e').mkdir(parents=True)
        sidecar = official_cost.job_costs(jobs_dir / 'job-e', self.root / 'e' / 'trace', ['t1', 't2', 't9'], cohort_id='c', registry=REGISTRY)
        s = sidecar['summary']                                                             # 27: t9 has no trace
        self.assertEqual((s['cached_input_tokens'], s['known_cached_input_tokens'], s['cache_hit_rate_sample_requests'],
                          s['cache_hit_rate'], s['cache_hit_rate_scope']), (None, 1600, 3, None, 'KNOWN_SAMPLE_ONLY'))
        self.assertAlmostEqual(s['cache_hit_rate_known_sample'], 1600 / 3500)
        self.assertAlmostEqual(s['known_cache_savings_usd'], 1600 * (OFF_IN - OFF_CACHE), places=15)
        (jobs_dir / 'job-f').mkdir()
        official_cost.job_costs(jobs_dir / 'job-f', self.root / 'e' / 'trace', ['t1'], cohort_id='c2', registry=REGISTRY)
        full = official_cost.cohort_costs(jobs_dir, 'c2', self.root / 'c2.json', expected_trials=1)['summary']   # 28
        self.assertEqual((full['cached_input_tokens'], full['cache_hit_rate'], full['cache_hit_rate_scope']), (600, 0.6, 'ALL_USAGE_REQUESTS'))
        short = official_cost.cohort_costs(jobs_dir, 'c2', self.root / 'c2b.json', expected_trials=2)['summary']
        self.assertEqual((short['known_cached_input_tokens'], short['known_cache_miss_input_tokens'], short['cache_hit_rate'],
                          short['cache_hit_rate_known_sample'], short['cache_hit_rate_scope'], short['token_coverage']),
                         (600, 400, None, 0.6, 'KNOWN_SAMPLE_ONLY', 'PARTIAL'))
        # A missing Trial's cache is unknown: no complete totals, unknown count or coverage survive from the found ones.
        self.assertEqual((short['cached_input_tokens'], short['cache_miss_input_tokens'], short['cache_unknown_requests'],
                          short['cache_coverage']), (None, None, None, None))
        cohort = official_cost.cohort_costs(jobs_dir, 'c', self.root / 'c.json', expected_trials=3)['summary']
        self.assertEqual((cohort['known_cached_input_tokens'], cohort['cache_unknown_requests'], cohort['cache_hit_rate']), (1600, None, None))


class AnalysisScriptTests(unittest.TestCase):
    """The historical analysis entry points use the same parser and never sum an unknown cache as 0."""

    USAGES = [u(1000, 10, prompt_tokens_details={'cached_tokens': 400}), u(2000, 20), None,
              u(3000, 30, prompt_cache_miss_tokens=1000)]

    # 24, 25: collect_w13 / export_w13_evidence rollup
    def test_usage_rollup(self):
        t = cache_usage.usage_rollup(self.USAGES)
        self.assertEqual((t['requests'], t['usage_missing_requests'], t['input_tokens'], t['output_tokens'], t['cached_input_tokens'],
                          t['known_cached_input_tokens'], t['known_cache_miss_input_tokens'], t['cache_unknown_requests'],
                          t['cache_hit_rate_sample_requests'], t['cache_hit_rate'], t['cache_hit_rate_scope']),
                         (4, 1, 6000, 60, None, 2400, 1600, 1, 2, None, 'KNOWN_SAMPLE_ONLY'))
        self.assertAlmostEqual(t['cache_hit_rate_known_sample'], 2400 / 4000)
        self.assertAlmostEqual(t['cache_coverage'], 2 / 3)

    # 16, 19, 24: every analysis entry point counts a failed request without usage (cost PARTIAL), not only HTTP 200
    def test_entry_points_count_failed_requests(self):
        reqs = [{'n': 999999999, 'status': 200, 'usage': u(1000, 10, prompt_cache_hit_tokens=600)},
                {'n': 999999998, 'status': 502, 'usage': None}]
        stats = export_w13_evidence.proxy_stats('a__1', {'arm/a__1': reqs})
        self.assertEqual((stats['requests'], stats['non200'], stats['usageMissingRequests'], stats['promptTokens'],
                          stats['cachedTokens'], stats['cacheHitRate']), (2, 1, 1, 1000, 600, 0.6))
        with tempfile.TemporaryDirectory() as tmp:
            job = Path(tmp) / 'job'
            trial = job / 'a__1'
            trial.mkdir(parents=True)
            (trial / 'result.json').write_text(json.dumps({'verifier_result': {'rewards': {'reward': 1.0}}}))
            row = analyze_tb2.classify(trial, reqs)
            self.assertEqual((row['requests'], row['usageMissingRequests'], row['knownCachedTokens']), (2, 1, 600))
            row.update(job='j', task='a', trial='a__1')
            out = analyze_tb2.summarize([row], 'offpeak', set())
            self.assertEqual(out['costStatus'], 'PARTIAL')
            printed = io.StringIO()
            with mock.patch.object(collect_w13, 'proxy_index', return_value={'arm/a__1': reqs}), \
                    contextlib.redirect_stdout(printed):
                collect_w13.main(job)
        collected = json.loads(printed.getvalue())
        self.assertEqual((collected['requests'], collected['usageMissingRequests'], collected['promptTokens'],
                          collected['cachedTokens']), (2, 1, 1000, 600))

    # 24, 26: analyze_tb2 trial totals and cost: unknown cache -> None total, labelled sample rate, UPPER_BOUND cost
    def test_analyze_tb2_totals(self):
        rows = [dict(job='j', task='a', trial='a__1', solved=True, **{'class': 'SOLVED'}, tokenSource='proxy', requests=2,
                     non200=0, streams=0, params=[], trialSec=1.0, toolCalls=None, toolNonZero=None,
                     promptTokens=3000, cachedTokens=None, knownCachedTokens=400, knownCacheMissTokens=600, cacheUnknownRequests=1,
                     cacheHitRateSampleRequests=1, usageMissingRequests=0, completionTokens=30),
                dict(job='j', task='b', trial='b__1', solved=False, **{'class': 'FAILED'}, tokenSource='proxy', requests=1,
                     non200=0, streams=0, params=[], trialSec=1.0, toolCalls=None, toolNonZero=None,
                     promptTokens=1000, cachedTokens=900, knownCachedTokens=900, knownCacheMissTokens=100, cacheUnknownRequests=0,
                     cacheHitRateSampleRequests=1, usageMissingRequests=0, completionTokens=10)]
        out = analyze_tb2.summarize(rows, 'offpeak', set())
        t = out['tokens']
        self.assertEqual((t['promptTokens'], t['cachedTokens'], t['knownCachedTokens'], t['cacheUnknownRequests'],
                          t['cacheUnknownTrials'], t['cacheHitRate'], t['cacheHitRateScope']),
                         (4000, None, 1300, 1, 1, None, 'KNOWN_SAMPLE_ONLY'))
        self.assertAlmostEqual(t['cacheHitRateKnownSample'], 1300 / 2000)
        self.assertEqual(out['costStatus'], 'UPPER_BOUND')


if __name__ == '__main__':
    unittest.main()

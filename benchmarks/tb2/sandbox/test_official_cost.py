"""Off-Peak Benchmark Reference Cost over traces produced by the real strict proxy; fake upstream, no model request."""
import asyncio
from datetime import datetime
import hashlib
import html
import json
from pathlib import Path
import re
import shutil
import sys
import tempfile
from types import SimpleNamespace
import unittest

from aiohttp import ClientSession, web

from ledger import Ledger
from pipeline import workspace_root
WORKSPACE = workspace_root()
sys.path.insert(0, str(WORKSPACE / 'bench'))
from strict_proxy import FormalAdmission, application
import official_cost

import litellm
from litellm._internal_context import pinned_billing_time
from harbor.models.agent.context import AgentContext
from harbor.models.job.result import JobStats
from harbor.models.trial.result import TrialResult

MODEL = 'combo/deepseek-v4.1-flash'        # the formal route's wire model
BARE = 'deepseek-v4.1-flash'               # the other DeepSeek V4.1 Flash wire alias
UNLISTED = 'combo/unlisted-model'          # no benchmark price
BUILTIN = 'deepseek/deepseek-v4-flash'     # in LiteLLM's own map (with peak/off-peak windows), never a benchmark price
# DEEPSEEK_V4_1_FLASH_OFF_PEAK, USD per token: input cache miss 0.15, input cache hit 0.003, output 0.60 per 1M.
OFF_IN, OFF_CACHE, OFF_OUT = 0.15e-6, 0.003e-6, 0.60e-6
REGISTRY = official_cost.load_price_registry()
ENTRY, = REGISTRY
REFERENCE_KEY = ENTRY['litellm_key']
COST = official_cost.COST_FIELD
# FIXTURE registry entries carry the off-peak rate (the only rate the basis allows) under their own keys and models.
FIXTURE_MODEL = 'combo/fixture-model'
FIXTURE_IN, FIXTURE_OUT, FIXTURE_CACHE = 0.15e-6, 0.60e-6, 0.003e-6
EVIDENCE = b'fixture price evidence (not a real price source)\n'


def oracle(prompt, completion, cached):
    """Hand formula: cached is a subset of prompt (billed once, at the cache rate); reasoning is inside completion."""
    cached = cached or 0
    return (prompt - cached) * OFF_IN + cached * OFF_CACHE + completion * OFF_OUT


def sse(model, usage=None, content='ok', finish='stop'):
    chunks = [{'id': 'r', 'model': model, 'choices': [{'index': 0, 'delta': {'content': content}, 'finish_reason': None}]},
              {'id': 'r', 'model': model, 'choices': [{'index': 0, 'delta': {}, 'finish_reason': finish}]}]
    if usage is not None:
        chunks.append({'id': 'r', 'model': model, 'choices': [], 'usage': usage})
    return b''.join(b'data: ' + json.dumps(c).encode() + b'\n\n' for c in chunks) + b'data: [DONE]\n\n'


def usage(prompt, completion, cached=0, reasoning=None):
    """``cached=None``: the provider reports no cache field at all (seen on the combo route)."""
    value = {'prompt_tokens': prompt, 'completion_tokens': completion, 'total_tokens': prompt + completion}
    if cached is not None:
        value['prompt_tokens_details'] = {'cached_tokens': cached}
    if reasoning is not None:
        value['completion_tokens_details'] = {'reasoning_tokens': reasoning}
    return value


class Harness:
    """One run: real FormalAdmission + strict proxy over a scripted fake upstream."""

    def __init__(self, root, run_id, trials, model=None):
        self.root, self.run_id, self.trials, self.script = Path(root), run_id, trials, []
        self.model = model or MODEL          # the admission accepts only this request model, like the formal route

    async def __aenter__(self):
        self.root.mkdir(parents=True)
        self.ledger = Ledger(self.root / 'ledger', self.run_id)
        self.admission = FormalAdmission({'run_id': self.run_id, 'model': self.model, 'uncapped': True, 'max_output_tokens': None,
                                          'max_inflight': 1, 'trace_dir': str(self.root / 'trace')},
                                         self.root / 'admission', ledger=self.ledger, fatal=lambda *a: None)
        self.admission.bind_trials([(t, t + '-slot') for t in self.trials])

        async def fake(request):
            await request.read()
            kind, value = self.script.pop(0)
            if kind == 'status':
                return web.json_response({'error': {'message': 'synthetic', 'code': value}}, status=value)
            if kind == 'cut':
                response = web.StreamResponse(headers={'Content-Type': 'text/event-stream'})
                await response.prepare(request)
                await response.write(value)
                request.transport.close()
                return response
            return web.Response(body=value, content_type='text/event-stream')

        app = web.Application()
        app.router.add_post('/v1/chat/completions', fake)
        self.upstream = web.AppRunner(app)
        await self.upstream.setup()
        site = web.TCPSite(self.upstream, '127.0.0.1', 0)
        await site.start()
        self.session = ClientSession()
        self.proxy = web.AppRunner(application(self.admission, self.session,
                                               'http://127.0.0.1:%d' % site._server.sockets[0].getsockname()[1], 'not-a-real-key'),
                                   handler_cancellation=True)
        await self.proxy.setup()
        site = web.TCPSite(self.proxy, '127.0.0.1', 0)
        await site.start()
        self.url = 'http://127.0.0.1:%d/v1/chat/completions' % site._server.sockets[0].getsockname()[1]
        return self

    async def call(self, trial, kind, value):
        self.script.append((kind, value))
        try:
            async with self.session.post(self.url, headers={'X-Bench-Run': self.run_id, 'X-Bench-Trial': trial},
                                         json={'model': self.model, 'stream': True, 'messages': [{'role': 'user', 'content': 'x'}]}) as r:
                await r.read()
                return r.status
        except Exception as exc:
            return type(exc).__name__

    async def __aexit__(self, *exc):
        await asyncio.sleep(0.2)
        await self.proxy.cleanup()
        await self.upstream.cleanup()
        await self.session.close()
        self.admission.close()
        self.ledger.close()

    def rows(self, trial, actual_provider=official_cost.FORMAL_ROUTE_PROVIDER, registry=REGISTRY):
        return official_cost.request_rows(self.root / 'trace' / trial, run_id=self.run_id, actual_provider=actual_provider,
                                          route='fixture', registry=registry)


class CostTests(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.root = Path(self.tmp.name)

    async def asyncTearDown(self):
        self.tmp.cleanup()

    def official(self, prompt, completion, cached):
        return official_cost.official_cost(REFERENCE_KEY, prompt, completion, cached)

    def context(self, rows, name='l.jsonl'):
        context = AgentContext()
        official_cost.populate_context(context, rows, official_cost.write_ledger(rows, self.root / name))
        return context

    # 1-3: cache miss, cache hit and output rates through Harbor's function
    def test_off_peak_rates_through_harbors_function(self):
        for (prompt, completion, cached), usd in (((10**6, 0, 0), 0.15), ((10**6, 0, 10**6), 0.003), ((0, 10**6, 0), 0.60),
                                                  ((10**6, 10**6, None), 0.75)):
            self.assertAlmostEqual(self.official(prompt, completion, cached), usd, places=12)
        self.assertAlmostEqual(self.official(1000, 100, 400), 600 * OFF_IN + 400 * OFF_CACHE + 100 * OFF_OUT, places=15)
        # Long contexts too: no threshold tier ever applies (LiteLLM's *_above_200k_tokens fields).
        for args in ((300_000, 100, 0), (900_000, 5000, 800_000)):
            self.assertAlmostEqual(self.official(*args), oracle(*args), places=15)
        # A pricing alias of its own: LiteLLM's built-in DeepSeek entries (with peak/off-peak windows) are untouched.
        self.assertTrue(REFERENCE_KEY.startswith('deepseek/lc-tb2/'))
        self.assertIsNone(litellm.model_cost[REFERENCE_KEY].get('off_peak_pricing'))
        self.assertIn('off_peak_pricing', litellm.model_cost[BUILTIN])
        self.assertNotEqual(litellm.model_cost[BUILTIN]['input_cost_per_token'], OFF_IN)

    # 4, 11: partial cache, several requests summed, Harbor reconciliation
    async def test_multi_request_partial_cache_and_reasoning_reconcile_with_harbor(self):
        async with Harness(self.root / 'a', 'job-a', ['t1']) as h:
            await h.call('t1', 'ok', sse(MODEL, usage(1000, 50)))
            await h.call('t1', 'ok', sse(MODEL, usage(2000, 80, cached=1500, reasoning=30)))
            await h.call('t1', 'ok', sse(MODEL, usage(3000, 20, cached=2900, reasoning=5)))
        rows = h.rows('t1')
        self.assertEqual([r['usage_source'] for r in rows], ['raw_sse_final_usage_chunk'] * 3)
        self.assertTrue(all(r['protocol_usage_matches_raw'] for r in rows))
        self.assertEqual({(r['model'], r['request_model'], r['pricing_key'], r['actual_provider'], r['pricing_basis'],
                           r['reference_cost_status'], r['cost_basis'], r['cost_status'],
                           r['actual_billed_cost_usd'], r['actual_billed_cost_status'], r['pricing_effective_date']) for r in rows},
                         {(MODEL, MODEL, REFERENCE_KEY, 'UNKNOWN', 'DEEPSEEK_V4_1_FLASH_OFF_PEAK', 'COMPLETE', 'CACHE_REPORTED',
                           'PRICED', None, 'UNKNOWN', '2026-09-17')})
        self.assertEqual([r['cache_usage_status'] for r in rows],
                         ['REPORTED_ZERO_HIT', 'REPORTED_CACHED_TOKENS', 'REPORTED_CACHED_TOKENS'])
        expected = oracle(1000, 50, 0) + oracle(2000, 80, 1500) + oracle(3000, 20, 2900)
        for row, args in zip(rows, ((1000, 50, 0), (2000, 80, 1500), (3000, 20, 2900))):
            self.assertAlmostEqual(row[COST], oracle(*args), places=15)
        summary = official_cost.summarize(rows)
        self.assertEqual((summary['model_requests'], summary['successful_requests'], summary['failed_requests']), (3, 3, 0))
        self.assertEqual((summary['input_tokens'], summary['cached_input_tokens'], summary['output_tokens'], summary['total_tokens']),
                         (6000, 4400, 150, 6150))
        self.assertIsNone(summary['reasoning_tokens'])  # first request reported none: no partial reasoning total
        self.assertEqual((summary['reference_cost_status'], summary['cost_basis'], summary['cost_coverage'], summary['cache_coverage']),
                         ('COMPLETE', 'CACHE_REPORTED', 1.0, 1.0))
        self.assertAlmostEqual(summary[COST], expected, places=15)
        self.assertEqual(summary[COST], summary['known_reference_cost_usd'])
        context = self.context(rows)
        trial = TrialResult.model_construct(agent_result=context, step_results=None)
        self.assertEqual(trial.compute_token_cost_totals()[:3], (6000, 4400, 150))
        self.assertAlmostEqual(trial.compute_token_cost_totals()[3], expected, places=15)
        self.assertAlmostEqual(context.model_usage[MODEL].cost_usd, expected, places=15)

    # 5: cached count not reported -> all input at the cache-miss rate, UPPER_BOUND, never a reported 0
    async def test_unreported_cache_is_an_upper_bound_not_zero(self):
        async with Harness(self.root / 'k', 'job-k', ['t1']) as h:
            await h.call('t1', 'ok', sse(MODEL, usage(1000, 50, cached=400)))
            await h.call('t1', 'ok', sse(MODEL, usage(2000, 80, cached=None)))
        rows = h.rows('t1')
        self.assertEqual([(r['cached_input_tokens'], r['cache_usage_status'], r['cost_basis'], r['reference_cost_status']) for r in rows],
                         [(400, 'REPORTED_CACHED_TOKENS', 'CACHE_REPORTED', 'COMPLETE'), (None, 'ABSENT', 'ALL_INPUT_UNCACHED', 'UPPER_BOUND')])
        self.assertAlmostEqual(rows[1][COST], 2000 * OFF_IN + 80 * OFF_OUT, places=15)
        summary = official_cost.summarize(rows)
        self.assertEqual((summary['reference_cost_status'], summary['cost_basis'], summary['cached_input_tokens'],
                          summary['cache_unknown_requests'], summary['cache_coverage'], summary['cost_coverage']),
                         ('UPPER_BOUND', 'MIXED_CACHE_REPORTED_AND_ALL_INPUT_UNCACHED', None, 1, 0.5, 1.0))
        self.assertAlmostEqual(summary[COST], oracle(1000, 50, 400) + oracle(2000, 80, None), places=15)
        only_unknown = official_cost.summarize(rows[1:])          # R4.1 shape: no request reports a cache count
        self.assertEqual((only_unknown['reference_cost_status'], only_unknown['cost_basis'], only_unknown['cache_coverage']),
                         ('UPPER_BOUND', 'ALL_INPUT_UNCACHED', 0.0))
        context = self.context(rows)
        self.assertEqual((context.n_input_tokens, context.n_cache_tokens), (3000, None))
        self.assertAlmostEqual(context.cost_usd, summary[COST], places=15)
        # ModelUsage.n_cache_tokens is a required int in Harbor: with an unknown count it is not filled as 0.
        self.assertIsNone(context.model_usage)
        self.assertEqual(official_cost.roll_up([summary, official_cost.summarize(rows[:1])])['reference_cost_status'], 'UPPER_BOUND')
        self.assertIsNone(official_cost.roll_up([summary, summary])['cached_input_tokens'])

    # 6-9: HTTP 401/429/502 and a cut SSE stream carry no usage -> PARTIAL, never 0
    async def test_http_failures_and_cut_stream_make_cost_partial(self):
        async with Harness(self.root / 'b', 'job-b', ['t1']) as h:
            await h.call('t1', 'ok', sse(MODEL, usage(100, 10)))
            for status in (401, 429, 502):
                await h.call('t1', 'status', status)
            await h.call('t1', 'cut', b'data: ' + json.dumps({'model': MODEL, 'choices': [{'delta': {'content': 'par'}}]}).encode() + b'\n\n')
        rows = h.rows('t1')
        self.assertEqual(len(rows), 5)
        self.assertEqual([r['http_status'] for r in rows[:4]], [200, 401, 429, 502])
        self.assertEqual({(r['cost_status'], r['reference_cost_status'], r['cache_usage_status'], r[COST], r['input_tokens'])
                          for r in rows[1:]}, {('UNKNOWN_USAGE_MISSING', 'UNKNOWN', 'NO_USAGE', None, None)})
        summary = official_cost.summarize(rows)
        self.assertEqual((summary['model_requests'], summary['successful_requests'], summary['failed_requests'],
                          summary['usage_missing_requests'], summary['priced_requests']), (5, 1, 4, 4, 1))
        self.assertEqual((summary['reference_cost_status'], summary[COST], summary['cost_coverage']), ('PARTIAL', None, 0.2))
        self.assertAlmostEqual(summary['known_reference_cost_usd'], oracle(100, 10, 0), places=15)
        context = self.context(rows)
        self.assertIsNone(context.cost_usd)
        # A request without usage has an unknown cache, which Harbor's int ModelUsage cannot say: no per-model entry.
        self.assertIsNone(context.model_usage)

    async def test_completed_stream_without_usage_is_unknown(self):
        async with Harness(self.root / 'c', 'job-c', ['t1']) as h:
            await h.call('t1', 'ok', sse(MODEL, None))
        row, = h.rows('t1')
        self.assertEqual((row['http_status'], row['usage_source'], row['cost_status']), (200, 'MISSING', 'UNKNOWN_USAGE_MISSING'))
        summary = official_cost.summarize([row])
        self.assertEqual((summary['reference_cost_status'], summary[COST], summary['known_reference_cost_usd']), ('PARTIAL', None, None))
        # Token totals are known-only sums over usage-bearing requests; with no usage-bearing request there is no
        # cache sample, so the complete cache totals are None (not 0). Coverage says how many requests were usable.
        self.assertEqual((summary['input_tokens'], summary['cached_input_tokens'], summary['cache_miss_input_tokens'],
                          summary['usage_missing_requests'], summary['cache_coverage'], summary['cost_coverage']),
                         (0, None, None, 1, None, 0.0))

    # 19: the R4 shape -- one 502 without usage among priced requests -> Trial, Job and Cohort PARTIAL with a known subtotal
    async def test_core_retried_requests_counted_once_and_a_502_makes_job_and_cohort_partial(self):
        async with Harness(self.root / 'r', 'job-r', ['t1', 't2']) as h:
            await h.call('t1', 'status', 502)
            await h.call('t1', 'ok', sse(MODEL, usage(29480, 355, cached=29000)))   # served, rejected by Core, retried
            await h.call('t1', 'ok', sse(MODEL, usage(29480, 1133, cached=29000)))
            await h.call('t2', 'ok', sse(MODEL, usage(5000, 100, cached=4000)))
        rows = h.rows('t1')
        self.assertEqual(len({r['request_id'] for r in rows}), 3)
        summary = official_cost.summarize(rows)
        self.assertEqual((summary['model_requests'], summary['failed_requests'], summary['input_tokens'], summary['output_tokens']),
                         (3, 1, 58960, 1488))
        known = oracle(29480, 355, 29000) + oracle(29480, 1133, 29000)
        self.assertEqual((summary['reference_cost_status'], summary[COST]), ('PARTIAL', None))
        self.assertAlmostEqual(summary['known_reference_cost_usd'], known, places=15)
        jobs_dir = self.root / 'jobs'
        (jobs_dir / 'job-r').mkdir(parents=True)
        job = official_cost.job_costs(jobs_dir / 'job-r', self.root / 'r' / 'trace', ['t1', 't2'], cohort_id='cohort-r', registry=REGISTRY)
        self.assertEqual((job['trials']['t2']['reference_cost_status'], job['summary']['reference_cost_status'], job['summary'][COST],
                          job['summary']['priced_requests'], job['summary']['model_requests'], job['summary']['cost_coverage']),
                         ('COMPLETE', 'PARTIAL', None, 3, 4, 0.75))
        self.assertAlmostEqual(job['summary']['known_reference_cost_usd'], known + oracle(5000, 100, 4000), places=15)
        cohort = official_cost.cohort_costs(jobs_dir, 'cohort-r', self.root / 'cohort-r.json', expected_trials=2)['summary']
        self.assertEqual((cohort['reference_cost_status'], cohort[COST], cohort['token_coverage'], cohort['trials']),
                         ('PARTIAL', None, 'COMPLETE', 2))
        self.assertAlmostEqual(cohort['known_reference_cost_usd'], job['summary']['known_reference_cost_usd'], places=15)

    # 10
    async def test_duplicate_request_ids_are_not_double_counted(self):
        async with Harness(self.root / 'e', 'job-e', ['t1']) as h:
            await h.call('t1', 'ok', sse(MODEL, usage(100, 10)))
        trace = self.root / 'e' / 'trace' / 't1'
        index = trace / 'attempts' / 'index.jsonl'
        index.write_text(index.read_text() * 2)                        # replayed start record
        rows = official_cost.request_rows(trace, run_id='job-e', registry=REGISTRY)
        self.assertEqual(len(rows), 1)
        self.assertEqual(rows[0]['duplicate_start_records'], 1)
        summary = official_cost.summarize(rows)
        self.assertEqual(summary['input_tokens'], 100)
        self.assertAlmostEqual(summary[COST], oracle(100, 10, 0), places=15)
        # A second, conflicting record for the same request is never silently merged.
        record, = [p for p in (trace / 'attempts').glob('*.json')]
        conflicting = json.loads(record.read_text())
        conflicting['status'] = 500
        (trace / 'attempts' / 'conflict.json').write_text(json.dumps(conflicting))
        row, = official_cost.request_rows(trace, run_id='job-e', registry=REGISTRY)
        self.assertEqual((row['cost_status'], row['reference_cost_status']), ('UNKNOWN_DUPLICATE_CONFLICT', 'UNKNOWN'))
        self.assertIsNone(official_cost.summarize([row])[COST])

    async def test_tampered_raw_response_is_refused(self):
        async with Harness(self.root / 'f', 'job-f', ['t1']) as h:
            await h.call('t1', 'ok', sse(MODEL, usage(100, 10)))
        trace = self.root / 'f' / 'trace' / 't1'
        record = json.loads(next((trace / 'attempts').glob('*.json')).read_text())
        blob = trace / record['response_ref']['blob']
        blob.chmod(0o644)
        blob.write_bytes(blob.read_bytes().replace(b'"prompt_tokens": 100', b'"prompt_tokens": 1'))
        with self.assertRaises(ValueError):
            official_cost.request_rows(trace, run_id='job-f', registry=REGISTRY)

    # 12, 13: several Trials and Jobs; Harbor's own JobStats agrees on tokens and sums only known Trial costs
    async def test_multi_trial_and_multi_job_roll_up_and_harbor_job_stats(self):
        jobs = {}
        for name, plan in (('job-g', {'t1': [usage(100, 10)], 't2': [usage(200, 20, cached=100)]}),
                           ('job-h', {'t3': [usage(300, 30)], 't4': [None]})):
            async with Harness(self.root / name, name, list(plan)) as h:
                for trial, usages in plan.items():
                    for u in usages:
                        await h.call(trial, 'ok' if u else 'status', sse(MODEL, u) if u else 429)
            jobs[name] = {trial: h.rows(trial) for trial in plan}
        trial_summaries = {name: [official_cost.summarize(rows) for rows in trials.values()] for name, trials in jobs.items()}
        job_g = official_cost.roll_up(trial_summaries['job-g'])
        job_h = official_cost.roll_up(trial_summaries['job-h'])
        cohort = official_cost.roll_up([job_g, job_h])
        self.assertEqual((job_g['reference_cost_status'], job_g['trials']), ('COMPLETE', 2))
        self.assertAlmostEqual(job_g[COST], oracle(100, 10, 0) + oracle(200, 20, 100), places=15)
        self.assertEqual((job_h['reference_cost_status'], job_h[COST], cohort['reference_cost_status'], cohort[COST], cohort['trials']),
                         ('PARTIAL', None, 'PARTIAL', None, 4))
        self.assertAlmostEqual(cohort['known_reference_cost_usd'], oracle(100, 10, 0) + oracle(200, 20, 100) + oracle(300, 30, 0), places=15)
        self.assertEqual((cohort['model_requests'], cohort['failed_requests'], cohort['input_tokens'], cohort['cached_input_tokens'],
                          cohort['priced_requests'], cohort['cost_coverage']), (4, 1, 600, 100, 3, 0.75))
        stats = JobStats()
        for trials in jobs.values():
            for trial, rows in trials.items():
                stats.increment(TrialResult.model_construct(agent_result=self.context(rows, trial + '.jsonl'), step_results=None,
                                                            trial_name=trial, source=None,
                                                            agent_info=SimpleNamespace(name='lcx', model_info=None),
                                                            verifier_result=None, exception_info=None))
        self.assertEqual((stats.n_input_tokens, stats.n_cache_tokens, stats.n_output_tokens), (600, 100, 60))
        self.assertAlmostEqual(stats.cost_usd, cohort['known_reference_cost_usd'], places=15)

    async def test_open_request_without_record_is_unknown(self):
        async with Harness(self.root / 'i', 'job-i', ['t1']) as h:
            await h.call('t1', 'ok', sse(MODEL, usage(100, 10)))
        trace = self.root / 'i' / 'trace' / 't1'
        record = next((trace / 'attempts').glob('*.json'))
        shutil.move(record, self.root / 'held.json')
        row, = official_cost.request_rows(trace, run_id='job-i', registry=REGISTRY)
        self.assertEqual((row['classification'], row['cost_status'], row['reference_cost_status']),
                         ('OPEN_OR_UNCLOSED', 'UNKNOWN_USAGE_MISSING', 'UNKNOWN'))
        self.assertIsNone(self.context([row]).cost_usd)

    # 15: a model without a benchmark price never gets the DeepSeek price
    async def test_unknown_models_never_get_the_deepseek_price(self):
        for name, model, response in (('u1', UNLISTED, UNLISTED), ('u2', BUILTIN, BUILTIN), ('u3', MODEL, UNLISTED)):
            async with Harness(self.root / name, 'job-' + name, ['t1'], model=model) as h:
                await h.call('t1', 'ok', sse(response, usage(1000, 50, cached=600)))
            row, = h.rows('t1')
            reason = 'response_model_outside_price_alias' if model == MODEL else 'no_reference_price'
            self.assertEqual((row['model'], row['pricing_key'], row['cost_status'], row['price_unknown_reason'], row[COST],
                              row['reference_cost_status']), (model, None, 'UNKNOWN_MODEL_PRICE', reason, None, 'UNKNOWN'), name)
            self.assertEqual((row['input_tokens'], row['cached_input_tokens'], row['output_tokens']), (1000, 600, 50))
            summary = official_cost.summarize([row])
            self.assertEqual((summary['reference_cost_status'], summary[COST], summary['known_reference_cost_usd']), ('PARTIAL', None, None))
            context = self.context([row])
            self.assertEqual((context.n_input_tokens, context.n_cache_tokens, context.n_output_tokens, context.cost_usd), (1000, 600, 50, None))
        self.assertEqual(official_cost.pricing_key(BUILTIN), BUILTIN)   # LiteLLM has a price; the benchmark ignores it

    # 16: the combo wire model (and the bare alias) map to the Off-Peak benchmark price; provider and route stay as recorded
    async def test_wire_aliases_map_to_the_off_peak_price_independent_of_provider(self):
        costs = {}
        for name, model, response in (('m1', MODEL, MODEL), ('m2', BARE, BARE), ('m3', MODEL, 'deepseek-v4.1-flash')):
            async with Harness(self.root / name, 'job-' + name, ['t1'], model=model) as h:
                await h.call('t1', 'ok', sse(response, usage(1000, 100, cached=400, reasoning=30)))
            for provider in ('UNKNOWN', 'azure_ai', 'baseten'):
                row, = h.rows('t1', actual_provider=provider)
                mapping = row['price_mapping']
                self.assertEqual((row['model'], row['request_model'], row['actual_provider'], row['route'], row['pricing_key']),
                                 (model, model, provider, 'fixture', REFERENCE_KEY))
                self.assertEqual((mapping['kind'], mapping['wire_model'], mapping['canonical_model_id'], mapping['pricing_basis']),
                                 ('BENCHMARK_PRICING_ALIAS', model, 'deepseek-v4.1-flash', 'DEEPSEEK_V4_1_FLASH_OFF_PEAK'))
                costs[(name, provider)] = row[COST]
        self.assertEqual(set(costs.values()), {self.official(1000, 100, 400)})
        self.assertAlmostEqual(self.official(1000, 100, 400), oracle(1000, 100, 400), places=15)

    # 17: requests at peak, off-peak, weekend and holiday instants get the same fixed price
    async def test_request_time_never_changes_the_price(self):
        async with Harness(self.root / 't', 'job-t', ['t1']) as h:
            await h.call('t1', 'ok', sse(MODEL, usage(5000, 300, cached=1000)))
        trace = self.root / 't' / 'trace' / 't1'
        path, = (trace / 'attempts').glob('*.json')
        record = json.loads(path.read_text())
        costs, builtin = [], set()
        for instant in ('2026-11-02T08:00:00+00:00',    # Monday, DeepSeek peak window
                        '2026-11-02T13:00:00+00:00',    # Monday, off-peak
                        '2026-11-08T08:00:00+00:00',    # Sunday
                        '2026-10-01T08:00:00+00:00',    # Chinese National Day
                        '2020-01-01T00:00:00+00:00'):   # before the price date
            moment = datetime.fromisoformat(instant)
            record['began_at'] = moment.timestamp() if isinstance(record.get('began_at'), (int, float)) else moment.isoformat()
            path.write_text(json.dumps(record))
            # Both the trace time and LiteLLM's billing clock are moved: the built-in DeepSeek entry changes price
            # between peak and off-peak, the benchmark price never does.
            with pinned_billing_time(moment):
                row, = official_cost.request_rows(trace, run_id='job-t', registry=REGISTRY)
                builtin.add(official_cost.official_cost(BUILTIN, 5000, 300, 1000))
            self.assertEqual(row['began_at'], record['began_at'])
            costs.append((row['reference_cost_status'], row['pricing_version'], row[COST]))
        self.assertEqual(len(set(costs)), 1, costs)
        self.assertGreater(len(builtin), 1)
        self.assertAlmostEqual(costs[0][2], oracle(5000, 300, 1000), places=15)

    # 18: a provider total_tokens above input + output (R3: +59 on 7 responses) is kept, not folded into the cost
    async def test_provider_total_token_delta_is_preserved_and_not_priced(self):
        odd = dict(usage(4231, 128, cached=None), total_tokens=4231 + 128 + 59)
        async with Harness(self.root / 'd', 'job-d', ['t1']) as h:
            await h.call('t1', 'ok', sse(MODEL, odd))
            await h.call('t1', 'ok', sse(MODEL, usage(100, 10, cached=50)))
        rows = h.rows('t1')
        self.assertEqual([(r['total_tokens'], r['provider_reported_total_tokens'], r['total_tokens_delta']) for r in rows],
                         [(4359, 4418, 59), (110, 110, 0)])
        self.assertAlmostEqual(rows[0][COST], oracle(4231, 128, None), places=15)
        summary = official_cost.summarize(rows)
        self.assertEqual((summary['total_tokens'], summary['provider_reported_total_tokens'], summary['total_tokens_delta'],
                          summary['total_tokens_delta_requests']), (4469, 4528, 59, 1))
        fields = official_cost._usage_fields({'prompt_tokens': 1000, 'completion_tokens': 10})
        self.assertEqual((fields['total_tokens'], fields['provider_reported_total_tokens'], fields['total_tokens_delta'],
                          fields['field_states']['provider_reported_total_tokens']), (1010, None, None, 'absent'))

    # 20: SpecPi's frozen price list is the same off-peak price and the same token semantics: its costs need no factor
    def test_specpi_price_list_is_the_same_off_peak_price_without_a_factor(self):
        evidence = official_cost.PRICE_REGISTRY.parent / 'price_evidence'
        specpi = json.loads((evidence / 'specpi-prices-af36b0a.json').read_text())
        rate = specpi['models']['deepseek-v4.1-flash']
        self.assertEqual({'input_cache_miss': rate['inputPerMTok'], 'input_cache_hit': rate['cacheReadPerMTok'], 'output': rate['outputPerMTok']},
                         ENTRY['usd_per_1m_tokens'])
        self.assertIn('off-peak', rate['note'])
        self.assertIn('inputTokens: Math.max(0, (totals?.inputTokens ?? 0) - (totals?.cachedTokens ?? 0))',
                      (evidence / 'specpi-eval-prices-af36b0a.mjs').read_text())

        def specpi_proxy_attempt(prompt, completion, cached):      # eval-prices.mjs priceAttempt, proxy path
            cached = cached or 0
            return (max(0, prompt - cached) * rate['inputPerMTok'] + completion * rate['outputPerMTok']
                    + cached * rate['cacheReadPerMTok']) / 1_000_000
        for args in ((436214, 15959, 405000), (1000, 50, None), (0, 10**6, 0), (10**6, 0, 10**6)):
            self.assertAlmostEqual(self.official(*args), specpi_proxy_attempt(*args), places=15)

    def registry(self, *entries):
        (self.root / 'price_evidence').mkdir(exist_ok=True)
        (self.root / 'price_evidence' / 'evidence.txt').write_bytes(EVIDENCE)
        (self.root / 'outside.txt').write_bytes(EVIDENCE)
        path = self.root / ('prices-%d.json' % len(list(self.root.glob('prices-*.json'))))
        path.write_text(json.dumps({'schema': official_cost.REGISTRY_SCHEMA, 'entries': list(entries)}))
        return official_cost.load_price_registry(path)

    @staticmethod
    def entry(suffix, **changes):
        value = {'id': 'fixture-' + suffix, 'pricing_basis': official_cost.PRICING_BASIS, 'pricing_version': 'fixture-v1',
                 'pricing_effective_date': '2026-01-01', 'canonical_model_id': 'fixture/reference-model',
                 'wire_models': [FIXTURE_MODEL + '-' + suffix], 'litellm_key': 'lc-tb2/fixture/' + suffix,
                 'litellm_entry': {'input_cost_per_token': FIXTURE_IN, 'output_cost_per_token': FIXTURE_OUT,
                                   'cache_read_input_token_cost': FIXTURE_CACHE, 'litellm_provider': 'openai', 'mode': 'chat'},
                 'usd_per_1m_tokens': {'input_cache_miss': 0.15, 'input_cache_hit': 0.003, 'output': 0.60},
                 'price_sources': [{'role': 'fixture', 'url': 'https://example.invalid/fixture-price',
                                    'retrieved_at': '2026-11-06T00:00:00+00:00', 'evidence_path': 'price_evidence/evidence.txt',
                                    'evidence_sha256': hashlib.sha256(EVIDENCE).hexdigest()}]}
        value.update(changes)
        return value

    def test_price_registry_rejects_unverified_ambiguous_or_time_dependent_entries(self):
        def edited(suffix, edit):
            entry = self.entry(suffix)
            edit(entry)
            return entry
        bad = [edited('v1', lambda e: e['price_sources'][0].pop('evidence_sha256')),
               self.entry('v2', pricing_basis='DEEPSEEK_OFFICIAL_REFERENCE'),               # only the off-peak benchmark basis
               edited('v3', lambda e: e.pop('pricing_version')),
               edited('v4', lambda e: e.pop('pricing_effective_date')),
               self.entry('v5', wire_models=[]),
               self.entry('v6', wire_models='combo/fixture'),
               self.entry('v7', price_sources=[]),
               self.entry('v8', litellm_key='fixture/not-namespaced'),
               self.entry('v9', canonical_model_id=''),
               edited('v10', lambda e: e['litellm_entry'].pop('cache_read_input_token_cost')),     # cache price must be explicit
               edited('v11', lambda e: e['litellm_entry'].update(off_peak_pricing={'windows': []})),  # one fixed price
               edited('v12', lambda e: e['usd_per_1m_tokens'].update(input_cache_miss=0.30)),      # statement differs from LiteLLM
               edited('v13', lambda e: e['usd_per_1m_tokens'].pop('output')),
               edited('v14', lambda e: e['price_sources'][0].update(evidence_sha256='0' * 64)),    # evidence differs
               edited('v15', lambda e: e['price_sources'][0].update(evidence_path='price_evidence/missing.txt')),
               edited('v16', lambda e: e['price_sources'][0].pop('role')),
               self.entry('v17', litellm_entry='x'),
               'not-an-entry',
               edited('v18', lambda e: e['litellm_entry'].update(litellm_provider=['openai'])),
               edited('v19', lambda e: e['litellm_entry'].update(input_cost_per_token=True)),      # bool is not a price
               edited('v20', lambda e: e['litellm_entry'].update(cache_creation_input_token_cost='x')),
               edited('v21', lambda e: e['litellm_entry'].update(input_cost_per_token_above_200k_tokens='x')),
               edited('v22', lambda e: e['litellm_entry'].update(
                   tiered_pricing=[{'range': [0, 1000], 'input_cost_per_token': 'x', 'output_cost_per_token': FIXTURE_OUT}])),
               # A self-consistent peak entry (0.30/0.006/1.20 = 2x) is not the off-peak basis.
               edited('v28', lambda e: (e['litellm_entry'].update(input_cost_per_token=0.30e-6, cache_read_input_token_cost=0.006e-6,
                                                                  output_cost_per_token=1.20e-6),
                                        e['usd_per_1m_tokens'].update(input_cache_miss=0.30, input_cache_hit=0.006, output=1.20))),
               self.entry('v29', pricing_effective_date='whenever'),
               edited('v30', lambda e: e['price_sources'][0].update(retrieved_at='yesterday')),
               edited('v31', lambda e: e['price_sources'][0].update(evidence_path='outside.txt')),             # outside price_evidence/
               edited('v32', lambda e: e['price_sources'][0].update(evidence_path='price_evidence/../outside.txt')),
               edited('v33', lambda e: e['price_sources'][0].update(evidence_path=str(self.root / 'outside.txt'))),
               # Numeric tier/threshold/write prices would let LiteLLM bill another rate (2x above 200k tokens here).
               edited('v34', lambda e: e['litellm_entry'].update(input_cost_per_token_above_200k_tokens=0.30e-6,
                                                                 output_cost_per_token_above_200k_tokens=1.20e-6)),
               edited('v35', lambda e: e['litellm_entry'].update(input_cost_per_token_priority=0.30e-6)),
               edited('v36', lambda e: e['litellm_entry'].update(cache_creation_input_token_cost=0.15e-6)),
               edited('v37', lambda e: e['litellm_entry'].update(
                   tiered_pricing=[{'range': [0, 1000], 'input_cost_per_token': 0.30e-6, 'output_cost_per_token': 1.20e-6}]))]
        for entry in bad:
            with self.assertRaises(ValueError, msg=str(entry)[:60]):
                self.registry(entry)
        with self.assertRaises(ValueError):                                         # one wire model, two prices
            self.registry(self.entry('v23'), self.entry('v24', wire_models=[FIXTURE_MODEL + '-v23']))
        self.registry(self.entry('v25'))
        changed = self.entry('v25')
        changed['litellm_entry'] = dict(changed['litellm_entry'], max_input_tokens=1000)
        with self.assertRaises(ValueError):
            self.registry(changed)                                                  # never silently re-priced
        # Providers LiteLLM routes by prefix need the <litellm_provider>/lc-tb2/ key form to be priceable. A rejected
        # entry stays registered in this process (LiteLLM has no unregister), so the accepted form uses its own id.
        with self.assertRaises(ValueError):
            self.registry(edited('v26', lambda e: e['litellm_entry'].update(litellm_provider='deepseek')))
        deepseek = edited('v27', lambda e: e['litellm_entry'].update(litellm_provider='deepseek'))
        deepseek['litellm_key'] = 'deepseek/lc-tb2/fixture/v27'
        entry, = self.registry(deepseek)
        self.assertAlmostEqual(official_cost.official_cost(entry['litellm_key'], 1000, 100, 400),
                               600 * FIXTURE_IN + 400 * FIXTURE_CACHE + 100 * FIXTURE_OUT, places=15)

    def test_shipped_registry_is_the_off_peak_standard_with_verified_sources(self):
        self.assertEqual((ENTRY['pricing_basis'], ENTRY['pricing_effective_date'], ENTRY['canonical_model_id'], ENTRY['wire_models'],
                          ENTRY['usd_per_1m_tokens']),
                         ('DEEPSEEK_V4_1_FLASH_OFF_PEAK', '2026-09-17', 'deepseek-v4.1-flash', [MODEL, BARE],
                          {'input_cache_miss': 0.15, 'input_cache_hit': 0.003, 'output': 0.6}))
        base = official_cost.PRICE_REGISTRY.parent
        roles = {s['role']: s for s in ENTRY['price_sources']}
        self.assertTrue({'deepseek_official_pricing', 'specpi_prices_json', 'specpi_eval_prices_mjs'} <= set(roles))
        page = (base / roles['deepseek_official_pricing']['evidence_path']).read_text()
        text = html.unescape(re.sub(r'<[^>]+>', '', re.sub(r'</t[dh]>', ' | ', re.sub(r'</tr>|<br\s*/?>', '\n', page))))
        lines = [re.sub(r'\s+', ' ', line).strip() for line in text.splitlines()]
        models = next(line for line in lines if line.startswith('MODEL VERSION'))
        self.assertEqual([c.strip() for c in models.split('|')][1], 'DeepSeek-V4.1-Flash-1017')        # Flash is the first column
        off_peak = [[c.strip() for c in line.split('|')] for line in lines if '| OFF-PEAK |' in line]
        # Rows: cache hit, cache miss, output; the cell after OFF-PEAK is the Flash column.
        self.assertEqual([row[row.index('OFF-PEAK') + 1] for row in off_peak], ['$0.003', '$0.15', '$0.6'])
        for source in ENTRY['price_sources']:
            self.assertEqual(hashlib.sha256((base / source['evidence_path']).read_bytes()).hexdigest(), source['evidence_sha256'])

    def test_usage_field_states_distinguish_zero_absent_null_and_unparseable(self):
        base = {'prompt_tokens': 10, 'completion_tokens': 5}
        cases = [({'prompt_tokens_details': {'cached_tokens': 0}}, 0, 'reported', 'REPORTED_ZERO_HIT'),
                 ({}, None, 'absent', 'ABSENT'),
                 ({'prompt_tokens_details': {}}, None, 'absent', 'ABSENT'),
                 ({'prompt_tokens_details': {'cached_tokens': None}}, None, 'null', 'NULL'),
                 ({'prompt_tokens_details': {'cached_tokens': '3'}}, None, 'unparseable', 'UNPARSEABLE'),
                 ({'prompt_cache_hit_tokens': 7}, 7, 'reported', 'REPORTED_HIT_ONLY')]
        for extra, cached, state, status in cases:
            fields = official_cost._usage_fields(dict(base, **extra))
            self.assertEqual((fields['cached_input_tokens'], fields['field_states']['cached_input_tokens'], fields['cache_usage_status']),
                             (cached, state, status), extra)
        fields = official_cost._usage_fields(dict(base, total_tokens=15))
        self.assertEqual((fields['total_tokens'], fields['provider_reported_total_tokens'], fields['total_tokens_delta']), (15, 15, 0))
        self.assertEqual((fields['reasoning_tokens'], fields['field_states']['reasoning_tokens']), (None, 'absent'))
        fields = official_cost._usage_fields(dict(base, completion_tokens_details={'reasoning_tokens': 3}))
        self.assertEqual((fields['output_tokens'], fields['reasoning_tokens'], fields['total_tokens']), (5, 3, 15))   # inside output
        for usage_value in (None, {}, {'prompt_tokens': 10}, {'prompt_tokens': 'x', 'completion_tokens': 5}, {'prompt_tokens': 10, 'completion_tokens': None}):
            self.assertIsNone(official_cost._usage_fields(usage_value), usage_value)

    # 14: Job and Cohort sidecars are strict and scoped to their cohort
    async def test_job_and_cohort_sidecars_are_strict_and_scoped_to_the_cohort(self):
        jobs_dir = self.root / 'jobs'
        runs = {'g': ['t1', 't2'], 'h': ['t3']}
        for name, trials in runs.items():
            async with Harness(self.root / name, 'job-' + name, trials) as h:
                for index, trial in enumerate(trials):
                    await h.call(trial, 'ok', sse(MODEL, usage(100 * (index + 1), 10, cached=50)))
        for job, cohort, run, trials in (('cohort-x', 'cohort-x', 'g', ['t1', 't2', 't9']),
                                         ('cohort-y', 'cohort-y', 'h', ['t3']),
                                         ('cohort-y-seg2', 'cohort-y', 'g', ['t1'])):
            (jobs_dir / job).mkdir(parents=True)
            official_cost.job_costs(jobs_dir / job, self.root / run / 'trace', trials, cohort_id=cohort)
        x = json.loads((jobs_dir / 'cohort-x' / 'OFFICIAL_COSTS.json').read_text())
        self.assertEqual((x['trials']['t9']['cost_statuses'], x['trials']['t9']['reference_cost_status']), (['UNKNOWN_NO_TRACE'], 'PARTIAL'))
        # A Trial without trace makes request/token counts UNKNOWN, never a silent 0.
        self.assertEqual((x['trials']['t9']['model_requests'], x['trials']['t9']['input_tokens']), (None, None))
        self.assertEqual((x['summary']['reference_cost_status'], x['summary'][COST], x['summary']['model_requests'],
                          x['summary']['input_tokens'], x['summary']['no_trace_trials'], x['summary']['trials']),
                         ('PARTIAL', None, None, None, 1, 3))
        self.assertAlmostEqual(x['summary']['known_reference_cost_usd'], oracle(100, 10, 50) + oracle(200, 10, 50), places=15)
        y = official_cost.cohort_costs(jobs_dir, 'cohort-y', self.root / 'cohort-y.json', expected_trials=2)
        self.assertEqual(sorted(y['jobs']), ['cohort-y', 'cohort-y-seg2'])          # cohort-x is not mixed in
        self.assertEqual((y['summary']['reference_cost_status'], y['summary']['model_requests'], y['summary']['input_tokens'],
                          y['summary']['cached_input_tokens'], y['summary']['token_coverage'], y['summary']['trial_coverage']),
                         ('COMPLETE', 2, 200, 100, 'COMPLETE', 1.0))
        self.assertAlmostEqual(y['summary'][COST], 2 * oracle(100, 10, 50), places=15)
        # A frozen Slot whose Job has no cost sidecar (historical, interrupted, failed step) makes the cohort PARTIAL.
        partial = official_cost.cohort_costs(jobs_dir, 'cohort-y', self.root / 'cohort-y3.json', expected_trials=3)
        self.assertEqual((partial['summary']['reference_cost_status'], partial['summary'][COST],
                          partial['summary']['token_coverage'], partial['trials_with_sidecar']), ('PARTIAL', None, 'PARTIAL', 2))
        self.assertIn('UNKNOWN_TRIALS_WITHOUT_COST_SIDECAR', partial['summary']['cost_statuses'])
        self.assertAlmostEqual(partial['summary']['known_reference_cost_usd'], 2 * oracle(100, 10, 50), places=15)
        self.assertIsNone(official_cost.cohort_costs(jobs_dir, 'cohort-x', self.root / 'cohort-x.json', expected_trials=3)['summary'][COST])


if __name__ == '__main__':
    unittest.main()

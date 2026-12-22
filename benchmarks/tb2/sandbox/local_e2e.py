"""Exercise actual Admission/Trace/Ledger/TrialConfig with 39 local fake responses."""
import argparse
import asyncio
import hashlib
import json
from pathlib import Path
import sys
import uuid


async def main(workspace, output):
    workspace, output = Path(workspace).resolve(), Path(output).resolve()
    sys.path.insert(0, str(workspace / 'bench'))
    from aiohttp import ClientSession, web
    from harbor.models.job.config import JobConfig
    from harbor.job_plan import JobPlan
    from pipeline import bind_configs, load_plan
    from ledger import Ledger, inspect
    from strict_proxy import FormalAdmission, application
    output.mkdir(parents=True, exist_ok=False)
    plan, _ = load_plan(workspace)
    synthetic = json.loads(json.dumps(plan))
    synthetic['cohort_id'] = 'synthetic-' + plan['cohort_id']
    # Synthetic task dirs retain names only to exercise the exact attempt-major binding API.
    source = json.loads((workspace / 'bench/evidence/tb2-formal-baseline-20261105/prepared/job.json').read_text())
    for task in source['tasks']:
        name = Path(task['path']).name
        path = output / 'synthetic-tasks' / name
        path.mkdir(parents=True)
        (path / 'instruction.md').write_text('Synthetic delivery: write result.txt. No official task content.')
        task['path'] = str(path)
    config = JobConfig.model_validate(source)
    configs = JobPlan.build_trial_configs(config, config.tasks, job_id=uuid.uuid4())
    contracts = {name: {'files': [{'path': 'result.txt'}]} for name in plan['tasks']}
    ledger = Ledger(output / 'ledger.jsonl', synthetic['cohort_id'])
    cfg = {'run_id': synthetic['cohort_id'], 'model': 'synthetic-local', 'uncapped': True,
           'max_inflight': 1, 'max_output_tokens': None, 'trace_dir': str(output / 'trace')}
    fatal_events = []
    admission = FormalAdmission(cfg, output / 'admission.jsonl', ledger=ledger, fatal=lambda *a: fatal_events.append(True))
    binds = bind_configs(configs, synthetic, contracts, admission, ledger)
    assert len(binds) == 39 and len(set(t for t, s in binds)) == 39
    assert all(c.agent.kwargs['delivery'] == contracts[Path(c.task.path).name] for c in configs)
    assert all(c.agent.kwargs['run_id'] == synthetic['cohort_id'] for c in configs)
    try:
        admission.bind_trials([binds[0]])
    except (ValueError, RuntimeError):
        duplicate_rejected = True
    else:
        raise AssertionError('duplicate Trial accepted')
    expected = b'data: {"model":"synthetic-local","choices":[{"delta":{"content":"synthetic acknowledged"},"finish_reason":"stop"}],"usage":{"prompt_tokens":7,"completion_tokens":3}}\n\ndata: [DONE]\n\n'
    upstream_calls = []
    async def fake(request):
        raw = await request.read()
        upstream_calls.append(raw)
        return web.Response(body=expected, content_type='text/event-stream')
    fakeapp = web.Application()
    fakeapp.router.add_post('/v1/chat/completions', fake)
    fake_runner = web.AppRunner(fakeapp)
    await fake_runner.setup()
    fake_site = web.TCPSite(fake_runner, '127.0.0.1', 0)
    await fake_site.start()
    fakeport = fake_site._server.sockets[0].getsockname()[1]
    proxy_runner = None
    records = []
    try:
        async with ClientSession() as session:
            app = application(admission, session, f'http://127.0.0.1:{fakeport}/v1/chat/completions', 'local-placeholder-not-a-real-credential')
            proxy_runner = web.AppRunner(app)
            await proxy_runner.setup()
            site = web.TCPSite(proxy_runner, '127.0.0.1', 0)
            await site.start()
            port = site._server.sockets[0].getsockname()[1]
            url = f'http://127.0.0.1:{port}/v1/chat/completions'
            headers = {'Host': 'host.docker.internal:18180', 'X-Bench-Run': synthetic['cohort_id']}
            async with session.post(url, headers={**headers, 'X-Bench-Trial': 'unknown'}, json={'model': 'synthetic-local'}) as response:
                assert response.status == 403
                await response.read()
            for trial, slot in binds:
                async with session.post(url, headers={**headers, 'X-Bench-Trial': trial},
                                        json={'model': 'synthetic-local', 'stream': True, 'messages': [{'role': 'user', 'content': 'synthetic task'}]}) as response:
                    raw = await response.read()
                    assert response.status == 200 and raw == expected
                    request_id = response.headers['X-Bench-Request-ID']
                ledger.append('reward', slot, trial, request_id=request_id, status='SYNTHETIC_ONLY', synthetic_reward=1)
                admission.deactivate_trial(trial)
                records.append({'trial_id': trial, 'slot_id': slot, 'request_id': request_id,
                                'response_sha256': hashlib.sha256(raw).hexdigest(), 'synthetic_only': True})
            assert len(upstream_calls) == 39 and not fatal_events
    finally:
        if proxy_runner:
            await proxy_runner.cleanup()
        await fake_runner.cleanup()
        admission.close()
        ledger.close()
    recovered = inspect(output / 'ledger.jsonl', [s['slot_id'] for s in synthetic['slots']])
    assert recovered['valid'] and len(recovered['completed_slots']) == 39 and not recovered['unfinished_trials']
    # Verify raw blob byte identity, not merely wrapper output.
    raw_blobs = list((output / 'trace').rglob('blobs/sha256/' + hashlib.sha256(expected).hexdigest()))
    assert raw_blobs and all(p.read_bytes() == expected for p in raw_blobs)
    report = {'status': '39/39 SYNTHETIC_SLOTS_VERIFIED', 'records': records,
              'duplicate_trial_rejected': duplicate_rejected, 'unknown_trial_rejected': True,
              'ledger': recovered, 'paid_requests': 0, 'official_tasks_executed': 0,
              'official_verifier_executions': 0, 'official_rewards': 0,
              'limitation': 'HTTP+actual Harbor TrialConfig path; no Docker/Core task execution in this command; targeted strict failure tests separate'}
    (output / 'result.json').write_text(json.dumps(report, indent=2))
    print(json.dumps({'status': report['status'], 'upstream_local_calls': 39, 'paid_requests': 0}))


if __name__ == '__main__':
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--workspace', required=True, type=Path)
    p.add_argument('--output', required=True, type=Path)
    args = p.parse_args()
    asyncio.run(main(args.workspace, args.output))

"""One native Harbor/canonical Agent/Core smoke, strictly local synthetic SSE."""
import argparse
import asyncio
import json
from pathlib import Path
import sys


SERVICE_COMMAND = ('printf "local delivery verified" > result.txt; mkdir -p /tmp/svc && cd /tmp/svc && '
    '(nohup python3 -m http.server 5000 --bind 0.0.0.0 >/tmp/svc.log 2>&1 &); sleep 2; '
    'python3 -c "import urllib.request;print(urllib.request.urlopen(\'http://127.0.0.1:5000/\').status)"')


async def run(args):
    sys.path.insert(0, str(args.workspace / 'bench'))
    from aiohttp import ClientSession, web
    from rollout import SecureScheduler
    from admission import launch_scope
    from pipeline import bind_configs
    from secure_docker import EVIDENCE_DIRNAME
    from verifier_integrity import PRIVATE_DIRNAME
    from ledger import Ledger, inspect
    from strict_proxy import FormalAdmission, application
    args.output.mkdir(parents=True, exist_ok=False)
    task = args.output / 'synthetic-task'
    (task / 'environment').mkdir(parents=True)
    (task / '.local-sandbox-acceptance').write_text('synthetic only')
    (task / 'instruction.md').write_text('Write exactly local delivery verified to result.txt, then finish.')
    if args.service:
        # Synthetic Verifier only (never official tests): is the Agent's background service reachable?
        (task / 'tests').mkdir()
        (task / 'tests' / 'test.sh').write_text('#!/bin/bash\npython3 -c "import urllib.request;print(urllib.request.urlopen(\'http://localhost:5000/\',timeout=5).status)" '
            '&& echo 1 > /logs/verifier/reward.txt || echo 0 > /logs/verifier/reward.txt\n')
    (task / 'task.toml').write_text('version="1.0"\n[agent]\ntimeout_sec=90\n[verifier]\ntimeout_sec=60\n[environment]\ndocker_image=' + json.dumps(args.image) + '\ncpus=1\nmemory="2G"\nstorage="10G"\n')
    source = {'job_name':'native-strict-synthetic','jobs_dir':str(args.output/'jobs'),
        'n_attempts':1,'n_concurrent_trials':1,'retry':{'max_retries':0},'verifier':{'disable':not args.service},
        'agents':[{'import_path':'benchmark_agent:LcxBenchmark','kwargs':{'binary_path':str(args.binary),
        'proxy_url':'http://host.docker.internal:18180/v1','run_id':'native-strict-synthetic'}}],
        'tasks':[{'path':str(task)}]}
    scheduler = SecureScheduler(source)
    ledger = Ledger(args.output/'ledger.jsonl','native-strict-synthetic')
    cfg = {'run_id':'native-strict-synthetic','model':'combo/deepseek-v4.1-flash','uncapped':True,
           'max_output_tokens':None,'max_inflight':1,'trace_dir':str(args.output/'trace')}
    admission = FormalAdmission(cfg,args.output/'admission.jsonl',ledger=ledger,fatal=lambda *a:None)
    calls = []
    wire_requests = []
    async def fake(request):
        body = await request.json(); calls.append(body.get('model'))
        wire_requests.append({
            'model': body.get('model'),
            'reasoning_effort': body.get('reasoning_effort'),
            'tool_count': len(body.get('tools') or []),
        })
        if len(calls) == 1:
            choice = {'delta':{'tool_calls':[{'index':0,'id':'synthetic-write','type':'function',
                'function':{'name':'bash','arguments':json.dumps({'command':SERVICE_COMMAND if args.service else 'printf "local delivery verified" > result.txt'})}}]},'finish_reason':'tool_calls'}
        else:
            choice = {'delta':{'content':'Synthetic delivery complete.'},'finish_reason':'stop'}
        return web.Response(text='data: '+json.dumps({'choices':[choice]})+'\n\ndata: [DONE]\n\n',content_type='text/event-stream')
    fakeapp = web.Application(); fakeapp.router.add_post('/v1/chat/completions',fake)
    fr = web.AppRunner(fakeapp); await fr.setup()
    site = web.TCPSite(fr,'127.0.0.1',0); await site.start()
    port = site._server.sockets[0].getsockname()[1]
    pr = None
    try:
        job = await scheduler.create()
        plan = {'cohort_id':cfg['run_id'],'slots':[{'slot_id':'synthetic-slot','task_id':'synthetic-task'}]}
        bind_configs(job._trial_configs,plan,{'synthetic-task':{'files':[{'path':'result.txt'}]}},admission,ledger)
        async with ClientSession() as session:
            app = application(admission,session,f'http://127.0.0.1:{port}/v1/chat/completions','synthetic-placeholder')
            pr=web.AppRunner(app); await pr.setup(); await web.TCPSite(pr,'0.0.0.0',18180).start()
            with launch_scope('scheduler',scheduler.metadata):
                result=await job.run()
        agent_results=[json.loads(p.read_text()) for p in job.job_dir.glob('*/agent/result.json')]
        assert len(agent_results)==1 and agent_results[0]['status']=='completed',agent_results
        trial_results=[json.loads(p.read_text()) for p in job.job_dir.glob('*/result.json')]
        rewards=[r.get('verifier_result') for r in trial_results]
        cognition=[((r.get('agent_result') or {}).get('metadata') or {}).get('cognition') for r in trial_results]
        lifecycle=[json.loads(p.read_text()) for p in job.job_dir.glob('*/'+PRIVATE_DIRNAME+'/'+EVIDENCE_DIRNAME+'/service-lifecycle.json')]
        receipt={'status':'NATIVE_SYNTHETIC_VERIFIED','local_model_calls':len(calls),
                 'wire_requests':wire_requests,'cognition':cognition,'agent_results':agent_results,
                 'synthetic_verifier':rewards if args.service else None,'service_lifecycle':lifecycle,
                 'paid_requests':0,'official_verifier':0,'official_reward':0,'ledger':inspect(args.output/'ledger.jsonl')}
        (args.output/'result.json').write_text(json.dumps(receipt,indent=2))
        print(json.dumps({'status':receipt['status'],'calls':len(calls),'wire_requests':wire_requests,'cognition':cognition}))
    finally:
        if pr: await pr.cleanup()
        await fr.cleanup();admission.close();ledger.close()


if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    for name in ('workspace','output','binary'):p.add_argument('--'+name,type=Path,required=True)
    p.add_argument('--image',default='alexgshaw/fix-git:20251031')
    asyncio.run(run(p.parse_args()))

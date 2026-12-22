"""Native Harbor scheduler -> real adapter -> Core -> local SSE; no task scoring."""
import argparse
import asyncio
from http.server import BaseHTTPRequestHandler,ThreadingHTTPServer
import json
from pathlib import Path
import threading

from rollout import SecureScheduler,configure
from secure_docker import SecureDocker


async def main(args):
    args.output.mkdir(parents=True,exist_ok=False)
    task=args.output/'synthetic-task';(task/'environment').mkdir(parents=True)
    (task/'.local-sandbox-acceptance').write_text('No official task or Verifier\n')
    (task/'instruction.md').write_text('Reply with a brief local scheduler acknowledgement. Do not execute tools.')
    image=getattr(args,'image','alexgshaw/fix-git:20251031')
    (task/'task.toml').write_text('version="1.0"\n[agent]\ntimeout_sec=60\n[verifier]\ntimeout_sec=60\n[environment]\ndocker_image='+json.dumps(image)+'\ncpus=1\nmemory="2G"\nstorage="10G"\n')
    requests=[]
    class Handler(BaseHTTPRequestHandler):
        def log_message(self,*args):pass
        def do_POST(self):
            body=json.loads(self.rfile.read(int(self.headers['Content-Length'])))
            requests.append({'model':body.get('model'),'path':self.path})
            content='data: '+json.dumps({'choices':[{'delta':{'content':'Local scheduler verified.'},'finish_reason':'stop'}]})+'\n\ndata: [DONE]\n\n'
            self.send_response(200);self.send_header('Content-Type','text/event-stream');self.end_headers();self.wfile.write(content.encode())
    listener=ThreadingHTTPServer(('0.0.0.0',18180),Handler);thread=threading.Thread(target=listener.serve_forever,daemon=True);thread.start()
    negative=[]
    source={'job_name':'local-route-acceptance','jobs_dir':str(args.output/'jobs'),'n_attempts':1,'n_concurrent_trials':1,'retry':{'max_retries':0},
        'agents':[{'import_path':'benchmark_agent:LcxBenchmark','kwargs':{'binary_path':str(args.binary),'proxy_url':'http://host.docker.internal:18180/v1','run_id':'local-route-acceptance'}}],
        'tasks':[{'path':str(task)}],'verifier':{'disable':True}}
    try:
        for label,change in [('old-runner',{'agents':[{'import_path':'lcx_agent:LcxAplus'}]}),('unsafe-environment',{'environment':{'import_path':'harbor.environments.docker.docker:DockerEnvironment'}}),('host-network-override',{'environment':{'kwargs':{'network_mode':'host'}}})]:
            try:configure({**source,**change})
            except (ValueError,RuntimeError):negative.append({'name':label,'rejected':True})
            else:negative.append({'name':label,'rejected':False})
        try:SecureDocker()
        except RuntimeError as exc:negative.append({'name':'direct-sandbox-bypass','rejected':True,'error':str(exc)})
        else:negative.append({'name':'direct-sandbox-bypass','rejected':False})
        scheduler=SecureScheduler(source)
        job,result=await scheduler.run_environment_acceptance()
        outcomes=[]
        for path in job.job_dir.glob('*/agent/result.json'):
            value=json.loads(path.read_text());outcomes.append(value.get('status'))
        receipt={'requests':requests,'native_agent_status':outcomes,'negative':negative,'entry_provenance':scheduler.metadata,
            'harbor_result':result.model_dump(mode='json'),'official_verifier_executed':False,'paid_requests':0}
        (args.output/'result.json').write_text(json.dumps(receipt,indent=2))
        print(json.dumps({'requests':requests,'outcomes':outcomes,'negative':negative},indent=2))
        if outcomes!=['completed'] or len(requests)!=1 or not all(n['rejected'] for n in negative):raise RuntimeError('native routing acceptance failed')
    finally:listener.shutdown();listener.server_close();thread.join()


if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__);p.add_argument('--output',required=True,type=Path);p.add_argument('--binary',required=True,type=Path)
    asyncio.run(main(p.parse_args()))

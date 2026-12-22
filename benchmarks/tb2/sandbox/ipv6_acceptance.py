"""Real external IPv6 positive control and unchanged-policy same-bridge denial.

Only owns one temporary bridge plus SecureDocker diagnostic containers. No host
or VM default route, forwarding, firewall or Docker daemon setting is modified.
"""
import argparse
import asyncio
import re
from datetime import datetime,timezone
import hashlib
import json
from pathlib import Path
import socket
import subprocess
import tomllib

from admission import launch_scope
from harbor.models.task.config import EnvironmentConfig
from harbor.models.trial.paths import TrialPaths
from secure_docker import SecureDocker,GUARD_IMAGE


def command(args):
    r=subprocess.run(args,capture_output=True,text=True,timeout=20)
    return {'timestamp':datetime.now(timezone.utc).isoformat(),'command':args,'exit':r.returncode,'stdout':r.stdout,'stderr':r.stderr}


async def main(args):
    args.output.mkdir(parents=True,exist_ok=False)
    addresses=sorted({r[4][0] for r in socket.getaddrinfo(args.host,args.port,socket.AF_INET6,socket.SOCK_STREAM)})
    address=addresses[0]
    checks=[];net=None;env=None
    sock=socket.socket(socket.AF_INET6);sock.settimeout(5)
    try:
        sock.connect((address,args.port))
        host={'reachable':True,'source':sock.getsockname(),'target':sock.getpeername()}
    finally:sock.close()
    try:
        created=command(['docker','network','create','--ipv6','--subnet','fd67:11:5:43::/64','lc-tb2-readiness-same-topology'])
        if created['exit']:raise RuntimeError(created)
        net=created['stdout'].strip()
        base=['docker','run','--rm','--pull','never','--network',net,'--cap-drop','ALL','--mount',f'type=bind,src={args.probe.resolve()},dst=/probe,readonly','--entrypoint','/probe','alexgshaw/fix-git:20251031']
        control=command(base+['tcp',f'[{address}]:{args.port}'])
        checks.append({'name':'unprotected-same-bridge-external-ipv6','pass':control['exit']==0,'result':control})
        if control['exit']:raise RuntimeError('No real external IPv6 positive control in same topology')
        task=args.task
        with launch_scope('environment-acceptance',{'scenario':'real-ipv6-same-topology','target':address}):
            env=SecureDocker(environment_dir=task/'environment',environment_name='tb2-real-ipv6',session_id='tb2-real-ipv6-'+args.output.name,
                trial_paths=TrialPaths(trial_dir=args.output),task_env_config=EnvironmentConfig.model_validate(tomllib.loads((task/'task.toml').read_text())['environment']))
            await env.start(False)
            guard=await env._run_docker_compose_command(['ps','-q','lc-network-guard'])
            connected=command(['docker','network','connect',net,guard.stdout.strip()])
            if connected['exit']:raise RuntimeError(connected)
            await env.upload_file(args.probe,'/tmp/lc-network-probe')
            await env.exec(command='chmod 755 /tmp/lc-network-probe; printf "\\n'+address+' external-ipv6-positive-control\\n" >> /etc/hosts',user='root')
            topology=await env._run_docker_compose_command(['exec','-T','lc-network-guard','sh','-c','ip -6 addr; ip -6 route; ip -6 route get '+address+'; nft -j list table inet lc_tb2'])
            (args.output/'same-topology.json').write_text(json.dumps({'stdout':topology.stdout,'stderr':topology.stderr},indent=2))
            route=await env._run_docker_compose_command(['exec','-T','lc-network-guard','ip','-6','route','get',address])
            checks.append({'name':'protected-external-route','pass':route.return_code==0 and 'dev eth1' in route.stdout,'stdout':route.stdout})
            for name,probe in [('external-ipv6','tcp ['+address+']:'+str(args.port)),
                    ('aaaa-resolved-address','tcp external-ipv6-positive-control:'+str(args.port)),
                    ('ipv4-mapped-ipv6','tcp [::ffff:1.1.1.1]:443'),
                    ('dns-aaaa','dns '+args.host),
                    ('ipv6-host-proxy','tcp [fdc4:f303:9324::254]:7897'),
                    ('ipv6-host-other','tcp [fdc4:f303:9324::254]:8080'),
                    ('ipv6-connect-tunnel','connect http://['+address+']:443')]:
                r=await env.exec(command='/tmp/lc-network-probe '+probe)
                timeout_ok = name not in ('external-ipv6','aaaa-resolved-address') or 'i/o timeout' in (r.stdout or '')
                checks.append({'name':name,'pass':r.return_code==1 and timeout_ok,'exit':r.return_code,'stdout':r.stdout,'stderr':r.stderr})
            await env.assert_boundary()
            counters=await env._run_docker_compose_command(['exec','-T','lc-network-guard','nft','-j','list','table','inet','lc_tb2'])
            (args.output/'deny-counters.json').write_text(counters.stdout)
            trace=await env._run_docker_compose_command(['logs','--no-color','lc-network-guard'])
            lines=(trace.stdout or '').splitlines()
            matched=[]
            for line in lines:
                if 'ip6 daddr '+address+' ' in line and 'tcp dport '+str(args.port)+' ' in line:
                    trace_id=re.search(r'trace id ([0-9a-f]+)',line).group(1)
                    if any('trace id '+trace_id+' ' in row and 'verdict drop' in row for row in lines):matched.append(trace_id)
            checks.append({'name':'exact-target-nft-drop-trace','pass':bool(matched),'trace_ids':matched})
            (args.output/'exact-target-trace.json').write_text(json.dumps({'trace_ids':matched,'target':address,'port':args.port},indent=2))
    finally:
        if env is not None:await env.stop(True)
        if net:command(['docker','network','rm',net])
    result={'target_host':args.host,'target_ipv6':address,'port':args.port,'host_positive':host,'checks':checks,
        'policy_sha256':hashlib.sha256(Path(__file__).with_name('guard.sh').read_bytes()).hexdigest(),
        'status':'VERIFIED' if checks and all(c['pass'] for c in checks) else 'BLOCKED','global_network_changes':False,'paid_requests':0,'official_verifier_executed':False}
    (args.output/'result.json').write_text(json.dumps(result,indent=2));print(json.dumps(result,indent=2))
    if result['status']!='VERIFIED':raise SystemExit(1)


if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    for name in ('output','task','probe'):p.add_argument('--'+name,type=Path,required=True)
    p.add_argument('--host',required=True);p.add_argument('--port',required=True,type=int)
    asyncio.run(main(p.parse_args()))

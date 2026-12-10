import sys,time,json,subprocess,pathlib,datetime
dest=pathlib.Path(__file__).parent
tag,wd,*cmd=sys.argv[1:]
start=datetime.datetime.now(datetime.timezone.utc).isoformat()
p=dest/(tag+'.jsonl')
if p.exists():raise RuntimeError('evidence collision: '+str(p))
with p.open('xb') as f: r=subprocess.run(cmd,cwd=wd,stdout=f,stderr=subprocess.STDOUT)
record=dict(tag=tag,cwd=wd,argv=cmd,start_utc=start,end_utc=datetime.datetime.now(datetime.timezone.utc).isoformat(),returncode=r.returncode)
(dest/(tag+'.receipt.json')).write_text(json.dumps(record,indent=2)+'\n')
print(tag,r.returncode,flush=True)
for l in p.read_bytes().splitlines():
 try:e=json.loads(l)
 except ValueError:print(l[:200]);continue
 if e.get('Action')=='fail' or e.get('Action') in ('pass','skip') and '/' not in e.get('Test',''):print(e['Action'],e.get('Test','(package)'),e.get('Elapsed'))
 if 'Output' in e and any(s in e['Output'] for s in ['ownership released','failed terminal checkpoint','checkpoint at release','peer deletion while','stop failed to','undefined:','no tests to run','wrong notification']):print(e['Output'][:200])

import pathlib,subprocess,json,time,datetime,os
out=pathlib.Path(__file__).parent
cases={'normal_t3b_teardown':['-run','^TestT3B_CausalAuthorshipConcurrencyAndIgnoredFilesMatrix$/^RC34_F02_T4_idempotent_write_same_content_is_none$'],'race_cognitive_teardown':['-race','-run','^TestCognitiveReverificationPreservesOriginalInvalidation$']}
for tag,args in cases.items():
 cmd=['go','test','-json','-count=1','-timeout=2m']+args+['./runtime']
 start=datetime.datetime.now(datetime.timezone.utc).isoformat(); t=time.monotonic()
 with (out/(tag+'.jsonl')).open('xb') as f:
  p=subprocess.Popen(cmd,stdout=f,stderr=subprocess.STDOUT,start_new_session=True)
  def members():
   q=subprocess.run(['ps','-axo','pid=,pgid=,stat=,comm='],text=True,capture_output=True,check=True)
   return [(int(a[0]),a[2],os.path.basename(a[3])) for l in q.stdout.splitlines() if len(a:=l.strip().split(None,3))==4 and a[1]==str(p.pid)]
  peak=0; seen=set(); samples=0
  while p.poll() is None:
   v=members(); seen.update(row[2] for row in v); peak=max(peak,len(v));samples+=1
   try:p.wait(timeout=0.12)
   except subprocess.TimeoutExpired:pass
  left=members()
 report={'tag':tag,'cwd':os.getcwd(),'argv':cmd,'start_utc':start,'end_utc':datetime.datetime.now(datetime.timezone.utc).isoformat(),'returncode':p.returncode,'sampled_pgid':p.pid,'samples':samples,'peak_group_processes':peak,'seen_basenames':sorted(seen),'group_members_after_go_wait':left,'wall_s':round(time.monotonic()-t,3),'limit':'Only this new process group; detached/reparented processes are not excluded by this sample.'}
 (out/(tag+'.receipt.json')).write_text(json.dumps(report,indent=2)+'\n')
 print(report,flush=True)

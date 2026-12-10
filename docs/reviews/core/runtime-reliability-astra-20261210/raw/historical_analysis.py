import pathlib,json,collections,hashlib,datetime as dt
src=pathlib.Path("/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-d5-f4-r2-neon-eng01-08-remediation-20261210-patch/bench/evidence/core-d5-f4-r2-neon-eng01-08-remediation-20261210/raw_logs")
dest=pathlib.Path(__file__).parent
out={}
for stem in ['224','234','282-runtime-retention-baseline','282-runtime-retention-loose-successor']:
 f=src/(stem+'.jsonl')
 rows=[json.loads(i) for i in f.read_bytes().splitlines() if i]
 tests={}; dur=None; start=None; last=None; pending={}; skips=[]; failures=[]; panic=[]; stacks=collections.Counter()
 for e in rows:
  a=e.get('Action'); n=e.get('Test',''); txt=e.get('Output','').strip()
  tm=dt.datetime.fromisoformat(e['Time'].replace('Z','+00:00')) if e.get('Time') else None
  if a=='start': start=tm
  if not n and a in ['pass','fail']: dur=e.get('Elapsed'); last=tm
  if n and '/' not in n and a=='run': tests[n]={'start_s':round((tm-start).total_seconds(),6),'terminal':None}; pending[n]=True
  if n and '/' not in n and a in ['pass','skip','fail']:
   tests[n].update(terminal=a,elapsed=e.get('Elapsed'));pending.pop(n,None)
   if a=='skip':skips.append(n)
   if a=='fail':failures.append(n)
  if 'panic: test timed out' in txt or 'retained 199 ordinary checkpoints' in txt or 'WARNING: DATA RACE' in txt: panic.append(txt)
  if 'database/sql.' in txt: stacks['database/sql']+=1
  if 'os/exec.' in txt: stacks['os/exec']+=1
  if 'runtime.gopark' in txt: stacks['runtime.gopark']+=1
 d=[(v.get('elapsed',0),k) for k,v in tests.items() if v['terminal']]
 res={'sha256':hashlib.sha256(f.read_bytes()).hexdigest(),'origin':str(f),'package_s':dur,'top':len(tests),'terminal_counts':dict(collections.Counter(v['terminal'] for v in tests.values() if v['terminal'])),'sum_completed_top_level_elapsed_s':round(sum(i[0] for i in d),3),'pending_top':{n:tests[n] for n in pending},'top_five_longest':sorted(d,reverse=True)[:5],'skips':skips,'failures':failures,'markers':panic,'stack_signatures':dict(stacks),'all_top_tests':tests}
 out[stem]=res
 print(stem,{k:v for k,v in res.items() if k not in ['all_top_tests','origin','top_five_longest']})
(dest/'historical_analysis.json').write_text(json.dumps(out,indent=2)+'\n')

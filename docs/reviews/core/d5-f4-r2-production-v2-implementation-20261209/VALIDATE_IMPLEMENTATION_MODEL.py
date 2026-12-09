"""Read-only, offline F4-R2 v2.1 successor; architectural witness, not a runtime proof."""
from pathlib import Path
from hashlib import sha256
import argparse, json, re, subprocess, sys
if not __debug__: raise RuntimeError("validation requires enabled assertions")
ap=argparse.ArgumentParser();ap.add_argument('--design',type=Path,required=True);p=ap.parse_args().design.resolve()
# These are the reviewed bytes. Verify all 18 entries before reading the model or running the sealed size fixture.
manifest=(p/'SHA256SUMS').read_text().splitlines(); assert len(manifest)==18
paths=set()
for ln in manifest:
 h,n=ln.split('  ',1);assert '/' not in n and n not in paths and re.fullmatch('[a-f0-9]{64}',h)
 assert sha256((p/n).read_bytes()).hexdigest()==h,n;paths.add(n)
frozen=p/'VALIDATE_DESIGN.py'
assert sha256(frozen.read_bytes()).hexdigest()=='e69983956706438fc9b5730cfc7b1979904727142aaf86afd702c7b7ea6a8e73'
def unique(pairs):
 out={}
 for k,v in pairs: assert k not in out,k;out[k]=v
 return out
def load(n):return json.loads((p/n).read_text(),object_pairs_hook=unique)
model=load('REVISED_RECOVERY_STATE_MACHINE.json')
table=load('REVISED_SEVEN_AXIS_TRANSITION_MATRIX.json'); combined=load('REVISED_COMBINED_STATE_MATRIX.json')['combinedStates']
axes=['Scope Authority','Root Authority','Server Lifecycle','Writer Lifecycle','Retirement Ownership','Configuration Publication','Recovery Progress']
state_lists=[s.split() for s in [
'S_UNINIT S_VALID S_DRIFT_DETECTED S_UNKNOWN_CORRUPT',
'R_UNINIT R_HEALTHY R_CAPACITY_FULL R_READ_ONLY_DEGRADED R_UNSUPPORTED_FS R_UNKNOWN_CORRUPT',
'DETACHED STOPPED STARTING RUNNING_LIVE_VALID RUNNING_LIVE_INVALID CLOSED',
'W_IDLE W_CAPTURED W_STAGING_UNLOCKED W_STAGED W_COMMIT_LOCKED W_COMMITTED W_ABORTED_FENCED W_FAILED_IO W_PREEMPTED',
'C_CLEAN C_ARMED C_ELIGIBLE C_RETRY_PENDING C_SETTLED C_DISMISSED_UNPUBLISHED C_UNKNOWN',
'P_IDLE P_CAS_LOCKED P_SIDECAR_PREARMED P_CONFIG_COMMITTED P_RELOAD_PREPARED P_RELEASES_JOINED P_COMPLETE P_ABORTED_PRE_PUBLISH P_PRECOMMIT_OUTCOME_UNKNOWN P_POSTCOMMIT_FINALIZE_UNKNOWN',
'G_IDLE G_SLICE_ACTIVE G_CURSOR_PERSISTED G_CURSOR_DEGRADED G_SLICE_DONE']]
assert table['axes']==axes==[r['name'] for r in model['axes']]
assert [r['states'] for r in model['axes']]==state_lists
domains=dict(zip(axes,state_lists)); allstates=set(sum(state_lists,[]));assert len(allstates)==47
start={a:s[0] for a,s in zip(axes,state_lists)}; assert all(r['initial']==start[r['name']] for r in model['axes'])
rows=table['transitions'];assert [r['id'] for r in rows]==['T%03d'%x for x in range(1,114)]
by={r['id']:r for r in rows}; triples=set()
for r in rows:
 a=r['axis'];assert r['from'] in domains[a] and r['to'] in domains[a] and r['event'] and all(isinstance(r[f],str) and r[f].strip() for f in ('stateOwner','linearizationPoint','durableWrites','failureBehavior','recoveryEvent','revisionAndEpoch','capacityImpact','preconditions'))
 k=(a,r['from'],r['event']);assert k not in triples; triples.add(k)
def reach(a,s):
 done={s}
 while True:
  n=done|{r['to'] for r in rows if r['axis']==a and r['from'] in done}
  if n==done:return done
  done=n
for r in model['axes']:
 a=r['name']; ss=set(domains[a]); assert reach(a,start[a])==ss
 sinks={s for s in ss if not any(x['axis']==a and x['from']==s and x['to']!=s for x in rows)}
 assert sinks==set(r['axisTerminalStates'])
 assert all(x['axisTerminal']==(x['to'] in sinks) for x in rows if x['axis']==a)
for state in ('P_CONFIG_COMMITTED','P_POSTCOMMIT_FINALIZE_UNKNOWN','P_RELOAD_PREPARED','P_RELEASES_JOINED'):
 assert 'P_ABORTED_PRE_PUBLISH' not in reach(axes[5],state)
# Six concrete legacy aliases for the Server lifecycle, and the separate Global trust vocabulary.
trust={'STABLE','TRUST_PREPARED','TRUST_COMMITTED','TRUST_OUTCOME_UNKNOWN','QUARANTINED'}
assert set(model['trustAuthority']['decisionStates'])==trust
# Fail closed for standalone uppercase symbols rather than matching only a few
# state prefixes: this catches misspelled bare Server states, TRUST_ and bad-width IDs.
all_caps=re.compile(r'(?<![A-Za-z0-9_])[A-Z][A-Z0-9_]*(?![A-Za-z0-9_])')
nonstate=set("""A ACL ADR API ASCII B BOM C CAS CLEAN CLI CS1 CS2 CS3 CS4 CS5 CS6 CS7 CS8 D3 D5 D5_F4_R2_REVISED_DESIGN_INDEPENDENT_REVISE_REQUIRED D5_F4_R2_REVISED_DESIGN_V2_1_READY_FOR_NEON_REVIEW DB E EACCES EINVAL EIO ENOENT ENOSPC ENOTSUP EOPNOTSUPP EROFS EWOULDBLOCK F F1 F3 F4 F4R2 FAILED_IO FD FS FULL FUSE F_FULLFSYNC G GPT GT GTA H HEALTHY HP2 I ID IPC JSON L MCP NEON NFC NFD O OS O_CLOEXEC O_CREATE O_EXCL O_NOFOLLOW O_RDWR P1 P2 P3 PASS PATH PID PLANNER_DECISION_PACKAGE PREPARED R1 R2 REVISED_COMBINED_STATE_MATRIX REVISED_LOCKING_AND_PLATFORM_MATRIX REVISED_REPAIR_AND_QUARANTINE REVISED_RETIREMENT_INTENT_SCHEMA REVISED_SEVEN_AXIS_TRANSITION_MATRIX RPC RSS SEVEN_AXIS_STATE_REVIEW SHA SHA256SUMS STAGED TTY U UI UNKNOWN UX VALIDATE_DESIGN ZIP""".split())
def bad_tokens(string):
 return (set(all_caps.findall(string))-allstates-trust-set(by)-nonstate)|(set(re.findall(r'\bT[0-9]+\b',string))-set(by))
for f in (list(p.glob('*.json'))+list(p.glob('*.md'))):
 unexpected=bad_tokens(f.read_text());assert not unexpected,(f.name,unexpected)
for sample in ('T02','T1000','T999','RUNNING_LIVE_GUESSED','STOPEPD','TRUST_FORGED','W_NONSTATE'):
 assert bad_tokens(sample)=={sample},sample
assert not bad_tokens('T092 STOPPED TRUST_COMMITTED W_FAILED_IO')
assert [x['id'] for x in combined]==['CS%d'%i for i in range(1,9)]
base=['S_VALID','R_HEALTHY','DETACHED','W_IDLE','C_CLEAN','P_IDLE','G_IDLE']
def vector(mod):
 z=list(base)
 for i,q in mod.items():z[i]=q
 return tuple(z)
expected={'CS1':vector({}),'CS2':vector({}),'CS3':vector({3:'W_ABORTED_FENCED',5:'P_ABORTED_PRE_PUBLISH'}),'CS4':vector({}),'CS5':vector({2:'CLOSED',6:'G_SLICE_DONE'}),'CS6':vector({5:'P_COMPLETE'}),'CS7':vector({}),'CS8':vector({})}
def walk(x,steps):
 v=dict(x)
 for id in steps:
  row=by[id]; a=row['axis']; assert v[a]==row['from'],(id,tuple(v.values()));v[a]=row['to']
 return v
n=0
for c in combined:
 named=c['recoveryTransitions']; paths=c['recoveryPaths'];assert named and len(set(named))==len(named) and named==[q['id'] for q in paths]
 for q in paths:
  assert (q['axis'],q['from'],q['to'])==tuple(by[q['id']][k] for k in ('axis','from','to')),q
 assert c['invariant'] and len(c['requiredGuards'])>=2
 variants=[(c['productWitness'],c['productRecoveryWitness'])]
 if c['id']=='CS6':variants.append((c['alternateProductWitness'],c['alternateProductRecoveryWitness']))
 for prefix,suffix in variants:
  mid=walk(start,prefix);assert all(mid[a] in allowed and set(allowed)<=set(domains[a]) for a,allowed in c['predicates'].items())
  after=walk(mid,suffix);assert tuple(after[a] for a in axes)==expected[c['id']],(c['id'],after);n+=1
assert n==9
assert by['T092']['event']=='verified_prev_never_published' and by['T092']['from']=='P_PRECOMMIT_OUTCOME_UNKNOWN' and by['T092']['to']=='P_ABORTED_PRE_PUBLISH'
# Never treat equality of observed old bytes as this positive transaction witness.
assert by['T051']['failureBehavior']=='I/O -> FAILED_IO' and 'FAILED_IO' in by['T054']['failureBehavior']
overlay={'T051':'W_FAILED_IO','T054':'W_FAILED_IO'};assert set(overlay.values())<=allstates
legacy=subprocess.run([sys.executable,'-I','-B',str(frozen)],capture_output=True,text=True,check=True)
print(legacy.stdout.strip()); print('SUCCESSOR structural PASS: sealed 18/18; complete seven-axis vectors 9/9; recovery path IDs/axis/from/to 8/8; 113 rows; trust/lifecycle vocabulary; T051/T054 normative W_FAILED_IO; T092 requires affirmative never-published proof.')
print('No runtime coverage, exploit replay, authorization, or platform qualification is implied.')

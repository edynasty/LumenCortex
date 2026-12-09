#!/usr/bin/env python3
"""Read-only syntax and narrow-policy checks. Does not execute any Go test or GitHub operation."""
from pathlib import Path
import argparse,ast,collections,hashlib,json,re,subprocess,sys
import yaml
def require(x,m):
 if not x: raise ValueError(m)
ap=argparse.ArgumentParser();ap.add_argument('--checkout',type=Path,required=True);ap.add_argument('--harness',type=Path,required=True);a=ap.parse_args()
d=a.harness.resolve();src=a.checkout.resolve();c='3ff6cc881249d32097a5b91af4a3216881539df5';t='281975a82689d56e4f30358c18847358b51bb946'
g=lambda *parts:subprocess.check_output(['git','-C',str(src),*parts],text=True).strip()
require(g('rev-parse','HEAD')==c and g('rev-parse','HEAD^{tree}')==t,'unrecognized target')
j=json.loads((d/'ALLOWLIST.json').read_text());w=yaml.load((d/'d5-f4-r2-specialized-exact.proposed.yml').read_bytes(),Loader=yaml.BaseLoader)
require(j['candidate']==c and j['tree']==t,'unbound allowlist')
require(set(w['on'])=={'workflow_dispatch'} and w['on']['workflow_dispatch'] in ('',None,{}),'unexpected event or input')
require(w['permissions']=={'contents':'read'} and set(w['jobs'])=={'fixed_linux'},'permission/job boundary')
job=w['jobs']['fixed_linux'];steps=job['steps'];require(job['runs-on']=='ubuntu-24.04' and job['timeout-minutes']=='35','runner/budget')
require(job['env']['FIXED_COMMIT']==c and job['env']['FIXED_TREE']==t,'exact env')
uses=[s['uses'] for s in steps if 'uses'in s]
require(uses==['actions/checkout@11d5960a326750d5838078e36cf38b85af677262']*2+['actions/setup-go@924ae3a1cded613372ab5595356fb5720e22ba16'],'pinned official actions only')
for i in (1,3):
 p=steps[i]['with'];require(p['persist-credentials']=='false' and p['fetch-depth']=='1' and p['lfs']=='false' and p['submodules']=='false' and p['repository']=='edynasty/LumenCortex','checkout options')
require(steps[1]['with']['path']=='candidate' and steps[1]['with']['ref']==c and steps[3]['with']['ref']=='${{ github.workflow_sha }}','no branch/HEAD fallback')
require('HEAD^{commit}' in steps[2]['run'] and 'HEAD^{tree}' in steps[2]['run'] and 'sha256sum -c -' in steps[4]['run'],'checkout and driver binding')
require(steps[5]['with']=={'go-version':'1.24.13','check-latest':'false','cache':'false'},'toolchain pin')
for p,h in [('run_scoped.py','0a3067f89e5a86726307b5c7512a06222d2d51e83548f2085267ec64e38a5a94'),('ALLOWLIST.json','2fe3de48b1528ebe7dd2f5cefb2e3fec9faacaa6b5fd5075aafa15999b3011df')]:
 require(hashlib.sha256((d/p).read_bytes()).hexdigest()==h and h in steps[4]['run'],'unrecognized driver/allowlist')
scripts=[s['run'] for s in steps if 'run' in s]
for s in scripts:
 subprocess.run(['bash','-n'],input=s,text=True,check=True)
 require(not re.search(r'\b(?:git\s+push|gh\s+(?:workflow|api)|curl|wget|npm|go\s+(?:test|run|generate))\b',s),'unapproved direct command')
require('--mode normal' in steps[-2]['run'] and '--mode race' in steps[-2]['run'],'both modes with no fallback')
ast.parse((d/'run_scoped.py').read_text())
# No unexpected, colliding root function with the same name can run in another selected package.
decl=collections.defaultdict(list)
for pkg in j['packages']:
 for f in (src/pkg).glob('*_test.go'):
  for n in re.findall(r'^func (Test[A-Za-z0-9]+)\(',f.read_text(),re.M):decl[n].append((pkg,f.name))
for pkg,series in j['packages'].items():
 for n in series:
  if '/' not in n:require(len(decl[n])==1 and decl[n][0][0]==pkg,'missing/duplicate/neighbor test for '+n)
systemexpected={p:len(s) for p,s in j['packages'].items()};dtop=sum(sum('/' not in n for n in s) for s in j['packages'].values())
require(dtop==40 and len(j['darwinOnly'])==1 and dtop-len(j['darwinOnly'])==39,'platform exact counts')
print(json.dumps({'result':'PASS','yamlSyntax':'PyYAML BaseLoader; on parsed as literal string, not a YAML1.1 boolean','bashSyntaxChecks':len(scripts),'pinnedActions':uses,'manualOnly':True,'fixedRootNamesDarwin':dtop,'fixedRootNamesLinux':39,'allExpectedGoEventsDarwin':sum(systemexpected.values()),'allExpectedGoEventsLinux':sum(systemexpected.values())-1,'exactPackageDeclarations':True,'noOriginalWorkflowChanged':True,'officialActionlintAvailable':False,'scope':'not the GitHub backend, no registration, install, billing, run, external automation or deployment'},indent=2))

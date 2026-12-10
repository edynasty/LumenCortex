from pathlib import Path
import hashlib,json,shutil,subprocess
root=Path("/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-runtime-reliability-astra-20261210"); base=Path("/Users/tangxingpeng/IdeaProjects/me/LumenCortex"); src=Path("/Users/tangxingpeng/IdeaProjects/me/LumenCortex/wt/core-d5-f4-r2-neon-eng01-08-remediation-20261210-patch/bench/evidence/core-d5-f4-r2-neon-eng01-08-remediation-20261210/raw_logs"); out=Path(__file__).parent
h=lambda p:hashlib.sha256(p.read_bytes()).hexdigest()
frozen='d7711826c91ff487d1f6d6e4ca9d99aecf95159b'
checks={}
for p in ['core-runtime-remediation-handoff-20261210','core-d5-f4-r2-owner-acceptance-publication-20261210','core-d5-f4-r2-final-test-neon-adjudication-20261210','core-d5-f4-r2-eng01-08-neon-targeted-review-20261210']:
 d=(root if p!='core-d5-f4-r2-eng01-08-neon-targeted-review-20261210' else base)/'bench/evidence'/p
 mf=d/'SHA256SUMS'; rs=[]
 for line in mf.read_text().splitlines():
  if not line.strip():continue
  sha,rel=line.split(maxsplit=1); rel=rel.lstrip('*'); path=d/rel; assert path.resolve().is_relative_to(d.resolve()); val=h(path); assert val==sha,(p,rel,val,sha)
  rs.append(rel)
 gitmatch=None
 if d.is_relative_to(root):
  blob=subprocess.check_output(['git','show',frozen+':'+str(mf.relative_to(root))],cwd=root);assert hashlib.sha256(blob).hexdigest()==h(mf);gitmatch=frozen
 checks[p]={'root':str(d),'manifest':h(mf),'entries_checked':len(rs),'matched':True,'manifest_matches_git':gitmatch}
historical={}
for name in ['224.jsonl','234.jsonl','282-runtime-retention-baseline.jsonl','282-runtime-retention-loose-successor.jsonl','224.receipt.json','234.receipt.json','282-runtime-retention.receipt.json']:
 p=src/name;historical[name]={'path':str(p),'sha256':h(p)}
other={}
for p in [base/'bench/evidence/core-2.0-p2-joint-remediation-20261202/CORE_P2_JOINT_REMEDIATION_REPORT.md',base/'bench/evidence/core-p2-opus-incremental-review-20261203/CORE_P2_OPUS_INCREMENTAL_FINDINGS.json',base/'bench/evidence/core-2.0-p2-joint-review-ruling-20261202/CORE_P2_JOINT_REVIEW_RULING.json',base/'bench/evidence/core-d5-f4-r2-eng01-08-neon-targeted-review-20261210/RUNTIME_CAUSALITY_REVIEW.md',base/'bench/evidence/core-d5-f4-r2-eng01-08-neon-targeted-review-20261210/probes_new/runtime__neon_runtime_causality_witness_test.go']:
 other[p.name]={'path':str(p),'sha256':h(p)}
(out/'predecessor_evidence_index.json').write_text(json.dumps({'sealed_bundles':checks,'historical_logs':historical,'other_refs':other},indent=2)+'\n')
print({k:v['entries_checked']for k,v in checks.items()})

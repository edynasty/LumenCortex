"""Read-only validation of this proposed documentation package; not Core tests."""
from pathlib import Path
import hashlib
import json
import re
import sys

root = Path(__file__).resolve().parents[1]
errors = []
required = [
    'README.md', 'CURRENT_ARCHITECTURE_AND_FRONTIER.md',
    'HOST_CONTRACT_DESIGN.md', 'DAEMON_ARCHITECTURE.md',
    'IPC_PROTOCOL_DESIGN.md', 'DAEMON_LIFECYCLE_AND_RECOVERY.md',
    'PLUGIN_PLATFORM_EVOLUTION.md', 'CORE_DESKTOP_COMPATIBILITY.md',
    'DAEMON_SECURITY_MODEL.md', 'CORE_2_0_INTEGRATION_PLAN.md',
    'ARCHITECTURE_RESEARCH.md', 'DESIGN_DECISION_REGISTER.md',
    'DESIGN_DECISION_REGISTER.json', 'DESIGN_FRONTIER.json',
    'evidence/LC_SOURCE_INDEX.json', 'evidence/BASELINE_AND_SCOPE.json',
    'evidence/DESIGN_REVIEW_CORRECTIONS.md', 'evidence/DESIGN_VALIDATION.md'
]
for name in required:
    if not (root / name).is_file(): errors.append('missing ' + name)

json_files = list(root.rglob('*.json'))
for path in json_files:
    try: json.loads(path.read_text())
    except Exception as ex: errors.append(f'invalid JSON {path.name}: {ex}')

local_links = 0
examples = 0
for path in root.rglob('*.md'):
    content = path.read_text()
    for dest in re.findall(r'\]\(([^)]+)\)', content):
        if dest.startswith(('http:', 'https:', 'mailto:', '#')): continue
        local_links += 1
        if not (path.parent / dest.split('#')[0]).exists():
            errors.append(f'broken link {path.relative_to(root)} -> {dest}')
    if path.parent == root:
        for example in re.findall(r'```json\n(.*?)\n```', content, re.S):
            examples += 1
            try: json.loads(example)
            except Exception as ex: errors.append(f'invalid example {path.name}: {ex}')

register = json.loads((root / 'DESIGN_DECISION_REGISTER.json').read_text())
decisions = {d['id']: d for d in register['decisions']}
if len(decisions) != 24 or len(register['decisions']) != 24:
    errors.append('decision count or uniqueness')
if register['owner_frontier'] != ['HP-01','HP-02','HP-03','HP-04']:
    errors.append('owner frontier mismatch')
if register['implementation_authorized'] is not False:
    errors.append('unexpected implementation authorization')
fields = ['current_design','options','upstream_implementation','lc_fit',
          'advantages','disadvantages','risks','dependencies','recommended_option',
          'recommendation','rationale','core_2_0_impact','evidence']
seen, active = set(), set()
def visit(key):
    if key in active: raise ValueError('cycle ' + key)
    if key in seen: return
    active.add(key)
    for dep in decisions[key]['dependencies']: visit(dep)
    active.remove(key)
    seen.add(key)
for key, item in decisions.items():
    for field in fields:
        if field not in item: errors.append(f'{key} missing {field}')
    if item['recommended_option'] not in [x['id'] for x in item['options']]:
        errors.append(key + ' invalid recommendation')
    for evidence in item['evidence']:
        if not (root / evidence).is_file(): errors.append(key + ' missing evidence')
try:
    for key in decisions: visit(key)
except (KeyError, ValueError) as ex: errors.append(str(ex))

frontier = json.loads((root / 'DESIGN_FRONTIER.json').read_text())
if {n['id'] for n in frontier['nodes']} != set(decisions):
    errors.append('frontier/register IDs disagree')
for node in frontier['nodes']:
    if node['depends_on'] != decisions[node['id']]['dependencies']:
        errors.append('frontier dependencies disagree: ' + node['id'])
gates = set(re.findall(r'HP-G\d\d', (root / 'CORE_DESKTOP_COMPATIBILITY.md').read_text()))
if gates != {f'HP-G{i:02d}' for i in range(1,25)}: errors.append('gate IDs disagree')

source = json.loads((root / 'evidence/LC_SOURCE_INDEX.json').read_text())
if source['entry_count'] != 60 or len(source['entries']) != 60:
    errors.append('LC source entries mismatch')
upstream_count = 0
for name, key in [('research_client_protocols_sources.json','files'),
                  ('research_plugin_hosts_sources.json','sources')]:
    entries = json.loads((root/'evidence'/name).read_text())[key]
    upstream_count += len(entries)
    for entry in entries:
        if not re.fullmatch('[0-9a-f]{40}', entry['revision']):
            errors.append('invalid upstream revision')
        if not re.fullmatch('[0-9a-f]{64}', entry['sha256']):
            errors.append('invalid upstream digest')
smoke = json.loads((root/'evidence/ipc-feasibility/macos-result.json').read_text())
source_digest = hashlib.sha256((root/'evidence/ipc-feasibility/ipc_feasibility.go.txt').read_bytes()).hexdigest()
if source_digest != smoke['source_sha256'] or smoke['exit_code'] != 0:
    errors.append('feasibility source/exit mismatch')

manifest_count = 0
manifest = root / 'SHA256SUMS'
if '--check-manifest' in sys.argv:
    if not manifest.is_file(): errors.append('missing manifest')
    else:
        for line in manifest.read_text().splitlines():
            digest, relative = line.split('  ',1)
            path = root / relative
            manifest_count += 1
            if not path.is_file() or hashlib.sha256(path.read_bytes()).hexdigest() != digest:
                errors.append('manifest mismatch ' + relative)
        actual = {str(p.relative_to(root)) for p in root.rglob('*') if p.is_file() and p != manifest}
        listed = {line.split('  ',1)[1] for line in manifest.read_text().splitlines()}
        if actual != listed: errors.append('manifest file coverage mismatch')

print(json.dumps(dict(status='PASS' if not errors else 'FAIL',
    scope='documentation consistency only; no production acceptance',
    json_files=len(json_files), local_links=local_links, json_examples=examples,
    decisions=len(decisions), owner_decisions=len(register['owner_frontier']),
    decision_graph_acyclic=len(seen)==24, gates=len(gates),
    lc_source_entries=source['entry_count'], upstream_hashed_files=upstream_count,
    feasibility_source_digest_matches=source_digest==smoke['source_sha256'],
    manifest_entries_checked=manifest_count, errors=errors), ensure_ascii=False, indent=2))
sys.exit(1 if errors else 0)

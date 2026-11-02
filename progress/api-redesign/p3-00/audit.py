"""台帳・操作所有者・現状の接続を読取り専用で照合する。標準ライブラリのみ使用。"""
from pathlib import Path
import ast
import collections
import csv
import re

ROOT = Path(__file__).resolve().parents[3]
DIR = Path(__file__).resolve().parent
rows = list(csv.DictReader((DIR / 'ledger.tsv').open(), delimiter='\t'))
operations = set(re.findall(r'\{ID: "([^"]+)"', (ROOT / 'api/generated/registry/registry.go').read_text()))
openapi_operations = set(re.findall(r'^      operationId: (\S+)$', (ROOT / 'api/openapi.yaml').read_text(), re.M))
assert operations == openapi_operations
mapping = ast.parse((DIR / 'build_ledger.py').read_text())
unit_operations = next(ast.literal_eval(n.value) for n in mapping.body if isinstance(n, ast.Assign) and any(isinstance(t, ast.Name) and t.id == 'unit_operations' for t in n.targets))
owner = {op: unit for unit, text in unit_operations.items() for op in text.split()}
facade = '\n'.join((ROOT / p).read_text() for p in ['internal/application/facade.go', 'internal/application/playback.go'])
routes = set(re.findall(r'f.routes\["([^"]+)"\]', facade)) | {'getCapabilities'}
transport_routes = set(re.findall(r'"([^"]+)": r\.', (ROOT / 'server/apiruntime_dispatcher.go').read_text()))
covered = {op for r in rows if r['disposition'] == 'operation' for op in r['target'].split('|') if not op.startswith('GAP:')}
new_operations = set((DIR / 'new-operations.txt').read_text().splitlines())
assert covered.isdisjoint(new_operations)
assert covered | new_operations == operations
assert set(owner) <= operations
unregistered = operations - routes - transport_routes
assert unregistered <= set(owner), sorted(unregistered - set(owner))
for r in rows:
    if r['phase3Unit'] not in ['done', '-']:
        assert r['phase3Unit'] in unit_operations
    if r['disposition'] == 'operation' and r['phase3Unit'] == 'done':
        assert not set(r['target'].split('|')) & set(owner), r

# P3-00 時点の実装と inventory の集合も照合する。Phase 5 で旧実装を
# 削除した後はこの snapshot 監査ではなく Go の台帳テストを使用する。
legacy_sources = [p for p in (ROOT / 'server').glob('*.go') if not p.name.endswith('_test.go')]
legacy_text = '\n'.join(p.read_text() for p in legacy_sources)
actual = {}
actual['appMethod'] = set(re.findall(r'^func \([^)]*\*?App\) ([A-Z]\w*)\(', legacy_text, re.M))
actual['cAbi'] = set(re.findall(r'\b(uxm_\w+)\(', (ROOT / 'cmd/uxcore/uxcore.h').read_text()))
actual['musicApi'] = set(re.findall(r'^  (\w+): ', (ROOT / 'src/renderer/js/core/bridge.ts').read_text(), re.M))
registered = []
registered_handlers = []
for name in ['app_pairing.go', 'app_remote.go', 'app_sync.go', 'app_local.go']:
    for line in (ROOT / 'server' / name).read_text().splitlines():
        if 'mux.HandleFunc(' in line:
            match = re.search(r'"(/v1/[^"]+)"', line)
            registered.append(match[1] if match else '/v1/local/shutdown')
            registered_handlers.append(re.search(r'HandleFunc\([^,]+,\s*([^)]+)\)', line)[1])
assert len(registered) == 25
assert len(set(registered_handlers)) == 24
assert 'HandleFunc("/embed"' in (ROOT / 'server/embed_host.go').read_text()
actual['lanRoute'] = set(registered) | {'/embed'}
actual['tvosRoute'] = set(re.findall(r'case \("(?:GET|POST)", "([^"]+)"\):', (ROOT / 'UX-Music-Mobile/UX-Music-TV/TVRemoteControlServer.swift').read_text()))
events = set(re.findall(r'\b(?:emit|emitOrQueueIntent)\(\s*"([^"]+)"', legacy_text))
constants = dict(re.findall(r'const (\w+) = "([^"]+)"', legacy_text))
for name in re.findall(r'eventsEmitFunc\(\s*\w+,\s*(\w+),', legacy_text):
    if name in constants:
        events.add(constants[name])
actual['event'] = events
renderer = '\n'.join(p.read_text() for p in (ROOT / 'src/renderer').rglob('*.ts') if 'wailsjs' not in p.parts and not p.name.endswith('.d.ts'))
listeners = set(re.findall(r"(?:\.on|EventsOn)\(\s*['\"]([^'\"]+)['\"]", renderer))
on_block = re.search(r'\bON: \{([^}]+)\}', (ROOT / 'src/renderer/js/core/env-setup.ts').read_text())[1]
channels = dict(re.findall(r"(\w+): '([^']+)'", on_block))
for key in re.findall(r'\.on\(CHANNELS\.ON\.(\w+)', renderer):
    listeners.add(channels[key])
actual['rendererListener'] = listeners - events
actual['dto'] = set()
for row in rows:
    if row['source'] == 'dto':
        path = row['legacyRef'].rsplit(':', 1)[0]
        name = row['legacyName'].rsplit('.', 1)[-1]
        assert re.search(r'^type ' + re.escape(name) + r'\b', (ROOT / path).read_text(), re.M), row
        actual['dto'].add(row['legacyName'])
for source, names in actual.items():
    wanted = {r['legacyName'] for r in rows if r['source'] == source}
    assert names == wanted, (source, sorted(names - wanted), sorted(wanted - names))

units_text = (DIR / 'units.md').read_text()
for unit, operation_text in unit_operations.items():
    heading = re.search(rf'^## {unit}：.*$', units_text, re.M)
    assert heading, unit
    end = units_text.find('\n## ', heading.end())
    block = units_text[heading.end():end if end >= 0 else len(units_text)]
    operation_line = next(line for line in block.splitlines() if line.startswith('- 操作'))
    assert set(re.findall(r'`([^`]+)`', operation_line)) == set(operation_text.split()), unit

if __name__ == '__main__':
    print('旧実装の集合差分: 全 source で空（DTO は全 82 宣言の存在を照合）')
    print('source\toperation\tevent\tschema\ttransportInternal\tdeleted\ttotal')
    for source in dict.fromkeys(r['source'] for r in rows):
        counts = collections.Counter(r['disposition'] for r in rows if r['source'] == source)
        print('\t'.join([source] + [str(counts[d]) for d in ['operation','event','schema','transportInternal','deleted']] + [str(sum(counts.values()))]))
    print(f'旧項目={len(rows)}; registry={len(operations)}; OpenAPI={len(openapi_operations)}; 旧 operation 対応={len(covered)}; 新規={len(new_operations)}')
    print(f'facade route={len(routes)}; transport 専用={len(transport_routes)}; facade 未登録={len(operations-routes)}; handler 未実装={len(unregistered)}')
    gaps = [(r, t) for r in rows for t in r['target'].split('|') if t.startswith('GAP:')]
    print(f'GAP 行={len(gaps)}; GAP 種類={len(set(t for _,t in gaps))}; 削除={sum(r["disposition"]=="deleted" for r in rows)}')
    for unit, text in unit_operations.items():
        print(f'{unit} ({len(text.split())}): {text}')
    print('Phase 1–2 の担当 operation: ' + ' '.join(sorted(operations-set(owner))))

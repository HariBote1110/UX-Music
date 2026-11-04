"""旧・新 ABI のシンボル集合と全 struct の C 実測値を照合する。"""
import json
import pathlib
import re
import subprocess

root = pathlib.Path(__file__).resolve().parents[3]
out = root / 'cmd/uxcore/ctest_v2/.build'

def symbols(archive):
    result = subprocess.run(['nm', '-g', str(archive)], capture_output=True, text=True, check=True)
    return set(re.findall(r'\bT\s+_?(uxm_\w+)\s*$', result.stdout, re.M))

def declarations(header):
    return set(re.findall(r'^\w+[ \t*]+(uxm_\w+)\([^;]*\);', header.read_text(), re.M))

legacy = set((root / 'cmd/uxcore/ctest_v2/legacy-symbols.txt').read_text().split())
assert declarations(root / 'cmd/uxcore/uxcore.h') == legacy
aliases = dict(re.findall(r'^#define\s+(uxm_\w+)\s+(uxm_\w+)$', (root / 'cmd/uxcore/uxcore_v2.h').read_text(), re.M))
expected = {aliases.get(name, name) for name in declarations(root / 'api/abi/uxm_abi.h')}
assert expected and symbols(out / 'libuxcore.a') == legacy | expected
print(f'ABI symbols: legacy={len(legacy)} v2={len(expected)} union={len(legacy | expected)} OK')

golden = json.loads((root / 'api/generated/c/layout.golden.json').read_text())
source = ['#include "uxcore_v2.h"', '#include <stdio.h>', 'int main(void) {']
expected_lines = []
for name, layout in golden.items():
    if name.startswith('_'):
        continue
    source.append(f'printf("{name} size %zu align %zu\\n", sizeof({name}), _Alignof({name}));')
    expected_lines.append(f'{name} size {layout["size"]} align {layout["alignment"]}')
    for field, offset in layout['offsets'].items():
        source.append(f'printf("{name}.{field} %zu\\n", offsetof({name}, {field}));')
        expected_lines.append(f'{name}.{field} {offset}')
source.append('return 0; }')
(out/'layout.c').write_text('\n'.join(source))
subprocess.run(['cc', '-std=c11', '-Wall', '-Wextra', '-Werror', '-I'+str(root/'cmd/uxcore'), str(out/'layout.c'), '-o', str(out/'layout')], check=True)
actual = subprocess.check_output([str(out/'layout')], text=True).splitlines()
assert actual == expected_lines, (actual, expected_lines)
print('C layout: all sizeof/alignof/offsetof match layout.golden.json')

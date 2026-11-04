#!/usr/bin/env bash
set -euo pipefail

output_dir=${1:-build/uxcore}
mkdir -p "$output_dir"
output_dir=$(cd "$output_dir" && pwd)
go_binary=${GO:-$(command -v go || echo /usr/local/go/bin/go)}
export CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 MACOSX_DEPLOYMENT_TARGET=14.2
export CGO_CFLAGS="${CGO_CFLAGS:-} -mmacosx-version-min=14.2"
export CGO_LDFLAGS="${CGO_LDFLAGS:-} -mmacosx-version-min=14.2"
"$go_binary" build -buildmode=c-archive -o "$output_dir/libuxcore.a" ./cmd/uxcore
cp "$PWD/cmd/uxcore/uxcore_v2.h" "$output_dir/uxcore_v2.h"
cp "$PWD/api/abi/uxm_abi.h" "$output_dir/uxm_abi.h"
python3 - "$PWD/cmd/uxcore/uxcore.h" "$output_dir/libuxcore.h" "$PWD/api/abi/uxm_abi.h" "$PWD/cmd/uxcore/uxcore_v2.h" <<'PY'
import re
import sys
from pathlib import Path
pattern = re.compile(r'\b(uxm_[A-Za-z0-9_]+)\s*\(')
manual = set(pattern.findall(Path(sys.argv[1]).read_text()))
aliases = dict(re.findall(r'^#define\s+(uxm_\w+)\s+(uxm_\w+)$', Path(sys.argv[4]).read_text(), re.M))
v2 = {aliases.get(name, name) for name in pattern.findall(Path(sys.argv[3]).read_text())}
expected = manual | v2
generated = set(pattern.findall(Path(sys.argv[2]).read_text()))
if expected != generated:
    print(f'uxcore ABI mismatch: missing from generated header: {sorted(expected-generated)}; unexpected in generated header: {sorted(generated-expected)}', file=sys.stderr)
    sys.exit(1)
snapshot_pattern = re.compile(r'typedef\s+struct\s*\{([^}]*)\}\s*uxm_audio_snapshot_t\s*;')
def snapshot_fields(path):
    match = snapshot_pattern.search(Path(path).read_text())
    if match is None:
        print(f'uxcore ABI mismatch: missing uxm_audio_snapshot_t in {path}', file=sys.stderr)
        sys.exit(1)
    return ' '.join(match.group(1).split())
if snapshot_fields(sys.argv[1]) != snapshot_fields(sys.argv[2]):
    print('uxcore ABI mismatch: uxm_audio_snapshot_t fields differ', file=sys.stderr)
    sys.exit(1)
print(f'uxcore ABI verified: legacy={len(manual)} v2={len(v2)} union={len(expected)} symbols and snapshot fields')
PY

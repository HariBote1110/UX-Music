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
python3 - "$PWD/cmd/uxcore/uxcore.h" "$output_dir/libuxcore.h" <<'PY'
import re
import sys
from pathlib import Path
pattern = re.compile(r'\b(uxm_[A-Za-z0-9_]+)\s*\(')
manual = set(pattern.findall(Path(sys.argv[1]).read_text()))
generated = set(pattern.findall(Path(sys.argv[2]).read_text()))
if manual != generated:
    print(f'uxcore ABI mismatch: only in uxcore.h: {sorted(manual-generated)}; only in generated header: {sorted(generated-manual)}', file=sys.stderr)
    sys.exit(1)
print(f'uxcore ABI verified: {len(manual)} symbols')
PY

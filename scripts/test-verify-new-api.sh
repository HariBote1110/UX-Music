#!/usr/bin/env bash
set -euo pipefail

project_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
script="${project_root}/scripts/verify-new-api.sh"

if [[ ! -x "${script}" ]]; then
  echo "FAIL: verify-new-api.sh が実行可能ではありません" >&2
  exit 1
fi

# dry-run は実行せず、実行内容だけ表示する。どの cwd から呼んでも同じ結果になること。
output="$(cd / && "${script}" --dry-run 2>&1)"
grep -Fq "go run ./tools/e2everify" <<<"${output}"
grep -Fq "progress/api-redesign/verify/latest" <<<"${output}"
grep -Fq "UXM_LEDGER_STRICT=1" <<<"${output}"
grep -Fq "UXM_DECISIONS_STRICT=1" <<<"${output}"

custom_output="$(cd / && "${script}" --dry-run --out custom-verify-dir --skip-strict 2>&1)"
grep -Fq "custom-verify-dir" <<<"${custom_output}"
! grep -Fq "UXM_LEDGER_STRICT=1" <<<"${custom_output}"

if "${script}" --no-such-option >/dev/null 2>&1; then
  echo "FAIL: 未知のオプションが成功扱いになりました" >&2
  exit 1
fi

echo "PASS: verify-new-api.sh の引数解析と dry-run を確認しました"

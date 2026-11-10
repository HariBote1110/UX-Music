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

# コピーモード（--data）：入力を渡し、既定の出力先を copy-latest にし、既存の台帳検査は省く。
copy_output="$(cd / && "${script}" --dry-run --data /tmp/example-data 2>&1)"
grep -Fq -- "--data /tmp/example-data" <<<"${copy_output}"
grep -Fq "progress/api-redesign/verify/copy-latest" <<<"${copy_output}"
! grep -Fq "UXM_LEDGER_STRICT=1" <<<"${copy_output}"

# 相対パスの --data は呼び出し元のディレクトリから解決する（実行時に project root へ移動するため）。
relative_output="$(cd / && "${script}" --dry-run --data example-rel 2>&1)"
grep -Fq -- "--data /example-rel" <<<"${relative_output}"

# --trial は試用フォルダの指定の近道。
trial_output="$(cd / && "${script}" --dry-run --trial 2>&1)"
grep -Fq "ux-music-trial" <<<"${trial_output}"
grep -Fq "progress/api-redesign/verify/copy-latest" <<<"${trial_output}"
! grep -Fq "UXM_LEDGER_STRICT=1" <<<"${trial_output}"

# --with-strict を付けると、コピーモードでも既存の台帳検査を走らせる。
strict_output="$(cd / && "${script}" --dry-run --data /tmp/example-data --with-strict 2>&1)"
grep -Fq "UXM_LEDGER_STRICT=1" <<<"${strict_output}"

# 出力先を明示した場合は既定の copy-latest を使わない。
explicit_output="$(cd / && "${script}" --dry-run --data /tmp/example-data --out my-copy 2>&1)"
grep -Fq "my-copy" <<<"${explicit_output}"
! grep -Fq "copy-latest" <<<"${explicit_output}"

echo "PASS: verify-new-api.sh の引数解析と dry-run（コピーモードを含む）を確認しました"

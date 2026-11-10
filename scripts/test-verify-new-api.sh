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
grep -Fq "go build -o" <<<"${output}"
grep -Fq "./tools/e2everify" <<<"${output}"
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

# --start-timeout は harness へそのまま渡す（dry-run の表示で確認する）。
timeout_output="$(cd / && "${script}" --dry-run --data /tmp/example-data --start-timeout 300s 2>&1)"
grep -Fq -- "--start-timeout 300s" <<<"${timeout_output}"

# 実行経路：go run ではなく一度ビルドしたバイナリを直接起動する（終了コード 2 を保つため）。
# go を偽物に差し替え、偽の harness が受け取った引数と終了コードで判定する。
stub_dir="$(mktemp -d "${TMPDIR:-/tmp}/verify-stub.XXXXXX")"
trap 'rm -rf "${stub_dir}"' EXIT
cat >"${stub_dir}/go" <<'STUB'
#!/usr/bin/env bash
# 本物の go run は子の終了コード 2 を 1 に変える。偽の go run もそれを真似る。
if [[ "$1" == "build" ]]; then
  out=""
  while [[ $# -gt 0 ]]; do
    if [[ "$1" == "-o" ]]; then out="$2"; fi
    shift
  done
  printf '#!/usr/bin/env bash\nprintf "%%s\\n" "$*" >"%s/harness-args.txt"\nexit 2\n' "${STUB_DIR}" >"${out}"
  chmod +x "${out}"
  exit 0
fi
if [[ "$1" == "run" ]]; then
  echo "go run: child exited" >&2
  exit 1
fi
exit 0
STUB
chmod +x "${stub_dir}/go"
stub_status=0
(cd / && STUB_DIR="${stub_dir}" PATH="${stub_dir}:${PATH}" "${script}" --out "${stub_dir}/out" --skip-strict --start-timeout 300s >"${stub_dir}/console.txt" 2>&1) || stub_status=$?
if [[ "${stub_status}" -ne 2 ]]; then
  echo "FAIL: ハーネスの基盤エラー（終了コード 2）が 1 に変わりました（終了コード: ${stub_status}）" >&2
  cat "${stub_dir}/console.txt" >&2
  exit 1
fi
grep -Fq -- "--start-timeout 300s" "${stub_dir}/harness-args.txt"
grep -Fq -- "--out ${stub_dir}/out" "${stub_dir}/harness-args.txt"

echo "PASS: verify-new-api.sh の引数解析と dry-run（コピーモードを含む）を確認しました"

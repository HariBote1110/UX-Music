#!/usr/bin/env bash
set -euo pipefail

# 新 API（UX Music の契約）の検証を一度に回す入口。
# 1. 実プロセス検証ハーネス（tools/e2everify）：網羅表・旧機能の突き合わせ
# 2. 既存の台帳検査（internal/contracttest の厳格モード）
# 結果は一つの出力ディレクトリに集め、REPORT.md に既存の台帳検査の節を足す。
# 本番のデータフォルダ（~/Library/Application Support/ux-music）には書かない。
# --data（コピーモード）では、指定フォルダを一時コピーし、そのコピーに対してだけ動かす。
# 入力フォルダは読むだけで、書き込みも改名も削除もしない（隔離モードで起動する）。
# 使い方:
#   scripts/verify-new-api.sh
#   scripts/verify-new-api.sh --out <dir>
#   scripts/verify-new-api.sh --skip-strict
#   scripts/verify-new-api.sh --data <dir> [--with-strict]
#   scripts/verify-new-api.sh --trial
#   scripts/verify-new-api.sh --data <dir> --start-timeout 300s
#   scripts/verify-new-api.sh --dry-run   （または DRY_RUN=1）
# 終了コード: 0 全て合格 / 1 ハーネスまたは厳格検査が不合格 / 2 ハーネスの基盤エラー

project_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
default_out="progress/api-redesign/verify/latest"
copy_default_out="progress/api-redesign/verify/copy-latest"
trial_dir="${HOME}/Library/Application Support/ux-music-trial"
out_arg="${default_out}"
start_timeout=""
out_given=0
skip_strict=0
with_strict=0
data_dir=""
dry_run="${DRY_RUN:-0}"

usage() {
  cat <<'EOF'
使い方: scripts/verify-new-api.sh [オプション]

実プロセス検証ハーネス（go run ./tools/e2everify）を回し、続けて既存の
台帳検査（UXM_LEDGER_STRICT・UXM_DECISIONS_STRICT の contracttest）を実行する。

オプション:
  --out <dir>      出力ディレクトリ（既定: progress/api-redesign/verify/latest。
                   --data のときの既定は progress/api-redesign/verify/copy-latest）。
                   相対パスはリポジトリのルートから解決する
  --data <dir>     コピーモード：<dir>（旧または移行済みのデータフォルダ）を一時フォルダへ
                   コピーし、そのコピーで読み取り専用に検証する。隔離モードで起動し、
                   旧データと契約の突き合わせ（parity）を行う。既存の台帳検査は省く
                   （--with-strict で併せて実行）。<dir> は読むだけで、書き込まない
  --trial          --data "$HOME/Library/Application Support/ux-music-trial" の近道
  --start-timeout <duration>
                   製品の IPC が応答するまでの待ち時間（既定 180s）。初回起動は移行を
                   含むため、未移行の実データでは 46 秒ほどかかる
  --with-strict    コピーモードでも既存の台帳検査を実行する
  --skip-strict    既存の台帳検査を省略する
  --dry-run        実行せず、実行内容だけ表示する
  -h, --help       このヘルプを表示する

出力: REPORT.md（人が読む）、results.json（機械が読む）、process.log、
      harness-console.txt、strict-ledger.txt、strict-decisions.txt、
      コピーモードでは parity.json（実データの値を含むため Git に含めない）
EOF
}

fail() {
  echo "ERROR: $*" >&2
  exit 1
}

# absolute_path <path>: 相対パスは呼び出し元の作業ディレクトリから解決する（後で project root へ移動するため）。
absolute_path() {
  case "$1" in
    /*) printf '%s\n' "$1" ;;
    *) printf '%s/%s\n' "${PWD%/}" "$1" ;;
  esac
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --out)
      [[ $# -ge 2 ]] || fail "--out には値が必要です"
      out_arg="$2"
      out_given=1
      shift 2
      ;;
    --data)
      [[ $# -ge 2 ]] || fail "--data には値が必要です"
      data_dir="$(absolute_path "$2")"
      shift 2
      ;;
    --trial)
      data_dir="${trial_dir}"
      shift
      ;;
    --start-timeout)
      [[ $# -ge 2 ]] || fail "--start-timeout には値が必要です"
      start_timeout="$2"
      shift 2
      ;;
    --with-strict)
      with_strict=1
      shift
      ;;
    --skip-strict)
      skip_strict=1
      shift
      ;;
    --dry-run)
      dry_run=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "ERROR: 不明なオプションです: $1" >&2
      usage >&2
      exit 1
      ;;
  esac
done

if [[ -n "${data_dir}" ]]; then
  if [[ "${out_given}" == 0 ]]; then
    out_arg="${copy_default_out}"
  fi
  if [[ "${with_strict}" == 0 ]]; then
    skip_strict=1
  fi
fi

case "${out_arg}" in
  /*) out_dir="${out_arg}" ;;
  *) out_dir="${project_root}/${out_arg}" ;;
esac

renderer_dist="${project_root}/src/renderer/dist"
# ハーネスは一度ビルドして直接起動する。go run は子の終了コード 2（基盤エラー）を 1 に変えるため使わない。
harness_bin="<一時フォルダ>/e2everify"
harness_cmd=("${harness_bin}" --out "${out_dir}")
if [[ -n "${start_timeout}" ]]; then
  harness_cmd+=(--start-timeout "${start_timeout}")
fi
if [[ -n "${data_dir}" ]]; then
  harness_cmd+=(--data "${data_dir}")
fi
ledger_cmd=(env UXM_LEDGER_STRICT=1 go test ./internal/contracttest -run TestLegacyCoverageLedger -count=1)
decisions_cmd=(env UXM_DECISIONS_STRICT=1 go test ./internal/contracttest -run TestClientDecisionLedger -count=1)

if [[ -n "${data_dir}" ]]; then
  mode_label="copy（--data: ${data_dir} のコピーで検証）"
else
  mode_label="synthetic（生成した旧データで検証）"
fi

if [[ "${dry_run}" == 1 ]]; then
  echo "[dry-run] 実行モード: ${mode_label}"
  echo "[dry-run] 出力先: ${out_dir}"
  echo "[dry-run] 前提の確認: ${renderer_dist}"
  echo "[dry-run] (cd ${project_root} && go build -o ${harness_bin} ./tools/e2everify)"
  echo "[dry-run] (cd ${project_root} && ${harness_cmd[*]})"
  if [[ "${skip_strict}" == 1 ]]; then
    echo "[dry-run] 既存の台帳検査は省略（--skip-strict または --data）"
  else
    echo "[dry-run] (cd ${project_root} && ${ledger_cmd[*]})"
    echo "[dry-run] (cd ${project_root} && ${decisions_cmd[*]})"
  fi
  exit 0
fi

if [[ ! -d "${renderer_dist}" ]]; then
  fail "src/renderer/dist がありません。先に cd src/renderer && npm install && npm run build を実行してください"
fi

cd "${project_root}"
mkdir -p "${out_dir}"

# run_logged <log> <command...>: 出力をログへ保存し、終了コードを返す（set -e で止めない）。
run_logged() {
  local log="$1"
  shift
  local status=0
  "$@" >"${log}" 2>&1 || status=$?
  return "${status}"
}

# ハーネスを一時フォルダへビルドする。終了時に消す。
harness_tmp="$(mktemp -d "${TMPDIR:-/tmp}/e2everify-build.XXXXXX")"
trap 'rm -rf "${harness_tmp}"' EXIT
harness_bin="${harness_tmp}/e2everify"
harness_cmd[0]="${harness_bin}"
if ! go build -o "${harness_bin}" ./tools/e2everify >"${harness_tmp}/build.txt" 2>&1; then
  echo "ERROR: ハーネスのビルドに失敗しました" >&2
  tail -n 20 "${harness_tmp}/build.txt" >&2 || true
  exit 2
fi

harness_log="${out_dir}/harness-console.txt"
harness_status=0
run_logged "${harness_log}" "${harness_cmd[@]}" || harness_status=$?
if [[ "${harness_status}" -eq 2 ]]; then
  echo "ERROR: ハーネスの基盤エラーです（ログ: ${harness_log}）" >&2
  tail -n 20 "${harness_log}" >&2 || true
  exit 2
fi
if [[ ! -f "${out_dir}/REPORT.md" ]]; then
  echo "ERROR: REPORT.md が生成されませんでした（ログ: ${harness_log}）" >&2
  exit 2
fi

ledger_status="skipped"
decisions_status="skipped"
ledger_log="${out_dir}/strict-ledger.txt"
decisions_log="${out_dir}/strict-decisions.txt"
if [[ "${skip_strict}" != 1 ]]; then
  ledger_status="PASS"
  decisions_status="PASS"
  run_logged "${ledger_log}" "${ledger_cmd[@]}" || ledger_status="FAIL"
  run_logged "${decisions_log}" "${decisions_cmd[@]}" || decisions_status="FAIL"
fi

# 失敗した検査の出力から、未解決の行を指す行を最大 40 行まで抜き出す。
unresolved_lines() {
  grep -E '_test\.go:[0-9]+:|--- FAIL|line [0-9]+:' "$1" | head -n 40 || true
}

{
  printf '\n## 既存の台帳検査\n\n'
  printf '| 検査 | 結果 | 出力 |\n|---|---|---|\n'
  printf '| UXM_LEDGER_STRICT=1 TestLegacyCoverageLedger（旧機能の台帳） | %s | strict-ledger.txt |\n' "${ledger_status}"
  printf '| UXM_DECISIONS_STRICT=1 TestClientDecisionLedger（クライアントの判断台帳） | %s | strict-decisions.txt |\n\n' "${decisions_status}"
  if [[ "${skip_strict}" == 1 ]]; then
    printf '既存の台帳検査は省略した（--skip-strict または --data）。\n\n'
  fi
  for pair in "ledger:${ledger_status}:${ledger_log}" "decisions:${decisions_status}:${decisions_log}"; do
    IFS=':' read -r name status log <<<"${pair}"
    if [[ "${status}" == "FAIL" ]]; then
      printf '### %s の未解決の行（最大 40 行）\n\n```\n' "${name}"
      unresolved_lines "${log}"
      printf '```\n\n'
    fi
  done
} >>"${out_dir}/REPORT.md"

summary_line="$(grep '^operations=' "${harness_log}" || echo 'operations=（取得できず）')"
legacy_line="$(grep '^legacy rows=' "${harness_log}" || echo 'legacy rows=（台帳なし）')"
echo "新 API 検証の結果（${out_dir}）"
echo "0. 実行モード: ${mode_label}"
echo "1. ハーネス終了コード: ${harness_status}"
echo "2. ${summary_line}"
echo "3. ${legacy_line}"
echo "4. 既存の台帳検査: 旧機能の台帳=${ledger_status} / クライアントの判断台帳=${decisions_status}"
echo "5. 報告: ${out_dir}/REPORT.md"

if [[ "${harness_status}" -ne 0 ]]; then
  exit 1
fi
if [[ "${ledger_status}" == "FAIL" || "${decisions_status}" == "FAIL" ]]; then
  exit 1
fi
exit 0

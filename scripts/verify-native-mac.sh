#!/usr/bin/env bash
# Builds the Debug Mac app (uxcore, xcodegen, xcodebuild into the trial DerivedData)
# and runs the GUI verification mode of tools/e2everify against a synthetic fixture.
#
# Usage: scripts/verify-native-mac.sh [--skip-build] [--dry-run]
#   --skip-build  run the GUI harness against the existing app without building
#   --dry-run     print the commands only
#
# The harness never runs xcodebuild itself. Output: progress/api-redesign/verify/gui-latest
set -euo pipefail

project_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
derived_data_dir="${project_root}/UX-Music-Mac/build/trial-DerivedData"
app_path="${derived_data_dir}/Build/Products/Debug/UX Music Native.app"
out_dir="${project_root}/progress/api-redesign/verify/gui-latest"

skip_build=0
dry_run=0
for arg in "$@"; do
  case "${arg}" in
    --skip-build) skip_build=1 ;;
    --dry-run) dry_run=1 ;;
    *) echo "不明な引数: ${arg}" >&2; exit 2 ;;
  esac
done

run() {
  echo "+ $*"
  if [[ "${dry_run}" == 0 ]]; then
    "$@"
  fi
}

wait_for_other_xcodebuild() {
  if [[ "${dry_run}" == 1 ]]; then
    echo "+ while pgrep -x xcodebuild; do sleep 30; done   （他のビルドの終了を待つ）"
    return
  fi
  while pgrep -x xcodebuild >/dev/null 2>&1; do
    echo "他の xcodebuild が実行中です。終わるまで 30 秒ごとに確認します。"
    sleep 30
  done
}

if [[ "${skip_build}" == 0 ]]; then
  command -v xcodegen >/dev/null 2>&1 || { echo "xcodegen が見つかりません（brew install xcodegen）" >&2; exit 2; }
  run bash -c "cd '${project_root}' && bash scripts/build-uxcore.sh '${project_root}/build/uxcore'"
  run bash -c "cd '${project_root}/UX-Music-Mac' && xcodegen generate"
  wait_for_other_xcodebuild
  run bash -c "cd '${project_root}/UX-Music-Mac' && xcodebuild build -project UXMusicMac.xcodeproj -scheme UXMusicMac -configuration Debug -derivedDataPath '${derived_data_dir}'"
fi

if [[ "${dry_run}" == 0 && ! -d "${app_path}" ]]; then
  echo "アプリが見つかりません: ${app_path}（先にビルドしてください）" >&2
  exit 2
fi

run bash -c "cd '${project_root}' && go run ./tools/e2everify --gui --app '${app_path}' --out '${out_dir}'"

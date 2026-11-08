#!/usr/bin/env bash
set -euo pipefail

# 新 API の UX Music Native（UX-Music-Mac/）を、本番データフォルダの複製で起動する。
# 本番の ~/Library/Application Support/ux-music には書き込まない。
# /Applications の旧アプリは触らず、そのまま本番データを使える。
# 使い方:
#   scripts/trial-native-mac.sh
#   scripts/trial-native-mac.sh --skip-build
#   scripts/trial-native-mac.sh --stop-agent
#   scripts/trial-native-mac.sh --reset
#   scripts/trial-native-mac.sh --status
#   DRY_RUN=1 scripts/trial-native-mac.sh   （または --dry-run）

project_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
real_data_dir="${HOME}/Library/Application Support/ux-music"
trial_data_dir="${HOME}/Library/Application Support/ux-music-trial"
trial_copy_dir="${trial_data_dir}.copying"
derived_data_dir="${project_root}/UX-Music-Mac/build/trial-DerivedData"
app_binary="${derived_data_dir}/Build/Products/Debug/UX Music Native.app/Contents/MacOS/UX Music Native"
installed_native_binary="/Applications/UX Music Native.app/Contents/MacOS/UX Music Native"
installed_wails_binary="/Applications/UX-Music.app/Contents/MacOS/UX-Music"
agent_label="com.uxmusic.serve"
agent_plist="${HOME}/Library/LaunchAgents/${agent_label}.plist"
lan_port=8765
uid_number="$(id -u)"

skip_build=0
reset=0
stop_agent=0
status_only=0
dry_run="${DRY_RUN:-0}"
agent_to_stop=0
agent_stopped=0

usage() {
  cat <<'EOF'
使い方: scripts/trial-native-mac.sh [オプション]

本番データ（~/Library/Application Support/ux-music）の複製を
~/Library/Application Support/ux-music-trial に作り、新 API の
UX Music Native をその複製に向けて起動する。本番データには書き込まない。

オプション:
  --skip-build   ビルドせず、既存の試用ビルドを起動する
  --stop-agent   ポート 8765 を常駐サーバー（LaunchAgent com.uxmusic.serve）が
                 使っているとき、一時的に止めて起動する。終了時に再登録する
  --reset        試用データを作り直す。既存の試用データは
                 ux-music-trial.bak-<日時> に移動する（削除はしない）
  --status       試用データとビルドの状態を表示して終了する
  --dry-run      実行せず、実行内容だけ表示する
  -h, --help     このヘルプを表示する
EOF
}

fail() {
  echo "ERROR: $*" >&2
  exit 1
}

# dry-run のときは中断せず警告にとどめ、残りの手順を表示する。
refuse() {
  if [[ "${dry_run}" == 1 ]]; then
    echo "WARN（dry-run のため中断しません）: $*" >&2
  else
    fail "$*"
  fi
}

run() {
  printf '+ '
  printf '%q ' "$@"
  printf '\n'
  if [[ "${dry_run}" != 1 ]]; then
    "$@"
  fi
}

run_in() {
  local dir="$1"
  shift
  printf '+ (cd %q && ' "${dir}"
  printf '%q ' "$@"
  printf ')\n'
  if [[ "${dry_run}" != 1 ]]; then
    (cd "${dir}" && "$@")
  fi
}

while (($# > 0)); do
  case "$1" in
    --skip-build)
      skip_build=1
      ;;
    --stop-agent)
      stop_agent=1
      ;;
    --reset)
      reset=1
      ;;
    --status)
      status_only=1
      ;;
    --dry-run)
      dry_run=1
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "ERROR: 不明なオプションです: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
  shift
done

# GUI として起動している指定の実行ファイルのプロセスを列挙する。
# 常駐サーバー（--serve）は止めるかどうかを別に扱うので除く。
gui_processes_of() {
  ps -axo pid=,command= \
    | grep -F -- "$1" \
    | grep -v -e ' --serve' -e ' --sync-serve' -e 'grep -F' || true
}

check_gui_apps_not_running() {
  local lines
  lines="$(gui_processes_of "${installed_native_binary}")"
  if [[ -n "${lines}" ]]; then
    echo "${lines}" >&2
    refuse "/Applications の UX Music Native が起動中です。Cmd+Q で終了してから再実行してください。"
  fi

  lines="$(gui_processes_of "${installed_wails_binary}")"
  if [[ -n "${lines}" ]]; then
    echo "${lines}" >&2
    refuse "/Applications の UX-Music（Wails 版）が起動中です。メニューから終了してから再実行してください。"
  fi

  lines="$(gui_processes_of "${app_binary}")"
  if [[ -n "${lines}" ]]; then
    echo "${lines}" >&2
    refuse "試用版の UX Music Native が既に起動中です。終了してから再実行してください。"
  fi
  echo "起動中の旧アプリはありません。"
}

listener_pid() {
  lsof -nP -t -iTCP:"${lan_port}" -sTCP:LISTEN 2>/dev/null | head -n 1 || true
}

resident_agent_pid() {
  launchctl print "gui/${uid_number}/${agent_label}" 2>/dev/null \
    | awk '$1 == "pid" && $2 == "=" { print $3; exit }' || true
}

check_lan_port() {
  local pid cmd agent
  pid="$(listener_pid)"
  if [[ -z "${pid}" ]]; then
    echo "ポート ${lan_port} は空いています。"
    return
  fi

  cmd="$(ps -o command= -p "${pid}" 2>/dev/null || true)"
  agent="$(resident_agent_pid)"
  if [[ -n "${agent}" && "${agent}" == "${pid}" ]]; then
    if ((stop_agent == 0)); then
      refuse "ポート ${lan_port} は常駐サーバー（LaunchAgent ${agent_label}, pid ${pid}）が使用中です。一時停止して起動するには --stop-agent を付けてください。終了時に常駐サーバーは再登録されます。"
      return
    fi
    if [[ ! -f "${agent_plist}" ]]; then
      refuse "LaunchAgent の plist が見つからないため、終了時に復帰できません: ${agent_plist}"
      return
    fi
    echo "ポート ${lan_port} は常駐サーバー（pid ${pid}）が使用中です。起動前に一時停止します。"
    agent_to_stop=1
    return
  fi

  refuse "ポート ${lan_port} は pid ${pid} (${cmd}) が使用中です。このプロセスを終了してから再実行してください。"
}

prepare_trial_data() {
  if [[ ! -d "${real_data_dir}" ]]; then
    refuse "本番データフォルダが見つかりません: ${real_data_dir}"
    return
  fi

  if [[ -e "${trial_copy_dir}" ]]; then
    refuse "前回の複製が途中で止まった可能性があります。確認してから削除してください: ${trial_copy_dir}"
    return
  fi

  if [[ -e "${trial_data_dir}" ]]; then
    if ((reset == 0)); then
      echo "既存の試用データを使います: ${trial_data_dir}"
      return
    fi
    local backup
    backup="${trial_data_dir}.bak-$(date +%Y%m%d-%H%M%S)"
    echo "試用データを作り直します。既存のものは移動します: ${backup}"
    run mv "${trial_data_dir}" "${backup}"
  else
    echo "試用データを本番データから作ります: ${trial_data_dir}"
  fi

  # 本番側は読むだけ。途中で止まっても試用データとして使われないよう、
  # 一時名で複製してから本名へ移す。
  run ditto "${real_data_dir}" "${trial_copy_dir}"
  run rm -f "${trial_copy_dir}/.instance.lock"
  run mv "${trial_copy_dir}" "${trial_data_dir}"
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

build_app() {
  command -v xcodegen >/dev/null 2>&1 || refuse "xcodegen が見つかりません（brew install xcodegen）"
  run_in "${project_root}" bash scripts/build-uxcore.sh "${project_root}/build/uxcore"
  run_in "${project_root}/UX-Music-Mac" xcodegen generate
  wait_for_other_xcodebuild
  run_in "${project_root}/UX-Music-Mac" xcodebuild build \
    -project UXMusicMac.xcodeproj \
    -scheme UXMusicMac \
    -configuration Debug \
    -derivedDataPath "${derived_data_dir}"
}

restore_resident_agent() {
  if ((agent_stopped == 1)); then
    echo "常駐サーバー（${agent_label}）を再登録します。"
    launchctl bootstrap "gui/${uid_number}" "${agent_plist}" \
      || echo "WARN: 常駐サーバーの再登録に失敗しました。手動で launchctl bootstrap gui/${uid_number} ${agent_plist} を実行してください。" >&2
    agent_stopped=0
  fi
}

stop_resident_agent() {
  run launchctl bootout "gui/${uid_number}/${agent_label}"
  agent_stopped=1
  if [[ "${dry_run}" == 1 ]]; then
    return
  fi
  local i
  for i in $(seq 1 20); do
    if [[ -z "$(listener_pid)" ]]; then
      return
    fi
    sleep 0.5
  done
  fail "ポート ${lan_port} が解放されません。終了時に常駐サーバーを再登録します。"
}

launch_trial() {
  if [[ "${dry_run}" != 1 && ! -x "${app_binary}" ]]; then
    fail "試用ビルドが見つかりません（先にビルドしてください）: ${app_binary}"
  fi

  if ((agent_to_stop == 1)); then
    trap restore_resident_agent EXIT
    trap 'exit 130' INT TERM
    stop_resident_agent
  fi

  echo "試用データ: ${trial_data_dir}"
  echo "Go 側のログ: ${trial_data_dir}/logs"
  echo "終了は UX Music Native の Cmd+Q。この端末で待機します。"
  run env UXM_USER_DATA_PATH="${trial_data_dir}" "${app_binary}"
}

show_status() {
  if [[ -d "${real_data_dir}" ]]; then
    echo "本番データ: ${real_data_dir}（あり、読み取りのみ）"
  else
    echo "本番データ: ${real_data_dir}（なし）"
  fi

  if [[ -d "${trial_data_dir}" ]]; then
    local size
    size="$(du -sh "${trial_data_dir}" 2>/dev/null | awk '{ print $1 }')"
    echo "試用データ: ${trial_data_dir}（あり、サイズ ${size:-不明}）"
    if [[ -d "${trial_data_dir}/migration-backup" ]]; then
      echo "  migration-backup/: あり"
    else
      echo "  migration-backup/: なし"
    fi
    if [[ -f "${trial_data_dir}/repository.sqlite" ]]; then
      echo "  repository.sqlite: あり（移行は実行済みと見られる）"
    else
      echo "  repository.sqlite: なし（未移行）"
    fi
  else
    echo "試用データ: ${trial_data_dir}（なし。初回起動時に作られる）"
  fi

  if [[ -x "${app_binary}" ]]; then
    echo "試用ビルド: あり（${app_binary}）"
  else
    echo "試用ビルド: なし"
  fi
}

main() {
  if [[ "${status_only}" == 1 ]]; then
    show_status
    exit 0
  fi

  if [[ "$(uname -s)" != Darwin && "${dry_run}" != 1 ]]; then
    fail "このスクリプトは macOS (Darwin) 用です"
  fi

  check_gui_apps_not_running
  check_lan_port
  prepare_trial_data

  if ((skip_build == 0)); then
    build_app
  else
    printf '== build をスキップ ==\n'
  fi

  launch_trial
}

main

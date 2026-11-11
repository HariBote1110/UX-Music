#!/usr/bin/env bash
# Builds the Mac app as "UX Music Next" (com.uxlabs.uxMusicNext) and installs it to
# /Applications/UX Music Next.app beside "UX Music Native". The new app uses its own data directory
# (~/Library/Application Support/ux-music-next), seeded once from a copy of ux-music.
#
# Usage: scripts/install-native-next.sh [--no-copy]
#   --no-copy  do not seed the data directory (an empty one is created instead)
#
# The source data directory is only read. SQLite files are copied with `sqlite3 .backup` from a
# read-only connection, so the copy is consistent even while the old app runs.
# The script does not launch the app.
set -euo pipefail

usage() { sed -n '2,10p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; }

copy_data=1
for arg in "$@"; do
  case "${arg}" in
    --no-copy) copy_data=0 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "不明な引数: ${arg}" >&2; usage >&2; exit 2 ;;
  esac
done

project_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
project_file="${project_root}/UX-Music-Mac/UXMusicMac.xcodeproj"
derived_data_dir="${project_root}/.build-next"
built_app="${derived_data_dir}/Build/Products/Release/UX Music Next.app"

app_name="UX Music Next"
bundle_id="com.uxlabs.uxMusicNext"
dest_app="/Applications/UX Music Next.app"
dest_executable="${dest_app}/Contents/MacOS/UX Music Next"

support_dir="${HOME}/Library/Application Support"
source_data="${support_dir}/ux-music"
target_data="${support_dir}/ux-music-next"

# The xcodeproj is generated and not committed, so regenerate it from project.yml when possible.
if command -v xcodegen >/dev/null 2>&1; then
  (cd "${project_root}/UX-Music-Mac" && xcodegen generate --quiet)
fi

if [[ ! -f "${project_file}/project.pbxproj" ]]; then
  echo "Xcode プロジェクトが見つかりません: ${project_file}" >&2
  echo "先に UX-Music-Mac で xcodegen generate を実行してください。" >&2
  exit 1
fi

check_not_running() {
  if pgrep -f "${dest_executable}" >/dev/null 2>&1; then
    echo "${app_name} が起動中です。終了してから再実行してください。" >&2
    exit 1
  fi
}

wait_for_other_xcodebuild() {
  while pgrep -x xcodebuild >/dev/null 2>&1; do
    echo "他の xcodebuild が実行中です。終わるまで 10 秒ごとに確認します。"
    sleep 10
  done
}

# Copies the source data directory into $1 (must not exist yet). Excluded: the instance lock, the
# ipc directory and SQLite journals/WAL/SHM companions. Each *.sqlite file is backed up, not copied.
# Symlinks are recreated as symlinks (never dereferenced). An absolute link into $1 is rewritten to
# point into $3, the final data directory, so the new app never reaches into the old data.
# $3 is the directory that $2 is renamed to after the copy.
seed_data_from() {
  local src="$1" dst="$2" final_dst="$3" entry rel t
  while IFS= read -r -d '' entry; do
    rel="${entry#"${src}"/}"
    if [[ -L "${entry}" ]]; then
      t="$(readlink "${entry}")"
      mkdir -p "$(dirname "${dst}/${rel}")"
      if [[ "${t}" == /* && ( "${t}" == "${src}" || "${t}" == "${src}/"* ) ]]; then
        ln -s "${final_dst}${t#"${src}"}" "${dst}/${rel}"
      else
        ln -s "${t}" "${dst}/${rel}"
      fi
    elif [[ -d "${entry}" ]]; then
      mkdir -p "${dst}/${rel}"
    elif [[ "${entry}" == *.sqlite ]]; then
      if [[ "${entry}" == *"'"* || "${dst}/${rel}" == *"'"* ]]; then
        echo "パスに単一引用符が含まれるため中止します: ${entry}" >&2
        return 1
      fi
      mkdir -p "$(dirname "${dst}/${rel}")"
      sqlite3 -bail -readonly "${entry}" ".backup '${dst}/${rel}'"
    else
      ditto "${entry}" "${dst}/${rel}"
    fi
  done < <(find "${src}" -mindepth 1 \
    \( -name .instance.lock -o \( -name ipc -type d \) -o -name '*.sqlite-wal' -o -name '*.sqlite-shm' -o -name '*.sqlite-journal' \) -prune \
    -o -print0)
}

seed_data_directory() {
  if [[ -e "${target_data}" ]]; then
    echo "データフォルダは既にあります。コピーは行いません: ${target_data}"
    return
  fi
  if [[ "${copy_data}" == 0 ]]; then
    mkdir -p "${target_data}"
    echo "--no-copy のため空のデータフォルダを作成しました: ${target_data}"
    return
  fi
  if [[ ! -d "${source_data}" ]]; then
    mkdir -p "${target_data}"
    echo "コピー元がないため空のデータフォルダを作成しました: ${target_data}"
    return
  fi

  local staging
  staging="$(mktemp -d "${support_dir}/.ux-music-next.copy.XXXXXX")"
  trap 'rm -rf "${staging}"' EXIT
  echo "データを一度だけコピーします: ${source_data} -> ${target_data}"
  seed_data_from "${source_data}" "${staging}" "${target_data}"
  mv "${staging}" "${target_data}"
  trap - EXIT
  echo "データのコピーが完了しました。"
}

install_app() {
  if [[ "${dest_app}" != "/Applications/UX Music Next.app" ]]; then
    echo "インストール先が想定外のため中止します: ${dest_app}" >&2
    exit 1
  fi
  check_not_running
  if [[ -e "${dest_app}" ]]; then
    rm -rf "${dest_app}"
  fi
  ditto "${built_app}" "${dest_app}"

  # Remove the build copy so Launch Services cannot pick it (same bundle id as the installed app).
  if [[ "${built_app}" == */.build-next/Build/Products/Release/"${app_name}.app" ]]; then
    rm -rf "${built_app}"
  else
    echo "ビルド成果物の場所が想定外のため削除しません: ${built_app}" >&2
  fi
  local lsregister=/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister
  if [[ -x "${lsregister}" ]]; then
    "${lsregister}" -f "${dest_app}"
  fi
}

check_not_running
wait_for_other_xcodebuild

xcodebuild -project "${project_file}" -scheme UXMusicMac -configuration Release \
  -derivedDataPath "${derived_data_dir}" \
  PRODUCT_NAME="${app_name}" PRODUCT_BUNDLE_IDENTIFIER="${bundle_id}" UXM_DATA_DIRECTORY_NAME=ux-music-next \
  build

if [[ ! -d "${built_app}" ]]; then
  echo "ビルド成果物が見つかりません: ${built_app}" >&2
  exit 1
fi

seed_data_directory
install_app

echo "インストールしました。"
echo "  バンドル ID : $(/usr/libexec/PlistBuddy -c 'Print :CFBundleIdentifier' "${dest_app}/Contents/Info.plist")"
echo "  データ      : ${target_data}"
echo "起動するには次を実行してください: open \"${dest_app}\""

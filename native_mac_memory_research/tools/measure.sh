#!/bin/zsh
# Usage: measure.sh <label> [--no-build] [extra app args...]
# Builds Release, launches with a copy of the real data, prints phys footprint at 30s and 60s.
set -u
LABEL=$1; shift
REPO=/Users/yuki/GitHub/UX-Music-native-bridge/UX-Music-Mac
HERE=${0:A:h}
DATA=$HERE/data
if [[ ${1:-} == --no-build ]]; then shift; else
  while pgrep -x xcodebuild >/dev/null; do sleep 5; done
  xcodebuild -project $REPO/UXMusicMac.xcodeproj -scheme UXMusicMac -configuration Release -derivedDataPath $REPO/build-release build 2>&1 | grep -E "error:|BUILD (SUCC|FAIL)" | tail -5
fi
APP="$REPO/build-release/Build/Products/Release/UX Music Native.app"
rm -rf $DATA; mkdir -p $DATA
SRC="/Users/yuki/Library/Application Support/UX-Music"
rsync -a --exclude lyrics-sync-models --exclude RemoteCache --exclude 'rip_*' --exclude WearCache --exclude '.instance.lock' --exclude 'yt-dlp' "$SRC/" $DATA/
open -g -n "$APP" --env UXM_USER_DATA_PATH=$DATA --args "$@"
sleep 2
PID=$(pgrep -f "build-release/Build/Products/Release/UX Music Native.app/Contents/MacOS" | head -1)
sleep 28; F30=$(footprint $PID | awk '/Footprint:/{print $(NF-5),$(NF-4)}')
sleep 30; footprint $PID > $HERE/$LABEL.footprint.txt; F60=$(awk '/Footprint:/{print $(NF-5),$(NF-4)}' $HERE/$LABEL.footprint.txt)
vmmap --summary $PID > $HERE/$LABEL.vmmap.txt 2>/dev/null
echo "$LABEL pid=$PID t30=$F30 t60=$F60" | tee -a $HERE/results.txt
osascript -e "tell application \"$APP\" to quit" >/dev/null 2>&1; sleep 4; kill $PID 2>/dev/null

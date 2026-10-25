#!/bin/zsh
# Usage: measure-debug.sh <label> <app path> <screen>   — Debug build, scripted scroll tour, footprint at end.
set -u
LABEL=$1; APP=$2; SCREEN=$3
HERE=${0:A:h}; DATA=$HERE/data
rm -rf $DATA; mkdir -p $DATA
SRC="/Users/yuki/Library/Application Support/UX-Music"
rsync -a --exclude lyrics-sync-models --exclude RemoteCache --exclude 'rip_*' --exclude WearCache --exclude '.instance.lock' --exclude 'yt-dlp' "$SRC/" $DATA/
BIN="$APP/Contents/MacOS/UX Music Native"
open -g -n "$APP" --env UXM_USER_DATA_PATH=$DATA --stderr $HERE/$LABEL.stderr.txt --args --debug-window-size 1400x900 --debug-screen $SCREEN --debug-input-script $HERE/tour.txt
sleep 3
PID=$(pgrep -f "$BIN" | tail -1)
for i in $(seq 1 90); do grep -q "toured" $HERE/$LABEL.stderr.txt 2>/dev/null && break; sleep 1; done
sleep 5
footprint $PID > $HERE/$LABEL.footprint.txt
F=$(awk '/Footprint:/{print $(NF-5),$(NF-4)}' $HERE/$LABEL.footprint.txt)
echo "$LABEL screen=$SCREEN pid=$PID after-tour=$F" | tee -a $HERE/results.txt
[[ -n "${KEEP:-}" ]] && echo $PID > keep.pid || { osascript -e "tell application \"$APP\" to quit" >/dev/null 2>&1; sleep 4; kill $PID 2>/dev/null; }

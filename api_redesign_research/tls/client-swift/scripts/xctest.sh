#!/bin/sh
# Usage: xctest.sh <label> <destination> [extra xcodebuild args]. Runs the whole test target once.
cd "$(dirname "$0")/.."
label="$1"; dest="$2"; shift 2
n=0; while pgrep -x xcodebuild >/dev/null && [ $n -lt 40 ]; do sleep 30; n=$((n+1)); done
xcodebuild test -scheme UXMPinnedTransport -destination "$dest" -derivedDataPath DerivedData \
  -collect-test-diagnostics never "$@" > "evidence/xcodebuild-$label.log" 2>&1
echo "exit=$?"
grep -E "error:|✘|✔ Test run|TEST (SUCC|FAIL)" "evidence/xcodebuild-$label.log" | cut -c1-400 | head -30

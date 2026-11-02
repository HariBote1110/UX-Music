#!/bin/sh
# Compile matrix: usage ./matrix.sh <label> <destination> [scheme...]
cd "$(dirname "$0")"
label="$1"; dest="$2"; shift 2
schemes="${*:-UXMAPITypes UXMAPIClient}"
mkdir -p evidence/matrix
for scheme in $schemes; do
  n=0; while pgrep -x xcodebuild >/dev/null && [ $n -lt 40 ]; do sleep 30; n=$((n+1)); done
  log="evidence/matrix/$scheme-$label.log"
  xcodebuild build -scheme "$scheme" -destination "$dest" -derivedDataPath DerivedData \
    -skipPackagePluginValidation -skipMacroValidation -quiet > "$log" 2>&1
  rc=$?
  echo "$scheme | $label | exit=$rc | $(grep -m1 'error:' "$log")"
done

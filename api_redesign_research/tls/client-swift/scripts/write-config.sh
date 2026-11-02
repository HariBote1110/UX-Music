#!/bin/sh
# Usage: write-config.sh <server-stdout-log> <base-url> <media-file>
# Writes the gitignored .test-config.json read by the tests (simulators share the host file system).
set -e
log="$1"; base="$2"; media="$3"
pin=$(sed -n 's/^SPKI SHA-256 base64url: //p' "$log" | head -1)
token=$(sed -n 's/^Bearer token: //p' "$log" | head -1)
dir=$(cd "$(dirname "$0")/.." && pwd)
printf '{"base":"%s","token":"%s","pin":"%s","mediaPath":"%s"}\n' "$base" "$token" "$pin" "$media" > "$dir/.test-config.json"
echo "wrote $dir/.test-config.json (pin=$pin)"

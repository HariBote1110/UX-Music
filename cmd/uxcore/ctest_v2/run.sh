#!/bin/sh
set -eu
cd "$(dirname "$0")/../../.."
export GOCACHE="$PWD/.gocache" GOPROXY=off GOFLAGS=-mod=mod CGO_ENABLED=1
# Never touch the real user data directory: the fixture takes the instance lock and opens a runtime.
UXM_USER_DATA_PATH="$(mktemp -d)"; export UXM_USER_DATA_PATH
trap 'rm -rf "$UXM_USER_DATA_PATH"' EXIT
out=cmd/uxcore/ctest_v2/.build
mkdir -p "$out"
go build -buildmode=c-archive -o "$out/libuxcore.a" ./cmd/uxcore
python3 cmd/uxcore/ctest_v2/verify.py
cc -std=c11 -Wall -Wextra -Werror -Icmd/uxcore -I"$out" -fsyntax-only cmd/uxcore/ctest_v2/headers.c cmd/uxcore/ctest_v2/legacy_headers.c
go build -tags uxm_ctest -buildmode=c-archive -o "$out/libuxcore-fixture.a" ./cmd/uxcore
case "$(uname -s)" in
 Darwin) cc -std=c11 -Wall -Wextra -Werror -pthread -Icmd/uxcore cmd/uxcore/ctest_v2/main.c "$out/libuxcore-fixture.a" -framework Cocoa -framework WebKit -framework CoreAudio -framework AudioToolbox -framework MediaPlayer -framework IOKit -framework Security -lresolv -o "$out/ctest" ;;
 *) cc -std=c11 -Wall -Wextra -Werror -pthread -Icmd/uxcore cmd/uxcore/ctest_v2/main.c "$out/libuxcore-fixture.a" -ldl -lm -o "$out/ctest" ;;
esac
"$out/ctest"
"$out/ctest" --mode-off

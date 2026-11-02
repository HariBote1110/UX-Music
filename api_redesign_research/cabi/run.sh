#!/bin/sh
set -eu
cd "$(dirname "$0")"
export GOCACHE="$PWD/.gocache" GOPROXY=off GOFLAGS=-mod=mod CGO_ENABLED=1
mkdir -p build
go build -buildmode=c-archive -o build/libuxm.a .
clang -I. -std=c11 -Wall -Wextra -Werror -fsyntax-only ctest/headers.c
clang -I. -std=c11 -Wall -Wextra -Werror -pthread ctest/main.c build/libuxm.a -framework CoreFoundation -framework Security -lresolv -o build/ctest
build/ctest --layout > build/layout.json
# The Go test checks the same golden through the cgo type.
cmp layout.golden.json build/layout.json
build/ctest
cat build/layout.json

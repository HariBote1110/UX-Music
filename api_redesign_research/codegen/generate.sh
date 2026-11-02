#!/bin/sh
set -eu
cd "$(dirname "$0")"
python3 probe31.py
(
 cd go
 export GOCACHE="$PWD/.gocache" GOPROXY=off GOFLAGS=-mod=mod
 go tool oapi-codegen --config cfg.yaml ../openapi.yaml
 go tool oapi-codegen --config cfg-pointers.yaml ../openapi.yaml
 go tool oapi-codegen --config cfg-31.yaml ../openapi-3.1.yaml
)
(
 cd ts
 npx --no-install openapi-typescript ../openapi.yaml --output gen/schema.d.ts
)

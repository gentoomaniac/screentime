#!/bin/sh
# Generates the Go code for proto/ into pkg/api/ with the system protoc. The
# plugins are the versions pinned in go.mod, built into the user cache directory.
set -eu

cd "$(dirname "$0")/.."
plugins="${XDG_CACHE_HOME:-$HOME/.cache}/screentime-work/protoc-plugins"
mkdir -p "$plugins"

go build -o "$plugins" \
	google.golang.org/protobuf/cmd/protoc-gen-go \
	connectrpc.com/connect/cmd/protoc-gen-connect-go

PATH="$plugins:$PATH" protoc \
	--proto_path=proto \
	--go_out=pkg/api --go_opt=module=github.com/gentoomaniac/screentime/pkg/api \
	--connect-go_out=pkg/api --connect-go_opt=module=github.com/gentoomaniac/screentime/pkg/api \
	proto/screentime/v1/*.proto

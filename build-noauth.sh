#!/bin/sh
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
cd "$ROOT"

GO_VERSION=$(go version)
echo "Building with $GO_VERSION"
go test ./...

mkdir -p release-user release-server
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags '-s -w -H windowsgui' -o release-user/Zhijuan.exe .
GOOS=windows GOARCH=386 CGO_ENABLED=0 go build -trimpath -ldflags '-s -w -H windowsgui' -o release-user/Zhijuan_x86.exe .
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o release-server/zhijuan-server .
cp README.md V093_changes.txt release-user/
cp deployment/service.env.example deployment/nginx-http.conf deployment/nginx-location.conf deployment/zhijuan.service release-server/
printf '\nBuild complete. Windows binaries: release-user/ ; Linux server: release-server/\n'
printf 'No signing keys or provider API keys are generated or embedded.\n'

#!/bin/sh
# Builds ntnh-launcher and uninstall for Linux into this folder. Needs Go 1.27 or newer: https://go.dev/dl/
cd "$(dirname "$0")/launcher" || exit 1
GOFLAGS=-mod=mod CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags release -trimpath -ldflags "-s -w" -o ../ntnh-launcher . &&
GOFLAGS=-mod=mod CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o ../uninstall ./uninstall && echo "Done: ntnh-launcher and uninstall"

#!/bin/sh
# Builds what send.py needs: test/os/send.sh FILE
set -eu
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go test -c -o "$1" ./internal/backup

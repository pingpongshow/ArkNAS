#!/bin/sh
# Builds the standard arrays and runs every test inside a Linux container.
# Usage, from the project folder: test/run.sh
set -eu
docker build -q -t arrayinspect-test test >/dev/null
# This computer's own Go builds them, because Debian's is older than the project needs.
B=out/tests; rm -rf $B; mkdir -p $B
A=$(docker run --rm arrayinspect-test dpkg --print-architecture); export GOOS=linux GOARCH=$A CGO_ENABLED=0
go build -o $B/mkarray ./cmd/mkarray
go list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.Dir}}{{end}}' ./... | while read -r d; do
  [ -n "$d" ] || continue; r=${d#"$PWD"/}; n=$(echo "$r" | tr / -); go test -c -o "$B/$n.test" "./$r"; echo "$n $r"
done > $B/list
docker run --rm --privileged -v "$PWD":/src:ro -v arrayinspect-work:/work \
  -e TMPDIR=/work -e ARRAYS=/work/arrays arrayinspect-test bash -euo pipefail -c '
  rm -rf /work/arrays; mkdir -p /work/arrays; B=/src/out/tests
  cd /src; $B/mkarray /work/arrays
  # A loop device stands in for a real drive in the write-lock test.
  truncate -s 64M /work/lock.img
  L=$(losetup -f --show /work/lock.img)
  blockdev --setrw $L # a lock outlives the loop device, so clear any earlier one
  trap "blockdev --setrw $L; losetup -d $L" EXIT
  export GUARD_LOOP=$L; bad=0
  while read -r n r; do
    cd /src/$r; if $B/$n.test -test.count=1 -test.timeout 30m > /work/log 2>&1 < /dev/null; then echo "ok    $r"; else bad=$((bad+1)); echo "FAIL  $r"; tail -40 /work/log; fi
  done < $B/list
  [ $bad = 0 ] || { echo "$bad failed"; exit 1; }'

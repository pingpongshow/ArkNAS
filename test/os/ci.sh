#!/bin/sh
# One group of tests on GitHub's computers, or on one like them. Usage, from the project folder:
#   test/os/ci.sh BUILT SCRIPT PART...
# BUILT is what "UNSIGNED=1 os/image/build.sh" made. It gets a signature that only this copy
# trusts. WORK can be a Docker volume, which a Mac needs. SCRIPT and PART are as in test/os/run.sh. The last release is only fetched if needed.
set -eu
B=$1; S=$2; shift 2; O=out/ci; rm -rf $O; mkdir -p $O/out $O/work $O/arrays $O/old
B=$(cd "$B" && pwd); docker build -q -t arknas-test test/os >/dev/null; A=$(docker version -f '{{.Server.Arch}}')
CGO_ENABLED=0 GOOS=linux GOARCH=$A go build -o $O/arknas-release ./cmd/arknas-release
docker run --rm --user "$(id -u):$(id -g)" -v "$PWD/$O":/o -v "$PWD/os/trust.json":/trust.json:ro -v "$B":/built:ro arknas-test /o/arknas-release -trust /trust.json -test finish /built /o/out/arknas
cp "$B/build.json" $O/out/arknas/; [ -n "${KEEP:-}" ] || rm -f "$B/stick.img"
if [ "$S" = release ]; then
  if [ -n "${LAST:-}" ]; then cp "$LAST" $O/old/arknas-stick.img
  else gh release download -R "${GITHUB_REPOSITORY:-pingpongshow/ArkNAS}" -p 'arknas-stick-*.zip' -D $O/old; unzip -q $O/old/*.zip -d $O/old; rm $O/old/*.zip; fi
else
  for p in internal/driver/script internal/array internal/pool; do CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go test -c -o $O/out/${p##*/}.test ./$p; done
  docker build -q -t arrayinspect-test test >/dev/null; CGO_ENABLED=0 GOOS=linux GOARCH=$A go build -o $O/mkarray ./cmd/mkarray
  docker run --rm --privileged -v "$PWD/$O":/o -e TMPDIR=/tmp arrayinspect-test /o/mkarray /o/arrays >/dev/null
fi
test/os/extras.sh "$1"
K=; [ ! -e /dev/kvm ] || K="--device /dev/kvm"
# GitHub's computers differ a lot, which explains many a test that took too long.
[ ! -r /proc/cpuinfo ] || echo "Computer: $(sed -n 's/^model name[^:]*: //p' /proc/cpuinfo | head -1), $(grep -c '^processor' /proc/cpuinfo) cores"
docker run --rm $K -v "$PWD/$O/out":/out:ro -v "$PWD/$O/old":/old:ro -v "$PWD/$O/arrays":/arrays:ro -v "${WORK:-$PWD/$O/work}":/work -v "$PWD/test/os":/t:ro -v "$PWD/internal":/src/internal:ro arknas-test python3 -B "/t/$S.py" "$@"

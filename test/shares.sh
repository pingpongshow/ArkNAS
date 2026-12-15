#!/bin/sh
# Compares our mergerfs with the reference in internal/placement, on real filesystems.
# Usage, from the project folder: test/shares.sh [OPERATIONS [SEED]]. 0 skips the comparison
set -eu
A=$(go env GOARCH); [ -f out/os/mergerfs-$A.tar ] && [ -z "$(find os/mergerfs os/versions.env -newer out/os/mergerfs-$A.tar -type f)" ] || os/mergerfs/build.sh "$A"
for p in placement share mover; do CGO_ENABLED=0 GOOS=linux go test -c -o out/os/$p.test ./internal/$p; done
docker run --rm --privileged --tmpfs /tmp:exec,size=2g -v "$PWD/out/os":/out:ro -e OPERATIONS="${1:-100000}" -e SEED="${2:-1}" -e SPAN="${SPAN:-}" -e RUN="${RUN:-}" -e IDLE="${IDLE:-}" -e KILLS="${KILLS:-}" -e MERGERFS=/tmp/usr/bin/mergerfs \
  "arknas-mergerfs:$A" sh -c "tar -C /tmp -xf /out/mergerfs-$A.tar && { [ \$OPERATIONS = 0 ] || /out/placement.test -test.run Mergerfs -test.v -test.timeout 2h; } && cp /out/share.test /out/mover.test /tmp && { [ -n \"\${KILLS:-}\" ] || /tmp/share.test -test.v; } && /tmp/mover.test -test.v -test.timeout 3h -test.run \"\${RUN:-.}\""

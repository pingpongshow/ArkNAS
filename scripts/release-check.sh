#!/bin/sh
# The last step before any release. Every file that will be published must be in
# the folder you name, and all of it is checked, including inside the stick image.
# Usage: scripts/release-check.sh FOLDER
set -eu
[ -d "${1:-}" ] || { echo "Usage: scripts/release-check.sh FOLDER"; exit 2; }
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o "$T/privacycheck" ./cmd/privacycheck
# Unpack images, so compressed contents are searched too.
docker build --platform linux/amd64 -q -t arknas-image os/image >/dev/null
docker run --rm --platform linux/amd64 -v "$(cd "$1" && pwd)":/t/files:ro -v "$T":/tool:ro -v "$PWD":/src:ro -v arknas-image:/built:ro arknas-image bash -euo pipefail -c '
export MTOOLS_SKIP_CHECK=1; n=0
for i in $(find /t/files -name "*.img"); do
  n=$((n+1)); D=/t/img$n; mkdir -p $D/early
  mcopy -s -n -i $i@@1M "::/*" $D/
  if mcopy -n -i $i@@257M ::/system.squashfs /tmp/s 2>/dev/null; then   # the ArkNAS system
    for f in manifest.json manifest.sig boot.cfg initrd vmlinuz; do mcopy -n -i $i@@257M ::/$f /tmp/; done
    (cd /tmp; mv s system.squashfs; sha256sum manifest.json manifest.sig boot.cfg initrd vmlinuz system.squashfs | sort -k2 > /t/parts$n; mv system.squashfs s)
    unsquashfs -q -n -no-xattrs -no-exit-code -d $D/upstream /tmp/s >/dev/null; rm /tmp/s
    # Our own files get the full check. The rest is unmodified Debian, Linux, NonRAID and ZFS.
    mkdir -p $D/ours; for f in usr/bin/arknas-system usr/lib/arknas usr/share/arknas usr/lib/os-release etc; do mkdir -p $D/ours/$(dirname $f); mv $D/upstream/$f $D/ours/$f; done
    rm -rf $D/ours/usr/share/arknas/licences; mkdir $D/upstream/etc
    (cd $D/ours/etc && find . -type f | while read -r f; do if grep -qi arknas "$f" "/dev/null" || [[ $f == *arknas* ]]; then :; else mkdir -p "$D/upstream/etc/$(dirname "$f")"; mv "$f" "$D/upstream/etc/$f"; fi; done)
    o=$(LC_ALL=C grep -abom1 -P "\x28\xb5\x2f\xfd" /tmp/initrd | head -1 | cut -d: -f1)
    tail -c +$((o+1)) /tmp/initrd | zstd -qdc | (cd $D/early && cpio -idm --quiet --no-absolute-filenames)
    mv /tmp/manifest.* /tmp/boot.cfg $D/ours/; rm -f /tmp/initrd /tmp/vmlinuz
    # Secrets must never be inside an image
    if find $D/ours $D/upstream/etc -name "ssh_host_*" -o -name "*.pem" -path "*arknas*" -o -name "release.json" -o -name "root.json" | grep .; then echo "a key is inside the image"; exit 1; fi
    if grep -E "^[^:]+:[^!*:]" $D/upstream/etc/shadow $D/ours/etc/shadow 2>/dev/null; then echo "a password is inside the image"; exit 1; fi
  else
    (cd $D/early && xz -dc ../initrd | cpio -idm --quiet --no-absolute-filenames)
  fi
  # Files identical to the ones in Debian signed packages cannot hold anything private.
  if [ -d $D/upstream/var/lib/dpkg/info ]; then (cd $D/upstream; cat var/lib/dpkg/info/*.md5sums > /tmp/sums
    # Some packages are only unpacked, so the list comes from the packages that apt checked.
    for f in $(find /built/more-* -path "*/files/*.deb"); do dpkg-deb -I $f md5sums >> /tmp/sums; done; (md5sum -c /tmp/sums 2>/dev/null || true) | sed -n "s/: OK$//p" | xargs -d "\n" rm -f
    P=$(ls etc/passwd ../ours/etc/passwd 2>/dev/null || true); [ -n "$P" ] || { echo "the list of accounts is missing"; exit 1; }
    if awk -F: "\$3 >= 1000 && \$3 < 60000" $P | grep .; then echo "a person has an account inside the image"; exit 1; fi
    # Checked above, or generated only from files checked above
    rm -rf ../ours/etc/passwd ../ours/etc/shadow var/lib/dpkg etc/passwd etc/shadow etc/pam.d/passwd usr/lib/udev/hwdb.bin); fi
  # The image was searched piece by piece above. Its unused places must be empty.
  if [ -f $D/config/settings-a.tar ]; then
    for f in $D/config/*; do cmp -s -n $(stat -c %s $f) $f /dev/zero || { echo "$f is not empty"; exit 1; }; done
    [ -z "$(mdir -b -i $i@@1857M :: 2>/dev/null)" ] || { echo "the second copy is not empty"; exit 1; }; echo "${i##*/}" >> /t/done
  fi
  find $D -path "*/modules/*" \( -name "*.ko*" -o -name "modules.*" \) -delete   # drivers
  find $D -type l -delete; find $D ! -type f ! -type d -delete
done
# An update is a plain tar of files that must match, byte for byte, the ones searched
# above. With matching names and size there is no room for anything else.
for u in $(find /t/files -name "*.update"); do
  rm -rf /tmp/u; mkdir /tmp/u; tar -C /tmp/u --no-same-owner -xf $u; size=1024
  for f in /tmp/u/*; do size=$((size + 512 + ($(stat -c %s $f) + 511) / 512 * 512)); done
  (cd /tmp/u; find . -type f -printf "%P\n" | xargs sha256sum | sort -k2) > /tmp/parts; ok=
  for p in /t/parts*; do [ -f $p ] && cmp -s $p /tmp/parts && ok=1; done
  if [ -z "$ok" ] || [ $size != $(stat -c %s $u) ] || tar --numeric-owner -tvf $u | grep -v " 0/0 " | grep .; then echo "${u##*/} does not match a checked stick image"; exit 1; fi
  echo "${u##*/}" >> /t/done; echo "${u##*/}: same files as the checked stick image"
done
mkdir /t/all; for f in $(cd /t/files && find . -type f); do grep -qxF "${f##*/}" /t/done 2>/dev/null || cp --parents /t/files/$f /t/all/; done; mv /t/img* /t/all/
cd /src; /tool/privacycheck -require-list -upstream "/img[0-9]+/(licences|upstream)/" /t/all'
echo "Now a person must look through the list of published files:"; (cd "$1" && find . -type f | sort)

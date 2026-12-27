#!/bin/sh
# Makes the files that some parts of storage.py need besides the image, in test/os/debs. They're
# the same for every version of ArkNAS. Usage, from the project folder: test/os/extras.sh PART
set -eu
D=test/os/debs; mkdir -p $D
case $1 in
  guests) # programs that make a Windows drive, and a Mac's drive, for which Linux has none
    cp test/os/mac.xz $D/
    [ -f "$(ls $D/ntfs-3g_*.deb 2>/dev/null | head -1)" ] || docker run --rm --platform linux/amd64 --user 0 -v "$PWD/$D":/d debian:13 sh -c 'apt-get -qq update && cd /d && apt-get -qq -o APT::Sandbox::User=root download exfatprogs ntfs-3g libntfs-3g89t64 && for f in *%3a*; do mv "$f" "$(echo "$f" | sed s/_[0-9]*%3a/_/)"; done; chmod 644 *.deb' ;;
  wall) CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o $D/mcast ./test/os/mcast ;;
  realm) # a Windows domain: a small Debian with Samba's domain controller
    [ -f $D/dc.tar.xz ] || { docker rm -f arknas-dc >/dev/null 2>&1 || true
      docker run --platform linux/amd64 --name arknas-dc debian:13 sh -c 'apt-get -qq update && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends samba-ad-dc samba-ad-provision winbind samba-dsdb-modules samba-vfs-modules python3-samba >/dev/null && rm -rf /var/lib/apt/lists/* /var/cache/apt/*.bin /usr/share/doc /usr/share/man /usr/share/locale /etc/samba/smb.conf'
      docker export arknas-dc | xz -T0 -3 > $D/dc.tar.xz; docker rm arknas-dc >/dev/null; } ;;
esac

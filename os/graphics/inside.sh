#!/bin/bash
# Runs inside the image's builder: takes the programs, their drivers and only the libraries
# that these need from Debian's packages.
set -euo pipefail; trap 'echo "FAILED at line $LINENO"' ERR
export LC_ALL=C TZ=UTC SOURCE_DATE_EPOCH
M=http://snapshot.debian.org/archive; R=/out/root; X=/tmp/x; D=/tmp/debs; A=usr/lib/x86_64-linux-gnu
mkdir -p $R/usr/bin $R/$A/dri $R/bin $R/licences $X $D/partial /tmp/lists/partial; : > /tmp/status
case $NAME in
  intel) TITLE="Intel's graphics tools"; PK="vainfo intel-media-va-driver i965-va-driver intel-gpu-tools"; PROGRAMS="vainfo intel_gpu_top"; DRIVERS="iHD i965";;
  amd) TITLE="AMD's graphics tools"; PK="vainfo mesa-va-drivers radeontop"; PROGRAMS="vainfo radeontop"; DRIVERS="radeonsi r600";;
esac
cat > /tmp/sources.list <<S
deb $M/debian/$DEBIAN_SNAPSHOT trixie main
deb $M/debian/$DEBIAN_SNAPSHOT trixie-updates main
deb $M/debian-security/$DEBIAN_SNAPSHOT trixie-security main
S
# Nothing counts as installed, so that every library is loaded, whatever this builder has.
APT="apt-get -qq -o Dir::Etc::sourcelist=/tmp/sources.list -o Dir::Etc::sourceparts=/dev/null -o Dir::State::lists=/tmp/lists -o Dir::State::status=/tmp/status -o Dir::Cache::archives=$D -o Acquire::Check-Valid-Until=false -o Acquire::Retries=8 -o APT::Install-Recommends=false -o APT::Architecture=amd64 -o APT::Architectures=amd64 -o APT::Sandbox::User=root"
$APT update; $APT -y --download-only install $PK >/dev/null
for f in $D/*.deb; do dpkg-deb -x "$f" $X; done
where() { for d in $A lib/x86_64-linux-gnu usr/lib/x86_64-linux-gnu/intel-gpu-tools; do [ ! -e "$X/$d/$1" ] || { readlink -f "$X/$d/$1"; return; }; done; }
need() { # takes the libraries that one file needs, also by way of others
  local n f l; l=$(LD_LIBRARY_PATH=$X/$A ldd "$1") || { echo "can't read $1"; exit 1; }
  for n in $(echo "$l" | awk '$2 == "=>" {print $1}'); do
    case $n in libc.so*|libm.so*|libdl.so*|librt.so*|libpthread.so*|libresolv.so*|ld-linux*) continue;; esac # the system's own
    [ ! -e "$R/$A/$n" ] || continue
    f=$(where "$n"); [ -n "$f" ] || { echo "$n of $1 is missing"; exit 1; }
    install -m644 "$f" "$R/$A/$n"
  done
}
for p in $PROGRAMS; do
  mkdir -p $X/usr/sbin; f=$(find $X/usr/bin $X/usr/sbin -name $p | head -1); [ -n "$f" ] || { echo "no program $p"; find $X -name "*$p*" | head; exit 1; }; install -m755 "$f" $R/usr/bin/$p; need "$f"
  # For the terminal: with the libraries next to it.
  printf '#!/bin/sh\nT=$(dirname "$(dirname "$(readlink -f "$0")")")\nexport LD_LIBRARY_PATH="$T/%s" LIBVA_DRIVERS_PATH="$T/%s/dri"\nexec "$T/usr/bin/%s" "$@"\n' $A $A $p > $R/bin/$p; chmod 755 $R/bin/$p
done
for d in $DRIVERS; do
  f=$X/$A/dri/${d}_drv_video.so; [ -e $f ] || { echo "no driver $d"; exit 1; }
  install -m644 "$(readlink -f $f)" $R/$A/dri/${d}_drv_video.so; need "$(readlink -f $f)"
done
[ ! -d $X/usr/share/libdrm ] || { mkdir -p $R/usr/share; cp -a $X/usr/share/libdrm $R/usr/share/; }
# Whose files these are, with their licences, and where their source is.
for f in $(cd $R && find usr -type f); do
  h=$(sha256sum < $R/$f)
  for p in $D/*.deb; do n=$(dpkg-deb -f "$p" Package); [ -e /tmp/has-$n ] || { mkdir -p /tmp/p/$n; dpkg-deb -x "$p" /tmp/p/$n; (cd /tmp/p/$n; find . -type f -exec sha256sum {} + | cut -d' ' -f1 | sort -u) > /tmp/has-$n; }
    if grep -qx "${h%% *}" /tmp/has-$n; then echo "$n $(dpkg-deb -f "$p" Version) (source: $(dpkg-deb -f "$p" Source | grep . || echo $n))"; cp -n /tmp/p/$n/usr/share/doc/$n/copyright $R/licences/$n.txt 2>/dev/null || :; fi
  done
done | sort -u > /tmp/sources
{ echo "From $M/debian/$DEBIAN_SNAPSHOT:"; cat /tmp/sources; } > $R/licences/sources.txt
V=${DEBIAN_SNAPSHOT%%T*}; V=${V:0:4}.${V:4:2}.${V:6:2}; echo "$V" > /out/version
printf '{"name":"%s","title":"%s","version":"%s","kernel":"any","stable":true,"licence":"All of it is open source and comes from Debian. The licences are in the package."}' $NAME "$TITLE" "$V" > /out/package.json
for p in $PROGRAMS; do LD_LIBRARY_PATH=$R/$A ldd $R/usr/bin/$p | awk '$2 == "=>" {print $1, $3}' | grep -v " $R/\| /lib/" && { echo "$p takes something from the builder"; exit 1; } || :; done
$R/bin/vainfo --version 2>&1 | tail -1
mksquashfs $R /out/content.squashfs -comp zstd -Xcompression-level 19 -b 1M -all-root -noappend -no-progress -quiet
ls $R/$A | wc -l; du -sh $R /out/content.squashfs; cat /tmp/sources

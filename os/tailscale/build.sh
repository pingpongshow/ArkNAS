#!/bin/sh
# Builds the package with Tailscale from its source, without what isn't needed here: above all
# without its reports to the company and its own updates. "serve" and "acme" stay, because
# containers that are devices of their own offer their page at https:// with them. Usage, from the project folder, after
# os/image/build.sh, whose builder has the program for the filesystem:
#   os/tailscale/build.sh
# The result is out/os/packages/tailscale-VERSION.pkg, and the list of all its versions. Both
# belong into the folder "packages" at the address for updates. BINARY=1 makes only the program.
# The version is the one in os/tailscale/go.mod, and go.sum pins every part of it.
set -eu
OUT=$PWD/out/os/tailscale; rm -rf "$OUT"; mkdir -p "$OUT/licences"; cd os/tailscale
T=ts_include_cli; for x in aws kube tap tpm syspolicy systray webclient drive synology webbrowser desktop_sessions cloud capture completion completion_scripts debug debugeventbus debugportmapper logtail netlog clientupdate c2n appconnectors conn25 bird ace remoteconfig posture portlist identityfederation oauthkey doctor clientmetrics usermetrics colorable captiveportal networkmanager wakeonlan hujsonconf tundevstats flashappliance syslog androidbin androiddns runtimemetrics favorites; do T="$T,ts_omit_$x"; done
V=$(go list -m -f '{{.Version}}' tailscale.com); V=${V#v}
export CGO_ENABLED=0 GOOS=linux GOARCH=amd64
go build -trimpath -tags "$T" -ldflags="-s -w -buildid= -X tailscale.com/version.shortStamp=$V -X tailscale.com/version.longStamp=$V" -o "$OUT/tailscaled" tailscale.com/cmd/tailscaled
echo "$V" > "$OUT/version"
go list -tags "$T" -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' tailscale.com/cmd/tailscaled | sort -u > "$OUT/parts"
while read -r m v d; do
  f=$(ls "$d"/LICENSE* "$d"/COPYING* 2>/dev/null | head -1); [ -n "$f" ] || { echo "$m has no licence"; exit 1; }
  { echo "$m $v"; echo; cat "$f"; echo; echo ----; } >> "$OUT/licences/tailscale-and-its-parts.txt"
done < "$OUT/parts"
[ -z "${BINARY:-}" ] || { ls -la "$OUT"; exit 0; }
unset GOOS GOARCH CGO_ENABLED # what follows runs here
cd ../..; O=out/os/tailscale; R=$O/root; mkdir -p $R/usr/sbin $R/usr/bin $R/licences out/os/packages
install -m755 $O/tailscaled $R/usr/sbin/tailscaled; ln -s ../sbin/tailscaled $R/usr/bin/tailscale; cp $O/licences/* $R/licences/; echo "tailscale.com $V, and what os/tailscale/go.sum names" > $R/licences/sources.txt
printf '{"name":"tailscale","title":"Tailscale","version":"%s","kernel":"any","stable":true,"licence":"Tailscale is open source (BSD 3-Clause). It needs an account with the company of the same name, or a server of your own that does the same."}' "$V" > $O/package.json
# A few MB, so that two versions have room on the boot stick.
docker run --rm --pull never --network none -e SOURCE_DATE_EPOCH="$(sed -n 's/^SOURCE_DATE_EPOCH=//p' os/versions.env)" -v "$PWD/$O":/out arknas-image mksquashfs /out/root /out/content.squashfs -comp xz -b 1M -all-root -noappend -no-progress -quiet
go run ./cmd/arknas-release package $O "out/os/packages/tailscale-$V.pkg"
go run ./cmd/arknas-release list out/os/packages
# For tests only: the same once more with another version.
if [ -n "${ALSO:-}" ]; then mkdir -p out/os/fakepkg; sed -i.was "s/\"version\":\"[^\"]*\"/\"version\":\"$ALSO\"/" $O/package.json; go run ./cmd/arknas-release package $O out/os/fakepkg/tailscale-also.pkg; fi
rm -rf $R; ls -l out/os/packages

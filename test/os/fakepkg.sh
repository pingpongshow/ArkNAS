#!/bin/sh
# Makes packages for graphics cards that only look like Nvidia's, for the test "plug". They
# hold two harmless modules of our kernel, one of which needs others from the system, and a program that answers like nvidia-smi.
# Usage, from the project folder: test/os/fakepkg.sh
set -eu
O=out/os/fakepkg; rm -rf $O; mkdir -p $O
docker run --rm -i --network none -v "$PWD/out/os":/o arknas-image sh -eu <<'IN'
R=/tmp/r; mkdir -p $R/usr/bin $R/usr/lib/x86_64-linux-gnu; cd /tmp; tar -xf /o/kernel.tar --wildcards './lib/modules/*/kernel/drivers/net/dummy.ko*' './lib/modules/*/kernel/drivers/gpu/drm/drm_vram_helper.ko*' ./version
KV=$(cat version); mkdir -p $R/lib/modules; mv lib/modules/$KV $R/lib/modules/; depmod -b $R $KV
cat > $R/usr/bin/nvidia-smi <<'X' # an old one, which doesn't know every word
#!/bin/sh
for f in $(echo "$1" | sed 's/.*=//; s/,/ /g'); do case " pci.bus_id name utilization.gpu temperature.gpu memory.used memory.total power.draw " in *" $f "*) ;; *) echo "Field \"$f\" is not a valid field to query."; exit 2;; esac; done
echo "00000000:00:01.0, NVIDIA Made Up 9, 37, 61, 1024, 16384, 70.31"
X
chmod 755 $R/usr/bin/nvidia-smi
echo 'a made-up library' > $R/usr/lib/x86_64-linux-gnu/libcuda.so.9.9
echo '{"libraries":[{"file":"usr/lib/x86_64-linux-gnu/libcuda.so.9.9","names":["libcuda.so.1"]}],"programs":["usr/bin/nvidia-smi"]}' > $R/inject.json
mksquashfs $R /o/fakepkg/content.squashfs -comp zstd -all-root -noappend -no-progress -quiet >/dev/null; echo $KV > /o/fakepkg/kernel
IN
K=$(cat $O/kernel)
for x in good:$K:9.9 other:6.12.0-old:9.9 newer:$K:10.1; do IFS=: read -r n k v <<X
$x
X
  printf '{"name":"nvidia","title":"Made-up driver","version":"%s","kernel":"%s","licence":"none","kind":"open","modules":["dummy","drm_vram_helper"]}' $v "$k" > $O/package.json
  go run ./cmd/arknas-release package $O "$O/$n.pkg"; done
go run ./cmd/arknas-release list $O
ls -l $O

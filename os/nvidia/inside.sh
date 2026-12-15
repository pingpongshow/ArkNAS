#!/bin/bash
# Runs inside the kernel's builder.
set -euo pipefail; trap 'echo "FAILED at line $LINENO"' ERR
S=/build/linux-$KERNEL_VERSION; R=/out/root; X=/tmp/nv; export LC_ALL=C TZ=UTC
KV=$(make -s -C $S ARCH=x86_64 kernelrelease)
sh /driver.run --extract-only --target $X >/dev/null
V=$(ls $X/libcuda.so.* | sed 's/.*libcuda\.so\.//' | head -1); D=$X/kernel-open; [ "$KIND" = open ] || D=$X/kernel
make -s -C $D -j"$(nproc)" modules SYSSRC=$S SYSOUT=$S ARCH=x86_64 TARGET_ARCH=x86_64 CROSS_COMPILE=x86_64-linux-gnu- CC=x86_64-linux-gnu-gcc LD=x86_64-linux-gnu-ld > /tmp/make.log 2>&1 || { tail -30 /tmp/make.log; exit 1; }
M=$R/lib/modules/$KV/updates; A=usr/lib/x86_64-linux-gnu; mkdir -p $M $R/$A $R/usr/bin $R/lib/firmware/nvidia/"$V" $R/licences $R/share
MODS="nvidia nvidia-modeset nvidia-uvm nvidia-drm"
for m in $MODS; do
  cp $D/$m.ko $M/; x86_64-linux-gnu-strip --strip-debug $M/$m.ko
  $S/scripts/sign-file sha512 /keys/module.pem $S/certs/signing_key.x509 $M/$m.ko # only these are loaded
done
cp $S/modules.builtin $S/modules.order $R/lib/modules/$KV/ 2>/dev/null || true; depmod -b $R "$KV"
cp $X/firmware/*.bin $R/lib/firmware/nvidia/"$V"/; cp $X/LICENSE $R/licences/nvidia.txt
install -m755 $X/nvidia-smi $R/usr/bin/
L=
lib() { # NAME DRAWS: all files of that library, with the names that programs look for
  for f in $X/$1.so.*; do
    [ -f "$f" ] || continue
    b=$(basename "$f"); cp "$f" $R/$A/; n=$(x86_64-linux-gnu-readelf -d "$f" | sed -n 's/.*SONAME.*\[\(.*\)\]/\1/p'); N=
    if [ -n "$n" ] && [ "$n" != "$b" ]; then ln -sf "$b" "$R/$A/$n"; N="\"$n\""; fi
    case $1 in *-glcore|*-eglcore|*-glsi|*-tls|*-rtcore|*-glvkspirv|*-gpucomp|*_nvidia|*-tileiras) ;; *) N="$N${N:+,}\"$1.so\"";; esac
    L="$L${L:+,}{\"file\":\"$A/$b\",\"names\":[$N]${2:+,\"draws\":true}}"
  done
}
# What containers need to compute, and to read and write videos.
for l in libcuda libcudadebugger libnvidia-ml libnvidia-encode libnvcuvid libnvidia-ptxjitcompiler libnvidia-nvvm libnvidia-opencl libnvidia-gpucomp libnvidia-tileiras libnvidia-allocator libnvidia-opticalflow; do lib $l ""; done
# What draws pictures, for containers that ask for it: games that are streamed, desktops, Vulkan.
for l in libGLX_nvidia libEGL_nvidia libGLESv1_CM_nvidia libGLESv2_nvidia libnvidia-glcore libnvidia-eglcore libnvidia-glsi libnvidia-tls libnvidia-glvkspirv libnvidia-rtcore libnvoptix libnvidia-fbc libnvidia-egl-gbm libnvidia-egl-wayland; do lib $l 1; done
J=
file() { [ -f "$X/$1" ] || return 0; cp "$X/$1" $R/share/; J="$J${J:+,}{\"file\":\"share/$1\",\"to\":\"$2/$1\"${3:+,\"draws\":true}}"; }
file nvidia_icd.json /usr/share/vulkan/icd.d 1; file nvidia_layers.json /usr/share/vulkan/implicit_layer.d 1
file 10_nvidia.json /usr/share/glvnd/egl_vendor.d 1; file 15_nvidia_gbm.json /usr/share/egl/egl_external_platform.d 1; file 10_nvidia_wayland.json /usr/share/egl/egl_external_platform.d 1; file nvidia.icd /etc/OpenCL/vendors
echo "{\"libraries\":[$L],\"programs\":[\"usr/bin/nvidia-smi\"],\"files\":[$J]}" > $R/inject.json
# Which cards it knows. Nvidia's list has them all, with a mark for those that an older
# version is for, and one for those that the open modules know.
python3 -I - "$X/supported-gpus/supported-gpus.json" "$KIND" "$V" "$KV" "${STABLE:-}" > /out/package.json <<'P'
import json, sys
f, kind, version, kernel, stable = sys.argv[1:]
d = sorted({c["devid"].lower()[2:] for c in json.load(open(f))["chips"] if "legacybranch" not in c and (kind == "closed" or "kernelopen" in c.get("features", []))})
assert len(d) > 50, "the list of cards looks wrong"
json.dump({"name": "nvidia", "title": "Nvidia's driver", "version": version, "kernel": kernel, "kind": kind, "devices": d, "stable": bool(stable), "modules": ["nvidia", "nvidia-modeset", "nvidia-uvm", "nvidia-drm"],
    "licence": "The driver belongs to Nvidia. " + ("Its kernel modules are open source, the rest is not." if kind == "open" else "It isn't open source.")}, sys.stdout)
P
echo "$KV" > /out/kernel; echo "$V" > /out/version; echo "Nvidia $V ($KIND) for $KV"

FROM debian:13
RUN apt-get update && apt-get install -y --no-install-recommends \
    linux-image-amd64 busybox-static xfsprogs syslinux syslinux-common syslinux-efi mtools dosfstools fdisk cpio xz-utils kmod \
    && rm -rf /var/lib/apt/lists/*

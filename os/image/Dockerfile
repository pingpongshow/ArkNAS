FROM debian:13
RUN apt-get update && apt-get install -y --no-install-recommends mmdebstrap ca-certificates squashfs-tools zstd cpio xz-utils kmod \
    grub-pc-bin grub-efi-amd64-bin grub-common grub2-common dosfstools mtools fdisk busybox-static rsync file console-setup xkb-data perl && rm -rf /var/lib/apt/lists/*
# mmdebstrap passes file handles above 9, which the minimal shell can't use.
RUN ln -sf bash /bin/sh

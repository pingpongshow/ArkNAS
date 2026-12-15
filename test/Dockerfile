FROM debian:13
RUN apt-get update && apt-get install -y --no-install-recommends \
    xfsprogs btrfs-progs reiserfsprogs dosfstools mtools qemu-system-x86 ovmf cryptsetup-bin fdisk gdisk util-linux kmod ca-certificates \
    && rm -rf /var/lib/apt/lists/*

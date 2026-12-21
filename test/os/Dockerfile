# An emulated PC (Intel/AMD) with tools to prepare test disks.
FROM debian:13
RUN dpkg --add-architecture amd64 && apt-get update && apt-get install -y --no-install-recommends qemu-system-x86 qemu-utils ovmf openssh-client python3 \
    mtools dosfstools fdisk gdisk btrfs-progs xfsprogs lvm2 mdadm socat procps tang jose ca-certificates \
    && mkdir /debs && cd /debs && apt-get download mdadm:amd64 lvm2:amd64 dmsetup:amd64 libdevmapper1.02.1:amd64 libdevmapper-event1.02.1:amd64 libaio1t64:amd64 libedit2:amd64 libbsd0:amd64 \
    && rm -rf /var/lib/apt/lists/*

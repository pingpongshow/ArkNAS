# The one image with client tools for the hardware tests. Debian, because the Nvidia runtime puts
# glibc libraries into the container, and ffmpeg uses them for NVENC. Work files go to tmpfs.
FROM debian:stable-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
      smbclient nfs-common fio python3 curl ca-certificates ffmpeg vainfo \
      intel-media-va-driver mesa-va-drivers procps \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /work

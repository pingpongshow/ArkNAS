# Builds an Intel/AMD kernel on any 64-bit computer.
FROM debian:13
RUN apt-get update && apt-get install -y --no-install-recommends \
    build-essential gcc-x86-64-linux-gnu g++-x86-64-linux-gnu bc bison flex libelf-dev libssl-dev openssl kmod cpio rsync \
    xz-utils zstd python3 perl git ca-certificates curl gnupg dirmngr autoconf automake libtool gawk uuid-dev file \
    && rm -rf /var/lib/apt/lists/*

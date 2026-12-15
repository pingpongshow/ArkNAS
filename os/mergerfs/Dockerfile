# Builds mergerfs. The libraries are those of the system image: Debian 13.
FROM debian:13
RUN apt-get update && apt-get install -y --no-install-recommends build-essential git ca-certificates pkg-config fuse3 attr && rm -rf /var/lib/apt/lists/*

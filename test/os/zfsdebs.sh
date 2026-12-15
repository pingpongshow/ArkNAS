#!/bin/sh
# Gets the packages with the test suite of ZFS, for a test PC without internet. They match the
# image that os/image/build.sh made last. Usage, from the project folder: test/os/zfsdebs.sh FOLDER
set -eu
mkdir -p "$1"; docker run --rm --platform linux/amd64 -v arknas-image:/b:ro -v "$(cd "$1" && pwd)":/o arknas-image bash -c '
set -e; mkdir -p /s/lists/partial /o/partial; cp /b/root/var/lib/dpkg/status /s/status
A="-o Dir::State::status=/s/status -o Dir::State::lists=/s/lists -o Dir::Cache::archives=/o -o Dir::Etc=/b/root/etc/apt -o Acquire::Check-Valid-Until=false -o APT::Architecture=amd64 -o APT::Sandbox::User=root -o Debug::NoLocking=1 -o Acquire::http::Timeout=60 -o Acquire::Retries=5"
apt-get $A update 2>&1 | tail -3
apt-get $A install -y --no-install-recommends --download-only zfs-test binutils cpio xxhash jq 2>&1 | tail -25
'

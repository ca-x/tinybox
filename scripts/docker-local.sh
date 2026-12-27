#!/bin/sh
# Use host-built Linux binaries and the exact runtime stage of Dockerfile.
# This path needs BuildKit but never pulls a base image from a registry.
set -eu
cd "$(dirname "$0")/.."
umask 022
ctx=$(mktemp -d)
trap 'rm -rf "$ctx"' EXIT
mkdir -p "$ctx/rootfs/data" "$ctx/rootfs/tmp" "$ctx/src/guest" "$ctx/out" "$ctx/etc/ssl/certs"
chmod 1777 "$ctx/rootfs/tmp"
install -m 755 bin/tinybox bin/tinyboxctl "$ctx/out/"
install -m 644 guest/manifest.json guest/config.json guest/config-amd64.json guest/alpine.tar.gz guest/alpine-amd64.tar.gz "$ctx/src/guest/"
install -m 644 /etc/ssl/certs/ca-certificates.crt "$ctx/etc/ssl/certs/"
sed -n '/^FROM scratch/,$p' Dockerfile | docker build --build-context "build=$ctx" -f - -t tinybox:local "$ctx"

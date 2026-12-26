#!/bin/sh
set -eu
cd "$(dirname "$0")/../guest"
url=https://dl-cdn.alpinelinux.org/alpine/v3.23/releases/aarch64/alpine-minirootfs-3.23.8-aarch64.tar.gz
sha=3f1bd6811370264cc363bb991ff15ac67621b239ea6e25ff2eb22af3d0641473
if [ -f alpine.tar.gz ] && echo "$sha  alpine.tar.gz" | sha256sum -c -; then exit 0; fi
trap 'rm -f alpine.tar.gz.part' EXIT
curl -fLsS --retry 3 "$url" -o alpine.tar.gz.part
echo "$sha  alpine.tar.gz.part" | sha256sum -c -
mv alpine.tar.gz.part alpine.tar.gz

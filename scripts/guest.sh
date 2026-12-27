#!/bin/sh
set -eu
cd "$(dirname "$0")/../guest"
fetch() {
  arch=$1 file=$2 sha=$3
  if [ -f "$file" ] && echo "$sha  $file" | sha256sum -c -; then return; fi
  trap 'rm -f "$file.part"' EXIT
  url="https://dl-cdn.alpinelinux.org/alpine/v3.23/releases/$arch/alpine-minirootfs-3.23.8-$arch.tar.gz"
  curl -fLsS --retry 3 "$url" -o "$file.part"
  echo "$sha  $file.part" | sha256sum -c -
  mv "$file.part" "$file"
  trap - EXIT
}
fetch aarch64 alpine.tar.gz 3f1bd6811370264cc363bb991ff15ac67621b239ea6e25ff2eb22af3d0641473
fetch x86_64 alpine-amd64.tar.gz 56e2810205c17a5dff78cdd7b2c2af4ccdef16f18d765d5bb0f527438b136676

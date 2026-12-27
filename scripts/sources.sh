#!/usr/bin/env bash
# Bundle the pinned Go inputs (including the translated kernel), and sources
# used to build the kernel/initramfs and Alpine's copyleft packages.
set -euo pipefail
cd "$(dirname "$0")/.."
mkdir -p dist
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
out=$work/tinybox-sources
mkdir -p "$out"/{aports,kernel,alpine,repo}
git archive HEAD | tar -C "$out/repo" -xf -
go mod vendor -o "$out/repo/vendor"
cp -R "$(go list -m -f '{{.Dir}}' github.com/goccy/go-linux)/licenses" "$out/"
chmod -R u+w "$out/licenses"
cp "$(go list -m -f '{{.Dir}}' github.com/goccy/linuxwasm2go)/THIRD-PARTY.md" "$out/kernel/"
fetch() { curl -fsSL --retry 4 --retry-all-errors --connect-timeout 20 "$1" -o "$2"; }
fetch https://cdn.kernel.org/pub/linux/kernel/v7.x/linux-7.3.8.tar.xz "$out/kernel/linux-7.3.8.tar.xz"
echo "92e118f37ec9971bb20f91144cc5907fac4af7899f60109681ce2462e0e22eec  $out/kernel/linux-7.3.8.tar.xz" | sha256sum -c -
fetch https://codeload.github.com/pithings/unkernel/tar.gz/09fd645d9a10afe87959ec5db07e6f04ccc18aac "$out/kernel/unkernel.tar.gz"
fetch https://codeload.github.com/goccy/linux-wasm/tar.gz/v0.5.1 "$out/kernel/linux-wasm.tar.gz"
fetch https://codeload.github.com/goccy/wasm2go/tar.gz/v0.9.1 "$out/kernel/wasm2go.tar.gz"
sh scripts/guest.sh
tar xOzf guest/alpine.tar.gz ./lib/apk/db/installed > "$out/alpine/installed"
tar xOzf guest/alpine-amd64.tar.gz ./lib/apk/db/installed > "$out/alpine/installed-amd64"
{
  awk -F: '/^o:/{o=$2} /^c:/{print $2,o}' "$out"/alpine/installed*
  echo 'b52cea3aa8201f39769a614bd1a3d422eafc8a1c busybox'
} | sort -u | while read -r rev pkg; do
  echo "aports: $pkg $rev"
  fetch "https://codeload.github.com/alpinelinux/aports/tar.gz/$rev" "$work/recipe.tar.gz"
  tar -C "$out/aports" -xzf "$work/recipe.tar.gz" "aports-$rev/main/$pkg"
done
for file in busybox-1.37.0.tar.bz2 apk-tools-v3.0.9.tar.gz pax-utils-1.3.8.tar.xz musl-1.2.5.tar.gz protocols-6.4 services-6.4; do
  fetch "https://distfiles.alpinelinux.org/distfiles/v3.23/$file" "$out/alpine/$file"
done
(cd "$out/alpine"; for pkg in busybox apk-tools pax-utils musl alpine-baselayout; do
  for recipe in ../aports/*/main/"$pkg"/APKBUILD; do
    awk 'length($1)==128 && NF==2 {print}' "$recipe" | sha512sum --ignore-missing -c -
  done
done)
tar -C "$work" -cf - tinybox-sources | gzip -1 > dist/tinybox-sources.tar.gz

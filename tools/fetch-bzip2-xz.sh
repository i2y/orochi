#!/usr/bin/env bash
# Fetch the releases of bzip2 and xz that internal/bzip2 and internal/lzma
# are translated from into third_party/bzip2 and third_party/xz: the tests
# read their sample files (bzip2's sample*.ref and sample*.bz2, xz's
# tests/files).
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT

# fetch name version url sha256 file pattern unpacks name-version.tar.gz,
# downloaded from url and checked against sha256, into third_party/name,
# unless the file there already matches pattern.
fetch() {
  local name=$1 version=$2 url=$3 sha256=$4 file=$5 pattern=$6
  local dest=$root/third_party/$name
  if [ -f "$dest/$file" ] && grep -Eq "$pattern" "$dest/$file"; then
    echo "$dest already holds $name $version"; return
  fi
  curl -fsSL -o "$tmp/$name.tar.gz" "$url"
  echo "$sha256  $tmp/$name.tar.gz" | shasum -a 256 -c -
  tar -C "$tmp" -xzf "$tmp/$name.tar.gz"
  rm -rf "$dest"; mkdir -p "$root/third_party"; mv "$tmp/$name-$version" "$dest"
  echo "fetched $name $version into $dest"
}

fetch bzip2 1.0.8 https://sourceware.org/pub/bzip2/bzip2-1.0.8.tar.gz \
  ab5a03176ee106d3f0fa90e381da478ddae405918153cca248e682cd0c4a2269 \
  bzlib_private.h 'BZ_VERSION +"1\.0\.8,'
fetch xz 5.8.5 https://github.com/tukaani-project/xz/releases/download/v5.8.5/xz-5.8.5.tar.gz \
  7393bd41ebac79c9817547f27b599a55db5574978f5902453f5a9e6665fec789 \
  configure "^PACKAGE_VERSION='5\.8\.5'\$"

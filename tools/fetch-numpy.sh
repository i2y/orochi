#!/usr/bin/env bash
# Fetch the NumPy release that orochi's internal/numpy follows into
# third_party/numpy-src: the translated Go files name the C files they come
# from, the generators of internal/numpy/tools read its code generators, and the
# tests import its Python modules.
set -euo pipefail
version=2.5.5
sha256=5cddc243c75114ba845f01b1f87aca1572dbf7b6c2d88636ed3e1d2bccd7f1bf
root=$(cd "$(dirname "$0")/.." && pwd)
dest=$root/third_party/numpy-src
if [ -f "$dest/PKG-INFO" ] && grep -q "^Version: $version\$" "$dest/PKG-INFO"; then
  echo "$dest already holds NumPy $version"; exit 0
fi
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
curl -fsSL -o "$tmp/src.tar.gz" "https://files.pythonhosted.org/packages/source/n/numpy/numpy-$version.tar.gz"
echo "$sha256  $tmp/src.tar.gz" | shasum -a 256 -c -
tar -C "$tmp" -xzf "$tmp/src.tar.gz"
rm -rf "$dest"; mkdir -p "$root/third_party"; mv "$tmp/numpy-$version" "$dest"
echo "fetched NumPy $version into $dest"

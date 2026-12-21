#!/usr/bin/env bash
# Fetch the CPython release that orochi follows into third_party/cpython-src.
# Generators (tools/asdlgen, tools/pegen_go) read its Grammar/ and Parser/ files,
# and translated Go files name the C files they come from.
set -euo pipefail
version=3.15.3
sha256=56662f9aa410e0477977b21dcda5f81884e5e0083c915e7259d2f4ccde4fb1a8
root=$(cd "$(dirname "$0")/.." && pwd)
dest=$root/third_party/cpython-src
if [ -f "$dest/Include/patchlevel.h" ] && grep -Eq "PY_VERSION[[:space:]]+\"$version\"" "$dest/Include/patchlevel.h"; then
  echo "$dest already holds CPython $version"; exit 0
fi
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
curl -fsSL -o "$tmp/src.tar.xz" "https://www.python.org/ftp/python/$version/Python-$version.tar.xz"
echo "$sha256  $tmp/src.tar.xz" | shasum -a 256 -c -
tar -C "$tmp" -xf "$tmp/src.tar.xz"
rm -rf "$dest"; mkdir -p "$root/third_party"; mv "$tmp/Python-$version" "$dest"
echo "fetched CPython $version into $dest"

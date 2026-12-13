#!/usr/bin/env bash
# Fetch pyperformance, the Python benchmark suite, and pyperf, the library its
# benchmarks run under, into third_party/pyperformance. Their benchmarks
# measure orochi against CPython on programs beyond bench/.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
dest=$root/third_party/pyperformance
fetch() { # name version sha256
  local name=$1 version=$2 sha256=$3
  if [ -f "$dest/$name-$version/PKG-INFO" ]; then
    echo "$dest/$name-$version already present"; return
  fi
  local tmp; tmp=$(mktemp -d)
  curl -fsSL -o "$tmp/src.tar.gz" "https://files.pythonhosted.org/packages/source/${name:0:1}/$name/$name-$version.tar.gz"
  echo "$sha256  $tmp/src.tar.gz" | shasum -a 256 -c -
  mkdir -p "$dest"; tar -C "$tmp" -xzf "$tmp/src.tar.gz"
  rm -rf "${dest:?}/$name-$version"; mv "$tmp/$name-$version" "$dest/"
  rm -rf "$tmp"
  echo "fetched $name $version into $dest"
}
fetch pyperformance 1.14.0 91f74393997b604375ad5b79bf569a24076d70181c076a53abad5383a238a8aa
fetch pyperf 2.11.0 e53813a2d97dc5a89760cf660dbd1b6a142558fcb6d32b3529c8a6b2d03dbdf8

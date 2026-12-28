#!/usr/bin/env bash
# Fetch the release of uv that the tests of orochi.sync run, for this machine,
# into the folder $1 (default: third_party/uv). They use the uv of PATH, and
# skip where there is none.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
dest=${1:-$root/third_party/uv}
version=0.13.10
case "$(uname -s) $(uname -m)" in
"Darwin arm64")
  target=aarch64-apple-darwin sha256=e419bf07533bdbf48795fc793601c834dd79db57a8c49ce8e25cfe3a8639958d ;;
"Linux x86_64")
  target=x86_64-unknown-linux-gnu sha256=bf65ac1a0af10f92c522d91ac096c7c0a39657647b155577e7836c2cbbb4526c ;;
"Linux aarch64")
  target=aarch64-unknown-linux-gnu sha256=14590f644805a6234ffe071154340669e38137f38e60aa9629690119704107d2 ;;
*)
  echo "no release of uv is known here for $(uname -sm)" >&2; exit 1 ;;
esac
if [ -x "$dest/uv" ] && [ "$("$dest/uv" --version | cut -d' ' -f2)" = "$version" ]; then
  echo "$dest already holds uv $version"; exit
fi
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
curl -fsSL -o "$tmp/uv.tar.gz" "https://github.com/astral-sh/uv/releases/download/$version/uv-$target.tar.gz"
echo "$sha256  $tmp/uv.tar.gz" | shasum -a 256 -c -
tar -C "$tmp" -xzf "$tmp/uv.tar.gz"
mkdir -p "$dest"; mv "$tmp/uv-$target/uv" "$dest/uv"
echo "fetched uv $version into $dest"

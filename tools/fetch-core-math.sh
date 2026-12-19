#!/usr/bin/env bash
# Fetch the commit of CORE-MATH that internal/coremath translates into
# third_party/core-math-src: the Go files name the C files they come from, and
# `go test ./internal/coremath -coremath.full` checks every hard case of its
# src/binary64/*/*.wc files, of which internal/coremath/testdata holds samples.
# The archive is about 200 MB.
set -euo pipefail
commit=df4d068f2408344133a0963b08b80ef6b0752fd2
sha256=6c855f7af4c7c030ec07f5acfa4a007d45dc3fc7d3045ccecd48670fbd25f5d4
root=$(cd "$(dirname "$0")/.." && pwd)
dest=$root/third_party/core-math-src
if [ -f "$dest/.commit" ] && [ "$(cat "$dest/.commit")" = "$commit" ]; then
  echo "$dest already holds CORE-MATH $commit"; exit 0
fi
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
curl -fsSL -o "$tmp/src.tar.gz" "https://gitlab.inria.fr/core-math/core-math/-/archive/$commit/core-math-$commit.tar.gz"
# GitLab makes the archive from the commit; if it ever compresses it
# differently, this check fails, and the files to compare are those of the
# commit.
echo "$sha256  $tmp/src.tar.gz" | shasum -a 256 -c -
tar -C "$tmp" -xzf "$tmp/src.tar.gz"
echo "$commit" > "$tmp/core-math-$commit/.commit"
rm -rf "$dest"; mkdir -p "$root/third_party"; mv "$tmp/core-math-$commit" "$dest"
echo "fetched CORE-MATH $commit into $dest"

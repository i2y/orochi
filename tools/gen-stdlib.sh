#!/usr/bin/env bash
# Copy CPython 3.14.6's pure-Python standard library (the .py files of Lib/,
# without the test suites, idlelib, tkinter and turtledemo, and with the one
# data file that ensurepip reads, its bundled pip wheel) from
# third_party/cpython-src into stdlib/lib, with CPython's license, and write
# stdlib/lib.zip, the zip of them that package stdlib embeds
# (tools/gen-stdlib-code -pyc=false). Both are committed so users of the
# module need neither CPython's source tree nor a network fetch.
# The bytecode that go generate ./stdlib compiles from them,
# stdlib/bytecode/lib-pyc.zip, is not committed during development; the
# script removes it, since it is the bytecode of the sources it replaces.
# See "Making a release" in docs/go-api.md.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
src=$root/third_party/cpython-src
dest=$root/stdlib/lib
if ! grep -Eq 'PY_VERSION[[:space:]]+"3\.14\.6"' "$src/Include/patchlevel.h"; then
  echo "run tools/fetch-cpython.sh first" >&2; exit 1
fi
rm -rf "$dest"
mkdir -p "$dest"
count=0
while IFS= read -r -d '' file; do
  rel=${file#"$src/Lib/"}
  case "/$rel" in
    /ensurepip/_bundled/pip-*.whl)
      ;;
    */test/*|*/tests/*|/idlelib/*|/tkinter/*|/turtledemo/*|/ensurepip/_bundled/*)
      continue ;;
  esac
  mkdir -p "$dest/$(dirname "$rel")"
  cp "$file" "$dest/$rel"
  count=$((count + 1))
done < <(find "$src/Lib" -type f \( -name '*.py' -o -path '*/ensurepip/_bundled/pip-*.whl' \) \
  -print0 | sort -z)
cp "$src/LICENSE" "$dest/LICENSE"
echo "copied $count files (the Python sources and the pip wheel) and LICENSE into $dest"
rm -f "$root/stdlib/bytecode/lib-pyc.zip"
(cd "$root" && go run -buildvcs=false ./tools/gen-stdlib-code -pyc=false)

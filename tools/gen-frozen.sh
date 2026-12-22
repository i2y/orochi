#!/usr/bin/env bash
# Copy the sources of the modules that orochi freezes (the list of CPython's
# Tools/build/freeze_modules.py) from third_party/cpython-src into
# internal/frozen/lib, with CPython's license. go generate ./internal/frozen
# then marshals their compiled code objects, as CPython's Python/frozen_modules/
# does with Programs/_freeze_module.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
src=$root/third_party/cpython-src
dest=$root/internal/frozen/lib
if ! grep -Eq 'PY_VERSION[[:space:]]+"3\.15\.3"' "$src/Include/patchlevel.h"; then
  echo "run tools/fetch-cpython.sh first" >&2; exit 1
fi
rm -rf "$dest"
mkdir -p "$dest"
files=(
  # import system
  importlib/_bootstrap.py
  importlib/_bootstrap_external.py
  zipimport.py
  # stdlib - startup, without site (python -S)
  abc.py
  codecs.py
  io.py
  # stdlib - startup, with site
  _collections_abc.py
  _sitebuiltins.py
  genericpath.py
  ntpath.py
  posixpath.py
  os.py
  site.py
  stat.py
  # pythonrun - interactive
  linecache.py
  # runpy - run module with -m
  importlib/util.py
  importlib/machinery.py
  runpy.py
  # tests
  __hello__.py
  __phello__/__init__.py
  __phello__/spam.py
  __phello__/ham/__init__.py
  __phello__/ham/eggs.py
)
for f in "${files[@]}"; do
  mkdir -p "$dest/$(dirname "$f")"
  cp "$src/Lib/$f" "$dest/$f"
done
# Modules/getpath.py is frozen into the executable, but not as an
# importable module.
cp "$src/Modules/getpath.py" "$dest/getpath.py"
# frozen_only : __hello_only__ = Tools/freeze/flag.py
cp "$src/Tools/freeze/flag.py" "$dest/frozen_only.py"
cp "$src/LICENSE" "$dest/LICENSE"
echo "copied ${#files[@]} modules, getpath.py and frozen_only.py into $dest"

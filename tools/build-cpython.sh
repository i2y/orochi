#!/usr/bin/env bash
# Build the CPython release that orochi follows, from third_party/cpython-src
# (tools/fetch-cpython.sh), into a prefix, as the reference of the
# differential tests: OROCHI_CPYTHON=<prefix>/bin/python3.
#   tools/build-cpython.sh <prefix>
# On macOS it is built as Homebrew's python@3.15 is, without its framework
# and optimizations: with Homebrew's OpenSSL 3, SQLite, xz, zstd and
# mpdecimal and the system's editline, which orochi's libraries follow.
# expat is the copy that the release bundles, as orochi's internal/expat
# follows that copy, not the system's. orochi's os follows macOS 26, which has no pipe2 or dup3: on a
# newer macOS, build with SDKROOT set to a macOS 26 SDK and
# MACOSX_DEPLOYMENT_TARGET=26.
# Elsewhere it links the system's libraries, but the release's own libmpdec,
# and leaves out gdbm and Tk, whose modules orochi does not have. On Ubuntu
# 24.04 it needs the packages that .github/workflows/ci.yml installs.
set -euo pipefail
prefix=${1:?usage: tools/build-cpython.sh <prefix>}
root=$(cd "$(dirname "$0")/.." && pwd)
src=$root/third_party/cpython-src
[ -f "$src/configure" ] || { echo "no $src: run tools/fetch-cpython.sh" >&2; exit 1; }
mkdir -p "$prefix"; prefix=$(cd "$prefix" && pwd)
build=$(mktemp -d); trap 'rm -rf "$build"' EXIT
cd "$build"
case $(uname) in
Darwin)
  pc=
  for f in mpdecimal openssl@3 sqlite xz zstd; do pc=$pc:$(brew --prefix "$f")/lib/pkgconfig; done
  # Homebrew builds without gettext, which an Intel Mac's compiler would find.
  "$src/configure" --prefix="$prefix" --enable-ipv6 --without-ensurepip \
    --enable-loadable-sqlite-extensions --with-openssl="$(brew --prefix openssl@3)" \
    --with-system-libmpdec --with-readline=editline \
    --with-dtrace --with-dbmliborder=ndbm PKG_CONFIG_PATH="${pc#:}" \
    py_cv_module__tkinter=n/a ac_cv_header_libintl_h=no >configure.log
  ;;
*)
  "$src/configure" --prefix="$prefix" --without-ensurepip \
    --enable-loadable-sqlite-extensions --with-system-libmpdec=no \
    --with-dbmliborder=ndbm py_cv_module__tkinter=n/a >configure.log
  ;;
esac
make -j"$(getconf _NPROCESSORS_ONLN)" >make.log 2>&1 || { tail -50 make.log >&2; exit 1; }
make install >install.log 2>&1 || { tail -50 install.log >&2; exit 1; }
"$prefix/bin/python3" -c 'import sys; print("built CPython", sys.version.split()[0], "into", sys.prefix)'

#!/bin/sh
# Builds orochi with the Go translations of CPython's test extension modules
# (_testcapi, _testinternalcapi and others; internal/vm/testcapi.go), which a
# normal build does not have:
#
#   tools/build-testcapi.sh <dir>
#
# makes <dir>/bin/orochi and, in <dir>/lib/python3.15/lib-dynload, the files by
# which import finds the modules. With a CPython source tree, run its tests with
#
#   PYTHONPATH=<cpython>/Lib <dir>/bin/orochi -m test test_capi
#
# GO names the go command (default: go).
set -eu
[ $# -eq 1 ] || { echo "usage: $0 <dir>" >&2; exit 2; }
mkdir -p "$1/bin" "$1/lib/python3.15/lib-dynload"
dir=$(cd "$1" && pwd)
cd "$(dirname "$0")/.."
"${GO:-go}" build -tags testcapi -o "$dir/bin/orochi" ./cmd/orochi
"$dir/bin/orochi" -I -S -c '
import _imp, os, sys
d = sys.argv[1]
stubs = _imp._testcapi_stubs()
old = [name for name in os.listdir(d) if name.endswith(".so")]
for name in old:
    with open(os.path.join(d, name), "rb") as f:
        if not f.read(100).startswith(b"orochi test library: "):
            sys.exit(f"{d} has the extension modules of another Python: {name}")
for name in old:
    os.unlink(os.path.join(d, name))
for name, text in stubs.items():
    with open(os.path.join(d, name), "w") as f:
        f.write(text)
' "$dir/lib/python3.15/lib-dynload"

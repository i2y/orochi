#!/bin/sh
# Alternates orochi (TestBenchUfunc) and the two NumPy oracles over 5 rounds
# and prints each round's output; take the medians across rounds.
# Run from the repository root, with NOSIMD and WHEEL set to the python
# executables of NumPy 2.5.5 built without SIMD and of the release wheel.
set -e
: "${NOSIMD:?set NOSIMD to the nosimd oracle's python}"
: "${WHEEL:?set WHEEL to the wheel oracle's python}"
OUT=${TMPDIR:-/tmp}/npcore-bench
mkdir -p "$OUT"
env -i PATH=/opt/homebrew/bin:/usr/bin:/bin HOME="$HOME" go test -c -o "$OUT/core.test" ./internal/numpy/core
for r in 1 2 3 4 5; do
    (cd internal/numpy/core && env -i PATH=/usr/bin:/bin HOME="$HOME" NPCORE_BENCH_OUT="$OUT/orochi.$r" \
        "$OUT/core.test" -test.run '^TestBenchUfunc$' >/dev/null)
    env -i PATH=/usr/bin:/bin HOME="$HOME" "$NOSIMD" -I internal/numpy/tools/bench_ufunc.py > "$OUT/nosimd.$r"
    env -i PATH=/usr/bin:/bin HOME="$HOME" "$WHEEL" -I internal/numpy/tools/bench_ufunc.py > "$OUT/wheel.$r"
done
for side in orochi nosimd wheel; do
    for r in 1 2 3 4 5; do sed "s/^/$side $r /" "$OUT/$side.$r"; done
done

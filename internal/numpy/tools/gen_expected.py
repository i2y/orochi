"""Write the expected outputs of the test scripts of internal/numpy/core.

Each script internal/numpy/core/testdata/<name>.py is run under NumPy with
`mu` bound to numpy._core._multiarray_umath; its output goes to
internal/numpy/core/testdata/<name>.expected. The Go tests run the same
script under orochi and compare.

Run it with the nosimd oracle (NumPy 2.5.5 built without SIMD), from the
repository root:

    env -i PATH=/usr/bin:/bin HOME=$HOME \
        /path/to/nporacle/nosimd/bin/python -I internal/numpy/tools/gen_expected.py [name ...]
"""

import contextlib
import io
import os
import sys

import numpy
import numpy._core._multiarray_umath as mu

HERE = os.path.dirname(os.path.abspath(__file__))
TESTDATA = os.path.join(HERE, "..", "core", "testdata")


def run(name):
    path = os.path.join(TESTDATA, name + ".py")
    with open(path, encoding="utf-8") as f:
        src = f.read()
    out = io.StringIO()
    with contextlib.redirect_stdout(out):
        exec(compile(src, path, "exec"), {"__name__": "__main__", "mu": mu})
    with open(os.path.join(TESTDATA, name + ".expected"), "w", encoding="utf-8") as f:
        f.write(out.getvalue())


def main():
    assert numpy.__version__ == "2.5.5", numpy.__version__
    names = sys.argv[1:] or sorted(
        n[:-3] for n in os.listdir(TESTDATA) if n.endswith(".py"))
    for name in names:
        run(name)
        print("wrote", name + ".expected")


if __name__ == "__main__":
    main()

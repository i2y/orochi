"""Writes internal/numpy/core/testdata/loops.expected from NumPy.

Run with the NumPy 2.5.5 built with -Ddisable-optimization=true (the nosimd
oracle), from internal/numpy:

    env -i PATH=/usr/bin:/bin HOME=$HOME <nosimd python> -I tools/gen_loops_expected.py \
        > core/testdata/loops.expected

Each line is "<name> <values...>": floats as float.hex, integers in decimal,
booleans as 0 or 1. loops_test.go builds the same inputs (the formulas below use
only correctly rounded operations, so Go computes the same bits) and compares
what the inner loops of loops.go give with these values.
"""
import math
import numpy as np

print("# numpy", np.__version__)


def fhex(a):
    return " ".join(float(v).hex() for v in np.asarray(a, dtype=np.float64).ravel())


def ints(a):
    return " ".join(str(int(v)) for v in np.asarray(a).ravel())


def flags_of(f):
    """The floating-point errors NumPy reports for f(), as NPY_FPE_* bits."""
    got = [0]

    def call(kind, flag):
        got[0] |= flag

    old = np.seterrcall(call)
    try:
        with np.errstate(all="call"):
            f()
    finally:
        np.seterrcall(old)
    return got[0]


# Reductions where the pairwise order matters: x[i] = sqrt(i*0.1 + 0.5), negated
# where i % 3 == 0 (only correctly rounded operations).
def pw_input(n):
    i = np.arange(n, dtype=np.float64)
    x = np.sqrt(i * 0.1 + 0.5)
    x[::3] *= -1.0
    return x


for n in (1, 2, 7, 8, 9, 15, 16, 17, 127, 128, 129, 255, 256, 257, 1000, 4097, 8192, 100001):
    x = pw_input(n)
    if n <= 1000:
        print(f"pw_input_{n}", fhex(x))
    print(f"add_reduce_{n}", fhex(np.add.reduce(x)))
    print(f"add_reduce_initial_{n}", fhex(np.add.reduce(x[1:], initial=x[0])))
    print(f"subtract_reduce_{n}", fhex(np.subtract.reduce(x)))
    print(f"multiply_reduce_{n}", fhex(np.multiply.reduce(x[: min(n, 300)])))
    print(f"divide_reduce_{n}", fhex(np.divide.reduce(x[: min(n, 300)])))
    print(f"add_reduce_stride3_{n}", fhex(np.add.reduce(x[::3])))

# Elementwise float64: all pairs of these values.
fv = np.array([0.0, -0.0, 1.0, -1.5, 0.1, 3.0, 1e308, -1e308, 5e-324,
               2.2250738585072014e-308, math.inf, -math.inf, math.nan, 7.0,
               1.0 / 3.0, 1e-300], dtype=np.float64)
X = np.repeat(fv, len(fv))
Y = np.tile(fv, len(fv))
print("f_x", fhex(X))
print("f_y", fhex(Y))
for name in ("add", "subtract", "multiply", "divide"):
    uf = getattr(np, name)
    with np.errstate(all="ignore"):
        print(f"f_{name}", fhex(uf(X, Y)))
    print(f"f_{name}_flags", flags_of(lambda: uf(X, Y)))
for name in ("equal", "not_equal", "less", "less_equal", "greater", "greater_equal"):
    uf = getattr(np, name)
    print(f"f_{name}", ints(uf(X, Y).astype(np.uint8)))
    print(f"f_{name}_flags", flags_of(lambda: uf(X, Y)))

# Elementwise int64 (wrapping arithmetic): all pairs.
iv = np.array([0, 1, -1, 2, 7, -7, 2**62, 2**63 - 1, -2**63, 12345678901, -3,
               3037000500], dtype=np.int64)
X = np.repeat(iv, len(iv))
Y = np.tile(iv, len(iv))
print("l_x", ints(X))
print("l_y", ints(Y))
for name in ("add", "subtract", "multiply"):
    with np.errstate(all="ignore"):
        print(f"l_{name}", ints(getattr(np, name)(X, Y)))
for name in ("equal", "not_equal", "less", "less_equal", "greater", "greater_equal"):
    print(f"l_{name}", ints(getattr(np, name)(X, Y).astype(np.uint8)))
for name in ("add", "subtract", "multiply"):
    with np.errstate(all="ignore"):
        print(f"l_{name}_reduce", ints(getattr(np, name).reduce(X)))

# Elementwise bool, with bytes other than 0 and 1 (a view of uint8).
bv = np.array([0, 1, 2, 255], dtype=np.uint8)
X = np.repeat(bv, len(bv))
Y = np.tile(bv, len(bv))
print("b_x", ints(X))
print("b_y", ints(Y))
Xb, Yb = X.view(np.bool_), Y.view(np.bool_)
print("b_add", ints(np.add(Xb, Yb).view(np.uint8)))
print("b_multiply", ints(np.multiply(Xb, Yb).view(np.uint8)))
for name in ("equal", "not_equal", "less", "less_equal", "greater", "greater_equal"):
    print(f"b_{name}", ints(getattr(np, name)(Xb, Yb).view(np.uint8)))
# Reductions of bool: logical_or / logical_and use BOOL_logical_or / _and.
for k, arr in enumerate(([0, 0, 0], [0, 2, 0], [1, 1, 1], [1, 0, 1], [0] * 5000 + [3], [1] * 4097)):
    a = np.array(arr, dtype=np.uint8).view(np.bool_)
    print(f"b_or_reduce_{k}", ints([np.logical_or.reduce(a)]))
    print(f"b_and_reduce_{k}", ints([np.logical_and.reduce(a)]))

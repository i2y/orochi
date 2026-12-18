"""The expected strings of numpy_format.tsv: random calls of np.format_float_positional and
np.format_float_scientific under NumPy 2.5.5, one TSV line each: kind bits scientific unique precision
fractional trim sign pad_left pad_right exp_digits min_digits result (-1 for None).

Run: python -I gen_numpy_format.py 4000 > numpy_format.tsv (with NumPy 2.5.5)."""
import random, struct, sys
import numpy as np
rng = random.Random(int(sys.argv[2]) if len(sys.argv) > 2 else 20261219)
N = int(sys.argv[1])
special = [0.0, -0.0, float('inf'), float('-inf'), 0.1, 0.3, 1/3, 2/3, 1.0, 10.0, 100.0, 1e16, 1e-16,
           123456.789, 9.999999, 0.5, 2.5, 1.5, 5e-324, 2.2250738585072014e-308, 1.7976931348623157e308,
           65504.0, 6.1e-05, 3.4028234663852886e38, 1.401298464324817e-45, 999.9999, 0.0001, 1e22, 1e23]
def rbits(kind):
    w = {'f2': 16, 'f4': 32, 'f8': 64}[kind]
    if rng.random() < 0.2:
        v = rng.choice(special)
        t = {'f2': np.float16, 'f4': np.float32, 'f8': np.float64}[kind](v)
        return int(t.view({'f2': np.uint16, 'f4': np.uint32, 'f8': np.uint64}[kind]))
    if rng.random() < 0.3:  # decimal-looking values
        v = round(rng.uniform(-1e6, 1e6), rng.randint(0, 8)) * 10.0 ** rng.randint(-20, 20)
        t = {'f2': np.float16, 'f4': np.float32, 'f8': np.float64}[kind](v)
        return int(t.view({'f2': np.uint16, 'f4': np.uint32, 'f8': np.uint64}[kind]))
    while True:
        b = rng.getrandbits(w)
        t = np.array([b], dtype={'f2': np.uint16, 'f4': np.uint32, 'f8': np.uint64}[kind]).view(kind)[0]
        if not np.isnan(t):
            return b
out = sys.stdout
for i in range(N):
    kind = rng.choice(['f2', 'f4', 'f8', 'f8'])
    bits = rbits(kind)
    x = np.array([bits], dtype={'f2': np.uint16, 'f4': np.uint32, 'f8': np.uint64}[kind]).view(kind)[0]
    sci = rng.random() < 0.5
    unique = rng.random() < 0.6
    precision = None if (unique and rng.random() < 0.5) else rng.randint(0, 25)
    fractional = rng.random() < 0.7
    trim = rng.choice(['k', '.', '0', '-'])
    sign = rng.random() < 0.3
    pad_left = None if rng.random() < 0.7 else rng.randint(0, 12)
    pad_right = None if (sci or rng.random() < 0.7) else rng.randint(0, 12)
    exp_digits = None if (not sci or rng.random() < 0.6) else rng.randint(0, 6)
    min_digits = None if rng.random() < 0.7 else rng.randint(0, 25)
    try:
        if sci:
            r = np.format_float_scientific(x, precision=precision, unique=unique, trim=trim, sign=sign,
                                           pad_left=pad_left, exp_digits=exp_digits, min_digits=min_digits)
        else:
            r = np.format_float_positional(x, precision=precision, unique=unique, fractional=fractional,
                                           trim=trim, sign=sign, pad_left=pad_left, pad_right=pad_right,
                                           min_digits=min_digits)
    except Exception as e:
        continue  # argument validation of the Python layer
    n = lambda v: -1 if v is None else v
    out.write(f"{kind}\t{bits:x}\t{int(sci)}\t{int(unique)}\t{n(precision)}\t{int(fractional)}\t{trim}\t{int(sign)}\t"
              f"{n(pad_left)}\t{n(pad_right)}\t{n(exp_digits)}\t{n(min_digits)}\t{r}\n")

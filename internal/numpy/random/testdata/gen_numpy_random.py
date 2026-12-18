"""The expected values of numpy_random.tsv: the outputs of numpy.random under NumPy 2.5.5,
one TSV line per call: bit generator, seed, method, parameters, kind (i: integers, f: float64
bits in hex, h: float32 bits in hex) and the values.

Run: python -I gen_numpy_random.py > numpy_random.tsv (with NumPy 2.5.5)."""
import struct, sys
import numpy as np
from numpy.random import (Generator, MT19937, PCG64, PCG64DXSM, Philox, SFC64, RandomState,
                          SeedSequence)

# The raw streams of the bit generators, and Generator's methods with scalar parameters,
# which call the C functions once for each value.
N = 40
out = sys.stdout
def f64(a): return " ".join("%016x" % struct.unpack("<Q", struct.pack("<d", float(x)))[0] for x in a)
def f32(a): return " ".join("%08x" % int(x) for x in np.asarray(a, dtype=np.float32).view(np.uint32))
def ints(a): return " ".join(str(int(x)) for x in np.ravel(a))

BGS = {"MT19937": MT19937, "PCG64": PCG64, "PCG64DXSM": PCG64DXSM, "Philox": Philox, "SFC64": SFC64}
for name, cls in BGS.items():
    for seed in (0, 1, 12345, 2**63 + 12345):
        bg = cls(seed)
        out.write(f"{name}\t{seed}\traw\t\ti\t{ints(bg.random_raw(N))}\n")

# (method, params) for Generator; each draws N values with scalar parameters.
CALLS = [
    ("random", ()), ("standard_normal", ()), ("standard_exponential", ()),
    ("standard_gamma", (0.5,)), ("standard_gamma", (1.0,)), ("standard_gamma", (3.7,)),
    ("normal", (1.5, 2.0)), ("uniform", (-3.0, 7.0)), ("exponential", (2.5,)),
    ("gamma", (0.3, 2.0)), ("gamma", (9.0, 0.5)),
    ("beta", (0.5, 0.7)), ("beta", (2.0, 5.0)),
    ("chisquare", (3.0,)), ("f", (5.0, 7.0)),
    ("noncentral_chisquare", (3.0, 0.0)), ("noncentral_chisquare", (3.0, 2.0)), ("noncentral_chisquare", (0.5, 2.0)),
    ("noncentral_f", (5.0, 7.0, 1.5)),
    ("standard_cauchy", ()), ("standard_t", (4.0,)),
    ("vonmises", (0.5, 1e-9)), ("vonmises", (0.5, 2.0)), ("vonmises", (-1.0, 1e7)),
    ("pareto", (3.0,)), ("weibull", (1.5,)), ("power", (2.5,)),
    ("laplace", (0.5, 2.0)), ("gumbel", (0.5, 2.0)), ("logistic", (0.5, 2.0)),
    ("lognormal", (0.2, 0.7)), ("rayleigh", (2.0,)), ("wald", (1.0, 3.0)),
    ("triangular", (-1.0, 0.5, 2.0)),
    ("binomial", (10, 0.3)), ("binomial", (1000, 0.3)), ("binomial", (1000, 0.7)),
    ("negative_binomial", (5.0, 0.4)),
    ("poisson", (3.5,)), ("poisson", (250.0,)),
    ("zipf", (2.5,)), ("geometric", (0.5,)), ("geometric", (0.05,)),
    ("hypergeometric", (15, 25, 8)), ("hypergeometric", (500, 700, 300)),
    ("logseries", (0.5,)), ("logseries", (0.99,)),
    ("integers", (0, 10)), ("integers", (-1000, 1000)), ("integers", (0, 2**62 + 7)),
]
INTS = {"binomial", "negative_binomial", "poisson", "zipf", "geometric", "hypergeometric", "logseries", "integers"}
for name in ("PCG64", "MT19937", "Philox"):
    for seed in (12345,):
        for method, params in CALLS:
            g = Generator(BGS[name](seed))
            v = getattr(g, method)(*params, size=N)
            kind = "i" if method in INTS else "f"
            p = " ".join(repr(x) for x in params)
            out.write(f"{name}\t{seed}\t{method}\t{p}\t{kind}\t{ints(v) if kind == 'i' else f64(v)}\n")

# float32 and the small integer types of Generator, and the legacy RandomState.
for name in ("MT19937", "PCG64", "Philox"):
    for method, params, kw in [
        ("f32:random", (), {}), ("f32:standard_normal", (), {}), ("f32:standard_exponential", (), {}),
        ("f32:standard_gamma", (0.5,), {}), ("f32:standard_gamma", (1.0,), {}), ("f32:standard_gamma", (3.7,), {}),
    ]:
        g = Generator(BGS[name](12345))
        v = getattr(g, method[4:])(*params, size=N, dtype=np.float32)
        out.write(f"{name}\t12345\t{method}\t{' '.join(map(repr, params))}\th\t{f32(v)}\n")
    for dt in ("int8", "int16", "int32", "uint8", "uint16", "uint32", "bool"):
        for lo, hi in ([(0, 2)] if dt == "bool" else [(0, 7), (3, 100), (0, 127) if dt == "int8" else (0, 200)]):
            for endpoint in (False, True):
                if dt == "bool" and endpoint:
                    hi2 = 1
                else:
                    hi2 = hi
                g = Generator(BGS[name](12345))
                v = g.integers(lo, hi2, size=N, dtype=dt, endpoint=endpoint)
                out.write(f"{name}\t12345\t{dt}:integers\t{lo} {hi2} {int(endpoint)}\ti\t{ints(v)}\n")
# The legacy RandomState: MT19937 with legacy seeding, and the legacy distributions.
CALLS = [
    ("random_sample", ()), ("standard_normal", ()), ("normal", (1.5, 2.0)), ("standard_exponential", ()),
    ("exponential", (2.5,)), ("standard_gamma", (0.5,)), ("standard_gamma", (3.7,)), ("gamma", (0.3, 2.0)),
    ("beta", (0.5, 0.7)), ("beta", (2.0, 5.0)), ("chisquare", (3.0,)), ("f", (5.0, 7.0)),
    ("noncentral_chisquare", (3.0, 2.0)), ("noncentral_f", (5.0, 7.0, 1.5)), ("standard_t", (4.0,)),
    ("standard_cauchy", ()), ("pareto", (3.0,)), ("weibull", (1.5,)), ("power", (2.5,)),
    ("lognormal", (0.2, 0.7)), ("rayleigh", (2.0,)), ("wald", (1.0, 3.0)), ("vonmises", (0.5, 2.0)),
    ("binomial", (10, 0.3)), ("binomial", (1000, 0.3)), ("negative_binomial", (5.0, 0.4)),
    ("poisson", (3.5,)), ("poisson", (250.0,)), ("hypergeometric", (15, 25, 8)), ("hypergeometric", (500, 700, 300)),
    ("zipf", (2.5,)), ("geometric", (0.05,)), ("logseries", (0.5,)), ("randint", (0, 10)), ("randint", (-1000, 1000)),
]
INTS = {"binomial", "negative_binomial", "poisson", "hypergeometric", "zipf", "geometric", "logseries", "randint"}
for seed in (0, 12345):
    for method, params in CALLS:
        rs = RandomState(seed)
        v = getattr(rs, method)(*params, size=N)
        kind = "i" if method in INTS else "f"
        out.write(f"MT19937\t{seed}\tlegacy:{method}\t{' '.join(map(repr, params))}\t{kind}\t{ints(v) if kind == 'i' else f64(v)}\n")

# SeedSequence, advance and jumped, multinomial, multivariate_hypergeometric, and the masked
# and 64-bit integer paths.
for ent in (0, 12345, 2**100 + 7, [1, 2, 3], [2**32 - 1, 0, 2**40 + 3, 17]):
    key = ",".join(map(str, ent)) if isinstance(ent, list) else str(ent)
    ss = SeedSequence(ent)
    out.write(f"SS\t{key}\tss:state32\t\ti\t{ints(ss.generate_state(8, np.uint32))}\n")
    out.write(f"SS\t{key}\tss:state64\t\ti\t{ints(ss.generate_state(8, np.uint64))}\n")
    kids = SeedSequence(ent).spawn(3)
    out.write(f"SS\t{key}\tss:spawn\t3\ti\t{ints(np.concatenate([k.generate_state(4, np.uint64) for k in kids]))}\n")
    grand = SeedSequence(ent).spawn(2)[1].spawn(2)
    out.write(f"SS\t{key}\tss:spawn2\t2\ti\t{ints(np.concatenate([k.generate_state(4, np.uint64) for k in grand]))}\n")
for name, cls in (("PCG64", PCG64), ("PCG64DXSM", PCG64DXSM)):
    for delta in (1, 2**64 + 5, 2**127 + 3, 2**128 - 1):
        bg = cls(12345); bg.advance(delta)
        out.write(f"{name}\t12345\tadvance\t{delta}\ti\t{ints(bg.random_raw(5))}\n")
    for j in (1, 3):
        out.write(f"{name}\t12345\tjumped\t{j}\ti\t{ints(cls(12345).jumped(j).random_raw(5))}\n")
for j in (1, 2):
    out.write(f"MT19937\t12345\tjumped\t{j}\ti\t{ints(MT19937(12345).jumped(j).random_raw(5))}\n")
for delta in (1, 2**64 + 5, 2**200 + 9):
    bg = Philox(12345); bg.advance(delta)
    out.write(f"Philox\t12345\tadvance\t{delta}\ti\t{ints(bg.random_raw(5))}\n")
for j in (1, 3):
    out.write(f"Philox\t12345\tjumped\t{j}\ti\t{ints(Philox(12345).jumped(j).random_raw(5))}\n")
for name, cls in (("PCG64", PCG64), ("MT19937", MT19937)):
    g = Generator(cls(12345))
    out.write(f"{name}\t12345\tmultinomial\t100 0.2 0.3 0.5\ti\t{ints(g.multinomial(100, [0.2, 0.3, 0.5], size=12))}\n")
    g = Generator(cls(12345))
    out.write(f"{name}\t12345\tmultinomial\t5000 0.01 0.09 0.4 0.5\ti\t{ints(g.multinomial(5000, [0.01, 0.09, 0.4, 0.5], size=12))}\n")
    for method in ("count", "marginals"):
        g = Generator(cls(12345))
        v = g.multivariate_hypergeometric([10, 20, 30], 25, size=12, method=method)
        out.write(f"{name}\t12345\tmvhg_{method}\t25 10 20 30\ti\t{ints(v)}\n")
    g = Generator(cls(12345))
    out.write(f"{name}\t12345\tu64:integers\t0 18446744073709551616\ti\t{ints(g.integers(0, 2**64, size=40, dtype=np.uint64))}\n")
    g = Generator(cls(12345))
    out.write(f"{name}\t12345\tu64:integers\t0 9223372036854775813\ti\t{ints(g.integers(0, 2**63 + 5, size=40, dtype=np.uint64))}\n")
    g = Generator(cls(12345))
    out.write(f"{name}\t12345\ti64:integers\t-9223372036854775808 9223372036854775807\ti\t{ints(g.integers(-2**63, 2**63 - 1, size=40, dtype=np.int64, endpoint=True))}\n")
rs = RandomState(12345)
out.write(f"MT19937\t12345\tlegacy:multinomial\t100 0.2 0.3 0.5\ti\t{ints(rs.multinomial(100, [0.2, 0.3, 0.5], size=12))}\n")
for dt, hi in (("int64", 2**40), ("uint64", 2**63 + 5), ("uint8", 200), ("int16", 3000), ("uint32", 2**32), ("bool", 2)):
    rs = RandomState(12345)
    out.write(f"MT19937\t12345\tlegacy:randint_{dt}\t0 {hi}\ti\t{ints(rs.randint(0, hi, size=40, dtype=dt))}\n")

"""Write internal/numpy/core/testdata/nditer_cases.expected.

Each case of internal/numpy/core/testdata/nditer_cases.py is run with
np.nditer under NumPy; for each step of the external loop the output has
the inner loop size, the inner strides, the offset of each data pointer
from its operand's data ("buf" when it points into the iterator's buffer),
and the CRC-32 of the inner loop's items of each operand that is read
("-" for one that is not). The step then writes each written operand: a
read-write one gets each item plus one (a reduction counts its visits), a
write-only one the value 1000*step + index. After the last step the output
has the CRC-32 of each written operand's bytes in C order. TestNditer
(nditer_test.go) runs the same cases with NpyIter_AdvancedNew under orochi
and compares.

Run it with the nosimd oracle (NumPy 2.5.5 built without SIMD), from the
repository root:

    env -i PATH=/usr/bin:/bin HOME=$HOME \
        /path/to/nporacle/nosimd/bin/python -I internal/numpy/tools/gen_nditer_expected.py
"""

import os
import zlib

import numpy as np
import numpy._core._multiarray_umath as mu

HERE = os.path.dirname(os.path.abspath(__file__))
TESTDATA = os.path.join(HERE, "..", "core", "testdata")


def tup(v):
    return "(" + ",".join(str(x) for x in v) + ")"


def extent(a):
    """The half-open range of byte offsets from a's data that a covers."""
    lo = hi = 0
    for n, s in zip(a.shape, a.strides):
        if n == 0:
            return 0, 0
        if s > 0:
            hi += s * (n - 1)
        else:
            lo += s * (n - 1)
    return lo, hi + a.itemsize


def run_case(case, out):
    name, ops, flags, op_flags, op_dtypes, op_axes, itershape, buffersize = case
    out.append("case " + name)
    try:
        it = np.nditer(ops, flags=flags, op_flags=op_flags, op_dtypes=op_dtypes,
                       order='K', casting='safe', op_axes=op_axes,
                       itershape=itershape, buffersize=buffersize)
    except Exception as e:
        out.append("error %s: %s" % (type(e).__name__, e))
        return
    nop = len(ops)
    operands = it.operands
    if any(o.dtype != d for o, d in zip(operands, it.dtypes)):
        # The iterator casts an operand, which the translation does not do
        # yet: orochi raises NotImplementedError.
        out.append("needs a cast")
        it.close()
        return
    if any(o is not None and r is not o for o, r in zip(ops, operands)):
        # The iterator made a temporary copy of an operand (overlap or a
        # cast with COPY/UPDATEIFCOPY), which the translation does not do
        # yet: orochi raises NotImplementedError.
        out.append("needs a copy")
        it.close()
        return
    reads = ['readonly' in f or 'readwrite' in f for f in op_flags]
    writes = ['writeonly' in f or 'readwrite' in f for f in op_flags]
    if 'delay_bufalloc' in flags:
        # An allocated operand that is read starts as zeros, which orochi's
        # allocation gives and np.empty does not.
        for i, o in enumerate(ops):
            if o is None and reads[i]:
                operands[i][...] = 0
        it.reset()
    bases = [o.__array_interface__['data'][0] for o in operands]
    out.append("ndim %d itersize %d" % (it.ndim, it.itersize))
    for i, o in enumerate(operands):
        out.append("op %d %s %s %s" % (i, o.dtype.str, tup(o.shape), tup(o.strides)))
    if it.itersize != 0:
        step = 0
        while True:
            v = it.value
            if nop == 1:
                v = (v,)
            size = v[0].shape[0]
            strides = [x.strides[0] for x in v]
            offs = []
            for x, b, o in zip(v, bases, operands):
                off = x.__array_interface__['data'][0] - b
                lo, hi = extent(o)
                offs.append(str(off) if lo <= off < hi else "buf")
            crcs = [str(zlib.crc32(x.tobytes())) if r else "-" for x, r in zip(v, reads)]
            out.append("%d %s (%s) (%s)" % (size, tup(strides), ",".join(offs), ",".join(crcs)))
            for x, r, w in zip(v, reads, writes):
                if not w:
                    continue
                for j in range(size):
                    x[j] = x[j] + 1 if r else 1000 * step + j
            step += 1
            if not it.iternext():
                break
    for i, o in enumerate(operands):
        if writes[i]:
            out.append("final %d %d" % (i, zlib.crc32(o.tobytes())))
    it.close()


def main():
    assert np.__version__ == "2.5.5", np.__version__
    path = os.path.join(TESTDATA, "nditer_cases.py")
    with open(path, encoding="utf-8") as f:
        src = f.read()
    g = {"__name__": "nditer_cases", "mu": mu}
    exec(compile(src, path, "exec"), g)
    out = []
    for case in g["CASES"]:
        run_case(case, out)
    with open(os.path.join(TESTDATA, "nditer_cases.expected"), "w", encoding="utf-8") as f:
        f.write("\n".join(out) + "\n")


if __name__ == "__main__":
    main()

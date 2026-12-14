package vm

import "testing"

// TestFloatParseSameAsCPython checks float(str) against CPython, bit for
// bit: values with up to 15 significant digits and a small power of ten,
// which are converted by one multiplication or division, and those beyond
// (more digits, larger exponents, overflow, subnormals), the forms of
// numbers float() accepts and rejects, and bytes-like arguments.
func TestFloatParseSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import random, struct

def bits(x):
    return struct.pack("<d", x).hex()

def show(s):
    name = "memoryview" if isinstance(s, memoryview) else repr(s)
    try:
        r = float(s)
        print(name, r.hex() if r == r else "nan", bits(r) if r == r else "")
    except Exception as e:
        print(name, type(e).__name__, e)

rng = random.Random(12345)
cases = []
for nd in range(1, 21):
    for _ in range(40):
        digits = "".join(str(rng.randrange(10)) for _ in range(nd)).lstrip("0") or "1"
        for e in (-30, -23, -22, -21, -10, -3, -1, 0, 1, 5, 21, 22, 23, 30):
            cases.append("%se%d" % (digits, e))
        for p in range(0, nd + 1, max(1, nd // 3)):
            cases.append(digits[:p] + "." + digits[p:])
            cases.append("-" + digits[:p] + "." + digits[p:] + "e-5")
for s in cases:
    show(s)
for s in ("0", "0.0", "-0.0", "0e5", "0.000", "00012.500", "1e22", "1e23", "9007199254740993", "9007199254740992.0", "123456789012345", "1234567890123456",
          "0.1", "0.2", "0.3", "0.1e-22", "5e-324", "4.9e-324", "2.5e-324", "1.7976931348623157e308", "1.7976931348623159e308", "1e309", "-1e309", "1e-400",
          "inf", "-inf", "+Infinity", "nan", "-NaN", " 1.5 ", "\t1.5\n", "1_000.5", "1_0e1_0", "1__0", "_1", "1_", "1e", "1e+", ".", "-.", ".5", "5.", "+.5e1", "1.5.5",
          "", " ", "1 2", "0x10", "1,5", "١٢٣.٥", "１２３", "1e5000", "1.0000000000000002", "0.30000000000000004", "123e-2", "123456789e-9",
          "999999999999999e22", "999999999999999e-22", "1000000000000000e22", "4503599627370497e-1", "3.141592653589793"):
    show(s)
for b in (b"1.5", b" 2.25 ", b"1e3", b"bad", b"", bytearray(b"3.75"), memoryview(b"4.5"), b"1_0.5"):
    show(b)
for o in (None, [1], 1j):
    try:
        print(float(o))
    except Exception as e:
        print(type(e).__name__, e)
class S(str): pass
show(S("2.5"))
total = 0.0
for k in range(3000):
    total += float("%d.%d" % (k, k * 7 % 1000)) + float(str(k) + "e-3")
print(total.hex())
`)
}

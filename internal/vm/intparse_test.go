package vm

import "testing"

// TestIntParseSameAsCPython checks int(str) against CPython around the
// widths at which the digits are accumulated in a machine word (18 decimal
// digits) and the cases that take the general code: underscores, signs,
// whitespace, other bases and prefixes, non-ASCII digits, errors, and the
// values that do not fit 64 bits.
func TestIntParseSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def show(f):
    try:
        r = f()
        print(repr(r), type(r).__name__)
    except Exception as e:
        print(type(e).__name__, e)

for n in range(1, 24):
    for d in ("9", "1", "0", "5"):
        s = d * n
        show(lambda: int(s))
        show(lambda: int("-" + s))
        show(lambda: int("+" + s))
        show(lambda: int(" " + s + " \n"))
        show(lambda: int(s.encode()))
        show(lambda: int(bytearray(s.encode())))
for s in ("0", "00", "007", "0" * 30, "0" * 18 + "1", "1" + "0" * 17, "1" + "0" * 18, "999999999999999999", "1000000000000000000",
          "9223372036854775807", "9223372036854775808", "-9223372036854775808", "-9223372036854775809", "123456789012345678901234567890"):
    show(lambda: int(s))
for s in ("1_000", "1_0", "1__0", "_1", "1_", "1_2_3_4_5_6_7_8_9_0_1_2_3_4_5_6", "-1_000", " 1_000 ", "0_0", "00_1", "1_" + "0" * 17, "12_34"):
    show(lambda: int(s))
for s in ("", " ", "-", "+", "--1", "1-", "1 2", "1.0", "1e3", "0x10", "١٢٣", "１２３", "1\x00", "abc", "12a", "a12", "1_a"):
    show(lambda: int(s))
for base in (0, 2, 3, 7, 8, 10, 16, 20, 36):
    for s in ("10", "77", "zz", "0b101", "0o17", "0xff", "0XFF", "1_0", "-10", "11111111111111111111", "12345678901234567890", "z" * 14):
        show(lambda: int(s, base))
show(lambda: int("12", 1))
show(lambda: int("12", 37))
show(lambda: int(12, 10))
show(lambda: int("12", "10"))
show(lambda: int("12", base=10))
show(lambda: int(x="12"))

# int of a str subclass and of objects with __int__, __index__, __trunc__
class S(str): pass
show(lambda: int(S("12345")))
class I:
    def __int__(self): return 7
class X:
    def __index__(self): return 8
show(lambda: int(I()))
show(lambda: int(X()))
show(lambda: int(S("1_2")))

# a loop that parses many
total = 0
for k in range(2000):
    total += int(str(k * 7919)) + int("%d" % (k * 31))
print(total)
`)
}

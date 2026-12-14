package vm

import "testing"

// TestStrEqualitySameAsCPython checks == and != of strs (COMPARE_OP_STR):
// the same object, equal strs that are different objects, strs that differ
// at any position and length (the comparison loads two overlapping words
// for lengths 8 to 16, halves of 4 to 7, and so on), the three kinds, the
// computed and the uncomputed hashes, constant operands, fused branches,
// and the operands that must not take the fast path: subclasses, overrides
// on either side, and objects of other types.
func TestStrEqualitySameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys

def mk(s):
    # a new object, whatever the interning of constants does
    return "".join(list(s))

# every length from 0 to 40, a difference at every position
bad = 0
for n in range(0, 41):
    base = "".join(chr(97 + (i * 7 + n) % 26) for i in range(n))
    a = mk(base)
    b = mk(base)
    if not (a == b and not (a != b)) or (a is b and n > 1):
        bad += 1
        print("equal fails", n)
    for pos in range(n):
        other = base[:pos] + ("Z" if base[pos] != "Z" else "Y") + base[pos + 1:]
        c = mk(other)
        if a == c or not (a != c) or c == a or not (c != a):
            bad += 1
            print("differ fails", n, pos)
    # other length
    if a == mk(base + "x") or not (a != mk(base + "x")) or (n and a == mk(base[1:])):
        bad += 1
        print("length fails", n)
print("lengths", bad)

# kinds: a latin-1 str, a 2-byte and a 4-byte one are never equal to the ascii one
for n in (1, 2, 3, 5, 8, 9, 16, 17):
    asc = mk("a" * n)
    l1 = mk("\xe9" * n)
    u2 = mk("€" * n)
    u4 = mk("\U0001f600" * n)
    for x in (asc, l1, u2, u4):
        for y in (asc, l1, u2, u4):
            same = x is y or (x[0] == y[0])
            if (x == y) != same or (x != y) == same:
                print("kinds fail", n, repr(x[0]), repr(y[0]))
    print(n, mk("\xe9" * n) == l1, mk("€" * n) == u2, mk("\U0001f600" * n) == u4, l1 == u2)

# the same bytes of another kind (little-endian code units)
print(mk("\x00\x01") == mk("\u0100"), mk("\x00\x01") != mk("\u0100"), mk("\u0100") == mk("\x00\x01"))
print(mk("\x00\x00\x01\x00") == mk("\U00010000"), mk("\x00\x00\x01\x00") != mk("\U00010000"))
print(mk("\x00\x01\x00\x00\x00\x01\x00\x00") == mk("\u0100\u0100\u0100\u0100"), mk("\x00\x01\x00\x00\x00\x01\x00\x00") == mk("\U00000100\U00000100"))

# the same length in bytes, a different length in characters and kinds
print(mk("\xe9\xe9") == mk("€"), mk("ab") == mk("€"), mk("€€") == mk("\U0001f600"))
print("\ud800" == mk("\ud800"), "\ud800" == "\udc00", mk("𐀀") == "\U00010000")

# hashes computed and not: the result does not depend on it
x, y, z = mk("hello world!"), mk("hello world!"), mk("hello world?")
r1 = (x == y, x == z)
hash(x); hash(z)
r2 = (x == y, x == z)
hash(y)
r3 = (x == y, x == z, y == z, x != y, x != z)
print(r1, r2, r3)

# constants and fused branches
def f(s):
    out = []
    if s == "get": out.append(1)
    if s != "put": out.append(2)
    if "post" == s: out.append(3)
    elif s == "": out.append(4)
    out.append(s == "delete")
    out.append(s != "delete")
    out.append(s == "longer constant string over sixteen")
    return out
for s in ("get", "put", "post", "", "delete", mk("get"), mk("longer constant string over sixteen"), "x" * 3):
    print(repr(s), f(s))

# chains and containers
a, b, c = mk("abc"), mk("abc"), mk("abc")
print(a == b == c, a == b != c, a != b == c, [a] == [b], (a, 1) == (b, 1), {a: 1} == {b: 1})

# subclasses: the exact-type shortcut must not apply
class S(str):
    pass
class Eq(str):
    def __eq__(self, o): return True
    __hash__ = str.__hash__
class Ne(str):
    def __ne__(self, o): return True
    __hash__ = str.__hash__
class Rev(str):
    def __eq__(self, o):
        print("Rev.__eq__", repr(o)); return NotImplemented
    __hash__ = str.__hash__
plain = mk("abc")
for left, right in ((plain, S("abc")), (S("abc"), plain), (S("abc"), S("abd")), (plain, Eq("zzz")), (Eq("zzz"), plain),
                    (plain, Ne("abc")), (Ne("abc"), plain), (plain, Rev("abc")), (Rev("abc"), plain), (plain, Rev("abd"))):
    print(type(left).__name__, type(right).__name__, left == right, left != right)

# other types
for o in (1, 1.0, None, b"abc", ("a",), ["a"], object(), NotImplemented, ...):
    print(type(o).__name__, plain == o, plain != o, o == plain, o != plain)

class W:
    def __eq__(self, o): return "w"
    def __ne__(self, o): return "n"
print(plain == W(), plain != W(), W() == plain, W() != plain)

# the fused compare in loops over many strs, with a non-bool result in the middle
items = [mk("a"), mk("b"), W(), mk("a"), Eq("q"), mk("abcdefghijklmnopqrs")]
cnt = 0
for it in items:
    if it == "a":
        cnt += 1
    if it != "b":
        cnt += 10
print(cnt)

# a compare that raises through __eq__
class Boom(str):
    def __eq__(self, o): raise RuntimeError("boom")
    __hash__ = str.__hash__
try:
    plain == Boom("abc")
except RuntimeError as e:
    print("RuntimeError", e)
try:
    if Boom("x") != "x":
        pass
except RuntimeError as e:
    print("RuntimeError2", e)
`)
}

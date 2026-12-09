# Arithmetic, comparisons, strings and containers.
print(1 + 2, 7 - 10, 6 * 7, 7 / 2, 7 // 2, -7 // 2, 7 % 3, -7 % 3, 2 ** 10, 2 ** -1)
print(10 ** 30 + 1, -(2 ** 63), (2 ** 64) // 3, divmod(17, 5), divmod(-17, 5))
print(1 < 2 < 3, 1 < 2 > 3, 1 == 1.0, 0.1 + 0.2, 1e300 * 1e10, -0.0)
print(3 & 5, 3 | 5, 3 ^ 5, ~5, 1 << 70, (1 << 70) >> 68)
x = 5
x += 3; x -= 1; x *= 2; x //= 3; x **= 2; x %= 7
print(x)
s = "hello"
print(s + " world", s * 2, s[1], s[-1], s[1:4], s[::-1], len(s), "ell" in s)
print(s.upper(), s.replace("l", "L"), s.split("l"), "-".join(["a", "b", "c"]))
lst = [3, 1, 2]
lst.append(5)
lst.extend([9, 0])
lst.sort()
print(lst, lst[1:3], lst[::2], sorted(lst, reverse=True), min(lst), max(lst), sum(lst))
d = {"a": 1, "b": 2}
d["c"] = 3
del d["a"]
print(d, list(d.keys()), list(d.values()), list(d.items()), d.get("z", 42), "b" in d)
t = (1, 2, 3)
a, b, c = t
print(a, b, c, t + (4,), t * 2, t.index(2), t.count(3))
st = {1, 2, 3}
st.add(4)
print(sorted(st | {5}), sorted(st & {2, 3, 9}), sorted(st - {1}), 2 in st)
first, *rest = [1, 2, 3, 4]
*init, last = "abcd"
print(first, rest, init, last)
print([i * i for i in range(10) if i % 2], {k: v for k, v in zip("abc", range(3))}, {c for c in "hello"} == set("helo"))
print(list(range(5)), list(range(2, 10, 3)), list(range(10, 0, -3)), list(reversed([1, 2, 3])))
print(list(enumerate("ab", 1)), list(zip([1, 2], "xy")), list(map(abs, [-1, 2, -3])), list(filter(None, [0, 1, 2, "", "a"])))
print(abs(-3), round(2.5), round(3.14159, 2), int("42"), float("1.5"), str(12), repr("a'b"), bool([]), bool([0]))
print(chr(65), ord("a"), hex(255), oct(8), bin(5), format(3.14159, ".2f"), f"{x!r:>5}|{s:^9}|{3.5:+.1f}")
print(isinstance(1, int), isinstance(True, int), issubclass(bool, int), type(1.0).__name__, callable(len))
print(any([0, 1]), all([1, 0]), all([]), any([]))
n = None
print(n is None, n is not None, not n)
w = (y := 10) + y
print(w, y)

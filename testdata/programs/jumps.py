# Conditions that jump (codegen_jump_if): the truth of each operand is
# taken once, chained comparisons keep their operands and their values,
# and "is" with a literal warns.


class Loud:
    def __init__(self, v, name):
        self.v, self.name = v, name

    def __bool__(self):
        print("bool", self.name)
        return bool(self.v)

    def __repr__(self):
        return "Loud(%r)" % self.name


class Cmp:
    def __init__(self, r, name):
        self.r, self.name = r, name

    def __lt__(self, o):
        print("lt", self.name)
        return self.r

    def __gt__(self, o):
        print("gt", self.name)
        return self.r


a, b, c = Loud(0, "a"), Loud(1, "b"), Loud(1, "c")

if a and b:
    print("and: yes")
else:
    print("and: no")
if a or b:
    print("or: yes")
if not (a or b):
    print("not or: yes")
else:
    print("not or: no")
if (a and b) or c:
    print("mixed: yes")
if a and b or not c:
    print("mixed2: yes")
else:
    print("mixed2: no")
if (b if a else c):
    print("ifexp: yes")
if not (b if c else a):
    print("not ifexp: yes")
else:
    print("not ifexp: no")
print(1 if a and b else 2)
print(1 if a or c else 2)
while a and b:
    break
else:
    print("while: else")
print([x for x in (a, b) if x and c])
assert b and c
try:
    assert a or (b and a), "message"
except AssertionError as e:
    print("assert:", e)


def f(x, y):
    if x and y:
        return "both"
    elif x or y:
        return "one"
    return "none"


print(f(a, b), f(b, c), f(a, Loud(0, "z")))

lo, hi = Cmp(Loud(1, "lo"), "lo"), Cmp(Loud(0, "hi"), "hi")
print(lo < 1 < 2)
print(hi < 1 < 2)
print(lo < 1 > hi)
r = hi < 1 < 2
print(type(r).__name__, r)
if lo < 1 < 2:
    print("chain: yes")
if hi < 1 < 2:
    print("chain: yes")
else:
    print("chain: no")
if not (hi < 1 < 2):
    print("not chain: yes")
if not (lo < 1 < 2):
    print("not chain: yes")
else:
    print("not chain: no")
x = 5
print(0 < x < 9, 0 < x > 9, 0 < x < 9 < 10, 1 < 2 < 3 < 4 < 0)
print([i for i in range(6) if 1 < i < 4])
print(1 if 0 < x < 9 else 2)


def chain_order():
    def v(n):
        print("eval", n)
        return n
    return v(1) < v(2) < v(0) < v(3)


print(chain_order())


def gen_cond(n):
    for i in range(n):
        if 0 < i < 3 and i != 2:
            yield i


print(list(gen_cond(5)))

y = 2
print(y is 2, y is not 3, () is (), y is None, y is ...)
match y:
    case 2 if y and not a:
        print("match guard")

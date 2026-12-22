"""Operators of instances: calls of the special methods."""


class Vec:
    __slots__ = ("x", "y")

    def __init__(self, x: float, y: float) -> None:
        self.x = x
        self.y = y

    def __add__(self, other: "Vec") -> "Vec":
        return Vec(self.x + other.x, self.y + other.y)

    def __sub__(self, other: "Vec") -> "Vec":
        return Vec(self.x - other.x, self.y - other.y)

    def __mul__(self, k: float) -> "Vec":
        return Vec(self.x * k, self.y * k)

    def __rmul__(self, k: float) -> "Vec":
        return self * k

    def __truediv__(self, k: float):
        if k == 0.0:
            return NotImplemented
        return Vec(self.x / k, self.y / k)

    def __neg__(self) -> "Vec":
        return Vec(-self.x, -self.y)

    def __eq__(self, other) -> bool:
        return isinstance(other, Vec) and self.x == other.x and self.y == other.y

    def __lt__(self, other: "Vec") -> bool:
        return self.x < other.x

    def __ge__(self, other: "Vec") -> bool:
        return not self < other

    def dot(self, other: "Vec") -> float:
        return self.x * other.x + self.y * other.y


# Its operators go first when it is on the right of a Vec.
class Near(Vec):
    __slots__ = ("by",)

    def __init__(self, x: float, y: float, by: float) -> None:
        super().__init__(x, y)
        self.by = by

    def __add__(self, other: Vec) -> Vec:
        return Vec(self.x + other.x + self.by, self.y + other.y)

    def __radd__(self, other: Vec) -> Vec:
        return Vec(other.x + self.x - self.by, other.y + self.y)

    def __eq__(self, other) -> bool:
        return isinstance(other, Vec) and abs(self.x - other.x) <= self.by


# Operators that return whatever the object holds, NotImplemented too.
class Any:
    def __init__(self, r) -> None:
        self.r = r

    def __add__(self, other):
        return self.r

    def __radd__(self, other):
        return self.r

    def __mul__(self, other):
        return self.r

    def __eq__(self, other):
        return self.r

    def __lt__(self, other):
        return self.r

    def __gt__(self, other):
        return self.r

    def __neg__(self):
        return self.r


class Bits:
    def __init__(self, n: int) -> None:
        self.n = n

    def __and__(self, k: int) -> int:
        return self.n & k

    def __or__(self, k: int) -> int:
        return self.n | k

    def __xor__(self, k: int) -> int:
        return self.n ^ k

    def __lshift__(self, k: int) -> int:
        return self.n << k

    def __rshift__(self, k: int) -> int:
        return self.n >> k

    def __mod__(self, k: int) -> int:
        return self.n % k

    def __floordiv__(self, k: int) -> int:
        return self.n // k

    def __invert__(self) -> int:
        return ~self.n

    def __rsub__(self, k: int) -> int:
        return k - self.n

    def __rmul__(self, k):
        return "times"

    def __ne__(self, k: object) -> bool:
        return not k == self.n

    def __le__(self, k: int) -> bool:
        return self.n <= k


# Recursion through operators.
class Deep:
    def __add__(self, n: int) -> int:
        if n <= 0:
            return 0
        return (self + (n - 1)) + 1

    def __eq__(self, n: int) -> bool:
        if n <= 0:
            return True
        return self == n - 1

    def __rmul__(self, n: int) -> int:
        if n <= 0:
            return 0
        return 1 + self.step(n)

    def step(self, n: int) -> int:
        return (n - 1) * self


def vec_add(a: Vec, b: Vec) -> Vec:
    return a + b


def vec_sub(a: Vec, b: Vec) -> Vec:
    return a - b


def vec_scale(a: Vec, k: float) -> Vec:
    return a * k


def vec_scaled(a: Vec) -> Vec:
    return 2.0 * a


def vec_div(a: Vec, k: float) -> Vec:
    return a / k


def vec_neg(a: Vec) -> Vec:
    return -a


def vec_eq(a: Vec, b) -> bool:
    return a == b


def vec_cmp(a: Vec, b: Vec) -> int:
    n = 0
    if a == b:
        n += 1
    if a < b:
        n += 2
    if a >= b:
        n += 4
    return n


def vec_mixed(a: Vec, b: Vec, k: float) -> float:
    c = (a + b * k - a * 0.5) * k + -b
    return c.dot(a - b)


def vec_walk(n: int) -> float:
    p = Vec(1.0, 0.0)
    v = Vec(0.0, 0.1)
    met = 0
    for i in range(n):
        v = v - p * 0.01
        q = p + v
        if q == v + p:
            met += 1
        p = q
    return p.dot(p) + met


def any_add(a: Any, b):
    return a + b


def any_mul(a: Any, b):
    return a * b


def any_neg(a: Any):
    return -a


def any_eq(a: Any, b):
    return a == b


def any_lt(a: Any, b):
    return a < b


def int_add_any(a: Any):
    return 1 + a


def float_lt_any(a: Any):
    return 1.5 < a


def str_add_any(a: Any):
    return "s" + a


def none_eq_any(a: Any):
    return None == a


def float_mul_bits(a: "Bits"):
    return 2.5 * a


def list_add_any(a: Any):
    return [1] + a


def bits(a: Bits, k: int) -> int:
    return ((a & k) + (a | k) + (a ^ k) + (a << 3) + (a >> 1) + (a % 7) + (a // 3)) * ~a - (100 - a)


def bits_cmp(a: Bits, k: int) -> bool:
    return a != k and a <= k


def deep_add(d: Deep, n: int) -> int:
    return d + n


def deep_eq(d: Deep, n: int) -> bool:
    return d == n


def deep_mul(d: Deep, n: int) -> int:
    return n * d


def tried(a: Vec, b: Vec) -> int:
    kept = 5
    try:
        c = a + b
    except AttributeError:
        return kept
    return kept + 1

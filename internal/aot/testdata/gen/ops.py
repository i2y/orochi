"""One operation per function, for each accepted combination of operand
types (i int, f float, b bool): the binary, in-place, unary, comparison and
identity operations of the picker's table (internal/aot/ops.go)."""


def add_ii(a: int, b: int) -> int:
    return a + b


def add_if(a: int, b: float) -> float:
    return a + b


def add_fi(a: float, b: int) -> float:
    return a + b


def add_ff(a: float, b: float) -> float:
    return a + b


def add_bi(a: bool, b: int) -> int:
    return a + b


def add_ib(a: int, b: bool) -> int:
    return a + b


def add_bb(a: bool, b: bool) -> int:
    return a + b


def add_bf(a: bool, b: float) -> float:
    return a + b


def add_fb(a: float, b: bool) -> float:
    return a + b


def sub_ii(a: int, b: int) -> int:
    return a - b


def sub_if(a: int, b: float) -> float:
    return a - b


def sub_fi(a: float, b: int) -> float:
    return a - b


def sub_ff(a: float, b: float) -> float:
    return a - b


def sub_bi(a: bool, b: int) -> int:
    return a - b


def sub_ib(a: int, b: bool) -> int:
    return a - b


def sub_bb(a: bool, b: bool) -> int:
    return a - b


def sub_bf(a: bool, b: float) -> float:
    return a - b


def sub_fb(a: float, b: bool) -> float:
    return a - b


def mul_ii(a: int, b: int) -> int:
    return a * b


def mul_if(a: int, b: float) -> float:
    return a * b


def mul_fi(a: float, b: int) -> float:
    return a * b


def mul_ff(a: float, b: float) -> float:
    return a * b


def mul_bi(a: bool, b: int) -> int:
    return a * b


def mul_ib(a: int, b: bool) -> int:
    return a * b


def mul_bb(a: bool, b: bool) -> int:
    return a * b


def mul_bf(a: bool, b: float) -> float:
    return a * b


def mul_fb(a: float, b: bool) -> float:
    return a * b


def truediv_ii(a: int, b: int) -> float:
    return a / b


def truediv_if(a: int, b: float) -> float:
    return a / b


def truediv_fi(a: float, b: int) -> float:
    return a / b


def truediv_ff(a: float, b: float) -> float:
    return a / b


def truediv_bi(a: bool, b: int) -> float:
    return a / b


def truediv_ib(a: int, b: bool) -> float:
    return a / b


def truediv_bb(a: bool, b: bool) -> float:
    return a / b


def truediv_bf(a: bool, b: float) -> float:
    return a / b


def truediv_fb(a: float, b: bool) -> float:
    return a / b


def floordiv_ii(a: int, b: int) -> int:
    return a // b


def floordiv_if(a: int, b: float) -> float:
    return a // b


def floordiv_fi(a: float, b: int) -> float:
    return a // b


def floordiv_ff(a: float, b: float) -> float:
    return a // b


def floordiv_bi(a: bool, b: int) -> int:
    return a // b


def floordiv_ib(a: int, b: bool) -> int:
    return a // b


def floordiv_bb(a: bool, b: bool) -> int:
    return a // b


def floordiv_bf(a: bool, b: float) -> float:
    return a // b


def floordiv_fb(a: float, b: bool) -> float:
    return a // b


def mod_ii(a: int, b: int) -> int:
    return a % b


def mod_if(a: int, b: float) -> float:
    return a % b


def mod_fi(a: float, b: int) -> float:
    return a % b


def mod_ff(a: float, b: float) -> float:
    return a % b


def mod_bi(a: bool, b: int) -> int:
    return a % b


def mod_ib(a: int, b: bool) -> int:
    return a % b


def mod_bb(a: bool, b: bool) -> int:
    return a % b


def mod_bf(a: bool, b: float) -> float:
    return a % b


def mod_fb(a: float, b: bool) -> float:
    return a % b


def pow_ii(a: int, b: int) -> int:
    return a ** b


def pow_if(a: int, b: float) -> float:
    return a ** b


def pow_fi(a: float, b: int) -> float:
    return a ** b


def pow_ff(a: float, b: float) -> float:
    return a ** b


def pow_bi(a: bool, b: int) -> int:
    return a ** b


def pow_ib(a: int, b: bool) -> int:
    return a ** b


def pow_bb(a: bool, b: bool) -> int:
    return a ** b


def pow_bf(a: bool, b: float) -> float:
    return a ** b


def pow_fb(a: float, b: bool) -> float:
    return a ** b


def iadd_ii(a: int, b: int) -> int:
    x = a
    x += b
    return x


def iadd_fi(a: float, b: int) -> float:
    x = a
    x += b
    return x


def iadd_ff(a: float, b: float) -> float:
    x = a
    x += b
    return x


def iadd_ib(a: int, b: bool) -> int:
    x = a
    x += b
    return x


def iadd_fb(a: float, b: bool) -> float:
    x = a
    x += b
    return x


def isub_ii(a: int, b: int) -> int:
    x = a
    x -= b
    return x


def isub_fi(a: float, b: int) -> float:
    x = a
    x -= b
    return x


def isub_ff(a: float, b: float) -> float:
    x = a
    x -= b
    return x


def isub_ib(a: int, b: bool) -> int:
    x = a
    x -= b
    return x


def isub_fb(a: float, b: bool) -> float:
    x = a
    x -= b
    return x


def imul_ii(a: int, b: int) -> int:
    x = a
    x *= b
    return x


def imul_fi(a: float, b: int) -> float:
    x = a
    x *= b
    return x


def imul_ff(a: float, b: float) -> float:
    x = a
    x *= b
    return x


def imul_ib(a: int, b: bool) -> int:
    x = a
    x *= b
    return x


def imul_fb(a: float, b: bool) -> float:
    x = a
    x *= b
    return x


def itruediv_fi(a: float, b: int) -> float:
    x = a
    x /= b
    return x


def itruediv_ff(a: float, b: float) -> float:
    x = a
    x /= b
    return x


def itruediv_fb(a: float, b: bool) -> float:
    x = a
    x /= b
    return x


def ifloordiv_ii(a: int, b: int) -> int:
    x = a
    x //= b
    return x


def ifloordiv_fi(a: float, b: int) -> float:
    x = a
    x //= b
    return x


def ifloordiv_ff(a: float, b: float) -> float:
    x = a
    x //= b
    return x


def ifloordiv_ib(a: int, b: bool) -> int:
    x = a
    x //= b
    return x


def ifloordiv_fb(a: float, b: bool) -> float:
    x = a
    x //= b
    return x


def imod_ii(a: int, b: int) -> int:
    x = a
    x %= b
    return x


def imod_fi(a: float, b: int) -> float:
    x = a
    x %= b
    return x


def imod_ff(a: float, b: float) -> float:
    x = a
    x %= b
    return x


def imod_ib(a: int, b: bool) -> int:
    x = a
    x %= b
    return x


def imod_fb(a: float, b: bool) -> float:
    x = a
    x %= b
    return x


def ipow_ii(a: int, b: int) -> int:
    x = a
    x **= b
    return x


def ipow_fi(a: float, b: int) -> float:
    x = a
    x **= b
    return x


def ipow_ff(a: float, b: float) -> float:
    x = a
    x **= b
    return x


def ipow_ib(a: int, b: bool) -> int:
    x = a
    x **= b
    return x


def ipow_fb(a: float, b: bool) -> float:
    x = a
    x **= b
    return x


def lshift_ii(a: int, b: int) -> int:
    return a << b


def lshift_bi(a: bool, b: int) -> int:
    return a << b


def lshift_ib(a: int, b: bool) -> int:
    return a << b


def lshift_bb(a: bool, b: bool) -> int:
    return a << b


def ilshift_ii(a: int, b: int) -> int:
    x = a
    x <<= b
    return x


def rshift_ii(a: int, b: int) -> int:
    return a >> b


def rshift_bi(a: bool, b: int) -> int:
    return a >> b


def rshift_ib(a: int, b: bool) -> int:
    return a >> b


def rshift_bb(a: bool, b: bool) -> int:
    return a >> b


def irshift_ii(a: int, b: int) -> int:
    x = a
    x >>= b
    return x


def band_ii(a: int, b: int) -> int:
    return a & b


def band_bi(a: bool, b: int) -> int:
    return a & b


def band_ib(a: int, b: bool) -> int:
    return a & b


def band_bb(a: bool, b: bool) -> bool:
    return a & b


def iband_ii(a: int, b: int) -> int:
    x = a
    x &= b
    return x


def iband_bb(a: bool, b: bool) -> bool:
    x = a
    x &= b
    return x


def bor_ii(a: int, b: int) -> int:
    return a | b


def bor_bi(a: bool, b: int) -> int:
    return a | b


def bor_ib(a: int, b: bool) -> int:
    return a | b


def bor_bb(a: bool, b: bool) -> bool:
    return a | b


def ibor_ii(a: int, b: int) -> int:
    x = a
    x |= b
    return x


def ibor_bb(a: bool, b: bool) -> bool:
    x = a
    x |= b
    return x


def bxor_ii(a: int, b: int) -> int:
    return a ^ b


def bxor_bi(a: bool, b: int) -> int:
    return a ^ b


def bxor_ib(a: int, b: bool) -> int:
    return a ^ b


def bxor_bb(a: bool, b: bool) -> bool:
    return a ^ b


def ibxor_ii(a: int, b: int) -> int:
    x = a
    x ^= b
    return x


def ibxor_bb(a: bool, b: bool) -> bool:
    x = a
    x ^= b
    return x


def neg_i(a: int) -> int:
    return -a


def pos_i(a: int) -> int:
    return +a


def not_i(a: int) -> bool:
    return not a


def neg_f(a: float) -> float:
    return -a


def pos_f(a: float) -> float:
    return +a


def not_f(a: float) -> bool:
    return not a


def neg_b(a: bool) -> int:
    return -a


def pos_b(a: bool) -> int:
    return +a


def not_b(a: bool) -> bool:
    return not a


def inv_i(a: int) -> int:
    return ~a


def not_none(a: int) -> bool:
    n = None
    return not n


def lt_ii(a: int, b: int) -> bool:
    return a < b


def lt_if(a: int, b: float) -> bool:
    return a < b


def lt_fi(a: float, b: int) -> bool:
    return a < b


def lt_ff(a: float, b: float) -> bool:
    return a < b


def lt_bi(a: bool, b: int) -> bool:
    return a < b


def lt_ib(a: int, b: bool) -> bool:
    return a < b


def lt_bb(a: bool, b: bool) -> bool:
    return a < b


def lt_bf(a: bool, b: float) -> bool:
    return a < b


def lt_fb(a: float, b: bool) -> bool:
    return a < b


def le_ii(a: int, b: int) -> bool:
    return a <= b


def le_if(a: int, b: float) -> bool:
    return a <= b


def le_fi(a: float, b: int) -> bool:
    return a <= b


def le_ff(a: float, b: float) -> bool:
    return a <= b


def le_bi(a: bool, b: int) -> bool:
    return a <= b


def le_ib(a: int, b: bool) -> bool:
    return a <= b


def le_bb(a: bool, b: bool) -> bool:
    return a <= b


def le_bf(a: bool, b: float) -> bool:
    return a <= b


def le_fb(a: float, b: bool) -> bool:
    return a <= b


def gt_ii(a: int, b: int) -> bool:
    return a > b


def gt_if(a: int, b: float) -> bool:
    return a > b


def gt_fi(a: float, b: int) -> bool:
    return a > b


def gt_ff(a: float, b: float) -> bool:
    return a > b


def gt_bi(a: bool, b: int) -> bool:
    return a > b


def gt_ib(a: int, b: bool) -> bool:
    return a > b


def gt_bb(a: bool, b: bool) -> bool:
    return a > b


def gt_bf(a: bool, b: float) -> bool:
    return a > b


def gt_fb(a: float, b: bool) -> bool:
    return a > b


def ge_ii(a: int, b: int) -> bool:
    return a >= b


def ge_if(a: int, b: float) -> bool:
    return a >= b


def ge_fi(a: float, b: int) -> bool:
    return a >= b


def ge_ff(a: float, b: float) -> bool:
    return a >= b


def ge_bi(a: bool, b: int) -> bool:
    return a >= b


def ge_ib(a: int, b: bool) -> bool:
    return a >= b


def ge_bb(a: bool, b: bool) -> bool:
    return a >= b


def ge_bf(a: bool, b: float) -> bool:
    return a >= b


def ge_fb(a: float, b: bool) -> bool:
    return a >= b


def eq_ii(a: int, b: int) -> bool:
    return a == b


def eq_if(a: int, b: float) -> bool:
    return a == b


def eq_fi(a: float, b: int) -> bool:
    return a == b


def eq_ff(a: float, b: float) -> bool:
    return a == b


def eq_bi(a: bool, b: int) -> bool:
    return a == b


def eq_ib(a: int, b: bool) -> bool:
    return a == b


def eq_bb(a: bool, b: bool) -> bool:
    return a == b


def eq_bf(a: bool, b: float) -> bool:
    return a == b


def eq_fb(a: float, b: bool) -> bool:
    return a == b


def ne_ii(a: int, b: int) -> bool:
    return a != b


def ne_if(a: int, b: float) -> bool:
    return a != b


def ne_fi(a: float, b: int) -> bool:
    return a != b


def ne_ff(a: float, b: float) -> bool:
    return a != b


def ne_bi(a: bool, b: int) -> bool:
    return a != b


def ne_ib(a: int, b: bool) -> bool:
    return a != b


def ne_bb(a: bool, b: bool) -> bool:
    return a != b


def ne_bf(a: bool, b: float) -> bool:
    return a != b


def ne_fb(a: float, b: bool) -> bool:
    return a != b


def eq_none_i(a: int) -> bool:
    n = None
    return n == a


def eq_i_none(a: int) -> bool:
    n = None
    return a == n


def eq_none_f(a: float) -> bool:
    n = None
    return n == a


def eq_f_none(a: float) -> bool:
    n = None
    return a == n


def eq_none_b(a: bool) -> bool:
    n = None
    return n == a


def eq_b_none(a: bool) -> bool:
    n = None
    return a == n


def eq_none_none(a: int) -> bool:
    n = None
    m = None
    return n == m


def ne_none_i(a: int) -> bool:
    n = None
    return n != a


def ne_i_none(a: int) -> bool:
    n = None
    return a != n


def ne_none_f(a: float) -> bool:
    n = None
    return n != a


def ne_f_none(a: float) -> bool:
    n = None
    return a != n


def ne_none_b(a: bool) -> bool:
    n = None
    return n != a


def ne_b_none(a: bool) -> bool:
    n = None
    return a != n


def ne_none_none(a: int) -> bool:
    n = None
    m = None
    return n != m


def is_bb(a: bool, b: bool) -> bool:
    return a is b


def is_i_none(a: int) -> bool:
    return a is None


def is_none_i(a: int) -> bool:
    n = None
    return n is a


def is_f_none(a: float) -> bool:
    return a is None


def is_none_f(a: float) -> bool:
    n = None
    return n is a


def is_b_none(a: bool) -> bool:
    return a is None


def is_none_b(a: bool) -> bool:
    n = None
    return n is a


def is_none_none(a: int) -> bool:
    n = None
    return n is None


def isnot_bb(a: bool, b: bool) -> bool:
    return a is not b


def isnot_i_none(a: int) -> bool:
    return a is not None


def isnot_none_i(a: int) -> bool:
    n = None
    return n is not a


def isnot_f_none(a: float) -> bool:
    return a is not None


def isnot_none_f(a: float) -> bool:
    n = None
    return n is not a


def isnot_b_none(a: bool) -> bool:
    return a is not None


def isnot_none_b(a: bool) -> bool:
    n = None
    return n is not a


def isnot_none_none(a: int) -> bool:
    n = None
    return n is not None


def chain_iii(a: int, b: int, c: int) -> bool:
    return a < b <= c


def chain_fif(a: float, b: int, c: float) -> bool:
    return a <= b < c


def chain_eq(a: int, b: float, c: bool) -> bool:
    return a == b == c


def and_ii(a: int, b: int) -> int:
    return a and b


def or_ff(a: float, b: float) -> float:
    return a or b


def and_bb(a: bool, b: bool) -> bool:
    return a and b


def or_bb(a: bool, b: bool) -> bool:
    return a or b


def cond_ifi(a: int, x: float, b: int) -> int:
    return a if x else b


def cond_bff(c: bool, x: float, y: float) -> float:
    return x if c else y


def consts_f(x: float) -> float:
    a = x * 1e400
    b = x + 5e-324
    c = x - 0.0
    d = x * 2.2250738585072014e-308
    return a + b + c + d + 0.1 + 1e300 + 12345.0


def consts_i(a: int) -> int:
    return a + 9223372036854775807 - 4611686018427387904 * 2 + 0 - 1


def consts_edges(a: int) -> int:
    return a + 9223372036854775807 - 4611686018427387904 - 4611686018427387904 + 0 - 1


def consts_wide(a: int) -> int:
    if a > 100:
        return a & ((1 << 64) - 1)
    if a < -100:
        return a + (-(2 ** 63) - 1)
    if a == 7:
        return add_ii(a, 1 << 63)
    return a + (-(2 ** 63) + 1) + (2 ** 62 - 1 + 2 ** 62)


def consts_loop(n: int) -> int:
    h = 7
    for i in range(n):
        h = (h * 31 + i) & ((1 << 64) - 1)
    return h


def consts_caller(a: int) -> int:
    return consts_wide(a) - 1


def consts_b(a: bool) -> bool:
    t = True
    f = False
    return (a and t) or f


def neg_zero(x: float) -> float:
    return x * -0.0


def poly(x: float, a: int) -> float:
    return ((x * 3.0 + a) * x - a / 7) * x + a % 5 - a // 3 + x ** 2


def ints(a: int, b: int) -> int:
    return (a * 31 + b) ^ (a >> 3) | (b << 2) & 0xffff


# Products and quotients that Go compiles to a change of the sign, or to
# nothing, where the interpreter multiplies: of a NaN and of the NaN of an
# infinity times 0.0 it is another result.
def mul_minus_one(x: float) -> float:
    return x * -1.0


def minus_one_mul(x: float) -> float:
    return -1 * x


def div_minus_one(x: float) -> float:
    return x / -1.0


def mul_one(x: float) -> float:
    return x * 1


def div_one(x: float) -> float:
    return x / 1.0


def neg_mul(x: float, y: float) -> float:
    return -x * y


def mul_neg(x: float, y: float) -> float:
    return x * -y


def neg_mul_neg(x: float, y: float) -> float:
    return -x * -y


def neg_neg_mul(x: float, y: float) -> float:
    return -(-x * y)


def neg_square(x: float) -> float:
    y = -x
    return y * y


def neg_div(x: float, y: float) -> float:
    return -x / y


def neg_mul_plain(x: float) -> float:
    return -x * 0.5 + -x * 2 - -x / 4.0


def neg_mul_zero(x: float, a: int) -> float:
    return -x * 0.0 * a


def abs_mul_neg(x: float, y: float) -> float:
    return abs(-x * y) * -y


def quotient_add(x: float, y: float) -> float:
    # Go divides by a power of two with a product, which it may fuse with the
    # sum: then the quotient is not rounded, which shows when it is subnormal.
    return x / 2 + y


def quotient_sub(x: float, y: float) -> float:
    return y - x / 4.0


def quotient_later(x: float, a: int) -> float:
    q = x / 8
    r = a / 2
    q += r
    return q - x / 2

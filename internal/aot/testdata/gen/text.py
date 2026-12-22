"""Operations on strs: the ones that compiled code does itself."""


# Constants, and where they are loaded.

def const_ascii():
    return 'hello'


def const_empty():
    return ''


def const_one():
    return 'x'


def const_wide():
    return 'é日本😀\ud800'


def const_in_loop(n: int) -> str:
    r = ''
    for i in range(n):
        if i % 2:
            r = 'odd'
        else:
            r = 'even'
    return r


# len, truth.

def length(s: str) -> int:
    return len(s)


def truth(s: str) -> int:
    if s:
        return 1
    return 0


def truth_not(s: str) -> bool:
    return not s


def truth_bool(s: str) -> bool:
    return bool(s)


def either(a: str, b: str) -> str:
    return a or b


def both(a: str, b: str) -> str:
    return a and b


def while_text(s: str) -> int:
    n = 0
    while s:
        s = s[1:]
        n += 1
    return n


# Subscripts.

def item(s: str, i: int) -> str:
    return s[i]


def item_bool(s: str, i: bool) -> str:
    return s[i]


def item_first(s: str) -> str:
    return s[0]


def item_last(s: str) -> str:
    return s[-1]


def item_all(s: str) -> str:
    r = ''
    for i in range(len(s)):
        r = s[i] + r
    return r


def item_same(s: str, i: int) -> bool:
    return s[i] is s[i]


# Slices.

def sub(s: str, i: int, j: int) -> str:
    return s[i:j]


def sub_from(s: str, i: int) -> str:
    return s[i:]


def sub_to(s: str, i: int) -> str:
    return s[:i]


def sub_all(s: str) -> bool:
    return s[:] is s


def sub_const(s: str) -> str:
    return s[1:3]


def sub_ends(s: str) -> str:
    return s[1:-1]


def sub_bool(s: str, i: bool, j: bool) -> str:
    return s[i:j]


def sub_none(s: str, i: int) -> str:
    n = None
    return s[n:i]


def step_back(s: str) -> str:
    return s[::-1]


def step_two(s: str) -> str:
    return s[::2]


def step_mixed(s: str) -> str:
    return s[5:0:-2]


def step_negative(s: str) -> str:
    return s[-4::3]


def step_by(s: str, k: int) -> str:
    return s[::k]


def step_from_to(s: str, i: int, j: int) -> str:
    return s[i:j:-1]


def step_bool(s: str, b: bool) -> str:
    return s[b::b]


# Concatenation.

def concat(a: str, b: str) -> str:
    return a + b


def concat_three(a: str, b: str) -> str:
    return a + '-' + b


def concat_in_place(a: str, b: str) -> str:
    c = a
    a += b
    a += b
    return a + '|' + c


def concat_loop(a: str, n: int) -> str:
    r = ''
    for i in range(n):
        r += a
    return r


def concat_two_ends(a: str, n: int) -> str:
    r = a
    for i in range(n):
        r = '<' + r + '>'
    return r


def concat_shared(a: str, b: str) -> bool:
    """Two results that begin with one prefix, which may share memory."""
    p = a + b
    p += b
    x = p + 'x'
    y = p + 'y'
    return x[-1] == 'x' and y[-1] == 'y' and x[:-1] == y[:-1]


def concat_is(a: str) -> bool:
    return a + '' is a


# Repetition.

def repeat(s: str, n: int) -> str:
    return s * n


def repeat_left(n: int, s: str) -> str:
    return n * s


def repeat_bool(s: str, b: bool) -> str:
    return s * b


def repeat_in_place(s: str, n: int) -> str:
    s *= n
    s *= 2
    return s


# Comparisons.

def eq(a: str, b: str) -> bool:
    return a == b


def ne(a: str, b: str) -> bool:
    return a != b


def lt(a: str, b: str) -> bool:
    return a < b


def le(a: str, b: str) -> bool:
    return a <= b


def gt(a: str, b: str) -> bool:
    return a > b


def ge(a: str, b: str) -> bool:
    return a >= b


def eq_const(s: str) -> int:
    if s == '':
        return 0
    if s == 'a':
        return 1
    if s == 'ab':
        return 2
    if s == 'é':
        return 3
    if s == 'あ':
        return 4
    if s == 'hello world':
        return 5
    if s != '\x00':
        return 6
    return 7


def eq_const_left(s: str) -> bool:
    return 'ab' == s


def eq_long(s: str) -> bool:
    return s == 'abababababababababababababababababababab'


def eq_int(s: str, n: int) -> bool:
    return s == n


def ne_float(x: float, s: str) -> bool:
    return x != s


def eq_none(s: str) -> bool:
    n = None
    return s == n


def ne_bool(s: str, b: bool) -> bool:
    return s != b


def is_same(a: str, b: str) -> bool:
    return a is b


def is_not_same(a: str, b: str) -> bool:
    return a is not b


def is_none(s: str) -> bool:
    return s is None


def between(a: str, b: str) -> bool:
    return 'a' <= a <= b


# in.

def has(s: str, sub: str) -> bool:
    return sub in s


def has_not(s: str, sub: str) -> bool:
    return sub not in s


def has_vowel(c: str) -> bool:
    return c in 'aeiou'


def has_not_control(c: str) -> bool:
    return c not in '\x00\t\n\x7f '


def has_wide(c: str) -> bool:
    return c in 'aあé'


def has_empty(c: str) -> bool:
    return c in ''


# Iteration.

def chars(s: str) -> str:
    r = ''
    for c in s:
        r = c + r
    return r


def chars_count(s: str, x: str) -> int:
    n = 0
    for c in s:
        if c == x:
            n += 1
    return n


def chars_break(s: str) -> str:
    last = '?'
    for c in s:
        if c == 'b':
            break
        last = c
    return last


def chars_nested(a: str, b: str) -> int:
    n = 0
    for x in a:
        for y in b:
            if x == y:
                n += 1
    return n


def chars_code(s: str) -> int:
    h = 7
    for c in s:
        h = (h * 31 + ord(c)) % 1000003
    return h


def chars_step(s: str, n: int) -> int:
    """Stops in the loop, whose iterator the interpreter goes on with."""
    k = 0
    for c in s:
        k += 100 // n
        n -= 1
    return k


# chr and ord.

def chr_of(i: int) -> str:
    return chr(i)


def chr_bool(b: bool) -> str:
    return chr(b)


def chr_same(i: int) -> bool:
    return chr(i) is chr(i)


def caesar(s: str, k: int) -> str:
    r = ''
    for c in s:
        if 'a' <= c <= 'z':
            r += chr((ord(c) - 97 + k) % 26 + 97)
        else:
            r += c
    return r


def order_of_char(s: str) -> int:
    """The order of a str and one character, whose first character decides."""
    return ((s < 'a') + 2 * (s <= 'a') + 4 * (s > 'a') + 8 * (s >= 'a')
            + 16 * ('a' < s) + 32 * ('a' <= s) + 64 * ('a' > s) + 128 * ('a' >= s) + 256 * (s <= '\x00') + 512 * (s > '\xe9'))


def count_digits(s: str) -> int:
    n = 0
    i = 0
    while i < len(s):
        if '0' <= s[i] <= '9':
            n += 1
        i += 1
    return n


# Calls between compiled functions.

def twice(s: str) -> str:
    return s + s


def call_twice(s: str) -> str:
    return twice(twice(s))
